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
	case "rounds-one", "rounds-final-first":
		fix = "case-1"
	case "rounds-two", "rounds-final-second", "rounds-oscillate":
		fix = "case-2"
	case "rounds-three":
		fix = "case-3"
	case "rounds-nonprogress", "rounds-rejected":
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
	baseline := report.Candidate
	if fault != "rounds-original" {
		baseline = string(fixtureValue(os.ReadFile(filepath.Join(dir, "fixture-expected-baseline"))))
		if !strings.Contains(prompt, "against original verified candidate "+baseline+" on topic") {
			panic("review did not receive the exact cumulative baseline")
		}
	}
	if fault == "rounds-rejected" && report.Pass == "complexity" {
		report.Candidate = strings.Repeat("a", len(report.Candidate))
		return
	}
	defect := ""
	switch fault {
	case "rounds-original", "rounds-nonprogress", "rounds-oscillate", "rounds-unchanged-tree", "rounds-earlier-tree":
		defect = "case-1"
	case "rounds-one":
		defect = "case-2"
	case "rounds-two":
		defect = "case-3"
	case "rounds-three":
		defect = "case-4"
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
		i.NextAssignment = &roundAssignment{"Repair " + next, "Verify each approved application input.",
			"Verify each approved application input. Add the missing assertion for " + next + ".", "The exact requirement is approved."}
	}
	return i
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
	for _, scenario := range []string{"second-round", "first-round", "nonprogress", "oscillation", "exhaustion", "rejected-review", "unchanged-tree", "earlier-tree", "active-limit", "dangling-claim"} {
		t.Run(scenario, func(t *testing.T) {
			testManagedDraftRoundScenario(t, scenario)
		})
	}
}

func testManagedDraftRoundScenario(t *testing.T, scenario string) {
	ctx := t.Context()
	f, original, prior, d, journal, remote := setupContinuationFixtureWithSpec(t, "rounds-original",
		"# Application behavior\n\nVerify each approved application input.\n")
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
	d.Requirement = "Verify each approved application input."
	d.Assignment = "Verify each approved application input. Add the bounded missing assertion."
	groups := fixtureRoundGroups(prior, "case-1")
	d.Rounds = &roundPrepareInput{Ordinal: 1, InitialGroups: groups}
	d.Findings = []continuationSelection{groups[0].Entries[0]}
	if scenario == "dangling-claim" {
		assertDanglingRoundClaim(t, original, d, remote)
		return
	}
	expectedCharge := *prior.Consumption.ActiveSeconds + *d.PlanningSeconds
	var fixed []string
	revisions := make(map[string]string)
	max := 1
	switch scenario {
	case "second-round", "oscillation", "earlier-tree":
		max = 2
	case "exhaustion":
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
		case scenario == "first-round":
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
		sealed := runContinuationFixture(t, p, f, "final", fault, outcome, exit)
		if err := sealed.verifyRoundBinding(ctx, true, remote); err == nil {
			t.Fatal("a durable claim was spent twice")
		}
		if _, err := prepareContinuation(ctx, d, remote); err == nil {
			t.Fatal("a claimed writer was bypassed before closure")
		}
		out := requireJobState(t, f, p.JobID, "status", 0, outcome, "removed")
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
		default:
			fixes = append(fixes, fixtureRoundFix(t, view, id, "fixed", d.Candidate, id+".txt"))
			fixed, revisions[id] = append(fixed, id), out.Candidate
		}
		i := fixtureRoundInspection(t, sealed, a, view, out, decision, reason, next, fixes...)
		if scenario == "active-limit" {
			i.PlanningSeconds = new(*original.Limits.ActiveSeconds - *out.Consumption.ActiveSeconds)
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
			got := fixtureValue(publishContinuation(ctx, pub, remote))
			if got.Outcome != "confirmed" || got.After.Refs.Draft != journal.Effects[1].Disposition.After.Refs.Draft ||
				remote.pushes != 1 || got.After.Refs.Topic != out.Candidate ||
				remote.oldValues[len(remote.oldValues)-1] != prior.Candidate {
				t.Fatalf("wrong final leased push or draft: %+v", got)
			}
			if _, err := publishContinuation(ctx, pub, remote); err == nil || remote.pushes != 1 {
				t.Fatal("final push was replayed")
			}
		case roundStop:
			d.Rounds = &roundPrepareInput{Ordinal: n + 1, Previous: view.Round.Previous}
			d.Candidate = out.Candidate
			probes := remote.probes
			if _, err := prepareContinuation(ctx, d, remote); err == nil || remote.probes != probes {
				t.Fatal("a stopped round reached another reservation or draft probe")
			}
			assertFixtureRoundStop(t, dir, sealed, view, a, remote, i, out)
		}
	}
}

func assertFixtureRoundStop(t *testing.T, dir string, p approvedPlan, view continuationClosure, a roundAttempt,
	remote *fixtureContinuationRemote, i roundInspection, out jobOutcome) {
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
	if i.Reason == "nonprogress" || i.Reason == "recurrence" || i.Reason == "active_limit" {
		exerciseRoundSummary(t, dir, request, remote, bound, i.Reason == "recurrence")
	}
}

func exerciseRoundSummary(t *testing.T, dir string, input managedDraftStopInput, remote *fixtureContinuationRemote,
	binding managedDraftStopBinding, ambiguous bool) {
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
	wantBody := strings.Replace(body, original, managedDraftSummaryRange(creation.New, bullets), 1)
	var reads, patches int
	routeStopSummaryAPI(t, host, func(w http.ResponseWriter, r *http.Request) {
		encode := func(value any) { fixtureOK(json.NewEncoder(w).Encode(value)) }
		switch {
		case r.Method == http.MethodGet && r.URL.Path == apiRepo:
			reads++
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
			if len(fields) != 1 || fields["body"] != wantBody {
				t.Error("summary edited outside the body")
			}
			var pending managedDraftStopRecord
			fixtureOK(readJobJSON(dir, managedDraftStopSummaryFile, &pending))
			if pending.Disposition != nil || pending.Intent.Binding.RoundTip != input.RoundTip {
				t.Error("body patch lacked an exact pending chain intent")
			}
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
	c.Events[last].Inspection.Patches.Cumulative = strings.Repeat("0", 64)
	bad := input
	bad.RoundTip = c.tip()
	fixtureOK(replaceJSON(dir, continuationFile, ".continuation-", c, true))
	write(t, pin, bad.RoundTip, 0600)
	if _, err := refreshManagedDraftStopSummary(ctx, bad); err == nil || !strings.Contains(err.Error(), "patch digests") || reads != 0 || patches != 0 {
		t.Fatalf("altered stop evidence reached the draft: %v", err)
	}
	write(t, filepath.Join(dir, continuationFile), raw, 0600)
	write(t, pin, beforePin, 0600)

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
		if err != nil || result.Outcome != "confirmed" || patches != 1 {
			t.Fatalf("safe summary did not confirm exactly once: %+v, %v", result, err)
		}
		repeat := fixtureValue(refreshManagedDraftStopSummary(ctx, input))
		if repeat.Outcome != "no_op" || patches != 1 {
			t.Fatal("confirmed summary was not a repeat no-op")
		}
	}
	assertAbsent(t, pushLog)
	appendix := approvedDraftLink(creation.Destination, creation.SpecCommit, creation.SpecPath)
	for _, text := range []string{humanPrefix, humanSuffix, appendix, creation.New, managedDraftStopMessage, input.Draft.Findings[0].Summary} {
		if !strings.Contains(body, text) {
			t.Errorf("summary lost published or human evidence %q", text)
		}
	}
	for _, text := range []string{input.Candidate, input.Claim, input.Reason, "No behavioral proof covers", "dispatch-regression.txt"} {
		if strings.Contains(body, text) {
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
