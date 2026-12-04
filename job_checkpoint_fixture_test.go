package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type fixtureSavedRoot struct {
	Root, Challenge string
}

type fixtureCheckpointClaim struct {
	Binding jobBinding
	Attempt int
	Root    string
	Context jobContext
}

const fixtureCheckpointActive = "active-checkpoint-1.json"

func fixtureCheckpointGatePath(base, job string, attempt int) string {
	return filepath.Join(base, fmt.Sprintf("checkpoint-gate-%s-%d", job, attempt))
}

func (f fakeBoundary) checkpointGate() string {
	return fixtureCheckpointGatePath(f.base, f.req.JobID, 1)
}

func (f fakeBoundary) checkpointGateRoot() string {
	data, err := os.ReadFile(f.checkpointGate())
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	fixtureOK(err)
	if len(data) == 0 {
		panic("empty checkpoint gate root")
	}
	return string(data)
}

func (f fakeBoundary) checkpointStateDir(gated bool) string {
	if gated {
		return filepath.Join(f.dir, "private Codex")
	}
	return f.dir
}

func (f fakeBoundary) provisionCheckpointAuth(gated bool) {
	var marker []byte
	if gated {
		marker = []byte(f.req.JobID)
	}
	fixtureOK(os.WriteFile(filepath.Join(f.dir, "isolated-auth-placeholder"), marker, 0600))
}

func (f fakeBoundary) waitAtCheckpointGate(root string, identity jobContext) {
	claim := fixtureCheckpointClaim{f.req.jobBinding, f.req.Attempt, root, identity}
	fixtureOK(saveJSON(f.dir, fixtureCheckpointActive, claim))
	defer func() { fixtureOK(os.Remove(filepath.Join(f.dir, fixtureCheckpointActive))) }()
	// Outlast the test's CLI deadline so an expired command cannot look like a release.
	if !waitForFileWithin(f.checkpointGate()+".release", 25*time.Second) {
		panic("checkpoint turn gate was never released")
	}
}

func (f fakeBoundary) checkpoint(operation string) int {
	switch operation {
	case "prepare":
		if f.req.Mode != "checkpoint" || f.req.Attempt != 1 {
			panic("invalid prepare attempt")
		}
		if code := f.prepare(); code != 0 {
			return code
		}
		if f.checkpointGateRoot() != "" {
			f.provisionCheckpointAuth(true)
		}
		// Identities are distinct from paths. A replacement at the same path
		// must supply a different identity, even with identical Git content.
		for _, name := range []string{"boundary-id", "checkout-id", "private-state-id"} {
			fixtureOK(os.WriteFile(filepath.Join(f.dir, name), []byte(nextStopEvidence()), 0600))
		}
		f.save("prepared.json", checkpointPrepared{f.prepared(), 1, "checkpoint", f.observeContext()})
	case "turn":
		return f.checkpointTurn()
	case "collect":
		var result checkpointResult
		fixtureOK(readJobJSON(f.dir, "last-message.json", &result))
		if f.fault() == "wrong-collect" {
			result.Token = strings.Repeat("f", 24)
		}
		f.save("collected.json", checkpointCollected{f.observe(), f.req.Attempt, f.req.Mode, f.observeContext(), result})
	case "stop":
		return f.checkpointStop()
	default:
		panic("unknown checkpoint operation")
	}
	return 0
}

func (f fakeBoundary) observeContext() jobContext {
	identity := func(name string) string {
		return string(fixtureValue(os.ReadFile(filepath.Join(f.dir, name))))
	}
	return jobContext{identity("boundary-id"), identity("checkout-id"), identity("private-state-id"), f.checkout, "read-only"}
}

func (f fakeBoundary) fault() string {
	data, err := os.ReadFile(filepath.Join(f.base, "fault-"+f.req.JobID))
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	fixtureOK(err)
	return string(data)
}

func (f fakeBoundary) ownership(name string) string {
	return filepath.Join(f.base, name+"-"+f.req.JobID)
}

func (f fakeBoundary) checkpointTurn() int {
	var execution jobExecution
	fixtureOK(readJobJSON(filepath.Dir(f.req.EvidenceDir), jobRecordFile, &execution))
	last := execution.Checkpoint.Attempts[f.req.Attempt-1]
	if execution.Stage != "turn" || last.ReservedSeconds != f.req.Seconds || last.Ordinal != f.req.Attempt ||
		last.Kind != f.req.Mode || last.ElapsedSeconds != nil {
		panic("turn ran without a matching durable reservation")
	}
	if _, err := os.Stat(f.ownership("destroy-fence")); err == nil {
		return 8
	}
	facts, identity := f.prepared(), f.observeContext()
	req := f.req
	if facts.jobBinding != req.jobBinding || facts.Checkout != req.Checkout || !facts.CleanIndex || !facts.CleanWorktree ||
		!facts.DirectTopic || !reflect.DeepEqual(&facts.Skill, req.Skill) || facts.Codex != req.Codex ||
		req.Context == nil || *req.Context != identity {
		return 8
	}
	schema := string(fixtureValue(os.ReadFile(req.Schema)))
	marker := readinessMarker(fixtureValue(os.ReadFile(filepath.Join(f.skill, "SKILL.md"))))
	if !strings.HasPrefix(req.Prompt, "$wranglr-execution\n") || !strings.Contains(req.Prompt, req.SpecPath) ||
		strings.Contains(req.Prompt, marker) || strings.Contains(req.Prompt, req.SpecSHA256) ||
		strings.Contains(schema, marker) || strings.Contains(schema, req.SpecSHA256) {
		panic("prompt or schema bypasses native observation")
	}
	fixtureRoot := f.checkpointGateRoot()
	gated := fixtureRoot != ""
	stateDir := f.checkpointStateDir(gated)
	var saved fixtureSavedRoot
	if req.Attempt == 1 {
		_, challenge, ok := strings.Cut(req.Prompt, "checkpoint_token: ")
		if req.Mode != "checkpoint" || req.SessionID != "" || req.Integrity != "" || !ok ||
			!validCheckpointToken(challenge) || strings.Contains(schema, challenge) {
			panic("invalid checkpoint start prompt or binding")
		}
		if _, err := os.Stat(f.ownership("retain-fence")); err == nil {
			return 8
		}
		saved = fixtureSavedRoot{fixtureID, challenge}
		if gated {
			saved.Root = fixtureRoot
			fixtureOK(saveJSON(stateDir, "saved-root.json", saved))
		}
	} else {
		data, err := os.ReadFile(filepath.Join(stateDir, "saved-root.json"))
		if err != nil || digestBytes(data) != req.Integrity {
			return 8
		}
		fixtureOK(decodeJobJSON(data, &saved))
		rawRequest := fixtureValue(os.ReadFile(filepath.Join(req.ArtifactDir, "invocation.json")))
		if req.Attempt != 2 || req.Mode != "resume" || req.SessionID != saved.Root ||
			(gated && saved.Root != fixtureRoot) ||
			strings.Contains(string(rawRequest), saved.Challenge) || strings.Contains(schema, saved.Challenge) {
			panic("resume did not select only the saved root or leaked the challenge")
		}
		fixtureValue(os.Stat(f.ownership("retain-fence")))
		auth := filepath.Join(f.dir, "isolated-auth-placeholder")
		if _, err := os.Stat(auth); !errors.Is(err, os.ErrNotExist) {
			panic("copied auth survived retain")
		}
		if f.fault() == "auth-failure" {
			f.save("blocked.json", map[string]any{"job_id": req.JobID, "mode": req.Mode, "attempt": req.Attempt, "reason": "authentication"})
			return 9
		}
		f.provisionCheckpointAuth(gated)
	}
	launched := filepath.Join(f.dir, fmt.Sprintf("launched-%d", req.Attempt))
	receipt := fixtureValue(os.OpenFile(launched, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600))
	fixtureOK(receipt.Close())
	f.log("native-"+req.Mode, f.checkout)

	started := time.Now()
	root := saved.Root
	if f.fault() == "wrong-root" {
		root = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	}
	fmt.Printf("{\"type\":\"thread.started\",\"thread_id\":%q}\n", root)
	fmt.Println(`{"type":"turn.started"}`)
	if gated && req.Attempt == 1 {
		f.waitAtCheckpointGate(root, identity)
	}
	switch f.fault() {
	case "retained-delayed":
		f.startBoundaryActor("delayed")
	case "drop-turn", "timeout", "hold-turn":
		f.startBoundaryActor("delayed")
		if f.fault() == "drop-turn" {
			f.startBoundaryActor("writer")
		}
		if f.fault() == "drop-turn" {
			return 12
		}
		f.awaitRelease("native")
		defer f.log("wrapper-returned", f.checkout)
	}
	if f.fault() != "partial-events" {
		fmt.Println(`{"type":"turn.completed"}`)
	}
	if req.Attempt == 1 && !gated {
		fixtureOK(saveJSON(stateDir, "saved-root.json", saved))
	}
	nativeExit, code := 0, 0
	if f.fault() == "nonzero" {
		nativeExit, code = 7, 7
	}
	if f.fault() == "exit-mismatch" {
		nativeExit = 13
	}
	elapsed := int64((time.Since(started) + time.Millisecond - 1) / time.Millisecond)
	if f.fault() == "bad-timing" {
		elapsed = req.Seconds*1000 + 1
	}
	f.save("turn.json", checkpointTurn{jobTurnEvidence{facts, &nativeExit, &elapsed}, req.Attempt, req.Mode, identity, req.Integrity})
	result := checkpointResult{true, facts.SpecSHA256, marker, saved.Challenge}
	if f.fault() == "wrong-token" {
		result.Token = strings.Repeat("f", 24)
	}
	if f.fault() == "invalid-result" {
		fixtureOK(os.WriteFile(filepath.Join(req.ArtifactDir, "result.json"), []byte(`{"ready":false,"ready":true}`), 0600))
		return code
	}
	fixtureOK(saveJSON(f.dir, "last-message.json", result))
	copyFixtureFile(filepath.Join(f.dir, "last-message.json"), filepath.Join(req.ArtifactDir, "result.json"))
	return code
}

func (f fakeBoundary) checkpointStop() int {
	req := f.req
	jobDir := filepath.Dir(req.EvidenceDir)
	if requireAbsent(f.dir, fixtureCheckpointActive) != nil {
		return 8
	}
	switch req.Mode {
	case "retain":
		if req.Attempt != 1 || req.Context == nil || req.SessionID == "" {
			panic("invalid retain request")
		}
		if f.fault() == "track-readiness" {
			log := fixtureValue(os.ReadFile(filepath.Join(f.base, "recipe.log")))
			call := fixtureValue(json.Marshal([]string{"readiness", filepath.Join(req.EvidenceDir, "cookbook")}))
			if bytes.Count(log, append(call, '\n')) != 2 {
				panic("resume retain did not follow its frozen readiness check")
			}
		}
		data, err := os.ReadFile(filepath.Join(f.checkpointStateDir(f.checkpointGateRoot() != ""), "saved-root.json"))
		if err != nil {
			return 8
		}
		var saved fixtureSavedRoot
		fixtureOK(decodeJobJSON(data, &saved))
		identity := f.observeContext()
		digest := digestBytes(data)
		if saved.Root != req.SessionID || identity != *req.Context || req.Integrity != "" && req.Integrity != digest {
			return 8
		}
		auth := filepath.Join(f.dir, "isolated-auth-placeholder")
		if f.checkpointGateRoot() != "" && req.Integrity != "" {
			if requireAbsent(f.dir, filepath.Base(auth)) != nil {
				return 8
			}
		} else if err := os.Remove(auth); err != nil && !errors.Is(err, os.ErrNotExist) {
			return 8
		}
		fixtureOK(os.WriteFile(f.ownership("retain-fence"), nil, 0600))
		removed := false
		receipt := checkpointRetained{JobID: req.JobID, Quiescent: true, Removed: &removed,
			Mode: "retain", Attempt: 1, Context: &identity, Integrity: digest, SessionID: saved.Root,
			ClosedThrough: 1, ServicesGone: true, AuthGone: true}
		if f.fault() == "bad-retain" {
			receipt.ClosedThrough = 0
		}
		if f.fault() == "missing-removal-field" {
			receipt.Removed = nil
		}
		f.save("stopped.json", receipt)
	case "destroy":
		var intent jobCleanup
		fixtureOK(readJobJSON(jobDir, jobCleanupFile, &intent))
		if intent.Attempt != req.Attempt || intent.Confirmed || intent.Binding != req.jobBinding ||
			intent.Receipt != filepath.Base(req.ArtifactDir) {
			panic("destroy ran without matching durable intent")
		}
		switch f.fault() {
		case "hold-destroy":
			f.awaitRelease("destroy")
		case "drop-turn", "timeout", "hold-turn", "stop-unreachable":
			return 10
		}
		fixtureOK(os.WriteFile(f.ownership("destroy-fence"), nil, 0600))
		if _, err := os.Stat(f.ownership("writer-registered")); err == nil && !waitForFile(f.ownership("writer-closed")) {
			return 8
		}
		fixtureOK(os.RemoveAll(f.dir))
		if _, err := os.Stat(f.dir); !errors.Is(err, os.ErrNotExist) {
			panic("fixture failed to remove the job")
		}
		f.save("stopped.json", checkpointDestroyed{jobStopped: jobStopped{req.JobID, true, true}, Mode: "destroy", Attempt: req.Attempt})
		if f.fault() == "lost-stop-ack" {
			return 11
		}
	default:
		panic("invalid checkpoint stop mode")
	}
	return 0
}

func (f fakeBoundary) startBoundaryActor(kind string) {
	cmd := exec.Command(fixtureValue(os.Executable()), "fixture-job-actor", f.base, f.req.JobID, kind, fmt.Sprint(f.req.Attempt))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	fixtureOK(cmd.Start())
	fixtureOK(cmd.Process.Release())
	if !waitForFile(f.ownership(kind + "-registered")) {
		panic("boundary process never registered")
	}
}

func fakeCheckpointActor(args []string) int {
	f := fakeBoundary{base: args[0], req: jobRequest{jobBinding: jobBinding{JobID: args[1]}}}
	job := filepath.Join(f.base, "separate boundary", f.req.JobID)
	kind, attempt := args[2], args[3]
	fixtureOK(os.WriteFile(f.ownership(kind+"-registered"), nil, 0600))
	switch kind {
	case "delayed", "delayed-review":
		if !waitForFile(f.ownership("release-" + kind)) {
			return 1
		}
		result := "writer-ran"
		_, destroyed := os.Stat(f.ownership("destroy-fence"))
		_, retained := os.Stat(f.ownership("retain-fence"))
		if destroyed == nil || (attempt == "1" && retained == nil) ||
			(kind == "delayed" && f.implementationFenced("writer-fence", fixtureValue(strconv.Atoi(attempt)))) {
			result = "fenced"
		} else {
			fixtureOK(os.WriteFile(filepath.Join(job, "delayed-write"), nil, 0600))
		}
		temp := f.ownership(kind + "-result-tmp")
		fixtureOK(os.WriteFile(temp, []byte(result), 0600))
		fixtureOK(os.Rename(temp, f.ownership(kind+"-result")))
	case "review-supervisor":
		worker := exec.Command(fixtureValue(os.Executable()), "fixture-job-actor", f.base, f.req.JobID, "review-worker", attempt)
		fixtureOK(worker.Start())
		if !waitForFile(f.ownership("review-worker-registered")) {
			_ = worker.Process.Kill()
			_ = worker.Wait()
			return 1
		}
		if !waitForFile(f.ownership("review-stop")) {
			_ = worker.Process.Kill()
			_ = worker.Wait()
			return 1
		}
		fixtureOK(worker.Process.Kill())
		_ = worker.Wait()
		fixtureOK(os.WriteFile(f.ownership("review-worker-reaped"), nil, 0600))
	case "review-worker":
		// The supervisor waits for actual child exit before reporting quiescence.
		if !waitForFile(f.ownership("unreleased-review-worker")) {
			return 1
		}

	case "writer":
		writer := fixtureValue(os.OpenFile(filepath.Join(job, "writer-output"), os.O_CREATE|os.O_WRONLY, 0600))
		poked := false
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if _, err := os.Stat(f.ownership("destroy-fence")); err == nil {
				fixtureOK(writer.Close())
				fixtureOK(os.WriteFile(f.ownership("writer-closed"), nil, 0600))
				return 0
			}
			if _, err := os.Stat(f.ownership("poke-writer")); err == nil && !poked {
				fixtureValue(writer.WriteString("wrote after wrapper exit"))
				fixtureOK(writer.Sync())
				poked = true
			}
		}
		fixtureOK(writer.Close())
		return 1
	default:
		panic("unknown boundary fixture actor")
	}
	return 0
}

func waitForFile(path string) bool {
	return waitForFileWithin(path, 5*time.Second)
}

func waitForFileWithin(path string, timeout time.Duration) bool {
	for end := time.Now().Add(timeout); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(path); err == nil {
			return true
		}
	}
	return false
}
