package main

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const implementationFixtureConfig = `implementation = true

[[implementation_checks]]
name = "literal arguments"
argv = ["/bin/echo", 'literal ; $(not a shell)']
failure_exits = []

[[implementation_checks]]
name = "unselected check"
argv = ["/bin/sh", "-c", "exit 99"]
failure_exits = []

[[implementation_checks]]
name = "inspect value"
argv = ["/bin/sh", "-c", 'test -z "${GITHUB_TOKEN-}${CODEX_HOME-}${SSH_AUTH_SOCK-}${OPENAI_API_KEY-}" || exit 17; read -r value <application.txt || exit 17; printf "%s\n" "$value"; printf "diagnostic\n" >&2; : >local-build-output; case "$value" in intermediate) exit 1;; final) exit 0;; timeout) while :; do :; done;; *) exit 17;; esac']
failure_exits = [1]
`

func implementationFixture(t *testing.T) (fixture, planningBrief) {
	t.Helper()
	f, brief := sandboxFixture(t, "2", "success", implementationFixtureConfig)
	brief.RequiredChecks = []string{"inspect value", "literal arguments"}
	return f, brief
}

func approveImplementation(t *testing.T, brief planningBrief, seconds, allowance int64) approvedPlan {
	t.Helper()
	return approveImplementationWithPlanningCount(t, brief, seconds, allowance, min(2, allowance))
}

func approveImplementationWithPlanningCount(t *testing.T, brief planningBrief, seconds, allowance, planningCorrections int64) approvedPlan {
	t.Helper()
	return approveImplementationWithSpec(t, brief, seconds, allowance, planningCorrections, fixtureSpec)
}

func approveImplementationWithSpec(t *testing.T, brief planningBrief, seconds, allowance, planningCorrections int64, spec string) approvedPlan {
	t.Helper()
	planningTime := int64(22)
	total := seconds + planningTime
	brief.Limits = planningLimits{&allowance, &total, brief.Limits.ValidationRepairs}
	var prepared preparedPlan
	planSuccess(t, brief, &prepared, "prepare")
	writeDraft(t, prepared, spec)
	decision := reviewDraft(t, prepared)
	decision.Consumption = planningConsumption{&planningCorrections, &planningTime}
	var approved approvedPlan
	planSuccess(t, decision, &approved, "seal", prepared.JobID)
	return approved
}

func implementationFault(t *testing.T, f fixture, approved approvedPlan, fault string) {
	t.Helper()
	write(t, filepath.Join(f.base, "fault-"+approved.JobID), fault, 0600)
}

func TestExecutionSkillLinkedWriterContract(t *testing.T) {
	r := jobExecution{}
	req := jobRequest{Attempt: 1, Implementation: &implementationDispatch{}}
	for _, resolution := range []bool{false, true} {
		data := fixtureValue(jobInstruction(executionSkillDir+"/SKILL.md", resolution))
		skill := strings.Join(strings.Fields(string(data)), " ")
		_, initial, foundInitial := strings.Cut(skill, "### Initial turn")
		initial, continued, foundContinued := strings.Cut(initial, "### Same-job validation correction")
		continued, _, _ = strings.Cut(continued, "### Complete the turn")
		if !foundInitial || !foundContinued ||
			!strings.Contains(initial, "fresh linked CI repair, integration repair, or revalidation job") ||
			!strings.Contains(initial, "Start exactly one new staged native custom agent") ||
			!strings.Contains(continued, "handle saved by this job's initial turn") ||
			!strings.Contains(continued, "return `original_writer_unavailable` without starting another agent") {
			t.Fatalf("execution skill (resolution=%t) does not distinguish a fresh writer from same-job continuation", resolution)
		}
		for _, assignment := range []struct {
			revalidate bool
			lead       string
		}{
			{false, "Assign only the linked correction"},
			{true, "Assign revalidation only"},
		} {
			prompt := r.implementationPrompt(req, &repairInput{RevalidateOnly: assignment.revalidate})
			if !strings.Contains(initial, assignment.lead) || !strings.Contains(prompt, assignment.lead) {
				t.Errorf("fresh linked prompt and execution skill disagree for revalidation=%t", assignment.revalidate)
			}
		}
		if resolution {
			_, review, _ := strings.Cut(skill, "## Review resolution")
			if !strings.Contains(review, "original implementer saved by the initial turn of this same job") ||
				!strings.Contains(review, "stop without starting another agent") {
				t.Fatal("review assessment skill does not require the original writer of the same job")
			}
		}
	}
}

func TestImplementationValidationAndExactRootRepair(t *testing.T) {
	f, brief := implementationFixture(t)
	a := approveImplementation(t, brief, 600, 2)
	source := planningGit{dir: a.Source}
	sourceRefs := fixtureValue(source.output("show-ref"))
	read := func(command string) jobOutcome {
		t.Helper()
		out, code, stderr := runSandboxCLI(t, f, a.JobID, command)
		if code != 0 {
			t.Fatalf("%s: %+v %s", command, out, stderr)
		}
		return out
	}
	paused := requireJobState(t, f, a.JobID, "run", 0, "repair_pending", "quiescent_retained", "--implement")
	if paused.NativeSessionID != fixtureID || paused.Validation != "check_failed" || *paused.ValidationCorrections != 0 ||
		!revisionPattern.MatchString(paused.Candidate) || paused.Candidate == a.CommitID {
		t.Fatalf("incorrect initial result: %+v", paused)
	}
	record := readExecution(t, a)
	first := record.Implementation.Attempts[0]
	if first.TurnSeconds != 600 || *first.CheckSeconds != 600-*first.TurnElapsed {
		t.Fatalf("wrong native or check deadline: %+v", first)
	}
	spent := implementationObservedActive(t, paused.EvidenceDir, 1)
	checkLedger(t, paused, 22+spent, 600-spent, 0)
	if inspected := read("status"); !reflect.DeepEqual(inspected, paused) {
		t.Fatalf("status differs from the independently verified attempt: %+v", inspected)
	}
	collect := filepath.Join(paused.EvidenceDir, "implementation-1", "collect")
	if contents(t, filepath.Join(collect, "check-0001.stdout")) != "intermediate\n" ||
		contents(t, filepath.Join(collect, "check-0001.stderr")) != "diagnostic\n" {
		t.Fatal("first check streams did not record the observed intermediate value")
	}
	if err := requireAbsent(collect, "check-0002.stdout"); err != nil {
		t.Fatal("fail-fast did not skip the unrun check")
	}
	retained := filepath.Join(f.base, "separate boundary", a.JobID)
	if err := requireAbsent(retained, "isolated-auth-placeholder"); err != nil {
		t.Fatal("copied auth remained in retained boundary")
	}
	implementationFault(t, f, a, "duplicate-collect")
	final := read("resume")
	if final.Outcome != "ready" || final.Validation != "passed" || final.BoundaryState != "removed" ||
		final.NativeSessionID != paused.NativeSessionID || final.Candidate == paused.Candidate || *final.ValidationCorrections != 1 {
		t.Fatalf("incorrect final result: %+v", final)
	}
	spent += implementationObservedActive(t, final.EvidenceDir, 2)
	checkLedger(t, final, 22+spent, 600-spent, 0)
	collect = filepath.Join(final.EvidenceDir, "implementation-2", "collect")
	if contents(t, filepath.Join(collect, "check-0001.stdout")) != "final\n" ||
		contents(t, filepath.Join(collect, "check-0002.stdout")) != "literal ; $(not a shell)\n" ||
		contents(t, filepath.Join(collect, "check-0002.stderr")) != "" ||
		!strings.Contains(contents(t, filepath.Join(collect, "candidate.diff")), "+final") {
		t.Fatal("validation did not save exact streams, literal argv and candidate diff")
	}
	if err := requireAbsent(filepath.Dir(retained), filepath.Base(retained)); err != nil {
		t.Fatal("scope-owned boundary was not removed")
	}
	if fixtureValue(source.output("show-ref")) != sourceRefs || a.checkSealedCheckout() != nil {
		t.Fatal("implementation changed source or sealed topic authority")
	}
	inspected := read("status")
	if !reflect.DeepEqual(inspected, final) {
		t.Fatalf("status differs after repair: %+v", inspected)
	}
	out, code, _ := runSandboxCLI(t, f, a.JobID, "run")
	if code == 0 || out.Outcome != "already_attempted" {
		t.Fatalf("another mode could start after implementation: %+v", out)
	}
	calls := jobCalls(t, f, a.JobID)
	if !slices.Equal(calls, []string{"prepare", "turn", "native-implement", "collect", "stop", "stop", "turn", "native-repair", "collect", "stop"}) {
		t.Fatalf("unexpected writer, collector or cleanup dispatches %v", calls)
	}
}

func TestImplementationPlanRefusalAndEmptyPlan(t *testing.T) {
	for _, tc := range []struct {
		name     string
		required []string
	}{
		{"unknown", []string{"inspect value", "absent"}},
		{"repeated", []string{"inspect value", "inspect value"}},
		{"empty", []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, brief := implementationFixture(t)
			brief.RequiredChecks = tc.required
			a := approveImplementation(t, brief, 30, 0)
			out, code, diag := runSandboxCLI(t, f, a.JobID, "run", "--implement")
			if tc.name == "empty" {
				if code != 0 || out.Outcome != "ready" || out.Validation != "no_checks_required" {
					t.Fatalf("explicit empty plan was not handled: %+v %s", out, diag)
				}
				collect := filepath.Join(out.EvidenceDir, "implementation-1", "collect")
				if requireAbsent(collect, "check-0001.stdout") != nil {
					t.Fatal("empty validation plan launched a check")
				}
				return
			}
			if code == 0 || out.Outcome != "refused" || len(jobCalls(t, f, a.JobID)) != 0 {
				t.Fatalf("mapping refusal allowed effects: %+v %s", out, diag)
			}
		})
	}
}

func TestImplementationRejectsUnverifiedEvidence(t *testing.T) {
	for _, fault := range []string{"isolation", "drop-turn", "incomplete-events", "dirty-candidate", "drop-collect",
		"not-quiescent", "no-writer-fence", "writer-not-quiescent", "wrong-oid", "wrong-ref", "wrong-prerequisite",
		"bad-pack", "malformed-object", "changed-spec", "restored-spec", "merge-candidate",
		"wrong-check-revision", "wrong-check-argv", "changed-check-input", "missing-log", "altered-log", "symlink-log", "oversized-log", "missing-check-exit", "unicode-check-key", "bad-unrun", "missing-empty-log"} {
		t.Run(fault, func(t *testing.T) {
			f, brief := implementationFixture(t)
			a := approveImplementation(t, brief, 30, 2)
			implementationFault(t, f, a, fault)
			out, code, diag := runSandboxCLI(t, f, a.JobID, "run", "--implement")
			if code == 0 || out.Outcome != "ambiguous" || out.Candidate != "" {
				t.Fatalf("unverified implementation advanced: %+v %s", out, diag)
			}
			wantStep := "collect"
			switch fault {
			case "isolation":
				wantStep = "prepare"
			case "drop-turn", "incomplete-events":
				wantStep = "turn"
			}
			if out.FailedStep != wantStep {
				t.Fatalf("fault %s reached %s, expected %s: %s", fault, out.FailedStep, wantStep, diag)
			}
			if fault == "malformed-object" && !strings.Contains(diag, "git fsck") {
				t.Fatalf("valid pack did not exercise strict object verification: %s", diag)
			}
			switch fault {
			case "drop-turn":
				checkLedger(t, out, -1, -1, 30)
			case "drop-collect":
				native := implementationObservedTurn(t, out.EvidenceDir, 1)
				checkLedger(t, out, -1, -1, 30-native)
			}
			before := jobCalls(t, f, a.JobID)
			if _, code, _ := runSandboxCLI(t, f, a.JobID, "resume"); code == 0 {
				t.Fatal("unverified attempt resumed")
			}
			if !slices.Equal(before, jobCalls(t, f, a.JobID)) {
				t.Fatal("unverified attempt dispatched a recipe")
			}
			requireJobState(t, f, a.JobID, "stop", 0, "stopped", "removed")
		})
	}
}

func TestImplementationDispositionAndScopedStop(t *testing.T) {
	for _, tc := range []struct {
		fault, outcome, boundary string
		seconds, allowance       int64
	}{
		{"", "validation_failed", "removed", 30, 0},
		{"", "validation_failed", "quiescent_retained", 1, 1},
		{"", "validation_failed", "removed", 2, 1},
		{"infrastructure", "blocked", "removed", 30, 1},
		{"timeout-check", "timeout", "removed", 30, 1},
		{"scope-blocker", "blocked", "removed", 30, 1},
		{"sandbox-work", "blocked", "quiescent_retained", 30, 1},
		{"lost-retain", "ambiguous", "unknown", 30, 1},
	} {
		t.Run(tc.fault+tc.boundary+strconv.FormatInt(tc.seconds, 10), func(t *testing.T) {
			f, brief := implementationFixture(t)
			a := approveImplementation(t, brief, tc.seconds, tc.allowance)
			implementationFault(t, f, a, tc.fault)
			out := requireJobState(t, f, a.JobID, "run", 1, tc.outcome, tc.boundary, "--implement")
			if out.BoundaryState == "quiescent_retained" && !strings.Contains(out.NextAction, "discard") {
				t.Fatalf("retained work lost its stop handoff: %+v", out)
			}
			if tc.fault == "sandbox-work" && contents(t, filepath.Join(f.base, "separate boundary", a.JobID, "boundary checkout", "uncommitted")) != "sandbox-only" {
				t.Fatal("terminal retention lost sandbox-only changes")
			}
			if _, code, _ := runSandboxCLI(t, f, a.JobID, "resume"); code == 0 {
				t.Fatal("terminal implementation outcome resumed")
			}
			requireJobState(t, f, a.JobID, "stop", 0, "stopped", "removed")
			if contents(t, filepath.Join(f.base, "separate boundary", "shared-resource")) != "owner infrastructure" {
				t.Fatal("stop affected shared infrastructure")
			}
		})
	}
}

func TestImplementationRepairRefusesLostContextAndCorruption(t *testing.T) {
	for _, fault := range []string{"wrong-context", "wrong-root", "missing-child", "replace-history", "log-drift", "role-drift", "ledger", "publication-guard", "orphaned-attempt", "orphan-during-recheck"} {
		t.Run(fault, func(t *testing.T) {
			f, brief := implementationFixture(t)
			a := approveImplementation(t, brief, 30, 1)
			paused := requireJobState(t, f, a.JobID, "run", 0, "repair_pending", "quiescent_retained", "--implement")
			switch fault {
			case "log-drift":
				write(t, filepath.Join(paused.EvidenceDir, "implementation-1", "collect", "check-0001.stderr"), "tampered", 0600)
			case "role-drift":
				write(t, filepath.Join(paused.EvidenceDir, "implementation-role.toml"), "tampered", 0600)
			case "ledger":
				data := contents(t, filepath.Join(a.directory(), jobRecordFile))
				data = regexp.MustCompile(`"turn_elapsed_seconds":\s*[0-9]+`).ReplaceAllString(data, `"turn_elapsed_seconds":"corrupt"`)
				if !strings.Contains(data, `"corrupt"`) {
					t.Fatal("fixture did not mutate the ledger")
				}
				write(t, filepath.Join(a.directory(), jobRecordFile), data, 0600)
			case "publication-guard":
				write(t, filepath.Join(a.directory(), publicationMarker(jobRecordTemp)), "", 0600)
			case "orphaned-attempt":
				mkdir(t, filepath.Join(paused.EvidenceDir, "implementation-2"))
			default:
				implementationFault(t, f, a, fault)
			}
			before := jobCalls(t, f, a.JobID)
			out, code, diag := runSandboxCLI(t, f, a.JobID, "resume")
			if code == 0 || out.Outcome == "ready" || out.Outcome == "repair_pending" {
				t.Fatalf("unsafe continuation: %+v %s", out, diag)
			}
			calls := jobCalls(t, f, a.JobID)[len(before):]
			count, writers := 0, 0
			for _, call := range calls {
				switch call {
				case "turn":
					count++
				case "native-repair":
					writers++
				}
			}
			want := 0
			if slices.Contains([]string{"wrong-root", "missing-child", "replace-history"}, fault) {
				want = 1
			}
			if count != want || writers != want {
				t.Fatalf("repair wrapper dispatches %d and native turns %d, want %d each", count, writers, want)
			}
			if slices.Contains([]string{"log-drift", "role-drift", "ledger", "publication-guard", "orphaned-attempt"}, fault) && len(calls) != 0 {
				t.Fatalf("local repair guard permitted recipe effects: %v", calls)
			}
			requireJobState(t, f, a.JobID, "stop", 0, "stopped", "removed")
		})
	}
}

func TestImplementationRefusesDriftAndFailedIntent(t *testing.T) {
	for _, fault := range []string{"unsealed", "sealed-index", "sealed-branch", "cookbook", "withdraw-after-prepare", "fail-prepare-intent", "fail-turn-intent"} {
		t.Run(fault, func(t *testing.T) {
			behavior := "success"
			if strings.HasPrefix(fault, "fail-") {
				behavior = fault
			}
			f, brief := sandboxFixture(t, "2", behavior, implementationFixtureConfig)
			brief.RequiredChecks = []string{"inspect value"}
			a := approveImplementation(t, brief, 30, 1)
			implementationFault(t, f, a, fault)
			switch fault {
			case "unsealed":
				if err := os.Remove(filepath.Join(a.directory(), handoffFile)); err != nil {
					t.Fatal(err)
				}
			case "sealed-index":
				write(t, filepath.Join(a.Checkout, "extra"), "unexpected", 0600)
				git(t, a.Checkout, "add", "extra")
			case "sealed-branch":
				git(t, a.Checkout, "switch", "-c", "wrong-topic")
			case "cookbook":
				write(t, filepath.Join(f.p.personal, "environment"), "changed", 0600)
			}
			out, code, diag := runSandboxCLI(t, f, a.JobID, "run", "--implement")
			if code == 0 || out.Outcome == "ready" {
				t.Fatalf("unexpected success: %+v %s", out, diag)
			}
			calls := jobCalls(t, f, a.JobID)
			if slices.Contains(calls, "turn") || slices.Contains(calls, "native-implement") ||
				fault != "fail-turn-intent" && fault != "withdraw-after-prepare" && len(calls) != 0 {
				t.Fatalf("writer effects after refusal: %v", calls)
			}
			if strings.HasPrefix(fault, "fail-") {
				want := strings.TrimSuffix(strings.TrimPrefix(fault, "fail-"), "-intent")
				if want == "turn" {
					want = "native dispatch"
				} else {
					want = "implementation prepare"
				}
				if !strings.Contains(diag, "persist "+want+" intent") ||
					requireAbsent(filepath.Join(out.EvidenceDir, "implementation-1"), "turn") != nil {
					t.Fatalf("intent failure did not prevent wrapper dispatch: %+v %s", out, diag)
				}
			}
		})
	}
}

func TestImplementationKnownRefusalsReconcileZeroWork(t *testing.T) {
	for _, tc := range []struct {
		fault, boundary string
		nativeSeconds   int64
	}{
		{"auth-refusal", "removed", 0},
		{"collect-refusal", "quiescent_retained", 1},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			f, brief := implementationFixture(t)
			a := approveImplementation(t, brief, 60, 2)
			implementationFault(t, f, a, tc.fault)
			out := requireJobState(t, f, a.JobID, "run", 1, "blocked", tc.boundary, "--implement")
			checkLedger(t, out, 22+tc.nativeSeconds, 60-tc.nativeSeconds, 0)
			inspected := requireJobState(t, f, a.JobID, "status", 0, "blocked", tc.boundary)
			if !reflect.DeepEqual(inspected, out) {
				t.Fatalf("blocked ledger or evidence changed during inspection: %+v", inspected)
			}
		})
	}
}

func TestImplementationStopCanReobserveDamagedRemovalEvidence(t *testing.T) {
	for _, corrupt := range []string{"missing", "malformed", "orphan-marker"} {
		t.Run(corrupt, func(t *testing.T) {
			f, brief := implementationFixture(t)
			a := approveImplementation(t, brief, 30, 1)
			if corrupt == "missing" {
				implementationFault(t, f, a, "scope-blocker")
				requireJobState(t, f, a.JobID, "run", 1, "blocked", "removed", "--implement")
				if err := os.Remove(filepath.Join(a.directory(), jobCleanupFile)); err != nil {
					t.Fatal(err)
				}
			} else {
				requireJobState(t, f, a.JobID, "run", 0, "repair_pending", "quiescent_retained", "--implement")
				if corrupt == "malformed" {
					write(t, filepath.Join(a.directory(), jobCleanupFile), "damaged", 0600)
				} else {
					write(t, filepath.Join(a.directory(), publicationMarker(jobCleanupTemp)), "", 0600)
				}
			}
			out, code, diag := runSandboxCLI(t, f, a.JobID, "status")
			if code == 0 || out.BoundaryState == "quiescent_retained" {
				t.Fatalf("claimed an unverified cleanup disposition: %+v %s", out, diag)
			}
			requireJobState(t, f, a.JobID, "stop", 0, "stopped", "removed")
		})
	}
}

func implementationObservedTurn(t *testing.T, evidence string, attempt int) int64 {
	t.Helper()
	root := filepath.Join(evidence, "implementation-"+strconv.Itoa(attempt))
	var turn implementationTurn
	if err := readJobJSON(filepath.Join(root, "turn"), "turn.json", &turn); err != nil || turn.ElapsedMS == nil {
		t.Fatalf("missing independent native timing: %v", err)
	}
	return 1 + (*turn.ElapsedMS-1)/1000
}

func implementationObservedActive(t *testing.T, evidence string, attempt int) int64 {
	t.Helper()
	root := filepath.Join(evidence, "implementation-"+strconv.Itoa(attempt))
	var collect implementationCollection
	if err := readJobJSON(filepath.Join(root, "collect"), "collected.json", &collect); err != nil || collect.ElapsedMS == nil {
		t.Fatalf("missing independent check timing: %v", err)
	}
	return implementationObservedTurn(t, evidence, attempt) + 1 + (*collect.ElapsedMS-1)/1000
}

func TestImplementationElapsedCharge(t *testing.T) {
	for _, tc := range []struct{ observed, reservation, want int64 }{
		{0, 600, 0}, {1, 600, 1}, {1000, 600, 1}, {1001, 600, 2}, {2801, 600, 3}, {2001, 2, 2},
	} {
		if got := implementationCharge(tc.observed, tc.reservation); got != tc.want {
			t.Errorf("observed %d ms, reservation %d s, charged %d s, want %d s", tc.observed, tc.reservation, got, tc.want)
		}
	}
}

func TestImplementationCookbookOptInAndClosedCheckPlan(t *testing.T) {
	base := "version = 2\nboundary = 'test'\n"
	for _, tc := range []struct {
		name, text     string
		enabled, valid bool
	}{
		{"absent", "", false, true},
		{"disabled", "implementation = false\n", false, true},
		{"empty", "implementation = true\n", true, true},
		{"explicit failure exits", "implementation = true\n[[implementation_checks]]\nname = 'check'\nargv = ['check']\nfailure_exits = []\n", true, true},
		{"missing failure exits", "implementation = true\n[[implementation_checks]]\nname = 'check'\nargv = ['check']\n", false, false},
		{"duplicated names", "implementation = true\n[[implementation_checks]]\nname = 'check'\nargv = ['check']\nfailure_exits = []\n[[implementation_checks]]\nname = 'check'\nargv = ['other']\nfailure_exits = [1]\n", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config, err := parseCookbookConfig([]byte(base + tc.text))
			if (err == nil) != tc.valid {
				t.Fatalf("parse: %v", err)
			}
			if tc.valid {
				_, err := config.resolveImplementationChecks([]string{})
				if (err == nil) != tc.enabled {
					t.Fatalf("resolve: %v", err)
				}
			}
		})
	}
}

func TestImplementationRefusesUnverifiedDestroyAcknowledgement(t *testing.T) {
	f, brief := implementationFixture(t)
	a := approveImplementation(t, brief, 30, 2)
	implementationFault(t, f, a, "lost-stop")
	out := requireJobState(t, f, a.JobID, "run", 1, "ambiguous", "unknown", "--implement")
	if out.Validation != "passed" || out.Candidate == "" || !out.CleanupPending ||
		requireAbsent(filepath.Join(f.base, "separate boundary"), a.JobID) != nil {
		t.Fatalf("lost acknowledgement did not retain a verified candidate and report unknown cleanup: %+v", out)
	}
	implementationFault(t, f, a, "")
	stop := requireJobState(t, f, a.JobID, "stop", 0, "stopped", "removed")
	if stop.Candidate != "" || stop.Validation != "" {
		t.Fatalf("explicit stop asserted implementation validation: %+v", stop)
	}
	requireJobState(t, f, a.JobID, "status", 0, "ambiguous", "removed")
}

func TestImplementationFencesDelayedWriterBeforeChecks(t *testing.T) {
	f, brief := implementationFixture(t)
	a := approveImplementation(t, brief, 30, 2)
	implementationFault(t, f, a, "delayed-writer")
	out := requireJobState(t, f, a.JobID, "run", 0, "repair_pending", "quiescent_retained", "--implement")
	if contents(t, filepath.Join(f.base, "delayed-result-"+a.JobID)) != "fenced" ||
		contents(t, filepath.Join(out.EvidenceDir, "implementation-1", "collect", "check-0001.stdout")) != "intermediate\n" {
		t.Fatal("collection did not fence a delayed writer before checking the candidate")
	}
	requireJobState(t, f, a.JobID, "stop", 0, "stopped", "removed")
	closed := fixtureValue(verifiedRepairUsage(t.Context(), a.directory(), a.JobID))
	if closed.Outcome != "stopped" || !reflect.DeepEqual(closed.Consumption, out.Consumption) ||
		*closed.ValidationCorrections != *out.ValidationCorrections {
		t.Fatalf("verified stopped usage differs from the retained job: %+v", closed)
	}
}

func TestImplementationChargesEachRepairUntilAllowanceIsExhausted(t *testing.T) {
	for _, allowance := range []int64{1, 2} {
		t.Run(strconv.FormatInt(allowance, 10), func(t *testing.T) {
			f, brief := implementationFixture(t)
			a := approveImplementation(t, brief, 60, allowance)
			implementationFault(t, f, a, "second-check-failure")
			first := requireJobState(t, f, a.JobID, "run", 0, "repair_pending", "quiescent_retained", "--implement")
			want, boundary, code := "repair_pending", "quiescent_retained", 0
			if allowance == 1 {
				want, boundary, code = "validation_failed", "removed", 1
			}
			second := requireJobState(t, f, a.JobID, "resume", code, want, boundary)
			if *second.ValidationCorrections != 1 || second.Validation != "check_failed" || second.Candidate == first.Candidate ||
				second.NativeSessionID != first.NativeSessionID || *second.Consumption.Corrections != allowance {
				t.Fatalf("failed correction was not charged once: %+v", second)
			}
			if allowance == 1 {
				before := jobCalls(t, f, a.JobID)
				if _, code, _ := runSandboxCLI(t, f, a.JobID, "resume"); code == 0 ||
					!slices.Equal(before, jobCalls(t, f, a.JobID)) {
					t.Fatal("exhaustion allowed another dispatch")
				}
				return
			}
			third := requireJobState(t, f, a.JobID, "resume", 0, "ready", "removed")
			if *third.ValidationCorrections != 2 || third.Validation != "passed" || third.Candidate == second.Candidate ||
				third.NativeSessionID != first.NativeSessionID {
				t.Fatalf("second correction did not extend the failed candidate: %+v", third)
			}
			spent := implementationObservedActive(t, third.EvidenceDir, 1) +
				implementationObservedActive(t, third.EvidenceDir, 2) + implementationObservedActive(t, third.EvidenceDir, 3)
			checkLedger(t, third, 22+spent, 60-spent, 0)
		})
	}
}
