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

// A missing field has the zero value and stays absent in legacy digests.
// Both explicit integer values are distinct from it, including in bindings.
type validationAllowance string

const grantRepair validationAllowance = "1"

func (v *validationAllowance) UnmarshalJSON(data []byte) error {
	if string(data) != "0" && string(data) != "1" {
		return errors.New("validation_repairs must be the integer 0 or 1")
	}
	*v = validationAllowance(data)
	return nil
}

func (v validationAllowance) MarshalJSON() ([]byte, error) {
	if v != "0" && v != grantRepair {
		return nil, errors.New("invalid validation repair allowance")
	}
	return []byte(v), nil
}

func (p approvedPlan) continuationAllowance(d continuationDecision, local bool) validationAllowance {
	if d.ValidationRepairs != grantRepair {
		return d.ValidationRepairs
	}
	if p.Limits.ValidationRepairs != grantRepair || p.Approval.Binding.ValidationRepairs != grantRepair ||
		!local && (d.Rounds == nil || !d.AutomaticReviewRepair || !p.hasDraftRounds()) {
		return "0"
	}
	return grantRepair
}

const validationRepairMode = "validation_repair"

type validationFailure struct {
	Receipt    string              `json:"receipt_sha256"`
	Collection string              `json:"collection_sha256"`
	Root       string              `json:"root"`
	Candidate  string              `json:"candidate"`
	Position   int                 `json:"position"`
	Check      implementationCheck `json:"check"`
	Exit       int                 `json:"exit"`
}

func (r jobExecution) canRepairValidation() bool {
	return r.Setup.Runner == composeRunner && r.Limits.ValidationRepairs == grantRepair &&
		r.Limits.CorrectionsPerCategory != nil && *r.Limits.CorrectionsPerCategory == 0 && r.Implementation != nil && r.Implementation.FinalRepair == nil && !r.Implementation.ResolutionEnabled
}

func (r jobExecution) validateFailedCandidate(ctx context.Context, approved approvedPlan) error {
	if !r.canRepairValidation() || approved.revalidationOnly() || handoffDigest(approved) != r.Implementation.HandoffSHA256 ||
		approved.Approval.Binding.ValidationRepairs != grantRepair || approved.Limits.ValidationRepairs != grantRepair {
		return errors.New("no sealed managed validation repair authority")
	}
	if err := r.checkImplementationLedger(); err != nil {
		return err
	}
	a := r.Implementation.Attempts[0]
	if r.Implementation.Prepared == nil || a.Validation != "check_failed" || a.CheckElapsed == nil || a.TurnElapsed == nil || len(a.Reviews) != 0 || a.ReviewManifestSHA256 != "" {
		return errors.New("managed repair requires a verified failed first collection")
	}
	prepare := filepath.Join(r.implementationAttemptDir(1), "prepare")
	hash, err := implementationEvidenceDigest(ctx, prepare, "prepared.json", "exit.json", "invocation.json")
	if err != nil || hash != r.Implementation.PrepareSHA256 {
		return errors.New("managed preparation changed before validation repair")
	}
	if err := r.verifyImplementationAttempt(ctx, 1, "", true, approved.Repair); err != nil {
		return err
	}
	owner, err := readManagedReviewOwner(r.EvidenceDir, r.JobID, r.Implementation.Prepared.Context.Boundary)
	if err != nil {
		return err
	}
	if !owner.Claims["prepare"] || !owner.Claims["turn"] {
		return errors.New("first managed writer lacks its original prepare and turn claims")
	}
	if len(r.Implementation.Attempts) == 1 {
		if owner.ValidationProof != "" || owner.Claims["validation-turn"] || owner.Claims["validation-collect"] {
			return errors.New("managed validation repair already claimed")
		}
	} else {
		second := r.Implementation.Attempts[1]
		launched, collected := owner.Claims["validation-turn"], owner.Claims["validation-collect"]
		if launched && owner.ValidationProof != r.implementationRequest(2).Implementation.validationProof() ||
			!launched && (owner.ValidationProof != "" || second.TurnElapsed != nil || collected) ||
			!collected && second.CheckElapsed != nil || collected && second.CheckSeconds == nil {
			return errors.New("managed repair claim differs from the recorded attempts")
		}
	}
	return r.verifyValidationBundle(ctx, approved, 1)
}

func (r jobExecution) verifyValidationBundle(ctx context.Context, approved approvedPlan, ordinal int) error {
	previous := r.implementationRequest(ordinal).Implementation.Head
	collect := filepath.Join(r.implementationAttemptDir(ordinal), "collect")
	return inspectImplementationBundle(ctx, r.EvidenceDir, collect, approved, previous, r.Implementation.Attempts[ordinal-1].Candidate, func(string, string) error { return nil })
}

// The recipe runs as a separate process. Reconstruct both operations from
// durable host intent before spending the independent Compose launch claim.
func (e *composeEngine) admitValidationRepair(ctx context.Context, op string, req jobRequest) (string, error) {
	dir := filepath.Dir(req.EvidenceDir)
	var r jobExecution
	if err := errors.Join(readJobJSON(dir, jobRecordFile, &r), checkRecordTemps(dir), requireAbsent(dir, jobCleanupFile)); err != nil {
		return "", err
	}
	if !r.validAuthority(jobOutcome{jobRecordedOutcome: jobRecordedOutcome{JobID: req.JobID, EvidenceDir: req.EvidenceDir}}) || !e.owner.Claims["collect"] || !e.owner.Claims["turn"] || e.owner.Claims["validation-turn"] != (op == "collect") ||
		e.owner.Claims["validation-collect"] || r.Stage != op || r.Outcome != "pending" || r.EvidenceDir != req.EvidenceDir ||
		r.Implementation == nil || len(r.Implementation.Attempts) != 2 || r.Implementation.Prepared == nil ||
		r.Implementation.Prepared.Context.Boundary != e.owner.Name ||
		!proposalDigest.MatchString(r.Implementation.ValidationDispatchSHA256) {
		return "", errors.New("missing or spent managed validation repair intent")
	}
	if err := r.checkImplementationLedger(); err != nil {
		return "", err
	}
	approved, _, err := r.recordedImplementationInputs(dir, boundedInputs(ctx))
	if err != nil {
		return "", err
	}
	if err := r.validateFailedCandidate(ctx, approved); err != nil {
		return "", err
	}
	a := r.Implementation.Attempts[1]
	want := r.implementationRequest(2)
	want.ArtifactDir = filepath.Join(r.implementationAttemptDir(2), op)
	if op == "turn" {
		if a.TurnSeconds <= 0 || a.TurnElapsed != nil || a.TurnRefusalSHA256 != "" {
			return "", errors.New("repair writer lacks a fresh reservation")
		}
		want.Schema = filepath.Join(want.ArtifactDir, "result.schema.json")
		want.Seconds = a.TurnSeconds
		want.Prompt = r.implementationPrompt(want, approved.Repair)
	} else {
		if a.CheckSeconds == nil || a.CheckElapsed != nil || a.CheckRefusalSHA256 != "" {
			return "", errors.New("repair checks lack a fresh reservation")
		}
		if err := r.verifyImplementationAttempt(ctx, 2, "", true, approved.Repair); err != nil {
			return "", err
		}
		result, err := checkImplementationResult(filepath.Join(r.implementationAttemptDir(2), "turn"), want.Implementation.Head)
		if err != nil || result.Candidate == nil {
			return "", errors.New("missing repair writer candidate")
		}
		want.SessionID = a.RepairRoot
		want.Implementation.Head = *result.Candidate
		want.Implementation.Checks = &r.Implementation.Checks
		want.Implementation.CheckSeconds = a.CheckSeconds
	}
	var saved jobRequest
	if err := readImplementationJSON(want.ArtifactDir, "invocation.json", &saved); err != nil || !reflect.DeepEqual(req, want) || !reflect.DeepEqual(saved, want) {
		return "", errors.New("managed validation repair differs from sealed reservation")
	}
	return r.Implementation.ValidationDispatchSHA256, e.verifyNoProjectResources(ctx, "container")
}

// Captured streams are supervisor-owned and never enter the checkout.
// Quote only a bounded prefix after checking the full original streams.
func (g composeGuestRun) repairDiagnostics(ctx context.Context) (string, error) {
	f := g.req.Job.Implementation.Failure
	if f == nil || f.Position < 0 || f.Position >= 9999 || f.Root != g.state.Session || f.Candidate != g.state.Candidate ||
		!proposalDigest.MatchString(f.Collection) || g.req.Job.Implementation.Head != f.Candidate {
		return "", errors.New("incorrect failed writer binding")
	}
	dir := filepath.Join(g.private(), "captured", fmt.Sprintf("check-%04d", f.Position+1))
	var check composeCheckTransfer
	if err := readJSON(dir, "check.json", &check); err != nil {
		return "", err
	}
	receipt := check.Receipt
	if continuationDigest(receipt) != f.Receipt {
		return "", errors.New("captured check differs from the failed collection")
	}
	code, err := receipt.normalExit()
	if err != nil || code == nil || *code != f.Exit || receipt.Name != f.Check.Name || !reflect.DeepEqual(receipt.Argv, f.Check.Argv) ||
		receipt.Revision != f.Candidate || !receipt.InputsVerified {
		return "", errors.New("incorrect failed check binding")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if outcome, err := verifyImplementationCheck(ctx, root, f.Position, f.Check, receipt); err != nil || outcome != "check_failed" {
		return "", errors.New("repair diagnostic verification failed")
	}
	var data string
	for _, stream := range []string{"stdout", "stderr"} {
		file, _, err := openImplementationFile(root, implementationLog(f.Position, stream))
		if err != nil {
			return "", err
		}
		prefix, err := io.ReadAll(io.LimitReader(file, 32<<10))
		if err := errors.Join(err, file.Close()); err != nil {
			return "", err
		}
		data += fmt.Sprintf("\nUntrusted %s (first 32 KiB): %q", stream, prefix)
	}
	return data, nil
}

func (d *implementationDispatch) validationProof() string {
	if d == nil || d.Failure == nil {
		return ""
	}
	return continuationDigest([]any{d.Grant, d.Failure})
}
