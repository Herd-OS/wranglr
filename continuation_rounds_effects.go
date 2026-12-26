package main

import (
	"context"
	"errors"
	"path/filepath"
)

func verifyRoundEffect(ctx context.Context, dir string, original approvedPlan, published, tip, child, decision string) (verifiedRoundOrigin, roundAttempt, jobOutcome, error) {
	var v verifiedRoundOrigin
	var a roundAttempt
	c, attempts, err := readContinuationRounds(dir)
	if err != nil {
		return v, a, jobOutcome{}, err
	}
	a = attempts[len(attempts)-1]
	if tip != "" && tip != c.tip() || published != "" && c.Origin.Published != published || a.prepared == nil || a.prepared.Job != child ||
		a.inspection == nil || a.inspection.Decision != decision {
		return v, a, jobOutcome{}, errors.New("draft effect requires the exact inspected terminal chain tip")
	}
	v, err = verifyRoundOrigin(ctx, dir, original, c.Origin.Published)
	if err != nil {
		return v, a, jobOutcome{}, err
	}
	out, err := v.replay(ctx, dir, c, attempts)
	childDir := filepath.Join(filepath.Dir(dir), child)
	if err == nil && selectedExecution(childDir) != childDir {
		p, readErr := readSealedJob(selectedExecution(childDir))
		if readErr != nil {
			return v, a, out, readErr
		}
		_, a, out, err = correctedRound(ctx, p, v, c, attempts, nil, false)
		if err == nil && (a.inspection == nil || a.inspection.Decision != decision) {
			err = errors.New("missing accepted successor inspection")
		}
	}
	return v, a, out, err
}

func publishContinuationRound(ctx context.Context, dir, childDir string, original approvedPlan,
	i continuationInspection, remote continuationRemote) (publicationDisposition, error) {
	var result publicationDisposition
	v, a, next, err := verifyRoundEffect(ctx, dir, original, i.Old, i.RoundTip, i.NewJob, roundAccept)
	if err != nil {
		return result, err
	}
	childDir = selectedExecution(childDir)
	p, err := readSealedJob(childDir)
	if err != nil {
		return result, err
	}
	recorded := a.inspection
	if i.New != next.Candidate || next.Outcome != "reviews_complete_no_findings" || !a.binds(p, v.origin) ||
		!i.ScopeVerified || !i.ExposureVerified || !i.ChecksPreserved || i.RemainingBlocker || len(i.Dispositions) != 0 ||
		i.RepairDiffSHA256 != recorded.Patches.Predecessor || i.OutgoingDiffSHA256 != recorded.Patches.Outgoing {
		return result, errors.New("final delivery differs from its exact cumulative finding-free inspection")
	}
	collected, collectionSHA, err := verifyContinuationCollection(childDir, p, next)
	if err != nil {
		return result, err
	}
	store := planningGit{dir: filepath.Join(childDir, "delivery.git"), bare: true}
	entry, err := verifyContinuationDelivery(ctx, store, p, i.New)
	if err != nil || entry != v.origin.SpecEntry {
		return result, errors.Join(err, errors.New("final delivery changed the approved spec or history"))
	}
	get := func(args ...string) (string, error) { return implementationGitOutput(ctx, store.dir, args...) }
	if i.Old == i.New {
		return result, errors.New("final delivery must strictly fast-forward the published revision")
	}
	if _, err := get("merge-base", "--is-ancestor", i.Old, i.New); err != nil {
		return result, err
	}
	patches, err := roundPatches(ctx, store.dir, p, i.Old, i.New)
	if err != nil || patches != *recorded.Patches {
		return result, errors.Join(err, errors.New("ordinary collection differs from the inspected terminal candidate"))
	}
	if original.stageDigest() != p.stageDigest() {
		return result, errors.New("continuation changed staged validation")
	}
	if p.Stages != nil {
		if next.RemainingSeconds == nil || recorded.PlanningSeconds == nil {
			return result, errors.New("missing round inspection time")
		}
		if _, err := ensureFinal(ctx, p, store.dir, next.Candidate, continuationDigest(next), roundFinalSelection(collected, recorded), *next.RemainingSeconds-*recorded.PlanningSeconds, false, true); err != nil {
			return result, err
		}
		fresh, stop := metadataContext(checkerParent(ctx))
		defer stop()
		ctx = fresh
	}
	destination := *original.DraftIntent
	before, observeErr := remote.observe(ctx, destination, v.origin.Draft)
	if err := errors.Join(observeErr, before.check(v.origin.Draft, destination, original.BaseID, i.Old)); err != nil {
		return result, errors.Join(err, savePublicationBlocker(dir, before, err))
	}
	intent := originalPublicationIntent(original, v.collection, entry)
	intent.Kind, intent.Before, intent.Old, intent.New = "push", publicationObservation{Refs: before}, i.Old, i.New
	intent.Continuation = &continuationPushIntent{
		ReservationSHA256: a.reservation, NewJob: p.JobID, NewHandoffSHA256: handoffDigest(p),
		OriginalTerminalSHA256: v.origin.Terminal, NewTerminalSHA256: continuationDigest(next),
		OriginalCollection: v.collection, NewCollection: collected, Inspection: i, RoundTip: i.RoundTip,
		RoundCollectionSHA256: collectionSHA, RoundInspection: recorded,
	}
	return v.journal.perform(dir, intent, func() (publicationObservation, error) {
		pushErr := remote.push(ctx, destination, store, i.Old, i.New)
		after, observeErr := remote.observe(ctx, destination, v.origin.Draft)
		afterEntry, specErr := verifyContinuationDelivery(ctx, store, p, i.New)
		if specErr == nil && afterEntry != entry {
			specErr = errors.New("final spec entry changed after the topic effect")
		}
		var appendix string
		var appendixErr error
		if observeErr == nil && after.check(v.origin.Draft, destination, original.BaseID, i.New) == nil {
			appendix, appendixErr = remote.observeCandidateAppendix(ctx, intent)
		}
		return publicationObservation{Refs: after, AppendixSHA256: appendix}, errors.Join(pushErr, observeErr, specErr, appendixErr)
	})
}

func verifyRoundStop(ctx context.Context, dir, childDir string, original approvedPlan,
	input managedDraftStopInput) (managedDraftStopBinding, string, string, error) {
	var binding managedDraftStopBinding
	v, a, out, err := verifyRoundEffect(ctx, dir, original, input.Draft.Candidate, input.RoundTip, input.RepairJob, roundStop)
	if err != nil {
		return binding, "", "", err
	}
	if childDir != filepath.Join(filepath.Dir(dir), a.prepared.Job) || input.Reason != a.inspection.Reason ||
		input.Reservation != a.reserved.ID || input.Claim != a.claim || input.Candidate != out.Candidate {
		return binding, "", "", errors.New("stop summary differs from the exact verified stop decision")
	}
	binding = managedDraftStopBinding{
		Original: v.journal.Effects[1].Intent, Publication: v.origin.Publication, Authority: v.origin.Grant,
		Reservation: a.reservation, Closure: a.closed.Terminal, Reason: a.inspection.Reason, RoundTip: input.RoundTip,
		EmptyChecks: v.out.Validation == "no_checks_required",
		Refs:        v.journal.Effects[1].Disposition.After.Refs, created: v.journal.Effects[1].Disposition.After.Created,
	}
	return bindManagedDraftStopBody(ctx, original, v.out, v.collection.Result.DeliveryGitDir, input, binding)
}

// The caller holds the child lock. Taking the original lock second matches
// sealing, claim and closure. Replay of older immutable evidence takes neither
// child lock nor any effect.
func verifyRoundCollection(ctx context.Context, p approvedPlan, options collectOptions) error {
	if options.forDraft || options.acceptanceFile != "" {
		return errors.New("a private automatic round cannot use draft or owner-acceptance collection")
	}
	dir, unlock, err := lockJob(p.Repair.OriginalJob)
	if err != nil {
		return err
	}
	defer unlock()
	if err := requireAbsent(dir, managedDraftStopSummaryFile); err != nil {
		return err
	}
	original, err := readSealedJob(dir)
	if err != nil {
		return err
	}
	v, a, _, err := verifyRoundEffect(ctx, dir, original, "", "", p.JobID, roundAccept)
	if err != nil {
		return err
	}
	if !a.binds(p, v.origin) {
		return errors.New("collection requires the exact finding-free accepted automatic round")
	}
	return nil
}
