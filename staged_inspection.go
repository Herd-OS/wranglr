package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
)

const pendingPin = "pending-final-inspection.sha256"
const pendingInspectionFile = "pending-final-inspection.json"

type pendingInspection struct {
	Request                                                                                           roundInspection
	Version                                                                                           int
	Original, Child, Reservation, Claim, Closure, Terminal, Predecessor, Revision, Inspection, Stages string
	Seconds                                                                                           int64
}

type finalAcceptance struct {
	Pending string `json:"pending_sha256"`
	Pass    string `json:"pass_sha256"`
}

func (r continuationReservation) inspectionPin() string {
	if r.Local.Final != nil {
		return continuationDigest([]any{r.Local.Inspection, r.Local.Final})
	}
	return continuationDigest(r.Local.Inspection)
}

func inspectPrivateFinal(ctx context.Context, dir string, p approvedPlan, r continuationReservation, out jobOutcome, imported inspectedDelivery, i roundInspection, launch bool) (*finalAcceptance, error) {
	if p.Stages == nil || !p.RepairProof.PreDraft || i.Decision != roundAccept {
		return nil, nil
	}
	if out.RemainingSeconds == nil || i.PlanningSeconds == nil || *out.RemainingSeconds <= *i.PlanningSeconds || r.Local.Candidate == nil {
		return nil, errors.New("no verified terminal or time left for final inspection")
	}
	pending := pendingInspection{i, 1, r.OriginalHandoff, handoffDigest(p), r.digest(), r.Claim, r.closurePin(), continuationDigest(out), i.Predecessor, i.Candidate, continuationDigest(i), p.stageDigest(), *out.RemainingSeconds - *i.PlanningSeconds}
	var saved pendingInspection
	err := readJobJSON(dir, pendingInspectionFile, &saved)
	fresh := errors.Is(err, os.ErrNotExist) && launch
	if fresh {
		if err := errors.Join(requireAbsent(dir, pendingInspectionFile), requireAbsent(dir, pendingPin), requireAbsent(p.executionDir(), "final-validation")); err != nil {
			return nil, err
		}
		if err := replaceJSON(dir, pendingPin, ".continuation-", continuationDigest(pending), true); err != nil {
			return nil, err
		}
		if err := replaceJSON(dir, pendingInspectionFile, ".continuation-", pending, true); err != nil {
			return nil, err
		}
	} else if err != nil || !reflect.DeepEqual(saved, pending) {
		return nil, errors.New("final inspection cannot be replaced or omitted")
	}
	if err := verifyLocalPin(dir, pendingPin, continuationDigest(pending), true); err != nil {
		return nil, err
	}
	if fresh {
		if err := prepareDeliveryRefs(ctx, imported, p.branchRef()); err != nil {
			return nil, err
		}
	}
	identity := continuationDigest(pending)
	pass, err := ensureFinal(ctx, p, imported.store, out.Candidate, pending.Terminal, identity, pending.Seconds, false, fresh)
	if err != nil {
		return nil, err
	}
	accepted := &finalAcceptance{identity, pass}
	if !launch && !reflect.DeepEqual(r.Local.Final, accepted) {
		return nil, errors.New("private acceptance lacks the exact final pass")
	}
	if err := readJobJSON(dir, pendingInspectionFile, &saved); err != nil || !reflect.DeepEqual(saved, pending) {
		return nil, errors.New("pending inspection changed during validation")
	}
	return accepted, nil
}

func pendingUnchanged(dir string, i *roundInspection) error {
	var saved pendingInspection
	err := readJobJSON(dir, pendingInspectionFile, &saved)
	if errors.Is(err, os.ErrNotExist) {
		return errors.Join(requireAbsent(dir, pendingInspectionFile), requireAbsent(dir, pendingPin))
	}
	if err != nil || i == nil || saved.Inspection != continuationDigest(i) {
		return errors.New("pending inspection already pinned")
	}
	return nil
}

func (f finalIntent) admitPending(ctx context.Context, p approvedPlan) error {
	dir := filepath.Join(filepath.Dir(p.directory()), p.Repair.OriginalJob)
	r, err := p.readOneOffClaim(dir)
	if err != nil {
		return err
	}
	var pending pendingInspection
	if err := readJobJSON(dir, pendingInspectionFile, &pending); err != nil {
		return err
	}
	if verifyLocalPin(dir, pendingPin, f.Selection, true) != nil || r.Local.Inspection != nil || r.Local.Final != nil || r.Local.Candidate == nil || r.Closed == nil || pending.Request.Decision != roundAccept || pending.Reservation != r.digest() || pending.Claim != r.Claim || pending.Original != r.OriginalHandoff || pending.Closure != r.closurePin() || pending.Predecessor != p.RepairProof.Start || continuationDigest(pending) != f.Selection {
		return errors.New("final checker requires the pinned unaccepted inspection")
	}
	// The recipe receives only the frozen inputs. The foreground host also
	// verifies the live setup before dispatch and before joining acceptance.
	original, err := readSealedJob(dir)
	if err != nil || handoffDigest(original) != r.OriginalHandoff || original.stageDigest() != p.stageDigest() || r.Local.PreDraft == nil {
		return errors.New("original pre-draft authority changed")
	}
	out, err := verifiedContinuationTerminal(ctx, dir, original, r.Decision.Candidate)
	if err != nil || continuationDigest(out) != r.Local.Origin.Terminal {
		return errors.Join(err, errors.New("pre-draft predecessor changed"))
	}
	var record jobExecution
	if err := readJobJSON(dir, jobRecordFile, &record); err != nil {
		return err
	}
	book, err := record.verifyFrozenCookbook(false, boundedInputs(ctx))
	if err != nil {
		return err
	}
	if err := r.Local.PreDraft.verify(dir, original, localContinuationDecision{r.Decision, r.Local.Groups}, out, book, nil); err != nil {
		return err
	}
	if err := requireAbsent(dir, "delivery.git"); err != nil {
		return err
	}
	_, _, err = localClosure(ctx, p, r, func(out jobOutcome, d inspectedDelivery) error {
		if out.RemainingSeconds == nil || pending.Request.PlanningSeconds == nil || *out.RemainingSeconds-*pending.Request.PlanningSeconds != f.Seconds || continuationDigest(out) != f.Terminal {
			return errors.New("changed terminal or remaining inspection time")
		}
		return verifyLocalInspection(ctx, p, r, out, d, pending.Request)
	})
	return err
}
