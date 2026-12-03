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
	State           string `json:"state"`
	EvidenceDir     string `json:"evidence_dir"`
	Boundary        string `json:"boundary,omitempty"`
	PermanentFence  bool   `json:"permanent_fence,omitempty"`
	Quiescent       bool   `json:"quiescent,omitempty"`
	SandboxOnlyWork bool   `json:"sandbox_only_work,omitempty"`
	Checkout        string `json:"checkout,omitempty"`
	Inspection      string `json:"inspection,omitempty"`
}

func (i jobPreservationIntent) request(evidence string, reviews bool) jobRequest {
	return jobRequest{Version: jobAgreement, jobBinding: i.Binding, EvidenceDir: evidence,
		Mode: i.Operation, Attempt: i.Attempt, ReviewFence: reviews, Implementation: &implementationDispatch{}}
}

func readPreservationBinding(dir string, expected jobOutcome) (jobExecution, error) {
	var r jobExecution
	if err := readJobJSON(dir, jobRecordFile, &r); err != nil {
		return r, err
	}
	if r.Version != implementationRecordVersion || !r.validAuthority(expected) || r.Implementation == nil ||
		len(r.Implementation.Attempts) == 0 {
		return r, errors.New("preservation requires a bound implementation record and exact attempt")
	}
	return r, nil
}

func (r jobExecution) preservationInputs(dir string) (jobPreservationIntent, cookbook, approvedPlan, error) {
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
	record, err := readJobBytes(dir, jobRecordFile)
	if err != nil {
		return intent, book, approved, err
	}
	stop, err := encodeRecipeRequest(book.Files)
	if err != nil {
		return intent, book, approved, err
	}
	intent = jobPreservationIntent{1, r.Binding, digestBytes(record), handoff, digestBytes(stop),
		len(r.Implementation.Attempts), "implementation_retain"}
	return intent, book, approved, nil
}

func preserveRecordedJob(ctx context.Context, dir string, expected jobOutcome) (jobOutcome, error) {
	if requireAbsent(dir, filepath.Join(jobAttemptDir, jobPreservationDir)) != nil {
		return inspectPreservation(ctx, dir, expected)
	}
	r, err := readPreservationBinding(dir, expected)
	if err != nil {
		return blockedRecovery(expected, err)
	}
	cleanup, err := r.readCleanup(dir)
	if err != nil || cleanup != nil {
		if err == nil && cleanup.Confirmed {
			return r.stopSummary(dir, cleanup), nil
		}
		return blockedRecovery(expected, fmt.Errorf("destructive stop remains unresolved; %s: %w",
			r.inspectBoundary("whether any resources remain"), errors.Join(err, errors.New("no safe retention observation can be assumed"))))
	}
	intent, book, _, err := r.preservationInputs(dir)
	if err != nil {
		return blockedRecovery(expected, fmt.Errorf("cannot verify preservation stop inputs; %s: %w",
			r.inspectBoundary("exact job ownership and stop inputs"), err))
	}
	if r.Outcome == "repair_pending" {
		out, err := r.recoverImplementation(ctx, dir, expected, "status")
		if err == nil && out.Outcome == "repair_pending" && out.BoundaryState == "quiescent_retained" {
			return out, errors.New("verified resumable retention already exists; preserve would permanently close this job")
		}
	}
	preservation := filepath.Join(expected.EvidenceDir, jobPreservationDir)
	if err := os.Mkdir(preservation, 0700); err != nil {
		return blockedRecovery(expected, err)
	}
	report := func(failure error) (jobOutcome, error) {
		out, readErr := inspectPreservation(ctx, dir, expected)
		return out, errors.Join(failure, readErr)
	}
	if err := syncDirectory(r.EvidenceDir); err != nil {
		return report(err)
	}
	if err := replaceJSON(preservation, "intent.json", preservationTemp, intent, true); err != nil {
		return report(fmt.Errorf("persist terminal preservation intent: %w", err))
	}
	req := intent.request(r.EvidenceDir, book.Config.ImplementationReviews)
	_, status, err := book.invokeJobOperation(ctx, recipeOperation{"stop", book.Config.Stop}, stopTimeout, req, filepath.Join(preservation, "stop"))
	if err != nil {
		return report(invocationFailure(status, err))
	}
	_, receipt, err := r.readPreservationStop(ctx, intent, req)
	if err != nil {
		return report(err)
	}
	if err := publishJobJSON(preservation, "receipt.json", preservationTemp, receipt); err != nil {
		return report(err)
	}
	return report(nil)
}

func (r jobExecution) readPreservationStop(ctx context.Context, expected jobPreservationIntent, req jobRequest) (implementationRetained, jobPreservationReceipt, error) {
	var stopped implementationRetained
	var receipt jobPreservationReceipt
	preservation, err := jobEvidenceDirectory(r.EvidenceDir, jobPreservationDir)
	if err != nil {
		return stopped, receipt, err
	}
	entries, err := os.ReadDir(preservation)
	if err != nil {
		return stopped, receipt, err
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), preservationTemp) {
			return stopped, receipt, errors.New("unfinished preservation record publication")
		}
	}
	raw, err := readJobBytes(preservation, "intent.json")
	if err != nil {
		return stopped, receipt, err
	}
	var intent jobPreservationIntent
	if err := decodeJobJSONWithKeys(raw, &intent, true); err != nil || intent != expected {
		return stopped, receipt, errors.New("preservation intent differs from the exact execution, handoff, attempt or frozen stop inputs")
	}
	artifacts, _, err := verifyImplementationInvocation(preservation, "stop", req)
	if err != nil {
		return stopped, receipt, err
	}
	stopped, hash, err := r.verifyImplementationRetain(ctx, artifacts, req)
	if err != nil {
		return stopped, receipt, err
	}
	return stopped, jobPreservationReceipt{1, digestBytes(raw), hash}, nil
}

func inspectPreservation(ctx context.Context, dir string, expected jobOutcome) (jobOutcome, error) {
	r, err := readPreservationBinding(dir, expected)
	report := &jobPreservationSummary{State: "unresolved", EvidenceDir: filepath.Join(expected.EvidenceDir, jobPreservationDir), Boundary: r.Setup.Boundary}
	expected.Preservation = report
	if err != nil {
		return blockedRecovery(expected, err)
	}
	out, outcomeErr := r.recoverImplementation(ctx, dir, expected, "status")
	out.Preservation = report
	out.CurrentStage, out.LastAttempt = r.Stage, len(r.Implementation.Attempts)
	out.NativeSessionID = ""
	if outcomeErr != nil || r.Stage != "finished" {
		// The status of an unfinished attempt can summarize its reservations
		// without having verified prior charged time. Keep only the reservation.
		out.Consumption, out.RemainingSeconds, out.ValidationCorrections = nil, nil, nil
	}
	cleanup, err := r.readCleanup(dir)
	if err == nil && cleanup != nil && cleanup.Confirmed {
		report.State = "superseded_by_removal"
		out.BoundaryState, out.CleanupPending = "removed", false
		out.NextAction = "inspect the recorded execution and removal evidence"
		return out, outcomeErr
	}
	block := func(cause error) (jobOutcome, error) {
		out.BoundaryState, out.CleanupPending = "unknown", true
		out.NextAction = r.inspectBoundary("the preservation intent, stop receipt and ownership")
		return out, fmt.Errorf("terminal preservation is unresolved; %s: %w", out.NextAction, cause)
	}
	if err != nil || cleanup != nil {
		return block(errors.Join(err, errors.New("removal may have changed the boundary since retention")))
	}
	intent, book, approved, err := r.preservationInputs(dir)
	if err != nil {
		return block(err)
	}
	req := intent.request(r.EvidenceDir, book.Config.ImplementationReviews)
	stopped, want, err := r.readPreservationStop(ctx, intent, req)
	if err != nil {
		return block(err)
	}
	var receipt jobPreservationReceipt
	if err := readImplementationJSON(report.EvidenceDir, "receipt.json", &receipt); err != nil || receipt != want {
		return block(errors.Join(err, errors.New("separately published preservation receipt is missing or changed")))
	}
	report.State, report.PermanentFence, report.Quiescent, report.SandboxOnlyWork = "verified", true, true, true
	out.BoundaryState, out.CleanupPending = "quiescent_retained", false
	if locator := stopped.CheckoutLocator; locator != nil && locator.JobID == r.JobID && locator.Attempt == intent.Attempt &&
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
	return out, nil
}
