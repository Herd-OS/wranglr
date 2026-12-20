package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

const fixtureSpec = "# Simulated approval\r\n\nReadiness only.\r\nKeep the final byte"

func readinessFixture(t *testing.T, version, behavior string) (fixture, planningBrief) {
	t.Helper()
	return sandboxFixture(t, version, behavior, "")
}

func sandboxFixture(t *testing.T, version, behavior, extra string) (fixture, planningBrief) {
	t.Helper()
	return sandboxFixtureWithOwner(t, t, version, behavior, extra)
}

func sandboxFixtureWithOwner(t, owner *testing.T, version, behavior, extra string) (fixture, planningBrief) {
	t.Helper()
	f, brief := planningFixtureWithOwner(t, owner, "")
	configOptions, tables, hasTables := strings.Cut(extra, "\n[[")
	f.writeCookbook(t, f.p.personal, "job:"+behavior,
		"stop_inputs = ['environment', 'recipe files/stop settings']\nspec_dir = 'private specs/job plans'\n"+configOptions)
	config := filepath.Join(f.p.personal, "wranglr.toml")
	configText := strings.Replace(contents(t, config), "version = 1", "version = "+version, 1)
	if hasTables {
		configText += "\n[[" + tables
	}
	configText = strings.Replace(configText, `inputs = ["environment"]`, `inputs = ["environment", "recipe files/prepare settings"]`, 1)
	write(t, config, configText, 0600)
	mkdir(t, filepath.Join(f.p.personal, "recipe files"))
	write(t, filepath.Join(f.p.personal, "recipe files", "prepare settings"), "fixture prepare input", 0600)
	write(t, filepath.Join(f.p.personal, "recipe files", "stop settings"), "fixture stop input", 0600)
	write(t, filepath.Join(f.p.personal, "unlisted"), "not part of the verified contract", 0600)
	recipe := filepath.Join(f.p.personal, "recipe")
	write(t, recipe, "#!/bin/sh\nGORACE=atexit_sleep_ms=0 exec "+shellArg(f.tool)+" fixture-job "+shellArg(f.base)+" \"$@\"\n", 0700)
	write(t, filepath.Join(f.base, "live-recipe"), recipe, 0600)
	mkdir(t, filepath.Join(f.base, "separate boundary"))
	write(t, filepath.Join(f.base, "separate boundary", "shared-resource"), "owner infrastructure", 0600)
	owner.Setenv("WRANGLR_SELECTION", "personal")
	expect(t, 0, "Verified personal", "setup")
	// The job CLI must not rely on the calling directory or native Codex env.
	owner.Chdir(f.base)
	owner.Setenv("SSH_AUTH_SOCK", "/unavailable")
	owner.Setenv("CODEX_HOME", filepath.Join(f.base, "live-codex"))
	owner.Setenv("GITHUB_TOKEN", "fixture-must-not-propagate")
	owner.Setenv("OPENAI_API_KEY", "fixture-must-not-propagate")
	owner.Setenv("DOCKER_HOST", "fixture-must-not-propagate")
	liveSkill := filepath.Join(f.base, "live-codex", "plugins", "cache", "wranglr-local", "wranglr", pluginVersion,
		"skills", executionSkillName, "SKILL.md")
	mkdir(t, filepath.Dir(liveSkill))
	write(t, liveSkill, string(fixtureValue(jobPackage.ReadFile(executionSkillDir+"/SKILL.md"))), 0600)
	write(t, filepath.Join(filepath.Dir(liveSkill), "unlisted"), "other installed bytes", 0600)
	write(t, filepath.Join(f.base, "live-skill"), liveSkill, 0600)
	return f, brief
}

func approveReadiness(t *testing.T, brief planningBrief, remaining int64) approvedPlan {
	t.Helper()
	allowed, seconds, corrections := int64(2), int64(30), int64(2)
	if remaining > seconds {
		seconds = remaining + 22
	}
	consumed := seconds - remaining
	brief.Limits = planningLimits{&allowed, &seconds, ""}
	var prepared preparedPlan
	planSuccess(t, brief, &prepared, "prepare")
	writeDraft(t, prepared, fixtureSpec)
	decision := reviewDraft(t, prepared)
	decision.Consumption = planningConsumption{&corrections, &consumed}
	var approved approvedPlan
	planSuccess(t, decision, &approved, "seal", prepared.JobID)
	return approved
}

func callJob(t *testing.T, id string) (jobOutcome, int, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := (cli{in: strings.NewReader(""), out: &stdout, err: &stderr}).run([]string{"job", "run", id})
	var result jobOutcome
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("expected a structured outcome: status %d, stdout %s, stderr %s: %v", code, &stdout, &stderr, err)
	}
	if result.JobID != id {
		t.Fatalf("outcome names wrong job: %+v", result)
	}
	return result, code, stderr.String()
}

func readExecution(t *testing.T, approved approvedPlan) jobExecution {
	t.Helper()
	var result jobExecution
	if err := readJSON(approved.directory(), jobRecordFile, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func writeJobRecord(t *testing.T, dir, name string, record any) {
	t.Helper()
	if err := saveJSON(dir, name, record); err != nil {
		t.Fatal(err)
	}
}

func jobCalls(t *testing.T, f fixture, id string) []string {
	t.Helper()
	var steps []string
	for _, call := range fixtureCalls(t, filepath.Join(f.base, "job-recipe.log")) {
		if call[2] == id {
			steps = append(steps, call[0])
		}
	}
	return steps
}

func TestVersionTwoSetupProofStillUsesVersionOneProtocol(t *testing.T) {
	f, _ := readinessFixture(t, "2", "success")
	var proof verification
	if err := readJSON(f.p.state, "verified.json", &proof); err != nil {
		t.Fatal(err)
	}
	before := contents(t, filepath.Join(f.p.state, "verified.json"))
	calls := fixtureCalls(t, filepath.Join(f.base, "recipe.log"))
	var steps []string
	for _, call := range calls {
		steps = append(steps, call[0])
	}
	if !proof.Proof.complete() || proof.Proof.SessionID != fixtureID || proof.Proof.ResumedID != fixtureID ||
		!slices.Equal(steps, []string{"readiness", "prepare", "start", "resume", "collect", "stop"}) {
		t.Fatalf("v2 setup proof lost v1 behavior: %+v, %v", proof.Proof, steps)
	}
	t.Chdir(f.root)
	expect(t, 0, "Recipe readiness: passed", "doctor")
	expect(t, 0, "", "fork", fixtureID)
	write(t, filepath.Join(f.p.personal, "environment"), "lost-remote", 0600)
	expect(t, 1, "unconfirmed", "setup")
	if contents(t, filepath.Join(f.p.state, "verified.json")) != before {
		t.Fatal("a v2 setup proof without cleanup replaced the verification record")
	}
}

func TestJobReadinessTransfersExactBundleAndPinsInputs(t *testing.T) {
	f, brief := readinessFixture(t, "2", "live-edit")
	approved := approveReadiness(t, brief, 8)
	write(t, filepath.Join(f.root, "private-untracked"), "host-only bytes", 0600)
	mkdir(t, filepath.Dir(approved.Setup.SpecDir))
	write(t, approved.Setup.SpecDir, "host path changed after sealing", 0600)
	// A different host ref and the advanced source base ref cannot alter the bundle.
	git(t, approved.Checkout, "update-ref", "refs/heads/other", approved.BaseID)
	if strings.TrimSpace(git(t, f.root, "rev-parse", brief.PRBaseRef)) == approved.BaseID {
		t.Fatal("fixture source base must be newer than the approved base")
	}
	source := git(t, f.root, "show-ref")
	checkoutBefore := observePlanningGit(t, approved.preparedPlan)
	nativeBefore := fixtureCalls(t, f.codexLog)
	result, code, diagnostics := callJob(t, approved.JobID)
	if code != 0 || result.Outcome != "ready" || result.CleanupPending ||
		result.NativeSessionID != fixtureID || diagnostics != "" {
		t.Fatalf("readiness result %+v status %d: %s", result, code, diagnostics)
	}
	if got := jobCalls(t, f, approved.JobID); !slices.Equal(got, []string{"prepare", "turn", "native-start", "collect", "stop"}) {
		t.Fatalf("expected one fresh turn and confirmed cleanup, got %v", got)
	}
	record := readExecution(t, approved)
	if record.Version != 1 || record.Binding != approved.binding() || record.CookbookAgreement != 2 ||
		record.CLI == "" || record.CLIRevision == "" || record.HostGit == "" ||
		record.TurnLimitSeconds != 8 || record.ElapsedActiveSeconds == nil || *record.ElapsedActiveSeconds != 2 ||
		record.ConsumptionUnreconciled || *record.CarriedConsumption.Corrections != 2 || *record.CarriedConsumption.ActiveSeconds != 22 ||
		record.Prepared == nil || record.Prepared.Codex != fixtureJobCodex || record.Skill.Version != pluginVersion ||
		len(record.Skill.Files) != 2 || len(record.Setup.Files) != 6 ||
		record.CookbookDir != filepath.Join(result.EvidenceDir, "cookbook") {
		t.Fatalf("incomplete final record: %+v", record)
	}
	skillDir := filepath.Join(result.EvidenceDir, "codex", "skills", "wranglr-execution")
	assertAbsent(t, filepath.Join(skillDir, "unlisted"))
	assertAbsent(t, filepath.Join(record.CookbookDir, "unlisted"))
	for _, identity := range record.Skill.Files {
		want := fixtureValue(jobInstruction(executionSkillDir+"/"+identity.Path, false))
		actual := []byte(contents(t, filepath.Join(skillDir, identity.Path)))
		if !bytes.Equal(want, actual) || identity.SHA256 != digestBytes(want) {
			t.Fatalf("staged skill resource %s differs from the package", identity.Path)
		}
	}
	checkLegacyReadinessKeys(t, result.EvidenceDir)
	stdout := contents(t, filepath.Join(result.EvidenceDir, "turn", "stdout"))
	stderr := contents(t, filepath.Join(result.EvidenceDir, "turn", "stderr"))
	if !strings.Contains(stdout, "thread.started") || strings.Contains(stdout, "diagnostics") ||
		!strings.Contains(stderr, "fixture Codex diagnostics\n") || strings.Contains(stderr, "thread.started") {
		t.Fatal("native stdout and diagnostics were not retained independently")
	}
	assertAbsent(t, filepath.Join(f.base, "separate boundary", approved.JobID))
	if contents(t, filepath.Join(f.base, "separate boundary", "shared-resource")) != "owner infrastructure" {
		t.Fatal("cleanup changed shared owner infrastructure")
	}
	if !reflect.DeepEqual(nativeBefore, fixtureCalls(t, f.codexLog)) {
		t.Fatal("job invoked host Codex")
	}
	if observePlanningGit(t, approved.preparedPlan) != checkoutBefore ||
		git(t, approved.Checkout, "symbolic-ref", "HEAD") != approved.branchRef()+"\n" ||
		contents(t, filepath.Join(approved.Checkout, approved.SpecPath)) != fixtureSpec {
		t.Fatal("sealed checkout changed")
	}
	if git(t, f.root, "show-ref") != source {
		t.Fatal("source refs changed")
	}
	if contents(t, filepath.Join(f.root, "private-untracked")) != "host-only bytes" {
		t.Fatal("source working file changed")
	}
	replay, code, diagnostics := callJob(t, approved.JobID)
	if code != 1 || replay.Outcome != "already_attempted" || replay.PriorOutcome != "ready" ||
		!strings.Contains(diagnostics, "no new run started") || len(jobCalls(t, f, approved.JobID)) != 5 {
		t.Fatalf("readiness replay altered execution: %+v status %d: %s", replay, code, diagnostics)
	}
}

func TestJobPreflightRefusesWithoutRecipeEffects(t *testing.T) {
	f, brief := readinessFixture(t, "2", "success")
	run := func(t *testing.T, approved approvedPlan, want string) {
		t.Helper()
		before := fixtureCalls(t, filepath.Join(f.base, "recipe.log"))
		outcome, status, err := callJob(t, approved.JobID)
		if status != 1 || outcome.Outcome != "refused" || !strings.Contains(err, want) {
			t.Fatalf("preflight result %+v status %d: %q, want %q", outcome, status, err, want)
		}
		if len(jobCalls(t, f, approved.JobID)) != 0 || !reflect.DeepEqual(before, fixtureCalls(t, filepath.Join(f.base, "recipe.log"))) {
			t.Fatal("preflight refusal invoked a job operation or readiness")
		}
		assertAbsent(t, filepath.Join(approved.directory(), jobRecordFile))
		assertAbsent(t, filepath.Join(approved.directory(), jobAttemptDir))
	}

	t.Run("pending review", func(t *testing.T) {
		var prepared preparedPlan
		planSuccess(t, brief, &prepared, "prepare")
		writeDraft(t, prepared, fixtureSpec)
		reviewDraft(t, prepared)
		run(t, approvedPlan{preparedPlan: prepared}, "approved handoff is required")
	})
	for _, test := range []struct {
		name, want string
		change     func(*testing.T, approvedPlan) approvedPlan
	}{
		{"partial seal", "seal is incomplete", func(t *testing.T, a approvedPlan) approvedPlan {
			writeJobRecord(t, a.directory(), pendingSeal, a)
			return a
		}},
		{"mismatched handoff", "does not match preparation", func(t *testing.T, a approvedPlan) approvedPlan {
			a.PhaseID = "different phase"
			writeJobRecord(t, a.directory(), handoffFile, a)
			return a
		}},
		{"missing decision", "decision reference", func(t *testing.T, a approvedPlan) approvedPlan {
			a.Approval.Decision = ""
			writeJobRecord(t, a.directory(), handoffFile, a)
			return a
		}},
		{"wrong approval binding", "approval binding does not match", func(t *testing.T, a approvedPlan) approvedPlan {
			a.Approval.Binding.JobID = "plan-unrelated"
			writeJobRecord(t, a.directory(), handoffFile, a)
			return a
		}},
		{"unknown consumption", "known nonnegative", func(t *testing.T, a approvedPlan) approvedPlan {
			a.Approval.Consumption.Corrections = nil
			writeJobRecord(t, a.directory(), handoffFile, a)
			return a
		}},
		{"unknown limit field", "unknown field", func(t *testing.T, a approvedPlan) approvedPlan {
			file := filepath.Join(a.directory(), "prepared.json")
			write(t, file, strings.Replace(contents(t, file), "\"active_seconds\":30", "\"active_seconds\":30,\"unknown\":0", 1), 0600)
			return a
		}},
		{"missing limits", "missing persisted", func(t *testing.T, a approvedPlan) approvedPlan {
			a.Limits.ActiveSeconds = nil
			writeJobRecord(t, a.directory(), "prepared.json", a.preparedPlan)
			return a
		}},
		{"negative consumption", "known nonnegative", func(t *testing.T, a approvedPlan) approvedPlan {
			negative := int64(-1)
			a.Approval.Consumption.ActiveSeconds = &negative
			writeJobRecord(t, a.directory(), handoffFile, a)
			return a
		}},
		{"over limit", "consumption exceeds", func(t *testing.T, a approvedPlan) approvedPlan {
			excess := int64(3)
			a.Approval.Consumption.Corrections = &excess
			writeJobRecord(t, a.directory(), handoffFile, a)
			return a
		}},
		{"exhausted", "no remaining active time", func(t *testing.T, a approvedPlan) approvedPlan {
			a.Approval.Consumption.ActiveSeconds = a.Limits.ActiveSeconds
			writeJobRecord(t, a.directory(), handoffFile, a)
			return a
		}},
		{"changed ref", "topic branch must point", func(t *testing.T, a approvedPlan) approvedPlan {
			git(t, a.Checkout, "update-ref", a.branchRef(), a.BaseID)
			return a
		}},
		{"symbolic topic", "must be a direct ref", func(t *testing.T, a approvedPlan) approvedPlan {
			git(t, a.Checkout, "update-ref", "refs/heads/elsewhere", a.CommitID)
			git(t, a.Checkout, "symbolic-ref", a.branchRef(), "refs/heads/elsewhere")
			return a
		}},
		{"wrong HEAD", "recorded topic branch", func(t *testing.T, a approvedPlan) approvedPlan {
			git(t, a.Checkout, "switch", "-q", "--detach", a.CommitID)
			return a
		}},
		{"ignored edit", "including ignored files", func(t *testing.T, a approvedPlan) approvedPlan {
			write(t, filepath.Join(a.Checkout, "secret.ignored"), "private ignored data", 0600)
			return a
		}},
		{"changed index", "index differs", func(t *testing.T, a approvedPlan) approvedPlan {
			git(t, a.Checkout, "update-index", "--assume-unchanged", "tracked")
			return a
		}},
		{"unexpected Git metadata", "unexpected Git metadata", func(t *testing.T, a approvedPlan) approvedPlan {
			write(t, filepath.Join(a.Checkout, ".git", "objects", "info", "alternates"), "/unavailable\n", 0600)
			return a
		}},
		{"unsafe spec path", "must be relative", func(t *testing.T, a approvedPlan) approvedPlan {
			a.SpecPath = "../" + a.SpecFilename
			a.Approval.Binding.SpecPath = a.SpecPath
			writeJobRecord(t, a.directory(), "prepared.json", a.preparedPlan)
			writeJobRecord(t, a.directory(), handoffFile, a)
			return a
		}},
		{"wrong source", "approved source Git root is unavailable", func(t *testing.T, a approvedPlan) approvedPlan {
			a.Source = filepath.Join(f.base, "wrong source")
			mkdir(t, a.Source)
			writeJobRecord(t, a.directory(), "prepared.json", a.preparedPlan)
			writeJobRecord(t, a.directory(), handoffFile, a)
			return a
		}},
		{"changed sealed blob", "approved raw bytes", func(t *testing.T, a approvedPlan) approvedPlan {
			write(t, filepath.Join(a.Checkout, a.SpecPath), "edited spec", 0600)
			git(t, a.Checkout, "add", "--", a.SpecPath)
			return replaceApprovedCommit(t, a, a.BaseID)
		}},
		{"changed sealed tree", "only the recorded spec path", func(t *testing.T, a approvedPlan) approvedPlan {
			write(t, filepath.Join(a.Checkout, "tracked"), "unapproved project change", 0600)
			git(t, a.Checkout, "add", "tracked")
			return replaceApprovedCommit(t, a, a.BaseID)
		}},
		{"changed approved parent", "sole parent", func(t *testing.T, a approvedPlan) approvedPlan {
			parent := strings.TrimSpace(git(t, a.Checkout, "rev-parse", a.BaseID+"^"))
			return replaceApprovedCommit(t, a, parent)
		}},
		{"stale setup", "reverify", func(t *testing.T, a approvedPlan) approvedPlan {
			path := filepath.Join(f.p.personal, "environment")
			previous := contents(t, path)
			write(t, path, "edited cookbook input", 0600)
			t.Cleanup(func() { write(t, path, previous, 0600) })
			return a
		}},
		{"selected proof changed", "differs from the approved handoff", func(t *testing.T, a approvedPlan) approvedPlan {
			var record verification
			fixtureOK(readJSON(f.p.state, "verified.json", &record))
			previous := record
			record.Proof.ID = "setup-other-success"
			writeJobRecord(t, f.p.state, "verified.json", record)
			t.Cleanup(func() { writeJobRecord(t, f.p.state, "verified.json", previous) })
			return a
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			run(t, test.change(t, approveReadiness(t, brief, 8)), test.want)
		})
	}

	t.Run("version one", func(t *testing.T) {
		legacy, brief := readinessFixture(t, "1", "success")
		approved := approveReadiness(t, brief, 8)
		before := fixtureCalls(t, filepath.Join(legacy.base, "recipe.log"))
		outcome, code, err := callJob(t, approved.JobID)
		if code != 1 || outcome.Outcome != "refused" || !strings.Contains(err, "requires a verified version = 2") ||
			!reflect.DeepEqual(before, fixtureCalls(t, filepath.Join(legacy.base, "recipe.log"))) {
			t.Fatalf("legacy cookbook admitted a job: %+v status %d: %s", outcome, code, err)
		}
	})
}

func replaceApprovedCommit(t *testing.T, a approvedPlan, parent string) approvedPlan {
	t.Helper()
	g := a.git()
	tree := strings.TrimSpace(fixtureValue(g.output("write-tree")))
	a.CommitID = strings.TrimSpace(fixtureValue(g.input("", a.GitIdentity.environment(), "commit-tree", tree, "-p", parent, "-m", "fixture substitution")))
	git(t, a.Checkout, "reset", "--hard", a.CommitID)
	writeJobRecord(t, a.directory(), handoffFile, a)
	return a
}

func TestJobRechecksAfterFrozenReadiness(t *testing.T) {
	for _, behavior := range []string{"remove-staged-bundle", "replace-staged-skill", "replace-staged-recipe",
		"edit-live-during-readiness", "edit-sealed-checkout-during-readiness"} {
		t.Run(behavior, func(t *testing.T) {
			f, brief := readinessFixture(t, "2", behavior)
			approved := approveReadiness(t, brief, 8)
			r, code, diagnostics := callJob(t, approved.JobID)
			if code != 1 || r.Outcome != "refused" || len(jobCalls(t, f, approved.JobID)) != 0 {
				t.Fatalf("changed staged or live input admitted prepare: %+v status %d: %s", r, code, diagnostics)
			}
			assertAbsent(t, filepath.Join(approved.directory(), jobRecordFile))
			assertAbsent(t, filepath.Join(approved.directory(), jobAttemptDir))
		})
	}
}

func TestJobFailuresRetainEvidenceAndNeverStartAgain(t *testing.T) {
	for _, test := range []struct {
		behavior, step, outcome, diagnostic string
		started, cleanupPending, turnTimed  bool
	}{
		{"partial-prepare", "prepare", "failed", "exit status 7", false, false, false},
		{"wrong-prepare", "prepare", "ambiguous", "exact approved Git binding", false, false, false},
		{"wrong-prepare-parent", "prepare", "ambiguous", "exact approved Git binding", false, false, false},
		{"wrong-prepare-job", "prepare", "ambiguous", "exact approved Git binding", false, false, false},
		{"ordinary-host", "prepare", "ambiguous", "independent boundary checkout", false, false, false},
		{"old-version", "prepare", "failed", "upgrade sandbox Codex", false, false, false},
		{"wrong-skill", "prepare", "ambiguous", "pinned execution skill", false, false, false},
		{"missing-skill", "prepare", "ambiguous", "pinned execution skill", false, false, false},
		{"change-working-tree", "turn", "failed", "exit status 8", false, false, false},
		{"nonzero", "turn", "failed", "exit status 7", true, false, false},
		{"wrong-turn-observation", "turn", "ambiguous", "facts, process status or active time", true, false, false},
		{"native-exit-mismatch", "turn", "ambiguous", "facts, process status or active time", true, false, false},
		{"over-time", "turn", "ambiguous", "facts, process status or active time", true, false, false},
		{"impossible-time", "turn", "ambiguous", "facts, process status or active time", true, false, false},
		{"malformed-event", "turn", "failed", "invalid native Codex JSONL", true, false, false},
		{"incomplete-events", "turn", "failed", "missing completed Codex turn", true, false, false},
		{"failed-event", "turn", "failed", "Codex turn failed", true, false, false},
		{"duplicate-turn", "turn", "failed", "expected one Codex turn", true, false, false},
		{"duplicate-event-type", "turn", "failed", "invalid native Codex JSONL", true, false, false},
		{"uppercase-event-type", "turn", "failed", "invalid native Codex JSONL", true, false, false},
		{"invalid-root", "turn", "failed", "invalid or duplicate root session ID", true, false, false},
		{"duplicate-root", "turn", "failed", "invalid or duplicate root session ID", true, false, false},
		{"missing-result", "turn", "failed", "result.json", true, false, false},
		{"open-result", "turn", "failed", "unknown field", true, false, false},
		{"duplicate-result", "turn", "failed", "duplicate JSON key", true, false, false},
		{"uppercase-result", "turn", "failed", "unknown field", true, false, false},
		{"wrong-result", "turn", "ambiguous", "pinned skill marker", true, false, false},
		{"wrong-collect", "collect", "ambiguous", "same checkout", true, false, false},
		{"edit-during-turn", "collect", "ambiguous", "clean Git binding", true, false, false},
		{"wrong-collect-result", "collect", "ambiguous", "readiness result", true, false, false},
		{"uppercase-collected-result", "collect", "failed", "unknown field", true, false, false},
		{"wrong-stop", "stop", "ambiguous", "exact job's resources", true, true, false},
		{"not-quiescent", "stop", "ambiguous", "exact job's resources", true, true, false},
		{"resources-not-removed", "stop", "ambiguous", "exact job's resources", true, true, false},
		{"lost-transport", "turn", "ambiguous", "cleanup unconfirmed", true, true, false},
		{"timeout", "turn", "failed", "deadline exceeded", true, false, true},
		{"unreachable-timeout", "turn", "ambiguous", "cleanup unconfirmed", true, true, true},
	} {
		t.Run(test.behavior, func(t *testing.T) {
			f, brief := readinessFixture(t, "2", test.behavior)
			limit := int64(8)
			if test.turnTimed {
				limit = 1
			}
			approved := approveReadiness(t, brief, limit)
			result, code, diagnostics := callJob(t, approved.JobID)
			if code != 1 || result.Outcome != test.outcome || result.FailedStep != test.step ||
				result.CleanupPending != test.cleanupPending || !strings.Contains(diagnostics, test.diagnostic) {
				t.Fatalf("result %+v status %d: %s, expected %+v", result, code, diagnostics, test)
			}
			record := readExecution(t, approved)
			steps := jobCalls(t, f, approved.JobID)
			want := []string{"prepare"}
			if test.step != "prepare" {
				want = append(want, "turn")
			}
			if test.started {
				want = append(want, "native-start")
			}
			if test.step == "collect" || test.step == "stop" {
				want = append(want, "collect")
			}
			want = append(want, "stop")
			cleanup, err := record.readCleanup(approved.directory())
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(steps, want) || !reflect.DeepEqual(record.summary(cleanup), result) {
				t.Fatalf("unexpected steps %v (want %v) or saved outcome %+v", steps, want, record.jobRecordedOutcome)
			}
			if test.started && test.behavior != "invalid-root" && record.NativeSessionID != fixtureID {
				t.Fatal("valid observed root ID was lost")
			}
			if test.behavior == "invalid-root" && record.NativeSessionID != "" {
				t.Fatal("invalid root session ID became evidence")
			}
			remote := filepath.Join(f.base, "separate boundary", approved.JobID)
			if !test.cleanupPending {
				assertAbsent(t, remote)
			} else if test.behavior == "lost-transport" || test.behavior == "unreachable-timeout" {
				if _, err := os.Stat(filepath.Join(remote, "detached-execution")); err != nil {
					t.Fatalf("fixture must retain boundary state beyond failed transport: %v", err)
				}
			}
			if test.turnTimed {
				var process jobProcessStatus
				if err := readJSON(filepath.Join(result.EvidenceDir, "turn"), "exit.json", &process); err != nil ||
					!process.Started || process.Exit != nil || !process.TimedOut || !record.ConsumptionUnreconciled ||
					record.TurnLimitSeconds != limit || record.ElapsedActiveSeconds != nil {
					t.Fatalf("timeout lost partial evidence or reserved budget: %+v, %+v, %v", process, record, err)
				}
			}
			if test.behavior == "nonzero" {
				process := jobExitStatus(t, result.EvidenceDir, "turn")
				if !process.Started || process.Exit == nil || *process.Exit != 7 || process.TimedOut || process.Interrupted {
					t.Fatalf("normal nonzero status was lost: %+v", process)
				}
			}
			replay, code, replayDiagnostics := callJob(t, approved.JobID)
			if code != 1 || replay.Outcome != "already_attempted" || replay.PriorOutcome != result.Outcome ||
				!slices.Equal(steps, jobCalls(t, f, approved.JobID)) {
				t.Fatalf("repeat altered a failed attempt: %+v %d", replay, code)
			}
			if test.outcome == "ambiguous" && (!strings.Contains(replayDiagnostics, approved.Setup.Boundary) ||
				!strings.Contains(replayDiagnostics, approved.Setup.Cookbook)) {
				t.Fatalf("ambiguous replay lost its recorded boundary: %s", replayDiagnostics)
			}
		})
	}
}

func TestJobGuardRejectsContentionAndLauncherLoss(t *testing.T) {
	f, brief := readinessFixture(t, "2", "hold-native")
	approved := approveReadiness(t, brief, 20)
	cmd, stdout, stderr, release := startFixtureJob(t, f, approved, "native")
	waitFixtureJobStep(t, f, approved, "native")
	record := readExecution(t, approved)
	if record.Stage != "turn" || !record.CleanupPending || !record.ConsumptionUnreconciled ||
		record.TurnLimitSeconds != 20 || *record.CarriedConsumption.ActiveSeconds != 10 {
		t.Fatalf("turn started without a durable bounded intent: %+v", record)
	}
	result, code, diagnostics := callJob(t, approved.JobID)
	if code != 1 || result.Outcome != "busy" || !strings.Contains(diagnostics, "busy") {
		t.Fatalf("concurrent job was admitted: %+v status %d: %s", result, code, diagnostics)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	var exited *exec.ExitError
	if err := cmd.Wait(); !errors.As(err, &exited) || stdout.Len() != 0 {
		t.Fatalf("launcher did not die at intent: %v %s %s", err, stdout, stderr)
	}
	result, code, diagnostics = callJob(t, approved.JobID)
	if code != 1 || result.PriorOutcome != "pending" || !result.CleanupPending || result.NativeSessionID != fixtureID ||
		result.FailedStep != "turn" || !strings.Contains(diagnostics, "no new run started") ||
		!strings.Contains(diagnostics, approved.Setup.Boundary) || !strings.Contains(diagnostics, approved.Setup.Cookbook) {
		t.Fatalf("released lock erased the durable blocker: %+v status %d: %s", result, code, diagnostics)
	}
	assertAbsent(t, filepath.Join(result.EvidenceDir, "turn", "exit.json"))
	if _, err := os.Stat(filepath.Join(f.base, "separate boundary", approved.JobID, "detached-execution")); err != nil {
		t.Fatalf("launcher loss did not preserve independent boundary state: %v", err)
	}
	write(t, release, "", 0600)
	waitFor(t, func() bool { return slices.Contains(jobCalls(t, f, approved.JobID), "wrapper-returned") })
	if steps := jobCalls(t, f, approved.JobID); !slices.Equal(steps, []string{"prepare", "turn", "native-start", "wrapper-returned"}) {
		t.Fatalf("a second invocation attempted an effect: %v", steps)
	}
}

func TestJobOrphanedOrUnreadableExecutionStateBlocks(t *testing.T) {
	f, brief := readinessFixture(t, "2", "success")
	for _, name := range []string{jobAttemptDir, jobRecordFile, ".execution-orphan"} {
		t.Run(name, func(t *testing.T) {
			approved := approveReadiness(t, brief, 8)
			write(t, filepath.Join(approved.directory(), name), "indeterminate", 0600)
			r, code, diagnostics := callJob(t, approved.JobID)
			if code != 1 || r.Outcome != "blocked" || !r.CleanupPending ||
				!strings.Contains(diagnostics, "no new run started") || len(jobCalls(t, f, approved.JobID)) != 0 {
				t.Fatalf("orphaned state admitted effects: %+v status %d: %s", r, code, diagnostics)
			}
		})
	}
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("fixture did not reach the expected state")
}

func TestJobIntentWriteFailurePreventsCorrespondingEffect(t *testing.T) {
	for _, step := range []string{"prepare", "turn"} {
		t.Run(step, func(t *testing.T) {
			f, brief := readinessFixture(t, "2", "fail-"+step+"-intent")
			approved := approveReadiness(t, brief, 8)
			r, code, diagnostics := callJob(t, approved.JobID)
			if code != 1 || !strings.Contains(diagnostics, "persist "+step+" intent") {
				t.Fatalf("failed intent not reported: %+v status %d: %s", r, code, diagnostics)
			}
			var expected []string
			if step == "turn" {
				expected = []string{"prepare", "stop"}
				if r.Outcome != "failed" || r.CleanupPending {
					t.Fatalf("turn intent failure did not complete cleanup: %+v", r)
				}
			}
			if steps := jobCalls(t, f, approved.JobID); !slices.Equal(steps, expected) {
				t.Fatalf("intent failure allowed an effect: %v, expected %v", steps, expected)
			}
			assertAbsent(t, filepath.Join(r.EvidenceDir, step))
			assertAbsent(t, filepath.Join(f.base, "separate boundary", approved.JobID))
		})
	}
}

func TestJobRefusesChangedStagedSkillBeforeNativeStart(t *testing.T) {
	f, brief := readinessFixture(t, "2", "replace-staged-skill-after-prepare")
	approved := approveReadiness(t, brief, 8)
	r, code, diagnostics := callJob(t, approved.JobID)
	if code != 1 || r.FailedStep != "turn" || r.CleanupPending || !strings.Contains(diagnostics, "staged input") {
		t.Fatalf("changed skill did not prevent turn or permitted lost cleanup: %+v status %d: %s", r, code, diagnostics)
	}
	if steps := jobCalls(t, f, approved.JobID); !slices.Equal(steps, []string{"prepare", "stop"}) {
		t.Fatalf("incorrect effects after staged skill changed: %v", steps)
	}
	record := readExecution(t, approved)
	if record.TurnLimitSeconds != 0 || record.ConsumptionUnreconciled {
		t.Fatalf("a pre-turn refusal charged the budget: %+v", record)
	}
}

func TestJobAllocationAlsoCapsAtThreeMinutes(t *testing.T) {
	f, brief := readinessFixture(t, "2", "success")
	approved := approveReadiness(t, brief, 420)
	r, code, diagnostics := callJob(t, approved.JobID)
	if code != 0 {
		t.Fatalf("large remaining budget did not run within the operation cap: %+v status %d: %s", r, code, diagnostics)
	}
	var request jobRequest
	if err := readJSON(filepath.Join(r.EvidenceDir, "turn"), "invocation.json", &request); err != nil {
		t.Fatal(err)
	}
	if record := readExecution(t, approved); record.TurnLimitSeconds != 180 || request.Seconds != 180 ||
		*record.CarriedConsumption.ActiveSeconds != 22 || len(jobCalls(t, f, approved.JobID)) != 5 {
		t.Fatalf("retained allocation %d and requested allocation %d must both be 180", record.TurnLimitSeconds, request.Seconds)
	}
}

func TestJobGuardIsSharedAndHeldThroughStop(t *testing.T) {
	f, brief := readinessFixture(t, "2", "hold-stop")
	first := approveReadiness(t, brief, 8)
	other := approveReadiness(t, brief, 8)
	write(t, filepath.Join(f.base, "hold-stop-"+first.JobID), "", 0600)
	cmd, stdout, stderr, release := startFixtureJob(t, f, first, "stop")
	waitFixtureJobStep(t, f, first, "stop")
	planFails(t, nil, "busy", "review", first.JobID)
	planFails(t, nil, "busy", "seal", first.JobID)
	r, code, diagnostics := callJob(t, first.JobID)
	if code != 1 || r.Outcome != "busy" || !strings.Contains(diagnostics, "busy") {
		t.Fatalf("same job was admitted during stop: %+v status %d: %s", r, code, diagnostics)
	}
	r, code, diagnostics = callJob(t, other.JobID)
	if code != 0 || r.Outcome != "ready" {
		t.Fatalf("different job blocked by shared project lock: %+v status %d: %s", r, code, diagnostics)
	}
	write(t, release, "", 0600)
	if err := cmd.Wait(); err != nil {
		t.Fatalf("blocked stop did not complete: %v %s %s", err, stdout, stderr)
	}
	if steps := jobCalls(t, f, first.JobID); !slices.Equal(steps, []string{"prepare", "turn", "native-start", "collect", "stop"}) {
		t.Fatalf("unexpected effects while stop held the job lock: %v", steps)
	}
	r, code, _ = callJob(t, first.JobID)
	if code != 1 || r.PriorOutcome != "ready" {
		t.Fatalf("first job did not record cleanup: %+v status %d", r, code)
	}
}

func TestJobInterruptionStillStopsAndPreservesNativeEvidence(t *testing.T) {
	f, brief := readinessFixture(t, "2", "hold-native")
	approved := approveReadiness(t, brief, 20)
	cmd, stdout, stderr, _ := startFixtureJob(t, f, approved, "native")
	waitFixtureJobStep(t, f, approved, "native")
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	var exit *exec.ExitError
	if err := cmd.Wait(); !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("interrupted launcher did not return a structured failure: %v %s %s", err, stdout, stderr)
	}
	record := readExecution(t, approved)
	var reported jobOutcome
	if err := json.Unmarshal(stdout.Bytes(), &reported); err != nil || reported.Outcome != record.Outcome ||
		reported.NativeSessionID != record.NativeSessionID || reported.BoundaryState != "removed" {
		t.Fatalf("interrupt outcome differs from the saved record: %s %v", stdout, err)
	}
	process := jobExitStatus(t, record.EvidenceDir, "turn")
	if record.Outcome != "failed" || record.CleanupPending || record.NativeSessionID != fixtureID ||
		!record.ConsumptionUnreconciled || !process.Interrupted || process.TimedOut || process.Exit != nil {
		t.Fatalf("interrupt lost cleanup, timing or native evidence: %+v %+v", record, process)
	}
	if steps := jobCalls(t, f, approved.JobID); !slices.Equal(steps, []string{"prepare", "turn", "native-start", "stop"}) {
		t.Fatalf("interrupt allowed another effect or skipped stop: %v", steps)
	}
	assertAbsent(t, filepath.Join(f.base, "separate boundary", approved.JobID))
}

func TestJobInconsistentExecutionRecordBlocksReplay(t *testing.T) {
	f, brief := readinessFixture(t, "2", "success")
	approved := approveReadiness(t, brief, 8)
	evidence := filepath.Join(approved.directory(), jobAttemptDir)
	mkdir(t, evidence)
	writeJobRecord(t, approved.directory(), jobRecordFile, jobExecution{
		Version: 1, jobRecordedOutcome: jobRecordedOutcome{JobID: approved.JobID, Outcome: "pending", EvidenceDir: evidence},
		Binding: approved.binding(), CookbookAgreement: 2, Stage: "turn",
	})
	r, code, diagnostics := callJob(t, approved.JobID)
	if code != 1 || r.Outcome != "blocked" || !strings.Contains(diagnostics, "inconsistent execution record") ||
		len(jobCalls(t, f, approved.JobID)) != 0 {
		t.Fatalf("contradictory pending state admitted a replay: %+v status %d: %s", r, code, diagnostics)
	}
}

func jobExitStatus(t *testing.T, evidence, operation string) jobProcessStatus {
	t.Helper()
	var status jobProcessStatus
	if err := readJSON(filepath.Join(evidence, operation), "exit.json", &status); err != nil {
		t.Fatal(err)
	}
	return status
}

func startFixtureJob(t *testing.T, f fixture, approved approvedPlan, step string) (*exec.Cmd, *bytes.Buffer, *bytes.Buffer, string) {
	t.Helper()
	cmd := exec.Command(f.tool, "fixture-cli", "job", "run", approved.JobID)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	release := filepath.Join(f.base, "release-"+step+"-"+approved.JobID)
	t.Cleanup(func() {
		_ = os.WriteFile(release, nil, 0600)
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	return cmd, &stdout, &stderr, release
}

func waitFixtureJobStep(t *testing.T, f fixture, approved approvedPlan, step string) {
	t.Helper()
	waitFor(t, func() bool {
		_, err := os.Stat(filepath.Join(f.base, step+"-entered-"+approved.JobID))
		return err == nil
	})
}
