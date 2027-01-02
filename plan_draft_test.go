package main

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func fixtureDraftIntent(brief planningBrief) *draftIntent {
	return &draftIntent{
		Repository: fixtureGitHubRepo, PushEndpoint: "https://" + fixtureGitHubRepo + ".git",
		Transport: "https", BaseRef: brief.PRBaseRef, TopicRef: "refs/heads/" + brief.TopicBranch,
	}
}

func TestPlanDraftIntentValidation(t *testing.T) {
	f, brief := planningFixture(t, "")
	legacy := brief
	legacy.PublicationAuthorized = true
	planFails(t, legacy, "new preparations require publication_authorized: false", "prepare")
	for _, tc := range []struct {
		name string
		edit func(*draftIntent)
	}{
		{"invalid repository", func(d *draftIntent) { d.Repository = "https://" + d.Repository }},
		{"other endpoint", func(d *draftIntent) { d.PushEndpoint += "/elsewhere" }},
		{"credential", func(d *draftIntent) { d.PushEndpoint = "https://private@" + d.Repository }},
		{"query", func(d *draftIntent) { d.PushEndpoint += "?query=value" }},
		{"wrong transport", func(d *draftIntent) { d.Transport = "ssh" }},
		{"wrong base", func(d *draftIntent) { d.BaseRef = "refs/heads/main" }},
		{"wrong topic", func(d *draftIntent) { d.TopicRef = "refs/heads/elsewhere" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			brief.DraftIntent = fixtureDraftIntent(brief)
			tc.edit(brief.DraftIntent)
			planFails(t, brief, "draft_intent", "prepare")
		})
	}
	brief.DraftIntent = fixtureDraftIntent(brief)
	git(t, f.root, "remote", "add", "team/upstream", "https://"+fixtureGitHubRepo+".git")
	git(t, f.root, "update-ref", "refs/remotes/team/upstream/release", brief.BaseID)
	brief.PRBaseRef = "refs/remotes/team/upstream/release"
	brief.DraftIntent.BaseRef = "refs/heads/main"
	planFails(t, brief, "differs from the resolved planning branch", "prepare")
	brief.DraftIntent.BaseRef = "refs/heads/release"
	brief.DraftIntent.Transport = "ssh"
	brief.DraftIntent.PushEndpoint = "git@fixture.invalid:owner/repo.git"
	planSuccess(t, brief, nil, "prepare")
	git(t, f.root, "config", "--replace-all", "remote.team/upstream.fetch", "+refs/heads/renamed:refs/remotes/team/upstream/release")
	planFails(t, brief, "differs from the resolved planning branch", "prepare")
	brief.DraftIntent.BaseRef = "refs/heads/renamed"
	planSuccess(t, brief, nil, "prepare")
	git(t, f.root, "config", "--add", "remote.team/upstream.fetch", "+refs/heads/another:refs/remotes/team/upstream/release")
	planFails(t, brief, "does not resolve to one remote heads ref", "prepare")
}

func TestPlanDraftSealBindsExactReview(t *testing.T) {
	_, brief := planningFixture(t, "")
	brief.DraftIntent = fixtureDraftIntent(brief)
	var job preparedPlan
	planSuccess(t, brief, &job, "prepare")
	dir := job.directory()
	preparedBytes := contents(t, filepath.Join(dir, "prepared.json"))
	var proposal reviewProposal
	writeDraft(t, job, "# Doctor retry\r\n")
	planSuccess(t, nil, &proposal, "review", job.JobID)
	approval := planningApproval{
		Binding: proposal.Binding, Decision: "owner approved this exact draft",
		Consumption: planningConsumption{new(int64(0)), new(int64(12))}, DraftReviewSHA256: draftReviewHash(proposal.DraftReviewSHA256),
	}
	if !proposalDigest.MatchString(proposal.DraftReviewSHA256) {
		t.Fatalf("review did not return a SHA-256 digest: %+v", proposal)
	}
	replacement := job
	planSuccess(t, brief, &replacement, "prepare")
	writeDraft(t, replacement, contents(t, proposal.Copy))
	var newReview reviewProposal
	planSuccess(t, nil, &newReview, "review", replacement.JobID)
	copied := approval
	copied.Binding = newReview.Binding
	planFails(t, copied, "draft_review_sha256", "seal", replacement.JobID)

	for _, change := range []func(*preparedPlan){
		func(p *preparedPlan) {
			p.DraftIntent.Repository, p.DraftIntent.PushEndpoint = "fixture.invalid/team/other", "https://fixture.invalid/team/other.git"
		},
		func(p *preparedPlan) {
			p.DraftIntent.Transport, p.DraftIntent.PushEndpoint = "ssh", "ssh://git@"+p.DraftIntent.Repository+".git"
		},
		func(p *preparedPlan) {
			p.DraftIntent.PushEndpoint = strings.TrimSuffix(p.DraftIntent.PushEndpoint, ".git")
		},
		func(p *preparedPlan) { p.RequiredChecks = []string{"a changed required check"} },
		func(p *preparedPlan) { p.DraftIntent = nil },
	} {
		edited := job
		destination := *edited.DraftIntent
		edited.DraftIntent = &destination
		change(&edited)
		fixtureOK(saveJSON(dir, "prepared.json", edited))
		diagnostic := "draft preparation changed"
		if edited.DraftIntent == nil {
			diagnostic = "preparation record does not match the planning job"
		}
		planFails(t, nil, diagnostic, "review", job.JobID)
		planFails(t, approval, diagnostic, "seal", job.JobID)
	}
	write(t, filepath.Join(dir, "prepared.json"), preparedBytes, 0600)
	writeDraft(t, job, "# Changed spec\n")
	planFails(t, approval, "working spec differs", "seal", job.JobID)
	var revised reviewProposal
	planSuccess(t, nil, &revised, "review", job.JobID)
	bad := approval
	bad.Binding = revised.Binding
	planFails(t, bad, "draft_review_sha256", "seal", job.JobID)
	writeDraft(t, job, contents(t, proposal.Copy))
	for _, digest := range []string{`null`, `""`, `"malformed"`, `"` + strings.Repeat("a", 64) + `"`} {
		input := map[string]any{
			"binding": approval.Binding, "decision": approval.Decision, "consumption": approval.Consumption,
			"draft_review_sha256": json.RawMessage(digest),
		}
		planFails(t, input, "draft_review_sha256", "seal", job.JobID)
	}
	assertAbsent(t, filepath.Join(dir, pendingSeal))
	assertAbsent(t, filepath.Join(dir, handoffFile))

	var seal, replay approvedPlan
	planSuccess(t, approval, &seal, "seal", job.JobID)
	sealedBytes := contents(t, filepath.Join(dir, handoffFile))
	planSuccess(t, approval, &replay, "seal", job.JobID)
	if !reflect.DeepEqual(seal, replay) || contents(t, filepath.Join(dir, handoffFile)) != sealedBytes ||
		contents(t, filepath.Join(dir, "prepared.json")) != preparedBytes {
		t.Fatal("exact replay changed the seal or its preparation")
	}
	changed := approval
	changed.Decision = "different owner message"
	planFails(t, changed, "inconsistent", "seal", job.JobID)
	changed = approval
	changed.DraftReviewSHA256 = ""
	planFails(t, changed, "inconsistent", "seal", job.JobID)

	stored := fixtureValue(readSealedJob(dir))
	if intent, authorized := stored.draftAuthority(); !authorized || intent == nil || *intent != *brief.DraftIntent {
		t.Fatalf("valid combined seal did not preserve destination: %+v", stored)
	}
	seal.Approval.DraftReviewSHA256 = draftReviewHash(strings.Repeat("1", 64))
	fixtureOK(saveJSON(dir, handoffFile, seal))
	if _, err := readSealedJob(dir); err == nil || !strings.Contains(err.Error(), "draft_review_sha256") {
		t.Fatalf("altered digest passed sealed-job read: %v", err)
	}
}

func TestPlanLegacyDraftRecords(t *testing.T) {
	_, brief := planningFixture(t, "")
	source := planningGit{dir: brief.Source}
	format := fixtureValue(source.checkBase(brief))
	project := fixtureValue(projectAt(brief.Source))
	setup, book, err := project.verified()
	fixtureOK(err)
	jobs := fixtureValue(jobsDirectory())
	fixtureOK(brief.validate())
	brief.PublicationAuthorized = true
	// Stage a legacy record directly. The public prepare route rejects it.
	job := fixtureValue(createPlan(jobs, brief, setup, book, source, format, nil))
	writeDraft(t, job, "# Legacy draft\r\n")
	var proposal reviewProposal
	planSuccess(t, nil, &proposal, "review", job.JobID)
	if proposal.DraftReviewSHA256 != "" {
		t.Fatal("legacy record received a combined draft review digest")
	}
	approval := reviewDraft(t, job)
	bad := approval
	bad.DraftReviewSHA256 = draftReviewHash(job.draftReviewDigest(approval.Binding))
	planFails(t, bad, "eligible prepared draft intent", "seal", job.JobID)
	planSuccess(t, approval, nil, "seal", job.JobID)
	planSuccess(t, approval, nil, "seal", job.JobID)
	stored := fixtureValue(readSealedJob(job.directory()))
	if intent, authorized := stored.draftAuthority(); !authorized || intent != nil {
		t.Fatal("legacy seal lost its identity")
	}
}

func TestPlanLegacyDraftWireDigest(t *testing.T) {
	// SHA-256 vectors from the compact JSON emitted before draft_intent existed.
	p := preparedPlan{
		Version: 1, JobID: "plan-v1", Checkout: "/fixture/plan-v1/checkout", SpecPath: "docs/specs/doctor.md",
		planningBrief: planningBrief{PhaseID: "Doctor", PublicationAuthorized: true, RequiredChecks: []string{"doctor"}},
	}
	a := approvedPlan{
		preparedPlan: p, CommitID: "fixture-spec-commit",
		Approval: planningApproval{Binding: proposalBinding{JobID: p.JobID, SpecPath: p.SpecPath}, Decision: "legacy owner"},
	}
	if got := preparedDigest(p); got != "37251cbda1181e8e8396578c2b9fb39ae88e096ec4ae674a42c31b28ffa22b3f" {
		t.Fatalf("legacy prepared digest changed: %s", got)
	}
	if got := handoffDigest(a); got != "d812e200a13878d83d7aed1db596834ece117165324c1253f85dec61e6c23c10" {
		t.Fatalf("legacy handoff digest changed: %s", got)
	}
}

func TestPlanDraftMenuSeal(t *testing.T) {
	_, brief := managedPlanningFixtureWithReviews(t, true, []string{"verify", "literal"})
	brief.Limits = planningLimits{new(int64(0)), new(int64(14400)), ""}
	const spec = "# Search filters\nRestore saved filters.\n"
	const reply = "Open a draft PR"
	for _, prepared := range []bool{false, true} {
		if prepared {
			brief.DraftIntent = fixtureDraftIntent(brief)
		}
		var job preparedPlan
		planSuccess(t, brief, &job, "prepare")
		writeDraft(t, job, spec)
		binding := proposalBinding{"", job.JobID, job.SpecPath, job.BaseID, digestBytes([]byte(spec)), job.Limits.ValidationRepairs}
		approval := planningApproval{
			Binding: binding, Decision: "simulated draft selection",
			Consumption:        planningConsumption{new(int64(0)), new(int64(17))},
			DraftOwnerResponse: reply,
		}
		if !prepared {
			planFails(t, approval, "draft_owner_response", "seal", job.JobID)
			assertAbsent(t, filepath.Join(job.directory(), handoffFile))
			continue
		}
		approval.DraftReviewSHA256 = draftReviewHash(expectedHostDraftDigest(job, binding))
		planFails(t, approval, "exact recorded draft review", "seal", job.JobID)
		var review reviewProposal
		planSuccess(t, nil, &review, "review", job.JobID)
		assertHostDraftPolicy(t, job, review)
		if review.Binding != binding || review.DraftReviewSHA256 != string(approval.DraftReviewSHA256) {
			t.Fatal("review changed the expected binding or effects")
		}
		for _, invalid := range []string{"", "yes", "maybe", "1 and 2", "Open a draft PR but skip repairs",
			"Open a draft PR ", "open a draft PR", "Run the job and open a draft PR (in fixture.invalid/team/other)"} {
			bad := approval
			bad.DraftOwnerResponse = invalid
			planFails(t, bad, "draft_owner_response", "seal", job.JobID)
		}
		assertAbsent(t, filepath.Join(job.directory(), handoffFile))
		assertAbsent(t, filepath.Join(job.directory(), draftDecisionFile))
		planSuccess(t, approval, nil, "seal", job.JobID)
		handoff := fixtureValue(readSealedJob(job.directory()))
		var evidence draftDecisionEvidence
		fixtureOK(readJobJSON(job.directory(), draftDecisionFile, &evidence))
		if handoff.Approval.DraftOwnerResponse != reply || evidence.Response != reply ||
			evidence.Binding != review.Binding || evidence.Destination != *brief.DraftIntent ||
			string(evidence.ReviewedSHA256) != review.DraftReviewSHA256 {
			t.Fatal("draft seal or decision evidence changed the reply or reviewed route")
		}
		fixtureOK(handoff.verifyDraftDecisionEvidence(job.directory(), draftInitialPush, draftCreate, draftFastForward, draftStopSummary))
	}
}

func expectedHostDraftDigest(p preparedPlan, binding proposalBinding) string {
	if !ownerFixtureSupported() {
		return p.fallbackDraftReviewDigest(binding)
	}
	return p.roundsDraftReviewDigest(binding)
}

func assertHostDraftPolicy(t *testing.T, p preparedPlan, review reviewProposal) {
	t.Helper()
	if review.RoundPolicy == nil || *review.RoundPolicy != p.roundPolicy() ||
		review.DraftReviewSHA256 != expectedHostDraftDigest(p, review.Binding) {
		t.Fatal("lost supported post-draft rounds")
	}
	if ownerFixtureSupported() {
		if review.PreDraft == nil || *review.PreDraft != p.preDraftPolicy() || review.PreDraftLimitation != "" {
			t.Fatal("missing supported private repair")
		}
	} else if review.PreDraft != nil || !strings.Contains(review.PreDraftLimitation, "Linux amd64") {
		t.Fatal("unsupported host must explain the absent private repair")
	}
}
