package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fixtureContinuationRemote struct {
	endpoint       string
	observation    continuationObservation
	probes, pushes int
	beforePush     func(planningGit)
	afterPush      func(*continuationObservation)
}

func (f *fixtureContinuationRemote) observe(ctx context.Context, dest draftIntent, _ continuationDraft) (continuationObservation, error) {
	f.probes++
	got := f.observation
	dest.PushEndpoint, dest.Transport = f.endpoint, "file"
	err := observeContinuationGit(ctx, dest, &got)
	got.Base, got.Topic = got.GitBase, got.GitTopic
	if f.pushes > 0 && f.afterPush != nil {
		f.afterPush(&got)
	}
	return got, err
}

func (f *fixtureContinuationRemote) push(ctx context.Context, dest draftIntent, store planningGit, old, next string) error {
	f.pushes++
	if f.beforePush != nil {
		f.beforePush(planningGit{dir: f.endpoint, bare: true})
	}
	dest.PushEndpoint, dest.Transport = f.endpoint, "file"
	return (hostContinuationRemote{}).push(ctx, dest, store, old, next)
}

func setupContinuationFixture(t *testing.T, fault string) (fixture, approvedPlan, jobOutcome, continuationDecision, continuationPublication, *fixtureContinuationRemote) {
	t.Helper()
	requireOwnerFixtureHost(t)
	f, brief := managedPlanningFixtureWithReviews(t, true, []string{"verify", "literal"})
	brief.DraftIntent = fixtureDraftIntent(brief)
	a := approveImplementationWithPlanningCount(t, brief, 120, 0, 1)
	dir := a.directory()
	t.Cleanup(func() {
		if t.Failed() {
			data, _ := os.ReadFile(filepath.Join(dir, jobAttemptDir, "implementation-1", "collect", "stderr"))
			t.Logf("original fixture collect stderr: %s", data)
		}
	})
	write(t, filepath.Join(dir, "fixture-candidate"), "final", 0600)
	write(t, filepath.Join(dir, "fixture-review-fault"), fault, 0600)
	outcome := "reviews_complete_no_findings"
	if fault == "draft-findings" {
		outcome = ownerFindingsOutcome
	}
	requireJobState(t, f, a.JobID, "run", 0, outcome, "removed", "--implement")
	out := requireJobState(t, f, a.JobID, "status", 0, outcome, "removed")
	if fault == "draft-findings" {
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
	dest := *a.DraftIntent
	endpoint := filepath.Join(t.TempDir(), "draft.git")
	fixtureValue((planningGit{dir: f.root}).input("", []string{"GIT_ALLOW_PROTOCOL=file"}, "clone", "--bare", "--no-hardlinks", collection.Result.DeliveryGitDir, endpoint))
	git(t, endpoint, "update-ref", dest.BaseRef, a.BaseID)
	draft := continuationDraft{RepositoryID: 19, Number: 42, NodeID: "PR_fixture", URL: "https://" + dest.Repository + "/pull/42"}
	remote := &fixtureContinuationRemote{endpoint: endpoint, observation: continuationObservation{
		Draft: draft, Repository: dest.Repository, BaseRepositoryID: draft.RepositoryID, TopicRepositoryID: draft.RepositoryID,
		BaseRef: dest.BaseRef, TopicRef: dest.TopicRef, DefaultRef: dest.BaseRef, State: "open", IsDraft: true,
	}}
	observed := fixtureValue(remote.observe(t.Context(), dest, draft))
	remote.probes = 0
	journal := continuationPublication{
		Version: 1, Authority: continuationAuthority{
			HandoffSHA256: handoffDigest(a), Decision: a.Approval.Decision, Binding: a.Approval.Binding,
			DraftReviewSHA256: string(a.Approval.DraftReviewSHA256), OwnerResponse: "The exact spec and scoped draft are approved.",
			AllowsTopicFastForward: true, OwnerEvidence: "draft-owner-response.txt", Destination: dest,
		},
		Destination: dest, Draft: draft, Confirmed: observed, Collection: collection,
	}
	write(t, filepath.Join(dir, journal.Authority.OwnerEvidence), journal.Authority.OwnerResponse, 0600)
	observationData := fixtureValue(json.Marshal(observed))
	write(t, filepath.Join(dir, "draft-push-observation.json"), string(observationData), 0600)
	write(t, filepath.Join(dir, "draft-create-observation.json"), string(observationData), 0600)
	push := continuationOriginalEffect{Kind: "push", Outcome: "confirmed", AuthoritySHA256: continuationDigest(journal.Authority),
		Destination: dest, Base: a.BaseID, SpecCommit: a.CommitID, New: out.Candidate, EvidenceSHA256: digestBytes(observationData), Evidence: "draft-push-observation.json"}
	create := push
	create.Kind, create.Old, create.Draft, create.Evidence = "create", out.Candidate, &observed, "draft-create-observation.json"
	journal.Effects = []continuationOriginalEffect{push, create}
	fixtureOK(replaceJSON(dir, continuationPublicationFile, ".publication-", journal, true))
	decision := continuationDecision{OriginalJob: a.JobID, Candidate: out.Candidate, Decision: "Address the missing alternate case.",
		Requirement: "Verify application behavior", Assignment: "Cover the alternate application input.", ScopeReason: "The approved behavior already applies to the alternate input.",
		PlanningSeconds: new(int64(1))}
	if fault == "draft-findings" {
		tests := out.Reviews[2]
		decision.Findings = []continuationSelection{{tests.Pass, tests.EvidenceSHA256, 0, tests.Report.Findings[0].Location}}
	}
	return f, a, out, decision, journal, remote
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
			f, original, prior, decision, journal, remote := setupContinuationFixture(t, "draft-findings")
			dir := original.directory()
			originalReport := contents(t, filepath.Join(prior.Reviews[2].Evidence, "result.json"))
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
			var want = out.Candidate
			if effect == "competing-write" {
				want = original.CommitID
				remote.beforePush = func(g planningGit) {
					fixtureValue(g.output("update-ref", journal.Destination.TopicRef, want, prior.Candidate))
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
			if got := strings.TrimSpace(git(t, remote.endpoint, "rev-parse", journal.Destination.TopicRef)); got != want {
				t.Fatalf("remote topic is %s, want %s", got, want)
			}
			var recorded continuationPublication
			fixtureOK(readJobJSON(dir, continuationPublicationFile, &recorded))
			if recorded.Attempt == nil || recorded.Disposition == nil || recorded.Disposition.IntentSHA256 != continuationDigest(*recorded.Attempt) ||
				recorded.Attempt.Lease != "--force-with-lease="+journal.Destination.TopicRef+":"+prior.Candidate ||
				recorded.Outstanding != (effect != "confirmed") || recorded.Disposition.After.Topic != want {
				t.Fatalf("publication evidence changed: %+v", recorded)
			}
			if actual := fixtureValue(readSealedJob(dir)); continuationDigest(actual) != before ||
				contents(t, filepath.Join(prior.Reviews[2].Evidence, "result.json")) != originalReport ||
				strings.TrimSpace(git(t, journal.Collection.Result.DeliveryGitDir, "rev-parse", "HEAD")) != prior.Candidate {
				t.Fatal("original private delivery, seal or review was mutated")
			}
		})
	}
}

func TestManagedComposeReviewedContinuationDrift(t *testing.T) {
	_, original, prior, decision, journal, remote := setupContinuationFixture(t, "draft-findings")
	dir := original.directory()
	cleanupPath := filepath.Join(dir, jobCleanupFile)
	reportPath := filepath.Join(prior.Reviews[2].Evidence, "result.json")
	for _, test := range []struct {
		name   string
		probes int
		change func(*continuationDecision, *continuationPublication) func()
	}{
		{"candidate", 0, func(d *continuationDecision, _ *continuationPublication) func() {
			d.Candidate = original.CommitID
			return nil
		}},
		{"authority", 0, func(_ *continuationDecision, j *continuationPublication) func() {
			j.Authority.Restricted = true
			return nil
		}},
		{"destination", 0, func(_ *continuationDecision, j *continuationPublication) func() {
			j.Destination.PushEndpoint += "-other"
			return nil
		}},
		{"outstanding effect", 0, func(_ *continuationDecision, j *continuationPublication) func() { j.Outstanding = true; return nil }},
		{"unknown allowance", 0, func(d *continuationDecision, _ *continuationPublication) func() { d.PlanningSeconds = nil; return nil }},
		{"exhausted allowance", 0, func(d *continuationDecision, _ *continuationPublication) func() {
			d.PlanningSeconds = original.Limits.ActiveSeconds
			return nil
		}},
		{"review report", 0, func(_ *continuationDecision, _ *continuationPublication) func() {
			old := contents(t, reportPath)
			write(t, reportPath, old+" ", 0600)
			return func() { write(t, reportPath, old, 0600) }
		}},
		{"cleanup", 0, func(_ *continuationDecision, _ *continuationPublication) func() {
			old := contents(t, cleanupPath)
			write(t, cleanupPath, "{}", 0600)
			return func() { write(t, cleanupPath, old, 0600) }
		}},
		{"wrong PR", 1, func(_ *continuationDecision, _ *continuationPublication) func() {
			remote.observation.Draft.Number++
			return func() { remote.observation.Draft.Number-- }
		}},
		{"wrong head", 1, func(_ *continuationDecision, _ *continuationPublication) func() {
			git(t, remote.endpoint, "update-ref", journal.Destination.TopicRef, original.CommitID)
			return func() { git(t, remote.endpoint, "update-ref", journal.Destination.TopicRef, prior.Candidate) }
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			d, j := decision, journal
			if restore := test.change(&d, &j); restore != nil {
				defer restore()
			}
			fixtureOK(replaceJSON(dir, continuationPublicationFile, ".publication-", j, true))
			probes := remote.probes
			if _, err := prepareContinuation(t.Context(), d, remote); err == nil || remote.probes-probes != test.probes ||
				remote.pushes != 0 {
				t.Fatalf("drift did not stop at expected gate: error=%v, remote reads=%d", err, remote.probes-probes)
			}
			assertAbsent(t, filepath.Join(dir, continuationFile))
		})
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
			f, original, prior, decision, publication, remote := setupContinuationFixture(t, "draft-findings")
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
			if head := strings.TrimSpace(git(t, remote.endpoint, "rev-parse", publication.Destination.TopicRef)); head != prior.Candidate {
				t.Fatalf("draft topic changed to %s", head)
			}
		})
	}
}
