package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

func (r jobExecution) readReviewRun(ctx context.Context, dir, store string, req jobRequest, status jobProcessStatus, roots, homes map[string]bool) (reviewRun, error) {
	var run reviewRun
	var receipt reviewReceipt
	if err := readImplementationJSON(dir, "review.json", &receipt); err != nil {
		return run, err
	}
	dispatch := req.Review
	if receipt.jobBinding != req.jobBinding || receipt.reviewIdentity != dispatch.reviewIdentity ||
		receipt.Attempt != req.Attempt || receipt.Mode != req.Mode || receipt.Codex != req.Codex ||
		receipt.ResolvedRole != dispatch.Role || receipt.ResolvedSkill != dispatch.Skill {
		return run, errors.New("review receipt differs from the sealed assignment")
	}
	context := receipt.Context
	if !context.valid() || context.Boundary != r.Implementation.Prepared.Context.Boundary ||
		context.Checkout != receipt.Pre.View.Checkout || context.Workdir != receipt.Pre.View.Workdir ||
		!filepath.IsAbs(context.Workdir) || filepath.Clean(context.Workdir) != context.Workdir ||
		receipt.ApprovalPolicy != "never" || !receipt.FreshHome || !receipt.IsolatedInputs || homes[context.Private] {
		return run, errors.New("review isolation, native policy or private home could not be verified")
	}
	if receipt.Pre != receipt.Post || !r.validReviewObservation(req, receipt.Pre) {
		return run, errors.New("review checkout, fence or staged check evidence disagrees with the validated candidate")
	}
	exit, err := implementationExit(receipt.NativeExit)
	if err != nil {
		return run, err
	}
	if !status.Started || status.Exit == nil || status.TimedOut || status.Interrupted ||
		receipt.ElapsedMS == nil || *receipt.ElapsedMS <= 0 || *receipt.ElapsedMS > status.WallMilliseconds ||
		(receipt.NativeStatus != "timeout" && *receipt.ElapsedMS > req.Seconds*1000) ||
		(receipt.NativeStatus == "timeout" && (*receipt.ElapsedMS < req.Seconds*1000 ||
			*receipt.ElapsedMS > req.Seconds*1000+stopTimeout.Milliseconds())) {
		return run, errors.New("review timing or wrapper status could not be verified")
	}
	schema, err := readJobBytes(dir, "result.schema.json")
	if err != nil || digestBytes(schema) != dispatch.SchemaSHA256 {
		return run, errors.New("review schema changed")
	}
	if err := requireAbsent(dir, "blocked.json"); err != nil {
		return run, err
	}
	names := []string{"invocation.json", "exit.json", "review.json", "result.schema.json", "stderr"}
	run.Summary = reviewSummary{Pass: dispatch.Pass, State: "incomplete", Evidence: dir}
	run.Elapsed = implementationCharge(*receipt.ElapsedMS, req.Seconds)
	var stdout implementationStream
	switch {
	case status.successful() && receipt.NativeStatus == "exit" && exit != nil && *exit == 0:
		if receipt.Assignments != 1 || receipt.InvokedRole != "wranglr_review_"+dispatch.Pass ||
			!slices.Contains([]string{"native_no_history", "native_fresh_root_brief"}, receipt.Route) {
			return run, errors.New("review did not establish the native delegation route")
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			return run, err
		}
		id, parsed, eventErr := implementationNativeEvents(ctx, root)
		stdout = parsed
		if err := errors.Join(eventErr, root.Close()); err != nil || id != receipt.Root || roots[id] {
			return run, fmt.Errorf("native events do not establish a distinct review root: %v", err)
		}
		report, digest, err := readReviewResult(ctx, dir, store, req, r.Implementation.Checks)
		if err != nil || digest != receipt.ReportSHA256 {
			return run, fmt.Errorf("review report missing, invalid or inconsistent with receipt: %v", err)
		}
		run.Root = id
		run.Summary.State, run.Summary.Report = report.Coverage, &report
		if report.Coverage == "incomplete" {
			run.Summary.Reason = "reviewer reported scope gaps"
		}
		names = append(names, "result.json")
	case *status.Exit != 0:
		switch {
		case receipt.NativeStatus == "exit" && exit != nil && *exit == *status.Exit:
			run.Outcome, run.Summary.Reason = "blocked", fmt.Sprintf("native review exited with status %d", *exit)
		case receipt.NativeStatus == "timeout" && exit == nil:
			run.Outcome, run.Summary.Reason = "timeout", "native review exceeded its execution deadline"
		case (receipt.NativeStatus == "signal" || receipt.NativeStatus == "canceled") && exit == nil:
			run.Outcome, run.Summary.Reason = "interrupted", "native review was interrupted"
		default:
			return run, errors.New("native review failure contradicts wrapper status")
		}
		if receipt.ReportSHA256 != "" {
			return run, errors.New("failed native review claimed a report")
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			return run, err
		}
		stdout, err = implementationFile(ctx, root, "stdout")
		if err := errors.Join(err, root.Close()); err != nil {
			return run, err
		}
		// Preserve a partial last message when present, without interpreting it.
		if requireAbsent(dir, "result.json") != nil {
			names = append(names, "result.json")
		}
	default:
		return run, errors.New("native review exit contradicts wrapper status")
	}
	digest, err := implementationEvidenceDigest(ctx, dir, names...)
	if err != nil {
		return run, err
	}
	run.Private = context.Private
	run.Summary.EvidenceSHA256 = digestBytes(fmt.Appendf(nil, "%s\nstdout %d %s\n", digest, *stdout.Bytes, stdout.SHA256))
	homes[run.Private] = true
	if run.Root != "" {
		roots[run.Root] = true
	}
	return run, nil
}

func (r jobExecution) validReviewObservation(req jobRequest, observation reviewObservation) bool {
	dispatch := req.Review
	if observation.Boundary != r.Implementation.Prepared.Context.Boundary ||
		observation.Authority.Checkout != r.Implementation.Prepared.Context.Checkout || !nonblank(observation.View.Checkout) ||
		!observation.WriterFenced || !observation.Quiescent || !observation.ReadOnlyTree || !observation.ReadOnlyGit ||
		!observation.ReadOnlyChecks || observation.ManifestSHA256 != dispatch.ManifestSHA256 {
		return false
	}
	expected := reviewGit{Ref: "refs/heads/" + req.Branch, Candidate: dispatch.Candidate, Commit: req.Commit, Parent: req.Parent,
		SpecSHA256: req.SpecSHA256, SpecMode: dispatch.SpecMode, VerifiedHistory: true, CleanIndex: true, CleanWorktree: true, SelfContainedGit: true}
	expected.Checkout = observation.View.Checkout
	expected.Workdir = observation.View.Workdir
	if observation.View != expected {
		return false
	}
	expected.Checkout = observation.Authority.Checkout
	expected.Workdir = r.Implementation.Prepared.Context.Workdir
	if observation.Authority.Checkout != observation.View.Checkout {
		expected.SelfContainedGit = observation.Authority.SelfContainedGit
	}
	return observation.Authority == expected
}

func (r jobExecution) checkReviewSlots(a implementationAttempt, last bool, remaining int64) error {
	if a.ReviewManifestSHA256 == "" && len(a.Reviews) == 0 {
		return nil
	}
	if !r.Implementation.ReviewsEnabled || !last || !slices.Contains([]string{"passed", "no_checks_required"}, a.Validation) ||
		!proposalDigest.MatchString(a.ReviewManifestSHA256) || len(a.Reviews) > len(reviewPasses) {
		return errors.New("review intent has no final validated collection")
	}
	for i, slot := range a.Reviews {
		if slot.Identity.Pass != reviewPasses[i] || slot.Identity.Candidate != a.Candidate ||
			slot.Identity.CollectionSHA256 != a.CollectionSHA256 || slot.Identity.ManifestSHA256 != a.ReviewManifestSHA256 ||
			slot.Seconds <= 0 || slot.Seconds != remaining {
			return errors.New("review identity, order or reservation differs from validated attempt")
		}
		switch {
		case slot.Elapsed == nil:
			if i != len(a.Reviews)-1 || slot.EvidenceSHA256 != "" ||
				slot.RefusalSHA256 != "" && !proposalDigest.MatchString(slot.RefusalSHA256) {
				return errors.New("unreconciled or refused review intent preceded another assignment")
			}
		case *slot.Elapsed <= 0 || *slot.Elapsed > slot.Seconds ||
			!proposalDigest.MatchString(slot.EvidenceSHA256) || slot.RefusalSHA256 != "":
			return errors.New("invalid elapsed time or saved review evidence")
		default:
			remaining -= *slot.Elapsed
		}
	}
	return nil
}

func (r *jobExecution) verifyReviews(ctx context.Context, approved approvedPlan, cleanup *jobCleanup) error {
	ordinal := len(r.Implementation.Attempts)
	a := r.Implementation.Attempts[ordinal-1]
	if a.ReviewManifestSHA256 != "" {
		parent, err := r.openImplementationAttempt(ordinal)
		if err != nil {
			return err
		}
		collect, err := jobEvidenceDirectory(parent, "collect")
		if err != nil {
			return err
		}
		var collection implementationCollection
		if err := readImplementationJSON(collect, "collected.json", &collection); err != nil {
			return err
		}
		if err := r.verifyReviewInputs(ctx, ordinal, collection); err != nil {
			return err
		}
		previous := r.implementationRequest(ordinal).Implementation.Head
		if err := inspectImplementationBundle(ctx, r.EvidenceDir, collect, approved, previous, a.Candidate, func(store, mode string) error {
			slots := r.Implementation.Attempts[ordinal-1].Reviews
			roots, homes := r.reviewIdentities()
			return r.verifyReviewSlots(ctx, store, mode, parent, ordinal, collection, slots, roots, homes)
		}); err != nil {
			return err
		}
	}
	if err := r.checkReviewOrphans(); err != nil {
		return err
	}
	if reviewOutcome(r.Outcome) {
		if !r.Implementation.ReviewsEnabled || cleanup == nil || !cleanup.Confirmed ||
			len(r.reviewSummaries) != len(reviewPasses) || r.Outcome != reviewAggregate(r.reviewSummaries) {
			return errors.New("final review outcome lacks matching verified reports and confirmed removal")
		}
		for _, summary := range r.reviewSummaries {
			if summary.Report == nil {
				return errors.New("final review coverage requires an explicit report from every slot")
			}
		}
	}
	return nil
}

func (r jobExecution) checkReviewOrphans() error {
	for i, attempt := range r.Implementation.Attempts {
		parent, err := r.openImplementationAttempt(i + 1)
		if err != nil {
			return err
		}
		for index, pass := range reviewPasses {
			if index >= len(attempt.Reviews) {
				if err := requireAbsent(parent, reviewOperation(pass)); err != nil {
					return fmt.Errorf("orphaned %s review capture: %w", pass, err)
				}
			}
		}
		if attempt.ReviewManifestSHA256 == "" {
			if err := requireAbsent(parent, "review-checks"); err != nil {
				return fmt.Errorf("orphaned review check view: %w", err)
			}
		}
	}
	return nil
}

func (r jobExecution) reviewIdentities() (roots, homes map[string]bool) {
	return map[string]bool{r.NativeSessionID: true},
		map[string]bool{r.Implementation.Prepared.Context.Private: true}
}

func (r *jobExecution) verifyReviewSlots(ctx context.Context, store, mode, parent string, ordinal int,
	collection implementationCollection, slots []reviewSlot, roots, homes map[string]bool) error {
	for i, slot := range slots {
		req, err := r.reviewRequest(ordinal, i, slot.Seconds, mode, collection)
		if err != nil || req.Review.reviewIdentity != slot.Identity {
			return fmt.Errorf("stored review intent differs from pinned inputs: %v", err)
		}
		if slot.Elapsed == nil && slot.RefusalSHA256 == "" {
			r.reviewSummaries = append(r.reviewSummaries, reviewSummary{Pass: slot.Identity.Pass, State: "incomplete",
				Reason: "review intent has no verified outcome", Evidence: filepath.Join(parent, reviewOperation(slot.Identity.Pass))})
			return nil
		}
		dir, status, err := verifyImplementationInvocation(parent, reviewOperation(slot.Identity.Pass), req)
		if err != nil {
			return err
		}
		if err := syncImplementationInventory(dir, "turn", req, true); err != nil {
			return err
		}
		if slot.RefusalSHA256 != "" {
			_, digest, refusal := readImplementationRefusal(ctx, dir, req, status)
			if digest != slot.RefusalSHA256 {
				return fmt.Errorf("review refusal changed: %v", refusal)
			}
			r.reviewSummaries = append(r.reviewSummaries, reviewSummary{Pass: slot.Identity.Pass, State: "not_run",
				Reason: refusal.Error(), Evidence: dir, EvidenceSHA256: digest})
			return nil
		}
		run, err := r.readReviewRun(ctx, dir, store, req, status, roots, homes)
		if err != nil || run.Summary.EvidenceSHA256 != slot.EvidenceSHA256 || run.Elapsed != *slot.Elapsed {
			return fmt.Errorf("review %s evidence or timing changed: %v", slot.Identity.Pass, err)
		}
		r.reviewSummaries = append(r.reviewSummaries, run.Summary)
		if run.Outcome != "" && i+1 < len(slots) {
			return errors.New("assignment followed a failed review dispatch")
		}
	}
	return nil
}
