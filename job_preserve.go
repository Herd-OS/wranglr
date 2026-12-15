package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

const (
	jobPreservationDir = "preservation"
	preservationTemp   = ".preservation-"
)

type retainedCheckout struct {
	JobID    string `json:"job_id"`
	Attempt  int    `json:"attempt"`
	Checkout string `json:"checkout"`
}

type jobPreservationIntent struct {
	Version       int        `json:"version"`
	Binding       jobBinding `json:"binding"`
	RecordSHA256  string     `json:"execution_sha256"`
	HandoffSHA256 string     `json:"handoff_sha256"`
	StopSHA256    string     `json:"stop_inputs_sha256"`
	Attempt       int        `json:"attempt"`
	Operation     string     `json:"operation"`
}

type jobPreservationReceipt struct {
	Version      int    `json:"version"`
	IntentSHA256 string `json:"intent_sha256"`
	StopSHA256   string `json:"stop_receipt_sha256"`
}

type jobPreservationSummary struct {
	State                 string `json:"state"`
	EvidenceDir           string `json:"evidence_dir"`
	Boundary              string `json:"boundary,omitempty"`
	PermanentFence        bool   `json:"permanent_fence,omitempty"`
	Quiescent             bool   `json:"quiescent,omitempty"`
	SandboxOnlyWork       bool   `json:"sandbox_only_work,omitempty"`
	Checkout              string `json:"checkout,omitempty"`
	Inspection            string `json:"inspection,omitempty"`
	VerifiedActiveSeconds *int64 `json:"verified_active_seconds,omitempty"`
	Reason                string `json:"reason,omitempty"`
}

func (i jobPreservationIntent) request(evidence string, reviews bool) jobRequest {
	return jobRequest{Version: jobAgreement, jobBinding: i.Binding, EvidenceDir: evidence,
		Mode: i.Operation, Attempt: i.Attempt, ReviewFence: reviews, Implementation: &implementationDispatch{}}
}

func readPreservationBinding(dir string, expected jobOutcome) (jobExecution, string, error) {
	var r jobExecution
	raw, err := readJobBytes(dir, jobRecordFile)
	if err != nil {
		return r, "", err
	}
	if err := decodeJobJSON(raw, &r); err != nil {
		return r, "", err
	}
	if r.Version != implementationRecordVersion || !r.validAuthority(expected) || r.Implementation == nil ||
		len(r.Implementation.Attempts) == 0 {
		return r, "", errors.New("preservation requires a bound implementation record and exact attempt")
	}
	return r, digestBytes(raw), nil
}

func (r jobExecution) preservationInputs(dir, recordDigest string) (jobPreservationIntent, cookbook, approvedPlan, error) {
	var intent jobPreservationIntent
	var book cookbook
	approved, err := readSealedJob(dir)
	if err != nil {
		return intent, book, approved, err
	}
	handoff := handoffDigest(approved)
	if handoff != r.Implementation.HandoffSHA256 || approved.binding() != r.Binding || !reflect.DeepEqual(approved.Setup, r.Setup) {
		return intent, book, approved, errors.New("recorded stop binding differs from the sealed handoff and setup")
	}
	book, err = r.frozenCookbook(true)
	if err != nil {
		return intent, book, approved, err
	}
	if book.Config.ImplementationReviews != r.Implementation.ReviewsEnabled {
		return intent, book, approved, errors.New("recorded review fence differs from the frozen cookbook")
	}
	stop, err := encodeRecipeRequest(book.Files)
	if err != nil {
		return intent, book, approved, err
	}
	intent = jobPreservationIntent{1, r.Binding, recordDigest, handoff, digestBytes(stop),
		len(r.Implementation.Attempts), "implementation_retain"}
	return intent, book, approved, nil
}

func preserveRecordedJob(ctx context.Context, dir string, expected jobOutcome) (jobOutcome, error) {
	return recoveryPreservation(ctx, dir, expected, true)
}

func inspectPreservation(ctx context.Context, dir string, expected jobOutcome) (jobOutcome, error) {
	return recoveryPreservation(ctx, dir, expected, false)
}

func recoveryPreservation(ctx context.Context, dir string, expected jobOutcome, explicit bool) (jobOutcome, error) {
	r, recordDigest, err := readPreservationBinding(dir, expected)
	preservation := filepath.Join(expected.EvidenceDir, jobPreservationDir)
	existing := requireAbsent(expected.EvidenceDir, jobPreservationDir) != nil
	report := &jobPreservationSummary{State: "unresolved", EvidenceDir: preservation, Boundary: r.Setup.Boundary}
	if existing {
		expected.Preservation = report
	}
	if err != nil {
		return blockedRecovery(expected, err)
	}
	if explicit {
		if err := r.verifyLocalStopClaim(dir); err != nil {
			return blockedRecovery(expected, err)
		}
	}

	cleanup, cleanupErr := r.readCleanup(dir)
	out, executionErr := r.recoverImplementationWithCleanup(ctx, dir, expected, "status", cleanup, cleanupErr)
	if cleanupErr == nil && cleanup != nil && cleanup.Confirmed {
		if !existing {
			return r.stopSummary(dir, cleanup), nil
		}
		report.State = "superseded_by_removal"
		out.Preservation = report
		out.BoundaryState, out.CleanupPending = "removed", false
		out.NextAction = "inspect the recorded execution and removal evidence"
		if executionErr != nil || out.Outcome == "ambiguous" || out.Outcome == "blocked" {
			out.NextAction = "inspect the recorded execution and removal evidence; reconcile the unresolved implementation outcome"
		}
		return out, executionErr
	}
	if !existing && executionErr == nil && out.Outcome == "repair_pending" && out.BoundaryState == "quiescent_retained" {
		return out, errors.New("verified resumable retention already exists; preserve would permanently close this job")
	}

	out.Preservation = report
	out.CurrentStage, out.LastAttempt = r.Stage, len(r.Implementation.Attempts)
	out.NativeSessionID = ""
	if r.Stage == "finished" && out.FailedStep == "" {
		out.FailedStep = r.FailedStep
	}
	if executionErr != nil {
		out.Reason = executionErr.Error()
		out.Consumption, out.RemainingSeconds, out.ValidationCorrections = nil, nil, nil
	}
	block := func(cause error) (jobOutcome, error) {
		report.Reason = cause.Error()
		out.BoundaryState, out.CleanupPending = "unknown", true
		out.NextAction = r.inspectBoundary("the preservation intent, stop receipt and ownership")
		return out, fmt.Errorf("terminal preservation is unresolved; %s: %w", out.NextAction, cause)
	}
	if r.Implementation.BoundaryDisposition == "removed" && cleanup == nil {
		return block(errors.Join(cleanupErr, errors.New("execution records removal without a verified cleanup receipt")))
	}
	if cleanupErr != nil || cleanup != nil {
		return block(errors.Join(cleanupErr, errors.New("an unresolved destructive stop may have changed the boundary")))
	}

	intent, book, approved, err := r.preservationInputs(dir, recordDigest)
	if err != nil {
		return block(err)
	}
	r.reportPreservedAccounting(ctx, dir, &out, executionErr)

	req := intent.request(r.EvidenceDir, book.Config.ImplementationReviews)
	if !existing {
		if err := os.Mkdir(preservation, 0700); err != nil {
			return block(err)
		}
		if err := syncDirectory(r.EvidenceDir); err != nil {
			return block(err)
		}
		if err := replaceJSON(preservation, "intent.json", preservationTemp, intent, true); err != nil {
			return block(fmt.Errorf("persist terminal preservation intent: %w", err))
		}
	}
	root, err := jobEvidenceDirectory(r.EvidenceDir, jobPreservationDir)
	if err != nil {
		return block(err)
	}
	raw, attempts, err := readPreservationIntent(root, intent)
	if err != nil {
		return block(err)
	}
	intentDigest := digestBytes(raw)
	if attempts != 0 {
		last, err := jobEvidenceDirectory(root, preservationAttempt(attempts))
		if err != nil {
			return block(err)
		}
		report.EvidenceDir = last
		stopped, saved, err := r.readPreservationAttempt(ctx, last, req, intentDigest)
		if err != nil {
			return block(err)
		}
		if saved {
			return r.preservationSummary(out, stopped, intent, approved), nil
		}
	}
	if !explicit {
		return block(errors.New("preservation has no durably published receipt; inspect the attempt or explicitly reobserve the same fence"))
	}

	name := preservationAttempt(attempts + 1)
	attempt := filepath.Join(root, name)
	report.EvidenceDir = attempt
	if err := os.Mkdir(attempt, 0700); err != nil {
		return block(err)
	}
	if err := syncDirectory(root); err != nil {
		return block(err)
	}
	// The numbered directory is the durable claim for this invocation of
	// the immutable intent. It can only request the same permanent fence.
	artifacts, status, err := book.invokeJobOperation(ctx, recipeOperation{"stop", book.Config.Stop}, stopTimeout, req, filepath.Join(attempt, "stop"))
	if err != nil {
		return block(invocationFailure(status, err))
	}
	stopped, hash, err := r.verifyImplementationRetain(ctx, artifacts, req)
	if err != nil {
		return block(err)
	}
	receipt := jobPreservationReceipt{1, intentDigest, hash}
	if err := publishJobJSON(attempt, "receipt.json", preservationTemp, receipt); err != nil {
		return block(err)
	}
	return r.preservationSummary(out, stopped, intent, approved), nil
}

func preservationAttempt(n int) string {
	return fmt.Sprintf("attempt-%d", n)
}

func readPreservationIntent(dir string, expected jobPreservationIntent) ([]byte, int, error) {
	raw, err := readJobBytes(dir, "intent.json")
	if err != nil {
		return nil, 0, err
	}
	var intent jobPreservationIntent
	if err := decodeJobJSONWithKeys(raw, &intent, true); err != nil || intent != expected {
		return nil, 0, errors.New("preservation intent differs from the exact execution, handoff, attempt or frozen stop inputs")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, 0, err
	}
	names := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			names[entry.Name()] = true
		} else if entry.Name() != "intent.json" {
			return nil, 0, fmt.Errorf("unexpected preservation evidence %q", entry.Name())
		}
	}
	for n := 1; n <= len(names); n++ {
		if !names[preservationAttempt(n)] {
			return nil, 0, errors.New("preservation has a noncontiguous or unexpected attempt directory")
		}
	}
	return raw, len(names), nil
}

func (r jobExecution) readPreservationAttempt(ctx context.Context, attempt string, req jobRequest, intentDigest string) (implementationRetained, bool, error) {
	var stopped implementationRetained
	entries, err := os.ReadDir(attempt)
	if err != nil {
		return stopped, false, err
	}
	for _, entry := range entries {
		if entry.Name() != "stop" && entry.Name() != "receipt.json" {
			return stopped, false, fmt.Errorf("incomplete preservation publication or unexpected artifact %q", entry.Name())
		}
	}
	var receipt jobPreservationReceipt
	receiptErr := readImplementationJSON(attempt, "receipt.json", &receipt)
	if receiptErr != nil && !errors.Is(receiptErr, os.ErrNotExist) {
		return stopped, false, receiptErr
	}
	if receiptErr != nil && requireAbsent(attempt, "stop") == nil {
		return stopped, false, nil // stopped before invoking the wrapper
	}
	artifacts, status, err := verifyImplementationInvocation(attempt, "stop", req)
	if err != nil {
		if receiptErr != nil && errors.Is(err, os.ErrNotExist) {
			return stopped, false, nil // no completed wrapper observation
		}
		return stopped, false, err
	}
	if receiptErr != nil && !status.successful() {
		return stopped, false, nil // this transport result establishes no boundary facts
	}
	stopped, hash, err := r.verifyImplementationRetain(ctx, artifacts, req)
	if err != nil {
		return stopped, false, err
	}
	if receiptErr != nil {
		// A successful capture is not a published disposition. An explicit
		// retry can obtain a fresh observation, leaving this attempt intact.
		return stopped, false, nil
	}
	if receipt != (jobPreservationReceipt{1, intentDigest, hash}) {
		return stopped, false, errors.New("published preservation receipt changed")
	}
	return stopped, true, nil
}

func (r jobExecution) reportPreservedAccounting(ctx context.Context, dir string, out *jobOutcome, executionErr error) {
	if executionErr != nil {
		return
	}
	if r.Stage != "finished" && r.Stage != "review" && r.Stage != "resolution" {
		approved, _, err := r.recordedImplementationInputs(dir, identifyFile)
		verifyCtx, cancel := context.WithTimeout(ctx, operationTimeout)
		defer cancel()
		if err == nil {
			_, err = r.verifyImplementationHistory(verifyCtx, approved, nil, false)
		}
		if err != nil {
			out.Consumption, out.RemainingSeconds, out.ValidationCorrections = nil, nil, nil
			out.Reason += "; recorded consumption could not be verified: " + err.Error()
			return
		}
	}
	if out.ReservedSeconds != 0 {
		remaining, _ := r.implementationAccount()
		out.Preservation.VerifiedActiveSeconds = new(*r.Limits.ActiveSeconds - remaining)
	}
}

func (r jobExecution) preservationSummary(out jobOutcome, stopped implementationRetained, intent jobPreservationIntent, approved approvedPlan) jobOutcome {
	report := out.Preservation
	report.State, report.PermanentFence, report.Quiescent, report.SandboxOnlyWork = "verified", true, true, true
	out.BoundaryState, out.CleanupPending = "quiescent_retained", false
	prepared := r.Implementation.Prepared
	if locator := stopped.CheckoutLocator; locator != nil && locator.JobID == r.JobID && locator.Attempt == intent.Attempt &&
		(prepared == nil || prepared.Checkout == locator.Checkout) &&
		filepath.IsAbs(locator.Checkout) && filepath.Clean(locator.Checkout) == locator.Checkout &&
		filepath.Dir(locator.Checkout) != locator.Checkout && !strings.ContainsAny(locator.Checkout, "\x00\r\n") &&
		!within(approved.Source, locator.Checkout) && !within(locator.Checkout, approved.Source) &&
		!within(approved.Checkout, locator.Checkout) && !within(locator.Checkout, approved.Checkout) {
		report.Checkout, report.Inspection = locator.Checkout, "verified_locator"
		out.NextAction = "inspect selected retained work in place using the verified cookbook; this job is terminal"
	} else {
		report.Inspection = "blocked_unverified_checkout"
		out.NextAction = r.inspectBoundary("exact retained checkout ownership and readability; collection and resume are blocked")
	}
	return out
}
