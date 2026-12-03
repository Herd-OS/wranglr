package main

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestLinkedRepairHandoffAndCollection(t *testing.T) {
	f, brief := sandboxFixture(t, "2", "success", reviewFixtureConfig)
	brief.RequiredChecks = []string{"literal arguments"}
	brief.PublicationAuthorized = true
	original := approveImplementation(t, brief, 90, 3)
	originalStatus := requireJobState(t, f, original.JobID, "run", 0, "reviews_complete_no_findings", "removed", "--implement")
	old := fixtureValue(collectJob(t.Context(), original.JobID))
	originalSeal := contents(t, filepath.Join(original.directory(), handoffFile))
	originalCalls := jobCalls(t, f, original.JobID)
	source := deliveryCheckoutState(t, original.Source)

	seed := t.TempDir()
	g := planningGit{dir: seed, bare: true}
	fixtureValue(g.output("init", "--bare", "--template="))
	fixtureOK(os.Chmod(seed, 0700))
	fixtureValue(g.input("", []string{"GIT_ALLOW_PROTOCOL=file"}, "fetch", "--no-tags", old.DeliveryGitDir, old.Candidate))
	// Use a private one-path normalization before restoring the approved blob.
	q := fixtureRepairDeletion(t, seed, old.Candidate, original.SpecPath, original.GitIdentity)
	fixtureValue(g.output("update-ref", original.branchRef(), q))
	digest := strings.Repeat("a", 64)
	input := repairInput{original.JobID, digest, seed, original.branchRef(), "Revalidate the accepted topic at " + q, true}
	grant := "fixture owner approved exact restoration"
	record := repairRecord{
		Version: 1, HandoffSHA256: handoffDigest(original), Repository: fixtureGitHubRepo,
		RepositoryID: 99, PRNumber: 17, PRID: "fixture-node", PRURL: "https://" + fixtureGitHubRepo + "/pull/17",
		Publication: "fixture owner authorization",
		Attempts: []repairAttempt{{repairIntent: repairIntent{
			ID: digest, repairTrigger: repairTrigger{old.Candidate, original.BaseID, "revalidate"},
			Decision: grant, Evidence: "fixture acceptance observation", Carried: *originalStatus.Consumption,
			ValidationRemaining: new(int64(3)), ReviewRemaining: new(int64(2)), Seed: q, Input: input, SpecMode: "100644",
		}}},
	}
	fixtureOK(saveJSON(original.directory(), repairRecordFile, record))
	brief = original.planningBrief
	brief.Repair, brief.BaseID, brief.PublicationAuthorized = &input, q, false
	brief.Limits.CorrectionsPerCategory = new(int64(2))

	// An incomplete or redirected seed cannot become the linked job.
	fixtureValue(g.output("config", "remote.fixture.url", old.DeliveryGitDir))
	if _, err := preparePlan(brief); err == nil || !strings.Contains(err.Error(), "unsupported local Git configuration") {
		t.Fatalf("remote seed was not refused: %v", err)
	}
	fixtureValue(g.output("config", "--remove-section", "remote.fixture"))
	fixtureValue(g.output("symbolic-ref", input.Ref, "refs/heads/indirect"))
	if _, err := preparePlan(brief); err == nil || !strings.Contains(err.Error(), "must be direct") {
		t.Fatalf("indirect seed was not refused: %v", err)
	}
	fixtureValue(g.output("update-ref", "--no-deref", input.Ref, q))

	var prepared preparedPlan
	planSuccess(t, brief, &prepared, "prepare")
	if _, err := preparePlan(brief); err == nil || !strings.Contains(err.Error(), "exact unused reservation") {
		t.Fatalf("second linked prepare was not refused: %v", err)
	}
	writeDraft(t, prepared, fixtureSpec)
	path := filepath.Join(prepared.Checkout, prepared.SpecPath)
	fixtureOK(os.Chmod(path, 0700))
	if _, err := prepared.review(); err == nil || !strings.Contains(err.Error(), "bytes and mode") {
		t.Fatalf("review accepted a changed spec mode: %v", err)
	}
	fixtureOK(os.Chmod(path, 0600))
	approval := reviewDraft(t, prepared)
	approval.Decision, approval.Consumption = grant, *originalStatus.Consumption
	fixtureOK(os.Chmod(path, 0700))
	if _, err := prepared.seal(approval); err == nil || !strings.Contains(err.Error(), "bytes and mode") {
		t.Fatalf("seal accepted a changed mode after review: %v", err)
	}
	fixtureOK(os.Chmod(path, 0600))
	var fresh approvedPlan
	planSuccess(t, approval, &fresh, "seal", prepared.JobID)
	if fresh.BaseID != q || fresh.PRBaseRef != original.PRBaseRef || fresh.Approval.Binding.SHA256 != original.Approval.Binding.SHA256 ||
		fresh.PublicationAuthorized || fresh.RepairProof == nil {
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
	if _, err := collectJob(t.Context(), otherSeal.JobID); err == nil {
		t.Fatal("refused job became collectible")
	}

	if _, code, stderr := runSandboxCLI(t, f, fresh.JobID, "run"); code == 0 || !strings.Contains(stderr, "only implementation") ||
		len(jobCalls(t, f, fresh.JobID)) != 0 {
		t.Fatalf("incorrect admission mode reached dispatch: %d %s", code, stderr)
	}
	implementationFault(t, f, fresh, "linked-revalidation")
	status := requireJobState(t, f, fresh.JobID, "run", 0, "reviews_complete_no_findings", "removed", "--implement")
	if err := fresh.repairAdmission(true, true); err == nil || !strings.Contains(err.Error(), "already claimed") {
		t.Fatalf("replayed native claim: %v", err)
	}
	var turnRequest jobRequest
	fixtureOK(readJobJSON(filepath.Join(status.EvidenceDir, "implementation-1", "turn"), "invocation.json", &turnRequest))
	if !strings.Contains(turnRequest.Prompt, input.Diagnostic) || !strings.Contains(turnRequest.Prompt, "as data") ||
		strings.Contains(turnRequest.Prompt, input.GitDir) || strings.Contains(turnRequest.Prompt, digest) {
		t.Fatalf("unexpected native prompt: %s", turnRequest.Prompt)
	}
	selected := fixtureValue(collectJob(t.Context(), fresh.JobID))
	expected := deliveryResult{fresh.JobID, filepath.Join(fresh.directory(), "delivery.git"), fresh.branchRef(), q, fresh.CommitID, original.SpecPath,
		original.Approval.Binding.SHA256, status.Candidate, "passed", "reviews_complete_no_findings", status.EvidenceDir,
		filepath.Join(status.EvidenceDir, "implementation-1", "collect")}
	if selected != expected || selected.DeliveryGitDir == old.DeliveryGitDir {
		t.Fatalf("collection not bound to fresh job: %+v", selected)
	}
	if got := leadFixtureGit(t, selected.DeliveryGitDir, "rev-list", "--parents", "-n", "2", selected.Candidate); got !=
		selected.Candidate+" "+fresh.CommitID+"\n"+fresh.CommitID+" "+q+"\n" {
		t.Fatalf("wrong linked history %q", got)
	}
	if a, b := leadFixtureGit(t, selected.DeliveryGitDir, "rev-parse", fresh.CommitID+"^{tree}"),
		leadFixtureGit(t, selected.DeliveryGitDir, "rev-parse", selected.Candidate+"^{tree}"); a != b {
		t.Fatal("revalidation modified the tree")
	}

	fixtureOK(readJobJSON(original.directory(), repairRecordFile, &record))
	record.Attempts[0].Closed = &repairClosure{"verified fixture closure", *status.Consumption, new(int64(0)), new(int64(0))}
	second := repairAttempt{repairIntent: record.Attempts[0].repairIntent}
	second.ID = strings.Repeat("b", 64)
	second.Carried = *status.Consumption
	record.Attempts = append(record.Attempts, second)
	fixtureOK(saveJSON(original.directory(), repairRecordFile, record))
	input.Reservation = second.ID
	if _, err := preparePlan(brief); err == nil || !strings.Contains(err.Error(), "duplicate repair reservation or trigger") {
		t.Fatalf("used trigger reopened under a fresh ID: %v", err)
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

func fixtureRepairDeletion(t *testing.T, store, parent, path string, id planningIdentity) string {
	t.Helper()
	g := planningGit{dir: store, index: filepath.Join(t.TempDir(), "index")}
	fixtureValue(g.output("read-tree", parent))
	fixtureValue(g.input("0 "+strings.Repeat("0", len(parent))+"\t"+path+"\x00", nil, "update-index", "-z", "--index-info"))
	tree := strings.TrimSpace(fixtureValue(g.output("write-tree")))
	return strings.TrimSpace(fixtureValue(g.input("", id.environment(), "commit-tree", tree, "-p", parent, "-m", "Remove approved fixture spec")))
}
