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
	if err := record.verifyLocalStopClaim(dir); err != nil {
		return blockedRecovery(outcome, err)
	}
	cleanup, err := record.readCleanup(dir)
	if cleanup == nil && err != nil {
		if record.Version != implementationRecordVersion {
			return blockedRecovery(outcome, err)
		}
		// An all-attempt fence can safely replace damaged cleanup accounting
		// after independently checking the recorded binding and stop inputs.
		cleanup = &jobCleanup{}
	}
	if cleanup != nil && cleanup.Confirmed || cleanup == nil && record.Version == 1 && record.legacyRemoved() {
		return record.stopSummary(dir, cleanup), nil
	}
	book, err := record.frozenCookbook(true)
	if err != nil {
		summary := record.summary
		if record.Version == implementationRecordVersion {
			summary = func(cleanup *jobCleanup) jobOutcome { return record.stopSummary(dir, cleanup) }
		}
		return blockedRecovery(summary(cleanup), fmt.Errorf("cannot verify stop inputs; %s: %w", record.inspectBoundary("job resources"), err))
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
	if r.Version == implementationRecordVersion {
		out := jobOutcome{
			jobRecordedOutcome: jobRecordedOutcome{
				JobID: r.Binding.JobID, EvidenceDir: r.EvidenceDir, Outcome: "ambiguous", CleanupPending: true,
			},
			Kind: "implementation", BoundaryState: "unknown", NextAction: "inspect the exact boundary and retry stop",
		}
		if cleanup != nil && cleanup.Confirmed {
			out.Outcome, out.BoundaryState, out.CleanupPending = "stopped", "removed", false
			out.NextAction = "inspect the saved job evidence"
		}
		return out
	}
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
		Outcome           json.RawMessage `json:"outcome"`
		CleanupPending    json.RawMessage `json:"cleanup_pending"`
		EvidenceDir       string          `json:"evidence_dir"`
		Stage             json.RawMessage `json:"stage"`
		CookbookDir       string          `json:"cookbook_dir"`
		CookbookAgreement int             `json:"cookbook_agreement"`
		Binding           json.RawMessage `json:"binding"`
		Setup             struct {
			Version            int
			Cookbook, Boundary string
			Files              []json.RawMessage
		} `json:"setup"`
		Checkpoint json.RawMessage `json:"checkpoint"`
	}
	if err := json.Unmarshal(data, &authority); err != nil {
		return jobExecution{}, err
	}
	err := uniqueJSONKeys(json.NewDecoder(bytes.NewReader(data)))
	record := jobExecution{Version: authority.Version,
		Setup:       verification{Version: authority.Setup.Version, Cookbook: authority.Setup.Cookbook, Boundary: authority.Setup.Boundary},
		CookbookDir: authority.CookbookDir, CookbookAgreement: authority.CookbookAgreement,
		jobRecordedOutcome: jobRecordedOutcome{JobID: authority.JobID, EvidenceDir: authority.EvidenceDir, CleanupPending: true}}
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
	if record.Version == implementationRecordVersion {
		return record, err
	}
	var pending *bool
	if len(authority.CleanupPending) != 0 {
		err = errors.Join(err, json.Unmarshal(authority.CleanupPending, &pending))
	}
	record.CleanupPending = pending == nil || *pending
	if len(authority.Outcome) != 0 {
		err = errors.Join(err, json.Unmarshal(authority.Outcome, &record.Outcome))
	}
	if len(authority.Stage) != 0 {
		err = errors.Join(err, json.Unmarshal(authority.Stage, &record.Stage))
	}
	if len(authority.Checkpoint) != 0 {
		var checkpoint *struct {
			Attempts []struct {
				Kind    string `json:"kind"`
				Ordinal int    `json:"ordinal"`
			} `json:"attempts"`
		}
		err = errors.Join(err, json.Unmarshal(authority.Checkpoint, &checkpoint))
		if checkpoint != nil {
			record.Checkpoint = &checkpointExecution{}
			for _, attempt := range checkpoint.Attempts {
				record.Checkpoint.Attempts = append(record.Checkpoint.Attempts, checkpointAttempt{Kind: attempt.Kind, Ordinal: attempt.Ordinal})
			}
		}
	}
	return record, err
}

func (r jobExecution) frozenCookbook(stopOnly bool) (cookbook, error) {
	return r.verifyFrozenCookbook(stopOnly, identifyFile)
}

func (r jobExecution) verifyFrozenCookbook(stopOnly bool, identify inputIdentifier) (cookbook, error) {
	base, err := jobEvidenceDirectory(r.EvidenceDir, "cookbook")
	if err != nil || base != r.CookbookDir || !filepath.IsAbs(r.Setup.Cookbook) {
		return cookbook{}, errors.New("unexpected frozen cookbook directory")
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return cookbook{}, err
	}
	defer root.Close()
	conf, config, err := r.frozenCookbookConfig(root, identify)
	if err != nil {
		return cookbook{}, err
	}
	if conf.Version != jobAgreement || conf.Boundary != r.Setup.Boundary ||
		(r.Version == 2 && !conf.checkpointEnabled()) || (r.Version == implementationRecordVersion && !conf.implementationEnabled()) || (!stopOnly && !slices.Equal(conf.Prerequisites, r.Setup.Prerequisites)) {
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
			if err := file.verifyWith(root, identify); err != nil {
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

func (r jobExecution) frozenCookbookConfig(root *os.Root, identify inputIdentifier) (cookbookConfig, fileIdentity, error) {
	base := root.Name()
	config, err := r.frozenIdentity(base, "wranglr.toml")
	if err != nil {
		return cookbookConfig{}, fileIdentity{}, err
	}
	data, err := readFile(root, config.Path)
	if err != nil {
		return cookbookConfig{}, fileIdentity{}, err
	}
	actual, err := identify(root, config.Path, data)
	if err != nil || actual != config {
		return cookbookConfig{}, fileIdentity{}, errors.New("frozen configuration differs from verified configuration")
	}
	conf, err := parseCookbookConfig(data)
	if err != nil {
		return cookbookConfig{}, fileIdentity{}, err
	}
	if conf.Runner != r.Setup.Runner {
		return cookbookConfig{}, fileIdentity{}, errors.New("frozen runner identity differs from the verified selection")
	}
	return conf, config, nil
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
	if r.Version == implementationRecordVersion {
		attempt = 0
	}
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
	req := r.destructionRequest(intent.Attempt, book.Config.ImplementationReviews)
	evidence, status, err := book.invokeJobOperation(ctx, recipeOperation{"stop", book.Config.Stop}, stopTimeout, req, filepath.Join(r.EvidenceDir, name))
	if err != nil {
		return fmt.Errorf("cleanup unconfirmed; %s: %w", r.inspectBoundary("job execution and resources"), invocationFailure(status, err))
	}
	if err := r.verifyDestruction(evidence, intent.Attempt, identifyFile); err != nil {
		return fmt.Errorf("cleanup unconfirmed; %s: %w", r.inspectBoundary("job execution and resources"), err)
	}
	intent.Confirmed = true
	return publishJobJSON(dir, jobCleanupFile, jobCleanupTemp, intent)
}

func (r jobExecution) destructionRequest(attempt int, reviewFence bool) jobRequest {
	req := jobRequest{Version: jobAgreement, jobBinding: r.Binding, EvidenceDir: r.EvidenceDir}
	if r.Version == implementationRecordVersion {
		req.Mode, req.ReviewFence = "implementation_destroy", reviewFence
	} else if attempt != 0 {
		req.Mode, req.Attempt = "destroy", attempt
	}
	return req
}

func (r jobExecution) readCleanup(dir string) (*jobCleanup, error) {
	return r.readCleanupWith(dir, identifyFile)
}

func (r jobExecution) readCleanupWith(dir string, identify inputIdentifier) (*jobCleanup, error) {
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
	if cleanup.Version != 1 || cleanup.Binding != r.Binding || !r.validCleanupAttempt(cleanup.Attempt) ||
		(cleanup.Receipt != "stop" && !validJobStopName(cleanup.Receipt)) ||
		(r.Version != 1 && cleanup.Receipt == "stop") {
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
			err = r.verifyDestruction(evidence, cleanup.Attempt, identify)
		}
		if err != nil {
			cleanup.Confirmed = false
			return &cleanup, fmt.Errorf("prior cleanup receipt cannot confirm removal: %w", err)
		}
	}
	return &cleanup, nil
}

func (r jobExecution) validCleanupAttempt(attempt int) bool {
	if r.Version == implementationRecordVersion {
		return attempt == 0
	}
	return attempt >= r.latestAttempt() && attempt <= 2 && (r.Version != 1 || attempt == 0)
}

func (r jobExecution) verifyDestruction(dir string, attempt int, identify inputIdentifier) error {
	if r.Version != implementationRecordVersion {
		return checkDestroyed(dir, r.JobID, attempt)
	}
	var receipt implementationDestroyed
	if err := readImplementationJSON(dir, "stopped.json", &receipt); err != nil {
		return err
	}
	if receipt.jobStopped != (jobStopped{r.JobID, true, true}) ||
		receipt.Mode != "implementation_destroy" || !receipt.Fenced {
		return errors.New("implementation destroy did not confirm permanent fencing, quiescence and removal")
	}
	if !receipt.ReviewsRemoved {
		root, err := os.OpenRoot(r.CookbookDir)
		if err != nil {
			return err
		}
		defer root.Close()
		config, _, err := r.frozenCookbookConfig(root, identify)
		if err != nil {
			return err
		}
		if config.ImplementationReviews {
			return errors.New("implementation destroy did not confirm review resource removal")
		}
	}
	return nil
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
