package main

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func TestLinkedFollowUpHandoffAndCollection(t *testing.T) {
	f, brief := sandboxFixture(t, "2", "success", reviewFixtureConfig)
	brief.RequiredChecks = []string{"literal arguments"}
	brief.DraftIntent = fixtureDraftIntent(brief)
	original := approveImplementation(t, brief, 90, 3)
	originalStatus := requireJobState(t, f, original.JobID, "run", 0, "reviews_complete_no_findings", "removed", "--implement")
	old := fixtureValue(collectJob(t.Context(), original.JobID, collectOptions{}))
	originalSeal := contents(t, filepath.Join(original.directory(), handoffFile))
	originalCalls := jobCalls(t, f, original.JobID)
	source := deliveryCheckoutState(t, original.Source)

	t.Run("no preservation without confirmed removal receipt", func(t *testing.T) {
		// A contradictory removal observation cannot start preservation even
		// though its prior finished execution is still readable.
		cleanupPath := filepath.Join(original.directory(), jobCleanupFile)
		cleanup := contents(t, cleanupPath)
		fixtureOK(os.Remove(cleanupPath))
		out, code, stderr := runSandboxCLI(t, f, original.JobID, "stop", "--preserve")
		if code != 1 || !strings.Contains(stderr, "without a verified cleanup receipt") ||
			requireAbsent(out.EvidenceDir, jobPreservationDir) != nil || !slices.Equal(originalCalls, jobCalls(t, f, original.JobID)) {
			t.Fatalf("contradictory removal reached stop: %d %s %+v", code, stderr, out)
		}
		write(t, cleanupPath, cleanup, 0600)

	})

	seed := canonicalTempDir(t)
	g := planningGit{dir: seed, bare: true}
	fixtureValue(g.output("init", "--bare", "--template="))
	fixtureOK(os.Chmod(seed, 0700))
	fixtureValue(g.input("", []string{"GIT_ALLOW_PROTOCOL=file"}, "fetch", "--no-tags", old.DeliveryGitDir, old.Candidate))
	// Use a private one-path normalization before restoring the approved blob.
	q := fixtureRepairDeletion(t, seed, old.Candidate, original.SpecPath, original.GitIdentity.environment())
	fixtureValue(g.output("update-ref", original.branchRef(), q))
	digest := strings.Repeat("a", 64)
	input := repairInput{original.JobID, digest, seed, original.branchRef(), "Owner assignment: complete the approved fixture value at " + q, false, false}
	grant := "fixture owner approved exact restoration"
	record := repairRecord{
		Version: 1, HandoffSHA256: handoffDigest(original), Repository: fixtureGitHubRepo,
		RepositoryID: 99, PRNumber: 17, PRID: "fixture-node", PRURL: "https://" + fixtureGitHubRepo + "/pull/17",
		Publication: original.Approval.Decision,
		Attempts: []repairAttempt{{repairIntent: repairIntent{
			ID: digest, repairTrigger: repairTrigger{q, original.BaseID, "follow_up"},
			Decision: grant, Evidence: "fixture exact open ready PR and owner task", Carried: *originalStatus.Consumption,
			ValidationRemaining: new(int64(3)), ReviewRemaining: new(int64(2)), Seed: q, Input: input,
			Appendix: old.Candidate, AppendixDecision: original.Approval.Decision,
			SpecSHA256: original.Approval.Binding.SHA256, SpecMode: "100644",
		}}},
	}
	saveRecord := func() { fixtureOK(saveJSON(original.directory(), repairRecordFile, record)) }
	brief = original.planningBrief
	brief.Repair, brief.BaseID, brief.PublicationAuthorized = &input, q, false
	brief.Limits.CorrectionsPerCategory = new(int64(2))
	refusePrepare := func(want string) {
		t.Helper()
		if _, err := preparePlan(brief); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("prepare error %v, want %q", err, want)
		}
	}

	refusePrepare("incompatible with legacy publication authority or linked repair")
	brief.DraftIntent = nil
	record.Repository = "fixture.invalid/owner/elsewhere"
	saveRecord()
	refusePrepare("must match the original draft seal")
	record.Repository, record.Publication = fixtureGitHubRepo, "other owner decision"
	saveRecord()
	refusePrepare("must match the original draft seal")
	record.Publication = original.Approval.Decision

	record.Attempts[0].Category = "revalidate"
	saveRecord()
	refusePrepare("reserved correction category")
	record.Attempts[0].Category = "follow_up"
	saveRecord()

	// An incomplete or redirected seed cannot become the linked job.
	fixtureValue(g.output("config", "remote.fixture.url", old.DeliveryGitDir))
	refusePrepare("unsupported local Git configuration")
	fixtureValue(g.output("config", "--remove-section", "remote.fixture"))
	fixtureValue(g.output("symbolic-ref", input.Ref, "refs/heads/indirect"))
	refusePrepare("must be direct")
	fixtureValue(g.output("update-ref", "--no-deref", input.Ref, old.Candidate))
	refusePrepare("exact full commit ID")
	fixtureValue(g.output("update-ref", "--no-deref", input.Ref, q))
	write(t, filepath.Join(seed, "shallow"), q+"\n", 0600)
	refusePrepare("external or incomplete Git metadata")
	fixtureOK(os.Remove(filepath.Join(seed, "shallow")))
	record.Attempts[0].SpecSHA256 = strings.Repeat("b", 64)
	saveRecord()
	refusePrepare("approved raw spec bytes")
	record.Attempts[0].SpecSHA256 = original.Approval.Binding.SHA256
	record.Attempts[0].Carried = original.Approval.Consumption
	saveRecord()
	refusePrepare("resets verified original consumption")
	record.Attempts[0].Carried = *originalStatus.Consumption
	saveRecord()

	t.Run("replacement head keeps the spec but drops the reviewed candidate", func(t *testing.T) {
		// S still has the approved blob, so the replacement history passes
		// appendix verification. A later Q can even reintroduce C without
		// making the reserved H a descendant of it.
		head := fixtureRepairDeletion(t, seed, original.CommitID, original.SpecPath, original.GitIdentity.environment())
		tree := strings.TrimSpace(fixtureValue(g.output("rev-parse", head+"^{tree}")))
		replacement := strings.TrimSpace(fixtureValue(g.input("", original.GitIdentity.environment(),
			"commit-tree", tree, "-p", head, "-p", old.Candidate, "-m", "Join prior work only in the seed")))
		fixtureValue(g.output("update-ref", input.Ref, replacement))
		a := &record.Attempts[0]
		accepted := *a
		a.Category, a.Head, a.Seed, a.Appendix = "ci", head, replacement, original.CommitID
		brief.BaseID = replacement
		saveRecord()
		t.Cleanup(func() {
			*a, brief.BaseID = accepted, q
			saveRecord()
			fixtureValue(g.output("update-ref", input.Ref, q))
		})

		beforeJobs := fixtureValue(os.ReadDir(filepath.Dir(original.directory())))
		beforeRecord := contents(t, filepath.Join(original.directory(), repairRecordFile))
		job, err := preparePlan(brief)
		if job.JobID != "" || err == nil || !strings.Contains(err.Error(), "observed topic does not retain the original reviewed candidate") {
			t.Fatalf("replacement history reached preparation: job %q, error %v", job.JobID, err)
		}
		afterJobs := fixtureValue(os.ReadDir(filepath.Dir(original.directory())))
		if !slices.EqualFunc(beforeJobs, afterJobs, func(a, b os.DirEntry) bool { return a.Name() == b.Name() }) ||
			contents(t, filepath.Join(original.directory(), repairRecordFile)) != beforeRecord ||
			!slices.Equal(originalCalls, jobCalls(t, f, original.JobID)) {
			t.Fatal("refused replacement history changed job, claim or dispatch state")
		}
	})

	a := &record.Attempts[0]
	a.Input.RevalidateOnly = true
	saveRecord()
	refusePrepare("follow-up requires an implementation assignment")
	a.Input.RevalidateOnly = false
	a.Seed = old.Candidate
	saveRecord()
	refusePrepare("seeded at the exact observed topic")
	a.Seed = q
	saveRecord()

	// A recorded number cannot stand in for the original native receipt.
	nativeReceipt := filepath.Join(originalStatus.EvidenceDir, "implementation-1", "turn", "turn.json")
	recordedTurn := contents(t, nativeReceipt)
	fixtureOK(os.Remove(nativeReceipt))
	refusePrepare("verify original repair consumption")
	write(t, nativeReceipt, recordedTurn, 0600)

	var prepared preparedPlan
	planSuccess(t, brief, &prepared, "prepare")
	if prepared.Limits.ValidationRepairs != "" {
		t.Fatal("linked preparation gained a validation repair")
	}
	refusePrepare("exact unused reservation")
	writeDraft(t, prepared, fixtureSpec)
	path := filepath.Join(prepared.Checkout, prepared.SpecPath)
	fixtureOK(os.Chmod(path, 0700))
	if _, err := prepared.review(); err == nil || !strings.Contains(err.Error(), "bytes and mode") {
		t.Fatalf("review accepted a changed spec mode: %v", err)
	}
	fixtureOK(os.Chmod(path, 0600))
	approval := reviewDraft(t, prepared)
	approval.Decision, approval.Consumption = grant, *originalStatus.Consumption
	independent := approval
	independent.DraftReviewSHA256 = draftReviewHash(prepared.draftReviewDigest(approval.Binding))
	planFails(t, independent, "eligible prepared draft intent", "seal", prepared.JobID)
	understated := approval
	understated.Consumption.ActiveSeconds = new(*approval.Consumption.ActiveSeconds - 1)
	if _, err := prepared.seal(understated); err == nil || !strings.Contains(err.Error(), "carried consumption") {
		t.Fatalf("seal accepted reset active time: %v", err)
	}
	fixtureOK(os.Chmod(path, 0700))
	if _, err := prepared.seal(approval); err == nil || !strings.Contains(err.Error(), "bytes and mode") {
		t.Fatalf("seal accepted a changed mode after review: %v", err)
	}
	fixtureOK(os.Chmod(path, 0600))
	var fresh approvedPlan
	planSuccess(t, approval, &fresh, "seal", prepared.JobID)
	if fresh.BaseID != q || fresh.PRBaseRef != original.PRBaseRef || fresh.Approval.Binding.SHA256 != original.Approval.Binding.SHA256 ||
		fresh.PublicationAuthorized || fresh.DraftIntent != nil || fresh.Approval.DraftReviewSHA256 != "" || fresh.RepairProof == nil {
		t.Fatalf("unexpected linked approval: %+v", fresh)
	}

	// A distinct sealed job with the exact repair inputs still cannot launch.
	other := fixtureValue(createPlan(filepath.Dir(prepared.directory()), brief, fresh.Setup,
		fixtureValue(fresh.currentCookbook()), g, "sha1", fresh.RepairProof))
	writeDraft(t, other, fixtureSpec)
	otherApproval := reviewDraft(t, other)
	otherApproval.Decision, otherApproval.Consumption = grant, *originalStatus.Consumption
	otherSeal := fixtureValue(other.seal(otherApproval))
	_, code, stderr := runSandboxCLI(t, f, otherSeal.JobID, "run", "--implement")
	if code == 0 || !strings.Contains(stderr, "original reservation") || len(jobCalls(t, f, otherSeal.JobID)) != 0 {
		t.Fatalf("unbound job reached dispatch: %d %s", code, stderr)
	}
	if _, err := collectJob(t.Context(), otherSeal.JobID, collectOptions{}); err == nil {
		t.Fatal("refused job became collectible")
	}

	if _, code, stderr := runSandboxCLI(t, f, fresh.JobID, "run"); code == 0 || !strings.Contains(stderr, "only implementation") ||
		len(jobCalls(t, f, fresh.JobID)) != 0 {
		t.Fatalf("incorrect admission mode reached dispatch: %d %s", code, stderr)
	}
	func() {
		lock := fixtureValue(os.Open(original.directory()))
		defer lock.Close()
		fixtureOK(syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB))
		_, code, stderr := runSandboxCLI(t, f, fresh.JobID, "run", "--implement")
		if code == 0 || !strings.Contains(stderr, "busy") || len(jobCalls(t, f, fresh.JobID)) != 0 {
			t.Fatalf("linked run bypassed original lock: %d %s", code, stderr)
		}
	}()
	implementationFault(t, f, fresh, "linked-correction")
	status := requireJobState(t, f, fresh.JobID, "run", 0, "reviews_complete_no_findings", "removed", "--implement")
	if err := fresh.repairAdmission(true); err == nil || !strings.Contains(err.Error(), "already claimed") {
		t.Fatalf("replayed native claim: %v", err)
	}
	var turnRequest jobRequest
	fixtureOK(readJobJSON(filepath.Join(status.EvidenceDir, "implementation-1", "turn"), "invocation.json", &turnRequest))
	if turnRequest.Mode != "implement" || turnRequest.Attempt != 1 || turnRequest.SessionID != "" {
		t.Fatalf("fresh linked job did not get an initial dispatch: mode %q, attempt %d, session %q",
			turnRequest.Mode, turnRequest.Attempt, turnRequest.SessionID)
	}
	if !strings.Contains(turnRequest.Prompt, input.Diagnostic) || !strings.Contains(turnRequest.Prompt, "as data") ||
		strings.Contains(turnRequest.Prompt, input.GitDir) || strings.Contains(turnRequest.Prompt, digest) {
		t.Fatalf("unexpected native prompt: %s", turnRequest.Prompt)
	}
	for _, pass := range reviewPasses {
		var req jobRequest
		fixtureOK(readJobJSON(filepath.Join(status.EvidenceDir, "implementation-1", reviewOperation(pass)), "invocation.json", &req))
		if !strings.Contains(req.Prompt, input.Diagnostic) || !strings.Contains(req.Prompt, "Relay this bounded Lead diagnostic to the child") ||
			strings.Contains(req.Prompt, input.GitDir) || strings.Contains(req.Prompt, digest) {
			t.Fatalf("review %s received wrong linked scope: %s", pass, req.Prompt)
		}
	}
	assertIneligibleOwnerFixture(t, f, fresh, status, `recorded outcome is "reviews_complete_no_findings"`)
	// Historical collection uses the sealed claim witness even if a different
	// Lead operation holds the original directory lock.
	lock := fixtureValue(os.Open(original.directory()))
	fixtureOK(syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB))
	selected, collectErr := collectJob(t.Context(), fresh.JobID, collectOptions{})
	fixtureOK(lock.Close())
	fixtureOK(collectErr)
	expected := deliveryResult{fresh.JobID, filepath.Join(fresh.directory(), "delivery.git"), fresh.branchRef(), q, fresh.CommitID, original.SpecPath,
		original.Approval.Binding.SHA256, status.Candidate, "passed", "reviews_complete_no_findings", status.EvidenceDir,
		filepath.Join(status.EvidenceDir, "implementation-1", "collect"), "", "", ""}
	if selected != expected || selected.DeliveryGitDir == old.DeliveryGitDir {
		t.Fatalf("collection not bound to fresh job: %+v", selected)
	}
	if got := leadFixtureGit(t, selected.DeliveryGitDir, "rev-list", "--parents", "-n", "2", selected.Candidate); got !=
		selected.Candidate+" "+fresh.CommitID+"\n"+fresh.CommitID+" "+q+"\n" {
		t.Fatalf("wrong linked history %q", got)
	}
	if got := leadFixtureGit(t, selected.DeliveryGitDir, "show", selected.Candidate+":application.txt"); got != "final\n" {
		t.Fatalf("linked follow-up did not implement the assignment: %q", got)
	}
	checkLinkedCandidateModes(t, fresh, selected)

	fixtureOK(readJobJSON(original.directory(), repairRecordFile, &record))
	record.Attempts[0].Closed = &repairClosure{"verified fixture closure", *status.Consumption, new(int64(0)), new(int64(0))}
	second := repairAttempt{repairIntent: record.Attempts[0].repairIntent}
	second.ID = strings.Repeat("b", 64)
	second.Carried = *status.Consumption
	record.Attempts = append(record.Attempts, second)
	saveRecord()
	input.Reservation = second.ID
	refusePrepare("duplicate repair reservation or trigger")
	second.Head, second.Seed, second.Input = selected.Candidate, selected.Candidate, input
	record.Attempts[1] = second
	record.Attempts[0].Category = "revalidate"
	if _, err := record.verifySpending(t.Context(), original.directory(), original); err == nil ||
		!strings.Contains(err.Error(), "original prepared binding") {
		t.Fatalf("relabeling a closed follow-up restored its allowance: %v", err)
	}
	record.Attempts[0].Category = "follow_up"
	closed := record.Attempts[0].Closed
	closed.Consumption.ActiveSeconds = new(*status.Consumption.ActiveSeconds - 1)
	if _, err := record.verifySpending(t.Context(), original.directory(), original); err == nil ||
		!strings.Contains(err.Error(), "does not reconcile verified native consumption") {
		t.Fatalf("close reset verified usage: %v", err)
	}
	closed.Consumption = *status.Consumption
	for _, edit := range []func(*repairAttempt){
		func(a *repairAttempt) { a.Carried.ActiveSeconds = new(*status.Consumption.ActiveSeconds - 1) },
		func(a *repairAttempt) { a.ReviewRemaining = new(*a.ReviewRemaining + 1) },
		func(a *repairAttempt) { a.ValidationRemaining = new(*a.ValidationRemaining + 1) },
	} {
		record.Attempts[1] = second
		edit(&record.Attempts[1])
		saveRecord()
		refusePrepare("exceeds the original allowance")
	}
	if !reflect.DeepEqual(source, deliveryCheckoutState(t, original.Source)) ||
		!slices.Equal(originalCalls, jobCalls(t, f, original.JobID)) || old.Candidate != bareRepairTopic(t, old) ||
		contents(t, filepath.Join(original.directory(), handoffFile)) != originalSeal {
		t.Fatal("linked repair mutated the original delivery, receipts or owner checkout")
	}
}

func bareRepairTopic(t *testing.T, d deliveryResult) string {
	t.Helper()
	return strings.TrimSpace(leadFixtureGit(t, d.DeliveryGitDir, "show-ref", "--verify", "--hash", d.TopicRef))
}

func fixtureRepairDeletion(t *testing.T, store, parent, path string, identityEnv []string) string {
	t.Helper()
	g := planningGit{dir: store, index: filepath.Join(t.TempDir(), "index")}
	fixtureValue(g.output("read-tree", parent))
	fixtureValue(g.input("0 "+strings.Repeat("0", len(parent))+"\t"+path+"\x00", nil, "update-index", "-z", "--index-info"))
	tree := strings.TrimSpace(fixtureValue(g.output("write-tree")))
	return strings.TrimSpace(fixtureValue(g.input("", identityEnv, "commit-tree", tree, "-p", parent, "-m", "Remove approved fixture spec")))
}

func checkLinkedCandidateModes(t *testing.T, approved approvedPlan, collected deliveryResult) {
	t.Helper()
	g := planningGit{dir: t.TempDir(), bare: true}
	fixtureValue(g.output("init", "--bare", "--template="))
	fixtureValue(g.input("", []string{"GIT_ALLOW_PROTOCOL=file"}, "fetch", "--no-tags", collected.DeliveryGitDir, collected.Candidate))
	tree := strings.TrimSpace(fixtureValue(g.output("rev-parse", approved.CommitID+"^{tree}")))
	empty := func(parent string) string {
		return strings.TrimSpace(fixtureValue(g.input("", approved.GitIdentity.environment(), "commit-tree",
			tree, "-p", parent, "-m", "Revalidation only")))
	}
	one := empty(approved.CommitID)
	for _, tc := range []struct {
		name, candidate, want string
		revalidation          bool
	}{
		{"single empty revalidation", one, "", true},
		{"empty CI correction", one, "no delta", false},
		{"edited revalidation", collected.Candidate, "preserving the sealed tree", true},
		{"multiple commits in revalidation", empty(one), "requires one commit", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := *approved.Repair
			input.RevalidateOnly = tc.revalidation
			p := approved
			p.Repair = &input
			folder := t.TempDir()
			fixtureValue(g.output("update-ref", approved.branchRef(), tc.candidate))
			fixtureValue(g.output("bundle", "create", filepath.Join(folder, "candidate.bundle"), approved.branchRef(), "^"+approved.CommitID))
			err := inspectImplementationBundle(t.Context(), collected.EvidenceDir, folder, p, approved.CommitID, tc.candidate,
				func(_, _ string) error { return nil })
			if (tc.want == "" && err != nil) || (tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want))) {
				t.Fatalf("candidate mode verification: got %v, want %q", err, tc.want)
			}
		})
	}
}
