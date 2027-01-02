package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type fixtureContinuationRemote struct {
	endpoint       string
	oldValues      []string
	observation    continuationObservation
	probes, pushes int
	created        bool
	creationCount  int
	originalInput  draftPublicationInput
	metadata       draftCreation
	drift          func(*publicationObservation)
	body           string
	beforePush     func(planningGit)
	afterObserve   func()
	afterPush      func(*continuationObservation)
}

func (f *fixtureContinuationRemote) observe(ctx context.Context, dest draftIntent, _ continuationDraft) (continuationObservation, error) {
	f.probes++
	got := f.observation
	dest.PushEndpoint, dest.Transport = f.endpoint, "file"
	err := observeContinuationGit(ctx, dest, &got)
	if f.afterObserve != nil {
		f.afterObserve()
	}
	if f.pushes > 0 && f.afterPush != nil {
		f.afterPush(&got)
	}
	return got, err
}

func (f *fixtureContinuationRemote) push(ctx context.Context, dest draftIntent, store planningGit, old, next string) error {
	f.pushes++
	f.oldValues = append(f.oldValues, old)
	if f.beforePush != nil {
		f.beforePush(planningGit{dir: f.endpoint, bare: true})
	}
	dest.PushEndpoint, dest.Transport = f.endpoint, "file"
	err := (hostContinuationRemote{}).push(ctx, dest, store, old, next)
	if err == nil && f.created {
		f.observation.Topic = next
	}
	return err
}

func (f *fixtureContinuationRemote) observeCandidateAppendix(ctx context.Context, i publicationIntent) (string, error) {
	text, err := implementationGitOutput(ctx, f.endpoint, "show", i.New+":"+i.SpecPath)
	return digestBytes([]byte(text)), err
}

func (f *fixtureContinuationRemote) observeInitial(ctx context.Context, i publicationIntent) (publicationObservation, error) {
	f.probes++
	count := 0
	if f.created {
		count++
	}
	refs := continuationObservation{
		Draft:      continuationDraft{RepositoryID: f.observation.Draft.RepositoryID},
		Repository: f.observation.Repository, BaseRef: f.observation.BaseRef, TopicRef: f.observation.TopicRef,
		DefaultRef: f.observation.DefaultRef,
	}
	destination := i.Destination
	destination.PushEndpoint, destination.Transport = f.endpoint, "file"
	err := observeContinuationGit(ctx, destination, &refs)
	o := publicationObservation{Refs: refs, MatchingPRs: &count}
	if i.Kind == "create" {
		var readErr error
		o.AppendixSHA256, readErr = f.readAppendix(ctx, i)
		err = errors.Join(err, readErr)
	}
	if f.afterObserve != nil {
		f.afterObserve()
	}
	return o, err
}

func (f *fixtureContinuationRemote) fetchBase(ctx context.Context, store planningGit, d draftIntent) error {
	d.PushEndpoint, d.Transport = f.endpoint, "file"
	return (hostContinuationRemote{}).fetchBase(ctx, store, d)
}

func (f *fixtureContinuationRemote) create(ctx context.Context, i publicationIntent, body string) (publicationPull, error) {
	f.created = true
	f.creationCount++
	f.body = body
	f.observation.Topic = i.New
	f.metadata = *i.Create
	r := f.observation
	p := publicationPull{Number: r.Draft.Number, NodeID: r.Draft.NodeID, URL: r.Draft.URL, Title: f.metadata.Title, Body: &body, Created: f.metadata.Started, State: r.State, Draft: r.IsDraft}
	p.User.Login = f.metadata.Creator
	p.Base.Ref, p.Head.Ref = strings.TrimPrefix(r.BaseRef, "refs/heads/"), strings.TrimPrefix(r.TopicRef, "refs/heads/")
	p.Base.SHA, p.Head.SHA = r.Base, r.Topic
	p.Base.Repo.ID, p.Head.Repo.ID = r.BaseRepositoryID, r.TopicRepositoryID
	_, repo, _ := strings.Cut(r.Repository, "/")
	p.Base.Repo.FullName, p.Head.Repo.FullName = repo, repo
	return p, nil
}

func (f *fixtureContinuationRemote) observeCreated(ctx context.Context, i publicationIntent, _ continuationDraft) (publicationObservation, error) {
	o, err := f.observeBoundDraft(ctx, i)
	o.MatchingPRs = new(1)
	return o, err
}

func (f *fixtureContinuationRemote) readAppendix(ctx context.Context, i publicationIntent) (string, error) {
	spec := i.locator() + ":" + i.SpecPath
	blob, err := implementationGitOutput(ctx, f.endpoint, "rev-parse", spec)
	if err != nil || strings.TrimSpace(blob) != strings.Fields(i.SpecEntry)[2] {
		return "", errors.New("wrong historical blob")
	}
	raw, err := implementationGitOutput(ctx, f.endpoint, "cat-file", "blob", spec)
	return digestBytes([]byte(raw)), err
}

func (f *fixtureContinuationRemote) observeBoundDraft(ctx context.Context, i publicationIntent) (publicationObservation, error) {
	refs, err := f.observe(ctx, i.Destination, f.observation.Draft)
	digest, readErr := f.readAppendix(ctx, i)
	o := publicationObservation{Refs: refs, Title: f.metadata.Title, BodySHA256: digestBytes([]byte(f.body)), Creator: f.metadata.Creator, Created: f.metadata.Started, AppendixSHA256: digest}
	if f.drift != nil {
		f.drift(&o)
	}
	return o, errors.Join(err, readErr)
}

func setupContinuationFixture(t *testing.T, fault string) (fixture, approvedPlan, jobOutcome, continuationDecision, publicationJournal, *fixtureContinuationRemote) {
	t.Helper()
	return setupContinuationFixtureWithSpec(t, fault, fixtureSpec)
}

func setupContinuationFixtureWithSpec(t *testing.T, fault, spec string) (fixture, approvedPlan, jobOutcome, continuationDecision, publicationJournal, *fixtureContinuationRemote) {
	t.Helper()
	return runContinuationOrigin(t, t, fault, spec, "").openDraft(t, fault)
}

type reviewedOrigin struct {
	f             fixture
	plan          approvedPlan
	out           jobOutcome
	collectStderr []byte
	remoteLog     string
}

func (origin reviewedOrigin) logCollectStderrOnFailure(t *testing.T) {
	t.Helper()
	if t.Failed() {
		t.Logf("original fixture collect stderr: %s", origin.collectStderr)
	}
}

func runContinuationOrigin(t, owner *testing.T, fault, spec string, allowance validationAllowance) reviewedOrigin {
	t.Helper()
	return runOriginWithChecks(t, owner, fault, spec, allowance, repairCheckNames, false)
}

func runOriginWithChecks(t, owner *testing.T, fault, spec string, allowance validationAllowance, privateChecks []string, capped bool, final ...string) (origin reviewedOrigin) {
	t.Helper()
	requireOwnerFixtureHost(t)
	t.Cleanup(func() { origin.logCollectStderrOnFailure(t) })
	checks := []string{"verify", "literal"}
	if fault == "rounds-private-original" || len(final) > 1 {
		checks = repairCheckNames
	}
	f, brief := managedPlanningFixtureWithOwner(t, owner, true, checks)
	if len(final) > 1 && fault != "rounds-private-original" {
		seedPrivateCheckInputs(t, f, &brief)
	}
	if fault == "rounds-private-original" {
		seedPrivateCheckInputs(t, f, &brief)
		brief.RequiredChecks = privateChecks
		origin.remoteLog = installLocalRemoteTripwires(t, filepath.Join(f.base, "bin"), fixtureValue(exec.LookPath("git")))
	}
	if len(final) > 0 {
		brief.FinalChecks = final
		if fault != "rounds-private-original" {
			brief.RequiredChecks = []string{"literal"}
			if len(final) > 1 {
				brief.RequiredChecks = []string{"status-collection", "offline-go"}
			}
		}
	}
	brief.DraftIntent = fixtureDraftIntent(brief)
	brief.Limits = planningLimits{new(int64(0)), new(int64(142)), allowance}
	var prepared preparedPlan
	if fault == "rounds-original" && allowance == "" {
		prepared = legacyValidationPreparation(t, brief)
	} else {
		planSuccess(t, brief, &prepared, "prepare")
	}
	writeDraft(t, prepared, spec)
	var review reviewProposal
	planSuccess(t, nil, &review, "review", prepared.JobID)
	approval := planningApproval{Binding: review.Binding, Decision: "owner approved revised fixture spec", DraftReviewSHA256: draftReviewHash(review.DraftReviewSHA256), DraftOwnerResponse: "1"}
	if fault == "rounds-private-original" {
		if review.PreDraft == nil || !strings.Contains(review.PreDraft.Scope, "all verified in-scope blockers regardless of count") || !strings.Contains(review.PreDraft.Scope, "assignment, time and evidence limits") || review.PreDraft.Slots != 1 || review.PreDraft.ActiveSeconds != *prepared.Limits.ActiveSeconds || review.RoundPolicy == nil || *review.RoundPolicy != (draftRoundPolicy{2, 3, true, 1, 1, allowance}) {
			t.Fatalf("unexpected private or automatic review: %+v", review)
		}
	}
	if fault == "rounds-original" {
		// Exercise the existing post-draft policy with its original grant.
		approval.DraftReviewSHA256 = draftReviewHash(prepared.legacyRoundsDigest(approval.Binding))
	} else if fault != "rounds-private-original" {
		// Keep the one-off fixtures on the previously issued scope of authority.
		approval.DraftReviewSHA256 = draftReviewHash(prepared.draftReviewDigest(approval.Binding))
	}
	approval.Consumption = planningConsumption{new(int64(1)), new(int64(22))}
	restricted := approval
	restricted.DraftOwnerResponse = "1, but do not push any follow-up"
	planFails(t, restricted, "exact unrestricted standard draft choice", "seal", prepared.JobID)
	if fault == "rounds-private-original" {
		downgrade := approval
		downgrade.DraftReviewSHA256 = draftReviewHash(prepared.legacyRoundsDigest(approval.Binding))
		planFails(t, downgrade, "exact recorded draft review", "seal", prepared.JobID)
		path := filepath.Join(prepared.directory(), draftReviewFile)
		pin := contents(t, path)
		fixtureOK(os.Remove(path))
		planFails(t, downgrade, "exact recorded draft review", "seal", prepared.JobID)
		planFails(t, approval, "exact recorded draft review", "seal", prepared.JobID)
		assertAbsent(t, filepath.Join(prepared.directory(), handoffFile))
		write(t, path, pin, 0600)
		historical := approval
		historical.DraftReviewSHA256 = draftReviewHash(prepared.preDraftReviewDigest(review.Binding, prepared.cappedPreDraftPolicy()))
		planFails(t, historical, "exact recorded draft review", "seal", prepared.JobID)
		if capped {
			// Restore only the historical review pin. Seal, owner evidence,
			// execution and all check and report receipts use production commands.
			fixtureOK(replaceJSON(prepared.directory(), draftReviewFile, ".draft-reviewed-", reviewedDraft{review.Binding, string(historical.DraftReviewSHA256)}, true))
			planFails(t, approval, "exact recorded draft review", "seal", prepared.JobID)
			approval = historical
		}
	} else {
		seedHistoricalDraftSeal(t, prepared, approval)
	}
	var a approvedPlan
	planSuccess(t, approval, &a, "seal", prepared.JobID)
	dir := a.directory()
	// Capture diagnostics during setup, including when it aborts. The original
	// trees may be moved into the seed or removed before failure logging.
	defer func() {
		origin.collectStderr, _ = os.ReadFile(filepath.Join(dir, jobAttemptDir, "implementation-1", "collect", "stderr"))
	}()
	write(t, filepath.Join(dir, "fixture-candidate"), "final", 0600)
	write(t, filepath.Join(dir, "fixture-review-fault"), fault, 0600)
	outcome := "reviews_complete_no_findings"
	hasFindings := fault == "rounds-private-original" || fault == "rounds-original" || fault == "draft-findings" || fault == "automatic-draft-findings" || fault == "draft-findings-limit"
	if hasFindings {
		outcome = ownerFindingsOutcome
	}
	requireJobState(t, f, a.JobID, "run", 0, outcome, "removed", "--implement")
	out := requireJobState(t, f, a.JobID, "status", 0, outcome, "removed")
	return reviewedOrigin{f: f, plan: a, out: out, remoteLog: origin.remoteLog}
}

func seedHistoricalDraftSeal(t *testing.T, p preparedPlan, approval planningApproval) {
	t.Helper()
	// Reproduce the completed seal and decision files from before draft review
	// pins existed. Callers then exercise the production verification paths.
	fixtureOK(os.Remove(filepath.Join(p.directory(), draftReviewFile)))
	fixtureOK(p.checkApproval(approval))
	copyBytes := []byte(contents(t, p.proposalPath(approval.Binding.SHA256)))
	sealed := fixtureValue(p.sealReviewed(approval, copyBytes))
	if p.Version == 1 {
		fixtureOK(os.Remove(filepath.Join(p.directory(), sealBindingFile)))
		fixtureOK(saveJSON(p.directory(), draftPreparationFile, preparedDigest(p)))
	}
	if sealed.hasPreDraftGrant() {
		t.Fatal("historical seal gained pre-draft authority")
	}
}

// Collect separately for each case. The receipt pins the delivery directory's
// device and inode, and each simulated publication needs its own bare remote.
func (origin reviewedOrigin) openDraft(t *testing.T, fault string) (fixture, approvedPlan, jobOutcome, continuationDecision, publicationJournal, *fixtureContinuationRemote) {
	t.Helper()
	f, a, out := origin.f, origin.plan, origin.out
	dir := a.directory()
	hasFindings := out.Outcome == ownerFindingsOutcome
	if hasFindings {
		_, diag, code := runCollectCLI(t, f, a.JobID, "--for-draft")
		if code != 0 {
			t.Fatalf("original draft collection: %s", diag)
		}
	} else {
		_, diag, code := runCollectCLI(t, f, a.JobID)
		if code != 0 {
			t.Fatalf("original collection: %s", diag)
		}
	}
	var collection continuationCollection
	fixtureOK(readJobJSON(filepath.Join(dir, "delivery.git"), continuationCollectionFile, &collection))
	remote, input := initialDraftFixture(t, f, a, out, collection.Result.DeliveryGitDir)
	draft := remote.observation.Draft
	if fault == "draft-findings" {
		for _, test := range []struct {
			change func(*draftPublicationInput)
			reason string
		}{
			{func(i *draftPublicationInput) { i.Outgoing.ScopeVerified = false }, "Lead inspection"},
			{func(i *draftPublicationInput) { i.Outgoing.DiffSHA256 = strings.Repeat("a", 64) }, "exact inspected outgoing history"},
			{func(i *draftPublicationInput) { i.Findings = nil }, "missing an exact open finding"},
		} {
			bad := input
			test.change(&bad)
			_, err := openManagedDraft(t.Context(), a.JobID, bad, remote)
			if err == nil || !strings.Contains(err.Error(), test.reason) || remote.probes != 0 || remote.pushes != 0 || remote.created {
				t.Fatalf("initial draft failed to fence %q: %v", test.reason, err)
			}
			assertAbsent(t, filepath.Join(dir, publicationFile))
		}
	}
	remote.originalInput = input
	opened, err := runInitialDraftFixtureCLI(t, a.JobID, remote, string(fixtureValue(json.Marshal(input))))
	if err != nil || opened.After.Refs.Draft != draft || remote.pushes != 1 || !remote.created {
		t.Fatalf("ordinary fixture draft did not open: %+v, %v", opened, err)
	}
	body := fixtureValue(input.inspectedBody(t.Context(), a, out, collection.Result.DeliveryGitDir))
	appendix := "/blob/" + a.CommitID + "/" + strings.ReplaceAll(a.SpecPath, " ", "%20")
	if remote.body != body || !strings.Contains(body, appendix) || (len(input.Findings) != 0 && (!strings.Contains(body, "Reviewed revision "+out.Candidate) || !strings.Contains(body, input.Findings[0].Summary))) {
		t.Fatalf("draft body did not bind appendix and findings: %s", body)
	}
	remote.probes, remote.pushes = 0, 0
	var journal publicationJournal
	fixtureOK(readJobJSON(dir, publicationFile, &journal))
	decision := continuationDecision{OriginalJob: a.JobID, Candidate: out.Candidate, Decision: "Address the missing alternate case.",
		Requirement: "Verify application behavior", Assignment: "Cover the alternate application input.", ScopeReason: "The approved behavior already applies to the alternate input.",
		PlanningSeconds: new(int64(1))}
	if hasFindings {
		tests := out.Reviews[2]
		for n, finding := range tests.Report.Findings {
			decision.Findings = append(decision.Findings, continuationSelection{tests.Pass, tests.EvidenceSHA256, n, finding.Location})
		}
	}
	return f, a, out, decision, journal, remote
}

func initialDraftFixture(t *testing.T, f fixture, a approvedPlan, out jobOutcome, store string) (*fixtureContinuationRemote, draftPublicationInput) {
	t.Helper()
	dest := *a.DraftIntent
	endpoint := filepath.Join(t.TempDir(), "draft.git")
	fixtureValue((planningGit{dir: f.root}).input("", []string{"GIT_ALLOW_PROTOCOL=file"}, "clone", "--bare", "--no-hardlinks", store, endpoint))
	git(t, endpoint, "update-ref", dest.BaseRef, a.BaseID)
	git(t, endpoint, "update-ref", "-d", dest.TopicRef, out.Candidate)
	draft := continuationDraft{RepositoryID: 19, Number: 42, NodeID: "PR_fixture", URL: "https://" + dest.Repository + "/pull/42"}
	remote := &fixtureContinuationRemote{endpoint: endpoint, observation: continuationObservation{
		Draft: draft, Repository: dest.Repository, BaseRepositoryID: draft.RepositoryID, TopicRepositoryID: draft.RepositoryID,
		BaseRef: dest.BaseRef, TopicRef: dest.TopicRef, DefaultRef: dest.BaseRef, Base: a.BaseID, State: "open", IsDraft: true,
	}}
	// Exercise the ordinary initial delivery workflow, including the absence
	// lease on the bare remote and a separate simulated PR creation effect.
	input := draftPublicationInput{Candidate: out.Candidate, Title: "Fixture draft", Body: "Fixture implementation summary.", Creator: "fixture",
		Outgoing: draftInspection{Candidate: out.Candidate, ScopeVerified: true, ExposureVerified: true,
			InspectionDecision: "Lead inspected exact fixture history",
			DiffSHA256:         fixtureValue(continuationPatchDigest(t.Context(), store, a.BaseID, out.Candidate))},
	}
	for _, review := range out.Reviews {
		for index, finding := range review.Report.Findings {
			input.Findings = append(input.Findings, draftFinding{review.Pass, index, review.EvidenceSHA256, finding.Observation})
		}
	}
	return remote, input
}

func runContinuationFixture(t *testing.T, prepared preparedPlan, f fixture, candidate, reviewFault, outcome string, code int) approvedPlan {
	t.Helper()
	var proposal reviewProposal
	planSuccess(t, nil, &proposal, "review", prepared.JobID)
	approval := planningApproval{Binding: proposal.Binding, Decision: prepared.RepairProof.Decision, Consumption: prepared.RepairProof.Carried}
	var sealed approvedPlan
	planSuccess(t, approval, &sealed, "seal", prepared.JobID)
	write(t, filepath.Join(sealed.directory(), "fixture-candidate"), candidate, 0600)
	write(t, filepath.Join(sealed.directory(), "fixture-review-fault"), reviewFault, 0600)
	write(t, filepath.Join(sealed.directory(), "fixture-expected-start"), sealed.RepairProof.Start, 0600)

	requireJobState(t, f, sealed.JobID, "run", code, outcome, "removed", "--implement")
	return sealed
}

func TestManagedComposeReviewedContinuationDelivery(t *testing.T) {
	for _, effect := range []string{"confirmed", "competing-write", "draft-closed"} {
		t.Run(effect, func(t *testing.T) {
			f, original, prior, decision, _, remote := setupContinuationFixture(t, "draft-findings")
			dir := original.directory()
			originalReport := contents(t, filepath.Join(prior.Reviews[2].Evidence, "result.json"))
			round := decision
			round.AutomaticReviewRepair = true
			round.Rounds = &roundPrepareInput{Ordinal: 1}
			probesBefore := remote.probes
			if _, err := prepareContinuation(t.Context(), round, remote); err == nil ||
				!strings.Contains(err.Error(), "sealed three-attempt") || remote.probes != probesBefore {
				t.Fatal("a real v1 seal gained a v2 attempt")
			}

			before := continuationDigest(original)
			prepared, err := prepareContinuation(t.Context(), decision, remote)
			if err != nil {
				t.Fatal(err)
			}
			if prepared.BaseID != original.BaseID || prepared.RepairProof.Appendix != original.CommitID ||
				prepared.RepairProof.Start != prior.Candidate || *prepared.RepairProof.Carried.Corrections != 1 ||
				*prepared.RepairProof.Carried.ActiveSeconds != *prior.Consumption.ActiveSeconds+1 ||
				strings.TrimSpace(git(t, prepared.Checkout, "rev-parse", "HEAD")) != prior.Candidate {
				t.Fatalf("prepared checkout or cumulative allowance changed: %+v", prepared)
			}
			probes := remote.probes
			if _, err := prepareContinuation(t.Context(), decision, remote); err == nil || remote.probes != probes {
				t.Fatalf("duplicate reservation contacted draft: %v", err)
			}
			p := runContinuationFixture(t, prepared, f, "final", "continuation-repair", "reviews_complete_no_findings", 0)
			out := requireJobState(t, f, p.JobID, "status", 0, "reviews_complete_no_findings", "removed")
			if out.Candidate == prior.Candidate || *out.ValidationCorrections != 0 || *out.Consumption.Corrections != 1 {
				t.Fatalf("wrong continued outcome: %+v", out)
			}
			_, diag, code := runCollectCLI(t, f, p.JobID)
			if code != 0 {
				t.Fatalf("collect continuation: %s", diag)
			}
			fixtureValue(closeContinuation(t.Context(), p.JobID))
			store := filepath.Join(p.directory(), "delivery.git")
			inspection := continuationInspection{
				OriginalJob: original.JobID, NewJob: p.JobID, Old: prior.Candidate, New: out.Candidate,
				RepairDiffSHA256:   fixtureValue(continuationPatchDigest(t.Context(), store, prior.Candidate, out.Candidate)),
				OutgoingDiffSHA256: fixtureValue(continuationPatchDigest(t.Context(), store, original.BaseID, out.Candidate)),
				ScopeVerified:      true, ExposureVerified: true, ChecksPreserved: true,
				Dispositions: []continuationFindingDisposition{{Selection: &decision.Findings[0], Evidence: "alternate input now has an exact assertion"}},
			}
			if effect == "confirmed" {
				for _, gitDrift := range []bool{true, false} {
					if gitDrift {
						git(t, remote.endpoint, "update-ref", original.DraftIntent.TopicRef, original.CommitID, prior.Candidate)
					} else {
						remote.observation.Topic = original.CommitID
					}
					if _, err := publishContinuation(t.Context(), inspection, remote); err == nil ||
						!strings.Contains(err.Error(), "agree on the pinned open draft") || remote.pushes != 0 {
						t.Fatalf("independent head drift reached publish (Git drift=%t): %v", gitDrift, err)
					}
					if gitDrift {
						git(t, remote.endpoint, "update-ref", original.DraftIntent.TopicRef, prior.Candidate, original.CommitID)
					} else {
						remote.observation.Topic = prior.Candidate
					}
				}
			}
			var want = out.Candidate
			if effect == "competing-write" {
				want = original.CommitID
				remote.beforePush = func(g planningGit) {
					fixtureValue(g.output("update-ref", original.DraftIntent.TopicRef, want, prior.Candidate))
				}
			}
			if effect == "draft-closed" {
				remote.afterPush = func(o *continuationObservation) { o.State = "closed" }
			}
			result, err := publishContinuation(t.Context(), inspection, remote)
			if (err == nil) != (effect == "confirmed") || remote.pushes != 1 {
				t.Fatalf("unexpected push disposition: %+v, %v, pushes %d", result, err, remote.pushes)
			}
			probes = remote.probes
			if _, err := publishContinuation(t.Context(), inspection, remote); err == nil || remote.probes != probes || remote.pushes != 1 {
				t.Fatalf("effect replay was not fenced: %v", err)
			}
			if got := strings.TrimSpace(git(t, remote.endpoint, "rev-parse", original.DraftIntent.TopicRef)); got != want {
				t.Fatalf("remote topic is %s, want %s", got, want)
			}
			var recorded publicationJournal
			fixtureOK(readJobJSON(dir, publicationFile, &recorded))
			if len(recorded.Effects) != 3 {
				t.Fatalf("publication effect history changed: %+v", recorded)
			}
			correction := recorded.Effects[2]
			if correction.Intent.Continuation == nil || correction.Disposition == nil ||
				correction.Disposition.IntentSHA256 != continuationDigest(correction.Intent) ||
				correction.Intent.Old != prior.Candidate || correction.Intent.New != out.Candidate ||
				correction.Disposition.After.Refs.GitTopic != want ||
				(correction.Disposition.Outcome == "confirmed") != (effect == "confirmed") ||
				effect == "draft-closed" && correction.Disposition.After.Refs.State != "closed" {
				t.Fatalf("publication evidence changed: %+v", correction)
			}
			if actual := fixtureValue(readSealedJob(dir)); continuationDigest(actual) != before ||
				contents(t, filepath.Join(prior.Reviews[2].Evidence, "result.json")) != originalReport ||
				strings.TrimSpace(git(t, filepath.Join(dir, "delivery.git"), "rev-parse", "HEAD")) != prior.Candidate {
				t.Fatal("original private delivery, seal or review was mutated")
			}
		})
	}
}

func TestManagedComposeReviewedContinuationDrift(t *testing.T) {
	_, original, prior, decision, _, remote := setupContinuationFixture(t, "draft-findings")
	dir := original.directory()
	journalPath := filepath.Join(dir, publicationFile)
	receipt := filepath.Join(dir, "delivery.git", continuationCollectionFile)
	for _, test := range []struct {
		name, diagnostic string
		probes           int
		change           func(*continuationDecision, *publicationJournal)
		path             string
		contents         func(string) string
	}{
		{name: "candidate", diagnostic: "exact sealed draft decision", change: func(d *continuationDecision, _ *publicationJournal) {
			d.Candidate = original.CommitID
		}},
		{name: "journal-only decision", diagnostic: "exact sealed draft decision", change: func(_ *continuationDecision, j *publicationJournal) {
			for n := range j.Effects {
				e := &j.Effects[n]
				e.Intent.Decision += " gives unrestricted authority"
				e.Disposition.IntentSHA256 = continuationDigest(e.Intent)
			}
		}},
		{name: "journal-only authority flag", diagnostic: "unknown field", path: journalPath, contents: func(contents string) string {
			return strings.Replace(contents, "{", `{"allows_topic_fast_forward":true,`, 1)
		}},
		{name: "destination", diagnostic: "exact sealed draft decision", change: func(_ *continuationDecision, j *publicationJournal) {
			e := &j.Effects[0]
			e.Intent.Destination.PushEndpoint += "-other"
			e.Disposition.IntentSHA256 = continuationDigest(e.Intent)
		}},
		{name: "mutually consistent wrong outgoing digest", diagnostic: "outgoing history digest differs", change: func(_ *continuationDecision, j *publicationJournal) {
			for n := range j.Effects {
				e := &j.Effects[n]
				e.Intent.Outgoing.DiffSHA256 = strings.Repeat("1", 64)
				e.Disposition.IntentSHA256 = continuationDigest(e.Intent)
			}
		}},
		{name: "outstanding effect", diagnostic: "confirmed disposition", change: func(_ *continuationDecision, j *publicationJournal) {
			j.Effects[1].Disposition = nil
		}},
		{name: "push observation reused as create", diagnostic: "observed draft differs", change: func(_ *continuationDecision, j *publicationJournal) {
			j.Effects[1].Disposition.After = j.Effects[0].Disposition.After
		}},
		{name: "create observation reused as push", diagnostic: "no matching pull request", change: func(_ *continuationDecision, j *publicationJournal) {
			j.Effects[0].Disposition.After = j.Effects[1].Disposition.After
		}},
		{name: "unknown allowance", diagnostic: "remaining active allowance", change: func(d *continuationDecision, _ *publicationJournal) {
			d.PlanningSeconds = nil
		}},
		{name: "exhausted allowance", diagnostic: "remaining active allowance", change: func(d *continuationDecision, _ *publicationJournal) {
			d.PlanningSeconds = original.Limits.ActiveSeconds
		}},
		{name: "missing owner decision evidence", diagnostic: "read sealed draft decision evidence", path: filepath.Join(dir, draftDecisionFile)},
		{name: "contradictory unopened PR state", diagnostic: "no matching pull request", change: func(_ *continuationDecision, j *publicationJournal) {
			e := &j.Effects[0]
			e.Intent.Before.Refs.Topic = prior.Candidate
			e.Disposition.IntentSHA256 = continuationDigest(e.Intent)
		}},
		{name: "duplicate journal key", diagnostic: "duplicate JSON key", path: journalPath, contents: func(contents string) string {
			return strings.Replace(contents, "\"effects\":", "\"effects\":[],\"effects\":", 1)
		}},
		{name: "duplicate collection key", diagnostic: "duplicate JSON key", path: receipt, contents: func(contents string) string {
			return strings.Replace(contents, "\"mode\":", "\"mode\":\"ordinary\",\"mode\":", 1)
		}},
		{name: "missing collection", diagnostic: "read exact collection receipt", path: receipt},
		{name: "changed collection", diagnostic: "collection receipt does not bind", path: receipt, contents: func(contents string) string {
			return strings.ReplaceAll(contents, prior.Candidate, original.CommitID)
		}},
		{name: "review report", diagnostic: "review", path: filepath.Join(prior.Reviews[2].Evidence, "result.json"), contents: func(contents string) string {
			return contents + " "
		}},
		{name: "cleanup", diagnostic: "confirmed removal", path: filepath.Join(dir, jobCleanupFile), contents: func(_ string) string {
			return "{}"
		}},
		{name: "wrong PR", diagnostic: "agree on the pinned open draft", probes: 1, change: func(_ *continuationDecision, _ *publicationJournal) { remote.observation.Draft.Number++ }},
		{name: "Git head drift only", diagnostic: "agree on the pinned open draft", probes: 1, change: func(_ *continuationDecision, _ *publicationJournal) {
			git(t, remote.endpoint, "update-ref", original.DraftIntent.TopicRef, original.CommitID)
		}},
		{name: "PR head drift only", diagnostic: "agree on the pinned open draft", probes: 1, change: func(_ *continuationDecision, _ *publicationJournal) {
			remote.observation.Topic = original.CommitID
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			d := decision
			var j publicationJournal
			fixtureOK(readJobJSON(dir, publicationFile, &j))
			if test.change != nil {
				previous := remote.observation
				defer func() { remote.observation = previous }()
				defer git(t, remote.endpoint, "update-ref", original.DraftIntent.TopicRef, prior.Candidate)
				test.change(&d, &j)
				originalJournal := contents(t, journalPath)
				fixtureOK(replaceJSON(dir, publicationFile, ".publication-", j, true))
				defer write(t, journalPath, originalJournal, 0600)
			}
			if test.path != "" {
				old := contents(t, test.path)
				defer write(t, test.path, old, 0600)
				if test.contents == nil {
					fixtureOK(os.Remove(test.path))
				} else {
					write(t, test.path, test.contents(old), 0600)
				}
			}
			probes := remote.probes
			if _, err := prepareContinuation(t.Context(), d, remote); err == nil || !strings.Contains(err.Error(), test.diagnostic) ||
				remote.probes-probes != test.probes || remote.pushes != 0 {
				t.Fatalf("drift did not stop at expected gate: error=%v, remote reads=%d", err, remote.probes-probes)
			}
			assertAbsent(t, filepath.Join(dir, continuationFile))
		})
	}
}

func TestManagedComposeReviewedContinuationJournalCannotAuthorizeLocalSeal(t *testing.T) {
	_, original, prior, decision, journal, remote := setupContinuationFixture(t, "draft-findings")
	dir := original.directory()
	original.Approval.DraftReviewSHA256 = ""
	original.Approval.DraftOwnerResponse = ""
	original.Approval.Decision = "Run locally without pushing"
	fixtureOK(replaceJSON(dir, handoffFile, ".fixture-", original, true))
	// Seed a valid local seal so the journal itself is tested as authority.
	write(t, filepath.Join(dir, sealBindingFile), string(original.sealBinding()), 0600)
	local := fixtureValue(readSealedJob(dir))
	if _, authorized := local.draftAuthority(); authorized {
		t.Fatal("test needs a valid seal for local implementation only")
	}
	for n := range journal.Effects {
		e := &journal.Effects[n]
		e.Intent.Decision = original.Approval.Decision
		e.Intent.HandoffSHA256 = handoffDigest(original)
		e.Disposition.IntentSHA256 = continuationDigest(e.Intent)
	}
	fixtureOK(replaceJSON(dir, publicationFile, ".publication-", journal, true))
	_, err := prepareContinuation(t.Context(), decision, remote)
	if err == nil || !strings.Contains(err.Error(), "modern sealed draft decision") || remote.probes != 0 || remote.pushes != 0 {
		t.Fatalf("journal manufactured authority for a local seal: %v", err)
	}
	assertAbsent(t, filepath.Join(dir, continuationFile))
	topic := strings.TrimSpace(git(t, remote.endpoint, "rev-parse", original.DraftIntent.TopicRef))
	if topic != prior.Candidate {
		t.Fatalf("remote topic changed to %s", topic)
	}
}

func TestManagedComposeReviewedContinuationRechecksCollection(t *testing.T) {
	f, original, prior, decision, _, remote := setupContinuationFixture(t, "draft-findings")
	prepared := fixtureValue(prepareContinuation(t.Context(), decision, remote))
	var proposal reviewProposal
	planSuccess(t, nil, &proposal, "review", prepared.JobID)
	approval := planningApproval{Binding: proposal.Binding, Decision: prepared.RepairProof.Decision, Consumption: prepared.RepairProof.Carried}
	dir := original.directory()
	receipt := filepath.Join(dir, "delivery.git", continuationCollectionFile)
	originalBytes := contents(t, receipt)
	originalProbes := remote.probes
	checkUnused := func() {
		t.Helper()
		var reservation continuationReservation
		fixtureOK(readJobJSON(dir, continuationFile, &reservation))
		if reservation.Claim != "" || remote.probes != originalProbes || remote.pushes != 0 {
			t.Fatalf("blocked evidence recheck had effects: claim=%q probes=%d pushes=%d", reservation.Claim, remote.probes, remote.pushes)
		}
		assertAbsent(t, filepath.Join(prepared.directory(), jobAttemptDir))
	}
	fixtureOK(os.Remove(receipt))
	planFails(t, approval, "read exact collection receipt", "seal", prepared.JobID)
	assertAbsent(t, filepath.Join(prepared.directory(), handoffFile))
	checkUnused()
	// The same decoded receipt with different raw bytes is also a mismatch.
	write(t, receipt, originalBytes+" ", 0600)
	planFails(t, approval, "original collection evidence changed", "seal", prepared.JobID)
	assertAbsent(t, filepath.Join(prepared.directory(), handoffFile))
	checkUnused()
	write(t, receipt, originalBytes, 0600)
	var sealed approvedPlan
	planSuccess(t, approval, &sealed, "seal", prepared.JobID)
	for _, test := range []struct {
		remove     bool
		diagnostic string
	}{
		{true, "read exact collection receipt"},
		{false, "original collection evidence changed"},
	} {
		if test.remove {
			fixtureOK(os.Remove(receipt))
		} else {
			write(t, receipt, originalBytes+" ", 0600)
		}
		_, code, diag := runSandboxCLI(t, f, prepared.JobID, "run", "--implement")
		if code == 0 || !strings.Contains(diag, test.diagnostic) {
			t.Fatalf("dispatch missed %q: exit=%d, stderr=%q", test.diagnostic, code, diag)
		}
		checkUnused()
		write(t, receipt, originalBytes, 0600)
	}
	if topic := strings.TrimSpace(git(t, remote.endpoint, "rev-parse", original.DraftIntent.TopicRef)); topic != prior.Candidate {
		t.Fatalf("remote topic changed to %s", topic)
	}
}

func TestManagedComposeReviewedContinuationNoFinding(t *testing.T) {
	_, a, out, decision, _, remote := setupContinuationFixture(t, "")
	if _, err := prepareContinuation(t.Context(), decision, remote); err == nil || remote.probes != 0 {
		t.Fatalf("complete reviews alone admitted a continuation: %v", err)
	}
	assertAbsent(t, filepath.Join(a.directory(), continuationFile))
	acceptance := continuationAcceptance{Candidate: out.Candidate, Finding: reviewFinding{
		Location:    reviewLocation{Kind: "source", Revision: &out.Candidate, Reference: "application.txt", Position: new("1")},
		Observation: "The literal value omits alternate input.", Impact: "Alternate input cannot be processed.",
	}}
	data := fixtureValue(json.Marshal(acceptance))
	write(t, filepath.Join(a.directory(), "lead-acceptance-finding.json"), string(data), 0600)
	decision.AcceptanceSHA256 = digestBytes(data)
	if _, err := prepareContinuation(t.Context(), decision, remote); err != nil {
		t.Fatal(err)
	}
}

func TestManagedComposeReviewedContinuationRejectsChangedSpec(t *testing.T) {
	start := strings.Repeat("b", 40)
	base := strings.Repeat("a", 40)
	entry := fmt.Sprintf("100644 blob %s\tspec.md\x00", strings.Repeat("1", 40))
	for _, observed := range []string{"", strings.Replace(entry, "100644", "100755", 1), strings.Replace(entry, "1111", "2222", 1)} {
		get := func(args ...string) (string, error) {
			switch args[0] {
			case "rev-list":
				return start + " " + base + "\n", nil
			case "ls-tree":
				return observed, nil
			default:
				return "", errors.New("unexpected git operation")
			}
		}
		if err := verifyContinuationSpecHistory(get, base, start, "spec.md", entry); err == nil {
			t.Fatal("changed spec passed continuation history verification")
		}
	}
}

func TestManagedComposeReviewedContinuationStopsUndeliverableCandidate(t *testing.T) {
	for _, tc := range []struct {
		name, value, fault, outcome string
		code                        int
	}{
		{"failed-check", "intermediate", "", "validation_failed", 1},
		{"review-gap", "final", "coverage-gap", "reviews_incomplete", 1},
		{"remaining-finding", "final", "draft-findings", ownerFindingsOutcome, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, original, prior, decision, _, remote := setupContinuationFixture(t, "draft-findings")
			prepared := fixtureValue(prepareContinuation(t.Context(), decision, remote))
			p := runContinuationFixture(t, prepared, f, tc.value, tc.fault, tc.outcome, tc.code)
			closed := fixtureValue(closeContinuation(t.Context(), p.JobID))
			if closed.Outcome != tc.outcome || closed.ValidationCorrections != 0 || closed.ReviewCorrections != 0 ||
				closed.Consumption.Corrections == nil || *closed.Consumption.Corrections != 1 {
				t.Fatalf("unexpected rejected closure: %+v", closed)
			}
			if _, _, code := runCollectCLI(t, f, p.JobID); code == 0 {
				t.Fatal("undeliverable candidate was collected")
			}
			if _, _, code := runCollectCLI(t, f, p.JobID, "--for-draft"); code == 0 {
				t.Fatal("original findings exception was reused for the continuation")
			}
			probes := remote.probes
			if _, err := publishContinuation(t.Context(), continuationInspection{
				OriginalJob: original.JobID, NewJob: p.JobID, Old: prior.Candidate, New: prior.Candidate,
			}, remote); err == nil || remote.probes != probes || remote.pushes != 0 {
				t.Fatalf("undeliverable candidate reached publication: %v", err)
			}
			if head := strings.TrimSpace(git(t, remote.endpoint, "rev-parse", original.DraftIntent.TopicRef)); head != prior.Candidate {
				t.Fatalf("draft topic changed to %s", head)
			}
		})
	}
}
