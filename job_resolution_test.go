package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const resolutionFixtureConfig = "implementation_review_resolution = true\n" + reviewFixtureConfig

func logResolutionFailures(t *testing.T, a approvedPlan) {
	t.Helper()
	t.Cleanup(func() {
		if t.Failed() {
			files, _ := filepath.Glob(filepath.Join(a.directory(), "execution", "implementation-*", "resolution", "*", "stderr"))
			for _, path := range files {
				data, _ := os.ReadFile(path)
				t.Logf("%s: %s", path, data)
			}
		}
	})
}

func TestResolutionChangedCandidateAfterRepair(t *testing.T) {
	f, brief := sandboxFixture(t, "2", "success", strings.Replace(resolutionFixtureConfig, "final) exit 0", "final|corrected) exit 0", 1))
	brief.RequiredChecks = []string{"inspect value", "literal arguments"}
	a := approveImplementation(t, brief, 60, 2)
	logResolutionFailures(t, a)
	initial := requireJobState(t, f, a.JobID, "run", 0, "repair_pending", "quiescent_retained", "--implement")
	out := requireJobState(t, f, a.JobID, "resume", 0, resolutionDone, "removed")
	s := out.Resolution
	if s == nil || s.State != "resolved" || s.Used != 1 || s.Allowed != 2 || *out.ValidationCorrections != 1 ||
		out.Candidate == s.Baseline || s.Baseline == initial.Candidate || out.Validation != "passed" ||
		s.Assessment.Result != out.Candidate || len(s.Verification) != 3 {
		t.Fatalf("wrong candidate, validation, resolution or independent charges: %+v, %+v", out, s)
	}
	for i, pass := range s.Verification {
		if pass.Pass != reviewPasses[i] || pass.Result.Baseline != s.Baseline || pass.Result.Result != out.Candidate ||
			out.Reviews[i].Report.Candidate != s.Baseline {
			t.Fatalf("original and verification revisions or pass order changed: %+v", pass)
		}
	}
	if s.Verification[2].Route != "replacement" || s.Verification[2].Reason != "saved_context_missing" ||
		s.Verification[0].Route != "original" || len(s.Verification[1].Result.Dispositions) != 0 ||
		len(s.Verification[0].Result.Dispositions) != 2 ||
		s.Verification[0].Result.Dispositions[0].Disposition != "fix_verified" ||
		s.Verification[0].Result.Dispositions[1].Disposition != "disagreement_accepted" {
		t.Fatalf("wrong delta scope or undisclosed replacement: %+v", s.Verification)
	}
	for name, want := range map[string]string{
		"implementation-2/review-checks/check-0001.stdout":            "final\n",
		"implementation-2/resolution/review-checks/check-0001.stdout": "corrected\n",
		"implementation-2/resolution/review-checks/check-0002.stdout": "literal ; $(not a shell)\n",
	} {
		if got := contents(t, filepath.Join(out.EvidenceDir, name)); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
	spent := implementationObservedActive(t, out.EvidenceDir, 1) + implementationObservedActive(t, out.EvidenceDir, 2)
	spent += int64(len(out.Reviews) + len(s.Verification) + 1) // one second in each native receipt, including assessment
	var checked implementationCollection
	fixtureOK(readImplementationJSON(filepath.Join(s.Evidence, "resolution-collect"), "collected.json", &checked))
	spent += (*checked.ElapsedMS + 999) / 1000
	if out.RemainingSeconds == nil || *out.RemainingSeconds != 60-spent ||
		out.Consumption.ActiveSeconds == nil || *out.Consumption.ActiveSeconds != 22+spent || out.ReservedSeconds != 0 {
		t.Fatalf("incorrect active-time accounting: %+v, spent %d", out, spent)
	}
	for _, row := range s.Assessment.Responses {
		reportPath := filepath.Join(out.Reviews[0].Evidence, "result.json")
		if row.ID.ReportSHA256 != digestBytes([]byte(contents(t, reportPath))) {
			t.Fatal("assessment did not retain the identity of the original raw report")
		}
	}
	count := map[string]int{}
	for _, call := range jobCalls(t, f, a.JobID) {
		count[call]++
	}
	if count["native-assess"] != 1 || count["collect"] != 3 {
		t.Fatalf("correction batch or collection was repeated: %v", count)
	}
	assertReviewStatusAndNoReplay(t, f, a.JobID, out)
	before := jobCalls(t, f, a.JobID)
	stream := filepath.Join(s.Evidence, "review-checks", "check-0001.stdout")
	if err := os.Chmod(stream, 0600); err != nil {
		t.Fatal(err)
	}
	write(t, stream, "damaged correction evidence", 0600)
	blocked := requireJobState(t, f, a.JobID, "status", 1, "blocked", "removed")
	if blocked.Resolution.State == "resolved" || !slices.Equal(before, jobCalls(t, f, a.JobID)) {
		t.Fatalf("status accepted the damaged correction manifest or dispatched work: %+v", blocked)
	}
}

func TestResolutionPreservesUncollectedSuccessor(t *testing.T) {
	f, brief := sandboxFixture(t, "2", "success", resolutionFixtureConfig)
	brief.RequiredChecks = []string{}
	a := approveImplementation(t, brief, 60, 1)
	logResolutionFailures(t, a)
	implementationFault(t, f, a, "resolution-lost")
	out := requireJobState(t, f, a.JobID, "run", 1, resolutionBlocked, "quiescent_retained", "--implement")
	if out.Resolution == nil || out.Resolution.Used != 1 || out.Resolution.UnresolvedEffect != "resolution-assess" || out.ReservedSeconds == 0 ||
		out.Candidate != out.Resolution.Baseline || out.Resolution.Claimed != "" ||
		slices.Contains(jobCalls(t, f, a.JobID), "native-verify-complexity") {
		t.Fatalf("unobserved writer effect was treated as a clean resolution: %+v", out)
	}
	boundary := filepath.Join(f.base, "separate boundary", a.JobID)
	checkout := filepath.Join(boundary, "boundary checkout")
	for _, pass := range reviewPasses {
		assertAbsent(t, filepath.Join(boundary, reviewOperation(pass)))
	}
	count := 0
	for _, call := range jobCalls(t, f, a.JobID) {
		if strings.HasPrefix(call, "native-verify-") {
			t.Fatalf("verifier launched after lost assessment: %s", call)
		}
		if call == "collect" {
			count++
		}
	}
	if count != 1 || contents(t, filepath.Join(out.Resolution.Evidence, resolutionPacketFile)) == "" || out.Reviews[0].Report == nil {
		t.Fatal("lost assessment replayed collection or lost baseline evidence")
	}
	head := strings.TrimSpace(fixtureValue((planningGit{dir: checkout}).output("rev-parse", "HEAD")))
	if head == out.Candidate || contents(t, filepath.Join(checkout, "application.txt")) != "corrected\n" {
		t.Fatal("uncollected work did not survive terminal retention")
	}
	status := requireJobState(t, f, a.JobID, "status", 0, resolutionBlocked, "quiescent_retained")
	if !reflect.DeepEqual(status, out) {
		t.Fatalf("status differs after an unreconciled effect: %+v", status)
	}
	assertReviewNoReplay(t, f, a.JobID)
	write(t, filepath.Join(out.Resolution.Evidence, resolutionPacketFile), "damaged", 0600)
	requireJobState(t, f, a.JobID, "status", 1, "blocked", "quiescent_retained")
	stopped, code, diag := runSandboxCLI(t, f, a.JobID, "stop")
	if code != 0 || stopped.BoundaryState != "removed" {
		t.Fatalf("stop failed through damaged result evidence: %+v, %s", stopped, diag)
	}
	if _, err := os.Stat(checkout); !os.IsNotExist(err) {
		t.Fatalf("stopped boundary still exists: %v", err)
	}
	fake := fakeBoundary{base: f.base, req: jobRequest{jobBinding: a.binding()}}
	if _, err := os.Stat(fake.ownership("destroy-fence")); err != nil {
		t.Fatalf("stop did not fence delayed boundary effects: %v", err)
	}
}

func TestResolutionSelection(t *testing.T) {
	for _, c := range []struct {
		config            string
		selected, invalid bool
	}{
		{"version = 1", false, false},
		{"version = 2\nimplementation_review_resolution = false", false, false},
		{"version = 2\nimplementation_review_resolution = true", false, true},
		{"version = 2\nimplementation = true\nimplementation_review_resolution = true", false, true},
		{"version = 2\n" + reviewFixtureConfig, false, false},
		{"version = 2\n" + resolutionFixtureConfig, true, false},
	} {
		config, err := parseCookbookConfig([]byte("boundary = 'fixture'\n" + c.config))
		if (err != nil) != c.invalid || err == nil && config.ImplementationReviewResolution != c.selected {
			t.Fatalf("wrong selection for %q: %+v, %v", c.config, config, err)
		}
	}
}

func TestResolutionAssessmentJoinsAndOutcomes(t *testing.T) {
	base, head := strings.Repeat("a", 40), strings.Repeat("b", 40)
	id := findingID{"complexity", digestBytes([]byte("raw report")), 1}
	id2 := id
	id2.Ordinal++
	packet := resolutionPacket{Baseline: base, Findings: []identifiedFinding{{ID: id}, {ID: id2}}}
	empty, proposed := "", "Approve splitting this cross-cutting change"
	fixed := findingResponse{id, "fixed", "confirmed", "new revision", head, &empty}
	disagreement := findingResponse{id2, "disagreed", "checked", "sealed requirements", base, &empty}
	escalate := findingResponse{id, "escalate", "structural", "cross-cutting design", base, &proposed}
	deferFix := findingResponse{id2, "deferred", "batch stopped", "in-scope fix inspected", base, &empty}
	for _, c := range []struct {
		name, outcome, result string
		rows                  []findingResponse
		want                  bool
	}{
		{"mixed", "assessment_complete", head, []findingResponse{disagreement, fixed}, true},
		{"all-disagree", "assessment_complete", base, []findingResponse{{id, "disagreed", "reason", "evidence", base, &empty}, disagreement}, true},
		{"structural", "lead_blocker", base, []findingResponse{escalate, deferFix}, true},
		{"missing", "assessment_complete", head, []findingResponse{fixed}, false},
		{"duplicate", "assessment_complete", head, []findingResponse{fixed, fixed}, false},
		{"stale-report-id", "assessment_complete", head, []findingResponse{fixed, {findingID{id2.Pass, digestBytes(nil), id2.Ordinal}, "disagreed", "reason", "evidence", base, &empty}}, false},
		{"foreign", "assessment_complete", head, []findingResponse{fixed, {findingID{Pass: "tests", ReportSHA256: id2.ReportSHA256, Ordinal: 2}, "disagreed", "reason", "evidence", base, &empty}}, false},
		{"changed-without-fix", "assessment_complete", head, []findingResponse{{id, "disagreed", "reason", "evidence", base, &empty}, disagreement}, false},
		{"same-head-fixed", "assessment_complete", base, []findingResponse{fixed, disagreement}, false},
		{"stale-evidence", "assessment_complete", head, []findingResponse{{id, "fixed", "reason", "evidence", base, &empty}, disagreement}, false},
		{"mixed-escalation", "lead_blocker", base, []findingResponse{escalate, {id2, "fixed", "reason", "evidence", head, &empty}}, false},
		{"hidden-escalation", "assessment_complete", base, []findingResponse{escalate, disagreement}, false},
		{"changed-escalation", "lead_blocker", head, []findingResponse{escalate, deferFix}, false},
		{"unexplained", "assessment_complete", head, []findingResponse{{id, "fixed", "", "evidence", head, &empty}, disagreement}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := packet.checkAssessment(resolutionAssessment{c.outcome, c.result, c.rows})
			if (err == nil) != c.want {
				t.Fatalf("expected valid=%v, got %v", c.want, err)
			}
		})
	}
}

func TestResolutionVerificationDispositionCoverage(t *testing.T) {
	base, head := strings.Repeat("a", 40), strings.Repeat("b", 40)
	id, id2 := findingID{"correctness", digestBytes(nil), 1}, findingID{"correctness", digestBytes(nil), 2}
	packet := resolutionPacket{Pass: "correctness", Baseline: base, Result: head, Responses: []findingResponse{
		{ID: id, Disposition: "fixed"}, {ID: id2, Disposition: "disagreed"},
	}}
	none, coverage, gap := "", "scope explained", "unable to establish effect on cleanup"
	good := resolutionVerification{Pass: packet.Pass, Baseline: base, Result: head,
		Dispositions: []findingDisposition{{id, "fix_verified", "new behavior checked"}, {id2, "disagreement_accepted", "agrees with spec"}},
		Unaffected:   &coverage, Reverified: &coverage, Uncertain: &none, Gaps: []reviewGap{}, Regressions: []string{}}
	for _, c := range []struct {
		name                 string
		edit                 func(*resolutionVerification)
		wantValid, wantClean bool
	}{
		{"clean", func(*resolutionVerification) {}, true, true},
		{"dispute", func(v *resolutionVerification) { v.Dispositions[1].Disposition = "unresolved" }, true, false},
		{"contradicts-response", func(v *resolutionVerification) { v.Dispositions[0].Disposition = "disagreement_accepted" }, false, false},
		{"duplicate", func(v *resolutionVerification) { v.Dispositions[1] = v.Dispositions[0] }, false, false},
		{"missing", func(v *resolutionVerification) { v.Dispositions = v.Dispositions[:1] }, false, false},
		{"wrong-revision", func(v *resolutionVerification) { v.Result = base }, false, false},
		{"gap", func(v *resolutionVerification) { v.Uncertain, v.Gaps = &gap, []reviewGap{{"cleanup", gap}} }, true, false},
		{"prose-placeholder-without-gap", func(v *resolutionVerification) {
			placeholder := "No material uncertainty within the assigned scope."
			v.Uncertain = &placeholder
		}, false, false},
		{"gap-without-uncertainty-description", func(v *resolutionVerification) {
			v.Gaps = []reviewGap{{"cleanup", gap}}
		}, false, false},
		{"regression", func(v *resolutionVerification) { v.Regressions = []string{"behavior regressed"} }, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := good
			v.Dispositions = slices.Clone(v.Dispositions)
			c.edit(&v)
			clean, err := packet.checkVerification(v)
			if (err == nil) != c.wantValid || clean != c.wantClean {
				t.Fatalf("expected valid=%v clean=%v, got clean=%v, %v", c.wantValid, c.wantClean, clean, err)
			}
		})
	}
}

func TestResolutionEffectAccounting(t *testing.T) {
	hash := digestBytes(nil)
	one, zero := int64(1), int64(0)
	for _, c := range []struct {
		name                     string
		effect                   resolutionEffect
		start, left, reservation int64
		empty, invalid           bool
	}{
		{"unreconciled", resolutionEffect{Seconds: 4}, 4, 4, 4, false, false},
		{"refused", resolutionEffect{Seconds: 4, RefusalSHA256: hash}, 4, 4, 0, false, false},
		{"charged", resolutionEffect{Seconds: 4, Elapsed: &one, EvidenceSHA256: hash}, 4, 3, 0, false, false},
		{"zero-time", resolutionEffect{}, 0, 0, 0, false, true},
		{"unknown-empty-collection", resolutionEffect{}, 4, 4, 0, true, false},
		{"empty-collection", resolutionEffect{Elapsed: &zero, EvidenceSHA256: hash}, 4, 4, 0, true, false},
		{"zero-writer-time", resolutionEffect{Seconds: 4, Elapsed: &zero, EvidenceSHA256: hash}, 4, 0, 0, false, true},
		{"wrong-reservation", resolutionEffect{Seconds: 3}, 4, 0, 0, false, true},
		{"mixed-refusal-and-result", resolutionEffect{Seconds: 4, Elapsed: &one, EvidenceSHA256: hash, RefusalSHA256: hash}, 4, 0, 0, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			remaining := c.start
			if err := checkResolutionEffect(&c.effect, &remaining, c.empty); (err != nil) != c.invalid {
				t.Fatalf("expected invalid=%v, got %v", c.invalid, err)
			}
			if c.invalid {
				return
			}
			a := implementationAttempt{Resolution: &reviewResolution{Assessment: &c.effect}}
			if c.empty {
				a.Resolution.Assessment = nil
				a.Resolution.Collection = &resolutionCollection{resolutionEffect: c.effect}
			}
			left, reserved := resolutionAccount(a, c.start)
			if left != c.left || reserved != c.reservation {
				t.Fatalf("balance = %d, %d; want %d, %d", left, reserved, c.left, c.reservation)
			}
			r := jobExecution{Implementation: &implementationExecution{Attempts: []implementationAttempt{a}},
				Limits: planningLimits{ActiveSeconds: &c.start}, CarriedConsumption: planningConsumption{ActiveSeconds: &zero}}
			want := c.left
			if c.reservation != 0 {
				want = 0
			}
			if available, outstanding := r.implementationBalance(); available != want || outstanding != c.reservation {
				t.Fatalf("dispatch allowance = %d, %d; want %d, %d", available, outstanding, want, c.reservation)
			}
		})
	}
}

func TestResolutionPacketEligibilityAndRawFindingIDs(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func([]reviewSummary)
	}{
		{"stable-identities", func(s []reviewSummary) {
			duplicate := s[1].Report.Findings[0]
			s[0].Report.Findings = []reviewFinding{duplicate}
			s[1].Report.Findings = append(s[1].Report.Findings, duplicate)
		}},
		{"partial", func(s []reviewSummary) { s[0].State = "incomplete" }},
		{"refused", func(s []reviewSummary) { s[0].State, s[0].Report = "not_run", nil }},
		{"gap", func(s []reviewSummary) { s[0].Report.Gaps = []reviewGap{{"scope", "reason"}} }},
		{"missing-context", func(s []reviewSummary) { s[0].saved = nil }},
		{"stale-candidate", func(s []reviewSummary) { s[0].Report.Candidate = strings.Repeat("a", 40) }},
		{"no-findings", func(s []reviewSummary) { s[1].Report.Findings = []reviewFinding{} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, packet := fixtureResolutionBaseline(t)
			tc.edit(w.job.reviewSummaries)
			got, err := w.job.assessmentPacket()
			if tc.name != "stable-identities" {
				if err == nil {
					t.Fatal("ineligible evidence produced an assessment packet")
				}
				return
			}
			want := []findingID{{"complexity", digestBytes([]byte("raw complexity")), 1},
				{"correctness", digestBytes([]byte("raw correctness")), 1}, {"correctness", digestBytes([]byte("raw correctness")), 2}}
			if err != nil || len(got.Findings) != len(want) || got.Baseline != packet.Baseline {
				t.Fatalf("invalid packet: %+v, %v", got, err)
			}
			for i, id := range want {
				if got.Findings[i].ID != id || got.Findings[i].CaptureSHA256 != digestBytes([]byte("capture "+id.Pass)) {
					t.Fatalf("wrong raw report join: %+v, want %v", got.Findings[i], id)
				}
			}
			got.Findings[0].Finding.Observation = strings.Repeat("x", smallFileLimit)
			path := filepath.Join(w.parent, resolutionPacketFile)
			if _, err := writeResolutionPacket(path, got, true); err == nil {
				t.Fatal("oversized packet was staged")
			}
			assertAbsent(t, w.parent)
		})
	}
}

func TestResolutionReadinessRequiresBoundRuntime(t *testing.T) {
	for _, tc := range []struct {
		name, result, version string
		selected, accepts     bool
	}{
		{"legacy", `{"ready":true}`, "", false, true},
		{"generic-ready", `{"ready":true}`, fixtureJobCodex, true, false},
		{"unsafe", `{"ready":true,"review_resolution":{"boundary":"fixture","codex_version":"codex-cli 0.172.0","sandbox_policy":"workspace-write","approval_policy":"never","saved_original_child_supported":true}}`, fixtureJobCodex, true, false},
		{"changed-runtime", `{"ready":true,"review_resolution":{"boundary":"fixture","codex_version":"codex-cli 0.173.0","sandbox_policy":"read-only","approval_policy":"never","saved_original_child_supported":true}}`, fixtureJobCodex, true, false},
		{"bound", `{"ready":true,"review_resolution":{"boundary":"fixture","codex_version":"codex-cli 0.172.0","sandbox_policy":"read-only","approval_policy":"never","saved_original_child_supported":true}}`, fixtureJobCodex, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := canonicalTempDir(t)
			executable := filepath.Join(dir, "ready")
			write(t, executable, "#!/bin/sh\nprintf '%s\\n' "+shellArg(tc.result)+"\n", 0700)
			root := fixtureValue(os.OpenRoot(dir))
			defer root.Close()
			book := cookbook{Dir: dir,
				Config: cookbookConfig{Boundary: "fixture", ImplementationReviewResolution: tc.selected, Readiness: []string{"ready"}},
				Files:  []fileIdentity{fixtureValue(identifyFile(root, "ready", nil))}}
			var approved approvedPlan
			approved.Source, approved.Setup.Proof.ResolutionCodex = dir, tc.version
			if err := book.checkApprovedReadiness(context.Background(), approved); (err == nil) != tc.accepts {
				t.Fatalf("expected approved runtime=%v, got %v", tc.accepts, err)
			}
		})
	}
}

func TestResolutionLedgerRejectsUnavailableAllowanceAndPredecessors(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		allowance, remaining int64
		edit                 func(*reviewResolution)
		valid                bool
	}{
		{"available", 2, 4, nil, true},
		{"zero-corrections", 0, 4, nil, false},
		{"no-active-time", 2, 3, nil, false},
		{"unreconciled-assessment-with-collection", 2, 4, func(b *reviewResolution) {
			b.Collection = &resolutionCollection{}
		}, false},
		{"refused-assessment-with-collection", 2, 4, func(b *reviewResolution) {
			b.Assessment.RefusalSHA256 = digestBytes(nil)
			b.Collection = &resolutionCollection{}
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, _ := fixtureResolutionBaseline(t)
			r := w.job
			r.Stage, r.Limits.CorrectionsPerCategory = "resolution", &tc.allowance
			a := &r.Implementation.Attempts[0]
			one := int64(1)
			a.Reviews = []reviewSlot{{reviewRecord: reviewRecord{Elapsed: &one}}, {reviewRecord: reviewRecord{Elapsed: &one}}, {reviewRecord: reviewRecord{Elapsed: &one}}}
			batch := a.Resolution
			batch.PacketSHA256, batch.RetainSHA256 = digestBytes([]byte("packet")), digestBytes([]byte("retain"))
			batch.Assessment = &resolutionEffect{Seconds: 1}
			if tc.edit != nil {
				tc.edit(batch)
			}
			if err := r.checkResolutionLedger(*a, true, tc.remaining); (err == nil) != tc.valid {
				t.Fatalf("expected eligible ledger=%v, got %v", tc.valid, err)
			}
		})
	}
}
