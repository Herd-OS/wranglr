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
	"unicode"
)

const (
	jobRecordFile = "execution.json"
	jobAttemptDir = "execution"
	jobRecordTemp = ".execution-"
)

type jobRecordedOutcome struct {
	JobID           string `json:"job_id"`
	Outcome         string `json:"outcome"`
	PriorOutcome    string `json:"prior_outcome,omitempty"`
	EvidenceDir     string `json:"evidence_dir,omitempty"`
	FailedStep      string `json:"failed_step,omitempty"`
	CleanupPending  bool   `json:"cleanup_pending"`
	NativeSessionID string `json:"native_root_id,omitempty"`
}

type jobOutcome struct {
	Focused                   string                  `json:"focused_validation,omitempty"`
	Final                     string                  `json:"final_validation,omitempty"`
	Preservation              *jobPreservationSummary `json:"preservation,omitempty"`
	Resolution                *resolutionSummary      `json:"review_resolution,omitempty"`
	Reviews                   []reviewSummary         `json:"reviews,omitempty"`
	ReviewCoverage            string                  `json:"review_coverage,omitempty"`
	Candidate                 string                  `json:"candidate,omitempty"`
	Validation                string                  `json:"validation,omitempty"`
	ValidationRepairAttempted bool                    `json:"validation_repair_attempted,omitempty"`
	ValidationCorrections     *int                    `json:"validation_corrections,omitempty"`
	jobRecordedOutcome
	Kind             string               `json:"kind,omitempty"`
	CurrentStage     string               `json:"stage_recorded,omitempty"`
	LastAttempt      int                  `json:"last_attempt,omitempty"`
	AttemptKind      string               `json:"attempt_kind,omitempty"`
	BoundaryState    string               `json:"boundary_state,omitempty"`
	Consumption      *planningConsumption `json:"consumption,omitempty"`
	RemainingSeconds *int64               `json:"remaining_seconds,omitempty"`
	ReservedSeconds  int64                `json:"unreconciled_reservation_seconds,omitempty"`
	Reason           string               `json:"reason,omitempty"`
	NextAction       string               `json:"next_action,omitempty"`
}

type jobExecution struct {
	resolutionCollected  *resolutionCollection
	reviewSummaries      []reviewSummary
	resolutionAssessment *resolutionAssessment
	resolutionPasses     []resolutionPassSummary
	resolutionReviewers  []reviewRun
	Implementation       *implementationExecution `json:"implementation,omitempty"`
	Version              int                      `json:"version"`
	jobRecordedOutcome
	Binding                 jobBinding           `json:"binding"`
	Setup                   verification         `json:"setup"`
	Decision                string               `json:"decision"`
	Limits                  planningLimits       `json:"limits"`
	CarriedConsumption      planningConsumption  `json:"carried_consumption"`
	CookbookAgreement       int                  `json:"cookbook_agreement"`
	CLI                     string               `json:"cli_version"`
	CLIRevision             string               `json:"cli_revision"`
	CLIModified             bool                 `json:"cli_modified"`
	HostGit                 string               `json:"host_git_version"`
	CookbookDir             string               `json:"cookbook_dir"`
	BundleSHA256            string               `json:"bundle_sha256"`
	Skill                   jobSkill             `json:"skill"`
	Prepared                *jobPrepared         `json:"prepared,omitempty"`
	Stage                   string               `json:"stage"`
	TurnLimitSeconds        int64                `json:"turn_limit_seconds,omitempty"`
	ElapsedActiveSeconds    *int64               `json:"elapsed_active_seconds,omitempty"`
	ConsumptionUnreconciled bool                 `json:"consumption_unreconciled"`
	Diagnostic              string               `json:"diagnostic,omitempty"`
	Checkpoint              *checkpointExecution `json:"checkpoint,omitempty"`
}

func newJobExecution(outcome jobOutcome, approved approvedPlan, inputs jobInputs, gitVersion string) jobExecution {
	record := jobExecution{
		Version: 1, jobRecordedOutcome: outcome.jobRecordedOutcome, Binding: approved.binding(), Setup: approved.Setup,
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
		if record.Version == implementationRecordVersion && record.validAuthority(*outcome) {
			outcome.Kind, outcome.Outcome, outcome.PriorOutcome = "implementation", "already_attempted", record.Outcome
			outcome.NextAction = "inspect job status"
			return errors.New("implementation already attempted; inspect job status")
		}
		if !record.validPrior(*outcome) {
			return errors.New("no new run started; inconsistent execution record or attempt artifacts")
		}
		if err := checkRecordTemps(dir); err != nil {
			return err
		}
		cleanup, err := record.readCleanup(dir)
		if err != nil {
			return fmt.Errorf("no new run started; invalid cleanup evidence: %w", err)
		}
		*outcome = record.summary(cleanup)
		outcome.Outcome, outcome.PriorOutcome = "already_attempted", outcome.Outcome
		if record.Outcome == "pending" {
			outcome.PriorOutcome = "pending"
		}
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
	if err := requireAbsent(dir, jobCleanupFile); err != nil {
		outcome.Outcome, outcome.CleanupPending = "blocked", true
		return fmt.Errorf("no new run started; orphaned cleanup record: %w", err)
	}
	if err := checkRecordTemps(dir); err != nil {
		outcome.Outcome, outcome.CleanupPending = "blocked", true
		return err
	}
	return nil
}

func checkRecordTemps(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), jobRecordTemp) || strings.HasPrefix(entry.Name(), ".cleanup-") {
			return errors.New("orphaned job record replacement; no new run started")
		}
	}
	return nil
}

func (r jobExecution) inspectBoundary(subject string) string {
	return fmt.Sprintf("inspect %s for this job in boundary %q with cookbook %s", subject, r.Setup.Boundary, r.Setup.Cookbook)
}

func (r jobExecution) validAuthority(expected jobOutcome) bool {
	info, err := os.Lstat(expected.EvidenceDir)
	if err != nil || !info.IsDir() || r.JobID != expected.JobID ||
		r.Binding.JobID != expected.JobID || r.EvidenceDir != expected.EvidenceDir ||
		r.CookbookDir != filepath.Join(expected.EvidenceDir, "cookbook") || r.Setup.Version != 1 ||
		strings.TrimSpace(r.Setup.Boundary) == "" ||
		r.CookbookAgreement != jobAgreement || !revisionPattern.MatchString(r.Binding.Commit) ||
		!revisionPattern.MatchString(r.Binding.Parent) || !proposalDigest.MatchString(r.Binding.SpecSHA256) ||
		r.Binding.Commit == r.Binding.Parent || strings.TrimSpace(r.Binding.Branch) == "" ||
		validateRelativePath(expected.EvidenceDir, r.Binding.SpecPath) != nil {
		return false
	}
	if r.Version != implementationRecordVersion && r.Implementation != nil {
		return false
	}
	switch r.Version {
	case implementationRecordVersion:
		return true
	case 1:
		return r.Checkpoint == nil
	case 2:
		if r.Checkpoint == nil || len(r.Checkpoint.Attempts) < 1 || len(r.Checkpoint.Attempts) > 2 {
			return false
		}
		for i, attempt := range r.Checkpoint.Attempts {
			if attempt.Ordinal != i+1 || attempt.Kind != [2]string{"checkpoint", "resume"}[i] {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func (r jobExecution) validPrior(expected jobOutcome) bool {
	if !r.validAuthority(expected) || !r.Setup.Proof.complete() || r.PriorOutcome != "" ||
		(r.NativeSessionID != "" && !sessionPattern.MatchString(r.NativeSessionID)) ||
		!r.validConsumption() {
		return false
	}
	if r.Version == 2 {
		return r.validCheckpoint()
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

func (r jobExecution) validConsumption() bool {
	limit, active := r.Limits.ActiveSeconds, r.CarriedConsumption.ActiveSeconds
	if limit == nil || active == nil || *limit <= 0 || *active < 0 || *active >= *limit ||
		!r.Limits.allowsPlanningCorrections(r.CarriedConsumption.Corrections, r.Setup, r.Version == 1 && r.Checkpoint == nil) {
		return false
	}
	available := *limit - *active
	if r.Version == 1 {
		return r.TurnLimitSeconds >= 0 && r.TurnLimitSeconds <= min(available, 180) &&
			(r.ElapsedActiveSeconds == nil || (!r.ConsumptionUnreconciled && *r.ElapsedActiveSeconds > 0 &&
				*r.ElapsedActiveSeconds <= r.TurnLimitSeconds)) &&
			(r.TurnLimitSeconds == 0 || r.ElapsedActiveSeconds != nil || r.ConsumptionUnreconciled)
	}
	for i, attempt := range r.Checkpoint.Attempts {
		if attempt.ReservedSeconds < 0 || attempt.ReservedSeconds > min(available, 180) {
			return false
		}
		if attempt.ElapsedSeconds != nil {
			if *attempt.ElapsedSeconds <= 0 || *attempt.ElapsedSeconds > attempt.ReservedSeconds || !proposalDigest.MatchString(attempt.TimingSHA256) {
				return false
			}
			available -= *attempt.ElapsedSeconds
		} else if i+1 < len(r.Checkpoint.Attempts) || attempt.TimingSHA256 != "" {
			return false
		}
		if attempt.EvidenceSHA256 != "" && (!proposalDigest.MatchString(attempt.EvidenceSHA256) || attempt.ElapsedSeconds == nil) {
			return false
		}
	}
	return true
}

func (r jobExecution) validCheckpoint() bool {
	c := r.Checkpoint
	if !proposalDigest.MatchString(c.HandoffSHA256) || !validCheckpointToken(c.Challenge) ||
		(c.RetainReceipt != "" && !validJobStopName(c.RetainReceipt)) ||
		(c.ResumeRetainReceipt != "" && (!validJobStopName(c.ResumeRetainReceipt) || c.ResumeRetainReceipt == c.RetainReceipt)) ||
		(r.latestAttempt() == 2 && (c.RetainReceipt == "" || c.ResumeRetainReceipt == "")) {
		return false
	}
	last := c.Attempts[len(c.Attempts)-1]
	switch r.Outcome {
	case "pending":
		if !r.CleanupPending || r.FailedStep != "" {
			return false
		}
		switch r.Stage {
		case "prepare":
			return r.latestAttempt() == 1 && last.ReservedSeconds == 0
		case "turn":
			return last.ReservedSeconds > 0 && last.ElapsedSeconds == nil
		case "collect":
			return last.ElapsedSeconds != nil
		case "retain", "verify_retained":
			return r.latestAttempt() == 1 && last.EvidenceSHA256 != ""
		}
	case "paused", "completed":
		want := 1
		if r.Outcome == "completed" {
			want = 2
		}
		return r.latestAttempt() == want && r.Stage == "finished" && r.FailedStep == "" &&
			r.CleanupPending == (want == 1) && r.Prepared != nil && r.NativeSessionID != "" &&
			c.Context.valid() && strings.TrimSpace(c.Integrity) != "" && c.RetainReceipt != "" &&
			c.Attempts[0].EvidenceSHA256 != "" && last.EvidenceSHA256 != "" &&
			(want == 2 || r.remainingCheckpointSeconds() > 0)
	case "failed", "ambiguous", "timed_out", "interrupted":
		return r.Stage == "finished" && r.FailedStep != ""
	}
	return false
}

func (r jobExecution) latestAttempt() int {
	if r.Checkpoint != nil {
		return len(r.Checkpoint.Attempts)
	}
	return 0
}

func (r jobExecution) remainingCheckpointSeconds() int64 {
	remaining := *r.Limits.ActiveSeconds - *r.CarriedConsumption.ActiveSeconds
	for _, attempt := range r.Checkpoint.Attempts {
		if attempt.ElapsedSeconds != nil {
			remaining -= *attempt.ElapsedSeconds
		}
	}
	return remaining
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

func (r jobExecution) publish(dir string) error {
	return publishJobJSON(dir, jobRecordFile, jobRecordTemp, r)
}

func publicationMarker(prefix string) string { return prefix + "publication" }

func hasPublicationMarker(dir, prefix string) (bool, error) {
	marker := publicationMarker(prefix)
	info, err := os.Lstat(filepath.Join(dir, marker))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() != 0 {
		return false, fmt.Errorf("invalid job publication marker %q", marker)
	}
	return true, nil
}

// The replacement can be visible after a failed directory sync. Keep a
// durable guard until the new record is known to be synced. Effects still
// use the job directory lock and their own durable intents.
func publishJobJSON(dir, name, prefix string, value any) error {
	marker := filepath.Join(dir, publicationMarker(prefix))
	if err := writeSyncedFile(marker, nil); err != nil {
		present, markerErr := hasPublicationMarker(dir, prefix)
		if !errors.Is(err, os.ErrExist) || markerErr != nil || !present {
			return errors.Join(err, markerErr)
		}
	}
	if err := syncDirectory(dir); err != nil {
		return err
	}
	if err := replaceJSON(dir, name, prefix, value, true); err != nil {
		return err
	}
	// A crash before the guard's deletion is durable can only cause a
	// conservative refusal. The replacement is already synced.
	return os.Remove(marker)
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
	data, err := readJobBytes(dir, name)
	if err != nil {
		return err
	}
	if err := decodeJobJSON(data, result); err != nil {
		return fmt.Errorf("invalid %s: %w", name, err)
	}
	return nil
}

func readJobBytes(dir, name string) ([]byte, error) {
	return readBoundedJobFile(dir, name, false)
}

func readBoundedJobFile(dir, name string, private bool) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s must be a regular file", name)
	}
	if info.Size() > smallFileLimit {
		return nil, fmt.Errorf("%s exceeds 1 MiB", name)
	}
	file, err := openCheckedEvidenceFile(root, name, info)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if private {
		opened, err := file.Stat()
		if err != nil {
			return nil, err
		}
		if opened.Mode().Perm()&0077 != 0 {
			return nil, fmt.Errorf("%s must be private (no group or other permissions)", name)
		}
	}
	data, err := io.ReadAll(io.LimitReader(file, smallFileLimit+1))
	if len(data) > smallFileLimit {
		return nil, fmt.Errorf("%s exceeds 1 MiB", name)
	}
	return data, err
}

func decodeJobJSON(data []byte, result any) error {
	return decodeJobJSONWithKeys(data, result, false)
}

func decodeJobJSONWithKeys(data []byte, result any, exact bool) error {
	return decodeJobJSONWithKeyFold(data, result, exact, strings.ToLower)
}

func decodeJobJSONWithKeyFold(data []byte, result any, exact bool, foldKey func(string) string) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(result); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("expected one JSON value")
	}
	return validateJSONKeys(json.NewDecoder(bytes.NewReader(data)), exact, foldKey)
}

// Match encoding/json's case-insensitive struct field lookup, including Unicode aliases.
func foldJSONFieldName(key string) string {
	return strings.Map(func(r rune) rune {
		for {
			next := unicode.SimpleFold(r)
			if next <= r {
				return next
			}
			r = next
		}
	}, key)
}

func uniqueJSONKeys(decoder *json.Decoder) error {
	return validateJobJSONKeys(decoder, false)
}

func validateJobJSONKeys(decoder *json.Decoder, exact bool) error {
	return validateJSONKeys(decoder, exact, strings.ToLower)
}

func validateJSONKeys(decoder *json.Decoder, exact bool, foldKey func(string) string) error {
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
			name := key.(string)
			if exact && strings.ContainsFunc(name, func(c rune) bool {
				return (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_'
			}) {
				return fmt.Errorf("noncanonical JSON key %q", name)
			}
			name = foldKey(name)
			if seen[name] {
				return fmt.Errorf("duplicate JSON key %q", key)
			}
			seen[name] = true
			if err := validateJSONKeys(decoder, exact, foldKey); err != nil {
				return err
			}
		}
	case json.Delim('['):
		for decoder.More() {
			if err := validateJSONKeys(decoder, exact, foldKey); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	_, err = decoder.Token()
	return err
}

func (r jobExecution) summary(cleanup *jobCleanup) jobOutcome {
	if r.Version == implementationRecordVersion {
		return r.implementationSummary(cleanup)
	}
	out := jobOutcome{jobRecordedOutcome: r.jobRecordedOutcome}
	out.Kind, out.CurrentStage, out.LastAttempt, out.AttemptKind = "readiness", r.Stage, 1, "readiness"
	out.BoundaryState, out.CleanupPending = "unknown", true
	out.NextAction = "run job stop to reconcile the recorded boundary"
	out.Reason = r.Diagnostic
	consumption := r.CarriedConsumption
	if r.Version == 2 && r.latestAttempt() > 0 {
		out.Kind, out.LastAttempt = "checkpoint", r.latestAttempt()
		out.AttemptKind = r.Checkpoint.Attempts[out.LastAttempt-1].Kind
		for _, attempt := range r.Checkpoint.Attempts {
			if attempt.ElapsedSeconds != nil && consumption.ActiveSeconds != nil {
				elapsed := *consumption.ActiveSeconds + *attempt.ElapsedSeconds
				consumption.ActiveSeconds = &elapsed
			} else if attempt.ReservedSeconds != 0 {
				out.ReservedSeconds = attempt.ReservedSeconds
				consumption.ActiveSeconds = nil
			}
		}
	} else if r.ConsumptionUnreconciled {
		out.ReservedSeconds = r.TurnLimitSeconds
		consumption.ActiveSeconds = nil
	} else if r.ElapsedActiveSeconds != nil && consumption.ActiveSeconds != nil {
		elapsed := *consumption.ActiveSeconds + *r.ElapsedActiveSeconds
		consumption.ActiveSeconds = &elapsed
	}
	out.Consumption = &consumption
	if r.Limits.ActiveSeconds != nil && consumption.ActiveSeconds != nil {
		remaining := *r.Limits.ActiveSeconds - *consumption.ActiveSeconds
		out.RemainingSeconds = &remaining
	}
	switch {
	case cleanup != nil:
		if cleanup.Confirmed {
			out.BoundaryState, out.CleanupPending, out.NextAction = "removed", false, "inspect the saved evidence"
			if r.Outcome == "paused" {
				out.Outcome, out.PriorOutcome, out.CurrentStage = "stopped", r.Outcome, "finished"
			}
		} else {
			out.CurrentStage = "destroy"
			if out.Reason == "" {
				out.Reason = "destructive stop intent is unresolved"
			}
			if r.Outcome == "paused" {
				out.Outcome, out.PriorOutcome = "unresolved", r.Outcome
			}
		}
	case r.Outcome == "paused":
		out.BoundaryState, out.NextAction = "quiescent_retained", "resume or stop the checkpoint"
	case r.Version == 1 && r.legacyRemoved():
		out.BoundaryState, out.CleanupPending, out.NextAction = "removed", false, "inspect the saved evidence"
	}
	if out.Outcome == "pending" {
		out.Outcome = "unresolved"
		if out.Reason == "" {
			out.Reason = "a durable execution intent is unresolved"
		}
	}
	return out
}
