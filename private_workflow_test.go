package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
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
	if out.LastAttempt != 1 || out.Validation != "passed" || out.BoundaryState != "removed" || receipt.Candidate != out.Candidate || len(receipt.Checks) != len(p.RequiredChecks) || len(out.Reviews) != len(reviewPasses) {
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
