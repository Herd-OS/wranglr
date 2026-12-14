package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
)

func recoverJob(ctx context.Context, dir string, outcome jobOutcome, command string) (jobOutcome, error) {
	if err := requireAbsent(dir, jobRecordFile); err == nil {
		hasHandoff := requireAbsent(dir, handoffFile) != nil
		var approved approvedPlan
		var sealErr error
		if hasHandoff {
			approved, sealErr = readSealedJob(dir)
		}
		if sealErr == nil && approved.isLocalReviewRepair() {
			origin := filepath.Join(filepath.Dir(dir), approved.Repair.OriginalJob)
			r, err := approved.readOneOffClaim(origin)
			if err = errors.Join(err, checkContinuationTemps(origin), checkRecordTemps(dir)); err != nil {
				return blockedRecovery(outcome, err)
			}
			if r.Claim != "" {
				if r.Claim != handoffDigest(approved) {
					return blockedRecovery(outcome, errors.New("the spent local repair claim differs from the sealed handoff"))
				}
				outcome.Outcome, outcome.BoundaryState = "spent_unresolved", "unknown"
				outcome.Reason = "the durable local repair claim has no execution record"
				outcome.NextAction = "reconcile the claimed local repair without running another writer"
				outcome.Kind, outcome.CleanupPending = "implementation", true
				if command == "resume" {
					return outcome, errors.New("the claimed local repair cannot resume")
				}
				return outcome, nil
			}
		}
		if err := checkPreviousJob(dir, &outcome); err != nil {
			return outcome, err
		}
		if _, err := readJobPreparation(dir); err != nil {
			return blockedRecovery(outcome, err)
		}
		outcome.Outcome, outcome.BoundaryState, outcome.NextAction = "unused", "no_execution", "run the job after sealing approval"
		outcome.EvidenceDir = dir
		if hasHandoff {
			if sealErr != nil {
				return blockedRecovery(outcome, sealErr)
			}
			outcome.Consumption = &approved.Approval.Consumption
			remaining := approved.remainingSeconds()
			outcome.RemainingSeconds = &remaining
		}
		if command == "resume" {
			return outcome, errors.New("only a paused checkpoint can resume")
		}
		return outcome, nil
	}
	if command == "stop" {
		return stopRecordedJob(dir, outcome)
	}

	if requireAbsent(dir, filepath.Join(jobAttemptDir, jobPreservationDir)) != nil {
		summary, err := inspectPreservation(ctx, dir, outcome)
		if command == "resume" {
			err = errors.Join(err, errors.New("preservation evidence prevents resume"))
		}
		return summary, err
	}

	var record jobExecution
	if err := readJobJSON(dir, jobRecordFile, &record); err != nil {
		return blockedRecovery(outcome, err)
	}
	if record.Version == implementationRecordVersion {
		return record.recoverImplementation(ctx, dir, outcome, command)
	}
	if !record.validPrior(outcome) {
		return blockedRecovery(outcome, errors.New("inconsistent execution record"))
	}
	cleanup, err := record.readCleanup(dir)
	if err != nil {
		return blockedRecovery(outcome, err)
	}
	if err := checkRecordTemps(dir); err != nil {
		outcome := record.summary(cleanup)
		clearSummaryTiming(&outcome, record.latestReservation())
		if outcome.BoundaryState == "quiescent_retained" {
			outcome.BoundaryState = "unknown"
		}
		return blockedRecovery(outcome, err)
	}
	if reserved, err := record.checkRecordedTiming(); err != nil {
		outcome := record.summary(cleanup)
		clearSummaryTiming(&outcome, reserved)
		if outcome.BoundaryState == "quiescent_retained" {
			outcome.BoundaryState = "unknown"
		}
		return blockedRecovery(outcome, err)
	}
	if err := record.checkRecordedEvidence(cleanup); err != nil {
		outcome := record.summary(cleanup)
		if outcome.BoundaryState == "quiescent_retained" {
			outcome.BoundaryState = "unknown"
		}
		return blockedRecovery(outcome, err)
	}
	if command == "status" {
		return record.summary(cleanup), nil
	}
	if record.Outcome != "paused" || cleanup != nil {
		return record.summary(cleanup), errors.New("only a verified paused checkpoint can resume")
	}
	return record.resumeCheckpoint(ctx, dir)
}

func blockedRecovery(outcome jobOutcome, err error) (jobOutcome, error) {
	outcome.Outcome, outcome.NextAction = "blocked", "inspect the recorded evidence and boundary"
	if outcome.BoundaryState == "" {
		outcome.BoundaryState, outcome.CleanupPending = "unknown", true
	}
	return outcome, err
}

func (r *jobExecution) resumeCheckpoint(ctx context.Context, dir string) (jobOutcome, error) {
	approved, inputs, err := r.frozenResumeInputs(ctx, dir)
	if err != nil {
		outcome := r.summary(nil)
		outcome.NextAction = "inspect the frozen approval and inputs, or stop the checkpoint"
		return outcome, fmt.Errorf("local checkpoint preflight: %w", err)
	}
	r.Outcome, r.Stage = "pending", "verify_retained"
	if err := r.save(dir); err != nil {
		return r.recordFailure(nil, fmt.Errorf("persist verification intent: %w", err))
	}
	receipt, _, err := r.retainCheckpoint(ctx, inputs.Book)
	if err != nil {
		return r.finishCheckpoint(ctx, dir, inputs.Book, "verify_retained", err)
	}
	current, err := readSealedJob(dir)
	if err == nil && handoffDigest(current) != handoffDigest(approved) {
		err = errors.New("sealed handoff changed during retained checkpoint verification")
	}
	if err := errors.Join(err, inputs.verify(r.EvidenceDir), ctx.Err()); err != nil {
		return r.finishCheckpoint(ctx, dir, inputs.Book, "verify_retained", err)
	}

	r.Checkpoint.ResumeRetainReceipt = receipt
	step, err := r.probeTurn(ctx, dir, inputs, true)
	if err == nil && ctx.Err() != nil {
		step, err = "collect", ctx.Err()
	}
	return r.finishCheckpoint(ctx, dir, inputs.Book, step, err)
}

func (r *jobExecution) frozenResumeInputs(ctx context.Context, dir string) (approvedPlan, jobInputs, error) {
	approved, err := readSealedJob(dir)
	var inputs jobInputs
	if err != nil {
		return approved, inputs, err
	}
	if handoffDigest(approved) != r.Checkpoint.HandoffSHA256 || approved.binding() != r.Binding ||
		!reflect.DeepEqual(approved.Setup, r.Setup) || !reflect.DeepEqual(approved.Limits, r.Limits) ||
		approved.Approval.Decision != r.Decision || !reflect.DeepEqual(approved.Approval.Consumption, r.CarriedConsumption) {
		return approved, inputs, errors.New("sealed handoff no longer matches recorded approval and limits")
	}
	if r.remainingCheckpointSeconds() <= 0 {
		return approved, inputs, errors.New("no approved active time remains")
	}
	inputs.Book, err = r.frozenCookbook(false)
	if err != nil {
		return approved, inputs, err
	}
	inputs.Bundle, inputs.BundleHash = filepath.Join(r.EvidenceDir, "approved.bundle"), r.BundleSHA256
	inputs.SkillDir = filepath.Join(r.EvidenceDir, "codex", "skills", executionSkillName)
	inputs.Skill = r.Skill
	if err := validateStagedSkill(r.Skill); err != nil {
		return approved, inputs, err
	}
	if err := inputs.verifyPackage(r.EvidenceDir); err != nil {
		return approved, inputs, err
	}
	data, err := os.ReadFile(filepath.Join(inputs.SkillDir, "SKILL.md"))
	if err != nil {
		return approved, inputs, err
	}
	inputs.Marker = readinessMarker(data)
	if inputs.Marker == "" {
		return approved, inputs, errors.New("frozen execution skill lacks a readiness marker")
	}
	if err := inputs.Book.prerequisites(); err != nil {
		return approved, inputs, err
	}
	if err := inputs.Book.checkApprovedReadiness(ctx, approved); err != nil {
		return approved, inputs, err
	}
	current, err := readSealedJob(dir)
	if err == nil && handoffDigest(current) != r.Checkpoint.HandoffSHA256 {
		err = errors.New("sealed handoff changed during readiness")
	}
	return approved, inputs, errors.Join(err, inputs.verify(r.EvidenceDir), ctx.Err())
}

func validateStagedSkill(skill jobSkill) error {
	if skill.Plugin != pluginID || skill.Name != executionSkillName || skill.Version == "" ||
		len(skill.Files) != 2 || skill.Files[0].Path != "SKILL.md" || skill.Files[1].Path != "agents/openai.yaml" {
		return errors.New("invalid frozen execution package identity")
	}
	return nil
}

func (r *jobExecution) retainCheckpoint(ctx context.Context, book cookbook) (string, string, error) {
	req := jobRequest{Version: jobAgreement, jobBinding: r.Binding, EvidenceDir: r.EvidenceDir,
		Mode: "retain", Attempt: 1, SessionID: r.NativeSessionID, Context: &r.Checkpoint.Context, Integrity: r.Checkpoint.Integrity}
	name := nextStopEvidence()
	dir, status, err := book.invokeJobOperation(ctx, recipeOperation{"stop", book.Config.Stop}, stopTimeout, req, filepath.Join(r.EvidenceDir, name))
	if err != nil {
		return "", "", invocationFailure(status, err)
	}
	integrity, err := checkRetained(dir, req)
	return name, integrity, err
}

func checkRetained(dir string, req jobRequest) (string, error) {
	var receipt checkpointRetained
	if err := readJobJSON(dir, "stopped.json", &receipt); err != nil {
		return "", corruptEvidence(err)
	}
	if receipt.JobID != req.JobID || !receipt.Quiescent || receipt.Removed == nil || *receipt.Removed ||
		receipt.Mode != "retain" || receipt.Attempt != 1 || receipt.ClosedThrough != 1 ||
		!receipt.ServicesGone || !receipt.AuthGone || receipt.SessionID != req.SessionID ||
		receipt.Context == nil || *receipt.Context != *req.Context || strings.TrimSpace(receipt.Integrity) == "" ||
		req.Integrity != "" && receipt.Integrity != req.Integrity {
		return "", fmt.Errorf("%w: retain did not fence the exact saved context and remove owned services and copied auth", contradictoryEvidence)
	}
	return receipt.Integrity, nil
}

func (r *jobExecution) finishCheckpoint(ctx context.Context, dir string, book cookbook, step string, failure error) (jobOutcome, error) {
	stopErr := r.destroyJob(context.Background(), dir, book, nextStopEvidence(), nil)
	r.CleanupPending = stopErr != nil
	if failure == nil && ctx.Err() != nil {
		step, failure = "stop", ctx.Err()
	}
	if failure == nil && stopErr != nil {
		step = "stop"
	}
	r.FailedStep, r.Stage = step, "finished"
	switch {
	case stopErr != nil:
		r.Outcome = "ambiguous"
	case errors.Is(failure, context.DeadlineExceeded):
		r.Outcome = "timed_out"
	case errors.Is(failure, context.Canceled):
		r.Outcome = "interrupted"
	case errors.Is(failure, contradictoryEvidence):
		r.Outcome = "ambiguous"
	case failure != nil:
		r.Outcome = "failed"
	default:
		r.Outcome, r.FailedStep = "completed", ""
	}
	err := errors.Join(failure, stopErr)
	if err != nil {
		r.Diagnostic = err.Error()
	}
	if writeErr := r.publish(dir); writeErr != nil {
		return r.recordFailure(err, writeErr)
	}
	cleanup, readErr := r.readCleanup(dir)
	return r.summary(cleanup), errors.Join(err, readErr)
}

func nextStopEvidence() string {
	var suffix [12]byte
	rand.Read(suffix[:])
	return "stop-" + hex.EncodeToString(suffix[:])
}

func digestEvidence(dir string) (string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	var files []fileIdentity
	err = fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("unexpected evidence file type at %s", path)
		}
		file, err := identifyFile(root, path, nil)
		files = append(files, file)
		return err
	})
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(files)
	return digestBytes(data), err
}

func clearSummaryTiming(out *jobOutcome, reserved int64) {
	out.Consumption.ActiveSeconds, out.RemainingSeconds = nil, nil
	out.ReservedSeconds = max(out.ReservedSeconds, reserved)
}

func (r jobExecution) latestReservation() int64 {
	if r.Checkpoint != nil && len(r.Checkpoint.Attempts) > 0 {
		return r.Checkpoint.Attempts[len(r.Checkpoint.Attempts)-1].ReservedSeconds
	}
	return r.TurnLimitSeconds
}

func (r jobExecution) checkRecordedTiming() (int64, error) {
	if r.Version == 1 {
		if r.ElapsedActiveSeconds == nil {
			return 0, nil
		}
		dir, err := jobEvidenceDirectory(r.EvidenceDir, "turn")
		if err != nil {
			return r.TurnLimitSeconds, err
		}
		var status jobProcessStatus
		if err := readJobJSON(dir, "exit.json", &status); err != nil {
			return r.TurnLimitSeconds, err
		}
		accounting := r
		if r.Prepared == nil || !status.Started || status.TimedOut || status.Interrupted ||
			checkJobTurn(dir, *r.Prepared, status, &accounting) != nil ||
			*accounting.ElapsedActiveSeconds != *r.ElapsedActiveSeconds {
			return r.TurnLimitSeconds, errors.New("recorded readiness timing cannot be verified")
		}
		return 0, nil
	}
	for _, attempt := range r.Checkpoint.Attempts {
		if attempt.ElapsedSeconds == nil {
			continue
		}
		relative := filepath.Join(filepath.Base(r.attemptPath(attempt.Ordinal)), "turn")
		dir, err := jobEvidenceDirectory(r.EvidenceDir, relative)
		if err != nil {
			return attempt.ReservedSeconds, err
		}
		digest, err := digestTurnTiming(dir)
		if err != nil || digest != attempt.TimingSHA256 {
			return attempt.ReservedSeconds, fmt.Errorf("recorded native timing for attempt %d changed or is unreadable", attempt.Ordinal)
		}
		var status jobProcessStatus
		if err := readJobJSON(dir, "exit.json", &status); err != nil {
			return attempt.ReservedSeconds, err
		}
		if r.Prepared == nil || !status.Started || status.TimedOut || status.Interrupted {
			return attempt.ReservedSeconds, contradictoryEvidence
		}
		req := jobRequest{Mode: attempt.Kind, Attempt: attempt.Ordinal}
		if attempt.Ordinal == 2 {
			req.Integrity = r.Checkpoint.Integrity
		}
		elapsed, err := r.readProbeTiming(dir, req, status, attempt.ReservedSeconds)
		if err != nil || elapsed != *attempt.ElapsedSeconds {
			return attempt.ReservedSeconds, errors.Join(contradictoryEvidence, err)
		}
	}
	return 0, nil
}

func (r jobExecution) checkRecordedEvidence(cleanup *jobCleanup) error {
	if r.Version == 1 {
		if r.Outcome == "ready" {
			return r.checkLegacyReadiness()
		}
		return nil
	}
	for _, attempt := range r.Checkpoint.Attempts {
		if attempt.EvidenceSHA256 == "" {
			continue
		}
		name := filepath.Base(r.attemptPath(attempt.Ordinal))
		dir, err := jobEvidenceDirectory(r.EvidenceDir, name)
		if err != nil {
			return err
		}
		digest, err := digestEvidence(dir)
		if err != nil || digest != attempt.EvidenceSHA256 {
			return fmt.Errorf("recorded evidence for %s changed or is unreadable", name)
		}
		if err := r.checkRecordedProbe(dir, attempt); err != nil {
			return err
		}
	}
	if r.Stage == "finished" && !r.CleanupPending && (cleanup == nil || !cleanup.Confirmed) {
		return errors.New("terminal checkpoint is missing confirmed removal evidence")
	}
	if r.Outcome == "completed" {
		return errors.Join(r.checkRecordedRetain(r.Checkpoint.RetainReceipt), r.checkRecordedRetain(r.Checkpoint.ResumeRetainReceipt))
	}
	if r.Outcome != "paused" || cleanup != nil {
		return nil
	}
	if err := requireAbsent(r.EvidenceDir, "attempt-2"); err != nil {
		return errors.New("orphaned continuation artifacts")
	}
	entries, err := os.ReadDir(r.EvidenceDir)
	if err != nil {
		return err
	}
	allowed := []string{"attempt-1", "approved.bundle", "cookbook", "codex", "plugin.json", r.Checkpoint.RetainReceipt}
	for _, entry := range entries {
		if !slices.Contains(allowed, entry.Name()) {
			return errors.New("orphaned checkpoint artifacts")
		}
	}
	return r.checkRecordedRetain(r.Checkpoint.RetainReceipt)
}

func (r jobExecution) checkRecordedRetain(name string) error {
	dir, err := jobEvidenceDirectory(r.EvidenceDir, name)
	if err != nil {
		return err
	}
	if err := checkWrapperSuccess(dir); err != nil {
		return err
	}
	req := jobRequest{jobBinding: r.Binding, SessionID: r.NativeSessionID, Context: &r.Checkpoint.Context, Integrity: r.Checkpoint.Integrity}
	_, err = checkRetained(dir, req)
	return err
}

func (r jobExecution) checkRecordedProbe(dir string, attempt checkpointAttempt) error {
	if r.Prepared == nil || !r.Checkpoint.Context.valid() || !sessionPattern.MatchString(r.NativeSessionID) {
		return contradictoryEvidence
	}
	turnDir := filepath.Join(dir, "turn")
	req := jobRequest{Mode: attempt.Kind, Attempt: attempt.Ordinal}
	_, rootErr := checkProbeRoot(turnDir, r.NativeSessionID)
	result, resultErr := r.readProbeResult(turnDir, "")
	return errors.Join(rootErr, checkWrapperSuccess(turnDir), resultErr,
		r.checkProbeCollection(filepath.Join(dir, "collect"), req, result))
}

func (r jobExecution) checkLegacyReadiness() error {
	for _, name := range []string{"prepare", "turn", "collect", "stop"} {
		dir, err := jobEvidenceDirectory(r.EvidenceDir, name)
		if err != nil {
			return err
		}
		if err := checkWrapperSuccess(dir); err != nil {
			return err
		}
	}
	if !r.legacyRemoved() {
		return errors.New("missing or invalid original cleanup evidence")
	}
	prepare, turn, collect := filepath.Join(r.EvidenceDir, "prepare"), filepath.Join(r.EvidenceDir, "turn"), filepath.Join(r.EvidenceDir, "collect")
	var prepared jobPrepared
	var status jobProcessStatus
	var result jobResult
	if err := errors.Join(readJobJSON(prepare, "prepared.json", &prepared), readJobJSON(turn, "exit.json", &status),
		readJobJSON(turn, "result.json", &result)); err != nil {
		return err
	}
	if !reflect.DeepEqual(&prepared, r.Prepared) || !result.Ready || result.SpecSHA256 != r.Binding.SpecSHA256 || result.Marker == "" {
		return contradictoryEvidence
	}
	accounting := r
	root, err := readNativeEvents(turn, true)
	if err != nil || root != r.NativeSessionID {
		return errors.Join(contradictoryEvidence, err)
	}
	if err := checkJobTurn(turn, prepared, status, &accounting); err != nil || *accounting.ElapsedActiveSeconds != *r.ElapsedActiveSeconds {
		return errors.Join(contradictoryEvidence, err)
	}
	return checkJobCollected(collect, prepared, result)
}
