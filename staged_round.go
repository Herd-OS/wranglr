package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
)

// A correction consumes the same review round. Preserve its predecessor's
// closed seed and inspection in the original chain and link the successor
// to that immutable tip and the verified failure claim.
type correctedInspection struct {
	Previous   string
	Failure    string
	Closed     roundClosed
	Inspection roundInspection
}

const (
	correctedClosurePin     = "corrected-closure.sha256"
	correctedInspectionPin  = "corrected-inspection.sha256"
	correctedInspectionFile = "corrected-inspection.json"
)

func (s correctedInspection) verifyPins(p approvedPlan) error {
	return errors.Join(verifyLocalPin(p.directory(), correctedClosurePin, continuationDigest(s.Closed), true),
		verifyLocalPin(p.directory(), correctedInspectionPin, continuationDigest(s), true))
}

func correctedRound(ctx context.Context, p approvedPlan, v verifiedRoundOrigin, c continuationRounds, attempts []roundAttempt, proposed *roundInspection, record bool) (continuationClosure, roundAttempt, jobOutcome, error) {
	var view continuationClosure
	a := attempts[len(attempts)-1]
	prior := attempts[:len(attempts)-1]
	dir := p.executionDir()
	var claim finalRepairClaim
	if !p.successor || a.inspection == nil || a.inspection.Decision != roundAccept || !a.binds(p, v.origin) || readJobJSON(dir, "claim.json", &claim) != nil || claim.Head != a.inspection.Candidate {
		return view, a, jobOutcome{}, errors.New("missing failed accepted round")
	}
	closed, out, err := roundTerminal(ctx, p)
	if err != nil || !out.ValidationRepairAttempted {
		return view, a, out, errors.Join(err, errors.New("correction requires a reconciled validation repair"))
	}
	if err := checkContinuationTemps(dir); err != nil {
		return view, a, out, err
	}
	store := filepath.Join(dir, roundStoreName)
	pinned := requireAbsent(p.directory(), correctedClosurePin) != nil
	if !pinned && (!record || requireAbsent(p.directory(), correctedInspectionPin) != nil || requireAbsent(dir, correctedInspectionFile) != nil) {
		return view, a, out, errors.New("missing corrected closure")
	}
	// A failed terminal has no candidate seed and can only record an
	// ineligible stop. Reviewed terminals still require full patch replay.
	view = closed.Terminal
	view.Round = &roundClosureView{Ordinal: a.ordinal, Previous: c.tip(), Candidate: out.Candidate, GroupDigests: map[string]string{}}
	if roundCandidateEligible(out) {
		var seed *roundSeedReceipt
		if pinned {
			seed, err = readRoundSeedReceipt(dir)
			if err != nil {
				return view, a, out, err
			}
		}
		if err := verifyRoundCandidate(ctx, p, v.origin, a, out, seed); err != nil {
			return view, a, out, err
		}
		closed.Seed, err = readRoundSeedReceipt(dir)
		if err != nil {
			return view, a, out, err
		}
		patches, err := roundPatches(ctx, store, p, v.origin.Published, out.Candidate)
		if err != nil {
			return view, a, out, err
		}
		view.Round.Store, view.Round.Patches = store, &patches
	} else if err := requireAbsent(dir, roundStoreName); err != nil {
		return view, a, out, err
	}
	view.Round.Closure = continuationDigest(closed)
	if !pinned {
		if err := replaceJSON(p.directory(), correctedClosurePin, ".continuation-", view.Round.Closure, true); err != nil {
			return view, a, out, err
		}
	} else if err := verifyLocalPin(p.directory(), correctedClosurePin, view.Round.Closure, true); err != nil {
		return view, a, out, err
	}
	a.closed = &closed
	a.inspection = nil
	for _, prev := range prior {
		for _, fix := range prev.inspection.Fixes {
			if fix.Disposition == "fixed" || fix.Disposition == "holds" {
				view.Round.GroupDigests[fix.ID] = fix.GroupSHA256
			}
		}
	}
	for _, group := range a.reserved.Groups {
		if group.blocks() {
			view.Round.GroupDigests[group.ID] = continuationDigest(group)
		}
	}
	const file = correctedInspectionFile
	var saved correctedInspection
	err = readJobJSON(dir, file, &saved)
	if err == nil {
		if saved.verifyPins(p) != nil || saved.Previous != c.tip() || saved.Failure != claim.Failure || !reflect.DeepEqual(saved.Closed, closed) || proposed != nil && !reflect.DeepEqual(*proposed, saved.Inspection) {
			return view, a, out, errors.New("corrected round inspection changed")
		}
		proposed = &saved.Inspection
	} else if !record || !errors.Is(err, os.ErrNotExist) || requireAbsent(p.directory(), correctedInspectionPin) != nil || requireAbsent(dir, file) != nil {
		return view, a, out, err
	}
	if proposed == nil {
		return view, a, out, nil
	}
	if err := verifyRoundInspection(ctx, store, p, v, a, prior, out, *proposed); err != nil {
		return view, a, out, err
	}
	if proposed.Decision != roundStop && (proposed.Decision != roundAccept || out.Outcome != "reviews_complete_no_findings") {
		return view, a, out, errors.New("only a finding-free correction may be accepted")
	}
	if err != nil {
		saved = correctedInspection{c.tip(), claim.Failure, closed, *proposed}
		if err := replaceJSON(p.directory(), correctedInspectionPin, ".continuation-", continuationDigest(saved), true); err != nil {
			return view, a, out, err
		}
		if err := replaceJSON(dir, file, ".continuation-", saved, true); err != nil {
			return view, a, out, err
		}
	}
	a.inspection = proposed
	return view, a, out, nil
}
