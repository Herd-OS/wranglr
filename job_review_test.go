package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

const reviewFixtureConfig = "implementation_reviews = true\n" + implementationFixtureConfig

func TestReviewSelectionRequiresImplementation(t *testing.T) {
	for _, config := range []string{
		"version = 1\nimplementation_reviews = true",
		"version = 2\nimplementation_reviews = true",
		"version = 2\nimplementation = false\nimplementation_reviews = true",
	} {
		if _, err := parseCookbookConfig([]byte("boundary = 'fixture'\n" + config)); err == nil {
			t.Fatalf("accepted incompatible opt-in %q", config)
		}
	}
	for _, config := range []string{"version = 1", "version = 2\nimplementation_reviews = false"} {
		got, err := parseCookbookConfig([]byte("boundary = 'fixture'\n" + config))
		if err != nil || got.ImplementationReviews {
			t.Fatalf("changed default review selection: %+v, %v", got, err)
		}
	}
}

func TestReviewsAfterValidationRepair(t *testing.T) {
	f, brief := sandboxFixture(t, "2", "success", reviewFixtureConfig)
	brief.RequiredChecks = []string{"inspect value", "literal arguments"}
	a := approveImplementation(t, brief, 60, 2)
	initial := requireJobState(t, f, a.JobID, "run", 0, "repair_pending", "quiescent_retained", "--implement")
	assertReviewStates(t, initial, "not_run", "not_run", "not_run")
	// The exact live selection is required again before the bounded repair.
	config := filepath.Join(f.p.personal, "wranglr.toml")
	frozen := contents(t, config)
	write(t, config, strings.Replace(frozen, "implementation_reviews = true", "implementation_reviews = false", 1), 0600)
	before := jobCalls(t, f, a.JobID)
	if _, code, _ := runSandboxCLI(t, f, a.JobID, "resume"); code == 0 || !slices.Equal(before, jobCalls(t, f, a.JobID)) {
		t.Fatal("repair advanced after review selection changed")
	}
	write(t, config, frozen, 0600)
	final := requireJobState(t, f, a.JobID, "resume", 0, "reviews_complete_no_findings", "removed")
	assertReviewStates(t, final, "complete", "complete", "complete")
	if final.Candidate == initial.Candidate || final.Validation != "passed" || final.ReviewCoverage != "complete" {
		t.Fatalf("review did not bind to the repaired candidate: %+v", final)
	}
	assertReviewStatusAndNoReplay(t, f, a.JobID, final)
	calls := jobCalls(t, f, a.JobID)
	want := []string{"prepare", "turn", "native-implement", "collect", "stop", "stop", "turn", "native-repair", "collect",
		"turn", "native-review-complexity", "turn", "native-review-correctness", "turn", "native-review-tests", "stop"}
	if !slices.Equal(calls, want) {
		t.Fatalf("unexpected dispatch order %v", calls)
	}
	checks := filepath.Join(final.EvidenceDir, "implementation-2", "review-checks")
	for name, want := range map[string]string{
		"check-0001.stdout": "final\n", "check-0001.stderr": "diagnostic\n",
		"check-0002.stdout": "literal ; $(not a shell)\n", "check-0002.stderr": "",
	} {
		if got := contents(t, filepath.Join(checks, name)); got != want {
			t.Errorf("staged %s = %q, want %q", name, got, want)
		}
	}
	var manifest reviewManifest
	if err := readImplementationJSON(checks, reviewManifestFile, &manifest); err != nil ||
		len(manifest.Checks) != 2 || !slices.Equal(manifest.Checks[1].Argv, []string{"/bin/echo", "literal ; $(not a shell)"}) ||
		manifest.Checks[1].Revision != final.Candidate || manifest.Unrun == nil || len(manifest.Unrun) != 0 {
		t.Fatalf("incorrect manifest: %+v, %v", manifest, err)
	}
	spent := implementationObservedActive(t, final.EvidenceDir, 1) + implementationObservedActive(t, final.EvidenceDir, 2) + 3
	checkLedger(t, final, 22+spent, 60-spent, 0)
}

func TestReviewReportsAndCorruption(t *testing.T) {
	for _, tc := range []struct {
		fault, outcome string
		code           int
	}{
		{"review-gaps", "reviews_incomplete", 1},
		{"review-corrupt-later", "reviews_complete_with_findings", 0},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			f, brief := sandboxFixture(t, "2", "success", reviewFixtureConfig)
			brief.RequiredChecks = []string{}
			a := approveImplementation(t, brief, 60, 2)
			implementationFault(t, f, a, tc.fault)
			out := requireJobState(t, f, a.JobID, "run", tc.code, tc.outcome, "removed", "--implement")
			want := "complete"
			if tc.code != 0 {
				want = "incomplete"
			}
			assertReviewStates(t, out, want, "complete", "complete")
			invocation := contents(t, filepath.Join(out.Reviews[0].Evidence, "invocation.json"))
			if out.Resolution != nil || strings.Contains(invocation, `"save_context"`) || strings.Contains(invocation, `"review_resolution"`) {
				t.Fatal("reports-only review changed its wire shape")
			}
			if out.Validation != "no_checks_required" || out.ReviewCoverage != want || out.Reviews[0].Report == nil {
				t.Fatalf("missing report or coverage: %+v", out)
			}
			report := out.Reviews[0].Report
			position := "1"
			wantFindings := []reviewFinding{
				{reviewLocation{"source", &out.Candidate, "application.txt", &position}, "fixture finding first", "observed impact", "suggested correction"},
				{reviewLocation{"source", &out.Candidate, "application.txt", &position}, "fixture finding second", "observed impact", "suggested correction"},
				{reviewLocation{"source", &out.Candidate, "application.txt", &position}, "fixture finding third", "observed impact", "suggested correction"},
				{reviewLocation{"requirement", &a.CommitID, a.SpecPath, &position}, "fixture finding late", "observed impact", "suggested correction"},
			}
			wantGaps := []reviewGap{}
			if want == "incomplete" {
				wantGaps = []reviewGap{{"integration behavior", "integration source was unavailable"}}
			}
			if !reflect.DeepEqual(report.Findings, wantFindings) || !reflect.DeepEqual(report.Gaps, wantGaps) {
				t.Fatalf("report lost a finding or gap: %+v", report)
			}
			var manifest reviewManifest
			dir := filepath.Join(out.EvidenceDir, "implementation-1", "review-checks")
			if err := readImplementationJSON(dir, reviewManifestFile, &manifest); err != nil ||
				manifest.Checks == nil || len(manifest.Checks) != 0 || manifest.Unrun == nil || len(manifest.Unrun) != 0 {
				t.Fatalf("missing explicit empty manifest: %+v, %v", manifest, err)
			}
			assertReviewStatusAndNoReplay(t, f, a.JobID, out)
			wantCalls := []string{"prepare", "turn", "native-implement", "collect",
				"turn", "native-review-complexity", "turn", "native-review-correctness", "turn", "native-review-tests", "stop"}
			if !slices.Equal(jobCalls(t, f, a.JobID), wantCalls) {
				t.Fatal("findings or gaps changed the fixed dispatch sequence")
			}
			if tc.fault == "review-corrupt-later" {
				cleanupFile := filepath.Join(a.directory(), jobCleanupFile)
				confirmed := contents(t, cleanupFile)
				write(t, cleanupFile, "damaged", 0600)
				unconfirmed := requireJobState(t, f, a.JobID, "status", 1, "blocked", "unknown")
				if !reflect.DeepEqual(unconfirmed.Reviews, out.Reviews) || unconfirmed.ReviewCoverage != "complete" {
					t.Fatal("unknown cleanup hid independently verified reports or erased coverage")
				}
				write(t, cleanupFile, confirmed, 0600)
				evidence := out.Reviews[1].Evidence
				stderr := contents(t, filepath.Join(evidence, "stderr"))
				write(t, filepath.Join(evidence, "stderr"), "changed after finalization", 0600)
				damaged := requireJobState(t, f, a.JobID, "status", 1, "blocked", "removed")
				if damaged.ReviewCoverage != "incomplete" || !reflect.DeepEqual(out.Reviews[0], damaged.Reviews[0]) || damaged.Reviews[1].Report != nil {
					t.Fatalf("corrupted evidence either hid prior findings or established coverage: %+v", damaged)
				}
				requireJobState(t, f, a.JobID, "stop", 0, "stopped", "removed")
				write(t, filepath.Join(evidence, "stderr"), stderr, 0600)
				record := readExecution(t, a)
				record.Implementation.Attempts[0].Reviews = record.Implementation.Attempts[0].Reviews[:2]
				fixtureOK(record.save(a.directory()))
				fixtureOK(os.Rename(out.Reviews[2].Evidence, filepath.Join(a.directory(), "fixture-missing-slot")))
				missing := requireJobState(t, f, a.JobID, "status", 1, "blocked", "removed")
				assertReviewStates(t, missing, "complete", "complete", "not_run")
			}
		})
	}
}

func TestReviewDispatchFailsClosed(t *testing.T) {
	for _, fault := range []string{
		"review-complete-with-gap", "review-wrong-location", "review-duplicate-root", "review-context",
		"review-transport-lost", "review-drift", "review-refusal", "review-timeout",
	} {
		t.Run(fault, func(t *testing.T) {
			f, brief := sandboxFixture(t, "2", "success", reviewFixtureConfig)
			brief.RequiredChecks = []string{}
			budget := int64(60)
			if fault == "review-timeout" {
				budget = 3
			}
			a := approveImplementation(t, brief, budget, 2)
			implementationFault(t, f, a, fault)
			outcome, boundary, second := "ambiguous", "removed", "incomplete"
			switch fault {
			case "review-drift":
				boundary = "quiescent_retained"
			case "review-refusal":
				outcome, second = "blocked", "not_run"
			case "review-timeout":
				outcome = "timeout"
			}
			out := requireJobState(t, f, a.JobID, "run", 1, outcome, boundary, "--implement")
			wantReason := map[string]string{
				"review-complete-with-gap": "invalid review scope, coverage or candidate",
				"review-duplicate-root":    "native events do not establish a distinct review root",
				"review-context":           "review isolation, native policy or private home could not be verified",
			}[fault]
			if wantReason != "" && !strings.Contains(out.Reason, wantReason) {
				t.Fatalf("expected rejection at %q: %+v", wantReason, out)
			}
			assertReviewStates(t, out, "complete", second, "not_run")
			remaining := budget - implementationObservedTurn(t, out.EvidenceDir, 1) - 1
			switch fault {
			case "review-refusal":
				checkLedger(t, out, 22+budget-remaining, remaining, 0)
			case "review-timeout":
				checkLedger(t, out, 22+budget, 0, 0)
				if _, err := os.Stat(filepath.Join(f.base, "review-worker-reaped-"+a.JobID)); err != nil {
					t.Fatalf("timeout did not reap the worker: %v", err)
				}
			default:
				checkLedger(t, out, -1, -1, remaining)
			}
			if out.ReviewCoverage != "incomplete" || out.Reviews[1].Report != nil ||
				slices.Contains(jobCalls(t, f, a.JobID), "native-review-tests") {
				t.Fatalf("unverified review advanced: %+v", out)
			}
			if fault == "review-transport-lost" {
				assertDelayedReviewFenced(t, f, a.JobID)
			}
			status := requireJobState(t, f, a.JobID, "status", 0, outcome, boundary)
			assertReviewStates(t, status, "complete", second, "not_run")
			if fault == "review-drift" {
				boundaryDir := filepath.Join(f.base, "separate boundary", a.JobID)
				for _, pass := range reviewPasses {
					assertAbsent(t, filepath.Join(boundaryDir, reviewOperation(pass)))
				}
				if len(status.Reviews[0].Report.Findings) != 4 {
					t.Fatal("lost verified findings after checkout drift")
				}
				write(t, filepath.Join(status.Reviews[0].Evidence, "result.json"), "corrupt", 0600)
				requireJobState(t, f, a.JobID, "stop", 0, "stopped", "removed")
				if contents(t, filepath.Join(f.base, "separate boundary", "shared-resource")) != "owner infrastructure" {
					t.Fatal("stop removed unrelated resources")
				}
				if status := requireJobState(t, f, a.JobID, "status", 1, "blocked", "removed"); status.Candidate != out.Candidate {
					t.Fatal("stop lost verified candidate")
				}
			}
		})
	}
}

func TestReviewBudgetExhaustedBetweenPasses(t *testing.T) {
	f, brief := sandboxFixture(t, "2", "success", reviewFixtureConfig)
	brief.RequiredChecks = []string{}
	a := approveImplementation(t, brief, 2, 2)
	out := requireJobState(t, f, a.JobID, "run", 1, "timeout", "removed", "--implement")
	assertReviewStates(t, out, "complete", "not_run", "not_run")
	checkLedger(t, out, 24, 0, 0)
	assertReviewStatusAndNoReplay(t, f, a.JobID, out)
}

func assertReviewStates(t *testing.T, out jobOutcome, states ...string) {
	t.Helper()
	if len(out.Reviews) != len(reviewPasses) {
		t.Fatalf("missing review slots: %+v", out)
	}
	for i, state := range states {
		review := out.Reviews[i]
		if review.Pass != reviewPasses[i] || review.State != state ||
			review.Report != nil && review.Report.Candidate != out.Candidate {
			t.Fatalf("wrong review slot %d: %+v, want state %s", i, review, state)
		}
	}
}

func assertReviewStatusAndNoReplay(t *testing.T, f fixture, id string, expected jobOutcome) {
	t.Helper()
	before := jobCalls(t, f, id)
	inspected, code, diag := runSandboxCLI(t, f, id, "status")
	if code != 0 || !reflect.DeepEqual(inspected, expected) {
		t.Fatalf("status disagrees with the execution summary: %+v, %d, %s; wanted %+v", inspected, code, diag, expected)
	}
	if !slices.Equal(before, jobCalls(t, f, id)) {
		t.Fatal("status dispatched another assignment")
	}
	assertReviewNoReplay(t, f, id)
}

func assertReviewNoReplay(t *testing.T, f fixture, id string) {
	t.Helper()
	before := jobCalls(t, f, id)
	for _, command := range []string{"run", "resume"} {
		var extra []string
		if command == "run" {
			extra = []string{"--implement"}
		}
		if _, code, _ := runSandboxCLI(t, f, id, command, extra...); code == 0 {
			t.Fatalf("%s permitted replay", command)
		}
	}
	if !slices.Equal(before, jobCalls(t, f, id)) {
		t.Fatal("run or resume dispatched another assignment")
	}
}

func TestReviewInterruptAndUnconfirmedCleanup(t *testing.T) {
	for _, fault := range []string{"review-interrupt", "review-lost-stop"} {
		t.Run(fault, func(t *testing.T) {
			f, brief := sandboxFixture(t, "2", "success", reviewFixtureConfig)
			brief.RequiredChecks = []string{}
			a := approveImplementation(t, brief, 60, 2)
			implementationFault(t, f, a, fault)
			if fault == "review-interrupt" {
				cmd := exec.Command(f.tool, "fixture-cli", "job", "run", a.JobID, "--implement")
				fixtureOK(cmd.Start())
				t.Cleanup(func() { _ = cmd.Process.Kill() })
				if !waitForFile(filepath.Join(f.base, "review-entered-"+a.JobID)) {
					t.Fatal("review did not reach the active barrier")
				}
				requireJobState(t, f, a.JobID, "status", 1, "busy", "")
				fixtureOK(cmd.Process.Signal(syscall.SIGINT))
				if err := cmd.Wait(); err == nil {
					t.Fatal("interrupted review reported success")
				}
				before := jobCalls(t, f, a.JobID)
				out := requireJobState(t, f, a.JobID, "status", 0, "ambiguous", "removed")
				if !slices.Equal(before, jobCalls(t, f, a.JobID)) {
					t.Fatal("status dispatched an operation after controller interruption")
				}
				assertReviewStates(t, out, "complete", "incomplete", "not_run")
				assertDelayedReviewFenced(t, f, a.JobID)
				assertReviewNoReplay(t, f, a.JobID)
			} else {
				out := requireJobState(t, f, a.JobID, "run", 1, "ambiguous", "unknown", "--implement")
				assertReviewStates(t, out, "complete", "complete", "complete")
				if out.ReviewCoverage != "complete" {
					t.Fatal("valid reports were lost with the cleanup acknowledgment")
				}
				assertReviewStatusAndNoReplay(t, f, a.JobID, out)
				implementationFault(t, f, a, "")
				requireJobState(t, f, a.JobID, "stop", 0, "stopped", "removed")
				if _, err := os.Stat(filepath.Join(f.base, "separate boundary", a.JobID)); !os.IsNotExist(err) {
					t.Fatalf("job boundary remains after explicit stop: %v", err)
				}
			}
		})
	}
}

func assertDelayedReviewFenced(t *testing.T, f fixture, id string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(f.base, "review-worker-reaped-"+id)); err != nil {
		t.Fatalf("cleanup did not reap the active review worker: %v", err)
	}
	write(t, filepath.Join(f.base, "release-delayed-review-"+id), "", 0600)
	result := filepath.Join(f.base, "delayed-review-result-"+id)
	if !waitForFile(result) || contents(t, result) != "fenced" {
		t.Fatal("delayed review process escaped the stop fence")
	}
}

func TestReviewRejectsEvidenceChangedByLaterDispatch(t *testing.T) {
	for _, fault := range []string{"review-damage-earlier", "review-orphan"} {
		t.Run(fault, func(t *testing.T) {
			f, brief := sandboxFixture(t, "2", "success", reviewFixtureConfig)
			brief.RequiredChecks = []string{"literal arguments"}
			a := approveImplementation(t, brief, 60, 2)
			implementationFault(t, f, a, fault)
			out := requireJobState(t, f, a.JobID, "run", 1, "ambiguous", "removed", "--implement")
			first := "incomplete"
			if fault == "review-orphan" {
				first = "complete"
			}
			assertReviewStates(t, out, first, "incomplete", "not_run")
			status := requireJobState(t, f, a.JobID, "status", 1, "blocked", "removed")
			assertReviewStates(t, status, first, "incomplete", "not_run")
			if out.Validation != "passed" || status.ReviewCoverage != "incomplete" ||
				slices.Contains(jobCalls(t, f, a.JobID), "native-review-tests") {
				t.Fatal("changed capture allowed another effect or established coverage")
			}
		})
	}
}

func TestReviewIntentWriteFailureFencesDispatch(t *testing.T) {
	f, brief := sandboxFixture(t, "2", "success", reviewFixtureConfig)
	brief.RequiredChecks = []string{}
	a := approveImplementation(t, brief, 60, 2)
	out := requireJobState(t, f, a.JobID, "run", 0, "reviews_complete_no_findings", "removed", "--implement")
	r := readExecution(t, a)
	attempt := &r.Implementation.Attempts[0]
	mode := attempt.Reviews[0].Identity.SpecMode
	parent := r.implementationAttemptDir(1)
	var collection implementationCollection
	fixtureOK(readImplementationJSON(filepath.Join(parent, "collect"), "collected.json", &collection))
	book := fixtureValue(r.frozenCookbook(false))

	// Reuse the verified host inputs, with an otherwise clear dispatch path.
	// A directory at the record destination makes the durable rename fail.
	dir := a.directory()
	for _, summary := range out.Reviews {
		fixtureOK(os.Rename(summary.Evidence, filepath.Join(dir, "saved-"+summary.Pass)))
	}
	record := filepath.Join(dir, jobRecordFile)
	fixtureOK(os.Rename(record, filepath.Join(dir, "fixture-record")))
	fixtureOK(os.Mkdir(record, 0700))
	fixtureOK(os.Rename(filepath.Join(dir, jobCleanupFile), filepath.Join(dir, "fixture-cleanup")))
	attempt.Reviews = nil
	r.Stage, r.Outcome = "review", "pending"
	balance, _ := r.implementationBalance()
	calls := jobCalls(t, f, a.JobID)
	state, err := r.dispatchReviews(context.Background(), dir, "", mode, book, 1, collection, nil)
	if state != "ambiguous" || err == nil || !strings.Contains(err.Error(), "persist complexity review intent") ||
		!slices.Equal(calls, jobCalls(t, f, a.JobID)) {
		t.Fatalf("failed intent did not prevent dispatch: %s, %v", state, err)
	}
	assertAbsent(t, filepath.Join(parent, reviewOperation("complexity")))
	if remaining, reserved := r.implementationBalance(); remaining != balance || reserved != 0 {
		t.Fatalf("unlaunched intent charged time: remaining %d, reserved %d", remaining, reserved)
	}
}

func TestReviewExplicitStopAfterControllerLoss(t *testing.T) {
	f, brief := sandboxFixture(t, "2", "success", reviewFixtureConfig)
	brief.RequiredChecks = []string{"literal arguments"}
	a := approveImplementation(t, brief, 60, 2)
	implementationFault(t, f, a, "review-host-loss")
	cmd := exec.Command(f.tool, "fixture-cli", "job", "run", a.JobID, "--implement")
	fixtureOK(cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	if !waitForFile(filepath.Join(f.base, "review-entered-"+a.JobID)) {
		t.Fatal("review did not reach the active barrier")
	}
	fixtureOK(cmd.Process.Kill())
	if err := cmd.Wait(); err == nil {
		t.Fatal("killed controller reported success")
	}
	before := jobCalls(t, f, a.JobID)
	out := requireJobState(t, f, a.JobID, "status", 0, "ambiguous", "unknown")
	if !slices.Equal(before, jobCalls(t, f, a.JobID)) {
		t.Fatal("status dispatched an operation after controller interruption")
	}
	collect := filepath.Join(out.EvidenceDir, "implementation-1", "collect")
	bundle, log := contents(t, filepath.Join(collect, "candidate.bundle")), contents(t, filepath.Join(collect, "check-0001.stdout"))
	first := filepath.Join(out.Reviews[0].Evidence, "result.json")
	report := contents(t, first)
	write(t, filepath.Join(out.Reviews[1].Evidence, "review.json"), "damaged", 0600)
	assertReviewStates(t, out, "complete", "incomplete", "not_run")
	if out.ReservedSeconds <= 0 {
		t.Fatal("lost controller reconciled the active reservation")
	}
	assertReviewNoReplay(t, f, a.JobID)
	requireJobState(t, f, a.JobID, "stop", 0, "stopped", "removed")
	assertDelayedReviewFenced(t, f, a.JobID)
	if contents(t, first) != report || contents(t, filepath.Join(collect, "candidate.bundle")) != bundle ||
		contents(t, filepath.Join(collect, "check-0001.stdout")) != log ||
		contents(t, filepath.Join(f.base, "separate boundary", "shared-resource")) != "owner infrastructure" ||
		out.Reviews[0].Report == nil || len(out.Reviews[0].Report.Findings) != 4 {
		t.Fatal("scoped stop failed to preserve accepted source, checks, findings or owner resources")
	}
}

func TestReviewRejectsChangedCheckStreams(t *testing.T) {
	for _, when := range []string{"during-dispatch", "after-finalization"} {
		t.Run(when, func(t *testing.T) {
			f, brief := sandboxFixture(t, "2", "success", reviewFixtureConfig)
			brief.RequiredChecks = []string{"literal arguments"}
			a := approveImplementation(t, brief, 60, 2)
			if when == "during-dispatch" {
				implementationFault(t, f, a, "review-stage-drift")
				out := requireJobState(t, f, a.JobID, "run", 1, "ambiguous", "removed", "--implement")
				assertReviewStates(t, out, "complete", "complete", "not_run")
				if !strings.Contains(out.Reason, "staged review stream") ||
					slices.Contains(jobCalls(t, f, a.JobID), "native-review-tests") {
					t.Fatalf("mutated staged bytes did not fence dispatch: %+v", out)
				}
			} else {
				out := requireJobState(t, f, a.JobID, "run", 0, "reviews_complete_no_findings", "removed", "--implement")
				stream := filepath.Join(out.EvidenceDir, "implementation-1", "collect", implementationLog(0, "stdout"))
				data := []byte(contents(t, stream))
				data[0] ^= 1
				write(t, stream, string(data), 0600)
			}
			before := jobCalls(t, f, a.JobID)
			status, code, diag := runSandboxCLI(t, f, a.JobID, "status")
			if code != 1 || status.Outcome != "blocked" || status.ReviewCoverage == "complete" ||
				!slices.Equal(before, jobCalls(t, f, a.JobID)) {
				t.Fatalf("status accepted changed check bytes or ran recipe: %+v, %s", status, diag)
			}
		})
	}
}

func TestReviewCleanupRequiresRemovalAcknowledgment(t *testing.T) {
	for _, operation := range []string{"retain", "destroy"} {
		t.Run(operation, func(t *testing.T) {
			f, brief := sandboxFixture(t, "2", "success", reviewFixtureConfig)
			brief.RequiredChecks = []string{}
			seconds := int64(60)
			if operation == "retain" {
				seconds = 2
			}
			a := approveImplementation(t, brief, seconds, 2)
			implementationFault(t, f, a, "review-"+operation+"-unacknowledged")
			out := requireJobState(t, f, a.JobID, "run", 1, "ambiguous", "unknown", "--implement")
			if !out.CleanupPending || out.Reviews[0].State != "complete" {
				t.Fatalf("missing cleanup acknowledgment established removal or lost a verified report: %+v", out)
			}
			inspected := requireJobState(t, f, a.JobID, "status", 0, "ambiguous", "unknown")
			if !reflect.DeepEqual(inspected.Reviews, out.Reviews) {
				t.Fatal("status lost independently verified review reports")
			}
			implementationFault(t, f, a, "")
			requireJobState(t, f, a.JobID, "stop", 0, "stopped", "removed")
		})
	}
}

func TestReviewPackagedRoles(t *testing.T) {
	for _, pass := range []string{"complexity", "correctness", "tests"} {
		data, err := jobPackage.ReadFile("plugins/wranglr/agents/wranglr-review-" + pass + ".toml")
		if err != nil {
			t.Fatal(err)
		}
		var role struct {
			Name         string `toml:"name"`
			Description  string `toml:"description"`
			Instructions string `toml:"developer_instructions"`
		}
		if err := toml.Unmarshal(data, &role); err != nil {
			t.Fatalf("invalid packaged review role %s: %v", pass, err)
		}
		if role.Name != "wranglr_review_"+pass || strings.TrimSpace(role.Description) == "" ||
			strings.TrimSpace(role.Instructions) == "" {
			t.Fatalf("incomplete or misnamed packaged review role %s: %+v", pass, role)
		}
	}
}
