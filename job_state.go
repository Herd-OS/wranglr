package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
)

const (
	jobRecordFile = "execution.json"
	jobAttemptDir = "execution"
	jobRecordTemp = ".execution-"
)

type jobOutcome struct {
	JobID           string `json:"job_id"`
	Outcome         string `json:"outcome"`
	PriorOutcome    string `json:"prior_outcome,omitempty"`
	EvidenceDir     string `json:"evidence_dir,omitempty"`
	FailedStep      string `json:"failed_step,omitempty"`
	CleanupPending  bool   `json:"cleanup_pending"`
	NativeSessionID string `json:"native_root_id,omitempty"`
}

type jobExecution struct {
	Version int `json:"version"`
	jobOutcome
	Binding                 jobBinding          `json:"binding"`
	Setup                   verification        `json:"setup"`
	Decision                string              `json:"decision"`
	Limits                  planningLimits      `json:"limits"`
	CarriedConsumption      planningConsumption `json:"carried_consumption"`
	CookbookAgreement       int                 `json:"cookbook_agreement"`
	CLI                     string              `json:"cli_version"`
	CLIRevision             string              `json:"cli_revision"`
	CLIModified             bool                `json:"cli_modified"`
	HostGit                 string              `json:"host_git_version"`
	CookbookDir             string              `json:"cookbook_dir"`
	BundleSHA256            string              `json:"bundle_sha256"`
	Skill                   jobSkill            `json:"skill"`
	Prepared                *jobPrepared        `json:"prepared,omitempty"`
	Stage                   string              `json:"stage"`
	TurnLimitSeconds        int64               `json:"turn_limit_seconds,omitempty"`
	ElapsedActiveSeconds    *int64              `json:"elapsed_active_seconds,omitempty"`
	ConsumptionUnreconciled bool                `json:"consumption_unreconciled"`
	Diagnostic              string              `json:"diagnostic,omitempty"`
}

func newJobExecution(outcome jobOutcome, approved approvedPlan, inputs jobInputs, gitVersion string) jobExecution {
	record := jobExecution{
		Version: 1, jobOutcome: outcome, Binding: approved.binding(), Setup: approved.Setup,
		Decision: approved.Approval.Decision, Limits: approved.Limits, CarriedConsumption: approved.Approval.Consumption,
		CookbookAgreement: jobAgreement, CLI: cliVersion, CLIRevision: "unavailable",
		HostGit: gitVersion, CookbookDir: inputs.Book.Dir, BundleSHA256: inputs.BundleHash, Skill: inputs.Skill,
	}
	if build, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range build.Settings {
			switch setting.Key {
			case "vcs.revision":
				record.CLIRevision = setting.Value
			case "vcs.modified":
				record.CLIModified = setting.Value == "true"
			}
		}
	}
	return record
}

func checkPreviousJob(dir string, outcome *jobOutcome) error {
	if err := requireAbsent(dir, jobRecordFile); err != nil {
		var record jobExecution
		outcome.Outcome, outcome.CleanupPending = "blocked", true
		if err := readJobJSON(dir, jobRecordFile, &record); err != nil {
			return fmt.Errorf("no new run started; unreadable execution state: %w", err)
		}
		if !record.validPrior(*outcome) {
			return errors.New("no new run started; inconsistent execution record or attempt artifacts")
		}
		*outcome = record.jobOutcome
		outcome.Outcome, outcome.PriorOutcome = "already_attempted", record.Outcome
		if record.Outcome == "pending" {
			outcome.FailedStep = record.Stage
		}
		if record.Outcome == "pending" || record.Outcome == "ambiguous" {
			return fmt.Errorf("no new run started; prior outcome %s at %s; %s",
				record.Outcome, outcome.FailedStep, record.inspectBoundary("recorded execution, evidence and resources"))
		}
		return fmt.Errorf("no new run started; prior outcome %s at stage %s", record.Outcome, record.Stage)
	}
	if err := requireAbsent(dir, jobAttemptDir); err != nil {
		outcome.Outcome, outcome.CleanupPending = "blocked", true
		return fmt.Errorf("no new run started; orphaned execution artifacts: %w", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), jobRecordTemp) {
			outcome.Outcome, outcome.CleanupPending = "blocked", true
			return errors.New("no new run started; orphaned execution record replacement")
		}
	}
	return nil
}

func (r jobExecution) inspectBoundary(subject string) string {
	return fmt.Sprintf("inspect %s for this job in boundary %q with cookbook %s", subject, r.Setup.Boundary, r.Setup.Cookbook)
}

func (r jobExecution) validPrior(expected jobOutcome) bool {
	info, err := os.Lstat(expected.EvidenceDir)
	if err != nil || !info.IsDir() || r.Version != 1 || r.JobID != expected.JobID ||
		r.Binding.JobID != expected.JobID || r.EvidenceDir != expected.EvidenceDir || r.PriorOutcome != "" ||
		r.CookbookAgreement != jobAgreement || !revisionPattern.MatchString(r.Binding.Commit) ||
		!revisionPattern.MatchString(r.Binding.Parent) || !proposalDigest.MatchString(r.Binding.SpecSHA256) ||
		(r.NativeSessionID != "" && !sessionPattern.MatchString(r.NativeSessionID)) {
		return false
	}
	switch r.Outcome {
	case "pending":
		return r.CleanupPending && (r.Stage == "prepare" || r.Stage == "turn")
	case "ambiguous":
		return r.Stage == "finished" && r.FailedStep != ""
	case "failed":
		return r.Stage == "finished" && r.FailedStep != "" && !r.CleanupPending
	case "ready":
		return r.Stage == "finished" && !r.CleanupPending && r.FailedStep == "" && r.NativeSessionID != "" &&
			r.Prepared != nil && r.ElapsedActiveSeconds != nil && !r.ConsumptionUnreconciled
	default:
		return false
	}
}

func requireAbsent(dir, name string) error {
	_, err := os.Lstat(filepath.Join(dir, name))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("%s already exists", name)
}

func (r jobExecution) save(dir string) error {
	return replaceJSON(dir, jobRecordFile, jobRecordTemp, r, true)
}

func syncDirectory(dir string) error {
	file, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(file.Sync(), file.Close())
}

func writeSyncedFile(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(data)
	return errors.Join(writeErr, file.Sync(), file.Close())
}

func readJobJSON(dir, name string, result any) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s must be a regular file", name)
	}
	data, err := readFile(root, name)
	if err != nil {
		return err
	}
	if err := decodeJobJSON(data, result); err != nil {
		return fmt.Errorf("invalid %s: %w", name, err)
	}
	return nil
}

func decodeJobJSON(data []byte, result any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(result); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("expected one JSON value")
	}
	return uniqueJSONKeys(json.NewDecoder(bytes.NewReader(data)))
}

func uniqueJSONKeys(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	switch token {
	case json.Delim('{'):
		seen := make(map[string]bool)
		for decoder.More() {
			key, err := decoder.Token()
			if err != nil {
				return err
			}
			name := strings.ToLower(key.(string))
			if seen[name] {
				return fmt.Errorf("duplicate JSON key %q", key)
			}
			seen[name] = true
			if err := uniqueJSONKeys(decoder); err != nil {
				return err
			}
		}
	case json.Delim('['):
		for decoder.More() {
			if err := uniqueJSONKeys(decoder); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	_, err = decoder.Token()
	return err
}
