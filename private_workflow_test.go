package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const privateRepairSpec = `# Application behavior

Verify case-1.
Verify case-2.
Verify case-3.
Verify case-4.
Exclude case-5 from this change.
`

func fourBlockerDecision(t *testing.T, p approvedPlan, prior jobOutcome, excluded bool) localContinuationDecision {
	t.Helper()
	d := localContinuationDecision{continuationDecision: continuationDecision{
		OriginalJob: p.JobID, Candidate: prior.Candidate, Decision: "Repair missing assertions", ScopeReason: "Each assertion covers an approved application input.", PlanningSeconds: new(int64(2)),
	}}
	var requirements []string
	for _, review := range prior.Reviews {
		for index, f := range review.Report.Findings {
			id := fmt.Sprintf("case-%d", len(d.Groups)+1)
			if f.Observation != "Missing assertion for "+id {
				t.Fatalf("unexpected finding %s", f.Observation)
			}
			entry := continuationSelection{review.Pass, review.EvidenceSHA256, index, f.Location}
			g := roundFindingGroup{ID: id, Requirement: "Verify " + id + ".", Disposition: "blocker", Evidence: "Verified missing assertion for " + id, RepairPaths: []string{id + ".txt"}, Triage: &roundTriage{Priority: "P2", Relation: "new"}, Entries: []continuationSelection{entry}}
			if id == "case-5" {
				g.Disposition, g.Requirement, g.RepairPaths = "out_of_scope", "Exclude case-5 from this change.", nil
			} else {
				requirements = append(requirements, g.Requirement)
				d.Findings = append(d.Findings, entry)
			}
			d.Groups = append(d.Groups, g)
		}
	}
	d.Requirement = strings.Join(requirements, " ")
	d.Assignment = "Add a regression assertion for each input. " + d.Requirement
	if len(d.Findings) != 4 || (len(d.Groups) == 5) != excluded {
		t.Fatal("wrong number of verified blockers or exclusions")
	}
	return d
}

func assertPrivateChecks(t *testing.T, p approvedPlan, out jobOutcome) {
	t.Helper()
	receipt := fixtureValue(readCollectionReceipt(filepath.Join(out.EvidenceDir, "implementation-1", "collect")))
	wantValidation := "passed"
	if p.RequiredChecks != nil && len(p.RequiredChecks) == 0 {
		wantValidation = "no_checks_required"
	}
	if out.LastAttempt != 1 || out.Validation != wantValidation || out.BoundaryState != "removed" || receipt.Candidate != out.Candidate || len(receipt.Checks) != len(p.RequiredChecks) || len(out.Reviews) != len(reviewPasses) {
		t.Fatal("missing checked and reviewed attempt")
	}
	for n, check := range receipt.Checks {
		if check.Revision != out.Candidate || check.Name != p.RequiredChecks[n] || string(check.Exit) != "0" {
			t.Fatal("wrong check order or head")
		}
	}
	for n, review := range out.Reviews {
		if review.Pass != reviewPasses[n] || review.Report.Candidate != out.Candidate || review.Report.Coverage != "complete" {
			t.Fatal("wrong review or head")
		}
	}
}

func assertPrivateClaim(t *testing.T, child approvedPlan, r continuationReservation, d localContinuationDecision) {
	t.Helper()
	if r.Claim != handoffDigest(child) || !reflect.DeepEqual(r.Decision, d.continuationDecision) || !reflect.DeepEqual(r.Local.Groups, d.Groups) || strings.Count(contents(t, filepath.Join(child.directory(), "compose-owner", "docker-trace")), "native turn\n") != 1 {
		t.Fatal("expected one exact private claim and one writer")
	}
}

func refusedPrivateWriter(t *testing.T, p approvedPlan, d preDraftDecision, diagnostic string) {
	t.Helper()
	var stderr bytes.Buffer
	c := cli{in: bytes.NewReader(fixtureValue(json.Marshal(d))), out: io.Discard, err: &stderr, preDraftWriter: func(context.Context, string, string, string) (jobOutcome, error) {
		t.Fatal("launched refused writer")
		return jobOutcome{}, nil
	}}
	if c.run([]string{"job", "repair-before-draft", p.JobID}) != 1 || !strings.Contains(stderr.String(), diagnostic) {
		t.Fatalf("expected %q, got %s", diagnostic, stderr.String())
	}
	fixtureOK(unusedPrivateSlot(p.directory()))
	for _, name := range []string{publicationFile, "delivery.git", preDraftCollectionPin} {
		assertAbsent(t, filepath.Join(p.directory(), name))
	}
}

func TestCappedPrivateReview(t *testing.T) {
	origin := runOriginWithChecks(t, t, "rounds-private-original", privateRepairSpec, grantRepair, repairCheckNames, true)
	p, out := origin.plan, origin.out
	d := preDraftDecision{fourBlockerDecision(t, p, out, false), preDraftBinding{handoffDigest(p), ownerFixtureDigests(out)}}
	fixtureOK(d.verifyPrivateGroups(out, privateRepairSpec, true))
	fixtureOK(modernDraftGrant(p.directory(), p, draftInitialPush, draftCreate))
	book := fixtureValue(p.currentCookbook())
	if err := d.preDraftBinding.verify(p.directory(), p, d.localContinuationDecision, out, book, nil); err == nil || !strings.Contains(err.Error(), "exact pre-draft repair grant") {
		t.Fatalf("capped authority revalidation: %v", err)
	}
	refusedPrivateWriter(t, p, d, "exact pre-draft repair grant")
	d.Findings = d.Findings[:3]
	fixtureOK(d.preDraftBinding.verify(p.directory(), p, d.localContinuationDecision, out, book, nil))
	checkLocalRemoteTripwire(t, "capped repair", origin.remoteLog)
}

func testLocalOnlyAdmission(t *testing.T) {
	requireOwnerFixtureHost(t)
	_, p, out := setupLocalReviewOrigin(t, t, "local-private-checks", fixtureValue(exec.LookPath("git")))
	prior := fixtureValue(verifiedContinuationTerminal(t.Context(), p.directory(), p, out.Candidate))
	assertPrivateChecks(t, p, prior)
	book := fixtureValue(p.currentCookbook())
	fixtureOK(p.preDraftChecks(book.Config, fixtureValue(book.Config.resolveImplementationChecks(p.RequiredChecks))))
	d := fourBlockerDecision(t, p, prior, false)
	fixtureOK(d.verifyPrivateGroups(prior, privateRepairSpec, true))
	if p.DraftIntent != nil || p.hasPreDraftGrant() {
		t.Fatal("expected local-only original")
	}
	refusedPrivateWriter(t, p, preDraftDecision{d, preDraftBinding{handoffDigest(p), ownerFixtureDigests(prior)}}, "exact pre-draft repair grant")

	var child preparedPlan
	planSuccess(t, d, &child, "prepare", "--managed-local-review-repair")
	var review reviewProposal
	planSuccess(t, nil, &review, "review", child.JobID)
	if child.RepairProof.PreDraft || review.LocalRepair == nil || !review.LocalRepair.LocalOnly {
		t.Fatal("expected a separate local repair review")
	}
	approval := planningApproval{Binding: review.Binding, Decision: "owner approved local repair", Consumption: child.RepairProof.Carried}
	planFails(t, approval, "distinct owner decision", "seal", child.JobID)
	approval.LocalRepairSHA256 = review.LocalRepair.Digest
	original := approval
	original.Decision = p.Approval.Decision
	planFails(t, original, "distinct owner decision", "seal", child.JobID)
	var sealed approvedPlan
	planSuccess(t, approval, &sealed, "seal", child.JobID)
	assertAbsent(t, filepath.Join(p.directory(), localClaimPin))
}

func TestJobStatusRecoveredRepairGrantAdmission(t *testing.T) {
	t.Run("local only", testLocalOnlyAdmission)
	origin := runOriginWithChecks(t, t, "rounds-private-original", privateRepairSpec, grantRepair, repairCheckNames, false)
	ctx, p := t.Context(), origin.plan
	dir := p.directory()
	prior := fixtureValue(verifiedContinuationTerminal(ctx, dir, p, origin.out.Candidate))
	assertPrivateChecks(t, p, prior)
	d := fourBlockerDecision(t, p, prior, false)
	expected := privateOriginExpectations{handoffDigest(p), ownerFixtureDigests(prior)}
	want := preDraftBinding{expected.handoff, expected.reviews}
	fixtureOK(d.verifyPrivateGroups(prior, privateRepairSpec, true))
	fixtureOK(want.verify(dir, p, d, prior, fixtureValue(p.currentCookbook()), nil))
	fixtureOK(unusedPrivateSlot(dir))
	t.Run("different handoff", func(t *testing.T) {
		other := digestBytes([]byte("different handoff"))
		if other == expected.handoff {
			t.Fatal("expected a different handoff digest")
		}
		refusedPrivateWriter(t, p, preDraftDecision{d, preDraftBinding{other, expected.reviews}}, "original draft handoff")
	})
	t.Run("missing review", func(t *testing.T) {
		reviews := ownerFixtureDigests(prior)
		delete(reviews, prior.Reviews[0].Pass)
		refusedPrivateWriter(t, p, preDraftDecision{d, preDraftBinding{expected.handoff, reviews}}, "complete verified review set")
	})
	t.Run("additional review", func(t *testing.T) {
		reviews := ownerFixtureDigests(prior)
		reviews["additional"] = prior.Reviews[0].EvidenceSHA256
		refusedPrivateWriter(t, p, preDraftDecision{d, preDraftBinding{expected.handoff, reviews}}, "complete verified review set")
	})
	record := func(name string) string { return contents(t, filepath.Join(dir, name)) }
	original := map[string]string{}
	for _, name := range []string{handoffFile, draftDecisionFile, draftReviewFile, jobRecordFile, jobCleanupFile} {
		original[name] = record(name)
	}
	writers := 0
	command := cli{preDraftWriter: func(ctx context.Context, op, id, mode string) (jobOutcome, error) {
		writers++
		child := filepath.Join(filepath.Dir(dir), id)
		for name, value := range map[string]string{
			"candidate": "final", "review-fault": "rounds-private-final", "expected-start": prior.Candidate,
			"expected-assignment": d.writerAssignment(), "expected-baseline": prior.Candidate,
		} {
			write(t, filepath.Join(child, "fixture-"+name), value, 0600)
		}
		return executeJobMode(ctx, op, id, mode)
	}}
	result, err := admitAndRunPrivateRepair(ctx, d, expected, command.preDraftWriter)
	if writers != 1 || err != nil {
		t.Fatalf("expected one writer dispatch, got %d: %v", writers, err)
	}
	child := fixtureValue(readSealedJob(filepath.Join(filepath.Dir(dir), result.Child)))
	claim := fixtureValue(child.readClaimedLocalRepair(dir))
	assertPrivateClaim(t, child, claim, d)
	assertPrivateChecks(t, p, result.Terminal)
	if claim.Closed == nil || claim.Closed.Revision != result.Terminal.Candidate || result.Terminal.Outcome != "reviews_complete_no_findings" ||
		!reflect.DeepEqual(claim.Local.PreDraft, &want) || !child.RepairProof.PreDraft ||
		child.Approval.Decision != p.Approval.Decision || child.Approval.DraftOwnerResponse != "" ||
		child.RepairProof.Appendix != p.CommitID || child.SpecPath != p.SpecPath || child.Approval.Binding.SHA256 != p.Approval.Binding.SHA256 ||
		*claim.Carried.Corrections != *prior.Consumption.Corrections || *claim.Carried.ActiveSeconds != *prior.Consumption.ActiveSeconds+*d.PlanningSeconds ||
		!reflect.DeepEqual(child.Approval.Consumption, claim.Carried) || child.Limits.ValidationRepairs != "" {
		t.Fatal("private repair changed grant, appendix, counters or closure")
	}
	saved := record(continuationFile)
	if _, err := admitAndRunPrivateRepair(ctx, d, expected, command.preDraftWriter); err == nil || !strings.Contains(err.Error(), "slot spent") || writers != 1 {
		t.Fatalf("spent grant dispatched again or failed for another reason: writers=%d err=%v", writers, err)
	}
	retained := fixtureValue(child.readClaimedLocalRepair(dir))
	assertPrivateClaim(t, child, retained, d)
	if record(continuationFile) != saved || !reflect.DeepEqual(retained, claim) {
		t.Fatal("spent reservation, claim or usage changed")
	}
	for name, before := range original {
		if record(name) != before {
			t.Fatalf("original %s changed", name)
		}
	}
	for _, name := range []string{publicationFile, "delivery.git", preDraftCollectionPin} {
		assertAbsent(t, filepath.Join(dir, name))
	}
	checkLocalRemoteTripwire(t, t.Name(), origin.remoteLog)
}
