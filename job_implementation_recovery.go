package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
)

func (r *jobExecution) finishImplementation(ctx context.Context, dir string, book cookbook, step, outcome string, failure error) (jobOutcome, error) {
	attempt := &r.Implementation.Attempts[len(r.Implementation.Attempts)-1]
	var cleanup *jobCleanup
	// A verified collection already established no work remained solely in
	// the boundary. For other results, obtain a non-destructive observation.
	canDestroy := outcome != "repair_pending" && outcome != "ambiguous" && r.Stage == "collect" && attempt.CollectionSHA256 != ""
	canDestroy = canDestroy || reviewOutcome(outcome) || outcome == resolutionDone
	if step == "review" && r.managedDirectReview() && !canDestroy {
		verify, cancel := context.WithTimeout(context.Background(), operationTimeout)
		collect := filepath.Join(r.implementationAttemptDir(len(r.Implementation.Attempts)), "collect")
		receipt, err := readCollectionReceipt(collect)
		if err == nil {
			_, _, err = r.reviewCollection(verify, len(r.Implementation.Attempts), receipt)
		}
		cancel()
		canDestroy = err == nil
		if err != nil {
			failure = errors.Join(failure, fmt.Errorf("validated collection changed before review cleanup: %w", err))
		}
	}
	cleanupFailed := false
	if (outcome == "ready" || outcome == "repair_pending") && ctx.Err() != nil {
		outcome, failure = "interrupted", ctx.Err()
	}
	if outcome == "repair_pending" {
		_, hash, err := r.retainImplementation(context.Background(), book, "retain", "")
		switch {
		case err != nil:
			outcome, cleanupFailed = "ambiguous", true
			failure = errors.Join(failure, fmt.Errorf("implementation retention unconfirmed: %w", err))
		case ctx.Err() != nil:
			attempt.RetainSHA256 = hash
			outcome, failure = "interrupted", ctx.Err()
		default:
			attempt.RetainSHA256 = hash
		}
	}
	if step == "resolution" && !canDestroy {
		if err := r.recheckResolution(ctx, dir, outcome, nil); err != nil {
			r.Implementation.TerminalRetainPreserve = true
			failure = errors.Join(failure, fmt.Errorf("published collection or resolution evidence could not be reverified: %w", err))
			if err := r.save(dir); err != nil {
				outcome, cleanupFailed = "ambiguous", true
				failure = errors.Join(failure, err)
			}
		}
	}
	if !canDestroy && outcome != "repair_pending" && !cleanupFailed {
		receipt, hash, err := r.retainImplementation(context.Background(), book, "terminal-retain", "")
		if err != nil {
			outcome, cleanupFailed = "ambiguous", true
			failure = errors.Join(failure, fmt.Errorf("implementation retention unconfirmed: %w", err))
		} else {
			r.Implementation.TerminalRetainSHA256 = hash
			canDestroy = !*receipt.SandboxWork
			if step == "resolution" && canDestroy {
				if err := r.recheckResolution(ctx, dir, outcome, nil); err != nil {
					canDestroy = false
					failure = errors.Join(failure, fmt.Errorf("preserved candidate after retention evidence changed: %w", err))
				}
			}
		}
	}
	if canDestroy {
		err := r.destroyJob(context.Background(), dir, book, nextStopEvidence(), nil)
		cleanup, _ = r.readCleanup(dir)
		if err != nil || cleanup == nil || !cleanup.Confirmed {
			outcome, cleanupFailed = "ambiguous", true
			failure = errors.Join(failure, err, errors.New("implementation resource removal is unconfirmed"))
		}
	}
	if outcome == resolutionDone {
		if err := r.recheckResolution(ctx, dir, outcome, cleanup); err != nil {
			outcome, failure = resolutionBlocked, fmt.Errorf("resolution evidence did not verify after cleanup: %w", err)
		}
	}
	r.Implementation.BoundaryDisposition = "unknown"
	if cleanup != nil && cleanup.Confirmed {
		r.Implementation.BoundaryDisposition = "removed"
	} else if !cleanupFailed {
		r.Implementation.BoundaryDisposition = "quiescent_retained"
	}
	r.Stage, r.Outcome, r.FailedStep, r.CleanupPending = "finished", outcome, step, cleanupFailed
	if failure != nil {
		r.Diagnostic = failure.Error()
	}
	if err := r.publish(dir); err != nil {
		return r.recordFailure(failure, err)
	}
	return r.implementationSummary(cleanup), failure
}

func (r jobExecution) retainImplementation(ctx context.Context, book cookbook, operation, integrity string) (implementationRetained, string, error) {
	ordinal := len(r.Implementation.Attempts)
	req := r.implementationRetainRequest(ordinal, operation, integrity)
	parent, err := r.openImplementationAttempt(ordinal)
	if err != nil {
		return implementationRetained{}, "", err
	}
	dir, status, err := book.invokeJobOperation(ctx, recipeOperation{"stop", book.Config.Stop}, stopTimeout, req, filepath.Join(parent, operation))
	if err != nil {
		return implementationRetained{}, "", invocationFailure(status, err)
	}
	return r.verifyImplementationRetain(ctx, dir, req)
}

func (r jobExecution) implementationRetainRequest(ordinal int, operation, integrity string) jobRequest {
	mode := "implementation_retain"
	if operation == "recheck" {
		mode = "implementation_recheck"
	}
	attempt := r.Implementation.Attempts[ordinal-1]
	req := r.implementationRequest(ordinal)
	req.Mode, req.SessionID, req.Integrity = mode, r.NativeSessionID, integrity
	req.Implementation.Head = attempt.Candidate
	if operation == "terminal-retain" {
		// Terminal retention requires only the job-owned cleanup facts. Send
		// a candidate when it is already durable, to help establish whether
		// edits would be lost on destroy.
		req.SessionID = ""
		req.ReviewFence = r.Implementation.ReviewsEnabled
		req.Implementation.Context = nil
		if r.Implementation.TerminalRetainPreserve {
			req.Implementation.Head = ""
			return req
		}
		if attempt.Resolution != nil && attempt.Resolution.Collection != nil && attempt.Resolution.Collection.Candidate != "" {
			req.Implementation.Head = attempt.Resolution.Collection.Candidate
		}
		if attempt.Candidate == "" {
			req.Implementation.Head = r.implementationRequest(ordinal).Implementation.Head
		}
	}
	return req
}

func (r jobExecution) verifyImplementationRetain(ctx context.Context, dir string, req jobRequest) (implementationRetained, string, error) {
	var evidence implementationRetained
	if err := checkWrapperSuccess(dir); err != nil {
		return evidence, "", err
	}
	if err := readImplementationJSON(dir, "stopped.json", &evidence); err != nil {
		return evidence, "", err
	}
	if req.Resolution == nil && evidence.Resolution != nil || evidence.JobID != req.JobID || evidence.Mode != req.Mode || evidence.Attempt != req.Attempt ||
		evidence.ClosedThrough != req.Attempt || !evidence.Quiescent || !evidence.ServicesGone ||
		!evidence.AuthGone || req.ReviewFence && !evidence.ReviewsRemoved || evidence.PermanentlyFenced == nil || *evidence.PermanentlyFenced != (req.SessionID == "") || evidence.Removed == nil || *evidence.Removed || evidence.SandboxWork == nil {
		return evidence, "", errors.New("retain did not confirm the job fence, quiescence, auth removal and preservation")
	}
	if req.SessionID == "" && req.Implementation.Head == "" && !*evidence.SandboxWork {
		return evidence, "", errors.New("terminal retention did not confirm preservation of unverified work")
	}
	if req.SessionID != "" {
		if evidence.Observation == nil || *evidence.Observation != r.Implementation.Prepared.jobObservation ||
			evidence.Context == nil || *evidence.Context != *req.Implementation.Context ||
			evidence.Root != req.SessionID || evidence.Candidate != req.Implementation.Head ||
			evidence.Codex != req.Codex || !reflect.DeepEqual(evidence.Skill, req.Skill) ||
			!proposalDigest.MatchString(evidence.Integrity) || req.Integrity != "" && req.Integrity != evidence.Integrity ||
			*evidence.SandboxWork {
			return evidence, "", errors.New("retained repair candidate, root or private context could not be verified")
		}
	}
	digest, err := implementationEvidenceDigest(ctx, dir, "invocation.json", "exit.json", "stopped.json")
	return evidence, digest, err
}

func (r jobExecution) implementationSummary(cleanup *jobCleanup) jobOutcome {
	out := jobOutcome{jobRecordedOutcome: r.jobRecordedOutcome, Kind: "implementation", CurrentStage: r.Stage,
		BoundaryState: "unknown", Reason: r.Diagnostic, NextAction: "inspect the job evidence and recorded boundary"}
	out.CleanupPending = true
	if cleanup != nil && cleanup.Confirmed {
		out.CleanupPending, out.BoundaryState = false, "removed"
	}
	if r.Implementation == nil || len(r.Implementation.Attempts) == 0 {
		return out
	}
	last := len(r.Implementation.Attempts)
	a := r.Implementation.Attempts[last-1]
	out.LastAttempt, out.AttemptKind = last, "implement"
	if last > 1 {
		out.AttemptKind = "repair"
	}
	corrections := last - 1
	if r.Implementation.FinalRepair != nil {
		out.ValidationRepairAttempted = true
		out.AttemptKind = validationRepairMode
	}
	if last == 2 && r.canRepairValidation() {
		out.AttemptKind = validationRepairMode
		out.ValidationRepairAttempted = true
		corrections = 0
	}
	out.ValidationCorrections, out.Candidate, out.Validation = &corrections, a.Candidate, a.Validation
	if r.Implementation.StagesSHA256 != "" {
		out.Focused = a.Validation
		out.Final = "pending"
	}
	if cleanup == nil && r.Implementation.BoundaryDisposition == "quiescent_retained" &&
		!r.CleanupPending && r.Stage == "finished" {
		out.CleanupPending, out.BoundaryState = false, "quiescent_retained"
		out.NextAction = "inspect the retained work; discard sandbox-only work only by explicit decision"
	}
	if r.Implementation.ReviewsEnabled {
		r.summarizeReviews(&out, a)
		if out.BoundaryState == "unknown" {
			out.NextAction = r.inspectBoundary("the saved execution and job-owned resources") + "; use job stop --preserve for explicit terminal preservation"
		}
	}
	if r.Implementation.ResolutionEnabled {
		r.summarizeResolution(&out, a)
	}
	if (r.Outcome == "ready" || reviewOutcome(r.Outcome) || r.Outcome == resolutionDone) && out.BoundaryState == "removed" {
		out.NextAction = "inspect the verified local candidate and validation evidence"
	}
	if r.Outcome == "repair_pending" && out.BoundaryState == "quiescent_retained" {
		out.NextAction = "recheck approval and pending decisions before job resume for one bounded validation correction"
	}
	remaining, reserved := r.implementationBalance()
	out.Consumption = &planningConsumption{Corrections: r.CarriedConsumption.Corrections}
	if reserved == 0 && remaining >= 0 && r.Limits.ActiveSeconds != nil && r.CarriedConsumption.ActiveSeconds != nil {
		active := *r.Limits.ActiveSeconds - remaining
		out.Consumption.ActiveSeconds, out.RemainingSeconds = &active, &remaining
	}
	out.ReservedSeconds = reserved
	return out
}

func (r *jobExecution) recoverImplementation(ctx context.Context, dir string, expected jobOutcome, command string) (jobOutcome, error) {
	if !r.validAuthority(expected) {
		return blockedRecovery(expected, errors.New("invalid implementation job binding"))
	}
	cleanup, cleanupErr := r.readCleanup(dir)
	return r.recoverImplementationWithCleanup(ctx, dir, expected, command, cleanup, cleanupErr)
}

func (r *jobExecution) recoverImplementationWithCleanup(ctx context.Context, dir string, expected jobOutcome, command string, cleanup *jobCleanup, cleanupErr error) (summary jobOutcome, recoveryErr error) {
	orphanedRepair := false
	if r.canRepairValidation() {
		attempts := len(r.Implementation.Attempts)
		if attempts == 1 {
			_, err := os.Lstat(r.implementationAttemptDir(2))
			orphanedRepair = !errors.Is(err, os.ErrNotExist)
		}
		expected.ValidationRepairAttempted = attempts == 2 || orphanedRepair
	}
	if cleanupErr != nil {
		if r.Implementation == nil || !r.Implementation.ReviewsEnabled {
			return blockedRecovery(expected, cleanupErr)
		}
		cleanup = nil
	}
	if err := checkRecordTemps(dir); err != nil {
		return blockedRecovery(expected, err)
	}
	if err := r.checkImplementationLedger(); err != nil {
		return blockedRecovery(expected, err)
	}
	out := r.implementationSummary(cleanup)
	pending := r.Stage != "finished" && r.Stage != "review" && r.Stage != "resolution"
	if pending || orphanedRepair {
		if expected.ValidationRepairAttempted {
			var err error
			out, err = r.pendingValidationRepair(ctx, dir, expected, out, orphanedRepair)
			if err != nil {
				return blockedRecovery(out, err)
			}
		}
		out.Outcome, out.FailedStep = "ambiguous", r.Stage
		out.Reason = "an implementation intent has no durable result; further dispatch is fenced"
		if command == "resume" {
			return out, errors.New(out.Reason)
		}
		return out, nil
	}

	var journalErr error
	approved, inputs, err := r.recordedImplementationInputsWithClaim(dir, identifyFile, func(p approvedPlan) error {
		err := p.verifyRecordedContinuationClaim()
		if command == "status" && errors.Is(err, errLocalRepairJournalConflict) {
			journalErr = err
			return nil
		}
		return err
	})
	if journalErr != nil {
		defer func() {
			if summary.Reason != "" {
				summary.Reason += "\n"
			}
			summary.Reason += journalErr.Error()
			summary.NextAction = "inspect the local repair journal and verified job evidence"
			recoveryErr = errors.Join(recoveryErr, journalErr)
		}()
	}
	if err != nil {
		return blockedRecovery(expected, err)
	}
	verifyCtx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	retained, historyErr, reviewErr := r.verifyImplementationEvidence(verifyCtx, approved, cleanup, nil)
	if historyErr != nil && (!r.Implementation.ReviewsEnabled || !errors.Is(historyErr, errImplementationRemoval)) {
		return blockedRecovery(expected, errors.Join(cleanupErr, historyErr))
	}
	if err := errors.Join(cleanupErr, historyErr, reviewErr); err != nil {
		out = r.implementationSummary(cleanup)
		out.Outcome, out.Reason = "blocked", err.Error()
		if out.Resolution != nil {
			if out.Resolution.State == "resolved" {
				out.Resolution.State = "unverified"
			}
			clearSummaryTiming(&out, out.ReservedSeconds)
		}
		return out, err
	}
	out = r.implementationSummary(cleanup)
	if r.Stage != "finished" {
		out.Outcome, out.FailedStep = "ambiguous", r.Stage
		out.Reason = "a review intent has no durable terminal result; further dispatch is fenced"
		if r.Stage == "resolution" {
			out.Reason = errResolutionPending.Error()
			if out.Resolution != nil && out.Resolution.UnresolvedEffect != "" {
				out.FailedStep = out.Resolution.UnresolvedEffect
			}
		}
		if command == "resume" {
			return out, errors.New(out.Reason)
		}
		return out, nil
	}
	if cleanup != nil && r.Outcome == "repair_pending" {
		stopped := r.stopSummary(dir, cleanup)
		if cleanup.Confirmed {
			stopped.CurrentStage, stopped.Consumption = out.CurrentStage, out.Consumption
			stopped.ValidationCorrections, stopped.Resolution = out.ValidationCorrections, out.Resolution
			stopped.RemainingSeconds, stopped.ReservedSeconds = out.RemainingSeconds, out.ReservedSeconds
		}
		out = stopped
	}
	if command == "status" {
		return out, nil
	}
	if r.Outcome != "repair_pending" || cleanup != nil {
		return out, errors.New("only a verified implementation repair_pending result can resume")
	}
	return r.resumeImplementation(ctx, dir, approved, inputs, retained.Integrity)
}

// A pending stage can contain completed observations saved before the next
// stage or the terminal result. Replay their receipts before publishing
// candidate, validation, or reconciled timing. An unverified repair keeps
// the time reserved at its last verified dispatch boundary.
func (r jobExecution) pendingValidationRepair(ctx context.Context, dir string, safe, out jobOutcome, orphaned bool) (jobOutcome, error) {
	safe.AttemptKind, safe.LastAttempt = validationRepairMode, 2
	verify, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	approved, _, err := r.recordedImplementationInputs(dir, boundedInputs(verify))
	if err != nil {
		return safe, err
	}
	if err := r.validateFailedCandidate(verify, approved); err != nil {
		return safe, err
	}
	first := r.Implementation.Attempts[0]
	safe.ReservedSeconds = *r.Limits.ActiveSeconds - *r.CarriedConsumption.ActiveSeconds - *first.TurnElapsed - *first.CheckElapsed
	if orphaned {
		if _, err := r.openImplementationAttempt(2); err != nil {
			return safe, err
		}
		safe.BoundaryState, safe.CleanupPending = out.BoundaryState, out.CleanupPending
		return safe, nil
	}
	if err := r.verifyImplementationAttempt(verify, 2, "", true, approved.Repair); err != nil {
		return safe, err
	}
	if r.Implementation.Attempts[1].CheckElapsed != nil {
		if err := r.verifyValidationBundle(verify, approved, 2); err != nil {
			return safe, err
		}
	}
	return out, nil
}

func (r *jobExecution) verifyImplementationEvidence(ctx context.Context, approved approvedPlan, cleanup *jobCleanup, delivery *deliveryImport) (implementationRetained, error, error) {
	retained, err := r.verifyImplementationHistory(ctx, approved, cleanup, delivery != nil)
	if err != nil && (!r.Implementation.ReviewsEnabled || !errors.Is(err, errImplementationRemoval)) {
		return retained, err, nil
	}
	return retained, err, r.verifyReviews(ctx, approved, cleanup, delivery)
}

func (r jobExecution) recordedImplementationInputs(dir string, identify inputIdentifier) (approvedPlan, jobInputs, error) {
	return r.recordedImplementationInputsWithClaim(dir, identify, approvedPlan.verifyRecordedContinuationClaim)
}

func (r jobExecution) recordedImplementationInputsWithClaim(dir string, identify inputIdentifier, verifyClaim func(approvedPlan) error) (approvedPlan, jobInputs, error) {
	approved, err := readSealedJob(dir)
	var inputs jobInputs
	if err != nil {
		return approved, inputs, err
	}
	if err := approved.verifySuccessor(context.Background(), r); err != nil {
		return approved, inputs, err
	}
	if handoffDigest(approved) != r.Implementation.HandoffSHA256 || approved.binding() != r.Binding ||
		!reflect.DeepEqual(approved.Setup, r.Setup) || !reflect.DeepEqual(approved.Limits, r.Limits) ||
		approved.Approval.Decision != r.Decision || !reflect.DeepEqual(approved.Approval.Consumption, r.CarriedConsumption) {
		return approved, inputs, errors.New("sealed approval differs from the recorded implementation binding")
	}
	if approved.isContinuation() {
		if err := verifyClaim(approved); err != nil {
			return approved, inputs, err
		}
	}
	repairIntent := ""
	if approved.RepairProof != nil {
		repairIntent = approved.RepairProof.IntentSHA256
	}
	if r.Implementation.RepairIntentSHA256 != repairIntent || r.Implementation.LocalReviewRepair != approved.isLocalReviewRepair() {
		return approved, inputs, errors.New("implementation lacks its sealed repair dispatch binding")
	}
	inputs.Book, err = r.verifyFrozenCookbook(false, identify)
	if err != nil {
		return approved, inputs, err
	}
	if approved.checkStages(inputs.Book.Config) != nil || approved.stageDigest() != r.Implementation.StagesSHA256 || inputs.Book.Config.ImplementationReviews != r.Implementation.ReviewsEnabled ||
		inputs.Book.Config.ImplementationReviewResolution != r.Implementation.ResolutionEnabled {
		return approved, inputs, errors.New("frozen review selection differs from the implementation record")
	}
	if approved.usesPreDraftChecks() {
		if err := approved.checkPreDraftRunner(inputs.Book, r.Implementation.Checks); err != nil {
			return approved, inputs, err
		}
	}
	inputs.Bundle, inputs.BundleHash = filepath.Join(r.EvidenceDir, "approved.bundle"), r.BundleSHA256
	inputs.SkillDir, inputs.Skill = filepath.Join(r.EvidenceDir, "codex", "skills", executionSkillName), r.Skill
	if err := validateStagedSkill(r.Skill); err != nil {
		return approved, inputs, err
	}
	return approved, inputs, errors.Join(inputs.verifyPackageWith(r.EvidenceDir, identify),
		verifyStagedImplementationRole(r.EvidenceDir, r.Implementation.Role, r.Implementation.ResolutionEnabled, true, identify),
		checkImplementationPlan(inputs.Book.Config, approved.RequiredChecks, r.Implementation.Checks))
}

func (r *jobExecution) resumeImplementation(ctx context.Context, dir string, approved approvedPlan, inputs jobInputs, integrity string) (jobOutcome, error) {
	out := r.implementationSummary(nil)
	if inputs.Book.Config.Runner == composeRunner {
		return blockedRecovery(out, errors.New("managed Compose refuses writer resume"))
	}
	if approved.revalidationOnly() {
		return blockedRecovery(out, errors.New("revalidation-only cannot reopen the candidate for a correction"))
	}
	if err := approved.repairAdmission(false); err != nil {
		return blockedRecovery(out, err)
	}
	if err := approved.checkSealedCheckout(); err != nil {
		return blockedRecovery(out, err)
	}
	if _, err := approved.currentCookbook(); err != nil {
		return blockedRecovery(out, err)
	}
	if r.Implementation.ReviewsEnabled {
		if err := verifyReviewAssets(r.EvidenceDir, r.Implementation.ResolutionEnabled); err != nil {
			return blockedRecovery(out, err)
		}
	}
	if err := checkJobReadiness(ctx, dir, r.EvidenceDir, approved, inputs); err != nil {
		return blockedRecovery(out, err)
	}
	r.Stage, r.Outcome, r.CleanupPending, r.Diagnostic = "verify_retained", "pending", true, ""
	r.Implementation.BoundaryDisposition = ""
	if err := r.save(dir); err != nil {
		return r.recordFailure(nil, fmt.Errorf("persist retained verification intent: %w", err))
	}
	_, hash, err := r.retainImplementation(ctx, inputs.Book, "recheck", integrity)
	if err != nil {
		return r.finishImplementation(ctx, dir, inputs.Book, "verify_retained", "ambiguous", err)
	}

	r.Implementation.Attempts[len(r.Implementation.Attempts)-1].RecheckSHA256 = hash
	step, result, err := r.runImplementationAttempt(ctx, dir, approved, inputs, integrity)
	return r.finishImplementation(ctx, dir, inputs.Book, step, result, err)
}
