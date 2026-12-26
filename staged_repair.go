package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
)

const successorRoot = "final-repair"

type finalRepairClaim struct {
	Handoff    string `json:"handoff"`
	Failure    string `json:"failure"`
	Bundle     string `json:"bundle"`
	Head       string `json:"head"`
	Check      string `json:"check"`
	Root       string `json:"root"`
	Diagnostic string `json:"diagnostic"`
	Exit       int    `json:"exit"`
	Spent      int64  `json:"spent"`
}

func (p approvedPlan) executionDir() string {
	if p.successor {
		return filepath.Join(p.directory(), successorRoot, p.JobID)
	}
	return p.directory()
}

func selectedExecution(dir string) string {
	if requireAbsent(dir, successorRoot) != nil {
		return filepath.Join(dir, successorRoot, filepath.Base(dir))
	}
	return dir
}

// The grant and publication journal stay in the job directory. Only the
// execution artifacts move when a final repair spends the permit.
func selectedPlan(p approvedPlan) (approvedPlan, error) {
	if p.Stages == nil {
		return p, nil
	}
	selected, err := readSealedJob(selectedExecution(p.directory()))
	if err != nil || handoffDigest(selected) != handoffDigest(p) {
		return p, errors.Join(err, errors.New("selected execution handoff changed"))
	}
	return selected, nil
}

func finalRepairProof(ctx context.Context, p approvedPlan) (finalRepairClaim, error) {
	var claim finalRepairClaim
	p.successor = false
	if p.Stages == nil || p.Approval.Binding.ValidationRepairs != grantRepair || p.Limits.ValidationRepairs != grantRepair || p.revalidationOnly() || p.isLocalReviewRepair() || p.isContinuation() && p.RepairProof.ReviewBaseline == "" {
		return claim, errors.New("no final validation repair authority")
	}
	dir := p.finalDir(false)
	var intent finalIntent
	var result finalStageResult
	if err := errors.Join(readJobJSON(dir, "intent.json", &intent), readJobJSON(dir, "result.json", &result)); err != nil {
		return claim, err
	}
	if intent.Cleanup || result.Outcome != "check_failed" || result.Seconds >= intent.Seconds {
		return claim, errors.New("final check is ineligible for repair")
	}
	actual, err := intent.inspect(ctx, p)
	if err != nil || actual != result {
		return claim, errors.Join(err, errors.New("final failure proof changed"))
	}
	var original jobExecution
	if err := readJobJSON(p.directory(), jobRecordFile, &original); err != nil {
		return claim, err
	}
	if !original.canRepairValidation() || len(original.Implementation.Attempts) != 1 || original.Implementation.Attempts[0].Candidate != intent.Revision || original.Implementation.Attempts[0].Validation != "passed" || original.Implementation.BoundaryDisposition != "removed" {
		return claim, errors.New("repair permit spent or original review incomplete")
	}
	var receipt finalChecksReceipt
	artifacts := intent.request(p).ArtifactDir
	if err := readImplementationJSON(artifacts, "collected.json", &receipt); err != nil || continuationDigest(receipt) != result.Receipt {
		return claim, errors.New("final failure receipt changed")
	}
	index := len(receipt.Checks) - 1
	failed := receipt.Checks[index]
	code, err := failed.normalExit()
	if err != nil || code == nil {
		return claim, errors.New("final check lacks normal exit")
	}
	root, err := os.OpenRoot(artifacts)
	if err != nil {
		return claim, err
	}
	defer root.Close()
	diagnostic := ""
	for _, name := range []string{"stdout", "stderr"} {
		file, _, err := openImplementationFile(root, implementationLog(index, name))
		if err != nil {
			return claim, err
		}
		data, err := io.ReadAll(io.LimitReader(file, 32<<10))
		if err := errors.Join(err, file.Close()); err != nil {
			return claim, err
		}
		diagnostic += fmt.Sprintf("\nUntrusted %s (first 32 KiB): %q", name, data)
	}
	if outcome, err := verifyImplementationCheck(ctx, root, index, p.Stages.Final[index], failed); err != nil || outcome != "check_failed" {
		return claim, errors.New("final failure diagnostics changed")
	}
	return finalRepairClaim{intent.Handoff, continuationDigest(result), intent.Bundle, intent.Revision, failed.Name, original.NativeSessionID, diagnostic, *code, *p.Limits.ActiveSeconds - intent.Seconds + result.Seconds - *p.Approval.Consumption.ActiveSeconds}, nil
}

func (p approvedPlan) verifySuccessor(ctx context.Context, r jobExecution) error {
	if !p.successor && r.Implementation.FinalRepair == nil {
		return nil
	}
	if !p.successor || r.Implementation.FinalRepair == nil || len(r.Implementation.Attempts) != 1 || filepath.Dir(r.EvidenceDir) != p.executionDir() {
		return errors.New("missing or conflicting final repair record")
	}
	claim, err := finalRepairProof(ctx, p)
	if err != nil {
		return err
	}
	var saved finalRepairClaim
	if err := readJobJSON(p.executionDir(), "claim.json", &saved); err != nil || saved != claim || claim != *r.Implementation.FinalRepair || r.NativeSessionID == claim.Root {
		return errors.New("final repair claim or launch identity changed")
	}
	return nil
}

func launchFinalRepair(ctx context.Context, p approvedPlan) error {
	claim, err := finalRepairProof(ctx, p)
	if err != nil {
		return err
	}
	if p.successor {
		return errors.New("validation repair permit already spent")
	}
	if err := requireAbsent(p.directory(), publicationFile); err != nil {
		return err
	}
	p.successor = true
	dir := p.executionDir()
	if err := os.Mkdir(filepath.Dir(dir), 0700); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	if err := replaceJSON(dir, "claim.json", ".claim-", claim, true); err != nil {
		return err
	}
	current, book, err := admitJob(dir)
	if err != nil || !reflect.DeepEqual(current, p) {
		return errors.Join(err, errors.New("repair approval changed"))
	}
	gitVersion, err := checkGit()
	if err != nil {
		return err
	}
	out := jobOutcome{jobRecordedOutcome: jobRecordedOutcome{JobID: p.JobID, EvidenceDir: filepath.Join(dir, jobAttemptDir)}}
	out, err = startImplementation(ctx, dir, out, p, book, gitVersion)
	if err != nil {
		return err
	}
	return fmt.Errorf("final validation failed at %s, correction %s requires fresh collection, inspection and delivery selection", claim.Head, out.Candidate)
}

// The recipe independently reconstructs the exact live reservation. The
// foreground socket prevents replay of a saved launch request.
func admitFinalRepair(ctx context.Context, op string, req jobRequest) (string, error) {
	dir := filepath.Dir(req.EvidenceDir)
	var r jobExecution
	if err := errors.Join(readJobJSON(dir, jobRecordFile, &r), checkRecordTemps(dir), requireAbsent(dir, jobCleanupFile)); err != nil {
		return "", err
	}
	if r.Implementation == nil || r.Implementation.FinalRepair == nil || r.Stage != op || r.Outcome != "pending" || r.EvidenceDir != req.EvidenceDir || !proposalDigest.MatchString(r.Implementation.ValidationDispatchSHA256) {
		return "", errors.New("absent managed final repair intent")
	}
	if err := r.checkImplementationLedger(); err != nil {
		return "", err
	}
	p, _, err := r.recordedImplementationInputs(dir, boundedInputs(ctx))
	if err != nil {
		return "", err
	}
	want := r.implementationRequest(1)
	want.ArtifactDir = filepath.Join(r.implementationAttemptDir(1), op)
	a := r.Implementation.Attempts[0]
	if op == "turn" {
		if a.TurnSeconds <= 0 || a.TurnElapsed != nil || a.TurnRefusalSHA256 != "" {
			return "", errors.New("missing repair time")
		}
		want.Seconds = a.TurnSeconds
		want.Schema = filepath.Join(want.ArtifactDir, "result.schema.json")
		want.Prompt = r.implementationPrompt(want, p.Repair)
	} else {
		if a.CheckSeconds == nil || a.CheckElapsed != nil || a.CheckRefusalSHA256 != "" {
			return "", errors.New("missing check time")
		}
		if err := r.verifyImplementationAttempt(ctx, 1, "", true, p.Repair); err != nil {
			return "", err
		}
		result, err := checkImplementationResult(filepath.Join(r.implementationAttemptDir(1), "turn"), want.Implementation.Head)
		if err != nil || result.Candidate == nil {
			return "", errors.New("missing final correction")
		}
		want.SessionID = r.NativeSessionID
		want.Implementation.Head = *result.Candidate
		want.Implementation.Checks = &r.Implementation.Checks
		want.Implementation.CheckSeconds = a.CheckSeconds
	}
	var saved jobRequest
	if err := readImplementationJSON(want.ArtifactDir, "invocation.json", &saved); err != nil || !reflect.DeepEqual(req, want) || !reflect.DeepEqual(saved, want) {
		return "", errors.New("repair dispatch differs from its exact intent")
	}
	return r.Implementation.ValidationDispatchSHA256, nil
}

func (p approvedPlan) verifyWriterContext(ctx context.Context, r jobExecution) error {
	if !p.successor {
		return p.verifyImplementationContinuation(ctx)
	}
	if err := p.verifySuccessor(ctx, r); err != nil {
		return err
	}
	if p.isContinuation() {
		return p.verifyRecordedContinuationClaim()
	}
	return nil
}
