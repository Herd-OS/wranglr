package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

type fixtureRoundEndpoint struct {
	Path        string
	Observation continuationObservation
}

func readFixtureRoundRemote(path string) continuationRemote {
	var endpoint fixtureRoundEndpoint
	fixtureOK(json.Unmarshal(fixtureValue(os.ReadFile(path)), &endpoint))
	return &fixtureContinuationRemote{endpoint: endpoint.Path, observation: endpoint.Observation, created: true}
}

func fixtureRoundWriter(fault, dir string, git func(...string) string) {
	fix := ""
	switch fault {
	case "rounds-private-final", "rounds-local-four-final":
		for _, id := range []string{"case-1", "case-2", "case-3", "case-4"} {
			path := id + ".txt"
			fixtureOK(os.WriteFile(filepath.Join(dir, path), []byte("assert expected behavior for "+id+"\n"), 0600))
			git("add", "--", path)
		}
	case "rounds-one", "rounds-one-with-note", "rounds-final-first", "rounds-partial", "rounds-local-final":
		fix = "case-1"
	case "rounds-two", "rounds-two-with-note", "rounds-final-second", "rounds-oscillate":
		fix = "case-2"
	case "rounds-three", "rounds-final-third":
		fix = "case-3"
	case "rounds-nonprogress", "rounds-rejected", "rounds-local-rejected", "rounds-local-gap", "rounds-local-nonprogress":
		fixtureOK(os.WriteFile(filepath.Join(dir, "fixture-note.txt"), []byte("Record a different tree.\n"), 0600))
		git("add", "--", "fixture-note.txt")
	}
	if fix != "" {
		path := fix + ".txt"
		fixtureOK(os.WriteFile(filepath.Join(dir, path), []byte("assert expected behavior for "+fix+"\n"), 0600))
		git("add", "--", path)
	}
	if fault == "rounds-original" || fault == "rounds-nonprogress" {
		content := "stable assertion one\nstable assertion two\n"
		if fault == "rounds-nonprogress" {
			content += "# unrelated comment\n"
		}
		fixtureOK(os.WriteFile(filepath.Join(dir, "repair-evidence.txt"), []byte(content), 0600))
		git("add", "--", "repair-evidence.txt")
	}
	if fault == "rounds-earlier-tree" {
		git("rm", "--", "case-1.txt")
	} else if fault == "rounds-oscillate" {
		fixtureOK(os.WriteFile(filepath.Join(dir, "dispatch-regression.txt"), []byte("return before case-1 assertion\n"), 0600))
		git("add", "--", "dispatch-regression.txt")
	}
}

func fixtureRoundReport(report *reviewResult, fault, prompt, dir string) {
	if fault == "rounds-readme-original" {
		if report.Pass == "correctness" {
			for i, fix := range readmeFixes {
				report.Findings = append(report.Findings, reviewFinding{
					Location:    reviewLocation{"source", &report.Candidate, "README.md", new(fmt.Sprint(i + 2))},
					Observation: "README says " + fix.before, Impact: fix.impact, Suggestion: fix.requirement})
			}
		}
		return
	}
	baseline := report.Candidate
	if fault == "rounds-private-original" || fault == "rounds-local-four-original" {
		cases := map[string][]int{"complexity": {1}, "correctness": {2}, "tests": {3, 4}}
		if fault == "rounds-local-four-original" {
			cases["tests"] = append(cases["tests"], 5)
		}
		for _, n := range cases[report.Pass] {
			report.Findings = append(report.Findings, reviewFinding{
				Location:    reviewLocation{"source", &report.Candidate, "application.txt", new("1")},
				Observation: fmt.Sprintf("Missing assertion for case-%d", n), Impact: "An input regression can escape.", Suggestion: "Assert the approved input."})
		}
		return
	}
	if fault != "rounds-original" {
		baseline = string(fixtureValue(os.ReadFile(filepath.Join(dir, "fixture-expected-baseline"))))
		if fault == "rounds-readme-final" || fault == "rounds-private-final" || fault == "rounds-local-four-final" || fault == "rounds-local-final" || fault == "rounds-local-rejected" || fault == "rounds-local-gap" || fault == "rounds-local-nonprogress" {
			if !strings.Contains(prompt, "targeted follow-up from exact predecessor "+baseline) {
				panic("local follow-up did not receive the exact predecessor")
			}
		} else if !strings.Contains(prompt, "against original verified candidate "+baseline+" on topic") {
			panic("review did not receive the exact cumulative baseline")
		}
	}
	if fault == "rounds-local-gap" && report.Pass == "complexity" {
		report.Coverage, report.Gaps = "incomplete", []reviewGap{{Scope: "changed behavior", Reason: "fixture gap"}}
		return
	}
	if (fault == "rounds-rejected" || fault == "rounds-local-rejected") && report.Pass == "complexity" {
		report.Candidate = strings.Repeat("a", len(report.Candidate))
		return
	}
	defect := ""
	switch fault {
	case "rounds-original", "rounds-nonprogress", "rounds-partial", "rounds-oscillate", "rounds-unchanged-tree", "rounds-earlier-tree":
		defect = "case-1"
	case "rounds-one", "rounds-one-with-note":
		defect = "case-2"
	case "rounds-two":
		defect = "case-3"
	case "rounds-three":
		defect = "case-4"
	}
	if fault == "rounds-two-with-note" {
		want := report.Pass == "complexity"
		if strings.Contains(prompt, "Private optional note sentinel") != want ||
			!strings.Contains(prompt, "targeted follow-up from exact predecessor") {
			panic("only the relevant follow-up reviewer should receive the preceding optional disposition")
		}
	}
	if (fault == "rounds-one-with-note" || fault == "rounds-two-with-note") && report.Pass == "complexity" {
		report.Findings = []reviewFinding{{
			Location:    reviewLocation{Kind: "source", Revision: &report.Candidate, Reference: "application.txt", Position: new("1")},
			Observation: "Optional simplification", Impact: "A small readability improvement.", Suggestion: "Consider a clearer name.",
		}}
		return
	}
	if defect == "" || report.Pass != "tests" && report.Pass != "correctness" {
		return
	}
	// Duplicate observations use different wording, passes and revisions.
	revision := report.Candidate
	observation := "Missing regression assertion for " + defect
	if report.Pass == "correctness" {
		revision, observation = baseline, defect+" can regress without detection"
	}
	if fault == "rounds-nonprogress" {
		observation = "No behavioral proof covers " + defect
	}
	report.Findings = []reviewFinding{{
		Location:    reviewLocation{Kind: "source", Revision: &revision, Reference: "application.txt", Position: new("1")},
		Observation: observation, Impact: "An input regression could escape checks.", Suggestion: "Assert the missing behavior.",
	}}
}

func fixtureRoundGroups(out jobOutcome, id string) []roundFindingGroup {
	if id == "" {
		return nil
	}
	group := roundFindingGroup{ID: id, Requirement: "Verify each approved application input.",
		Disposition: "actionable", RepairPaths: []string{id + ".txt", "application.txt", "repair-evidence.txt"},
		Evidence: "Both reports refer to the same missing assertion for " + id + " in the application behavior."}
	for _, review := range out.Reviews {
		for idx, f := range review.Report.Findings {
			group.Entries = append(group.Entries, continuationSelection{review.Pass, review.EvidenceSHA256, idx, f.Location})
		}
	}
	return []roundFindingGroup{group}
}

func fixtureRoundInspection(t *testing.T, p approvedPlan, a roundAttempt, view continuationClosure, out jobOutcome,
	decision, reason, next string, fixes ...roundFixEvidence) roundInspection {
	t.Helper()
	i := roundInspection{Ordinal: a.ordinal, Claim: a.claim, Closure: view.Round.Closure,
		Predecessor: p.RepairProof.Start, Candidate: out.Candidate, Patches: view.Round.Patches,
		Scope: view.Round.Patches != nil, Exposure: view.Round.Patches != nil, Checks: view.Round.Patches != nil,
		Decision: decision, Reason: reason, PlanningSeconds: new(int64(1)), Groups: fixtureRoundGroups(out, next), Fixes: fixes}
	if decision == roundAdvance {
		i.Selections = []continuationSelection{i.Groups[0].Entries[0]}
		i.NextAssignment = fixtureRoundAssignment(next)
	}
	return i
}

func fixtureRoundAssignment(defect string) *roundAssignment {
	return &roundAssignment{"Repair " + defect, "Verify each approved application input.",
		"Verify each approved application input. Add the missing assertion for " + defect + ".", "The exact requirement is approved.", ""}
}

func fixtureRoundFix(t *testing.T, view continuationClosure, id, status, from, path string) roundFixEvidence {
	t.Helper()
	ctx, store := t.Context(), view.Round.Store
	before := fixtureValue(implementationGitOutput(ctx, store, "ls-tree", "-z", from, "--", path))
	after := fixtureValue(implementationGitOutput(ctx, store, "ls-tree", "-z", view.Round.Candidate, "--", path))
	code := func(entry string) string {
		if entry == "" {
			return ""
		}
		return fixtureValue(implementationGitOutput(ctx, store, "cat-file", "blob", strings.Fields(entry)[2]))
	}
	return roundFixEvidence{ID: id, Disposition: status, Path: path, BeforeEntry: before, AfterEntry: after,
		GroupSHA256: view.Round.GroupDigests[id], BeforeCode: code(before), AfterCode: code(after),
		Behavior: "Compared the exact tracked assertion for " + id + " and its expected behavior at both revisions."}
}

func TestManagedDraftReviewRepairRounds(t *testing.T) {
	const spec = "# Application behavior\n\nVerify each approved application input.\n"
	for _, scenario := range []string{"validation-repair", "validation-origin-zero", "validation-denied", "validation-omitted", "validation-origin-changed"} {
		t.Run(scenario, func(t *testing.T) {
			grant := grantRepair
			if scenario == "validation-origin-zero" {
				grant = "0"
			}
			testManagedDraftRoundScenario(t, scenario, runContinuationOrigin(t, t, "rounds-original", spec, grant))
		})
	}

	// The remaining scenarios all start from the same reviewed job without a validation grant.
	owner := t
	var origin reviewedOrigin
	var restore func(*testing.T)
	for _, scenario := range []string{"validation-origin-legacy", "second-round", "first-round", "nonprogress", "oscillation", "exhaustion", "rejected-review", "unchanged-tree", "earlier-tree", "active-limit", "optional-only", "deferred-follow-up", "partial-only", "dangling-claim"} {
		t.Run(scenario, func(t *testing.T) {
			requireOwnerFixtureHost(t)
			if restore == nil {
				origin = runContinuationOrigin(t, owner, "rounds-original", spec, "")
				restore = origin.f.seedManagedCases(t, owner)
			} else {
				t.Cleanup(func() { origin.logCollectStderrOnFailure(t) })
			}
			restore(t)
			testManagedDraftRoundScenario(t, scenario, origin)
		})
	}
}

func testManagedDraftRoundScenario(t *testing.T, scenario string, origin reviewedOrigin) {
	ctx := t.Context()
	f, original, prior, d, journal, remote := origin.openDraft(t, "rounds-original")
	var request, wantAllowance validationAllowance
	switch scenario {
	case "validation-repair", "validation-origin-changed", "staged-correction", "staged-correction-stop", "staged-correction-rejected", "staged-correction-exhausted", "staged-correction-findings":
		request, wantAllowance = grantRepair, grantRepair
	case "validation-origin-legacy", "validation-origin-zero":
		request, wantAllowance = grantRepair, "0"
	case "validation-denied":
		request, wantAllowance = "0", "0"
	}
	dir := original.directory()
	if !original.hasDraftRounds() || original.draftDecisionEvidence().RoundPolicy == nil {
		t.Fatal("original owner decision did not bind the automatic policy")
	}
	legacy := original
	legacy.Approval.DraftReviewSHA256 = draftReviewHash(legacy.draftReviewDigest(legacy.Approval.Binding))
	if err := legacy.verifyRoundGrant(dir); err == nil {
		t.Fatal("older draft seal gained extra attempts")
	}
	remotePath := filepath.Join(t.TempDir(), "draft.json")
	fixtureOK(saveJSON(filepath.Dir(remotePath), filepath.Base(remotePath), fixtureRoundEndpoint{remote.endpoint, remote.observation}))
	t.Setenv("WRANGLR_TEST_ROUND_REMOTE", remotePath)
	d.AutomaticReviewRepair = true
	d.ValidationRepairs = request
	d.Requirement = "Verify each approved application input."
	d.Assignment = "Verify each approved application input. Add the bounded missing assertion."
	groups := fixtureRoundGroups(prior, "case-1")
	groups[0].Disposition, groups[0].Triage = "blocker", &roundTriage{Priority: "P2", Relation: roundConcernNew}
	d.Rounds = &roundPrepareInput{Ordinal: 1, InitialGroups: groups}
	d.Findings = []continuationSelection{groups[0].Entries[0]}
	legacyGroup := groups[0]
	legacyGroup.Disposition, legacyGroup.Triage = "actionable", nil
	legacyRequest := d
	legacyRequest.Rounds = &roundPrepareInput{Ordinal: 1, InitialGroups: []roundFindingGroup{legacyGroup}}
	probes := remote.probes
	if _, err := prepareContinuation(ctx, legacyRequest, remote); err == nil ||
		!strings.Contains(err.Error(), "fresh automatic reservation requires typed Lead triage") || remote.probes != probes {
		t.Fatalf("fresh untyped reservation advanced or reached publication: %v (probes %d, want %d)", err, remote.probes, probes)
	}
	if scenario == "dangling-claim" {
		assertDanglingRoundClaim(t, original, d, remote)
		return
	}
	expectedCharge := *prior.Consumption.ActiveSeconds + *d.PlanningSeconds
	if original.Stages != nil {
		_, pass, err := readFinal(ctx, original, false)
		fixtureOK(err)
		expectedCharge += pass.Seconds
	}
	var fixed []string
	revisions := make(map[string]string)
	max := 1
	switch scenario {
	case "second-round", "oscillation", "earlier-tree", "deferred-follow-up":
		max = 2
	case "exhaustion", "staged-third":
		max = 3
	}
	for n := 1; n <= max; n++ {
		p := fixtureValue(prepareContinuation(ctx, d, remote))
		if p.RepairProof.Start != d.Candidate || p.RepairProof.ReviewBaseline != prior.Candidate ||
			*p.RepairProof.Carried.ActiveSeconds != expectedCharge || *p.RepairProof.Carried.Corrections != *prior.Consumption.Corrections {
			t.Fatal("writer start, cumulative review baseline or carried usage changed")
		}
		if _, err := prepareContinuation(ctx, d, remote); err == nil {
			t.Fatal("a reserved writer was replaced")
		}
		write(t, filepath.Join(p.directory(), "fixture-expected-baseline"), prior.Candidate, 0600)
		fault := []string{"", "rounds-one", "rounds-two", "rounds-three"}[n]
		decision, reason, next := roundAdvance, "", fmt.Sprintf("case-%d", n+1)
		switch {
		case scenario == "staged-third" && n == 3:
			fault, decision, next = "rounds-final-third", roundAccept, ""
		case scenario == "first-round" || scenario == "validation-repair" || strings.HasPrefix(scenario, "staged-correction"):
			fault, decision, next = "rounds-final-first", roundAccept, ""
		case scenario == "second-round" && n == 2:
			fault, decision, next = "rounds-final-second", roundAccept, ""
		case scenario == "nonprogress":
			fault, decision, reason, next = "rounds-nonprogress", roundStop, "nonprogress", "case-1"
		case scenario == "unchanged-tree":
			fault, decision, reason, next = "rounds-unchanged-tree", roundStop, "unchanged_tree", "case-1"
		case scenario == "earlier-tree" && n == 2:
			fault, decision, reason, next = "rounds-earlier-tree", roundStop, "earlier_tree", "case-1"
		case scenario == "oscillation" && n == 2:
			fault, decision, reason, next = "rounds-oscillate", roundStop, "recurrence", "case-1"
		case scenario == "deferred-follow-up" && n == 1:
			fault = "rounds-one-with-note"
		case scenario == "deferred-follow-up" && n == 2:
			fault, decision, reason, next = "rounds-two-with-note", roundStop, "finding_free_gate", "optional"
		case scenario == "partial-only":
			fault, decision, reason, next = "rounds-partial", roundStop, "nonprogress", "case-1"
		case scenario == "optional-only":
			decision, reason = roundStop, "finding_free_gate"
		case scenario == "active-limit":
			decision, reason = roundStop, "active_limit"
		case scenario == "exhaustion" && n == 3:
			decision, reason = roundStop, "attempt_limit"
		case scenario == "rejected-review":
			fault, decision, reason, next = "rounds-rejected", roundStop, "ineligible_terminal", ""
		}
		outcome, exit := ownerFindingsOutcome, 0
		if decision == roundAccept {
			outcome = "reviews_complete_no_findings"
		} else if fault == "rounds-rejected" {
			outcome, exit = "blocked", 1
		}
		candidate := "final"
		if strings.HasPrefix(scenario, "staged-correction") {
			candidate = "intermediate"
		}
		if scenario == "validation-repair" {
			candidate = "intermediate"
			write(t, filepath.Join(p.directory(), "fixture-expected-assignment"), d.Assignment, 0600)
		}
		if strings.HasPrefix(scenario, "validation-") {
			if p.Limits.ValidationRepairs != wantAllowance {
				t.Fatal("automatic preparation did not bind the effective validation allowance")
			}
			candidate = "intermediate"
			if wantAllowance != grantRepair {
				outcome, exit = "validation_failed", 1
			}
			if scenario == "validation-origin-changed" {
				var proposal reviewProposal
				planSuccess(t, nil, &proposal, "review", p.JobID)
				approval := planningApproval{Binding: proposal.Binding, Decision: p.RepairProof.Decision, Consumption: p.RepairProof.Carried}
				var sealed approvedPlan
				planSuccess(t, approval, &sealed, "seal", p.JobID)
				write(t, filepath.Join(p.directory(), "fixture-candidate"), candidate, 0600)
				write(t, filepath.Join(p.directory(), "fixture-review-fault"), "rounds-final-first", 0600)
				write(t, filepath.Join(p.directory(), "fixture-expected-start"), sealed.RepairProof.Start, 0600)
				assertChangedContinuationOriginRefused(t, f, sealed, filepath.Join(prior.Reviews[1].Evidence, "result.json"))
				return
			}
		}
		sealed := runContinuationFixture(t, p, f, candidate, fault, outcome, exit)
		if err := sealed.verifyRoundBinding(ctx, true, remote); err == nil {
			t.Fatal("a durable claim was spent twice")
		}
		if _, err := prepareContinuation(ctx, d, remote); err == nil {
			t.Fatal("a claimed writer was bypassed before closure")
		}
		out := requireJobState(t, f, p.JobID, "status", 0, outcome, "removed")
		if strings.HasPrefix(scenario, "validation-") && wantAllowance != grantRepair {
			assertDeniedContinuationValidationRepair(t, sealed, out, wantAllowance)
			journal, attempts, err := readContinuationRounds(dir)
			fixtureOK(err)
			if len(attempts) != 1 || attempts[0].claim != handoffDigest(sealed) || !attempts[0].binds(sealed, journal.Origin) {
				t.Fatal("narrowed allowance did not bind to the exact automatic reservation")
			}
			return
		}
		if scenario == "validation-repair" {
			assertContinuationRepair(t, sealed, out, prior)
		}
		if scenario == "second-round" && n == 1 {
			path := filepath.Join(out.EvidenceDir, "implementation-1", "collect", "candidate.bundle")
			originalBytes := contents(t, path)
			write(t, path, originalBytes+"altered transfer", 0600)
			if _, err := closeContinuation(ctx, p.JobID); err == nil {
				t.Fatal("changed candidate bundle was admitted as a private seed")
			}
			assertAbsent(t, filepath.Join(p.directory(), roundStoreName))
			write(t, path, originalBytes, 0600)
		}
		view := fixtureValue(closeContinuation(ctx, p.JobID))
		_, attempts, err := readContinuationRounds(dir)
		fixtureOK(err)
		a := attempts[n-1]
		if len(attempts) != n || a.claim != handoffDigest(sealed) {
			t.Fatal("exact dispatch claim was not persisted")
		}
		if original.Stages != nil {
			assertAbsent(t, filepath.Dir(sealed.finalDir(false)))
			assertCommands(t, sealed.directory(), out.Candidate, d.Candidate, sealed.Stages.Focused)
		}
		if decision != roundAccept {
			for _, options := range [][]string{nil, {"--for-draft"}} {
				if _, _, code := runCollectCLI(t, f, append([]string{p.JobID}, options...)...); code == 0 {
					t.Fatal("private finding-bearing candidate was collectable")
				}
			}
		}
		var fixes []roundFixEvidence
		for _, id := range fixed {
			status := "holds"
			if fault == "rounds-oscillate" || fault == "rounds-earlier-tree" {
				status = "recurred"
			}
			path := id + ".txt"
			if fault == "rounds-oscillate" {
				path = "dispatch-regression.txt"
			}
			fixes = append(fixes, fixtureRoundFix(t, view, id, status, revisions[id], path))
			revisions[id] = out.Candidate
		}
		id := fmt.Sprintf("case-%d", n)
		switch {
		case fault == "rounds-rejected":
			trace := contents(t, filepath.Join(p.directory(), "compose-owner", "docker-trace"))
			if strings.Count(trace, "review fixture complexity ") != 1 {
				t.Fatal("rejected report started another reviewer")
			}
		case fault == "rounds-nonprogress" || fault == "rounds-unchanged-tree" || fault == "rounds-earlier-tree":
			fixes = append(fixes, fixtureRoundFix(t, view, id, "unresolved", d.Candidate, "application.txt"))
		case fault == "rounds-partial":
			fixes = append(fixes, fixtureRoundFix(t, view, id, "partial", d.Candidate, id+".txt"))
		default:
			fixes = append(fixes, fixtureRoundFix(t, view, id, "fixed", d.Candidate, id+".txt"))
			fixed, revisions[id] = append(fixed, id), out.Candidate
		}
		i := fixtureRoundInspection(t, sealed, a, view, out, decision, reason, next, fixes...)
		if len(i.Groups) > 0 {
			relation := roundConcernNew
			for _, previous := range attempts {
				if slices.ContainsFunc(previous.reserved.Groups, func(group roundFindingGroup) bool {
					return group.ID == i.Groups[0].ID
				}) {
					relation = roundConcernSame
				}
			}
			i.Groups[0].Disposition, i.Groups[0].Triage = "blocker", &roundTriage{Priority: "P2", Relation: relation}
		}
		if scenario == "deferred-follow-up" && n == 1 {
			blocker := &i.Groups[0]
			optional := roundFindingGroup{ID: "optional", Requirement: blocker.Requirement, Disposition: "deferred",
				Triage: &roundTriage{Priority: "P3", Relation: roundConcernNew}, Evidence: "Private optional note sentinel"}
			for _, entry := range blocker.Entries {
				if entry.Pass == "complexity" {
					optional.Entries = append(optional.Entries, entry)
				}
			}
			blocker.Entries = slices.DeleteFunc(blocker.Entries, func(entry continuationSelection) bool { return entry.Pass == "complexity" })
			i.Selections = []continuationSelection{blocker.Entries[0]}
			i.Groups = append(i.Groups, optional)
		}
		if reason == "finding_free_gate" {
			i.Groups[0].Disposition = "deferred"
			i.Groups[0].Triage.Priority = "P3"
			i.Groups[0].Evidence = "Private optional note sentinel"
			if p.RepairProof.ReviewTriage == "" || verifyRoundSelections(i.Groups, []continuationSelection{i.Groups[0].Entries[0]}) == nil {
				t.Fatal("typed review context missing or optional note could select a repair")
			}
		}
		if scenario == "active-limit" {
			i.PlanningSeconds = new(*original.Limits.ActiveSeconds - *out.Consumption.ActiveSeconds)
		}
		advance := i
		if decision == roundStop && len(i.Groups) != 0 && reason != "finding_free_gate" {
			advance.Decision, advance.Reason = roundAdvance, ""
			entry := slices.IndexFunc(i.Groups[0].Entries, func(f continuationSelection) bool {
				return f.Location.Revision != nil && *f.Location.Revision == out.Candidate
			})
			if entry < 0 {
				t.Fatal("stopped candidate lacks its current-revision finding")
			}
			advance.Selections = []continuationSelection{i.Groups[0].Entries[entry]}
			advance.NextAssignment = fixtureRoundAssignment(next)
			fixtureOK(verifyRoundSelections(i.Groups, advance.Selections))
			fixtureOK(verifyNextRoundAssignment(ctx, sealed, out, advance))
		}
		if scenario == "nonprogress" || scenario == "partial-only" {
			ledger := filepath.Join(dir, continuationFile)
			before, probes := contents(t, ledger), remote.probes
			if _, err := closeContinuationWithInspection(ctx, p.JobID, &advance); err == nil ||
				err.Error() != "recorded inspection decision does not match verified evidence: stop nonprogress" {
				t.Fatalf("advance with the exact current finding did not hit the nonprogress gate: %v", err)
			}
			if contents(t, ledger) != before || remote.probes != probes {
				t.Fatal("rejected advance changed the ledger or probed the draft")
			}
		}
		if scenario == "nonprogress" {
			falseProof := fixtureRoundFix(t, view, id, "fixed", d.Candidate, "repair-evidence.txt")
			falseProof.BeforeCode, falseProof.AfterCode = "stable assertion one", "stable assertion two"
			stale := i
			stale.Fixes = []roundFixEvidence{falseProof}
			if _, err := closeContinuationWithInspection(ctx, p.JobID, &stale); err == nil ||
				!strings.Contains(err.Error(), "code evidence changed") {
				t.Fatalf("two unchanged excerpts in a changed file counted as improvement: %v", err)
			}
		}
		for _, corrupt := range []func(*roundInspection){
			func(x *roundInspection) { x.Closure = strings.Repeat("0", 64) },
			func(x *roundInspection) { x.Candidate = prior.Candidate },
			func(x *roundInspection) { x.Reason = "reported_no_progress" },
			func(x *roundInspection) {
				if x.Patches != nil {
					copy := *x.Patches
					copy.Cumulative = strings.Repeat("0", 64)
					x.Patches = &copy
				} else {
					x.Scope = true
				}
			},
		} {
			stale := i
			corrupt(&stale)
			if _, err := closeContinuationWithInspection(ctx, p.JobID, &stale); err == nil {
				t.Fatal("stale or unsubstantiated inspection was admitted")
			}
		}
		view = fixtureValue(closeContinuationWithInspection(ctx, p.JobID, &i))
		if got := fixtureValue(closeContinuationWithInspection(ctx, p.JobID, &i)); !reflect.DeepEqual(got, view) {
			t.Fatal("closure was not byte-bound and idempotent")
		}
		switch decision {
		case roundAdvance:
			path := filepath.Join(view.Round.Store, roundReceiptName)
			receipt := contents(t, path)
			write(t, path, strings.Replace(receipt, a.claim, strings.Repeat("0", 64), 1), 0600)
			d.Rounds = &roundPrepareInput{Ordinal: n + 1, Previous: view.Round.Previous}
			d.Candidate, d.Findings, d.PlanningSeconds = out.Candidate, i.Selections, new(int64(0))
			d.Decision, d.Requirement, d.Assignment, d.ScopeReason = i.NextAssignment.Decision, i.NextAssignment.Requirement,
				i.NextAssignment.Assignment, i.NextAssignment.ScopeReason
			expectedCharge = *out.Consumption.ActiveSeconds + *i.PlanningSeconds
			if _, err := prepareContinuation(ctx, d, remote); err == nil {
				t.Fatal("altered private seed authorized another round")
			}
			write(t, path, receipt, 0600)
			stale := d
			stale.Findings = slices.Clone(d.Findings)
			stale.Findings[0].ReportSHA256 = strings.Repeat("0", 64)
			if _, err := prepareContinuation(ctx, stale, remote); err == nil {
				t.Fatal("stale previous-review binding authorized another round")
			}
			if scenario == "second-round" {
				publication := filepath.Join(dir, publicationFile)
				originalJournal := contents(t, publication)
				conflicting := journal
				conflicting.Effects = append(slices.Clone(journal.Effects), publicationEffect{Intent: journal.Effects[0].Intent})
				fixtureOK(replaceJSON(dir, publicationFile, ".publication-", conflicting, true))
				probes := remote.probes
				if _, err := prepareContinuation(ctx, d, remote); err == nil || remote.probes != probes {
					t.Fatal("conflicting publication intent reached a next-round probe")
				}
				write(t, publication, originalJournal, 0600)
			}
			// The next invocation recreates the prepared handoff from durable evidence.
		case roundAccept:
			if _, diag, code := runCollectCLI(t, f, p.JobID); code != 0 {
				t.Fatalf("final ordinary collection: %s", diag)
			}
			pub := continuationInspection{OriginalJob: original.JobID, NewJob: p.JobID, Old: prior.Candidate, New: out.Candidate,
				RoundTip: view.Round.Previous, ScopeVerified: true, ExposureVerified: true, ChecksPreserved: true,
				RepairDiffSHA256: view.Round.Patches.Predecessor, OutgoingDiffSHA256: view.Round.Patches.Outgoing}
			if strings.HasPrefix(scenario, "staged-correction") {
				findings := scenario == "staged-correction-findings"
				if findings {
					write(t, filepath.Join(p.directory(), "fixture-corrected-review"), "owner-findings", 0600)
				}
				rejected := scenario == "staged-correction-rejected"
				if rejected {
					write(t, filepath.Join(p.directory(), "fixture-corrected-review"), "report-candidate", 0600)
				}
				if _, err := publishContinuation(ctx, pub, remote); err == nil || !rejected && !findings && !strings.Contains(err.Error(), "fresh collection") || remote.pushes != 0 {
					t.Fatalf("expected corrected selection, got %v", err)
				}
				if rejected {
					out = requireJobState(t, f, p.JobID, "status", 0, "blocked", "removed")
				} else if findings {
					out = requireJobState(t, f, p.JobID, "status", 0, ownerFindingsOutcome, "removed")
				} else {
					out = requireJobState(t, f, p.JobID, "status", 0, "reviews_complete_no_findings", "removed")
				}
				if out.Candidate == pub.New || !out.ValidationRepairAttempted {
					t.Fatal("missing round correction")
				}
				if _, err := collectJob(ctx, p.JobID, collectOptions{}); err == nil {
					t.Fatal("old inspection accepted corrected head")
				}
				view = fixtureValue(closeContinuation(ctx, p.JobID))
				if _, err := closeContinuationWithInspection(ctx, p.JobID, &i); err == nil {
					t.Fatal("stale inspection")
				}
				if rejected {
					stop := fixtureRoundInspection(t, sealed, a, view, out, roundStop, "ineligible_terminal", "")
					view = fixtureValue(closeContinuationWithInspection(ctx, p.JobID, &stop))
					assertFixtureRoundStop(t, dir, sealed, view, a, remote, stop, out, continuationDigest(stop))
					assertAbsent(t, filepath.Dir(fixtureValue(selectedPlan(sealed)).finalDir(false)))
					return
				}
				fix := fixtureRoundFix(t, view, "case-1", "fixed", d.Candidate, "case-1.txt")
				corrected := fixtureRoundInspection(t, sealed, a, view, out, roundAccept, "", "", fix)
				if scenario == "staged-correction-exhausted" {
					corrected.PlanningSeconds = new(*out.RemainingSeconds)
				}
				if findings {
					corrected.Groups = fixtureRoundGroups(out, "case-2")
					corrected.Groups[0].Disposition = "blocker"
					corrected.Groups[0].Triage = &roundTriage{Priority: "P2", Relation: roundConcernNew}
					if _, err := closeContinuationWithInspection(ctx, p.JobID, &corrected); err == nil {
						t.Fatal("accepted finding-bearing correction")
					}
					corrected.Decision, corrected.Reason = roundStop, "finding_free_gate"
					view = fixtureValue(closeContinuationWithInspection(ctx, p.JobID, &corrected))
					if _, err := collectJob(ctx, p.JobID, collectOptions{}); err == nil || remote.pushes != 0 {
						t.Fatal("delivered stopped correction")
					}
					if _, _, _, err := verifyRoundEffect(ctx, dir, original, prior.Candidate, view.Round.Previous, p.JobID, roundStop); err != nil {
						t.Fatal(err)
					}
					assertAbsent(t, filepath.Dir(fixtureValue(selectedPlan(sealed)).finalDir(false)))
					return
				}
				if scenario == "staged-correction-stop" {
					corrected.Decision, corrected.Reason, corrected.Scope = roundStop, "inspection_gate", false
					corrected.GateEvidence = []roundGateEvidence{{Gate: "scope", Path: fix.Path, Before: fix.BeforeEntry, After: fix.AfterEntry, Evidence: "Assertion exceeds approved scope."}}
					view = fixtureValue(closeContinuationWithInspection(ctx, p.JobID, &corrected))
					assertFixtureRoundStop(t, dir, sealed, view, a, remote, corrected, out, continuationDigest(corrected))
					assertAbsent(t, filepath.Dir(fixtureValue(selectedPlan(sealed)).finalDir(false)))
					return
				}
				view = fixtureValue(closeContinuationWithInspection(ctx, p.JobID, &corrected))
				successor := fixtureValue(selectedPlan(sealed))
				assertCommands(t, sealed.finalDir(false), pub.New, "", sealed.Stages.Final)
				assertCommands(t, successor.executionDir(), out.Candidate, d.Candidate, sealed.Stages.Focused)
				for _, path := range []string{filepath.Join(successor.executionDir(), correctedInspectionFile), filepath.Join(p.directory(), correctedInspectionPin), filepath.Join(p.directory(), correctedClosurePin)} {
					saved := contents(t, path)
					fixtureOK(os.Remove(path))
					if _, err := closeContinuationWithInspection(ctx, p.JobID, &corrected); err == nil {
						t.Fatal("replaced missing correction evidence", path)
					}
					write(t, path, saved, 0600)
				}
				fixtureValue(collectJob(ctx, p.JobID, collectOptions{}))
				pub.New, pub.RepairDiffSHA256, pub.OutgoingDiffSHA256 = out.Candidate, view.Round.Patches.Predecessor, view.Round.Patches.Outgoing
				if scenario == "staged-correction-exhausted" {
					if _, err := publishContinuation(ctx, pub, remote); err == nil || !strings.Contains(err.Error(), "no remaining final validation time") || remote.pushes != 0 || finalStarted(successor.executionDir(), false) {
						t.Fatalf("exhausted correction: %v", err)
					}
					return
				}
			}
			if sealed.Stages != nil {
				selected := fixtureValue(selectedPlan(sealed))
				remote.beforePush = assertFinalPush(t, selected, out.Candidate)
				path := filepath.Join(selected.executionDir(), roundStoreName, roundReceiptName)
				saved := contents(t, path)
				remote.afterObserve = func() { remote.afterObserve = nil; fixtureOK(os.Remove(path)) }
				if _, err := publishContinuation(ctx, pub, remote); err == nil || remote.afterObserve != nil || remote.pushes != 0 {
					t.Fatalf("missing terminal seed: %v", err)
				}
				write(t, path, saved, 0600)
			}
			got := fixtureValue(publishContinuation(ctx, pub, remote))
			if scenario == "staged-correction" {
				assertCorrectedBudget(t, sealed, 1)
			}
			if got.Outcome != "confirmed" || got.After.Refs.Draft != journal.Effects[1].Disposition.After.Refs.Draft ||
				remote.pushes != 1 || got.After.Refs.Topic != out.Candidate ||
				remote.oldValues[len(remote.oldValues)-1] != prior.Candidate {
				t.Fatalf("wrong final leased push or draft: %+v", got)
			}
			if _, err := publishContinuation(ctx, pub, remote); err == nil || remote.pushes != 1 {
				t.Fatal("final push was replayed")
			}
		case roundStop:
			chain, history, err := readContinuationRounds(dir)
			fixtureOK(err)
			tip := history[len(history)-1]
			if chain.tip() != view.Round.Previous || chain.Origin.Published != prior.Candidate ||
				tip.prepared == nil || tip.prepared.Job != p.JobID || tip.inspection == nil || !reflect.DeepEqual(*tip.inspection, i) {
				t.Fatal("stop effect fixture must target the exact durable stopped inspection")
			}
			retry := d
			retry.Rounds = &roundPrepareInput{Ordinal: n + 1, Previous: view.Round.Previous}
			retry.Candidate, retry.Findings, retry.PlanningSeconds = out.Candidate, advance.Selections, new(int64(0))
			if assignment := advance.NextAssignment; assignment != nil {
				retry.Decision, retry.Requirement, retry.Assignment, retry.ScopeReason =
					assignment.Decision, assignment.Requirement, assignment.Assignment, assignment.ScopeReason
			}
			wantPrepareError := "automatic rounds require a single verified advance at the chain tip"
			if scenario == "exhaustion" {
				wantPrepareError = "automatic repair requires the next unspent ordinal within the original ceiling"
			}
			ledger, publication := filepath.Join(dir, continuationFile), filepath.Join(dir, publicationFile)
			beforeLedger, beforePublication := contents(t, ledger), contents(t, publication)
			probes, pushes := remote.probes, remote.pushes
			if _, err := prepareContinuation(ctx, retry, remote); err == nil || err.Error() != wantPrepareError {
				t.Fatalf("stopped round prepare error = %v, want %q", err, wantPrepareError)
			}
			pub := continuationInspection{OriginalJob: original.JobID, NewJob: p.JobID, Old: prior.Candidate, New: out.Candidate,
				RoundTip: view.Round.Previous, ScopeVerified: i.Scope, ExposureVerified: i.Exposure, ChecksPreserved: i.Checks}
			if i.Patches != nil {
				pub.RepairDiffSHA256, pub.OutgoingDiffSHA256 = i.Patches.Predecessor, i.Patches.Outgoing
			}
			if _, err := publishContinuation(ctx, pub, remote); err == nil ||
				err.Error() != "draft effect requires the exact inspected terminal chain tip" {
				t.Fatalf("stopped round update did not hit the accepted-tip gate: %v", err)
			}
			if remote.probes != probes || remote.pushes != pushes ||
				contents(t, ledger) != beforeLedger || contents(t, publication) != beforePublication {
				t.Fatal("stopped round changed claims or publication state, or reached the draft")
			}
			assertFixtureRoundStop(t, dir, sealed, view, a, remote, i, out, "")
		}
	}
}

func assertFixtureRoundStop(t *testing.T, dir string, p approvedPlan, view continuationClosure, a roundAttempt,
	remote *fixtureContinuationRemote, i roundInspection, out jobOutcome, wantInspection string) {
	t.Helper()
	ctx := t.Context()
	request := managedDraftStopInput{OriginalJob: p.Repair.OriginalJob, RepairJob: p.JobID,
		Reservation: a.reserved.ID, Claim: a.claim, Candidate: out.Candidate, Reason: i.Reason,
		RoundTip: view.Round.Previous, Draft: remote.originalInput}
	mutated := request
	mutated.RoundTip = strings.Repeat("0", 64)
	if _, _, _, err := verifyRoundStop(ctx, dir, p.directory(), fixtureValue(readSealedJob(dir)), mutated); err == nil {
		t.Fatal("stale chain tip authorized summary")
	}
	original := fixtureValue(readSealedJob(dir))
	bound, _, _, err := verifyRoundStop(ctx, dir, p.directory(), original, request)
	if err != nil || bound.RoundTip != request.RoundTip || remote.pushes != 0 {
		t.Fatalf("safe stop binding failed: %v", err)
	}
	if bound.Inspection != wantInspection {
		t.Errorf("stop inspection binding = %q, want %q", bound.Inspection, wantInspection)
	}
	var wantReason string
	switch i.Reason {
	case "nonprogress", "recurrence":
		wantReason = "Automatic repair stopped because it did not make enough progress."
	case "active_limit":
		wantReason = "Automatic repair stopped because the active-time limit was reached."
	case "attempt_limit":
		wantReason = "Automatic repair stopped because the attempt limit was reached."
	case "finding_free_gate", "inspection_gate":
		wantReason = "Automatic repair stopped because it could not safely continue."
	case "ineligible_terminal":
		wantReason = "Automatic repair stopped because it could not complete."
	default:
		return
	}
	exerciseRoundSummary(t, dir, request, remote, bound, wantInspection, wantReason, i.Reason == "recurrence")
}

func exerciseRoundSummary(t *testing.T, dir string, input managedDraftStopInput, remote *fixtureContinuationRemote,
	binding managedDraftStopBinding, wantInspection, wantReason string, ambiguous bool) {
	t.Helper()
	ctx := t.Context()
	creation := binding.Original
	host, repo, _ := strings.Cut(creation.Destination.Repository, "/")
	apiRepo := "/api/v3/repos/" + repo
	o := remote.observation
	prPath := fmt.Sprintf("%s/pulls/%d", apiRepo, o.Draft.Number)
	pushLog := routeStopSummaryGit(t, creation.Destination, remote.endpoint)
	const humanPrefix = "Maintainer intro.\r\n\r\n"
	const humanSuffix = "\n\nMaintainer follow-up.\n"
	body := humanPrefix + remote.body + humanSuffix
	_, original, bullets, err := verifyManagedDraftStop(ctx, dir, filepath.Join(filepath.Dir(dir), input.RepairJob), input)
	fixtureOK(err)
	wantMessage := wantReason + " The published head is unchanged."
	wantRange := fmt.Sprintf("## Managed Draft Stop Summary\n\n%s\n\nVerification of the current published head %s: required checks passed. The complexity, correctness, and test reviews completed with open findings.\n\n**Open findings at the current published head**\n\n%s",
		wantMessage, creation.New, bullets)
	wantBody := strings.Replace(body, original, wantRange, 1)
	checkPending := func() {
		var pending managedDraftStopRecord
		fixtureOK(readJobJSON(dir, managedDraftStopSummaryFile, &pending))
		if pending.Disposition != nil || pending.Intent.Binding.RoundTip != input.RoundTip || pending.Intent.Binding.Inspection != wantInspection {
			t.Error("summary lacked the exact pending chain and inspection intent")
		}
	}
	var reads, patches int
	var disrupt func()
	routeStopSummaryAPI(t, host, func(w http.ResponseWriter, r *http.Request) {
		encode := func(value any) { fixtureOK(json.NewEncoder(w).Encode(value)) }
		switch {
		case r.Method == http.MethodGet && r.URL.Path == apiRepo:
			reads++
			if disrupt != nil {
				disrupt()
			}
			encode(map[string]any{"id": o.Draft.RepositoryID, "full_name": repo, "default_branch": strings.TrimPrefix(o.DefaultRef, "refs/heads/")})
		case r.Method == http.MethodGet && r.URL.Path == prPath:
			var baseSide, headSide publicationPullSide
			baseSide.Ref, baseSide.SHA = strings.TrimPrefix(o.BaseRef, "refs/heads/"), o.Base
			headSide.Ref, headSide.SHA = strings.TrimPrefix(o.TopicRef, "refs/heads/"), o.Topic
			baseSide.Repo.ID, baseSide.Repo.FullName = o.BaseRepositoryID, repo
			headSide.Repo.ID, headSide.Repo.FullName = o.TopicRepositoryID, repo
			encode(map[string]any{"number": o.Draft.Number, "node_id": o.Draft.NodeID, "html_url": o.Draft.URL,
				"state": o.State, "draft": o.IsDraft, "title": "Maintainer title", "created_at": binding.created,
				"user": map[string]string{"login": creation.Create.Creator}, "body": body, "base": baseSide, "head": headSide})
		case r.Method == http.MethodGet && r.URL.Path == apiRepo+"/contents/"+creation.SpecPath && r.URL.RawQuery == "ref="+creation.SpecCommit:
			spec := fixtureValue(implementationGitOutput(ctx, remote.endpoint, "show", creation.SpecCommit+":"+creation.SpecPath))
			encode(map[string]string{"sha": strings.Fields(creation.SpecEntry)[2], "type": "file", "encoding": "base64", "content": base64.StdEncoding.EncodeToString([]byte(spec))})
		case r.Method == http.MethodPatch && r.URL.Path == prPath:
			patches++
			var fields map[string]string
			fixtureOK(json.NewDecoder(r.Body).Decode(&fields))
			if len(fields) != 1 || fields["body"] != wantBody ||
				strings.Contains(fields["body"], "Private optional note sentinel") {
				t.Error("body PATCH did not match the exact expected bytes")
			}
			checkPending()
			body = fields["body"]
			if ambiguous {
				body += "\nConflicting observation after edit."
			}
			encode(map[string]string{"body": body})
		default:
			t.Errorf("unexpected summary request %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	// A modified but internally rehashed disposition must fail semantic replay,
	// even when it supplies the newly computed tip and all event pins agree.
	c, _, err := readContinuationRounds(dir)
	fixtureOK(err)
	last := len(c.Events) - 1
	raw := contents(t, filepath.Join(dir, continuationFile))
	pin := filepath.Join(dir, fmt.Sprintf("%s%02d", roundEventPrefix, last+1))
	beforePin := contents(t, pin)
	inspection := c.Events[last].Inspection
	wantEvidenceError := "patch digests"
	if inspection.Patches != nil {
		inspection.Patches.Cumulative = strings.Repeat("0", 64)
	} else {
		inspection.Scope = true
		wantEvidenceError = "ineligible stop must bind the exact failed terminal"
	}
	bad := input
	bad.RoundTip = c.tip()
	fixtureOK(replaceJSON(dir, continuationFile, ".continuation-", c, true))
	write(t, pin, bad.RoundTip, 0600)
	if _, err := refreshManagedDraftStopSummary(ctx, bad); err == nil || !strings.Contains(err.Error(), wantEvidenceError) || reads != 0 || patches != 0 {
		t.Fatalf("altered stop evidence reached the draft: %v", err)
	}
	write(t, filepath.Join(dir, continuationFile), raw, 0600)
	write(t, pin, beforePin, 0600)

	if wantInspection != "" {
		child := filepath.Join(filepath.Dir(dir), input.RepairJob)
		path := filepath.Join(selectedExecution(child), correctedInspectionFile)
		saved := contents(t, path)
		disrupt = func() {
			if reads == 1 {
				fixtureOK(os.Remove(path))
			}
		}
		if _, err := refreshManagedDraftStopSummary(ctx, input); err == nil || reads != 1 || patches != 0 {
			t.Fatalf("lost stop before intent: %v", err)
		}
		assertAbsent(t, filepath.Join(dir, managedDraftStopSummaryFile))
		assertAbsent(t, path)
		assertAbsent(t, pushLog)
		write(t, path, saved, 0600)
		disrupt = nil
		if input.Reason == "ineligible_terminal" {
			pin := filepath.Join(child, correctedClosurePin)
			disrupt = func() {
				if reads == 3 {
					fixtureOK(os.Remove(pin))
				}
			}
			if _, err := refreshManagedDraftStopSummary(ctx, input); err == nil || reads != 3 || patches != 0 {
				t.Fatalf("lost closure before PATCH: %v", err)
			}
			assertAbsent(t, pin)
			checkPending()
			assertAbsent(t, pushLog)
			return
		}
	}
	result, err := refreshManagedDraftStopSummary(ctx, input)
	if ambiguous {
		if err == nil || result.Outcome != "unresolved" || patches != 1 {
			t.Fatalf("conflicting post-edit read did not fence the effect: %+v, %v", result, err)
		}
		probes := reads
		if _, err := refreshManagedDraftStopSummary(ctx, input); err == nil || patches != 1 || reads != probes {
			t.Fatal("an uncertain body effect was replayed")
		}
	} else {
		if err != nil || result.Outcome != "confirmed" || result.After.Refs.Topic != creation.New || patches != 1 || body != wantBody {
			t.Fatalf("safe summary did not confirm exactly once: %+v, %v", result, err)
		}
		summaryRecord := filepath.Join(dir, managedDraftStopSummaryFile)
		confirmed := contents(t, summaryRecord)
		repeat := fixtureValue(refreshManagedDraftStopSummary(ctx, input))
		if repeat.Outcome != "no_op" || patches != 1 || body != wantBody || contents(t, summaryRecord) != confirmed ||
			repeat.After.BodySHA256 != digestBytes([]byte(wantBody)) || repeat.After.Refs.Topic != creation.New {
			t.Fatal("repeat changed the confirmed summary bytes, journal, or published head")
		}
	}
	assertAbsent(t, pushLog)
	head := fixtureValue(implementationGitOutput(ctx, remote.endpoint, "rev-parse", "--verify", o.TopicRef))
	if strings.TrimSpace(head) != creation.New {
		t.Fatalf("published topic changed from %s to %s", creation.New, head)
	}
	appendix := approvedDraftLink(creation.Destination, creation.SpecCommit, creation.SpecPath)
	for _, text := range []string{humanPrefix, humanSuffix, appendix, creation.New, wantMessage, input.Draft.Findings[0].Summary} {
		if !strings.Contains(body, text) {
			t.Errorf("summary lost published or human evidence %q", text)
		}
	}
	for _, text := range []string{input.Candidate, input.Claim, input.Reason, "No behavioral proof covers", "dispatch-regression.txt"} {
		if text != "" && strings.Contains(body, text) {
			t.Errorf("summary exposed private round evidence %q", text)
		}
	}
}

func assertDanglingRoundClaim(t *testing.T, original approvedPlan, d continuationDecision, remote *fixtureContinuationRemote) {
	t.Helper()
	ctx := t.Context()
	p := fixtureValue(prepareContinuation(ctx, d, remote))
	var proposal reviewProposal
	planSuccess(t, nil, &proposal, "review", p.JobID)
	approval := planningApproval{Binding: proposal.Binding, Decision: p.RepairProof.Decision, Consumption: p.RepairProof.Carried}
	var sealed approvedPlan
	planSuccess(t, approval, &sealed, "seal", p.JobID)
	fixtureOK(sealed.verifyRoundBinding(ctx, true, remote))
	assertAbsent(t, filepath.Join(p.directory(), jobRecordFile))
	if _, err := closeContinuation(ctx, p.JobID); err == nil {
		t.Fatal("a dangling claim closed without terminal native evidence")
	}
	c, _, err := readContinuationRounds(original.directory())
	fixtureOK(err)
	probes := remote.probes
	if err := sealed.verifyRoundBinding(ctx, true, remote); err == nil {
		t.Fatal("a dangling claim admitted a replacement writer")
	}
	if _, err := prepareContinuation(ctx, d, remote); err == nil {
		t.Fatal("a dangling claim admitted another reservation")
	}
	if _, err := publishContinuation(ctx, continuationInspection{OriginalJob: original.JobID, NewJob: p.JobID,
		Old: d.Candidate, RoundTip: c.tip()}, remote); err == nil || remote.probes != probes || remote.pushes != 0 {
		t.Fatal("a dangling claim reached a draft effect or a remote probe")
	}
}
