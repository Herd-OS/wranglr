package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

func (r jobExecution) readReviewRun(ctx context.Context, dir, store string, req jobRequest, status jobProcessStatus, identities reviewNativeIdentities) (reviewRun, error) {
	var run reviewRun
	var receipt reviewReceipt
	if err := readImplementationJSON(dir, "review.json", &receipt); err != nil {
		return run, err
	}
	dispatch := req.Review
	if receipt.jobBinding != req.jobBinding || receipt.reviewIdentity != dispatch.reviewIdentity ||
		receipt.Attempt != req.Attempt || receipt.Mode != req.Mode || receipt.Codex != req.Codex {
		return run, errors.New("review receipt differs from the sealed assignment")
	}
	context := receipt.Context
	direct := r.managedDirectReview() && req.Mode == "review"
	if direct {
		if !validComposeDirectReview(req, receipt) {
			return run, errors.New("review did not establish the managed direct launch")
		}
	} else if receipt.Direct != nil || receipt.Route == composeDirectReviewRoute {
		return run, errors.New("direct launch cannot satisfy delegated review verification")
	} else if receipt.ResolvedRole != dispatch.Role || receipt.ResolvedSkill != dispatch.Skill {
		return run, errors.New("review receipt differs from the sealed assignment")
	}
	original := req.Mode == resolutionVerify && req.Resolution.Route == "original"
	if original && (req.Resolution.Reviewer == nil || context != req.Resolution.Reviewer.Context || receipt.Root != req.Resolution.Reviewer.Root) {
		return run, errors.New("verifier did not use the original reviewer's context")
	}
	if receipt.FreshHome == original || (!original && identities.homes[context.Private]) {
		return run, errors.New("review isolation, native policy or private home could not be verified")
	}
	if !context.validIdentities() || !direct && !context.valid() || context.Boundary != r.Implementation.Prepared.Context.Boundary ||
		context.Checkout != receipt.Pre.View.Checkout || context.Workdir != receipt.Pre.View.Workdir ||
		!filepath.IsAbs(context.Workdir) || filepath.Clean(context.Workdir) != context.Workdir ||
		receipt.ApprovalPolicy != "never" || !receipt.IsolatedInputs {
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
		role := "wranglr_review_" + dispatch.Pass
		if !direct && (receipt.Assignments != 1 || receipt.InvokedRole != role || !validReviewRoute(req, receipt)) {
			return run, errors.New("review did not establish the native delegation route")
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			return run, err
		}
		id, parsed, eventErr := implementationNativeEvents(ctx, root)
		stdout = parsed
		if err := errors.Join(eventErr, root.Close()); err != nil || id != receipt.Root || (!original && identities.roots[id]) {
			return run, fmt.Errorf("native events do not establish a distinct review root: %v", err)
		}
		if req.Mode == resolutionVerify {
			data, err := readJobBytes(dir, "result.json")
			if err != nil || digestBytes(data) != receipt.ReportSHA256 {
				return run, errors.New("verification report missing or inconsistent with receipt")
			}
			run.Association = receipt.Followup.Association
			run.Verification = new(resolutionVerification)
			run.OutputError = decodeJobJSONWithKeys(data, run.Verification, true)
		} else {
			report, digest, err := readReviewResult(ctx, dir, store, req, r.Implementation.Checks)
			if err != nil || digest != receipt.ReportSHA256 {
				return run, fmt.Errorf("review report missing, invalid or inconsistent with receipt: %v", err)
			}
			run.Summary.State, run.Summary.Report = report.Coverage, &report
			run.Summary.rawSHA256, run.Summary.saved = digest, receipt.Saved
			if receipt.Saved != nil {
				run.Association = receipt.Saved.Association
			}
			if report.Coverage == "incomplete" {
				run.Summary.Reason = "reviewer reported scope gaps"
			}
		}
		run.Root = id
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
	identities.homes[run.Private] = true
	if run.Root != "" {
		identities.roots[run.Root] = true
	}
	if run.Association != "" {
		if !original && identities.associations[run.Association] {
			return reviewRun{}, errors.New("fresh review reused a native delegation association")
		}
		identities.associations[run.Association] = true
	}
	return run, nil
}

func validReviewRoute(req jobRequest, receipt reviewReceipt) bool {
	fresh := slices.Contains([]string{"native_no_history", "native_fresh_root_brief"}, receipt.Route)
	switch {
	case req.Mode == resolutionVerify:
		d := req.Resolution
		if receipt.Saved != nil || d.Reviewer == nil {
			return false
		}
		if d.Route == "original" {
			return receipt.Route == "native_original_child" &&
				receipt.Followup.matches(d, d.Reviewer.Association, receipt.InvokedRole, "original") &&
				receipt.Followup.PreIntegrity == req.Integrity
		}
		return d.Route == "replacement" && fresh &&
			receipt.Followup.matches(d, "", receipt.InvokedRole, "replacement") &&
			receipt.Followup.Association != d.Reviewer.Association && receipt.Followup.PreIntegrity == ""
	case req.Review.SaveContext:
		return fresh && receipt.Followup == nil && receipt.Saved != nil && receipt.Saved.valid() &&
			receipt.Saved.Root == receipt.Root && receipt.Saved.Context == receipt.Context &&
			receipt.AuthRemoved
	default:
		return fresh && receipt.Saved == nil && receipt.Followup == nil && !receipt.AuthRemoved
	}
}

func (r jobExecution) validReviewObservation(req jobRequest, observation reviewObservation) bool {
	dispatch := req.Review
	var baseline, packet string
	if req.Mode == resolutionVerify {
		baseline, packet = req.Resolution.Baseline, req.Resolution.Packet.SHA256
	}
	if observation.Baseline != baseline || observation.PacketSHA256 != packet ||
		observation.Boundary != r.Implementation.Prepared.Context.Boundary ||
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

func (r *jobExecution) verifyReviews(ctx context.Context, approved approvedPlan, cleanup *jobCleanup, delivery *deliveryImport) error {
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
		collection, err := readCollectionReceipt(collect)
		if err != nil {
			return err
		}
		if err := r.verifyReviewInputs(ctx, ordinal, collection); err != nil {
			return err
		}
		previous := r.implementationRequest(ordinal).Implementation.Head
		if err := delivery.inspect(ctx, r.EvidenceDir, collect, approved, previous, collection, a.Validation, func(store, mode string) error {
			slots := r.Implementation.Attempts[ordinal-1].Reviews
			identities := r.reviewIdentities()
			if err := r.verifyReviewSlots(ctx, store, mode, parent, ordinal, collection, slots, identities, approved.Repair); err != nil {
				return err
			}
			return r.verifyResolutionHistory(ctx, approved, store, mode, filepath.Join(parent, "resolution"),
				ordinal, collection, cleanup, delivery)
		}); err != nil {
			return err
		}
	}
	if a.ReviewManifestSHA256 == "" && (r.Outcome == resolutionDone || r.Outcome == resolutionBlocked) {
		return errors.New("resolution outcome lacks a reviewed manifest")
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
		if err := checkResolutionInventory(parent, attempt.Resolution); err != nil {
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

type reviewNativeIdentities struct {
	roots, homes, associations map[string]bool
}

func (r jobExecution) reviewIdentities() reviewNativeIdentities {
	return reviewNativeIdentities{
		roots:        map[string]bool{r.NativeSessionID: true},
		homes:        map[string]bool{r.Implementation.Prepared.Context.Private: true},
		associations: make(map[string]bool),
	}
}

func (r *jobExecution) verifyReviewSlots(ctx context.Context, store, mode, parent string, ordinal int,
	collection implementationCollection, slots []reviewSlot, identities reviewNativeIdentities, repair *repairInput) error {
	for i, slot := range slots {
		pass := slot.Identity.Pass
		req, err := r.reviewRequest(ctx, ordinal, i, slot.Seconds, mode, collection, repair)
		if err != nil || req.Review.reviewIdentity != slot.Identity {
			return fmt.Errorf("review %s: stored review intent differs from pinned inputs: %v", pass, err)
		}
		if slot.Elapsed == nil && slot.RefusalSHA256 == "" {
			r.reviewSummaries = append(r.reviewSummaries, reviewSummary{Pass: slot.Identity.Pass, State: "incomplete",
				Reason: "review intent has no verified outcome", Evidence: filepath.Join(parent, reviewOperation(slot.Identity.Pass))})
			return nil
		}
		dir, status, err := verifyImplementationInvocation(parent, reviewOperation(slot.Identity.Pass), req)
		if err != nil {
			return fmt.Errorf("review %s invocation: %w", pass, err)
		}
		if err := syncImplementationInventory(dir, "turn", req, true); err != nil {
			return fmt.Errorf("review %s inventory: %w", pass, err)
		}
		if slot.RefusalSHA256 != "" {
			_, digest, refusal := readImplementationRefusal(ctx, dir, req, status)
			if digest != slot.RefusalSHA256 {
				return fmt.Errorf("review %s refusal changed: %v", pass, refusal)
			}
			r.reviewSummaries = append(r.reviewSummaries, reviewSummary{Pass: slot.Identity.Pass, State: "not_run",
				Reason: refusal.Error(), Evidence: dir, EvidenceSHA256: digest})
			return nil
		}
		run, err := r.readReviewRun(ctx, dir, store, req, status, identities)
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
