package main

import (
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
		git("add", "--", "evidence.txt", "observed.txt")
		fixtureValue((planningGit{dir: dir}).input("", identity.environment(), "commit", "-qm", "First reviewed candidate"))
		old := strings.TrimSpace(git("rev-parse", "HEAD"))
		fixtureValue((planningGit{dir: dir}).input("", identity.environment(), "commit", "--allow-empty", "-qm", "Metadata-only change"))
		next := strings.TrimSpace(git("rev-parse", "HEAD"))
		out := jobOutcome{Candidate: next}
		// Report evidence is reconstructed independently at each exact revision.
		loc := reviewLocation{Kind: "source", Revision: &next, Reference: "observed.txt", Position: new("1")}
		report := reviewResult{Findings: []reviewFinding{{Location: loc}}}
		out.Reviews = append(out.Reviews, reviewSummary{Pass: "tests", Report: &report, EvidenceSHA256: strings.Repeat("b", 64)})
		closed := roundFindingGroup{ID: "edge", Requirement: "Inspect behavior", Disposition: "deferred", Evidence: "Low impact",
			Triage: &roundTriage{Priority: "P3"}, Entries: []continuationSelection{{"tests", strings.Repeat("a", 64), 0, loc}}}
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
		entry := fixtureValue(implementationGitOutput(t.Context(), dir, "ls-tree", "-z", next, "--", "evidence.txt"))
		loc.Reference = "evidence.txt"
		current.Entries[0].Location, report.Findings[0].Location = loc, loc
		digest := continuationDigest(closed)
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
	})

	t.Run("standalone fallback trace", testLeadFallbackTriageTrace)
}

func testLeadFallbackTriageTrace(t *testing.T) {
	const triageDocs = "plugins/wranglr/skills/wranglr-lead/references/delivery.md"
	instructions := contents(t, triageDocs)
	for _, clause := range []string{
		"independent correctness, complexity and test-effectiveness passes",
		"standalone sandboxed review\nfallback already authorized by the owner",
		"carry the exact\nverified full-review baseline and its coverage",
		"the first fallback review is targeted",
		"cumulative spent attempts and active time",
		"record the remaining attempt and active-time\nallowance",
		"materially resolved an\nassigned blocker",
		"Preserve prior verified candidates",
	} {
		if !strings.Contains(instructions, clause) {
			t.Fatalf("shipped Lead contract lost fallback rule %q", clause)
		}
	}

	// Exercise the expected Lead handoff using fixture objects and a simulated
	// owner decision. No sandbox, model, or external effects are involved.
	f := newLeadDeliveryFixture(t, false)
	var p approvedPlan
	p.RequiredChecks = []string{"fixture-check"}
	o := jobOutcome{Candidate: f.oid["C"], Validation: "passed", BoundaryState: "removed",
		Outcome: ownerFindingsOutcome, ValidationCorrections: new(0)}
	for _, pass := range reviewPasses {
		o.Reviews = append(o.Reviews, reviewSummary{Pass: pass, EvidenceSHA256: digestBytes([]byte(pass + o.Candidate)),
			Report: &reviewResult{Pass: pass, Candidate: o.Candidate, Coverage: "complete", Scope: "full applicable scope"}})
	}
	fixtureOK(checkContinuationTerminal(p, o, o.Candidate))
	baseline := continuationDigest(o)
	o.Reviews[0].Report.Gaps = []reviewGap{{Scope: "unchecked behavior", Reason: "unavailable evidence"}}
	if checkContinuationTerminal(p, o, o.Candidate) == nil {
		t.Fatal("incomplete baseline established follow-up coverage")
	}
	o.Reviews[0].Report.Gaps = nil
	o.Validation = "blocked"
	if checkContinuationTerminal(p, o, o.Candidate) == nil {
		t.Fatal("incomplete validation established a fallback baseline")
	}
	o.Validation = "passed"

	type fallbackState struct {
		baselineRevision string
		coverageDigest   string
		predecessor      string
		candidate        string
		attempts         int
		activeSeconds    int64
	}
	const attemptLimit, activeLimit = 3, 30
	managed := fallbackState{o.Candidate, baseline, f.oid["C"], f.oid["P"], 1, 20}
	ownerAuthorizedExistingFallback := true
	trace := []leadTranscriptEvent{
		{Event: "full-review", Revision: "C"},
		{Event: "spent-managed-attempt", Revision: "P"},
		{Event: "authorized-fallback", Revision: "P"},
		{Event: "targeted-review", Revision: "P"},
		{Event: "stop-retain", Revision: "P"},
	}
	var fallback fallbackState
	for _, step := range trace {
		revision := f.oid[step.Revision]
		switch step.Event {
		case "full-review":
			if revision != managed.baselineRevision || continuationDigest(o) != managed.coverageDigest {
				t.Fatal("trace failed to carry the exact full-review baseline and coverage")
			}
		case "spent-managed-attempt":
			if revision != managed.candidate || managed.attempts != 1 || managed.activeSeconds != 20 {
				t.Fatal("trace must switch after a spent, verified attempt")
			}
		case "authorized-fallback":
			if !ownerAuthorizedExistingFallback {
				t.Fatal("trace attempted to widen the owner grant")
			}
			fallback = managed
		case "targeted-review":
			if fallback != managed || revision != fallback.candidate || fallback.predecessor != o.Candidate ||
				attemptLimit-fallback.attempts != 2 || activeLimit-fallback.activeSeconds != 10 {
				t.Fatal("fallback changed the review baseline, predecessor or prior spend")
			}
			fallback.activeSeconds += 10 // The simulated Lead and reviewer use the remainder.
		case "stop-retain":
			if activeLimit-fallback.activeSeconds != 0 || fallback.attempts != 1 || revision != fallback.candidate ||
				fallback.coverageDigest != baseline {
				t.Fatal("fallback failed to stop at the reconciled limit with the verified candidate")
			}
		}
	}
}
