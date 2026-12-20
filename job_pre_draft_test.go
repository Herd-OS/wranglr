package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestManagedPrivatePreDraftRepair(t *testing.T) {
	requireOwnerFixtureHost(t)
	guide := contents(t, filepath.Join(leadDraftReferences(), "delivery.md"))
	if !strings.Contains(guide, "wranglr job repair-before-draft ORIGINAL_JOB") {
		t.Fatal("Lead command missing")
	}
	git := fixtureValue(exec.LookPath("git"))
	origin := runContinuationOrigin(t, t, "rounds-private-original", "# Application behavior\n\nVerify each approved application input.\n", grantRepair)
	f, p, prior := origin.f, origin.plan, origin.out
	ctx, dir := t.Context(), p.directory()
	bin := filepath.Join(f.base, "bin")
	log := installLocalRemoteTripwires(t, bin, git)
	assertReviewed := func(t *testing.T, out jobOutcome) {
		t.Helper()
		receipt := fixtureValue(readCollectionReceipt(filepath.Join(out.EvidenceDir, "implementation-1", "collect")))
		if out.LastAttempt != 1 || out.Validation != "passed" || out.BoundaryState != "removed" || receipt.Candidate != out.Candidate ||
			len(receipt.Checks) != len(p.RequiredChecks) || len(out.Reviews) != len(reviewPasses) {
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
	assertReviewed(t, prior)
	a := fixtureRoundAssignment("case-1, case-2 and case-3")
	d := preDraftDecision{preDraftBinding: preDraftBinding{handoffDigest(p), ownerFixtureDigests(prior)}}
	d.continuationDecision = continuationDecision{
		OriginalJob: p.JobID, Candidate: prior.Candidate, Decision: a.Decision,
		Assignment: a.Assignment, Requirement: a.Requirement, ScopeReason: a.ScopeReason, PlanningSeconds: new(int64(2)),
	}
	for n, review := range prior.Reviews {
		id := fmt.Sprintf("case-%d", n+1)
		entry := continuationSelection{review.Pass, review.EvidenceSHA256, 0, review.Report.Findings[0].Location}
		d.Groups = append(d.Groups, roundFindingGroup{
			ID: id, Requirement: a.Requirement, Disposition: "blocker", Evidence: "Verified missing assertion for " + id,
			RepairPaths: []string{id + ".txt"}, Triage: &roundTriage{Priority: "P2", Relation: "new"},
			Entries: []continuationSelection{entry},
		})
		d.Findings = append(d.Findings, entry)
	}
	raw := fixtureValue(json.Marshal(d))
	var stdout, stderr bytes.Buffer
	command := cli{in: bytes.NewReader(raw), out: &stdout, err: &stderr}
	writers := 0
	run := func(ctx context.Context, op, id, mode string) (jobOutcome, error) {
		writers++
		child := filepath.Join(filepath.Dir(dir), id)
		c := fixtureValue(readSealedJob(child))
		if !c.RepairProof.PreDraft || c.Approval.Decision != p.Approval.Decision || c.DraftIntent != nil || c.Limits.ValidationRepairs != "" ||
			*c.Approval.Consumption.ActiveSeconds != *prior.Consumption.ActiveSeconds+2 || !slices.Equal(c.RequiredChecks, p.RequiredChecks) {
			t.Fatal("writer changed approval, usage or checks")
		}
		for name, value := range map[string]string{
			"candidate": "final", "review-fault": "rounds-private-final", "expected-start": prior.Candidate,
			"expected-assignment": d.writerAssignment(), "expected-baseline": prior.Candidate,
		} {
			write(t, filepath.Join(child, "fixture-"+name), value, 0600)
		}
		return executeJobMode(ctx, op, id, mode)
	}
	if command.repairBeforeDraft(p.JobID, run) != 0 {
		t.Fatal(stderr.String())
	}
	var result preDraftResult
	fixtureOK(json.Unmarshal(stdout.Bytes(), &result))
	out, view := result.Terminal, result.Closure.Local
	child := fixtureValue(readSealedJob(filepath.Join(filepath.Dir(dir), result.Child)))
	claim := fixtureValue(child.readOneOffClaim(dir))
	assertReviewed(t, out)
	if writers != 1 || claim.Claim != handoffDigest(child) || claim.Local.Inspection != nil || view == nil || len(view.GroupDigests) != 3 || out.Candidate == prior.Candidate {
		t.Fatal("missing claimed child and closure")
	}
	t.Run("spent slot", func(t *testing.T) {
		stderr.Reset()
		command.in = bytes.NewReader(raw)
		if command.run([]string{"job", "repair-before-draft", p.JobID}) != 1 || !strings.Contains(stderr.String(), "slot spent") {
			t.Fatalf("dispatch missed spent slot: %s", stderr.String())
		}
		after := fixtureValue(child.readOneOffClaim(dir))
		if continuationDigest(after) != continuationDigest(claim) || writers != 1 {
			t.Fatal("changed retained claim or launched another writer")
		}
		for _, candidate := range []jobOutcome{prior, out} {
			if _, err := os.Stat(filepath.Join(candidate.EvidenceDir, "implementation-1", "collect", "candidate.bundle")); err != nil {
				t.Fatal(err)
			}
		}
		assertAbsent(t, filepath.Join(dir, publicationFile))
		assertAbsent(t, filepath.Join(dir, "delivery.git"))
		checkLocalRemoteTripwire(t, "spent slot", log)
	})
	t.Run("three fixes and one draft", func(t *testing.T) {
		inspection := roundInspection{
			Ordinal: 1, Claim: claim.Claim, Closure: view.Closure, Predecessor: prior.Candidate,
			Candidate: out.Candidate, Patches: view.Patches, Scope: true, Exposure: true, Checks: true,
			Decision: roundAccept, PlanningSeconds: new(int64(1)),
		}
		_, _, err := localClosure(ctx, child, claim, func(_ jobOutcome, store string) error {
			inspection.PreDraft = &preDraftAcceptance{
				Net:        fixtureValue(preDraftNet(ctx, store, p.BaseID, out.Candidate)),
				Downstream: "Regression assertions only, no interface changes.", Additional: []acceptanceCheck{},
			}
			for _, group := range d.Groups {
				path := group.RepairPaths[0]
				entry := fixtureValue(implementationGitOutput(ctx, store, "ls-tree", "-z", out.Candidate, "--", path))
				inspection.Fixes = append(inspection.Fixes, roundFixEvidence{
					ID: group.ID, Disposition: "fixed", GroupSHA256: view.GroupDigests[group.ID],
					Path: path, AfterEntry: entry, AfterCode: "assert expected behavior for " + group.ID,
					Behavior: "Added direct regression assertion for " + group.ID,
				})
			}
			return nil
		})
		fixtureOK(err)
		accepted := fixtureValue(closeContinuationWithInspection(ctx, result.Child, &inspection))
		if accepted.Local.Disposition != roundAccept || len(inspection.Fixes) != 3 {
			t.Fatal("missing acceptance")
		}
		delivery := fixtureValue(collectJob(ctx, p.JobID, collectOptions{}))
		if delivery.Candidate != out.Candidate || delivery.JobID != p.JobID {
			t.Fatal("collected wrong candidate")
		}
		checkLocalRemoteTripwire(t, "through acceptance and collection", log)
		fixtureOK(os.Remove(filepath.Join(bin, "git")))
		remote, input := initialDraftFixture(t, f, p, out, delivery.DeliveryGitDir)
		body := input.Body + "\n\n" + approvedDraftLink(*p.DraftIntent, p.CommitID, p.SpecPath)
		input.Payload = &draftPayloadInspection{digestBytes([]byte(input.Title)), digestBytes([]byte(body))}
		opened := fixtureValue(openManagedDraft(ctx, p.JobID, input, remote))
		if _, err := openManagedDraft(ctx, p.JobID, input, remote); err == nil || opened.After.Refs.GitTopic != out.Candidate || opened.After.Refs.Draft != remote.observation.Draft ||
			remote.pushes != 1 || remote.creationCount != 1 || !slices.Equal(remote.oldValues, []string{""}) || remote.body != body {
			t.Fatal("wrong publication or replay")
		}
	})
}
