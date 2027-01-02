package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
)

func (r jobExecution) readReviewRun(ctx context.Context, dir, store string, req jobRequest, status jobProcessStatus, identities reviewNativeIdentities) (reviewRun, error) {
	return r.readBoundReview(ctx, dir, store, req, status, identities, r.Implementation.Prepared.Context.jobContext, nil)
}

var (
	errTerminalReviewRootReused = errors.New("native events do not establish a distinct review root: root reused")
	errTerminalReviewFailed     = errors.New("completed native review failed")
	errTerminalReviewRefused    = errors.New("native reviewer did not start")
)

type terminalReviewBinding struct {
	owner           composeOwner
	invocation      []byte
	capture         func(terminalReviewerIdentity) error
	reportCtx       context.Context
	inspectFindings bool
}

func (r jobExecution) readBoundReview(ctx context.Context, dir, store string, req jobRequest, status jobProcessStatus, identities reviewNativeIdentities, authority jobContext, terminal *terminalReviewBinding) (reviewRun, error) {
	var run reviewRun
	var receipt reviewReceipt
	receiptBytes, err := readJobBytes(dir, "review.json")
	if err != nil {
		return run, err
	}
	if err := decodeJobJSONWithKeys(receiptBytes, &receipt, true); err != nil {
		return run, fmt.Errorf("invalid review.json: %w", err)
	}
	dispatch := req.Review
	if receipt.jobBinding != req.jobBinding || receipt.reviewIdentity != dispatch.reviewIdentity ||
		receipt.Attempt != req.Attempt || receipt.Mode != req.Mode || receipt.Codex != req.Codex ||
		receipt.Protocol != dispatch.Protocol {
		return run, errors.New("review receipt differs from the sealed assignment")
	}
	context := receipt.Context
	direct := r.managedDirectReview() && req.Mode == "review"
	managed := direct && dispatch.Protocol.Version == managedReviewVersion
	if terminal != nil && !managed {
		return run, errors.New("terminal review requires a managed direct assignment")
	}
	if !direct && dispatch.Protocol != (reviewProtocol{}) {
		return run, errors.New("managed review protocol used outside a direct assignment")
	}
	if managed && identities.views[context.Checkout] {
		return run, errors.New("managed reviewer reused a checkout view")
	}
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
	if !context.validIdentities() || !direct && !context.valid() || context.Boundary != authority.Boundary ||
		context.Checkout != receipt.Pre.View.Checkout || context.Workdir != receipt.Pre.View.Workdir ||
		!filepath.IsAbs(context.Workdir) || filepath.Clean(context.Workdir) != context.Workdir ||
		receipt.ApprovalPolicy != "never" || !receipt.IsolatedInputs {
		return run, errors.New("review isolation, native policy or private home could not be verified")
	}
	if receipt.Pre != receipt.Post || !validBoundObservation(req, receipt.Pre, authority) {
		return run, errors.New("review checkout, fence or staged check evidence disagrees with the validated candidate")
	}
	exit, err := implementationExit(receipt.NativeExit)
	if err != nil {
		return run, err
	}
	// Terminal timeouts are confirmed by the supervisor status and the
	// matching native receipt. Its deadline starts before the supervisor's
	// elapsed clock, so an observed timeout can measure below the budget.
	if receipt.ElapsedMS == nil || *receipt.ElapsedMS <= 0 ||
		(receipt.NativeStatus != "timeout" && *receipt.ElapsedMS > req.Seconds*1000) ||
		(receipt.NativeStatus == "timeout" && (terminal == nil && *receipt.ElapsedMS < req.Seconds*1000 ||
			*receipt.ElapsedMS > req.Seconds*1000+stopTimeout.Milliseconds())) {
		return run, errors.New("review timing or wrapper status could not be verified")
	}
	if terminal == nil && (!status.Started || status.Exit == nil || status.TimedOut || status.Interrupted ||
		*receipt.ElapsedMS > status.WallMilliseconds) {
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
	var raw []byte
	switch {
	case (terminal != nil || status.successful()) && receipt.NativeStatus == "exit" && exit != nil && *exit == 0:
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
		if err := errors.Join(eventErr, root.Close()); err != nil || id != receipt.Root || (terminal == nil && !original && identities.roots[id]) {
			return run, fmt.Errorf("native events do not establish a distinct review root: %v", err)
		}
		if terminal == nil {
			raw, err = readJobBytes(dir, "result.json")
			if err != nil || digestBytes(raw) != receipt.ReportSHA256 || managed && len(raw) == 0 {
				return run, errors.Join(err, errors.New("review report missing or inconsistent with receipt"))
			}
		}
		run.Root = id
	case terminal != nil && (receipt.NativeStatus == "exit" && exit != nil && *exit != 0 ||
		(receipt.NativeStatus == "signal" || receipt.NativeStatus == "timeout") && exit == nil),
		terminal == nil && *status.Exit != 0:
		if terminal != nil {
			if err := readImplementationJSON(dir, "exit.json", &status); err != nil {
				return run, err
			}
			if !status.Started || !reflect.DeepEqual(status.Exit, exit) || status.TimedOut || *receipt.ElapsedMS > status.WallMilliseconds {
				return run, errors.New("review timing or wrapper status could not be verified")
			}
			if requireAbsent(dir, "native-status.json") != nil || exit == nil {
				var native composeNativeStatus
				if err := readJSON(dir, "native-status.json", &native); err != nil {
					return run, err
				}
				if err := checkTerminalNativeReceipt(native, receipt); err != nil {
					return run, err
				}
			}
		}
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
	if managed {
		if terminal != nil {
			owner, operation := terminal.owner, reviewOperation(dispatch.Pass)
			want := managedReviewCleanup{owner.Binding, owner.Name, owner.Daemon, operation, digestBytes(terminal.invocation), digestBytes(receiptBytes)}
			if err := checkManagedReviewPhase(dir, owner, operation, want); err != nil {
				return run, err
			}
			if run.Outcome != "" {
				if _, err := implementationEvidenceDigest(ctx, dir, names...); err != nil {
					return run, err
				}
				return run, fmt.Errorf("%w: %s", errTerminalReviewFailed, run.Summary.Reason)
			}
			if identities.roots[run.Root] {
				return run, errTerminalReviewRootReused
			}
			if err := terminal.capture(terminalReviewerIdentity{want, run.Root, context.Checkout, context.Private, stdout.SHA256}); err != nil {
				return run, err
			}
			identities.roots[run.Root] = true
			identities.views[context.Checkout] = true
			identities.homes[context.Private] = true
			if terminal.reportCtx == nil {
				return run, nil
			}
			ctx = terminal.reportCtx
			if err := ctx.Err(); err != nil {
				return run, err
			}
			// A passing review requires wrapper success. Findings inspection
			// relies on the independently authenticated native capture.
			if !terminal.inspectFindings {
				if err := readImplementationJSON(dir, "exit.json", &status); err != nil {
					return run, err
				}
				if !status.successful() || *receipt.ElapsedMS > status.WallMilliseconds {
					return run, errors.New("review invocation did not complete successfully")
				}
			}
			if err := syncImplementationInventory(dir, "turn", req, true); err != nil {
				return run, err
			}
			if terminal.inspectFindings && receipt.ReportSHA256 == "" {
				return run, requireAbsent(dir, "result.json")
			}
			raw, err = readJobBytes(dir, "result.json")
			if err != nil || digestBytes(raw) != receipt.ReportSHA256 {
				return run, errors.Join(err, errors.New("review report missing or inconsistent with receipt"))
			}
			if len(raw) == 0 {
				raw = []byte{} // A digest-bound empty payload still needs syntax qualification.
			}
		} else if err := verifyManagedReviewCleanup(dir, req, receipt); err != nil {
			return run, err
		}
		names = append(names, managedReviewCleanupFile)
	}
	var evidence bytes.Buffer
	if terminal != nil {
		// Keep the evidence digest format while using the authenticated reads.
		fmt.Fprintf(&evidence, "invocation.json %d %s\n", len(terminal.invocation), digestBytes(terminal.invocation))
		if err := appendImplementationEvidence(ctx, dir, &evidence, "exit.json"); err != nil {
			return run, err
		}
		fmt.Fprintf(&evidence, "review.json %d %s\n", len(receiptBytes), digestBytes(receiptBytes))
		names = names[3:]
	}
	if err := appendImplementationEvidence(ctx, dir, &evidence, names...); err != nil {
		return run, err
	}
	if raw != nil {
		fmt.Fprintf(&evidence, "result.json %d %s\n", len(raw), receipt.ReportSHA256)
	}
	run.Private = context.Private
	run.Summary.EvidenceSHA256 = digestBytes(fmt.Appendf(nil, "%s\nstdout %d %s\n", digestBytes(evidence.Bytes()), *stdout.Bytes, stdout.SHA256))
	if raw != nil {
		if req.Mode == resolutionVerify {
			run.Association = receipt.Followup.Association
			run.Verification = new(resolutionVerification)
			run.OutputError = decodeJobJSONWithKeys(raw, run.Verification, true)
		} else {
			report, err := validateReviewResult(ctx, raw, store, req, r.Implementation.Checks)
			var rejection reviewRejection
			switch {
			case err == nil:
				run.Summary.State, run.Summary.Report = report.Coverage, &report
				run.Summary.rawSHA256, run.Summary.saved = receipt.ReportSHA256, receipt.Saved
				if receipt.Saved != nil {
					run.Association = receipt.Saved.Association
				}
				if report.Coverage == "incomplete" {
					run.Summary.Reason = "reviewer reported scope gaps"
				}
			case managed && errors.As(err, &rejection) && rejection.valid():
				run.Summary.State, run.Summary.Reason = "rejected", rejection.Error()
				run.Verdict.Rejection = rejection
			default:
				if errors.As(err, &rejection) && rejection.Index == -1 && rejection.Class != reviewSyntax && rejection.Class != reviewShape {
					err = fmt.Errorf("invalid review scope, coverage or candidate: %w", err)
				}
				return run, fmt.Errorf("review report missing, invalid or inconsistent with receipt: %w", err)
			}
			run.Verdict.RawSHA256 = receipt.ReportSHA256
		}
	}
	run.Verdict.Outcome = run.Outcome
	if err := ctx.Err(); err != nil {
		return run, err
	}
	if terminal == nil {
		identities.views[context.Checkout] = true
		identities.homes[run.Private] = true
		if run.Root != "" {
			identities.roots[run.Root] = true
		}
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
	return validBoundObservation(req, observation, r.Implementation.Prepared.Context.jobContext)
}
func validBoundObservation(req jobRequest, observation reviewObservation, authority jobContext) bool {
	dispatch := req.Review
	baseline, packet := req.reviewBaseline(), ""
	if req.Mode == resolutionVerify {
		baseline, packet = req.Resolution.Baseline, req.Resolution.Packet.SHA256
	}
	if observation.Baseline != baseline || observation.PacketSHA256 != packet ||
		observation.Boundary != authority.Boundary ||
		observation.Authority.Checkout != authority.Checkout || !nonblank(observation.View.Checkout) ||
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
	expected.Workdir = authority.Workdir
	if observation.Authority.Checkout != observation.View.Checkout {
		expected.SelfContainedGit = observation.Authority.SelfContainedGit
	}
	return observation.Authority == expected
}

func (r jobExecution) checkReviewSlots(a implementationAttempt, last bool, remaining int64) error {
	if a.ReviewManifestSHA256 == "" && len(a.Reviews) == 0 && a.ReviewVersion == 0 {
		return nil
	}
	if !r.Implementation.ReviewsEnabled || !last || !slices.Contains([]string{"passed", "no_checks_required"}, a.Validation) ||
		!proposalDigest.MatchString(a.ReviewManifestSHA256) || len(a.Reviews) > len(reviewPasses) {
		return errors.New("review intent has no final validated collection")
	}
	switch a.ReviewVersion {
	case 0:
		for _, slot := range a.Reviews {
			if slot.Attempts != nil {
				return errors.New("legacy review slot has managed attempt history")
			}
		}
	case managedReviewVersion:
		if !r.managedDirectReview() {
			return errors.New("managed review history requires an opted-in managed job")
		}
		if r.singleReviewAttempt() {
			for _, slot := range a.Reviews {
				if len(slot.Attempts) > 1 {
					return errors.New("automatic repair forbids managed review redispatch")
				}
			}
		}
		if err := checkManagedReviewSlots(a); err != nil {
			return err
		}
	default:
		return errors.New("unknown review history version")
	}
	entries := reviewRecords(a.Reviews)
	for i, entry := range entries {
		slot := entry.record
		if slot.Identity.Pass != reviewPasses[entry.index] || slot.Identity.Candidate != a.Candidate ||
			slot.Identity.CollectionSHA256 != a.CollectionSHA256 || slot.Identity.ManifestSHA256 != a.ReviewManifestSHA256 ||
			slot.Seconds <= 0 || slot.Seconds != remaining {
			return errors.New("review identity, order or reservation differs from validated attempt")
		}
		switch {
		case slot.Elapsed == nil:
			if i != len(entries)-1 || slot.EvidenceSHA256 != "" ||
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
	if a.ReviewVersion != 0 && len(entries) > 0 && r.Stage == "finished" {
		tail := entries[len(entries)-1]
		if tail.managed.Verdict.Rejection.valid() {
			_, err := nextManagedReview(a.Reviews[tail.index].Attempts)
			if (err != nil || r.singleReviewAttempt()) && r.Outcome != "blocked" && !(r.Outcome == "ambiguous" && r.CleanupPending) ||
				err == nil && !r.singleReviewAttempt() && remaining == 0 && r.Outcome != "timeout" && !(r.Outcome == "ambiguous" && r.CleanupPending) {
				return errors.New("final outcome contradicts the terminal review rejection")
			}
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
		if r.managedDirectReview() {
			entries := reviewRecords(attempt.Reviews)
			if err := checkManagedReviewInventory(parent, entries); err != nil {
				return err
			}
			if attempt.ReviewVersion == managedReviewVersion {
				if r.Implementation.Prepared == nil {
					return errors.New("managed review history lacks an owned writer boundary")
				}
				owner, err := readManagedReviewOwner(r.EvidenceDir, r.JobID, r.Implementation.Prepared.Context.Boundary)
				if err != nil {
					return err
				}
				if err := checkManagedReviewClaims(parent, owner, entries); err != nil {
					return err
				}
			}
		} else {
			for index, pass := range reviewPasses {
				if index >= len(attempt.Reviews) {
					if err := requireAbsent(parent, reviewOperation(pass)); err != nil {
						return fmt.Errorf("orphaned %s review capture: %w", pass, err)
					}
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

func checkManagedReviewInventory(parent string, entries []reviewEntry) error {
	expected := make(map[string]bool)
	for _, entry := range entries {
		expected[entry.operation()] = true
	}
	children, err := os.ReadDir(parent)
	if err != nil {
		return err
	}
	for _, child := range children {
		name := child.Name()
		if strings.HasPrefix(name, "review-") && name != "review-checks" && (!expected[name] || !child.IsDir()) {
			return fmt.Errorf("orphaned review capture %q", name)
		}
	}
	return nil
}

type reviewNativeIdentities struct {
	roots, homes, views, associations map[string]bool
}

func (r jobExecution) reviewIdentities() reviewNativeIdentities {
	roots := map[string]bool{r.NativeSessionID: true}
	for _, a := range r.Implementation.Attempts {
		if a.RepairRoot != "" {
			roots[a.RepairRoot] = true
		}
	}
	return reviewNativeIdentities{
		roots:        roots,
		homes:        map[string]bool{r.Implementation.Prepared.Context.Private: true},
		views:        map[string]bool{r.Implementation.Prepared.Context.Checkout: true},
		associations: make(map[string]bool),
	}
}

func (r *jobExecution) verifyReviewSlots(ctx context.Context, store, mode, parent string, ordinal int,
	collection implementationCollection, slots []reviewSlot, identities reviewNativeIdentities, repair *repairInput) error {
	return r.verifyReviewRecords(ctx, store, mode, parent, ordinal, collection, reviewRecords(slots), identities, repair)
}

func (r *jobExecution) verifyReviewRecords(ctx context.Context, store, mode, parent string, ordinal int,
	collection implementationCollection, entries []reviewEntry, identities reviewNativeIdentities, repair *repairInput) error {
	for i, entry := range entries {
		slot := entry.record
		pass := slot.Identity.Pass
		req, err := r.reviewRequest(ctx, ordinal, entry.index, slot.Seconds, mode, collection, repair, entry.protocol())
		if err != nil || req.Review.reviewIdentity != slot.Identity {
			return fmt.Errorf("review %s: stored review intent differs from pinned inputs: %v", pass, err)
		}
		if slot.Elapsed == nil && slot.RefusalSHA256 == "" {
			r.recordReviewSummary(entry, reviewSummary{Pass: pass, State: "incomplete", Reason: "review intent has no verified outcome",
				Evidence: filepath.Join(parent, entry.operation())}, reviewVerdict{})
			return nil
		}
		dir, status, err := verifyImplementationInvocation(parent, entry.operation(), req)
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
			r.recordReviewSummary(entry, reviewSummary{Pass: pass, State: "not_run", Reason: refusal.Error(),
				Evidence: dir, EvidenceSHA256: digest}, reviewVerdict{})
			return nil
		}
		run, err := r.readReviewRun(ctx, dir, store, req, status, identities)
		if err != nil || run.Summary.EvidenceSHA256 != slot.EvidenceSHA256 || run.Elapsed != *slot.Elapsed {
			return fmt.Errorf("review %s evidence or timing changed: %v", pass, err)
		}
		if entry.managed != nil && run.Verdict != entry.managed.Verdict {
			return fmt.Errorf("review %s host verdict changed", pass)
		}
		r.recordReviewSummary(entry, run.Summary, run.Verdict)
		if (run.Outcome != "" || r.Implementation.LocalReviewRepair && run.Summary.State != "complete") && i+1 < len(entries) {
			return errors.New("assignment followed a failed review dispatch")
		}
	}
	return nil
}
