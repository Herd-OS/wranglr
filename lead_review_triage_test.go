package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestLeadReviewTriage(t *testing.T) {
	t.Run("independent review briefs and exact legacy replay", func(t *testing.T) {
		b := jobBinding{Commit: "approved", Parent: "base", SpecPath: "spec.md"}
		d := reviewDispatch{reviewIdentity: reviewIdentity{Pass: "correctness", Candidate: "candidate"}}
		initial := composeManagedReviewBrief(b, d)
		if !strings.Contains(initial, "candidate candidate against sealed base base and approved commit approved") ||
			!strings.Contains(initial, "inspect the exact candidate and applicable scope") {
			t.Fatalf("initial review lost full applicable scope: %s", initial)
		}
		b.Start, b.ReviewBaseline, b.Assignment = "predecessor", "original", "repair the assertion"
		legacy := composeManagedReviewBrief(b, d)
		want := composeReviewBrief(b, d.Pass, d.Candidate) +
			"\nReview the cumulative change from the original verified candidate. The current writer started at predecessor."
		if legacy != want {
			t.Fatalf("historical brief changed: %q", legacy)
		}
		b.ReviewTriage = roundReviewTriage([]roundFindingGroup{
			{ID: "blocker", Requirement: "approved behavior", Disposition: "blocker", Evidence: "verified test blocker",
				Triage: &roundTriage{Priority: "P2"}, Entries: []continuationSelection{{Pass: "tests"}}},
			{ID: "edge-case", Requirement: "approved behavior", Disposition: "deferred", Evidence: "verified correctness reason", Triage: &roundTriage{Priority: "P3"},
				Entries: []continuationSelection{{Pass: "correctness"}, {Pass: "correctness"}}},
			{ID: "simplification", Requirement: "approved behavior", Disposition: "dismissed", Evidence: "verified complexity reason", Triage: &roundTriage{Priority: "P2"},
				Entries: []continuationSelection{{Pass: "complexity"}}},
		}, nil)
		for _, pass := range reviewPasses {
			d.Pass = pass
			brief := composeManagedReviewBrief(b, d)
			if !strings.Contains(brief, "targeted follow-up from exact predecessor predecessor to candidate candidate") ||
				!strings.Contains(brief, "earlier fixes") || !strings.Contains(brief, b.Assignment) ||
				!strings.Contains(brief, "against original verified candidate original") ||
				strings.Contains(brief, "Review the cumulative change") {
				t.Fatalf("%s follow-up did not bind the targeted scope: %s", pass, brief)
			}
			for _, owner := range []string{"correctness", "complexity"} {
				wantCount := 0
				if pass == owner {
					wantCount = 1
				}
				if strings.Count(brief, "verified "+owner+" reason") != wantCount {
					t.Fatalf("%s received the wrong verified dispositions: %s", pass, brief)
				}
			}
		}
	})

	t.Run("relevant closed history after an omitted report", func(t *testing.T) {
		current := []roundFindingGroup{{
			ID: "current", Disposition: "blocker", Evidence: "current verified blocker", Triage: &roundTriage{Priority: "P1"},
			RepairPaths: []string{"dispatch.go"}, Entries: []continuationSelection{{Pass: "tests"}},
		}}
		earlier := []roundFindingGroup{
			{ID: "closed", Disposition: "deferred", Evidence: "related historical reason", Triage: &roundTriage{Priority: "P3"},
				Entries: []continuationSelection{{Pass: "correctness", Location: reviewLocation{Kind: "source", Reference: "dispatch.go"}}}},
			{ID: "unrelated", Disposition: "dismissed", Evidence: "unrelated historical reason", Triage: &roundTriage{Priority: "P2"},
				Entries: []continuationSelection{{Pass: "correctness", Location: reviewLocation{Kind: "source", Reference: "format.go"}}}},
		}
		prior := []roundAttempt{{reserved: &roundReservation{Groups: earlier}}, {reserved: &roundReservation{Groups: current}}}
		b := jobBinding{Start: "predecessor", ReviewBaseline: "original", ReviewTriage: roundReviewTriage(current, prior)}
		d := reviewDispatch{reviewIdentity: reviewIdentity{Pass: "correctness", Candidate: "candidate"}}
		brief := composeManagedReviewBrief(b, d)
		if !strings.Contains(brief, "related historical reason") || strings.Contains(brief, "unrelated historical reason") ||
			strings.Contains(brief, "current verified blocker") {
			t.Fatalf("incorrect historical triage in correctness brief: %s", brief)
		}
		d.Pass = "tests"
		brief = composeManagedReviewBrief(b, d)
		if !strings.Contains(brief, "current verified blocker") || strings.Contains(brief, "related historical reason") {
			t.Fatalf("incorrect triage in test-effectiveness brief: %s", brief)
		}
	})

	t.Run("closed disposition and exact reopening", func(t *testing.T) {
		dir := t.TempDir()
		git := func(args ...string) string { return leadFixtureGit(t, dir, args...) }
		git("init", "-q")
		identity := planningIdentity{AuthorName: "Lead fixture", AuthorEmail: "lead@example.invalid", CommitterName: "Lead fixture", CommitterEmail: "lead@example.invalid"}
		write(t, filepath.Join(dir, "evidence.txt"), "unseen assertion fails\n", 0600)
		write(t, filepath.Join(dir, "observed.txt"), "observed behavior\n", 0600)
		write(t, filepath.Join(dir, "unrelated.txt"), "old unrelated text\n", 0600)
		git("add", "--", "evidence.txt", "observed.txt", "unrelated.txt")
		fixtureValue((planningGit{dir: dir}).input("", identity.environment(), "commit", "-qm", "First reviewed candidate"))
		old := strings.TrimSpace(git("rev-parse", "HEAD"))
		write(t, filepath.Join(dir, "unrelated.txt"), "new unrelated text\n", 0600)
		git("add", "--", "unrelated.txt")
		fixtureValue((planningGit{dir: dir}).input("", identity.environment(), "commit", "-qm", "Unrelated content change"))
		next := strings.TrimSpace(git("rev-parse", "HEAD"))
		out := jobOutcome{Candidate: next}
		// Report evidence is reconstructed independently at each exact revision.
		loc := reviewLocation{Kind: "source", Revision: &next, Reference: "observed.txt", Position: new("1")}
		report := reviewResult{Findings: []reviewFinding{{Location: loc}}}
		out.Reviews = append(out.Reviews, reviewSummary{Pass: "tests", Report: &report, EvidenceSHA256: strings.Repeat("b", 64)})
		closedLoc := loc
		closedLoc.Revision = &old
		closed := roundFindingGroup{ID: "edge", Requirement: "Inspect behavior", Disposition: "deferred", Evidence: "Low impact",
			Triage: &roundTriage{Priority: "P3"}, Entries: []continuationSelection{{"tests", strings.Repeat("a", 64), 0, closedLoc}}}
		a := roundAttempt{reserved: &roundReservation{Groups: []roundFindingGroup{closed}}}
		i := roundInspection{Predecessor: old, Candidate: next, Groups: []roundFindingGroup{closed}}
		current := &i.Groups[0]
		if verifyRoundGroups(out, i.Groups, "Inspect behavior") == nil {
			t.Fatal("stale report digest was accepted")
		}
		current.Entries = []continuationSelection{{"tests", strings.Repeat("b", 64), 0, loc}}
		fixtureOK(verifyRoundGroups(out, i.Groups, "Inspect behavior"))
		fixtureOK(verifyRoundTriage(t.Context(), dir, a, nil, i))
		selection := current.Entries[0]
		if verifyRoundSelections(i.Groups, []continuationSelection{selection}) == nil {
			t.Fatal("unchanged deferred concern was selectable")
		}
		current.Disposition, current.Triage = "blocker", &roundTriage{Priority: "P2"}
		current.RepairPaths = []string{"evidence.txt"}
		if verifyRoundTriage(t.Context(), dir, a, nil, i) == nil {
			t.Fatal("new revision and report digest reopened a closed concern")
		}
		current.ID = "renamed-edge"
		loc.Position = new("restated source position")
		current.Entries[0].Location, report.Findings[0].Location = loc, loc
		out.Reviews[0].Pass, current.Entries[0].Pass = "correctness", "correctness"
		fixtureOK(verifyRoundGroups(out, i.Groups, "Inspect behavior"))
		if err := verifyRoundTriage(t.Context(), dir, a, nil, i); err == nil || !strings.Contains(err.Error(), "original identity") {
			t.Fatalf("relabeling the same exact evidence as a different blocker: %v", err)
		}
		loc.Reference = "unrelated.txt"
		current.Entries[0].Location, report.Findings[0].Location = loc, loc
		fixtureOK(verifyRoundGroups(out, i.Groups, "Inspect behavior"))
		fixtureOK(verifyRoundTriage(t.Context(), dir, a, nil, i)) // A distinct anchor may be a new concern.
		current.ID = closed.ID
		withUnrelatedPath := closed
		withUnrelatedPath.RepairPaths = []string{"unrelated.txt"}
		a.reserved.Groups[0] = withUnrelatedPath
		digest := continuationDigest(withUnrelatedPath)
		entryAt := func(revision, path string) string {
			return fixtureValue(implementationGitOutput(t.Context(), dir, "ls-tree", "-z", revision, "--", path))
		}
		current.Triage.Reopen = &roundReopen{PriorSHA256: digest, Evidence: &roundFixEvidence{
			ID: closed.ID, GroupSHA256: digest, Disposition: "recurred", Path: "unrelated.txt",
			BeforeEntry: entryAt(old, "unrelated.txt"), AfterEntry: entryAt(next, "unrelated.txt"),
			BeforeCode: "old unrelated text", AfterCode: "new unrelated text", Behavior: "An inspected excerpt changed.",
		}}
		fixtureOK(verifyRoundFix(t.Context(), dir, old, next, *current.Triage.Reopen.Evidence))
		if err := verifyRoundTriage(t.Context(), dir, a, nil, i); err == nil || !strings.Contains(err.Error(), "prior evidence path") {
			t.Fatalf("an unrelated changed excerpt reopened a closed concern: %v", err)
		}
		a.reserved.Groups[0] = closed
		digest = continuationDigest(closed)
		entry := entryAt(next, "evidence.txt")
		loc.Reference = "evidence.txt"
		current.Entries[0].Location, report.Findings[0].Location = loc, loc
		current.Triage.Reopen = &roundReopen{PriorSHA256: digest, Evidence: &roundFixEvidence{
			ID: closed.ID, GroupSHA256: digest, Disposition: "new_source", Path: "evidence.txt",
			BeforeEntry: entry, AfterEntry: entry, BeforeCode: "unseen assertion fails", AfterCode: "unseen assertion fails",
			Behavior: "The newly inspected assertion demonstrates the previously deferred failure has material impact.",
		}}
		fixtureOK(verifyRoundGroups(out, i.Groups, "Inspect behavior"))
		fixtureOK(verifyRoundTriage(t.Context(), dir, a, nil, i))
		fixtureOK(verifyRoundSelections(i.Groups, current.Entries))
		current.Triage.Reopen.PriorSHA256 = strings.Repeat("0", 64)
		if verifyRoundTriage(t.Context(), dir, a, nil, i) == nil {
			t.Fatal("stale closed disposition evidence reopened the concern")
		}
		current.Triage.Priority = "P3"
		if verifyRoundGroups(out, i.Groups, "Inspect behavior") == nil {
			t.Fatal("optional P3 was recorded as a blocker")
		}

		write(t, filepath.Join(dir, "observed.txt"), "changed observed behavior\n", 0600)
		git("add", "--", "observed.txt")
		fixtureValue((planningGit{dir: dir}).input("", identity.environment(), "commit", "-qm", "Behavior changes at the closed anchor"))
		changed := strings.TrimSpace(git("rev-parse", "HEAD"))
		loc.Reference, loc.Revision = "observed.txt", &changed
		current.Entries[0].Location, report.Findings[0].Location = loc, loc
		i.Candidate = changed
		current.Triage = &roundTriage{Priority: "P2", Reopen: &roundReopen{PriorSHA256: digest, Evidence: &roundFixEvidence{
			ID: closed.ID, GroupSHA256: digest, Disposition: "recurred", Path: "observed.txt",
			BeforeEntry: entryAt(old, "observed.txt"), AfterEntry: entryAt(changed, "observed.txt"),
			BeforeCode: "observed behavior", AfterCode: "changed observed behavior", Behavior: "The behavior at the closed anchor changed.",
		}}}
		fixtureOK(verifyRoundGroups(out, i.Groups, "Inspect behavior"))
		fixtureOK(verifyRoundTriage(t.Context(), dir, a, nil, i))

		git("rm", "--", "observed.txt")
		fixtureValue((planningGit{dir: dir}).input("", identity.environment(), "commit", "-qm", "Remove the observed behavior"))
		i.Predecessor, i.Candidate = changed, strings.TrimSpace(git("rev-parse", "HEAD"))
		current.Triage.Reopen.Evidence.AfterEntry, current.Triage.Reopen.Evidence.AfterCode = "", ""
		prior := []roundAttempt{{reserved: &roundReservation{
			Groups: []roundFindingGroup{closed}, Decision: continuationDecision{Candidate: old},
		}}}
		a.reserved.Groups = []roundFindingGroup{{ID: "assigned", Triage: &roundTriage{Priority: "P2"}}}
		fixtureOK(verifyRoundGroups(out, i.Groups, "Inspect behavior"))
		fixtureOK(verifyRoundTriage(t.Context(), dir, a, prior, i))
	})

	t.Run("targeted source revision", testTargetedSourceRevision)
	t.Run("privacy payload", testLeadPrivacyPayload)
	t.Run("standalone fallback trace", testLeadFallbackTriageTrace)
}

func testTargetedSourceRevision(t *testing.T) {
	store := t.TempDir()
	git(t, store, "init", "-q", "--template=")
	write(t, filepath.Join(store, "approved.md"), "fixture approval", 0600)
	commitPlanningFixture(t, store, "Approved review", "approved.md")
	baseline := strings.TrimSpace(git(t, store, "rev-parse", "HEAD"))
	write(t, filepath.Join(store, "assertion.txt"), "required assertion", 0600)
	commitPlanningFixture(t, store, "Add assertion", "assertion.txt")
	predecessor := strings.TrimSpace(git(t, store, "rev-parse", "HEAD"))
	git(t, store, "rm", "--", "assertion.txt")
	git(t, store, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "Remove assertion")
	candidate := strings.TrimSpace(git(t, store, "rev-parse", "HEAD"))

	b := jobBinding{Start: predecessor, ReviewBaseline: baseline, Commit: baseline, SpecPath: "approved.md"}
	d := reviewDispatch{reviewIdentity: reviewIdentity{Pass: "tests", Candidate: candidate},
		Protocol: reviewProtocol{Version: managedReviewVersion, Ordinal: 1}}
	report := reviewResult{Pass: d.Pass, Candidate: candidate, Coverage: "complete", Scope: "changed assertions", Gaps: []reviewGap{},
		Findings: []reviewFinding{{
			Location:    reviewLocation{Kind: "source", Revision: &predecessor, Reference: "assertion.txt", Position: new("1")},
			Observation: "An assertion was removed.", Impact: "The approved behavior is no longer tested.", Suggestion: "Restore the assertion.",
		}}}
	verify := func() error {
		req := jobRequest{jobBinding: b, Review: &d}
		_, err := validateReviewResult(t.Context(), fixtureValue(json.Marshal(report)), store, req, []implementationCheck{{Name: "fixture"}})
		return err
	}

	if err := verify(); err != reviewRevision.diagnostic(0) {
		t.Fatalf("legacy continuation accepted a predecessor-only source: %v", err)
	}
	b.ReviewTriage = "{}"
	brief := composeManagedReviewBrief(b, d)
	if !strings.Contains(brief, "targeted follow-up from exact predecessor "+predecessor) ||
		!strings.Contains(brief, "continuation baseline, or exact immediate predecessor OID") {
		t.Fatal("the targeted brief does not permit the exact predecessor source")
	}
	fixtureOK(verify())
	report.Findings[0].Location.Revision = new(predecessor[:12])
	if err := verify(); err != reviewRevision.diagnostic(0) {
		t.Fatalf("abbreviated predecessor accepted: %v", err)
	}
	report.Findings[0].Location.Revision = &candidate
	if err := verify(); err != reviewSource.diagnostic(0) {
		t.Fatalf("missing candidate blob accepted: %v", err)
	}
	report.Findings[0].Location = reviewLocation{Kind: "check", Revision: &predecessor, Reference: "fixture", Position: new("")}
	if err := verify(); err != reviewRevision.diagnostic(0) {
		t.Fatalf("a check receipt must still be at the candidate: %v", err)
	}
}

func testLeadPrivacyPayload(t *testing.T) {
	f := newLeadDeliveryFixture(t, false)
	const privateObservation = "Synthetic optional observation from the verified review"
	const privateReason = "A separate private disposition rationale"
	const publicBlocker = "A required behavior has no assertion"
	status := jobOutcome{Candidate: f.oid["C"], Reviews: []reviewSummary{{
		Pass: "tests", EvidenceSHA256: digestBytes([]byte("fixture review")),
		Report: &reviewResult{Findings: []reviewFinding{
			{Observation: publicBlocker},
			{Observation: privateObservation},
		}},
	}}}
	var p approvedPlan
	p.BaseID, p.CommitID, p.SpecPath = f.oid["B"], f.oid["S"], deliverySpecPath
	p.DraftIntent = &draftIntent{Repository: "fixture.invalid/lead/wranglr"}
	patch := fixtureValue(continuationPatchDigest(t.Context(), f.store, p.BaseID, status.Candidate))
	input := draftPublicationInput{
		Candidate: status.Candidate, Title: "Fixture release", Body: "Implementation summary", Creator: "fixture-lead",
		Outgoing: draftInspection{Candidate: status.Candidate, DiffSHA256: patch,
			ScopeVerified: true, ExposureVerified: true, InspectionDecision: "Verified scope and exposure"},
		Findings: []draftFinding{
			{Pass: "tests", Index: 0, ReportSHA256: status.Reviews[0].EvidenceSHA256, Summary: publicBlocker},
			{Pass: "tests", Index: 1, ReportSHA256: status.Reviews[0].EvidenceSHA256, Summary: privateObservation},
		},
	}
	full := fixtureValue(input.inspectedBody(t.Context(), p, status, f.store))
	// Match the observation itself. The renderer never receives the separate
	// disposition rationale, so checking only the rationale cannot catch this.
	if !strings.Contains(full, privateObservation) || !strings.Contains(full, publicBlocker) || strings.Contains(full, privateReason) {
		t.Fatalf("the initial test payload must distinguish optional observation, rationale and blocker: %q", full)
	}
	onlyBlocker := input
	onlyBlocker.Findings = onlyBlocker.Findings[:1]
	if _, err := onlyBlocker.inspectedBody(t.Context(), p, status, f.store); err == nil || !strings.Contains(err.Error(), "missing an exact open finding") {
		t.Fatalf("the existing renderer should refuse the truncated findings: %v", err)
	}

	binding := managedDraftStopBinding{Original: publicationIntent{
		New: status.Candidate, Outgoing: &input.Outgoing,
		Create: &draftCreation{Title: input.Title, Creator: input.Creator, BodySHA256: digestBytes([]byte(full))},
	}}
	bound, _, bullets, err := bindManagedDraftStopBody(t.Context(), p, status, f.store, managedDraftStopInput{Draft: input}, binding)
	fixtureOK(err)
	if summary := bound.summaryRange(bullets); !strings.Contains(summary, privateObservation) || !strings.Contains(summary, publicBlocker) {
		t.Fatalf("the stop renderer must exercise repetition of the original optional text: %q", summary)
	}

	instructions := contents(t, filepath.Join(leadDraftReferences(), "delivery.md"))
	_, triage, _ := strings.Cut(instructions, "## Lead review triage")
	triage, _, _ = strings.Cut(triage, "## Automatic Lead-directed review repair")
	assertLeadPlanningContract(t, triage, []string{
		"before draft creation, any body update, a stop summary or any public comment",
		"verify that the exact public payload",
		"short private lead chat summary",
		"would disclose any optional note, keep the candidate local",
		"apply this check to repeated content",
	})
	for _, effect := range []struct{ heading, command string }{
		{"## Open the authorized draft", "wranglr job open-managed-draft"},
		{"### Managed Draft Stop Summary", "wranglr job refresh-managed-draft-stop-summary"},
	} {
		_, section, found := strings.Cut(instructions, effect.heading)
		beforeCommand, _, hasCommand := strings.Cut(section, effect.command)
		if !found || !hasCommand || !strings.Contains(beforeCommand, "(#lead-review-triage)") {
			t.Fatalf("the shipped workflow does not invoke the pre-effect privacy check before %s", effect.command)
		}
	}
}

func testLeadFallbackTriageTrace(t *testing.T) {
	instructions := contents(t, filepath.Join(leadDraftReferences(), "delivery.md"))
	_, contract, _ := strings.Cut(instructions, "## Lead review triage")
	contract, _, _ = strings.Cut(contract, "## Automatic Lead-directed review repair")
	assertLeadPlanningContract(t, contract, []string{
		"independent correctness, complexity and test-effectiveness passes",
		"standalone sandboxed review fallback already authorized by the owner",
		"before a route switch, reconcile outstanding effects",
		"carry the exact verified full-review baseline and its coverage",
		"with a verified baseline the first fallback review is targeted even in a fresh isolated reviewer process",
		"before dispatch on either route, record the remaining attempt and active-time allowance from the same cumulative spend",
		"a route switch or fresh session grants no new allowance",
		"require such resolution before another automatic round",
		"stop on nonprogress, a repeated state, reintroduced behavior, exhausted allowance",
		"identify the best verified candidate and why it was retained",
	})

	// Exercise the shared verification, brief and usage rules on fixture
	// revisions. Standalone dispatch itself is owned by the shipped Lead
	// instructions above, not a separate CLI workflow.
	f := newLeadDeliveryFixture(t, false)
	var p approvedPlan
	p.RequiredChecks, p.Limits.ActiveSeconds = []string{"fixture-check"}, new(int64(30))
	baseline := jobOutcome{Candidate: f.oid["C"], Validation: "passed", BoundaryState: "removed",
		Outcome: ownerFindingsOutcome, ValidationCorrections: new(0),
		Consumption: &planningConsumption{new(int64(1)), new(int64(8))}}
	for _, pass := range reviewPasses {
		baseline.Reviews = append(baseline.Reviews, reviewSummary{Pass: pass,
			EvidenceSHA256: digestBytes([]byte(pass + baseline.Candidate)),
			Report:         &reviewResult{Pass: pass, Candidate: baseline.Candidate, Coverage: "complete", Scope: "full applicable scope"}})
	}
	fixtureOK(checkContinuationTerminal(p, baseline, f.oid["C"]))
	if err := checkContinuationTerminal(p, baseline, f.oid["P"]); err == nil {
		t.Fatal("unbound baseline established follow-up coverage")
	}
	baseline.Reviews[0].Report.Gaps = []reviewGap{{Scope: "unchecked behavior", Reason: "unavailable evidence"}}
	if err := checkContinuationTerminal(p, baseline, f.oid["C"]); err == nil {
		t.Fatal("incomplete baseline established follow-up coverage")
	}
	baseline.Reviews[0].Report.Gaps = nil
	baseline.Validation = "blocked"
	if err := checkContinuationTerminal(p, baseline, f.oid["C"]); err == nil {
		t.Fatal("incomplete validation established a fallback baseline")
	}
	baseline.Validation = "passed"

	previous := []roundAttempt{{
		ordinal: 1,
		closed: &roundClosed{Revision: f.oid["P"], Terminal: continuationClosure{
			Consumption: planningConsumption{new(int64(1)), new(int64(20))},
		}},
		inspection: &roundInspection{Decision: roundAdvance, PlanningSeconds: new(int64(2))},
	}}
	origin := verifiedRoundOrigin{p: p, out: baseline}
	next := continuationDecision{Candidate: f.oid["P"], PlanningSeconds: new(int64(0))}
	carried := fixtureValue(roundCarried(origin, previous, next))
	if *carried.ActiveSeconds != 22 || *carried.Corrections != 1 {
		t.Fatalf("spent round and inspection time were reset: %+v", carried)
	}
	b := jobBinding{Start: previous[0].closed.Revision, ReviewBaseline: baseline.Candidate, ReviewTriage: "{}"}
	d := reviewDispatch{reviewIdentity: reviewIdentity{Pass: "tests", Candidate: f.oid["F"]}}
	brief := composeManagedReviewBrief(b, d)
	if !strings.Contains(brief, "against original verified candidate "+baseline.Candidate) ||
		!strings.Contains(brief, "targeted follow-up from exact predecessor "+next.Candidate+" to candidate "+d.Candidate) ||
		strings.Contains(brief, "Review the cumulative change") {
		t.Fatalf("follow-up scope was restarted: %s", brief)
	}
	previous[0].inspection.PlanningSeconds = new(int64(10))
	if _, err := roundCarried(origin, previous, next); err == nil || !strings.Contains(err.Error(), "insufficient remaining active allowance") {
		t.Fatalf("exhaustion did not fence a next assignment: %v", err)
	}
	previous[0].inspection.PlanningSeconds = new(int64(2))
	previous[0].inspection.Decision, previous[0].inspection.Reason = roundStop, "nonprogress"
	if _, err := roundCarried(origin, previous, next); err == nil || !strings.Contains(err.Error(), "single verified advance") {
		t.Fatalf("a stopped attempt granted another assignment: %v", err)
	}
}
