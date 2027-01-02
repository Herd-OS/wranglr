package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestStagedSelections(t *testing.T) {
	for _, invalid := range []string{"null", "[]", "1", "[1]"} {
		var b planningBrief
		if err := json.Unmarshal([]byte(`{"final_checks":`+invalid+"}"), &b); err == nil {
			t.Fatal(invalid)
		}
	}
	c := composeConfig(managedTestSettings(""))
	c.ImplementationReviews = true
	b := planningBrief{RequiredChecks: []string{"verify"}, FinalChecks: finalSelection{"literal"}, Limits: planningLimits{CorrectionsPerCategory: new(int64(0))}}
	fixtureOK(c.checkManagedPlan(b))
	for _, names := range []finalSelection{{"verify"}, {"literal", "literal"}, {"missing"}, {}} {
		b.FinalChecks = names
		if c.checkManagedPlan(b) == nil {
			t.Fatal(names)
		}
	}
}

func stagedDraft(t *testing.T, candidate string, allow validationAllowance) (fixture, approvedPlan, jobOutcome) {
	t.Helper()
	return stagedDraftWithReview(t, candidate, allow, reviewDraft)
}

func stagedDraftWithReview(t *testing.T, candidate string, allow validationAllowance, review func(*testing.T, preparedPlan) planningApproval) (fixture, approvedPlan, jobOutcome) {
	t.Helper()
	requireOwnerFixtureHost(t)
	f, b := managedPlanningFixtureWithOwner(t, t, true, []string{"literal"})
	b.DraftIntent = fixtureDraftIntent(b)
	b.FinalChecks = finalSelection{"verify"}
	b.Limits = planningLimits{new(int64(0)), new(int64(500)), allow}
	var prepared preparedPlan
	planSuccess(t, b, &prepared, "prepare")
	writeDraft(t, prepared, fixtureSpec)
	approval := review(t, prepared)
	approval.DraftOwnerResponse = "1"
	if approval.Binding.StagesSHA256 == "" || !reflect.DeepEqual(prepared.Stages.Final, managedTestSettings("").Checks[:1]) {
		t.Fatal("unbound plan")
	}
	var p approvedPlan
	planSuccess(t, approval, &p, "seal", prepared.JobID)
	write(t, filepath.Join(p.directory(), "fixture-candidate"), candidate, 0600)
	requireJobState(t, f, p.JobID, "run", 0, "reviews_complete_no_findings", "removed", "--implement")
	out := requireJobState(t, f, p.JobID, "status", 0, "reviews_complete_no_findings", "removed")
	if out.Focused != "passed" || out.Final != "pending" {
		t.Fatal("missing staged status")
	}
	return f, p, out
}

func TestStagedInitialPublication(t *testing.T) {
	for _, candidate := range []string{"final", "docs-only", "intermediate", "unclassified"} {
		t.Run(candidate, func(t *testing.T) {
			f, p, out := stagedDraft(t, candidate, "")
			delivery := fixtureValue(collectJob(t.Context(), p.JobID, collectOptions{}))
			assertAbsent(t, filepath.Dir(p.finalDir(false)))
			remote, input := initialDraftFixture(t, f, p, out, delivery.DeliveryGitDir)
			assertCommands(t, p.directory(), out.Candidate, p.CommitID, p.Stages.Focused)
			remote.beforePush = assertFinalPush(t, p, out.Candidate)
			_, err := openManagedDraft(t.Context(), p.JobID, input, remote)
			dir := p.finalDir(false)
			if _, stat := os.Stat(filepath.Join(dir, "result.json")); stat != nil {
				diagnostic, _ := os.ReadFile(filepath.Join(dir, "evidence", "collect", "stderr"))
				t.Fatalf("missing result %v %s", err, diagnostic)
			}
			if candidate == "final" || candidate == "docs-only" {
				if err != nil || remote.pushes != 1 || remote.creationCount != 1 {
					t.Fatalf("expected effects: %v", err)
				}
				fixtureValue(readPassForTest(t, p))
				path := filepath.Join(dir, "evidence", "collect", implementationLog(0, "stdout"))
				write(t, path, "altered", 0600)
				if _, _, err := readFinal(t.Context(), p, false); err == nil {
					t.Fatal("accepted changed final stream")
				}
			} else {
				if err == nil || !strings.Contains(err.Error(), "final validation") || remote.pushes != 0 || remote.creationCount != 0 {
					t.Fatalf("unexpected effects: %v", err)
				}
				assertAbsent(t, filepath.Join(p.directory(), publicationFile))
				if _, err := openManagedDraft(t.Context(), p.JobID, input, remote); err == nil {
					t.Fatal("repeated rejected final")
				}
				assertCommands(t, dir, out.Candidate, "", p.Stages.Final)
			}
		})
	}
}
func readPassForTest(t *testing.T, p approvedPlan) (string, error) {
	_, result, err := readFinal(t.Context(), p, false)
	return result.Receipt, err
}

func TestStagedRepair(t *testing.T) {
	f, p, out := stagedDraft(t, "intermediate", grantRepair)
	if !p.hasPreDraftGrant() {
		t.Fatal("expected a staged approval with a private pre-draft slot")
	}
	delivery := fixtureValue(collectJob(t.Context(), p.JobID, collectOptions{}))
	remote, input := initialDraftFixture(t, f, p, out, delivery.DeliveryGitDir)
	_, err := openManagedDraft(t.Context(), p.JobID, input, remote)
	if err == nil || !strings.Contains(err.Error(), "fresh collection") || remote.pushes != 0 {
		t.Errorf("repair did not stop for selection: %v", err)
		_ = filepath.WalkDir(filepath.Join(p.directory(), successorRoot), func(path string, d os.DirEntry, e error) error {
			if e == nil && d.Name() == "stderr" {
				if data, _ := os.ReadFile(path); len(data) > 0 {
					t.Logf("%s %s", path, data)
				}
			}
			return nil
		})
		t.FailNow()
	}
	next := requireJobState(t, f, p.JobID, "status", 0, "reviews_complete_no_findings", "removed")
	if !next.ValidationRepairAttempted || next.Candidate == out.Candidate || len(next.Reviews) != len(reviewPasses) || next.EvidenceDir == out.EvidenceDir {
		t.Fatal("no fresh corrected evidence")
	}
	successor := fixtureValue(selectedPlan(p))
	assertCommands(t, p.finalDir(false), out.Candidate, "", p.Stages.Final)
	assertCommands(t, successor.executionDir(), next.Candidate, p.CommitID, p.Stages.Focused)
	remote.beforePush = assertFinalPush(t, successor, next.Candidate)
	testDraftEvidencePrerequisites(t, p, func(t *testing.T, diagnostic string) {
		got, err := collectJob(t.Context(), p.JobID, collectOptions{})
		if err == nil || !strings.Contains(err.Error(), diagnostic) || got != (deliveryResult{}) {
			t.Fatalf("expected successor collection refusal %q, got %+v, %v", diagnostic, got, err)
		}
		assertAbsent(t, filepath.Join(successor.executionDir(), "delivery.git"))
	})
	corrected := fixtureValue(collectJob(t.Context(), p.JobID, collectOptions{}))
	if _, err := openManagedDraft(t.Context(), p.JobID, input, remote); err == nil {
		t.Fatal("old outgoing inspection reused")
	}
	input.Candidate = next.Candidate
	input.Outgoing.Candidate = next.Candidate
	input.Outgoing.DiffSHA256 = fixtureValue(continuationPatchDigest(t.Context(), corrected.DeliveryGitDir, p.BaseID, next.Candidate))
	if _, err := openManagedDraft(t.Context(), p.JobID, input, remote); err != nil || remote.pushes != 1 || !remote.created {
		t.Fatalf("corrected publication: %v", err)
	}
	assertCorrectedBudget(t, p, 0)
	remote.beforePush = nil
	remote.probes, remote.pushes = 0, 0
	acceptance := continuationAcceptance{Candidate: next.Candidate, Finding: reviewFinding{
		Location:    reviewLocation{Kind: "source", Revision: &next.Candidate, Reference: "application.txt", Position: new("1")},
		Observation: "Missing alternate input.", Impact: "Alternate input cannot be processed."}}
	data := fixtureValue(json.Marshal(acceptance))
	write(t, filepath.Join(p.directory(), "lead-acceptance-finding.json"), string(data), 0600)
	d := continuationDecision{OriginalJob: p.JobID, Candidate: next.Candidate, Decision: "Address alternate input.", Requirement: "Verify application behavior", Assignment: "Cover the alternate application input.", ScopeReason: "Approved behavior covers this input.", PlanningSeconds: new(int64(1)), AcceptanceSHA256: digestBytes(data)}
	prepared := fixtureValue(prepareContinuation(t.Context(), d, remote))
	child := runContinuationFixture(t, prepared, f, "final", "continuation-repair", "reviews_complete_no_findings", 0)
	delivered := fixtureValue(collectJob(t.Context(), child.JobID, collectOptions{}))
	fixtureValue(closeContinuation(t.Context(), child.JobID))
	i := continuationInspection{OriginalJob: p.JobID, NewJob: child.JobID, Old: next.Candidate, New: delivered.Candidate,
		RepairDiffSHA256:   fixtureValue(continuationPatchDigest(t.Context(), delivered.DeliveryGitDir, next.Candidate, delivered.Candidate)),
		OutgoingDiffSHA256: fixtureValue(continuationPatchDigest(t.Context(), delivered.DeliveryGitDir, p.BaseID, delivered.Candidate)),
		ScopeVerified:      true, ExposureVerified: true, ChecksPreserved: true, Dispositions: []continuationFindingDisposition{{AcceptanceSHA256: d.AcceptanceSHA256, Evidence: "Alternate input assertion added."}}}
	remote.beforePush = assertFinalPush(t, child, i.New)
	fixtureValue(publishContinuation(t.Context(), i, remote))
	if remote.pushes != 1 || remote.oldValues[len(remote.oldValues)-1] != next.Candidate {
		t.Fatal("update did not lease the corrected head")
	}
}

func TestStagedFallbackSuccessorCollection(t *testing.T) {
	f, p, out := stagedDraftWithReview(t, "intermediate", grantRepair, func(t *testing.T, prepared preparedPlan) planningApproval {
		book := fixtureValue((approvedPlan{preparedPlan: prepared}).currentCookbook())
		auth := fixtureValue(book.boundComposeSettings()).AuthFile
		fixtureOK(os.Rename(auth, auth+".held"))
		defer func() { fixtureOK(os.Rename(auth+".held", auth)) }()
		approval := reviewDraft(t, prepared)
		if !prepared.reviewedDraftFallback(approval) {
			t.Fatal("expected a pinned fallback draft review")
		}
		return approval
	})
	dir := p.directory()
	log := installLocalRemoteTripwires(t, filepath.Join(f.base, "bin"), fixtureValue(exec.LookPath("git")))
	defer checkLocalRemoteTripwire(t, "fallback successor collection", log)
	successor, next := stagedDraftSuccessor(t, f, p, out)
	execution := successor.executionDir()
	// Matching copies in the execution directory cannot stand in for the
	// original approval. The successful collection runs without any copies.
	files := []string{draftPreparationFile, draftReviewFile, draftDecisionFile, filepath.Base(p.proposalPath(p.Approval.Binding.SHA256))}
	for _, name := range files {
		write(t, filepath.Join(execution, name), contents(t, filepath.Join(dir, name)), 0600)
	}
	testDraftEvidencePrerequisites(t, p, func(t *testing.T, diagnostic string) {
		got, err := collectJob(t.Context(), p.JobID, collectOptions{})
		if err == nil || !strings.Contains(err.Error(), diagnostic) || got != (deliveryResult{}) {
			t.Fatalf("expected collection refusal %q, got %+v, %v", diagnostic, got, err)
		}
		assertAbsent(t, filepath.Join(execution, "delivery.git"))
	})
	for _, name := range files {
		fixtureOK(os.Remove(filepath.Join(execution, name)))
	}
	got := fixtureValue(collectJob(t.Context(), p.JobID, collectOptions{}))
	if got.Candidate != next.Candidate || got.DeliveryGitDir != filepath.Join(execution, "delivery.git") || got.Focused != "passed" || got.Final != "pending" {
		t.Fatalf("unexpected successor collection: %+v", got)
	}
	assertAbsent(t, filepath.Join(dir, publicationFile))
}

func TestStagedHistoricalRoundsSuccessorCollection(t *testing.T) {
	f, p, out := stagedDraftWithReview(t, "intermediate", grantRepair, func(t *testing.T, prepared preparedPlan) planningApproval {
		prepared.Version = 1
		dir := prepared.directory()
		fixtureOK(saveJSON(dir, "prepared.json", prepared))
		fixtureOK(saveJSON(dir, draftPreparationFile, preparedDigest(prepared)))
		approval := reviewDraft(t, prepared)
		approval.DraftReviewSHA256 = draftReviewHash(prepared.legacyRoundsDigest(approval.Binding))
		approval.DraftOwnerResponse = "1"
		seedHistoricalDraftSeal(t, prepared, approval)
		return approval
	})
	successor, next := stagedDraftSuccessor(t, f, p, out)
	path := filepath.Join(p.directory(), draftDecisionFile)
	saved := contents(t, path)
	for _, tc := range []struct{ name, diagnostic string }{
		{"missing original decision", "read sealed draft decision evidence"},
		{"altered original decision", "sealed draft decision evidence differs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer write(t, path, saved, 0600)
			if tc.name == "missing original decision" {
				fixtureOK(os.Remove(path))
			} else {
				write(t, path, strings.Replace(saved, p.Approval.Decision, "a different owner decision", 1), 0600)
			}
			got, err := collectJob(t.Context(), p.JobID, collectOptions{})
			if err == nil || !strings.Contains(err.Error(), tc.diagnostic) || got != (deliveryResult{}) {
				t.Fatalf("expected collection refusal %q, got %+v, %v", tc.diagnostic, got, err)
			}
			assertAbsent(t, filepath.Join(successor.executionDir(), "delivery.git"))
		})
	}
	got := fixtureValue(collectJob(t.Context(), p.JobID, collectOptions{}))
	if got.Candidate != next.Candidate || got.DeliveryGitDir != filepath.Join(successor.executionDir(), "delivery.git") {
		t.Fatalf("unexpected historical successor collection: %+v", got)
	}
}

func stagedDraftSuccessor(t *testing.T, f fixture, p approvedPlan, out jobOutcome) (approvedPlan, jobOutcome) {
	t.Helper()
	delivery := fixtureValue(collectJob(t.Context(), p.JobID, collectOptions{}))
	var collection continuationCollection
	fixtureOK(readJobJSON(delivery.DeliveryGitDir, continuationCollectionFile, &collection))
	if _, err := deliveryFinal(t.Context(), p, out, collection); err == nil || !strings.Contains(err.Error(), "fresh collection") {
		t.Fatalf("expected final failure to launch a successor: %v", err)
	}
	next := requireJobState(t, f, p.JobID, "status", 0, "reviews_complete_no_findings", "removed")
	successor := fixtureValue(selectedPlan(p))
	if !successor.successor || !next.ValidationRepairAttempted || next.Candidate == out.Candidate {
		t.Fatal("expected a reviewed successor at a new candidate")
	}
	return successor, next
}

func TestStagedReviewedUpdates(t *testing.T) {
	t.Run("rounds", func(t *testing.T) {
		origin := runOriginWithChecks(t, t, "rounds-original", "# Application behavior\n\nVerify each approved application input.\n", "", nil, false, "plugin-check", "check-cli")
		testManagedDraftRoundScenario(t, "staged-third", origin)
	})
	t.Run("one-off", func(t *testing.T) {
		origin := runOriginWithChecks(t, t, "draft-findings", fixtureSpec, "", nil, false, "verify")
		f, original, prior, decision, _, remote := origin.openDraft(t, "draft-findings")
		prepared := fixtureValue(prepareContinuation(t.Context(), decision, remote))
		p := runContinuationFixture(t, prepared, f, "final", "continuation-repair", "reviews_complete_no_findings", 0)
		out := requireJobState(t, f, p.JobID, "status", 0, "reviews_complete_no_findings", "removed")
		delivery := fixtureValue(collectJob(t.Context(), p.JobID, collectOptions{}))
		fixtureValue(closeContinuation(t.Context(), p.JobID))
		store := delivery.DeliveryGitDir
		i := continuationInspection{OriginalJob: original.JobID, NewJob: p.JobID, Old: prior.Candidate, New: out.Candidate,
			RepairDiffSHA256:   fixtureValue(continuationPatchDigest(t.Context(), store, prior.Candidate, out.Candidate)),
			OutgoingDiffSHA256: fixtureValue(continuationPatchDigest(t.Context(), store, original.BaseID, out.Candidate)),
			ScopeVerified:      true, ExposureVerified: true, ChecksPreserved: true, Dispositions: []continuationFindingDisposition{{Selection: &decision.Findings[0], Evidence: "alternate input now has an exact assertion"}}}
		assertAbsent(t, filepath.Dir(p.finalDir(false)))
		assertCommands(t, p.directory(), out.Candidate, prior.Candidate, p.Stages.Focused)
		remote.beforePush = assertFinalPush(t, p, out.Candidate)
		// Try to reuse the original published pass at the newly selected child.
		old := original.finalDir(false)
		stage := p.finalDir(false)
		fixtureOK(os.Mkdir(filepath.Dir(stage), 0700))
		fixtureOK(os.CopyFS(stage, os.DirFS(old)))
		for _, suffix := range []string{".launch", ".settled"} {
			write(t, filepath.Dir(stage)+suffix, contents(t, filepath.Dir(old)+suffix), 0600)
		}
		if _, err := publishContinuation(t.Context(), i, remote); err == nil || remote.pushes != 0 {
			t.Fatalf("reused predecessor pass: %v", err)
		}
		for _, suffix := range []string{"", ".launch", ".settled"} {
			fixtureOK(os.RemoveAll(filepath.Dir(stage) + suffix))
		}
		for _, path := range []string{
			filepath.Join(original.finalDir(false), "evidence", "collect", implementationLog(0, "stdout")),
			filepath.Join(original.directory(), publicationFile), filepath.Join(original.directory(), continuationFile),
			filepath.Join(p.directory(), "prepared.json"), filepath.Join(p.finalDir(false), "evidence", "collect", "collected.json"),
		} {
			var saved string
			remote.afterObserve = func() { remote.afterObserve = nil; saved = contents(t, path); write(t, path, saved+"!", 0600) }
			if _, err := publishContinuation(t.Context(), i, remote); err == nil || remote.afterObserve != nil || remote.pushes != 0 {
				t.Fatalf("stale update %s: %v", path, err)
			}
			write(t, path, saved, 0600)
		}
		if _, err := publishContinuation(t.Context(), i, remote); err != nil || remote.pushes != 1 {
			t.Fatalf("reviewed update: %v", err)
		}
		if f, _, err := readFinal(t.Context(), p, false); err != nil || f.Revision != out.Candidate {
			t.Fatal("missing exact final receipt", err)
		}
	})
}

func TestStagedRoundStop(t *testing.T) {
	for _, scenario := range []string{"staged-correction-stop", "staged-correction-rejected", "staged-correction-findings"} {
		t.Run(scenario, func(t *testing.T) {
			origin := runOriginWithChecks(t, t, "rounds-original", "# Application behavior\n\nVerify each approved application input.\n", grantRepair, nil, false, "verify")
			testManagedDraftRoundScenario(t, scenario, origin)
		})
	}
}

func TestStagedRoundExhaustion(t *testing.T) {
	origin := runOriginWithChecks(t, t, "rounds-original", "# Application behavior\n\nVerify each approved application input.\n", grantRepair, nil, false, "verify")
	testManagedDraftRoundScenario(t, "staged-correction-exhausted", origin)
}

func TestStagedRoundRepair(t *testing.T) {
	origin := runOriginWithChecks(t, t, "rounds-original", "# Application behavior\n\nVerify each approved application input.\n", grantRepair, nil, false, "verify")
	testManagedDraftRoundScenario(t, "staged-correction", origin)
}

type observedCheck struct {
	Head, Base string
	Args       []string
}

// Record what the simulated image actually received before any executable
// substitution. Final checks have an independent owner and no comparison.
func traceChecker(ctx context.Context, home string, cmd *exec.Cmd) error {
	observed := observedCheck{Args: cmd.Args}
	for _, item := range cmd.Env {
		if base, ok := strings.CutPrefix(item, "WRANGLR_CHECK_BASE_OID="); ok {
			observed.Base = base
		}
	}
	dir := filepath.Dir(home)
	stage := filepath.Base(filepath.Dir(dir))
	if stage != "final-validation" && stage != "cleanup-validation" && observed.Base == "" {
		return nil
	}
	head, err := composeGitOutput(ctx, cmd.Dir, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	observed.Head = strings.TrimSpace(head)
	if stage == "cleanup-validation" && cmd.Args[0] == "./scripts/check-cli-offline" && requireAbsent(filepath.Dir(filepath.Dir(dir)), "fixture-fail-cleanup") != nil {
		cmd.Path = "/bin/false"
	}
	if stage == "final-validation" {
		p, err := readSealedJob(filepath.Dir(filepath.Dir(dir)))
		if err != nil {
			return err
		}
		if p.isLocalReviewRepair() && p.RepairProof.PreDraft {
			var intent finalIntent
			if err := readJobJSON(dir, "intent.json", &intent); err != nil {
				return err
			}
			original := filepath.Join(filepath.Dir(p.directory()), p.Repair.OriginalJob)
			var pending pendingInspection
			if err := readJobJSON(original, pendingInspectionFile, &pending); err != nil {
				return err
			}
			want, err := os.ReadFile(filepath.Join(original, "fixture-inspection"))
			if err != nil || string(want) != continuationDigest(pending.Request) || pending.Inspection != string(want) || pending.Revision != observed.Head || continuationDigest(pending) != intent.Selection || requireAbsent(original, localInspectionPin) != nil || requireAbsent(original, preDraftCollectionPin) != nil {
				return errors.New("wrong submitted inspection at checker dispatch")
			}
			if err := errors.Join(intent.verify(ctx, p), intent.admitPending(ctx, p)); err != nil {
				return err
			}
		}
	}
	file, err := os.OpenFile(filepath.Join(home, "checks.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	return errors.Join(json.NewEncoder(file).Encode(observed), file.Close())
}

func assertCommands(t *testing.T, dir, head, base string, checks []implementationCheck) {
	t.Helper()
	var expected bytes.Buffer
	for _, check := range checks {
		fixtureOK(json.NewEncoder(&expected).Encode(observedCheck{head, base, check.Argv}))
	}
	if got := contents(t, filepath.Join(dir, "compose-owner", "checks.jsonl")); got != expected.String() {
		t.Fatalf("executed %s want %s", got, expected.String())
	}
}
func assertFinalPush(t *testing.T, p approvedPlan, head string) func(planningGit) {
	return func(planningGit) {
		assertCommands(t, p.finalDir(false), head, "", p.Stages.Final)
		f, _, err := readFinal(t.Context(), p, false)
		if err != nil || f.Revision != head {
			t.Fatalf("push without exact final pass: %v", err)
		}
	}
}

func TestStagedNonblocking(t *testing.T) {
	origin := runOriginWithChecks(t, t, "draft-findings", fixtureSpec, "", nil, false, "verify")
	f, p, out := origin.f, origin.plan, origin.out
	triage := fixtureNonblockingTriage(p, out)
	path := filepath.Join(f.base, "triage.json")
	write(t, path, string(fixtureValue(json.Marshal(triage))), 0600)
	if _, diag, code := runCollectCLI(t, f, p.JobID, "--nonblocking-triage", path); code != 0 {
		t.Fatal(diag)
	}
	remote, input := initialDraftFixture(t, f, p, out, filepath.Join(p.directory(), "delivery.git"))
	input.Findings = nil
	body := input.Body + "\n\n" + approvedDraftLink(*p.DraftIntent, p.CommitID, p.SpecPath)
	input.Payload = &draftPayloadInspection{digestBytes([]byte(input.Title)), digestBytes([]byte(body))}
	remote.beforePush = assertFinalPush(t, p, out.Candidate)
	if _, err := openManagedDraft(t.Context(), p.JobID, input, remote); err != nil || remote.body != body || remote.pushes != 1 || remote.creationCount != 1 {
		t.Fatalf("nonblocking draft: %v", err)
	}
}

type uncertainPush struct{ *fixtureContinuationRemote }

func (r uncertainPush) push(ctx context.Context, d draftIntent, g planningGit, old, next string) error {
	return errors.Join(r.fixtureContinuationRemote.push(ctx, d, g, old, next), errors.New("lost confirmation"))
}

func TestStagedPublicationRecovery(t *testing.T) {
	f, p, out := stagedDraft(t, "final", "")
	delivery := fixtureValue(collectJob(t.Context(), p.JobID, collectOptions{}))
	remote, input := initialDraftFixture(t, f, p, out, delivery.DeliveryGitDir)
	remote.beforePush = assertFinalPush(t, p, out.Candidate)
	dir := filepath.Join(p.finalDir(false), "evidence", "collect")
	for _, name := range []string{"blocked.json", "candidate.bundle", "candidate.diff"} {
		path := filepath.Join(dir, name)
		remote.afterObserve = func() { remote.afterObserve = nil; write(t, path, "{}", 0600) }
		if _, err := openManagedDraft(t.Context(), p.JobID, input, remote); err == nil || !strings.Contains(err.Error(), "stale final validation evidence") || remote.afterObserve != nil || remote.pushes != 0 {
			t.Fatalf("conflicting %s: %v", name, err)
		}
		fixtureOK(os.Remove(path))
		assertAbsent(t, filepath.Join(p.directory(), publicationFile))
	}
	exerciseLostFinal(t, f, p, false, func() error { _, err := openManagedDraft(t.Context(), p.JobID, input, remote); return err })
	if remote.pushes != 0 || remote.creationCount != 0 {
		t.Fatal("disputed launch authorized delivery")
	}
	remote.afterObserve = func() {
		remote.afterObserve = nil
		git(t, delivery.DeliveryGitDir, "update-ref", p.branchRef(), p.CommitID, out.Candidate)
	}
	if _, err := openManagedDraft(t.Context(), p.JobID, input, remote); err == nil || remote.pushes != 0 {
		t.Fatal("pushed changed tip")
	}
	git(t, delivery.DeliveryGitDir, "update-ref", p.branchRef(), out.Candidate, p.CommitID)
	if result, err := openManagedDraft(t.Context(), p.JobID, input, uncertainPush{remote}); err == nil || result.Outcome != "unresolved" {
		t.Fatalf("lost push confirmation: %v", err)
	}
	requireJobState(t, f, p.JobID, "status", 0, "reviews_complete_no_findings", "removed")
	if _, err := openManagedDraft(t.Context(), p.JobID, input, remote); err == nil || remote.pushes != 1 || remote.creationCount != 0 {
		t.Fatal("repeated uncertain effect")
	}
	assertCommands(t, p.finalDir(false), out.Candidate, "", p.Stages.Final)
}

func TestStagedSpentRepair(t *testing.T) {
	f, p, out := stagedDraft(t, "intermediate", grantRepair)
	write(t, filepath.Join(p.directory(), "fixture-ineffective"), "test-only", 0600)
	first := fixtureValue(collectJob(t.Context(), p.JobID, collectOptions{}))
	remote, input := initialDraftFixture(t, f, p, out, first.DeliveryGitDir)
	if _, err := openManagedDraft(t.Context(), p.JobID, input, remote); err == nil || !strings.Contains(err.Error(), "fresh collection") {
		t.Fatalf("missing correction: %v", err)
	}
	next := requireJobState(t, f, p.JobID, "status", 0, "reviews_complete_no_findings", "removed")
	corrected := fixtureValue(collectJob(t.Context(), p.JobID, collectOptions{}))
	if paths := git(t, corrected.DeliveryGitDir, "diff", "--name-only", out.Candidate, next.Candidate); paths != "regression_test.go\n" {
		t.Fatalf("not a test-only correction: %q", paths)
	}
	input.Candidate, input.Outgoing.Candidate = next.Candidate, next.Candidate
	input.Outgoing.DiffSHA256 = fixtureValue(continuationPatchDigest(t.Context(), corrected.DeliveryGitDir, p.BaseID, next.Candidate))
	for range 2 {
		if _, err := openManagedDraft(t.Context(), p.JobID, input, remote); err == nil || !strings.Contains(err.Error(), "check_failed") {
			t.Fatalf("second failure: %v", err)
		}
	}
	successor := fixtureValue(selectedPlan(p))
	assertCommands(t, successor.finalDir(false), next.Candidate, "", p.Stages.Final)
	assertCommands(t, p.finalDir(false), out.Candidate, "", p.Stages.Final)
	if remote.pushes != 0 || remote.creationCount != 0 {
		t.Fatal("published after second failure")
	}
	for _, dir := range []string{p.directory(), successor.executionDir()} {
		if strings.Count(contents(t, filepath.Join(dir, "compose-owner", "docker-trace")), "native turn\n") != 1 {
			t.Fatal("unexpected writer count")
		}
	}
	assertAbsent(t, filepath.Join(successor.executionDir(), successorRoot))
	assertAbsent(t, filepath.Join(p.directory(), publicationFile))
}

func exerciseLostFinal(t *testing.T, f fixture, p approvedPlan, cleanup bool, retry func() error) {
	t.Helper()
	dir := filepath.Dir(p.finalDir(cleanup))
	check := func() {
		t.Helper()
		out, code, diag := runSandboxCLI(t, f, p.JobID, "status")
		if code == 0 || out.Final != "unresolved" || out.RemainingSeconds != nil {
			t.Fatalf("disputed final status %s %d %s", out.Final, code, diag)
		}
		if err := retry(); err == nil {
			t.Fatal("accepted disputed final")
		}
	}
	// Even an interrupted run with only its launch pin left is spent.
	fixtureOK(os.Rename(dir+".settled", dir+".settled.lost"))
	fixtureOK(os.Rename(dir, dir+".lost"))
	check()
	assertAbsent(t, dir)
	fixtureOK(os.Rename(dir+".lost", dir))
	fixtureOK(os.Rename(dir+".settled.lost", dir+".settled"))
	for _, path := range []string{dir + ".launch", dir + ".settled", filepath.Join(p.finalDir(cleanup), "intent.json")} {
		saved := contents(t, path)
		fixtureOK(os.Remove(path))
		check()
		write(t, path, `"changed"`, 0600)
		check()
		write(t, path, saved, 0600)
	}
	intent, _, err := readFinal(t.Context(), p, cleanup)
	fixtureOK(err)
	assertCommands(t, p.finalDir(cleanup), intent.Revision, "", p.Stages.Final)
}

func assertCorrectedBudget(t *testing.T, p approvedPlan, inspection int64) {
	t.Helper()
	failed, result, err := readFinalResult(t.Context(), p, false)
	fixtureOK(err)
	next := fixtureValue(selectedPlan(p))
	var record jobExecution
	fixtureOK(readJobJSON(next.executionDir(), jobRecordFile, &record))
	a := record.Implementation.Attempts[0]
	want := failed.Seconds - result.Seconds - *a.TurnElapsed - *a.CheckElapsed - inspection
	for _, review := range reviewRecords(a.Reviews) {
		want -= *review.record.Elapsed
	}
	intent, _, err := readFinal(t.Context(), next, false)
	if err != nil || intent.Seconds != want || intent.Revision == failed.Revision {
		t.Fatalf("corrected budget %d want %d: %v", intent.Seconds, want, err)
	}
}
