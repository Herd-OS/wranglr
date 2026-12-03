package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
)

func (r jobExecution) checkResolutionLedger(a implementationAttempt, last bool, remaining int64) error {
	batch := a.Resolution
	if batch == nil {
		if last && r.Stage == "resolution" {
			return errors.New("resolution stage lacks a recorded batch")
		}
		return nil
	}
	if r.Stage == "finished" && !slices.Contains([]string{resolutionDone, resolutionBlocked, "ambiguous"}, r.Outcome) ||
		r.Stage != "finished" && r.Stage != "resolution" {
		return errors.New("recorded batch conflicts with the job stage or outcome")
	}
	if !r.Implementation.ResolutionEnabled || !last || !proposalDigest.MatchString(batch.PacketSHA256) ||
		len(a.Reviews) != len(reviewPasses) || *r.Limits.CorrectionsPerCategory == 0 {
		return errors.New("resolution has no eligible reviewed attempt or correction allowance")
	}
	for _, slot := range a.Reviews {
		if slot.Elapsed == nil {
			return errors.New("resolution followed an unverified review assignment")
		}
		remaining -= *slot.Elapsed
	}
	if batch.RetainSHA256 != "" && !proposalDigest.MatchString(batch.RetainSHA256) ||
		batch.UnchangedSHA256 != "" && (!batch.UnchangedIntent || !proposalDigest.MatchString(batch.UnchangedSHA256)) ||
		batch.Assessment != nil && batch.RetainSHA256 == "" {
		return errors.New("resolution assessment is missing its retained observation")
	}
	if err := checkResolutionEffect(batch.Assessment, &remaining, false); err != nil {
		return err
	}
	if (batch.Collection != nil || batch.UnchangedIntent || len(batch.Verification) != 0) &&
		(batch.Assessment == nil || batch.Assessment.Elapsed == nil) {
		return errors.New("resolution advanced beyond an unreconciled assessment")
	}
	if c := batch.Collection; c != nil {
		if batch.UnchangedIntent {
			return errors.New("resolution records changed and unchanged results")
		}
		if err := checkResolutionEffect(&c.resolutionEffect, &remaining, len(r.Implementation.Checks) == 0); err != nil {
			return err
		}
		if (c.Elapsed == nil) != (c.Candidate == "") || (c.Candidate == "") != (c.Validation == "") ||
			c.Candidate != "" && (c.Elapsed == nil || c.Candidate == a.Candidate || !revisionPattern.MatchString(c.Candidate)) ||
			c.ManifestSHA256 != "" && (c.Candidate == "" || !resolutionValidationPassed(c.Validation) || !proposalDigest.MatchString(c.ManifestSHA256)) ||
			len(batch.Verification) != 0 && c.ManifestSHA256 == "" {
			return errors.New("invalid resolution collection or manifest sequence")
		}
	} else if len(batch.Verification) != 0 && batch.UnchangedSHA256 == "" {
		return errors.New("resolution verification preceded result observation")
	}
	previous := -1
	for i, slot := range batch.Verification {
		pass := slices.Index(reviewPasses[:], slot.Pass)
		if pass <= previous || remaining <= 0 ||
			slot.ObservationSHA256 != "" && !proposalDigest.MatchString(slot.ObservationSHA256) ||
			(slot.ObservationSHA256 == "") != (slot.Route == "") ||
			slot.Route == "" && slot.Reason != "" || slot.Turn == nil && slot.PacketSHA256 != "" ||
			slot.Turn != nil && (slot.ObservationSHA256 == "" || !proposalDigest.MatchString(slot.PacketSHA256)) ||
			i+1 < len(batch.Verification) && (slot.Turn == nil || slot.Turn.Elapsed == nil) {
			return errors.New("invalid verification slot order, observation or packet")
		}
		if err := checkResolutionEffect(slot.Turn, &remaining, false); err != nil {
			return err
		}
		previous = pass
	}
	return nil
}

func checkResolutionEffect(e *resolutionEffect, remaining *int64, emptyCheck bool) error {
	if e == nil {
		return nil
	}
	want := *remaining
	if emptyCheck {
		want = 0
	}
	if e.Seconds != want || !emptyCheck && e.Seconds <= 0 ||
		e.RefusalSHA256 != "" && (!proposalDigest.MatchString(e.RefusalSHA256) || e.Elapsed != nil) ||
		e.Elapsed == nil && e.EvidenceSHA256 != "" ||
		e.Elapsed != nil && (!proposalDigest.MatchString(e.EvidenceSHA256) || *e.Elapsed > e.Seconds ||
			*e.Elapsed < 0 || *e.Elapsed == 0 && !emptyCheck) {
		return errors.New("invalid resolution timing or capture")
	}
	if e.Elapsed != nil {
		*remaining -= *e.Elapsed
	}
	return nil
}

func resolutionBalance(a implementationAttempt, remaining int64) (int64, int64) {
	batch := a.Resolution
	if batch == nil {
		return remaining, 0
	}
	effects := []*resolutionEffect{batch.Assessment}
	if batch.Collection != nil {
		effects = append(effects, &batch.Collection.resolutionEffect)
	}
	for _, slot := range batch.Verification {
		effects = append(effects, slot.Turn)
	}
	for _, effect := range effects {
		switch {
		case effect == nil:
		case effect.Elapsed != nil:
			remaining -= *effect.Elapsed
		case effect.RefusalSHA256 == "" && effect.Seconds > 0:
			return remaining, effect.Seconds
		}
	}
	return remaining, 0
}

func checkResolutionInventory(parent string, batch *reviewResolution) error {
	if batch == nil {
		return requireAbsent(parent, "resolution")
	}
	dir, err := jobEvidenceDirectory(parent, "resolution")
	if err != nil {
		return err
	}
	files := map[string]bool{resolutionPacketFile: true}
	dirs := map[string]bool{"resolution-retain": true}
	if batch.Assessment != nil {
		dirs["resolution-assess"] = true
	}
	if batch.UnchangedIntent {
		dirs["resolution-unchanged"] = true
	}
	if batch.Collection != nil {
		dirs["resolution-collect"] = true
		if resolutionValidationPassed(batch.Collection.Validation) {
			dirs["review-checks"] = true
		}
	}
	for _, slot := range batch.Verification {
		dirs["resolution-route-"+slot.Pass] = true
		files[slot.Pass+".json"] = slot.ObservationSHA256 != ""
		if slot.Turn != nil {
			dirs["resolution-verify-"+slot.Pass] = true
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !((entry.Type().IsRegular() && files[name]) || (entry.IsDir() && dirs[name])) {
			return fmt.Errorf("unexpected resolution evidence %q", name)
		}
	}
	return nil
}

func (r *jobExecution) verifyResolutionHistory(ctx context.Context, approved approvedPlan, store, mode, parent string,
	ordinal int, collection implementationCollection, cleanup *jobCleanup, delivery *deliveryImport) error {
	a := r.Implementation.Attempts[ordinal-1]
	if r.Implementation.ResolutionEnabled && r.Outcome == "reviews_complete_with_findings" && !approved.revalidationOnly() {
		return errors.New("reports-only outcome conflicts with the approved resolution selection")
	}
	if approved.revalidationOnly() && a.Resolution != nil {
		return errors.New("revalidation-only cannot contain review corrections")
	}
	if a.Resolution == nil {
		if r.Outcome == resolutionDone || r.Outcome == resolutionBlocked &&
			(!r.Implementation.ResolutionEnabled || reviewAggregate(r.reviewSummaries) != "reviews_complete_with_findings") {
			return errors.New("resolution outcome lacks its eligible baseline and record")
		}
		return nil
	}
	w := resolutionRun{job: r, parent: parent, store: store, mode: mode, ordinal: ordinal, approved: approved, baseline: collection, delivery: delivery}
	err := w.run(ctx)
	if r.Outcome == resolutionDone {
		if err != nil || cleanup == nil || !cleanup.Confirmed {
			return errors.Join(err, errors.New("resolution lacks complete verification and confirmed removal"))
		}
		return nil
	}
	var stopped resolutionStopped
	if errors.Is(err, errResolutionPending) || errors.As(err, &stopped) {
		return nil
	}
	return err
}

func (r jobExecution) summarizeResolution(out *jobOutcome, a implementationAttempt) {
	out.Resolution = &resolutionSummary{State: "not_run", Baseline: a.Candidate, Allowed: *r.Limits.CorrectionsPerCategory}
	switch r.Outcome {
	case "reviews_complete_no_findings":
		out.Resolution.State = "no_findings"
	case resolutionBlocked:
		out.Resolution.State = "blocked"
		out.NextAction = "Lead review of the preserved candidate, evidence and resolution blocker"
	case resolutionDone:
		out.Resolution.State = "resolved"
	}
	if batch := a.Resolution; batch != nil {
		out.Resolution.Evidence = r.implementationAttemptDir(len(r.Implementation.Attempts)) + "/resolution"
		out.Resolution.UnresolvedEffect = batch.unresolvedEffect()
		if out.Resolution.State == "not_run" {
			out.Resolution.State = "unreconciled"
		}
		if batch.Assessment != nil && batch.Assessment.RefusalSHA256 == "" {
			out.Resolution.Used = 1
		}
		out.Resolution.Assessment, out.Resolution.Verification = r.resolutionAssessment, r.resolutionPasses
		if r.resolutionAssessment != nil {
			out.Resolution.Claimed = r.resolutionAssessment.Result
		}
		if c := r.resolutionCollected; c != nil {
			out.Candidate, out.Validation = c.Candidate, c.Validation
		}
	}
	if out.Resolution.State == "resolved" || out.Resolution.State == "no_findings" {
		return
	}
	switch {
	case out.Resolution.UnresolvedEffect != "":
		out.NextAction = "Lead must reconcile the recorded resolution effect and boundary before deciding on the preserved work"
	case r.resolutionAssessment != nil && r.resolutionAssessment.Outcome == "lead_blocker":
		out.NextAction = "Lead must decide the scope issues in the assessment"
	case r.resolutionCollected != nil && !resolutionValidationPassed(r.resolutionCollected.Validation):
		out.NextAction = "Lead must decide how to proceed with the preserved candidate and failed check evidence"
	case len(r.resolutionPasses) != 0:
		out.NextAction = "Lead must review the last verification and the corresponding assessment responses"
	}
}

func (b reviewResolution) unresolvedEffect() string {
	switch {
	case b.RetainSHA256 == "":
		return "resolution-retain"
	case b.Assessment.unresolved():
		return "resolution-assess"
	case b.UnchangedIntent && b.UnchangedSHA256 == "":
		return "resolution-unchanged"
	case b.Collection != nil && b.Collection.resolutionEffect.unresolved():
		return "resolution-collect"
	}
	if len(b.Verification) != 0 {
		last := b.Verification[len(b.Verification)-1]
		if last.ObservationSHA256 == "" {
			return "resolution-route-" + last.Pass
		}
		if last.Turn.unresolved() {
			return "resolution-verify-" + last.Pass
		}
	}
	return ""
}

func (e *resolutionEffect) unresolved() bool {
	return e != nil && e.Elapsed == nil && e.RefusalSHA256 == ""
}

// Check the recorded chain before treating a blocked candidate as safely
// collected, and after removal before reporting a completed resolution.
func (r *jobExecution) recheckResolution(ctx context.Context, dir, outcome string, cleanup *jobCleanup) error {
	approved, _, err := r.recordedImplementationInputs(dir, identifyFile)
	r.resolutionCollected = nil
	if err != nil {
		return err
	}
	verifyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), operationTimeout)
	defer cancel()
	copy := *r
	copy.Outcome = outcome
	copy.reviewSummaries, copy.resolutionPasses, copy.resolutionReviewers, copy.resolutionAssessment = nil, nil, nil, nil
	if _, err := copy.verifyImplementationHistory(verifyCtx, approved, cleanup, false); err != nil {
		return err
	}
	err = copy.verifyReviews(verifyCtx, approved, cleanup, nil)
	r.reviewSummaries = copy.reviewSummaries
	r.resolutionAssessment, r.resolutionPasses, r.resolutionCollected = copy.resolutionAssessment, copy.resolutionPasses, copy.resolutionCollected
	return err
}
