package main

import (
	"encoding/json"
	"os"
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
	requireOwnerFixtureHost(t)
	f, b := managedPlanningFixtureWithOwner(t, t, true, []string{"literal"})
	b.DraftIntent = fixtureDraftIntent(b)
	b.FinalChecks = finalSelection{"verify"}
	b.Limits = planningLimits{new(int64(0)), new(int64(500)), allow}
	var prepared preparedPlan
	planSuccess(t, b, &prepared, "prepare")
	writeDraft(t, prepared, fixtureSpec)
	approval := reviewDraft(t, prepared)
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
	for _, candidate := range []string{"final", "intermediate", "unclassified"} {
		t.Run(candidate, func(t *testing.T) {
			f, p, out := stagedDraft(t, candidate, "")
			delivery := fixtureValue(collectJob(t.Context(), p.JobID, collectOptions{}))
			assertAbsent(t, filepath.Dir(p.finalDir(false)))
			remote, input := initialDraftFixture(t, f, p, out, delivery.DeliveryGitDir)
			_, err := openManagedDraft(t.Context(), p.JobID, input, remote)
			dir := p.finalDir(false)
			if _, stat := os.Stat(filepath.Join(dir, "result.json")); stat != nil {
				diagnostic, _ := os.ReadFile(filepath.Join(dir, "evidence", "collect", "stderr"))
				t.Fatalf("missing result %v %s", err, diagnostic)
			}
			if candidate == "final" {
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
}

func TestStagedReviewedUpdates(t *testing.T) {
	t.Run("rounds", func(t *testing.T) {
		origin := runOriginWithChecks(t, t, "rounds-original", "# Application behavior\n\nVerify each approved application input.\n", "", nil, "verify")
		testManagedDraftRoundScenario(t, "staged-third", origin)
	})
	t.Run("one-off", func(t *testing.T) {
		origin := runOriginWithChecks(t, t, "draft-findings", fixtureSpec, "", nil, "verify")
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
		if _, err := publishContinuation(t.Context(), i, remote); err != nil || remote.pushes != 1 {
			t.Fatalf("reviewed update: %v", err)
		}
		if f, _, err := readFinal(t.Context(), p, false); err != nil || f.Revision != out.Candidate {
			t.Fatal("missing exact final receipt", err)
		}
	})
}

func TestStagedRoundRepair(t *testing.T) {
	origin := runOriginWithChecks(t, t, "rounds-original", "# Application behavior\n\nVerify each approved application input.\n", grantRepair, nil, "verify")
	testManagedDraftRoundScenario(t, "staged-correction", origin)
}
