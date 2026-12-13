package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type fixtureStopSummaryService struct {
	*fixtureContinuationRemote
	body        string
	readCount   int
	patchCount  int
	beforeRead  func(*fixtureStopSummaryService)
	lostReply   bool
	keepOldBody bool
}

func (f *fixtureStopSummaryService) observeStopSummary(ctx context.Context, intent publicationIntent, draft continuationDraft) (publicationObservation, string, error) {
	f.readCount++
	if f.beforeRead != nil {
		f.beforeRead(f)
	}
	refs, err := f.observe(ctx, intent.Destination, draft)
	return publicationObservation{
		Refs: refs, BodySHA256: digestBytes([]byte(f.body)), AppendixSHA256: intent.SpecSHA256,
		Title: intent.Create.Title, Creator: intent.Create.Creator, Created: intent.Create.Started,
	}, f.body, err
}

func (f *fixtureStopSummaryService) patchStopSummary(ctx context.Context, dest draftIntent, draft continuationDraft, body string) error {
	return patchManagedDraftStopSummary(ctx, dest, draft, body, func(ctx context.Context, host, method, path string, payload, result any) error {
		r, err := publicationAPIRequest(ctx, method, "https://"+host+"/"+path, payload)
		if err != nil {
			return err
		}
		return doPublicationRequest(publicationTestTransport(func(r *http.Request) (*http.Response, error) {
			f.patchCount++
			host, repo, _ := strings.Cut(f.observation.Repository, "/")
			if r.Method != http.MethodPatch || r.URL.Host != host ||
				r.URL.Path != fmt.Sprintf("/repos/%s/pulls/%d", repo, f.observation.Draft.Number) ||
				r.URL.RawQuery != "" || r.Header.Get("Content-Type") != "application/json" {
				return nil, errors.New("wrong scoped PATCH request")
			}
			defer r.Body.Close()
			var fields map[string]string
			if err := json.NewDecoder(r.Body).Decode(&fields); err != nil || len(fields) != 1 || fields["body"] != body {
				return nil, errors.New("expected only the desired body")
			}
			if !f.keepOldBody {
				f.body = fields["body"]
			}
			if f.lostReply {
				return nil, io.ErrUnexpectedEOF
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("{}"))}, nil
		}), r, result)
	})
}

func TestManagedDraftStopSummary(t *testing.T) {
	checkLeadRepairGuidance(t)
	refs := leadDraftReferences()
	delivery := contents(t, filepath.Join(refs, "delivery.md"))
	planning := contents(t, filepath.Join(refs, "planning.md"))
	_, handoff, ok := strings.Cut(delivery, "### Managed Draft Stop Summary")
	handoff, _, ended := strings.Cut(handoff, "## Accept the implementation")
	if !ok || !ended || !strings.Contains(planning, "automatic repair stops with a new review finding") {
		t.Fatal("the packaged Lead must disclose and route the Managed Draft Stop Summary")
	}
	const handoffCommand = "wranglr job refresh-managed-draft-stop-summary < stop-summary.json"
	for _, marker := range []string{handoffCommand, "original_job", "repair_job", "reservation", "claim_sha256",
		"candidate", managedDraftStopReason, "original_draft_request", "passing checks", "confirmed cleanup"} {
		if !strings.Contains(handoff, marker) {
			t.Fatalf("missing packaged Lead handoff marker %q", marker)
		}
	}

	const spec = "# Application behavior\n\nAdd a regression assertion for the alternate input.\n"
	f, original, prior, decision, journal, base := setupContinuationFixtureWithSpec(t, "automatic-draft-findings", spec)
	dir := original.directory()
	decision.AutomaticReviewRepair = true
	decision.Requirement = "Add a regression assertion for alternate input."
	decision.ScopeReason = "The approved spec requires coverage of alternate input."
	decision.Assignment = "Approved requirement: " + decision.Requirement +
		"\nBounded repair: Add only the alternate input assertion.\nScope rationale: " + decision.ScopeReason
	prepared := fixtureValue(prepareContinuation(t.Context(), decision, base))
	write(t, filepath.Join(prepared.directory(), "fixture-expected-assignment"), decision.Assignment, 0600)
	p := runContinuationFixture(t, prepared, f, "final", "continuation-nonblocking", ownerFindingsOutcome, 0)
	out := requireJobState(t, f, p.JobID, "status", 0, ownerFindingsOutcome, "removed")
	closed := fixtureValue(closeContinuation(t.Context(), p.JobID))
	if out.Validation != "passed" || out.Candidate == prior.Candidate || !reflect.DeepEqual(closed.Consumption, *out.Consumption) ||
		len(out.Reviews[2].Report.Findings) != 1 {
		t.Fatal("fixture must have a closed, checked repair with a fresh finding")
	}
	var reservation continuationReservation
	fixtureOK(readJobJSON(dir, continuationFile, &reservation))
	request := managedDraftStopInput{
		OriginalJob: original.JobID, RepairJob: p.JobID, Reservation: reservation.ID,
		Claim: reservation.Claim, Candidate: out.Candidate, Reason: managedDraftStopReason, Draft: base.originalInput,
	}
	// Round trip the private handoff through the command's real input decoder.
	var input managedDraftStopInput
	fixtureOK(decodePlanningInput(strings.NewReader(string(fixtureValue(json.Marshal(request)))), &input))
	if !reflect.DeepEqual(request, input) {
		t.Fatal("host input lost private repair or original draft bindings")
	}
	journalPath := filepath.Join(dir, publicationFile)
	journalBytes := contents(t, journalPath)
	compan := filepath.Join(dir, managedDraftStopSummaryFile)
	decisionPath := filepath.Join(dir, draftDecisionFile)
	decisionBytes := contents(t, decisionPath)
	originalDraft := base.observation
	checkUnchanged := func(t *testing.T) {
		t.Helper()
		if contents(t, journalPath) != journalBytes || base.pushes != 0 || base.creationCount != 1 ||
			base.observation != originalDraft ||
			strings.TrimSpace(git(t, base.endpoint, "rev-parse", original.branchRef())) != prior.Candidate ||
			strings.TrimSpace(git(t, base.endpoint, "rev-parse", original.DraftIntent.BaseRef)) != original.BaseID {
			t.Fatal("summary changed the original publication, draft identity, or published refs")
		}
	}

	const prefix = "Human edit about the Managed Draft Stop Summary.\r\n\r\n"
	const suffix = "\n\nHuman edit following it. \t\n"
	withHumanProse := prefix + base.body + suffix
	for _, tc := range []struct {
		name          string
		body          string
		setup         func(*testing.T, *fixtureStopSummaryService, *managedDraftStopInput)
		wantPatches   int
		wantReads     int
		wantConfirmed bool
		wantFenced    bool
	}{
		{name: "missing-body-grant", setup: func(t *testing.T, _ *fixtureStopSummaryService, _ *managedDraftStopInput) {
			var evidence draftDecisionEvidence
			fixtureOK(readJobJSON(dir, draftDecisionFile, &evidence))
			evidence.Effects = evidence.Effects[:3]
			fixtureOK(replaceJSON(dir, draftDecisionFile, ".draft-decision-", evidence, true))
			t.Cleanup(func() { write(t, decisionPath, decisionBytes, 0600) })
			fixtureOK(modernDraftGrant(dir, original, draftInitialPush, draftCreate, draftFastForward))
		}},
		{name: "legacy-digest-cannot-grant-refresh", setup: func(t *testing.T, _ *fixtureStopSummaryService, _ *managedDraftStopInput) {
			legacy := original
			legacy.Approval.DraftReviewSHA256 = draftReviewHash(legacy.legacyDraftReviewDigest(legacy.Approval.Binding))
			evidence := legacy.draftDecisionEvidence()
			fixtureOK(replaceJSON(dir, draftDecisionFile, ".draft-decision-", evidence, true))
			t.Cleanup(func() { write(t, decisionPath, decisionBytes, 0600) })
			fixtureOK(modernDraftGrant(dir, legacy, draftInitialPush, draftCreate, draftFastForward))
			evidence.Effects = append(evidence.Effects, draftStopSummary)
			fixtureOK(replaceJSON(dir, draftDecisionFile, ".draft-decision-", evidence, true))
			if err := modernDraftGrant(dir, legacy, draftStopSummary); err == nil {
				t.Fatal("a legacy review digest accepted the extra body effect")
			}
		}},
		{name: "wrong-stop-reason", setup: func(_ *testing.T, _ *fixtureStopSummaryService, input *managedDraftStopInput) {
			input.Reason = "failed_checks"
		}},
		{name: "wrong-sha", setup: func(_ *testing.T, _ *fixtureStopSummaryService, input *managedDraftStopInput) {
			input.Candidate = prior.Candidate
		}},
		{name: "wrong-draft", wantReads: 1, setup: func(t *testing.T, remote *fixtureStopSummaryService, _ *managedDraftStopInput) {
			remote.observation.Draft.NodeID = "foreign"
			t.Cleanup(func() { remote.observation = originalDraft })
		}},
		{name: "remote-head-mismatch", wantReads: 1, setup: func(t *testing.T, remote *fixtureStopSummaryService, _ *managedDraftStopInput) {
			remote.observation.Topic = original.BaseID
			t.Cleanup(func() { remote.observation = originalDraft })
		}},
		{name: "uncertain-push", setup: func(t *testing.T, _ *fixtureStopSummaryService, _ *managedDraftStopInput) {
			changed := publicationJournal{Effects: append([]publicationEffect(nil), journal.Effects...)}
			changed.Effects[0].Disposition = nil
			fixtureOK(replaceJSON(dir, publicationFile, ".publication-", changed, true))
			t.Cleanup(func() { write(t, journalPath, journalBytes, 0600) })
		}},
		{name: "edited-owned-range", body: strings.Replace(withHumanProse, "Reviewed revision", "Human revision", 1), wantReads: 1},
		{name: "duplicate-heading", body: withHumanProse + "\n" + draftFindingsHeading + "\n", wantReads: 1},
		{name: "mixed-heading", body: withHumanProse + "\n### Unresolved Review Findings ##\n", wantReads: 1},
		{name: "duplicate-link", body: withHumanProse + "\n" + approvedDraftLink(*original.DraftIntent, original.CommitID, original.SpecPath), wantReads: 1},
		{name: "missing-section-boundary", body: base.body + "\nMore text", wantReads: 1},
		{name: "unexpected-refresh-heading", body: withHumanProse + "\n" + managedDraftStopHeading + "\n", wantReads: 1},
		{name: "lost-response-new-body", wantPatches: 1, wantReads: 3, wantFenced: true, setup: func(_ *testing.T, remote *fixtureStopSummaryService, _ *managedDraftStopInput) {
			remote.lostReply = true
		}},
		{name: "lost-response-old-body", wantPatches: 1, wantReads: 3, wantFenced: true, setup: func(_ *testing.T, remote *fixtureStopSummaryService, _ *managedDraftStopInput) {
			remote.lostReply, remote.keepOldBody = true, true
		}},
		{name: "drift-before-edit", wantReads: 2, wantFenced: true, setup: func(_ *testing.T, remote *fixtureStopSummaryService, _ *managedDraftStopInput) {
			remote.beforeRead = func(r *fixtureStopSummaryService) {
				if r.readCount == 2 {
					r.body = "Concurrent human edit.\n\n" + r.body
				}
			}
		}},
		{name: "human-prose-preserved", wantPatches: 1, wantReads: 3, wantConfirmed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(func() { checkUnchanged(t) })
			if err := os.Remove(compan); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			remote := &fixtureStopSummaryService{fixtureContinuationRemote: base, body: withHumanProse}
			if tc.body != "" {
				remote.body = tc.body
			}
			input := input
			if tc.setup != nil {
				tc.setup(t, remote, &input)
			}
			got, err := refreshManagedDraftStopSummary(t.Context(), input, remote)
			if remote.patchCount != tc.wantPatches || remote.readCount != tc.wantReads ||
				(err == nil) != tc.wantConfirmed || (err != nil && !strings.Contains(err.Error(), managedDraftStopSummaryName)) {
				t.Fatalf("unexpected summary result: %+v, reads %d and patches %d, %v", got, remote.readCount, remote.patchCount, err)
			}
			if !tc.wantConfirmed && !tc.wantFenced {
				assertAbsent(t, compan)
				return
			}
			var recorded managedDraftStopRecord
			fixtureOK(readJobJSON(dir, managedDraftStopSummaryFile, &recorded))
			if recorded.Disposition == nil || !reflect.DeepEqual(*recorded.Disposition, got) ||
				got.After.BodySHA256 != digestBytes([]byte(remote.body)) {
				t.Fatal("durable disposition did not record the last observation")
			}
			if tc.wantFenced {
				if got.Outcome != "unresolved" {
					t.Fatalf("uncertain summary was not fenced: %+v", got)
				}
				reads := remote.readCount
				if _, err := refreshManagedDraftStopSummary(t.Context(), input, remote); err == nil ||
					remote.readCount != reads || remote.patchCount != tc.wantPatches {
					t.Fatal("an uncertain edit was replayed or observed outside reconciliation")
				}
				// A missing disposition represents interruption after durable intent.
				recorded.Disposition = nil
				fixtureOK(replaceJSON(dir, managedDraftStopSummaryFile, ".publication-", recorded, true))
				if _, err := refreshManagedDraftStopSummary(t.Context(), input, remote); err == nil || remote.readCount != reads {
					t.Fatal("interrupted intent was not fenced")
				}
				return
			}
			link := approvedDraftLink(*original.DraftIntent, original.CommitID, original.SpecPath)
			beforeRange, _, _ := strings.Cut(withHumanProse, draftFindingsHeading)
			if got.Outcome != "confirmed" || !strings.HasPrefix(remote.body, beforeRange) ||
				!strings.HasSuffix(remote.body, suffix) || strings.Count(remote.body, link) != 1 ||
				!strings.Contains(remote.body, "Verification of the current published head "+prior.Candidate) ||
				!strings.Contains(remote.body, managedDraftStopMessage) ||
				strings.Contains(remote.body, out.Candidate) ||
				strings.Contains(remote.body, out.Reviews[2].Report.Findings[0].Observation) {
				t.Fatalf("summary did not preserve the human prose, appendix and C0-only verification: %q", remote.body)
			}
			for _, finding := range input.Draft.Findings {
				if !strings.Contains(remote.body, "- "+finding.Summary) {
					t.Fatal("summary lost a still-open original finding")
				}
			}
			body := remote.body
			second := fixtureValue(refreshManagedDraftStopSummary(t.Context(), input, remote))
			if second.Outcome != "no_op" || remote.patchCount != 1 || remote.body != body {
				t.Fatal("confirmed summary repeated or changed the edit")
			}
			remote.body = strings.Replace(body, managedDraftStopMessage, "Changed managed text.", 1)
			if _, err := refreshManagedDraftStopSummary(t.Context(), input, remote); err == nil || remote.patchCount != 1 {
				t.Fatal("changed confirmed range was edited again")
			}
		})
	}
}
