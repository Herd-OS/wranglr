package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func checkpointFixture(t *testing.T) (fixture, planningBrief) {
	t.Helper()
	return sandboxFixture(t, "2", "success", "checkpoint_resume = true\n")
}

func runSandboxCLI(t *testing.T, f fixture, id, command string, extra ...string) (jobOutcome, int, string) {
	t.Helper()
	cmd := exec.Command(f.tool, append([]string{"fixture-cli", "job", command, id}, extra...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	return sandboxCLIResult(t, id, data, stderr.String(), err)
}

func sandboxCLIResult(t *testing.T, id string, data []byte, stderr string, err error) (jobOutcome, int, string) {
	t.Helper()
	code := 0
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatal(err)
		}
		code = exit.ExitCode()
	}
	var result jobOutcome
	if err := decodeJobJSON(data, &result); err != nil || result.JobID != id {
		t.Fatalf("bad CLI summary %q %v, stderr %s", data, err, stderr)
	}
	return result, code, stderr
}

func requireJobState(t *testing.T, f fixture, id, command string, code int, state, boundary string, extra ...string) jobOutcome {
	t.Helper()
	out, actual, diag := runSandboxCLI(t, f, id, command, extra...)
	if actual != code || out.Outcome != state || out.BoundaryState != boundary {
		t.Fatalf("%s outcome %+v, exit %d, stderr %q; want %s, %s, exit %d", command, out, actual, diag, state, boundary, code)
	}
	return out
}

func checkLedger(t *testing.T, out jobOutcome, active, remaining, reserve int64) {
	t.Helper()
	if out.Consumption == nil || out.Consumption.Corrections == nil || *out.Consumption.Corrections != 2 ||
		out.ReservedSeconds != reserve {
		t.Fatalf("incorrect ledger %+v", out)
	}
	if active < 0 {
		if out.Consumption.ActiveSeconds != nil || out.RemainingSeconds != nil {
			t.Fatalf("unknown consumption was reconciled: %+v", out)
		}
	} else if out.Consumption.ActiveSeconds == nil || *out.Consumption.ActiveSeconds != active ||
		out.RemainingSeconds == nil || *out.RemainingSeconds != remaining {
		t.Fatalf("incorrect active/remaining: %+v; want %d and %d", out, active, remaining)
	}
}

func TestCheckpointSeparateInvocationsAndExactContext(t *testing.T) {
	f, brief := checkpointFixture(t)
	job := approveReadiness(t, brief, 8)
	before := observePlanningGit(t, job.preparedPlan)
	boundary := filepath.Join(f.base, "separate boundary", job.JobID)
	readinessLog := filepath.Join(f.base, "recipe.log")
	beforeUnused := fixtureCalls(t, readinessLog)
	requireJobState(t, f, job.JobID, "status", 0, "unused", "no_execution")
	requireJobState(t, f, job.JobID, "stop", 0, "unused", "no_execution")
	if !reflect.DeepEqual(beforeUnused, fixtureCalls(t, readinessLog)) {
		t.Fatal("unused status or stop ran readiness")
	}
	assertAbsent(t, filepath.Join(job.directory(), jobRecordFile))
	fault := filepath.Join(f.base, "fault-"+job.JobID)
	write(t, fault, "retained-delayed", 0600)
	start := requireJobState(t, f, job.JobID, "run", 0, "paused", "quiescent_retained", "--checkpoint")
	assertAbsent(t, filepath.Join(boundary, "isolated-auth-placeholder"))
	checkLedger(t, start, 23, 7, 0)
	record := readExecution(t, job)
	oldRoot := contents(t, filepath.Join(boundary, "saved-root.json"))
	if !strings.Contains(oldRoot, record.Checkpoint.Challenge) || record.NativeSessionID != fixtureID {
		t.Fatalf("saved checkpoint did not observe the root and challenge")
	}
	if head := git(t, filepath.Join(boundary, "boundary checkout"), "rev-parse", "HEAD"); head != job.CommitID+"\n" {
		t.Fatal("checkpoint used another head")
	}
	wantStart := []string{"prepare", "turn", "native-checkpoint", "collect", "stop"}
	if calls := jobCalls(t, f, job.JobID); !slices.Equal(calls, wantStart) {
		t.Fatalf("unexpected start calls %v", calls)
	}
	beforeStatus := fixtureCalls(t, readinessLog)
	executionPath := filepath.Join(job.directory(), jobRecordFile)
	savedExecution := contents(t, executionPath)
	paused := requireJobState(t, f, job.JobID, "status", 0, "paused", "quiescent_retained")
	checkLedger(t, paused, 23, 7, 0)
	if calls := jobCalls(t, f, job.JobID); !slices.Equal(calls, wantStart) ||
		!reflect.DeepEqual(beforeStatus, fixtureCalls(t, readinessLog)) || contents(t, executionPath) != savedExecution {
		t.Fatalf("status invoked a recipe or changed durable state: %v", calls)
	}
	write(t, filepath.Join(f.base, "release-delayed-"+job.JobID), "", 0600)
	observation := filepath.Join(f.base, "delayed-result-"+job.JobID)
	if !waitForFile(observation) || contents(t, observation) != "fenced" {
		t.Fatal("retain did not fence delayed checkpoint attempt 1")
	}
	write(t, fault, "track-readiness", 0600)
	time.Sleep(time.Second) // Separate human wait from subsecond native elapsed time.
	// A frozen resume works with the source setup and plugin cache changed.
	write(t, filepath.Join(f.p.personal, "recipe"), "replacement", 0600)
	write(t, filepath.Join(f.p.state, "verified.json"), "unrelated setup", 0600)
	write(t, strings.TrimSpace(contents(t, filepath.Join(f.base, "live-skill"))), "unrelated plugin", 0600)
	// Supply the pre-contract wire record directly, independent of today's
	// jobSkill encoder. Digests are from the development package without
	// the opt-in review resolution supplement.
	const frozenSkill = `{"plugin":"wranglr@wranglr-local","plugin_version":"0.1.0","name":"wranglr-execution",
 "manifest_sha256":"d303ca9ae2096c81feb2deafc4a1fdfb92ae112f40216ed83aa5534837a5fc85",
 "files":[{"path":"SKILL.md","sha256":"073b4f042b55df56661d5bb04a400d72b87c53feee55d2247c5b46d9cb590d59"},
 {"path":"agents/openai.yaml","sha256":"a1499d95abd8447558c535fe5554adcc3c9b988a0a39264a6283d430effe1e94"}]}`
	var wire map[string]json.RawMessage
	fixtureOK(json.Unmarshal([]byte(savedExecution), &wire))
	wire["skill"] = json.RawMessage(frozenSkill)
	write(t, executionPath, string(fixtureValue(json.Marshal(wire))), 0600)
	liveRoot := filepath.Join(os.Getenv("CODEX_HOME"), "plugins/cache/wranglr-local/wranglr", pluginVersion)
	write(t, filepath.Join(liveRoot, compatibilityFile), "invalid refreshed host contract", 0600)
	finish := requireJobState(t, f, job.JobID, "resume", 0, "completed", "removed")
	checkLedger(t, finish, 24, 6, 0)
	wantReadiness := append(beforeStatus, []string{"readiness", filepath.Join(start.EvidenceDir, "cookbook")})
	if !reflect.DeepEqual(wantReadiness, fixtureCalls(t, readinessLog)) {
		t.Fatal("resume did not run exactly one readiness check from the frozen cookbook")
	}
	if finish.NativeSessionID != start.NativeSessionID || finish.LastAttempt != 2 || finish.AttemptKind != "resume" {
		t.Fatalf("wrong continuation summary %+v", finish)
	}
	var resume jobRequest
	if err := readJobJSON(filepath.Join(record.attemptPath(2), "turn"), "invocation.json", &resume); err != nil {
		t.Fatal(err)
	}
	if resume.Seconds != 7 || resume.Context == nil || *resume.Context != record.Checkpoint.Context || resume.SessionID != fixtureID ||
		strings.Contains(resume.Prompt, record.Checkpoint.Challenge) || resume.Integrity != record.Checkpoint.Integrity {
		t.Fatalf("continuation was not bound to the original state and budget: %+v", resume)
	}
	requireJobState(t, f, job.JobID, "status", 0, "completed", "removed")
	requireJobState(t, f, job.JobID, "stop", 0, "completed", "removed")
	requireJobState(t, f, job.JobID, "resume", 1, "completed", "removed")
	if got := jobCalls(t, f, job.JobID); !slices.Equal(got, append(wantStart, "stop", "turn", "native-resume", "collect", "stop")) {
		t.Fatalf("continuation or cleanup was replayed: %v", got)
	}
	assertAbsent(t, boundary)
	if observePlanningGit(t, job.preparedPlan) != before {
		t.Fatal("checkpoint modified the approved host checkout")
	}
}

func TestCheckpointParallelTurnsAndOwnedCleanup(t *testing.T) {
	f, brief := checkpointFixture(t)
	a := approveReadiness(t, brief, 32)
	brief.TopicBranch = "feat/peer-checkpoint"
	b := approveReadiness(t, brief, 28)
	shared := filepath.Join(f.base, "separate boundary", "shared-resource")
	sentinel := checkpointFileInfo(t, shared)
	checkSentinel := func() {
		t.Helper()
		if !os.SameFile(sentinel, checkpointFileInfo(t, shared)) || contents(t, shared) != "owner infrastructure" {
			t.Fatal("job cleanup changed the fixture-owned shared resource")
		}
	}

	const rootA = fixtureID
	const rootB = "22222222-3333-4444-5555-666666666666"
	// Keep the CLI context alive while failure cleanup releases and reaps the gates.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	aDir, releaseA, finishA := startGatedCheckpoint(t, ctx, f, a, rootA)
	var releaseB func() error
	// Release both gates before the subprocess wait cleanups, even on failure.
	defer func() {
		for _, release := range []func() error{releaseA, releaseB} {
			if release != nil {
				if err := release(); err != nil {
					t.Errorf("release checkpoint gate: %v", err)
				}
			}
		}
	}()
	bDir, releaseB, finishB := startGatedCheckpoint(t, ctx, f, b, rootB)
	for _, dir := range []string{aDir, bDir} {
		if !waitForFile(filepath.Join(dir, fixtureCheckpointActive)) {
			t.Fatalf("checkpoint never entered its native turn gate: %s", dir)
		}
	}
	claimA, savedA := observeGatedCheckpoint(t, a, aDir, rootA)
	claimB, savedB := observeGatedCheckpoint(t, b, bDir, rootB)
	if claimA.Context.Private == claimB.Context.Private || savedA.Challenge == savedB.Challenge {
		t.Fatal("native state or start-only challenges were shared")
	}
	bCalls := jobCalls(t, f, b.JobID)
	readinessLog := filepath.Join(f.base, "recipe.log")
	beforeResume := fixtureCalls(t, readinessLog)
	if !slices.Equal(bCalls, []string{"prepare", "turn", "native-checkpoint"}) {
		t.Fatalf("unexpected operations before B's gate: %v", bCalls)
	}
	bRecord := contents(t, filepath.Join(b.directory(), jobRecordFile))
	bClaimFile := filepath.Join(bDir, fixtureCheckpointActive)
	bClaimIdentity := checkpointFileInfo(t, bClaimFile)
	bCheckout := checkpointFileInfo(t, claimB.Context.Workdir)
	bState := checkpointFileInfo(t, filepath.Join(bDir, "private Codex"))
	bAuth := checkpointFileInfo(t, filepath.Join(bDir, "isolated-auth-placeholder"))
	aPrivate := filepath.Join(aDir, "private Codex")
	aCheckout := checkpointFileInfo(t, claimA.Context.Workdir)
	aState := checkpointFileInfo(t, aPrivate)
	checkSentinel()

	paused := finishA()
	assertAbsent(t, filepath.Join(aDir, fixtureCheckpointActive))
	assertAbsent(t, filepath.Join(aDir, "isolated-auth-placeholder"))
	if paused.NativeSessionID != rootA ||
		checkpointTestEvidence[fixtureSavedRoot](t, aPrivate, "saved-root.json") != savedA ||
		!os.SameFile(aCheckout, checkpointFileInfo(t, claimA.Context.Workdir)) ||
		!os.SameFile(aState, checkpointFileInfo(t, aPrivate)) {
		t.Fatal("retain did not preserve A's exact checkout and usable private context")
	}

	resumed := startCheckpointCLI(t, ctx, f, a.JobID, "resume")("completed", "removed")
	checkCheckpointDestruction(t, f, a, aDir, resumed, 2)
	checkCheckpointCollection(t, a, savedA, resumed, 2)
	wantReadiness := append(beforeResume, []string{"readiness", filepath.Join(paused.EvidenceDir, "cookbook")})
	if actual := fixtureCalls(t, readinessLog); !reflect.DeepEqual(actual, wantReadiness) {
		t.Fatalf("expected only A's frozen readiness after both jobs entered: got %v, want %v", actual, wantReadiness)
	}

	currentB, currentSavedB := observeGatedCheckpoint(t, b, bDir, rootB)
	if currentB != claimB || currentSavedB != savedB ||
		!os.SameFile(bClaimIdentity, checkpointFileInfo(t, bClaimFile)) ||
		!os.SameFile(bCheckout, checkpointFileInfo(t, claimB.Context.Workdir)) ||
		!os.SameFile(bState, checkpointFileInfo(t, filepath.Join(bDir, "private Codex"))) ||
		!os.SameFile(bAuth, checkpointFileInfo(t, filepath.Join(bDir, "isolated-auth-placeholder"))) ||
		contents(t, filepath.Join(b.directory(), jobRecordFile)) != bRecord ||
		!slices.Equal(jobCalls(t, f, b.JobID), bCalls) {
		t.Fatal("A's finalization changed B's active claim, state, or operations")
	}
	for _, path := range []string{
		filepath.Join(f.base, "destroy-fence-"+b.JobID),
		filepath.Join(f.base, "retain-fence-"+b.JobID),
		fixtureCheckpointGatePath(f.base, b.JobID, 1) + ".release",
	} {
		assertAbsent(t, path)
	}
	work := currentB.Context.Workdir
	if git(t, work, "rev-parse", "HEAD") != b.CommitID+"\n" ||
		git(t, work, "symbolic-ref", "HEAD") != "refs/heads/"+currentB.Binding.Branch+"\n" ||
		git(t, work, "status", "--porcelain", "--untracked-files=all", "--ignored") != "" {
		t.Fatal("A's finalization changed B's checkout")
	}
	checkSentinel()

	pausedB := finishB()
	attempt := checkCheckpointCollection(t, b, savedB, pausedB, 1)
	turn := checkpointTestEvidence[checkpointTurn](t, filepath.Join(attempt, "turn"), "turn.json")
	if turn.ElapsedMS == nil || *turn.ElapsedMS <= 0 {
		t.Fatal("B's turn has no measured active time")
	}
	active := *b.Approval.Consumption.ActiveSeconds + (*turn.ElapsedMS+999)/1000
	checkLedger(t, pausedB, active, *b.Limits.ActiveSeconds-active, 0)
	assertAbsent(t, filepath.Join(bDir, "isolated-auth-placeholder"))
	stoppedB := startCheckpointCLI(t, ctx, f, b.JobID, "stop")("stopped", "removed")
	checkCheckpointDestruction(t, f, b, bDir, stoppedB, 1)
	checkCheckpointCollection(t, b, savedB, stoppedB, 1)
	checkSentinel()
}

func startGatedCheckpoint(t *testing.T, ctx context.Context, f fixture, job approvedPlan, root string) (string, func() error, func() jobOutcome) {
	t.Helper()
	gate := fixtureCheckpointGatePath(f.base, job.JobID, 1)
	write(t, gate, root, 0600)
	finish := startCheckpointCLI(t, ctx, f, job.JobID, "run", "--checkpoint")
	release := sync.OnceValue(func() error { return os.WriteFile(gate+".release", nil, 0600) })
	return filepath.Join(f.base, "separate boundary", job.JobID), release, func() jobOutcome {
		t.Helper()
		if err := release(); err != nil {
			t.Fatal(err)
		}
		return finish("paused", "quiescent_retained")
	}
}

func startCheckpointCLI(t *testing.T, ctx context.Context, f fixture, id, command string, extra ...string) func(string, string) jobOutcome {
	t.Helper()
	cmd := boundedCommand(ctx, f.base, f.tool, append([]string{"fixture-cli", "job", command, id}, extra...)...)
	// Let the CLI reap a stop wrapper under its own timeout, even after our
	// deadline. Explicit stop has no signal handler; don't interrupt it.
	cmd.WaitDelay = stopTimeout + 5*time.Second
	cmd.Cancel = nil
	if command != "stop" {
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	wait := sync.OnceValue(cmd.Wait)
	t.Cleanup(func() { _ = wait() })
	return func(state, boundary string) jobOutcome {
		t.Helper()
		err := wait()
		if ctx.Err() != nil {
			t.Fatalf("checkpoint %s %s exceeded the test deadline: %v, stderr %s", id, command, ctx.Err(), &stderr)
		}
		out, code, diag := sandboxCLIResult(t, id, stdout.Bytes(), stderr.String(), err)
		if code != 0 || out.Outcome != state || out.BoundaryState != boundary {
			t.Fatalf("checkpoint %s %s: outcome %+v, exit %d, stderr %q; want %s, %s", id, command, out, code, diag, state, boundary)
		}
		return out
	}
}

func checkpointTestEvidence[T any](t *testing.T, dir, name string) T {
	t.Helper()
	var value T
	if err := readJobJSON(dir, name, &value); err != nil {
		t.Fatalf("read checkpoint evidence %s: %v", filepath.Join(dir, name), err)
	}
	return value
}

func checkpointFileInfo(t *testing.T, path string) os.FileInfo {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func observeGatedCheckpoint(t *testing.T, job approvedPlan, dir, root string) (fixtureCheckpointClaim, fixtureSavedRoot) {
	t.Helper()
	claim := checkpointTestEvidence[fixtureCheckpointClaim](t, dir, fixtureCheckpointActive)
	saved := checkpointTestEvidence[fixtureSavedRoot](t, filepath.Join(dir, "private Codex"), "saved-root.json")
	context := jobContext{
		Boundary: contents(t, filepath.Join(dir, "boundary-id")),
		Checkout: contents(t, filepath.Join(dir, "checkout-id")),
		Private:  contents(t, filepath.Join(dir, "private-state-id")),
		Workdir:  filepath.Join(dir, "boundary checkout"),
		Policy:   "read-only",
	}
	if claim != (fixtureCheckpointClaim{job.binding(), 1, root, context}) || saved.Root != root ||
		contents(t, filepath.Join(dir, "isolated-auth-placeholder")) != job.JobID {
		t.Fatalf("unexpected live checkpoint claim for %s: %+v", job.JobID, claim)
	}
	return claim, saved
}

func checkCheckpointDestruction(t *testing.T, f fixture, job approvedPlan, dir string, out jobOutcome, attempt int) {
	t.Helper()
	assertAbsent(t, dir)
	checkpointFileInfo(t, filepath.Join(f.base, "destroy-fence-"+job.JobID))
	record := readExecution(t, job)
	cleanup, err := record.readCleanup(job.directory())
	if err != nil || cleanup == nil || !cleanup.Confirmed || cleanup.Binding != job.binding() ||
		cleanup.Attempt != attempt || out.CleanupPending {
		t.Fatalf("missing verified destruction for %s: %+v (%v); outcome %+v", job.JobID, cleanup, err, out)
	}
}

func checkCheckpointCollection(t *testing.T, job approvedPlan, saved fixtureSavedRoot, out jobOutcome, attempt int) string {
	t.Helper()
	record := readExecution(t, job)
	if record.EvidenceDir != out.EvidenceDir || out.NativeSessionID != saved.Root || out.LastAttempt != attempt {
		t.Fatalf("incorrect checkpoint summary for %s: %+v", job.JobID, out)
	}
	for ordinal := 1; ordinal <= attempt; ordinal++ {
		path := record.attemptPath(ordinal)
		collection := checkpointTestEvidence[checkpointCollected](t, filepath.Join(path, "collect"), "collected.json")
		if collection.jobBinding != job.binding() || !collection.Result.Ready || collection.Result.Token != saved.Challenge {
			t.Fatalf("wrong collected result for %s attempt %d: %+v", job.JobID, ordinal, collection)
		}
	}
	return record.attemptPath(attempt)
}

func TestCheckpointStopAndLegacyCompatibility(t *testing.T) {
	f, brief := checkpointFixture(t)
	job := approveReadiness(t, brief, 8)
	requireJobState(t, f, job.JobID, "run", 0, "paused", "quiescent_retained", "--checkpoint")
	requireJobState(t, f, job.JobID, "stop", 0, "stopped", "removed")
	requireJobState(t, f, job.JobID, "status", 0, "stopped", "removed")
	requireJobState(t, f, job.JobID, "stop", 0, "stopped", "removed")
	requireJobState(t, f, job.JobID, "resume", 1, "stopped", "removed")
	if out, code, _ := runSandboxCLI(t, f, job.JobID, "run", "--checkpoint"); code != 1 || out.Outcome != "already_attempted" {
		t.Fatalf("stopped job admitted new checkpoint: %+v", out)
	}
	if calls := jobCalls(t, f, job.JobID); !slices.Equal(calls, []string{"prepare", "turn", "native-checkpoint", "collect", "stop", "stop"}) {
		t.Fatalf("stop or turn replayed: %v", calls)
	}
	legacy := approveReadiness(t, brief, 8)
	call, code, diag := runSandboxCLI(t, f, legacy.JobID, "run")
	if code != 0 || call.Outcome != "ready" {
		t.Fatalf("default changed on capable cookbook: %+v %s", call, diag)
	}
	write(t, filepath.Join(os.Getenv("CODEX_HOME"), "plugins/cache/wranglr-local/wranglr", pluginVersion, compatibilityFile), "{}", 0600)
	// Remove the new journal to exercise a readiness record from before recovery.
	if err := os.Remove(filepath.Join(legacy.directory(), jobCleanupFile)); err != nil {
		t.Fatal(err)
	}
	requireJobState(t, f, legacy.JobID, "status", 0, "ready", "removed")
	requireJobState(t, f, legacy.JobID, "resume", 1, "ready", "removed")
	requireJobState(t, f, legacy.JobID, "stop", 0, "ready", "removed")
	if calls := jobCalls(t, f, legacy.JobID); !slices.Equal(calls, []string{"prepare", "turn", "native-start", "collect", "stop"}) {
		t.Fatalf("legacy recovery launched an effect: %v", calls)
	}
	checkLegacyReadinessKeys(t, call.EvidenceDir)
}

func TestCheckpointResumeRefusalsAndTerminalEvidence(t *testing.T) {
	f, brief := checkpointFixture(t)
	for _, tc := range []struct {
		name     string
		edit     func(*testing.T, approvedPlan, jobOutcome)
		outcome  string
		boundary string
		turns    int
	}{
		{"changed approval", func(t *testing.T, job approvedPlan, _ jobOutcome) {
			job.Approval.Decision = "changed decision"
			writeJobRecord(t, job.directory(), handoffFile, job)
		}, "paused", "quiescent_retained", 1},
		{"tampered skill", func(t *testing.T, _ approvedPlan, out jobOutcome) {
			write(t, filepath.Join(out.EvidenceDir, "codex", "skills", executionSkillName, "SKILL.md"), "changed skill", 0600)
		}, "paused", "quiescent_retained", 1},
		{"swapped state", func(t *testing.T, job approvedPlan, _ jobOutcome) {
			write(t, filepath.Join(f.base, "separate boundary", job.JobID, "private-state-id"), "replacement", 0600)
		}, "failed", "removed", 1},
		{"missing state", func(t *testing.T, job approvedPlan, _ jobOutcome) {
			fixtureOK(os.Remove(filepath.Join(f.base, "separate boundary", job.JobID, "saved-root.json")))
		}, "failed", "removed", 1},
		{"wrong root", nil, "ambiguous", "removed", 2},
		{"wrong token", nil, "ambiguous", "removed", 2},
		{"invalid result", nil, "ambiguous", "removed", 2},
		{"partial events", nil, "ambiguous", "removed", 2},
		{"bad retain", nil, "ambiguous", "removed", 1},
		{"wrong collect", nil, "ambiguous", "removed", 2},
		{"bad timing", nil, "ambiguous", "removed", 2},
		{"exit mismatch", nil, "ambiguous", "removed", 2},
		{"auth failure", nil, "failed", "removed", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			job := approveReadiness(t, brief, 8)
			start := requireJobState(t, f, job.JobID, "run", 0, "paused", "quiescent_retained", "--checkpoint")
			if tc.edit != nil {
				tc.edit(t, job, start)
			} else {
				write(t, filepath.Join(f.base, "fault-"+job.JobID), strings.ReplaceAll(tc.name, " ", "-"), 0600)
			}
			out := requireJobState(t, f, job.JobID, "resume", 1, tc.outcome, tc.boundary)
			steps := jobCalls(t, f, job.JobID)
			turns := 0
			for _, step := range steps {
				if step == "native-checkpoint" || step == "native-resume" {
					turns++
				}
			}
			if turns != tc.turns {
				t.Fatalf("wrong number of native starts: %v", steps)
			}
			if tc.name == "bad timing" || tc.name == "auth failure" || tc.name == "exit mismatch" {
				checkLedger(t, out, -1, -1, 7)
			}
			requireJobState(t, f, job.JobID, "stop", 0, map[bool]string{true: "stopped", false: tc.outcome}[tc.outcome == "paused"], "removed")
		})
	}
}

func TestCheckpointBudgetAndCorruptEvidenceStopAuthority(t *testing.T) {
	f, brief := checkpointFixture(t)
	exhausted := approveReadiness(t, brief, 1)
	out := requireJobState(t, f, exhausted.JobID, "run", 1, "failed", "removed", "--checkpoint")
	checkLedger(t, out, 30, 0, 0)

	for _, tamperManifest := range []bool{false, true} {
		job := approveReadiness(t, brief, 8)
		out := requireJobState(t, f, job.JobID, "run", 0, "paused", "quiescent_retained", "--checkpoint")
		write(t, filepath.Join(out.EvidenceDir, "attempt-1", "turn", "result.json"), "corrupt result", 0600)
		if tamperManifest {
			write(t, filepath.Join(out.EvidenceDir, "cookbook", "recipe files", "stop settings"), "changed dependency", 0600)
		}
		requireJobState(t, f, job.JobID, "status", 1, "blocked", "unknown")
		requireJobState(t, f, job.JobID, "resume", 1, "blocked", "unknown")
		before := jobCalls(t, f, job.JobID)
		if tamperManifest {
			requireJobState(t, f, job.JobID, "stop", 1, "blocked", "quiescent_retained")
			if !slices.Equal(before, jobCalls(t, f, job.JobID)) {
				t.Fatal("corrupt stop authority invoked a recipe")
			}
		} else {
			requireJobState(t, f, job.JobID, "stop", 0, "stopped", "removed")
			assertAbsent(t, filepath.Join(f.base, "separate boundary", job.JobID))
		}
	}
}

func TestCheckpointAmbiguousTurnAndLostStopAcknowledgement(t *testing.T) {
	f, brief := checkpointFixture(t)
	for _, fault := range []string{"drop-turn", "timeout", "hold-turn"} {
		t.Run(fault, func(t *testing.T) {
			budget := int64(8)
			if fault == "timeout" {
				budget = 1
			}
			job := approveReadiness(t, brief, budget)
			path := filepath.Join(f.base, "fault-"+job.JobID)
			write(t, path, fault, 0600)
			if fault == "hold-turn" {
				cmd := exec.Command(f.tool, "fixture-cli", "job", "run", job.JobID, "--checkpoint")
				fixtureOK(cmd.Start())
				t.Cleanup(func() { _ = cmd.Process.Kill() })
				waitFixtureJobStep(t, f, job, "native")
				for _, command := range []string{"run", "resume", "stop", "status"} {
					requireJobState(t, f, job.JobID, command, 1, "busy", "")
				}
				fixtureOK(cmd.Process.Signal(syscall.SIGTERM))
				if err := cmd.Wait(); err == nil {
					t.Fatal("cancelled checkpoint reported success")
				}
			} else {
				requireJobState(t, f, job.JobID, "run", 1, "ambiguous", "unknown", "--checkpoint")
			}
			out := requireJobState(t, f, job.JobID, "status", 0, "ambiguous", "unknown")
			checkLedger(t, out, -1, -1, budget)
			process := jobExitStatus(t, filepath.Join(out.EvidenceDir, "attempt-1"), "turn")
			wantReason := map[string]string{"drop-turn": "transport", "timeout": "deadline", "hold-turn": "interrupted"}[fault]
			if !process.Started || process.TimedOut != (fault == "timeout") || process.Interrupted != (fault == "hold-turn") ||
				(process.Exit != nil) != (fault == "drop-turn") || !strings.Contains(out.Reason, wantReason) {
				t.Fatalf("lost fault classification: %+v, reason %q", process, out.Reason)
			}
			requireJobState(t, f, job.JobID, "resume", 1, "ambiguous", "unknown")
			if fault == "drop-turn" {
				write(t, filepath.Join(f.base, "poke-writer-"+job.JobID), "", 0600)
				writer := filepath.Join(f.base, "separate boundary", job.JobID, "writer-output")
				waitFor(t, func() bool {
					data, err := os.ReadFile(writer)
					return err == nil && string(data) == "wrote after wrapper exit"
				})
				assertAbsent(t, filepath.Join(f.base, "writer-closed-"+job.JobID))
			}
			write(t, path, "lost-stop-ack", 0600)
			requireJobState(t, f, job.JobID, "stop", 1, "ambiguous", "unknown")
			assertAbsent(t, filepath.Join(f.base, "separate boundary", job.JobID))
			if fault == "drop-turn" {
				if _, err := os.Stat(filepath.Join(f.base, "writer-closed-"+job.JobID)); err != nil {
					t.Fatalf("stop removed the job without observing writer closure: %v", err)
				}
			}
			write(t, filepath.Join(f.base, "release-delayed-"+job.JobID), "", 0600)
			observation := filepath.Join(f.base, "delayed-result-"+job.JobID)
			if !waitForFile(observation) || contents(t, observation) != "fenced" {
				t.Fatal("delayed boundary dispatch recreated job effects")
			}
			write(t, path, "", 0600)
			out = requireJobState(t, f, job.JobID, "stop", 0, "ambiguous", "removed")
			checkLedger(t, out, -1, -1, budget)
			requireJobState(t, f, job.JobID, "stop", 0, "ambiguous", "removed")
			if got := jobCalls(t, f, job.JobID); !slices.Equal(got, []string{"prepare", "turn", "native-checkpoint", "stop", "stop", "stop"}) {
				t.Fatalf("stop lost effects, replayed a turn or repeated confirmed cleanup: %v", got)
			}
			receipts, err := filepath.Glob(filepath.Join(out.EvidenceDir, "stop-*"))
			if err != nil || len(receipts) != 3 {
				t.Fatalf("cleanup did not preserve all three attempts: %v %v", receipts, err)
			}
			if contents(t, filepath.Join(f.base, "separate boundary", "shared-resource")) != "owner infrastructure" {
				t.Fatal("cleanup changed another job's infrastructure")
			}
		})
	}
}

func TestCheckpointHostLossNeverReplaysContinuation(t *testing.T) {
	f, brief := checkpointFixture(t)
	job := approveReadiness(t, brief, 8)
	start := requireJobState(t, f, job.JobID, "run", 0, "paused", "quiescent_retained", "--checkpoint")
	fault := filepath.Join(f.base, "fault-"+job.JobID)
	write(t, fault, "hold-turn", 0600)
	cmd := exec.Command(f.tool, "fixture-cli", "job", "resume", job.JobID)
	fixtureOK(cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	waitFixtureJobStep(t, f, job, "native")
	fixtureOK(cmd.Process.Kill())
	if err := cmd.Wait(); err == nil {
		t.Fatal("expected simulated launcher loss")
	}

	out := requireJobState(t, f, job.JobID, "status", 0, "unresolved", "unknown")
	if out.CurrentStage != "turn" || out.LastAttempt != 2 {
		t.Fatalf("lost launcher erased the continuation intent: %+v", out)
	}
	checkLedger(t, out, -1, -1, 7)
	requireJobState(t, f, job.JobID, "resume", 1, "unresolved", "unknown")
	if out, code, _ := runSandboxCLI(t, f, job.JobID, "run", "--checkpoint"); code != 1 || out.Outcome != "already_attempted" {
		t.Fatalf("lost launcher allowed another start: %+v", out)
	}

	write(t, filepath.Join(f.base, "release-native-"+job.JobID), "", 0600)
	waitFor(t, func() bool {
		return slices.Contains(jobCalls(t, f, job.JobID), "wrapper-returned")
	})
	assertAbsent(t, filepath.Join(start.EvidenceDir, "attempt-2", "turn", "exit.json"))
	write(t, fault, "", 0600)
	out = requireJobState(t, f, job.JobID, "stop", 0, "unresolved", "removed")
	checkLedger(t, out, -1, -1, 7)
	write(t, filepath.Join(f.base, "release-delayed-"+job.JobID), "", 0600)
	observation := filepath.Join(f.base, "delayed-result-"+job.JobID)
	if !waitForFile(observation) || contents(t, observation) != "fenced" {
		t.Fatal("destroy failed to fence delayed attempt 2")
	}
}

func TestCheckpointStopPersistsIntentBeforeEffectsAndReconcilesTimeout(t *testing.T) {
	f, brief := checkpointFixture(t)
	job := approveReadiness(t, brief, 8)
	requireJobState(t, f, job.JobID, "run", 0, "paused", "quiescent_retained", "--checkpoint")
	old := jobCalls(t, f, job.JobID)
	record := readExecution(t, job)
	book, err := record.frozenCookbook(true)
	if err != nil {
		t.Fatal(err)
	}
	dir, unlock, err := lockJob(job.JobID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(unlock)
	previous := jobCleanup{Version: 1, Binding: record.Binding, Attempt: 1, Receipt: nextStopEvidence()}
	writeJobRecord(t, dir, jobCleanupFile, previous)
	snapshot, err := record.readCleanup(dir)
	if err != nil || snapshot == nil {
		t.Fatalf("missing previously read intent: %v", err)
	}
	// Block replacement after the prior journal has been validated.
	path := filepath.Join(dir, jobCleanupFile)
	fixtureOK(os.Remove(path))
	mkdir(t, path)
	name := nextStopEvidence()
	err = record.destroyJob(context.Background(), dir, book, name, snapshot)
	if err == nil || !strings.Contains(err.Error(), "persist destructive stop intent") ||
		!slices.Equal(old, jobCalls(t, f, job.JobID)) {
		t.Fatalf("unwritable intent invoked a stop effect: %v", err)
	}
	assertAbsent(t, filepath.Join(record.EvidenceDir, name))
	fixtureOK(os.Remove(path))
	write(t, filepath.Join(f.base, "fault-"+job.JobID), "hold-destroy", 0600)
	// Exercise the actual invocation and journal under a shorter parent
	// deadline so the deterministic suite does not wait one minute.
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	name = nextStopEvidence()
	err = record.destroyJob(ctx, dir, book, name, nil)
	cancel()
	unlock()
	status := jobExitStatus(t, record.EvidenceDir, name)
	if !errors.Is(err, context.DeadlineExceeded) || !status.Started || !status.TimedOut {
		t.Fatalf("deadline did not leave unresolved stop: %v", err)
	}
	requireJobState(t, f, job.JobID, "status", 0, "unresolved", "unknown")
	requireJobState(t, f, job.JobID, "resume", 1, "unresolved", "unknown")
	write(t, filepath.Join(f.base, "fault-"+job.JobID), "", 0600)
	requireJobState(t, f, job.JobID, "stop", 0, "stopped", "removed")
}

func TestCheckpointRequiresVerifiedOptInAndSealedApproval(t *testing.T) {
	f, brief := readinessFixture(t, "2", "success")
	job := approveReadiness(t, brief, 8)
	if _, code, diag := runSandboxCLI(t, f, job.JobID, "run", "--checkpoint"); code != 1 || !strings.Contains(diag, "checkpoint_resume") {
		t.Fatalf("checkpoint accepted noncapable cookbook: %s", diag)
	}
	config := filepath.Join(f.p.personal, "wranglr.toml")
	write(t, config, contents(t, config)+"\ncheckpoint_resume = true\n", 0600)
	if _, code, diag := runSandboxCLI(t, f, job.JobID, "run", "--checkpoint"); code != 1 || !strings.Contains(diag, "reverify") {
		t.Fatalf("checkpoint accepted unverified opt-in: %s", diag)
	}
	if got := jobCalls(t, f, job.JobID); len(got) != 0 {
		t.Fatalf("invalid admission invoked an operation: %v", got)
	}
	if _, err := parseCookbookConfig([]byte("version = 1\nboundary = 'fixture'\ncheckpoint_resume = false\n")); err == nil {
		t.Fatal("version 1 accepted the v2 configuration field")
	}
}

func TestLegacyStopKeepsAmbiguousCleanupUnknown(t *testing.T) {
	f, brief := readinessFixture(t, "2", "lost-transport")
	job := approveReadiness(t, brief, 8)
	if _, code, _ := runSandboxCLI(t, f, job.JobID, "run"); code != 1 {
		t.Fatal("lost transport reported readiness")
	}
	// Reconcile as if the previous version wrote this ambiguous job.
	fixtureOK(os.Remove(filepath.Join(job.directory(), jobCleanupFile)))
	requireJobState(t, f, job.JobID, "status", 0, "ambiguous", "unknown")
	first := requireJobState(t, f, job.JobID, "stop", 1, "ambiguous", "unknown")
	checkLedger(t, first, -1, -1, 8)
	requireJobState(t, f, job.JobID, "resume", 1, "ambiguous", "unknown")
	receipts, err := filepath.Glob(filepath.Join(first.EvidenceDir, "stop-*"))
	if err != nil || len(receipts) != 1 {
		t.Fatalf("legacy retry did not get fresh evidence: %v %v", receipts, err)
	}
	checkLegacyRequestKeys(t, receipts[0])
}

func TestCheckpointStopReportsRemovalAfterCorruptTurnOrReceipt(t *testing.T) {
	f, brief := checkpointFixture(t)
	job := approveReadiness(t, brief, 8)
	requireJobState(t, f, job.JobID, "run", 0, "paused", "quiescent_retained", "--checkpoint")
	out := requireJobState(t, f, job.JobID, "resume", 0, "completed", "removed")
	record := readExecution(t, job)
	cleanup, err := record.readCleanup(job.directory())
	if err != nil || cleanup == nil || !cleanup.Confirmed {
		t.Fatalf("missing confirmed receipt: %+v %v", cleanup, err)
	}
	oldReceipt := filepath.Join(out.EvidenceDir, cleanup.Receipt, "stopped.json")
	result := filepath.Join(record.attemptPath(2), "turn", "result.json")
	write(t, oldReceipt, "damaged receipt", 0600)
	write(t, result, "damaged result", 0600)
	requireJobState(t, f, job.JobID, "status", 1, "blocked", "unknown")

	steps := jobCalls(t, f, job.JobID)
	out = requireJobState(t, f, job.JobID, "stop", 0, "blocked", "removed")
	if out.PriorOutcome != "completed" || contents(t, oldReceipt) != "damaged receipt" {
		t.Fatalf("reconciliation lost the recorded outcome or original evidence: %+v", out)
	}
	checkLedger(t, out, 24, 6, 0)
	requireJobState(t, f, job.JobID, "stop", 0, "blocked", "removed")
	if after := jobCalls(t, f, job.JobID); !slices.Equal(after, append(steps, "stop")) {
		t.Fatalf("expected one new bounded reconciliation: %v", after)
	}
}

func TestCheckpointFailedTurnHasVerifiableLedger(t *testing.T) {
	f, brief := checkpointFixture(t)
	job := approveReadiness(t, brief, 8)
	out := requireJobState(t, f, job.JobID, "run", 0, "paused", "quiescent_retained", "--checkpoint")
	write(t, filepath.Join(f.base, "fault-"+job.JobID), "nonzero", 0600)
	requireJobState(t, f, job.JobID, "resume", 1, "failed", "removed")
	checkLedger(t, requireJobState(t, f, job.JobID, "status", 0, "failed", "removed"), 24, 6, 0)
	record := readExecution(t, job)
	original := record.Checkpoint.Attempts[1].ElapsedSeconds
	changed := *original + 1
	record.Checkpoint.Attempts[1].ElapsedSeconds = &changed
	writeJobRecord(t, job.directory(), jobRecordFile, record)
	checkLedger(t, requireJobState(t, f, job.JobID, "status", 1, "blocked", "removed"), -1, -1, 7)
	record.Checkpoint.Attempts[1].ElapsedSeconds = original
	writeJobRecord(t, job.directory(), jobRecordFile, record)
	write(t, filepath.Join(out.EvidenceDir, "attempt-2", "turn", "turn.json"), "damaged timing", 0600)
	checkLedger(t, requireJobState(t, f, job.JobID, "status", 1, "blocked", "removed"), -1, -1, 7)
}

func TestCheckpointPublicationGuardBlocksResumeButAllowsStop(t *testing.T) {
	f, brief := checkpointFixture(t)
	job := approveReadiness(t, brief, 8)
	requireJobState(t, f, job.JobID, "run", 0, "paused", "quiescent_retained", "--checkpoint")
	// Simulate a visible replacement whose final directory sync was lost.
	write(t, filepath.Join(job.directory(), publicationMarker(jobRecordTemp)), "", 0600)
	steps := jobCalls(t, f, job.JobID)
	checkLedger(t, requireJobState(t, f, job.JobID, "status", 1, "blocked", "unknown"), -1, -1, 8)
	requireJobState(t, f, job.JobID, "resume", 1, "blocked", "unknown")
	if !slices.Equal(steps, jobCalls(t, f, job.JobID)) {
		t.Fatal("an unresolved publication allowed a recipe effect")
	}
	checkLedger(t, requireJobState(t, f, job.JobID, "stop", 0, "unresolved", "removed"), -1, -1, 8)
	requireJobState(t, f, job.JobID, "status", 1, "blocked", "removed")
}

func TestCheckpointRejectsMalformedAndOrphanedCleanupGuards(t *testing.T) {
	f, brief := checkpointFixture(t)
	job := approveReadiness(t, brief, 8)
	requireJobState(t, f, job.JobID, "run", 0, "paused", "quiescent_retained", "--checkpoint")
	steps := jobCalls(t, f, job.JobID)
	marker := filepath.Join(job.directory(), publicationMarker(jobCleanupTemp))
	mkdir(t, marker)
	requireJobState(t, f, job.JobID, "stop", 1, "blocked", "unknown")
	fixtureOK(os.Remove(marker))
	write(t, marker, "", 0600)
	requireJobState(t, f, job.JobID, "stop", 1, "blocked", "unknown")
	fixtureOK(os.Remove(marker))
	if !slices.Equal(steps, jobCalls(t, f, job.JobID)) {
		t.Fatal("invalid publication marker invoked a cleanup wrapper")
	}
	requireJobState(t, f, job.JobID, "stop", 0, "stopped", "removed")
}

func TestCheckpointCancellationDuringFinalStop(t *testing.T) {
	f, brief := checkpointFixture(t)
	job := approveReadiness(t, brief, 8)
	requireJobState(t, f, job.JobID, "run", 0, "paused", "quiescent_retained", "--checkpoint")
	write(t, filepath.Join(f.base, "fault-"+job.JobID), "hold-destroy", 0600)
	cmd := exec.Command(f.tool, "fixture-cli", "job", "resume", job.JobID)
	fixtureOK(cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	waitFixtureJobStep(t, f, job, "destroy")
	fixtureOK(cmd.Process.Signal(syscall.SIGTERM))
	// Cancellation leaves the lock held and the cleanup context alive.
	requireJobState(t, f, job.JobID, "status", 1, "busy", "")
	write(t, filepath.Join(f.base, "release-destroy-"+job.JobID), "", 0600)
	if err := cmd.Wait(); err == nil {
		t.Fatal("cancelled resume reported completion")
	}
	checkLedger(t, requireJobState(t, f, job.JobID, "status", 0, "interrupted", "removed"), 24, 6, 0)
}

func TestCheckpointRetainRequiresExplicitNegativeRemoval(t *testing.T) {
	f, brief := checkpointFixture(t)
	job := approveReadiness(t, brief, 8)
	write(t, filepath.Join(f.base, "fault-"+job.JobID), "missing-removal-field", 0600)
	requireJobState(t, f, job.JobID, "run", 1, "ambiguous", "removed", "--checkpoint")
	requireJobState(t, f, job.JobID, "resume", 1, "ambiguous", "removed")
}

func checkLegacyReadinessKeys(t *testing.T, evidence string) {
	t.Helper()
	for name, extra := range map[string][]string{
		"prepare": {"bundle", "skill_dir", "skill"},
		"turn":    {"checkout", "codex_version", "skill", "result_schema", "turn_seconds"},
		"collect": {"checkout"},
		"stop":    nil,
	} {
		checkLegacyRequestKeys(t, filepath.Join(evidence, name), extra...)
	}
	checkJSONKeys(t, filepath.Join(evidence, "stop"), "stopped.json", "job_id", "quiescent", "job_resources_removed")
}

func checkLegacyRequestKeys(t *testing.T, dir string, extra ...string) {
	t.Helper()
	common := []string{"version", "job_id", "branch", "commit", "parent", "spec_path", "spec_sha256", "evidence_dir", "artifact_dir"}
	checkJSONKeys(t, dir, "invocation.json", append(common, extra...)...)
}

func checkJSONKeys(t *testing.T, dir, name string, expected ...string) {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := readJobJSON(dir, name, &fields); err != nil {
		t.Fatal(err)
	}
	if len(fields) != len(expected) {
		t.Fatalf("%s has unexpected keys: %v", name, fields)
	}
	for _, key := range expected {
		if _, ok := fields[key]; !ok {
			t.Fatalf("%s is missing %q", name, key)
		}
	}
}

func TestCheckpointPendingAndRejectedApprovalHaveNoEffects(t *testing.T) {
	f, brief := checkpointFixture(t)
	var planned preparedPlan
	planSuccess(t, brief, &planned, "prepare")
	writeDraft(t, planned, fixtureSpec)
	decision := reviewDraft(t, planned)
	readinessLog := filepath.Join(f.base, "recipe.log")
	beforeReadiness := fixtureCalls(t, readinessLog)
	beforeOperations := jobCalls(t, f, planned.JobID)
	checkRefusal := func() {
		t.Helper()
		if out, code, diag := runSandboxCLI(t, f, planned.JobID, "run", "--checkpoint"); code != 1 || out.Outcome != "refused" ||
			!strings.Contains(diag, "approved handoff") {
			t.Fatalf("unsealed checkpoint admitted: %+v %q", out, diag)
		}
		assertAbsent(t, filepath.Join(planned.directory(), jobRecordFile))
		if !reflect.DeepEqual(beforeReadiness, fixtureCalls(t, readinessLog)) || !slices.Equal(beforeOperations, jobCalls(t, f, planned.JobID)) {
			t.Fatal("approval refusal ran an operation")
		}
	}
	checkRefusal()
	decision.Decision = "" // Simulated rejection provides no approval reference.
	planFails(t, decision, "decision reference", "seal", planned.JobID)
	checkRefusal()
}

func TestCheckpointIntentWriteFailurePreventsCorrespondingEffect(t *testing.T) {
	for _, tc := range []struct {
		step string
		want []string
	}{
		{"prepare", nil},
		{"turn", []string{"prepare", "stop"}},
	} {
		t.Run(tc.step, func(t *testing.T) {
			f, brief := sandboxFixture(t, "2", "fail-"+tc.step+"-intent", "checkpoint_resume = true\n")
			job := approveReadiness(t, brief, 8)
			out, code, diag := runSandboxCLI(t, f, job.JobID, "run", "--checkpoint")
			if code != 1 || !strings.Contains(diag, "persist "+tc.step) || !slices.Equal(jobCalls(t, f, job.JobID), tc.want) {
				t.Fatalf("failed intent was followed by its effect: %+v %q %v", out, diag, jobCalls(t, f, job.JobID))
			}
			assertAbsent(t, filepath.Join(out.EvidenceDir, "attempt-1", tc.step))
			assertAbsent(t, filepath.Join(f.base, "separate boundary", job.JobID))
		})
	}
}

func TestCheckpointStopRejectsSubstitutedAuthorityAndScopesRemoval(t *testing.T) {
	f, brief := checkpointFixture(t)
	job := approveReadiness(t, brief, 8)
	other := approveReadiness(t, brief, 8)
	for _, id := range []string{job.JobID, other.JobID} {
		requireJobState(t, f, id, "run", 0, "paused", "quiescent_retained", "--checkpoint")
	}
	otherBoundary := filepath.Join(f.base, "separate boundary", other.JobID)
	root := filepath.Join(otherBoundary, "saved-root.json")
	state := filepath.Join(otherBoundary, "private-state-id")
	beforeRoot, beforeState := contents(t, root), contents(t, state)
	beforeJob, beforeOther := jobCalls(t, f, job.JobID), jobCalls(t, f, other.JobID)
	record := readExecution(t, job)
	recordPath := filepath.Join(job.directory(), jobRecordFile)
	original := contents(t, recordPath)
	for _, mutate := range []func(*jobExecution){
		func(r *jobExecution) { r.Binding.JobID = other.JobID },
		func(r *jobExecution) { r.CookbookDir = filepath.Join(other.directory(), jobAttemptDir, "cookbook") },
	} {
		changed := record
		mutate(&changed)
		writeJobRecord(t, job.directory(), jobRecordFile, changed)
		requireJobState(t, f, job.JobID, "stop", 1, "blocked", "unknown")
		for _, id := range []string{job.JobID, other.JobID} {
			if _, err := os.Stat(filepath.Join(f.base, "separate boundary", id)); err != nil {
				t.Fatalf("substituted authority removed %s: %v", id, err)
			}
		}
	}
	if !slices.Equal(beforeJob, jobCalls(t, f, job.JobID)) || !slices.Equal(beforeOther, jobCalls(t, f, other.JobID)) {
		t.Fatal("substituted authority invoked a wrapper")
	}
	var damaged map[string]json.RawMessage
	fixtureOK(json.Unmarshal([]byte(original), &damaged))
	damaged["limits"] = json.RawMessage(`"damaged unrelated accounting"`)
	writeJobRecord(t, job.directory(), jobRecordFile, damaged)
	requireJobState(t, f, job.JobID, "status", 1, "blocked", "unknown")
	requireJobState(t, f, job.JobID, "stop", 0, "stopped", "removed")
	assertAbsent(t, filepath.Join(f.base, "separate boundary", job.JobID))
	if contents(t, root) != beforeRoot || contents(t, state) != beforeState {
		t.Fatal("selected cleanup changed the other boundary's saved context")
	}
	requireJobState(t, f, other.JobID, "status", 0, "paused", "quiescent_retained")
	if !slices.Equal(beforeOther, jobCalls(t, f, other.JobID)) {
		t.Fatal("cleanup ran an operation for the other job")
	}
	requireJobState(t, f, other.JobID, "stop", 0, "stopped", "removed")
}
