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

	t.Run("explicit Lead concern decisions", testLeadRoundConcernDecisions)
	t.Run("targeted source revision", testTargetedSourceRevision)
	t.Run("privacy payload", testLeadPrivacyPayload)
	t.Run("standalone fallback trace", testLeadFallbackTriageTrace)
}

func testLeadRoundConcernDecisions(t *testing.T) {
	store := t.TempDir()
	git(t, store, "init", "-q", "--template=")
	const specPath = "approved.md"
	const requirement = "Inspect approved behavior."
	const additionalRequirement = "Every invalid input also needs an explicit diagnostic."
	write(t, filepath.Join(store, specPath), requirement+"\n"+additionalRequirement+"\n", 0600)
	commitPlanningFixture(t, store, "Seal fixture requirement", specPath)
	spec := strings.TrimSpace(git(t, store, "rev-parse", "HEAD"))

	const source = "dispatch.txt"
	const original = "observe: failure is deferred\ncleanup: old cleanup behavior\n"
	const unrelatedEdit = "observe: failure is deferred\ncleanup: new cleanup behavior\n"
	const relevantEdit = "observe: failure blocks every dispatch\ncleanup: new cleanup behavior\n"
	write(t, filepath.Join(store, source), original, 0600)
	commitPlanningFixture(t, store, "Review the original behavior", source)
	base := strings.TrimSpace(git(t, store, "rev-parse", "HEAD"))
	write(t, filepath.Join(store, source), unrelatedEdit, 0600)
	commitPlanningFixture(t, store, "Edit another function", source)
	next := strings.TrimSpace(git(t, store, "rev-parse", "HEAD"))
	write(t, filepath.Join(store, source), relevantEdit, 0600)
	commitPlanningFixture(t, store, "Change the observed behavior", source)
	changed := strings.TrimSpace(git(t, store, "rev-parse", "HEAD"))
	git(t, store, "rm", "--", source)
	git(t, store, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "Remove the dispatch behavior")
	removed := strings.TrimSpace(git(t, store, "rev-parse", "HEAD"))

	verified := func(t *testing.T, predecessor, candidate string, loc reviewLocation) (jobOutcome, continuationSelection) {
		t.Helper()
		req := jobRequest{
			jobBinding: jobBinding{Start: predecessor, ReviewBaseline: base, ReviewTriage: "{}", Commit: spec, SpecPath: specPath},
			Review: &reviewDispatch{reviewIdentity: reviewIdentity{Pass: "correctness", Candidate: candidate},
				Protocol: reviewProtocol{Version: managedReviewVersion, Ordinal: 1}},
		}
		report := reviewResult{Pass: req.Review.Pass, Candidate: candidate, Coverage: "complete", Scope: "fixture behavior", Gaps: []reviewGap{},
			Findings: []reviewFinding{{Location: loc, Observation: "Verified fixture observation", Impact: "Fixture impact", Suggestion: "Consider this evidence"}}}
		raw := fixtureValue(json.Marshal(report))
		review := fixtureValue(validateReviewResult(t.Context(), raw, store, req, nil))
		evidence := digestBytes(raw)
		return jobOutcome{Candidate: candidate, Reviews: []reviewSummary{{Pass: report.Pass, EvidenceSHA256: evidence, Report: &review}}},
			continuationSelection{report.Pass, evidence, 0, loc}
	}
	p := approvedPlan{preparedPlan: preparedPlan{SpecPath: specPath}, CommitID: spec}
	sourceAt := func(revision, position string) reviewLocation {
		return reviewLocation{Kind: "source", Revision: new(revision), Reference: source, Position: new(position)}
	}
	requirementAt := func(position string) reviewLocation {
		return reviewLocation{Kind: "requirement", Revision: new(spec), Reference: specPath, Position: new(position)}
	}
	group := func(id, relation, disposition, reason string, entry continuationSelection) roundFindingGroup {
		g := roundFindingGroup{ID: id, Requirement: requirement, Disposition: disposition, Evidence: reason,
			Entries: []continuationSelection{entry}, Triage: &roundTriage{Priority: "P2", Relation: relation}}
		if g.blocks() {
			g.RepairPaths = []string{source}
		}
		return g
	}
	closedAt := func(t *testing.T, loc reviewLocation) roundFindingGroup {
		_, entry := verified(t, base, base, loc)
		return group("observe", roundConcernNew, "deferred", "The observed effect is confined to fixture diagnostics.", entry)
	}
	inspect := func(t *testing.T, old roundFindingGroup, predecessor string, out jobOutcome, current roundFindingGroup, later ...roundFindingGroup) error {
		t.Helper()
		groups := []roundFindingGroup{current}
		if err := verifyRoundGroups(out, groups, requirement+"\n"+additionalRequirement); err != nil {
			return err
		}
		// An intervening report omitted the closed concern. The active chain
		// still carries its latest recorded disposition.
		prior := []roundAttempt{{reserved: &roundReservation{Groups: []roundFindingGroup{old}}}}
		for _, decision := range later {
			prior = append(prior, roundAttempt{reserved: &roundReservation{Groups: []roundFindingGroup{decision}}})
		}
		attempt := roundAttempt{reserved: &roundReservation{Groups: []roundFindingGroup{{ID: "assigned", Triage: &roundTriage{Priority: "P2", Relation: roundConcernNew}}}}}
		return verifyRoundTriage(t.Context(), store, p, attempt, prior, roundInspection{Predecessor: predecessor, Candidate: out.Candidate, Groups: groups})
	}

	t.Run("initial triage records new concerns", func(t *testing.T) {
		current := closedAt(t, sourceAt(base, "observe"))
		fixtureOK(verifyInitialRoundTriage([]roundFindingGroup{current}))
		current.Triage.Relation = ""
		if verifyInitialRoundTriage([]roundFindingGroup{current}) == nil {
			t.Fatal("initial typed triage omitted its relation")
		}
		current.Triage, current.Disposition = nil, "nonblocking"
		fixtureOK(verifyInitialRoundTriage([]roundFindingGroup{current})) // Recorded untyped reservations still replay.
	})

	t.Run("paraphrased requirement stays deferred", func(t *testing.T) {
		closed := closedAt(t, requirementAt("approved behavior"))
		out, entry := verified(t, base, next, requirementAt("restated approved-behavior locator"))
		current := group(closed.ID, roundConcernSame, "deferred", "The locator was rephrased and the approved requirement is unchanged.", entry)
		fixtureOK(inspect(t, closed, base, out, current))
		if verifyRoundSelections([]roundFindingGroup{current}, current.Entries) == nil {
			t.Fatal("the verified but still-deferred finding became selectable")
		}

		current = group(closed.ID, roundConcernReopened, "blocker", "Rephrased the locator.", entry)
		current.Triage.Reopen = &roundReopen{PriorSHA256: continuationDigest(closed), Entry: entry, Reason: "The locator was restated."}
		if err := inspect(t, closed, base, out, current); err == nil || !strings.Contains(err.Error(), "verbatim excerpt") {
			t.Fatalf("a locator alone supplied reopening evidence: %v", err)
		}
	})

	t.Run("other function changes do not reclassify the concern", func(t *testing.T) {
		closed := closedAt(t, sourceAt(base, "observe"))
		out, entry := verified(t, base, next, sourceAt(next, "cleanup"))
		current := group(closed.ID, roundConcernSame, "deferred", "Cleanup changed; the behavior of observe did not.", entry)
		fixtureOK(inspect(t, closed, base, out, current))
		if verifyRoundSelections([]roundFindingGroup{current}, current.Entries) == nil {
			t.Fatal("a change elsewhere in the file advanced the deferred concern")
		}

		// Git and the current review can verify the unrelated excerpt. It is
		// the Lead's recorded decision that it does not reopen this concern.
		current.Triage.Reopen = &roundReopen{PriorSHA256: continuationDigest(closed), Entry: entry,
			Reason: "Cleanup changed.", Excerpt: "cleanup: new cleanup behavior"}
		if err := inspect(t, closed, base, out, current); err == nil || !strings.Contains(err.Error(), "no reopening evidence") {
			t.Fatalf("source churn overrode the recorded same-concern decision: %v", err)
		}
	})

	t.Run("distinct blocker in the same file", func(t *testing.T) {
		closed := closedAt(t, sourceAt(base, "observe"))
		out, entry := verified(t, base, next, sourceAt(next, "cleanup"))
		current := group("cleanup", roundConcernNew, "blocker", "Cleanup can now skip required teardown independently of observe.", entry)
		fixtureOK(inspect(t, closed, base, out, current))
		fixtureOK(verifyRoundSelections([]roundFindingGroup{current}, current.Entries))
		current.ID = closed.ID
		if err := inspect(t, closed, base, out, current); err == nil || !strings.Contains(err.Error(), "unused identity") {
			t.Fatalf("the new designation reused an existing identity: %v", err)
		}
		current.ID, current.Triage.Relation = "cleanup", ""
		if err := inspect(t, closed, base, out, current); err == nil || !strings.Contains(err.Error(), "explicitly relate") {
			t.Fatalf("the CLI inferred a relation instead of requiring a decision: %v", err)
		}
	})

	t.Run("reopening refers to the latest closed decision", func(t *testing.T) {
		old := closedAt(t, sourceAt(base, "observe"))
		_, priorEntry := verified(t, base, next, sourceAt(next, "observe"))
		latest := group(old.ID, roundConcernSame, "deferred", "The next review verified that only cleanup changed.", priorEntry)
		out, entry := verified(t, next, changed, sourceAt(changed, "observe"))
		current := group(old.ID, roundConcernReopened, "blocker", "The observe failure is now required to block dispatch.", entry)
		current.Triage.Reopen = &roundReopen{PriorSHA256: continuationDigest(old), Entry: entry,
			Reason: "The behavior at observe changed.", Excerpt: "observe: failure blocks every dispatch"}
		if err := inspect(t, old, next, out, current, latest); err == nil || !strings.Contains(err.Error(), "exact prior decision") {
			t.Fatalf("reopening cited a superseded closed decision: %v", err)
		}
		current.Triage.Reopen.PriorSHA256 = continuationDigest(latest)
		fixtureOK(inspect(t, old, next, out, current, latest))
	})

	t.Run("material evidence reopens the original identity", func(t *testing.T) {
		closed := closedAt(t, sourceAt(base, "observe"))
		for _, example := range []struct {
			name, predecessor, candidate string
			location                     reviewLocation
			excerpt                      string
		}{
			{"current source", next, changed, sourceAt(changed, "observe"), "observe: failure blocks every dispatch"},
			{"removed source at exact predecessor", changed, removed, sourceAt(changed, "observe"), "observe: failure blocks every dispatch"},
			{"sealed requirement", base, next, requirementAt("invalid input diagnostics"), additionalRequirement},
		} {
			t.Run(example.name, func(t *testing.T) {
				out, entry := verified(t, example.predecessor, example.candidate, example.location)
				current := group(closed.ID, roundConcernReopened, "blocker", "The evidence now demonstrates a required behavior is absent.", entry)
				current.Triage.Reopen = &roundReopen{PriorSHA256: continuationDigest(closed), Entry: entry,
					Reason: "This evidence changes the assessed impact from an optional diagnostic to a required behavior.", Excerpt: example.excerpt}
				fixtureOK(inspect(t, closed, example.predecessor, out, current))
				fixtureOK(verifyRoundSelections([]roundFindingGroup{current}, current.Entries))
				reopen := current.Triage.Reopen
				for _, trial := range []struct {
					name, message string
					change        func(*roundReopen)
				}{
					{"stale decision", "exact prior decision", func(r *roundReopen) { r.PriorSHA256 = strings.Repeat("0", 64) }},
					{"missing reason", "rationale", func(r *roundReopen) { r.Reason = "" }},
					{"altered receipt", "exact verified entry", func(r *roundReopen) { r.Entry.ReportSHA256 = strings.Repeat("0", 64) }},
					{"unverified quote", "does not match", func(r *roundReopen) { r.Excerpt = "absent from the exact blob" }},
				} {
					copy := *reopen
					trial.change(&copy)
					current.Triage.Reopen = &copy
					if err := inspect(t, closed, example.predecessor, out, current); err == nil || !strings.Contains(err.Error(), trial.message) {
						t.Fatalf("%s was not rejected: %v", trial.name, err)
					}
				}
			})
		}
	})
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
