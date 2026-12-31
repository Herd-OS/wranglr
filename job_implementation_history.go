package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
)

func (r jobExecution) checkImplementationLedger() error {
	body := r.Implementation
	if body == nil || len(body.Attempts) == 0 || !proposalDigest.MatchString(body.HandoffSHA256) ||
		(body.RepairIntentSHA256 != "" && !proposalDigest.MatchString(body.RepairIntentSHA256)) ||
		(body.ValidationDispatchSHA256 != "" && ((!r.canRepairValidation() || len(body.Attempts) != 2) && body.FinalRepair == nil || !proposalDigest.MatchString(body.ValidationDispatchSHA256))) ||
		(r.NativeSessionID != "" && !sessionPattern.MatchString(r.NativeSessionID)) ||
		r.Limits.CorrectionsPerCategory == nil || (*r.Limits.CorrectionsPerCategory < int64(len(body.Attempts)-1) && !(r.canRepairValidation() && len(body.Attempts) == 2)) ||
		r.CarriedConsumption.Corrections == nil || *r.CarriedConsumption.Corrections < 0 ||
		r.Limits.ActiveSeconds == nil || *r.Limits.ActiveSeconds > maxImplementationSeconds ||
		r.CarriedConsumption.ActiveSeconds == nil || *r.CarriedConsumption.ActiveSeconds < 0 ||
		*r.CarriedConsumption.ActiveSeconds >= *r.Limits.ActiveSeconds ||
		body.ResolutionEnabled != (r.Setup.Proof.ResolutionCodex != "") || (body.ResolutionEnabled && !body.ReviewsEnabled || body.TerminalRetainPreserve && !body.ResolutionEnabled) || body.Checks == nil || validateImplementationChecks(body.Checks) != nil ||
		r.PriorOutcome != "" || r.Checkpoint != nil {
		return errors.New("invalid implementation record or active-time ledger")
	}
	remaining := *r.Limits.ActiveSeconds - *r.CarriedConsumption.ActiveSeconds
	if claim := body.FinalRepair; claim != nil {
		if claim.Spent <= 0 || claim.Spent >= remaining || len(body.Attempts) != 1 || claim.Handoff != body.HandoffSHA256 || r.Limits.ValidationRepairs != grantRepair || r.Setup.Runner != composeRunner {
			return errors.New("invalid final repair charge")
		}
		remaining -= claim.Spent
	}
	for i, a := range body.Attempts {
		last := i == len(body.Attempts)-1
		if a.RepairRoot != "" && (!r.canRepairValidation() || i != 1 || !sessionPattern.MatchString(a.RepairRoot) || a.RepairRoot == r.NativeSessionID || a.TurnElapsed == nil) ||
			r.Setup.Runner == composeRunner && (a.RetainSHA256 != "" || a.RecheckSHA256 != "" || i > 0 && (!r.canRepairValidation() || a.TurnSeconds == 0)) {
			return errors.New("invalid managed validation repair history")
		}
		if (a.TurnRefusalSHA256 != "" && (a.TurnElapsed != nil || a.TurnSeconds <= 0 || !proposalDigest.MatchString(a.TurnRefusalSHA256))) ||
			(a.CheckRefusalSHA256 != "" && (a.CheckElapsed != nil || a.CheckSeconds == nil || !proposalDigest.MatchString(a.CheckRefusalSHA256))) ||
			a.TurnSeconds < 0 || (a.TurnSeconds > 0 && a.TurnSeconds != remaining) ||
			(a.TurnSeconds > 0 && body.Prepared == nil) ||
			(a.TurnElapsed != nil && (*a.TurnElapsed <= 0 || *a.TurnElapsed > a.TurnSeconds ||
				!proposalDigest.MatchString(a.TurnSHA256))) ||
			(a.TurnElapsed == nil && (a.TurnSHA256 != "" || a.CheckSeconds != nil)) ||
			(a.CheckSeconds == nil && a.CheckElapsed != nil) ||
			(a.CheckElapsed == nil && (a.Candidate != "" || a.CollectionSHA256 != "" || a.Validation != "" || a.FailedCheck != 0 || a.FailedExit != nil)) {
			return fmt.Errorf("invalid native reservation or evidence for implementation attempt %d", i+1)
		}
		if a.TurnElapsed != nil {
			remaining -= *a.TurnElapsed
		}
		if a.CheckSeconds != nil {
			want := remaining
			if len(body.Checks) == 0 {
				want = 0
			}
			if *a.CheckSeconds != want || (*a.CheckSeconds == 0 && len(body.Checks) != 0) {
				return fmt.Errorf("invalid check reservation for implementation attempt %d", i+1)
			}
		}
		if a.CheckElapsed != nil {
			if *a.CheckElapsed < 0 || *a.CheckElapsed > *a.CheckSeconds || !proposalDigest.MatchString(a.CollectionSHA256) ||
				!revisionPattern.MatchString(a.Candidate) || a.Validation == "" {
				return fmt.Errorf("invalid collection evidence for implementation attempt %d", i+1)
			}
			remaining -= *a.CheckElapsed
		}
		if a.Validation == "check_failed" && (a.FailedExit == nil || a.FailedCheck < 1 || a.FailedCheck > len(body.Checks) ||
			!slices.Contains(body.Checks[a.FailedCheck-1].FailureExits, *a.FailedExit)) ||
			a.Validation != "check_failed" && a.FailedExit != nil {
			return fmt.Errorf("invalid failed check selection for implementation attempt %d", i+1)
		}
		if err := r.checkReviewSlots(a, last, remaining); err != nil {
			return err
		}
		if err := r.checkResolutionLedger(a, last, remaining); err != nil {
			return err
		}
		if !last && (a.Validation != "check_failed" || remaining <= 0 ||
			!r.canRepairValidation() && (!proposalDigest.MatchString(a.RetainSHA256) || !proposalDigest.MatchString(a.RecheckSHA256))) {
			return fmt.Errorf("repair attempt %d lacks a verified failed predecessor", i+2)
		}
	}
	if r.Stage == "finished" {
		if !reviewOutcome(r.Outcome) && !slices.Contains([]string{"ready", "repair_pending", "validation_failed", "blocked", "timeout", "interrupted", "ambiguous", resolutionDone, resolutionBlocked}, r.Outcome) {
			return errors.New("invalid final implementation outcome")
		}
		if !slices.Contains([]string{"unknown", "removed", "quiescent_retained"}, body.BoundaryDisposition) ||
			r.CleanupPending != (body.BoundaryDisposition == "unknown") {
			return errors.New("invalid implementation boundary disposition")
		}
	} else if body.BoundaryDisposition != "" || r.Outcome != "pending" || !slices.Contains([]string{"prepare", "turn", "collect", "verify_retained", "review", "resolution"}, r.Stage) {
		return errors.New("invalid implementation intent")
	}
	return nil
}

var errImplementationRemoval = errors.New("missing or unconfirmed implementation removal evidence")

func (r jobExecution) verifyImplementationHistory(ctx context.Context, approved approvedPlan, cleanup *jobCleanup, delivery bool) (implementationRetained, error) {
	body := r.Implementation
	if body.Prepared != nil {
		parent, err := r.openImplementationAttempt(1)
		if err != nil {
			return implementationRetained{}, err
		}
		dir, err := jobEvidenceDirectory(parent, "prepare")
		if err != nil {
			return implementationRetained{}, err
		}
		if delivery {
			if err := syncImplementationInventory(dir, "prepare", jobRequest{}, true); err != nil {
				return implementationRetained{}, err
			}
			if err := requireAbsent(dir, "blocked.json"); err != nil {
				return implementationRetained{}, err
			}
		}
		var observed implementationPrepared
		if err := errors.Join(checkWrapperSuccess(dir), readImplementationJSON(dir, "prepared.json", &observed)); err != nil {
			return implementationRetained{}, err
		}
		digest, err := implementationEvidenceDigest(ctx, dir, "prepared.json", "exit.json", "invocation.json")
		if err != nil || digest != body.PrepareSHA256 || !reflect.DeepEqual(observed, *body.Prepared) ||
			observed.Attempt != 1 || observed.Mode != "implement" {
			return implementationRetained{}, errors.New("implementation prepare evidence changed")
		}
		if err := errors.Join(observed.jobPrepared.check(r.Binding, approved, jobInputs{Skill: r.Skill}),
			observed.Context.check(approved, body.Role)); err != nil {
			return implementationRetained{}, err
		}
	} else if body.PrepareSHA256 != "" {
		return implementationRetained{}, errors.New("missing implementation prepare observation")
	}

	var retained implementationRetained
	repaired := r.canRepairValidation() && len(body.Attempts) == 2
	for i, attempt := range body.Attempts {
		ordinal := i + 1
		if repaired && ordinal == 1 {
			if err := r.validateFailedCandidate(ctx, approved); err != nil {
				return retained, err
			}
			continue
		}
		if err := r.verifyImplementationAttempt(ctx, ordinal, retained.Integrity, delivery, approved.Repair); err != nil {
			return implementationRetained{}, fmt.Errorf("attempt %d: %w", ordinal, err)
		}
		// A stop before review has no review manifest to drive bundle replay.
		if repaired && attempt.CheckElapsed != nil && attempt.ReviewManifestSHA256 == "" {
			if err := r.verifyValidationBundle(ctx, approved, ordinal); err != nil {
				return retained, err
			}
		}
		retained = implementationRetained{}
		if attempt.RetainSHA256 != "" {
			var err error
			retained, err = r.verifySavedImplementationRetain(ctx, ordinal, "retain", "", attempt.RetainSHA256, delivery)
			if err != nil {
				return retained, err
			}
		}
		if attempt.RecheckSHA256 != "" {
			if _, err := r.verifySavedImplementationRetain(ctx, ordinal, "recheck", retained.Integrity, attempt.RecheckSHA256, delivery); err != nil {
				return retained, err
			}
		}
	}

	last := len(body.Attempts)
	for i := 1; i <= last; i++ {
		dir := r.implementationAttemptDir(i)
		if i != last && requireAbsent(dir, "terminal-retain") != nil {
			return retained, errors.New("terminal retention preceded a later dispatch")
		}
	}
	var terminal implementationRetained
	if body.TerminalRetainSHA256 != "" {
		var err error
		terminal, err = r.verifySavedImplementationRetain(ctx, last, "terminal-retain", "", body.TerminalRetainSHA256, delivery)
		if err != nil {
			return retained, err
		}
	}
	switch body.BoundaryDisposition {
	case "removed":
		if cleanup == nil || !cleanup.Confirmed {
			return retained, errImplementationRemoval
		}
	case "quiescent_retained":
		conservativeResolution := body.ResolutionEnabled && r.Outcome == resolutionBlocked && r.FailedStep == "resolution"
		if r.Outcome != "repair_pending" && (terminal.SandboxWork == nil || !*terminal.SandboxWork && !conservativeResolution) {
			return retained, errors.New("retained terminal outcome lacks a sandbox-only work observation")
		}
	}
	attempt := body.Attempts[last-1]
	switch r.Outcome {
	case "ready":
		if body.ReviewsEnabled || (attempt.Validation != "passed" && attempt.Validation != "no_checks_required") || cleanup == nil || !cleanup.Confirmed || r.CleanupPending {
			return retained, errors.New("ready requires independently verified validation and confirmed removal")
		}
	case "repair_pending":
		remaining, reserved := r.implementationBalance()
		if attempt.Validation != "check_failed" || retained.Integrity == "" || r.CleanupPending || remaining <= 0 || reserved != 0 ||
			int64(last-1) >= *r.Limits.CorrectionsPerCategory || body.BoundaryDisposition != "quiescent_retained" || body.TerminalRetainSHA256 != "" || attempt.RecheckSHA256 != "" ||
			r.FailedStep != "check" {
			return retained, errors.New("repair_pending requires intact check failure evidence, retained context and allowance")
		}
		if cleanup == nil {
			for _, name := range []string{"recheck", "terminal-retain"} {
				if err := requireAbsent(r.implementationAttemptDir(last), name); err != nil {
					return retained, fmt.Errorf("repair refused with orphaned %s evidence: %w", name, err)
				}
			}
			if err := r.checkImplementationOrphans(last, ""); err != nil {
				return retained, err
			}
		}
	}
	return retained, nil
}

func (r jobExecution) verifyImplementationAttempt(ctx context.Context, ordinal int, integrity string, delivery bool, repair *repairInput) error {
	attempt := r.Implementation.Attempts[ordinal-1]
	if attempt.TurnElapsed == nil && attempt.TurnRefusalSHA256 == "" {
		return nil
	}
	req := r.implementationRequest(ordinal)
	req.Seconds, req.Integrity = attempt.TurnSeconds, integrity
	req.Prompt = r.implementationPrompt(req, repair)
	parent, err := r.openImplementationAttempt(ordinal)
	if err != nil {
		return err
	}
	turn, status, err := verifyImplementationInvocation(parent, "turn", req)
	if err != nil {
		return err
	}
	if delivery {
		if err := syncImplementationInventory(turn, "turn", req, true); err != nil {
			return err
		}
	}
	if attempt.TurnRefusalSHA256 != "" {
		_, digest, err := readImplementationRefusal(ctx, turn, req, status)
		if digest != attempt.TurnRefusalSHA256 {
			return fmt.Errorf("native refusal changed or cannot be verified: %v", err)
		}
		return nil
	}
	report, err := r.readImplementationTurn(ctx, turn, req, status)
	expectedRoot := r.NativeSessionID
	if req.Mode == validationRepairMode {
		expectedRoot = attempt.RepairRoot
	}
	if err != nil || (req.Mode == validationRepairMode || report.Root != "") && report.Root != expectedRoot || report.Elapsed != *attempt.TurnElapsed {
		return fmt.Errorf("native root or time cannot be verified: %v", err)
	}
	if report.Digest != attempt.TurnSHA256 {
		return errors.New("native implementation evidence changed")
	}
	root, result := report.Root, report.Result
	if attempt.CheckElapsed == nil && attempt.CheckRefusalSHA256 == "" {
		return nil
	}
	if result.Candidate == nil || attempt.CheckElapsed != nil && *result.Candidate != attempt.Candidate {
		return errors.New("verified collection does not match the saved native proposal")
	}
	req.Seconds, req.Prompt, req.SessionID = 0, "", root
	req.Implementation.Head, req.Implementation.Checks, req.Implementation.CheckSeconds =
		*result.Candidate, &r.Implementation.Checks, attempt.CheckSeconds
	collect, status, err := verifyImplementationInvocation(parent, "collect", req)
	if err != nil {
		return err
	}
	if delivery {
		if err := syncImplementationInventory(collect, "collect", req, true); err != nil {
			return err
		}
	}
	if attempt.CheckRefusalSHA256 != "" {
		_, digest, err := readImplementationRefusal(ctx, collect, req, status)
		if digest != attempt.CheckRefusalSHA256 {
			return fmt.Errorf("collection refusal changed or cannot be verified: %v", err)
		}
		return nil
	}
	observation, validation, err := r.readImplementationCollection(ctx, collect, req, status)
	var missing *missingRequiredCheckArtifact
	// A missing stream can be reported only after the available receipt still
	// matches the saved validation result and exact collection evidence.
	if err != nil && (len(observation.rawReceipt) == 0 || !errors.As(err, &missing)) {
		return err
	}
	failed := 0
	if validation != "passed" && validation != "no_checks_required" {
		failed = len(observation.Checks)
	}
	if validation != attempt.Validation || failed != attempt.FailedCheck || implementationCharge(*observation.ElapsedMS, *attempt.CheckSeconds) != *attempt.CheckElapsed {
		return errors.New("recorded validation summary differs from the collection receipt")
	}
	if validation == "check_failed" {
		if r.canRepairValidation() && attempt.DiagnosticSHA256 != continuationDigest(observation.Checks[failed-1]) {
			return errors.New("failed check diagnostic proof changed")
		}
		exit, err := observation.Checks[failed-1].normalExit()
		if err != nil || !reflect.DeepEqual(exit, attempt.FailedExit) {
			return errors.New("recorded check failure exit differs from the collection receipt")
		}
	}
	digest, err := observation.digest(ctx, collect)
	if err != nil || digest != attempt.CollectionSHA256 {
		return errors.New("candidate or check evidence changed")
	}
	if missing != nil {
		return missing
	}
	return nil
}

func (r jobExecution) verifySavedImplementationRetain(ctx context.Context, ordinal int, operation, integrity, expectedHash string, delivery bool) (implementationRetained, error) {
	req := r.implementationRetainRequest(ordinal, operation, integrity)
	parent, err := r.openImplementationAttempt(ordinal)
	if err != nil {
		return implementationRetained{}, err
	}
	dir, _, err := verifyImplementationInvocation(parent, operation, req)
	if err != nil {
		return implementationRetained{}, err
	}
	if delivery {
		if err := syncImplementationInventory(dir, "stop", req, true); err != nil {
			return implementationRetained{}, err
		}
	}
	receipt, hash, err := r.verifyImplementationRetain(ctx, dir, req)
	if err != nil || hash != expectedHash {
		return receipt, fmt.Errorf("%s receipt changed or cannot be verified: %v", operation, err)
	}
	return receipt, nil
}

func (r jobExecution) checkImplementationOrphans(last int, stopReceipt string) error {
	expected := make(map[string]bool, last)
	for ordinal := 1; ordinal <= last; ordinal++ {
		expected[filepath.Base(r.implementationAttemptDir(ordinal))] = true
	}
	entries, err := os.ReadDir(r.EvidenceDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if validJobStopName(name) && name != stopReceipt ||
			strings.HasPrefix(name, "implementation-") && name != "implementation-role.toml" && (!expected[name] || !entry.IsDir()) {
			return fmt.Errorf("orphaned implementation attempt or stop artifacts at %q", name)
		}
	}
	return nil
}

func (r jobExecution) checkDeliveryOrphans(stopReceipt string) error {
	if err := r.checkImplementationOrphans(len(r.Implementation.Attempts), stopReceipt); err != nil {
		return err
	}
	for i, attempt := range r.Implementation.Attempts {
		parent, err := r.openImplementationAttempt(i + 1)
		if err != nil {
			return err
		}
		for _, operation := range []struct {
			name, digest string
		}{
			{"retain", attempt.RetainSHA256},
			{"recheck", attempt.RecheckSHA256},
			{"terminal-retain", r.Implementation.TerminalRetainSHA256},
		} {
			if operation.digest == "" {
				if err := requireAbsent(parent, operation.name); err != nil {
					return fmt.Errorf("orphaned implementation %s evidence in attempt %d: %w", operation.name, i+1, err)
				}
			}
		}
	}
	return nil
}

func verifyImplementationInvocation(parent, operation string, expected jobRequest) (string, jobProcessStatus, error) {
	var status jobProcessStatus
	dir, err := jobEvidenceDirectory(parent, operation)
	if err != nil {
		return dir, status, err
	}
	expected.ArtifactDir = dir
	if operation == "turn" || operation == "resolution-assess" || expected.Review != nil {
		expected.Schema = filepath.Join(dir, "result.schema.json")
	}
	var recorded jobRequest
	if err := readImplementationJSON(dir, "invocation.json", &recorded); err != nil {
		return dir, status, err
	}
	if !reflect.DeepEqual(recorded, expected) {
		return dir, status, errors.New("recorded dispatch differs from the sealed implementation attempt")
	}
	err = readImplementationJSON(dir, "exit.json", &status)
	return dir, status, err
}

const maxImplementationSeconds = int64(1<<63-1)/int64(time.Second) - int64(operationTimeout/time.Second)
