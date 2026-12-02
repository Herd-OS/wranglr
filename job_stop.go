package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	jobCleanupFile = "cleanup.json"
	jobCleanupTemp = ".cleanup-"
)

type jobCleanup struct {
	Version   int        `json:"version"`
	Binding   jobBinding `json:"binding"`
	Attempt   int        `json:"attempt,omitempty"`
	Receipt   string     `json:"receipt"`
	Confirmed bool       `json:"confirmed"`
}

func stopRecordedJob(dir string, outcome jobOutcome) (jobOutcome, error) {
	data, err := readJobBytes(dir, jobRecordFile)
	if err != nil {
		return blockedRecovery(outcome, err)
	}
	var record jobExecution
	if decodeJobJSON(data, &record) != nil {
		record, err = readStopAuthority(data)
	}
	if err != nil || !record.validAuthority(outcome) {
		return blockedRecovery(outcome, errors.Join(err, fmt.Errorf("invalid recorded stop authority; %s",
			record.inspectBoundary("exact job ownership and stop inputs"))))
	}
	cleanup, err := record.readCleanup(dir)
	if cleanup == nil && err != nil {
		return blockedRecovery(outcome, err)
	}
	if cleanup != nil && cleanup.Confirmed || cleanup == nil && record.Version == 1 && record.legacyRemoved() {
		return record.stopSummary(dir, cleanup), nil
	}
	book, err := record.frozenCookbook(true)
	if err != nil {
		return blockedRecovery(record.summary(cleanup), fmt.Errorf("cannot verify stop inputs; %s: %w", record.inspectBoundary("job resources"), err))
	}
	err = record.destroyJob(context.Background(), dir, book, nextStopEvidence(), cleanup)
	cleanup, readErr := record.readCleanup(dir)
	outcome = record.stopSummary(dir, cleanup)
	if err != nil || readErr != nil {
		outcome.BoundaryState, outcome.CleanupPending = "unknown", true
		outcome.NextAction = "inspect the exact boundary and retry stop"
	}
	return outcome, errors.Join(err, readErr)
}

func (r jobExecution) stopSummary(dir string, cleanup *jobCleanup) jobOutcome {
	outcome := r.summary(cleanup)
	if err := requireAbsent(dir, publicationMarker(jobRecordTemp)); err != nil {
		outcome.Outcome, outcome.PriorOutcome = "unresolved", r.Outcome
		outcome.Reason = "execution outcome publication is unresolved"
		clearSummaryTiming(&outcome, r.latestReservation())
		return outcome
	}
	recordValid := r.validPrior(outcome)
	if !r.validConsumption() {
		clearSummaryTiming(&outcome, 0)
	} else if reserved, err := r.checkRecordedTiming(); err != nil {
		clearSummaryTiming(&outcome, reserved)
		outcome.Reason = err.Error()
	}
	if r.Outcome == "ready" || r.Outcome == "completed" {
		if !recordValid || outcome.Consumption.ActiveSeconds == nil || r.checkRecordedEvidence(cleanup) != nil {
			outcome.Outcome, outcome.PriorOutcome = "blocked", r.Outcome
			outcome.Reason = "the recorded turn outcome cannot be verified"
		}
	}
	return outcome
}

// Stop reads only authority fields. A corrupt model result or accounting
// value cannot select a command or prevent authorized resource removal.
func readStopAuthority(data []byte) (jobExecution, error) {
	var authority struct {
		Version           int             `json:"version"`
		JobID             string          `json:"job_id"`
		Outcome           string          `json:"outcome"`
		CleanupPending    *bool           `json:"cleanup_pending"`
		EvidenceDir       string          `json:"evidence_dir"`
		Stage             string          `json:"stage"`
		CookbookDir       string          `json:"cookbook_dir"`
		CookbookAgreement int             `json:"cookbook_agreement"`
		Binding           json.RawMessage `json:"binding"`
		Setup             struct {
			Version            int
			Cookbook, Boundary string
			Files              []json.RawMessage
		} `json:"setup"`
		Checkpoint *struct {
			Attempts []struct {
				Kind    string `json:"kind"`
				Ordinal int    `json:"ordinal"`
			} `json:"attempts"`
		} `json:"checkpoint"`
	}
	if err := json.Unmarshal(data, &authority); err != nil {
		return jobExecution{}, err
	}
	err := uniqueJSONKeys(json.NewDecoder(bytes.NewReader(data)))
	record := jobExecution{Version: authority.Version,
		Setup:       verification{Version: authority.Setup.Version, Cookbook: authority.Setup.Cookbook, Boundary: authority.Setup.Boundary},
		CookbookDir: authority.CookbookDir, CookbookAgreement: authority.CookbookAgreement, Stage: authority.Stage,
		jobRecordedOutcome: jobRecordedOutcome{JobID: authority.JobID, EvidenceDir: authority.EvidenceDir,
			Outcome: authority.Outcome, CleanupPending: authority.CleanupPending == nil || *authority.CleanupPending}}
	err = errors.Join(err, decodeJobJSON(authority.Binding, &record.Binding))
	for _, raw := range authority.Setup.Files {
		var key struct{ Path string }
		if json.Unmarshal(raw, &key) != nil || key.Path == "" {
			continue
		}
		var file fileIdentity
		if decodeJobJSON(raw, &file) != nil {
			// Preserve the path so a malformed selected identity fails
			// authority validation. Unrelated damaged entries are ignored.
			file = fileIdentity{Path: key.Path}
		}
		record.Setup.Files = append(record.Setup.Files, file)
	}
	if authority.Checkpoint != nil {
		record.Checkpoint = &checkpointExecution{}
		for _, attempt := range authority.Checkpoint.Attempts {
			record.Checkpoint.Attempts = append(record.Checkpoint.Attempts, checkpointAttempt{Kind: attempt.Kind, Ordinal: attempt.Ordinal})
		}
	}
	return record, err
}

func (r jobExecution) frozenCookbook(stopOnly bool) (cookbook, error) {
	base, err := jobEvidenceDirectory(r.EvidenceDir, "cookbook")
	if err != nil || base != r.CookbookDir || !filepath.IsAbs(r.Setup.Cookbook) {
		return cookbook{}, errors.New("unexpected frozen cookbook directory")
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return cookbook{}, err
	}
	defer root.Close()
	config, err := r.frozenIdentity(base, "wranglr.toml")
	if err != nil {
		return cookbook{}, err
	}
	data, err := readFile(root, config.Path)
	if err != nil {
		return cookbook{}, err
	}
	actual, err := identifyFile(root, config.Path, data)
	if err != nil || actual != config {
		return cookbook{}, errors.New("frozen configuration differs from verified configuration")
	}
	conf, err := parseCookbookConfig(data)
	if err != nil {
		return cookbook{}, err
	}
	if conf.Version != jobAgreement || conf.Boundary != r.Setup.Boundary ||
		(r.Version == 2 && !conf.checkpointEnabled()) || (!stopOnly && !slices.Equal(conf.Prerequisites, r.Setup.Prerequisites)) {
		return cookbook{}, errors.New("frozen configuration does not match recorded boundary and agreement")
	}
	inputs, err := conf.fileInputs(base, stopOnly)
	if err != nil {
		return cookbook{}, err
	}
	book := cookbook{Dir: base, SpecDir: r.Setup.SpecDir, Config: conf}
	for _, input := range inputs {
		file := config
		if input.path != config.Path {
			file, err = r.frozenIdentity(base, input.path)
			if err != nil {
				return cookbook{}, err
			}
			if err := file.verify(root); err != nil {
				return cookbook{}, err
			}
		}
		if input.executable && file.Mode.Perm()&0111 == 0 {
			return cookbook{}, fmt.Errorf("frozen cookbook entry point %q is not executable", input.path)
		}
		book.Files = append(book.Files, file)
	}
	if !stopOnly && len(book.Files) != len(r.Setup.Files) {
		return cookbook{}, errors.New("unexpected verified cookbook inputs")
	}
	return book, nil
}

func (r jobExecution) frozenIdentity(base, path string) (fileIdentity, error) {
	var identity fileIdentity
	for _, file := range r.Setup.Files {
		if filepath.Clean(file.Path) != path {
			continue
		}
		if identity.Path != "" || file.Path != path || !within(r.Setup.Cookbook, file.Target) || !proposalDigest.MatchString(file.SHA256) {
			return fileIdentity{}, fmt.Errorf("invalid recorded cookbook identity for %q", path)
		}
		file.Target = filepath.Join(base, path)
		identity = file
	}
	if identity.Path == "" {
		return identity, fmt.Errorf("missing verified cookbook identity for %q", path)
	}
	return identity, nil
}

func (r jobExecution) destroyJob(ctx context.Context, dir string, book cookbook, name string, old *jobCleanup) error {
	attempt := r.latestAttempt()
	intent := jobCleanup{Version: 1, Binding: r.Binding, Attempt: attempt,
		Receipt: name}
	pending, err := hasPublicationMarker(dir, jobCleanupTemp)
	if err != nil {
		return err
	}
	if old == nil {
		if pending {
			return errors.New("orphaned cleanup publication marker")
		}
		if err := requireAbsent(dir, jobCleanupFile); err != nil {
			return fmt.Errorf("unexpected cleanup record before stop: %w", err)
		}
	} else {
		if old.Confirmed {
			return nil
		}
		intent.Attempt = max(intent.Attempt, old.Attempt)
	}
	if err := replaceJSON(dir, jobCleanupFile, jobCleanupTemp, intent, true); err != nil {
		return fmt.Errorf("persist destructive stop intent: %w", err)
	}
	req := jobRequest{Version: jobAgreement, jobBinding: r.Binding, EvidenceDir: r.EvidenceDir}
	if intent.Attempt != 0 {
		req.Mode, req.Attempt = "destroy", intent.Attempt
	}
	evidence, status, err := book.invokeJobOperation(ctx, recipeOperation{"stop", book.Config.Stop}, stopTimeout, req, filepath.Join(r.EvidenceDir, name))
	if err != nil {
		return fmt.Errorf("cleanup unconfirmed; %s: %w", r.inspectBoundary("job execution and resources"), invocationFailure(status, err))
	}
	if err := checkDestroyed(evidence, r.JobID, intent.Attempt); err != nil {
		return fmt.Errorf("cleanup unconfirmed; %s: %w", r.inspectBoundary("job execution and resources"), err)
	}
	intent.Confirmed = true
	return publishJobJSON(dir, jobCleanupFile, jobCleanupTemp, intent)
}

func (r jobExecution) readCleanup(dir string) (*jobCleanup, error) {
	pending, err := hasPublicationMarker(dir, jobCleanupTemp)
	if err != nil {
		return nil, err
	}
	var cleanup jobCleanup
	if err := readJobJSON(dir, jobCleanupFile, &cleanup); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if pending {
				return nil, errors.New("orphaned cleanup publication marker")
			}
			return nil, nil
		}
		return nil, err
	}
	if cleanup.Version != 1 || cleanup.Binding != r.Binding || cleanup.Attempt < r.latestAttempt() ||
		cleanup.Attempt > 2 || (r.Version == 1 && cleanup.Attempt != 0) ||
		(cleanup.Receipt != "stop" && !validJobStopName(cleanup.Receipt)) ||
		(r.Version == 2 && cleanup.Receipt == "stop") {
		return nil, errors.New("inconsistent destructive stop record")
	}
	// A failed resume intent write can leave an earlier execution record.
	// Cleanup may conservatively name the next attempt, but may never reopen it.
	if pending {
		cleanup.Confirmed = false
		return &cleanup, nil
	}
	if cleanup.Confirmed {
		evidence, err := jobEvidenceDirectory(r.EvidenceDir, cleanup.Receipt)
		if err == nil {
			err = checkWrapperSuccess(evidence)
		}
		if err == nil {
			err = checkDestroyed(evidence, r.JobID, cleanup.Attempt)
		}
		if err != nil {
			cleanup.Confirmed = false
			return &cleanup, fmt.Errorf("prior cleanup receipt cannot confirm removal: %w", err)
		}
	}
	return &cleanup, nil
}

func checkDestroyed(dir, id string, attempt int) error {
	if attempt == 0 {
		return checkJobStopped(dir, id)
	}
	var receipt checkpointDestroyed
	if err := readJobJSON(dir, "stopped.json", &receipt); err != nil {
		return err
	}
	if receipt != (checkpointDestroyed{jobStopped: jobStopped{id, true, true}, Mode: "destroy", Attempt: attempt}) {
		return errors.New("destroy did not confirm fenced quiescence and removal of the exact job's resources")
	}
	return nil
}

func validJobStopName(name string) bool {
	suffix, ok := strings.CutPrefix(name, "stop-")
	return ok && validCheckpointToken(suffix)
}

func jobEvidenceDirectory(parent, name string) (string, error) {
	dir, err := confinedPath(parent, name)
	if err != nil || dir != filepath.Join(parent, name) {
		return "", fmt.Errorf("unexpected evidence path %q", name)
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("missing evidence directory %q", name)
	}
	return dir, nil
}

func checkWrapperSuccess(dir string) error {
	var status jobProcessStatus
	if err := readJobJSON(dir, "exit.json", &status); err != nil {
		return err
	}
	if !status.successful() {
		return errors.New("operation wrapper did not record a successful exit")
	}
	return nil
}

func (r jobExecution) legacyRemoved() bool {
	if r.Stage != "finished" || r.CleanupPending {
		return false
	}
	dir, err := jobEvidenceDirectory(r.EvidenceDir, "stop")
	return err == nil && checkWrapperSuccess(dir) == nil && checkJobStopped(dir, r.JobID) == nil
}
