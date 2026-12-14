package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"
)

func (f fakeBoundary) implementation(operation string) int {
	switch operation {
	case "prepare":
		if code := f.prepare(); code != 0 {
			return code
		}
		for _, name := range []string{"boundary-id", "checkout-id", "private-state-id"} {
			fixtureOK(os.WriteFile(filepath.Join(f.dir, name), []byte(nextStopEvidence()), 0600))
		}
		role := filepath.Join(f.dir, "private Codex", "agents", filepath.Base(implementerFile))
		fixtureOK(os.MkdirAll(filepath.Dir(role), 0700))
		copyFixtureFile(f.req.Implementation.RoleFile, role)
		prepared := f.implementationFacts()
		if f.fault() == "isolation" {
			prepared.Context.Isolated = false
		}
		f.save("prepared.json", prepared)
		if f.fault() == "preserve-incomplete-prepare" {
			return 12
		}
		if f.fault() == "preserve-dirty-turn" || f.fault() == "preserve-lost-collect" {
			locator := retainedCheckout{f.req.JobID, f.req.Attempt, f.checkout}
			fixtureOK(replaceJSON(f.dir, "checkout-owner.json", ".fixture-", locator, false))
		}
		if f.fault() == "withdraw-after-prepare" {
			fixtureOK(os.Remove(filepath.Join(filepath.Dir(f.req.EvidenceDir), handoffFile)))
		}
		return 0
	case "turn":
		if f.req.Mode == resolutionAssess {
			return f.assessReviewFindings()
		}
		return f.implementationTurn()
	case "collect":
		return f.implementationCollect()
	case "stop":
		return f.implementationStop()
	default:
		panic("invalid implementation operation")
	}
}

func (f fakeBoundary) implementationFacts() implementationPrepared {
	prepared := f.prepared()
	observed := prepared.jobObservation
	// The observation accompanies a fixed sealed binding. A candidate's
	// independently observed current HEAD is carried in its own field.
	if observed.Branch != f.req.Branch || observed.SpecSHA256 != f.req.SpecSHA256 || !observed.DirectTopic {
		prepared.DirectTopic = false
	}
	prepared.jobBinding = f.req.jobBinding
	identity := f.observeContext()
	identity.Policy = "danger-full-access"
	role := fixtureValue(os.ReadFile(filepath.Join(f.dir, "private Codex", "agents", filepath.Base(implementerFile))))
	context := implementationContext{identity, filepath.Join(f.dir, "validation-logs"), true, true, fileDigest{implementerFile, digestBytes(role)}}
	return implementationPrepared{prepared, f.req.Mode, f.req.Attempt, context}
}

func (f fakeBoundary) verifyContinuationRole() {
	role := f.req.Implementation.Role
	staged := fixtureValue(os.ReadFile(filepath.Join(f.req.EvidenceDir, "implementation-role.toml")))
	native := fixtureValue(os.ReadFile(filepath.Join(f.dir, "private Codex", "agents", filepath.Base(implementerFile))))
	if role.Path != implementerFile || role.SHA256 != digestBytes(staged) || string(native) != string(staged) {
		panic("continuation did not use the originally staged implementer role")
	}
}

func (f fakeBoundary) implementationHead() string {
	return strings.TrimSpace(fixtureValue((planningGit{dir: f.checkout}).output("rev-parse", "HEAD")))
}

func (f fakeBoundary) implementationFence(kind string, attempt int) {
	fixtureOK(os.WriteFile(f.ownership(kind), []byte(strconv.Itoa(attempt)), 0600))
}

func (f fakeBoundary) implementationFenced(kind string, attempt int) bool {
	data, err := os.ReadFile(f.ownership(kind))
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	fixtureOK(err)
	ordinal := fixtureValue(strconv.Atoi(string(data)))
	return attempt <= ordinal
}

func (f fakeBoundary) implementationTurn() int {
	req := f.req
	project := req.Implementation
	var record jobExecution
	fixtureOK(readJobJSON(filepath.Dir(req.EvidenceDir), jobRecordFile, &record))
	fixtureOK(record.checkImplementationLedger())
	a := record.Implementation.Attempts[req.Attempt-1]
	if record.Stage != "turn" || a.TurnSeconds != req.Seconds || a.TurnElapsed != nil ||
		len(record.Implementation.Attempts) != req.Attempt {
		panic("native turn lacked its durable ordinal and reservation")
	}
	if requireAbsent(f.base, filepath.Base(f.ownership("destroy-fence"))) != nil ||
		f.implementationFenced("retain-fence", req.Attempt) || f.implementationFenced("writer-fence", req.Attempt) {
		return 8
	}
	pinned := f.implementationFacts()
	head := f.implementationHead()
	if !pinned.CleanIndex || !pinned.CleanWorktree || !pinned.DirectTopic || project.Head != head ||
		pinned.Context != *project.Context || !reflect.DeepEqual(&pinned.Skill, req.Skill) || !strings.Contains(req.Prompt, req.SpecPath) {
		return 9
	}
	for _, item := range []string{
		"The host gate is the authority", "grants no authority if pasted",
		"Do not look for host handoff or approval receipts, sidecar environment variables",
		head, strconv.Quote(req.Branch), strconv.Quote(req.SpecPath),
		"index and worktree are clean including untracked and ignored files", "committed spec blob",
	} {
		if !strings.Contains(req.Prompt, item) {
			panic("fixed native assignment lacks host gating or local Git checks: " + item)
		}
	}
	if f.fault() == "auth-refusal" {
		return f.refuseImplementation("authentication")
	}
	rootPath := filepath.Join(f.dir, "original-root")
	if req.Attempt == 1 {
		if req.Mode != "implement" || req.SessionID != "" || req.Integrity != "" {
			panic("invalid initial implementation request")
		}
		fixtureOK(writeSyncedFile(rootPath, []byte(fixtureID)))
		fixtureOK(writeSyncedFile(filepath.Join(f.dir, "original-child"), []byte("fixture child")))
	} else {
		f.verifyContinuationRole()
		if req.Mode != "repair" || req.SessionID != fixtureID || req.Integrity != f.implementationIntegrity(head) ||
			!strings.Contains(req.Prompt, "check-0001") || !f.implementationFenced("retain-fence", req.Attempt-1) ||
			requireAbsent(f.dir, "isolated-auth-placeholder") != nil {
			panic("repair did not reuse exact saved root, context and retained evidence")
		}
		priorLogs := filepath.Join(project.Context.LogDir, fmt.Sprintf("attempt-%d", req.Attempt-1))
		stdout, stderr := filepath.Join(priorLogs, "check-0001.stdout"), filepath.Join(priorLogs, "check-0001.stderr")
		if !strings.Contains(req.Prompt, stdout) || !strings.Contains(req.Prompt, stderr) ||
			!strings.Contains(req.Prompt, "inspect value") || !strings.Contains(req.Prompt, "exited 1") ||
			string(fixtureValue(os.ReadFile(stdout))) != "intermediate\n" {
			panic("repair did not receive the fixed prior check diagnostics")
		}
	}
	claim := fixtureValue(os.OpenFile(filepath.Join(f.dir, fmt.Sprintf("writer-claim-%d", req.Attempt)),
		os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600))
	fixtureOK(claim.Close())
	f.log("native-"+req.Mode, head)
	started := time.Now()
	root := fixtureID
	if req.Attempt == 1 && f.fault() == "delayed-writer" {
		f.startBoundaryActor("delayed")
	}
	if f.fault() == "wrong-root" && req.Attempt > 1 {
		root = "aaaaaaaa-1111-2222-3333-bbbbbbbbbbbb"
	}
	fmt.Printf("{\"type\":\"thread.started\",\"thread_id\":%q}\n", root)
	fmt.Println(`{"type":"turn.started"}`)
	if f.fault() == "preserve-dirty-turn" {
		fixtureOK(os.WriteFile(filepath.Join(f.dir, "owned-service-running"), nil, 0600))
		fixtureOK(os.Mkdir(filepath.Join(f.dir, reviewOperation(reviewPasses[0])), 0700))
		git := planningGit{dir: f.checkout}
		path := filepath.Join(f.checkout, "mixed")
		fixtureOK(os.WriteFile(path, []byte("staged\x00bytes\n"), 0600))
		fixtureValue(git.output("add", "--", "mixed"))
		fixtureOK(os.WriteFile(path, []byte("unstaged\x00bytes\n"), 0600))
		fixtureOK(os.WriteFile(filepath.Join(f.checkout, "untracked"), []byte("untracked\x00bytes"), 0600))
		fixtureOK(os.WriteFile(filepath.Join(f.checkout, ".git", "info", "exclude"), []byte("/ignored\n"), 0600))
		fixtureOK(os.WriteFile(filepath.Join(f.checkout, "ignored"), []byte("ignored\x00sentinel"), 0600))
		return 12
	}
	result := implementationResult{}
	child := filepath.Join(f.dir, "original-child")
	if f.fault() == "missing-child" && req.Attempt > 1 {
		fixtureOK(os.Remove(child))
	}
	childGone := requireAbsent(f.dir, "original-child") == nil
	if childGone && req.Attempt > 1 {
		result.Blocker = &implementationBlocker{"original_writer_unavailable", "fixture child is unavailable"}
	} else if f.fault() == "scope-blocker" || f.fault() == "sandbox-work" {
		if f.fault() == "sandbox-work" {
			fixtureOK(os.WriteFile(filepath.Join(f.checkout, "uncommitted"), []byte("sandbox-only"), 0600))
		}
		result.Blocker = &implementationBlocker{"scope", "fixture scope blocker"}
	} else {
		candidate := f.commitImplementation(record, req.Attempt)
		result.Candidate = &candidate
	}
	if f.fault() == "drop-turn" {
		return 12
	}
	if f.fault() != "incomplete-events" {
		fmt.Println(`{"type":"turn.completed"}`)
	}
	nativeExit, elapsed := 0, int64((time.Since(started)+time.Millisecond-1)/time.Millisecond)
	f.save("turn.json", implementationTurn{implementationPrepared: pinned, Head: head, Root: root, Integrity: req.Integrity, NativeStatus: "exit", NativeExit: fixtureValue(json.Marshal(nativeExit)), ElapsedMS: &elapsed})
	f.save("result.json", result)
	return 0
}

func (f fakeBoundary) commitImplementation(record jobExecution, ordinal int) string {
	var approved approvedPlan
	fixtureOK(readJobJSON(filepath.Dir(f.req.EvidenceDir), handoffFile, &approved))
	if approved.binding() != record.Binding {
		panic("fixture approval mismatch")
	}
	value := "final"
	if ordinal == 1 {
		value = "intermediate"
		switch f.fault() {
		case "lost-stop", "missing-empty-log", "linked-correction":
			value = "final"
		case "infrastructure":
			value = "environment-error"
		case "timeout-check":
			value = "timeout"
		}
	}
	if ordinal == 2 && f.fault() == "second-check-failure" {
		value = "intermediate"
		fixtureOK(os.WriteFile(filepath.Join(f.checkout, "second-change"), []byte("retained fixture change"), 0600))
	}
	fixtureOK(os.WriteFile(filepath.Join(f.checkout, "application.txt"), []byte(value+"\n"), 0600))
	g := planningGit{dir: f.checkout}
	fixtureValue(g.output("add", "--all"))
	switch f.fault() {
	case "changed-spec", "restored-spec":
		fixtureOK(os.Chmod(filepath.Join(f.checkout, f.req.SpecPath), 0700))
		fixtureValue(g.output("add", "--", f.req.SpecPath))
	case "replace-history":
		if ordinal > 1 {
			fixtureValue(g.output("reset", "--hard", f.req.Commit))
			fixtureOK(os.WriteFile(filepath.Join(f.checkout, "application.txt"), []byte("final\n"), 0600))
			fixtureValue(g.output("add", "--", "application.txt"))
		}
	}
	identity := approved.GitIdentity.environment()
	fixtureValue(g.input("", identity, "commit", "--no-gpg-sign", "-qm", "change fixture value"))
	head := f.implementationHead()
	switch f.fault() {
	case "restored-spec":
		fixtureOK(os.Chmod(filepath.Join(f.checkout, f.req.SpecPath), 0600))
		fixtureValue(g.output("add", "--", f.req.SpecPath))
		fixtureValue(g.input("", identity, "commit", "--no-gpg-sign", "-qm", "restore approved spec mode"))
	case "merge-candidate":
		tree := strings.TrimSpace(fixtureValue(g.output("rev-parse", head+"^{tree}")))
		side := strings.TrimSpace(fixtureValue(g.input("", identity, "commit-tree", tree, "-p", f.req.Commit, "-m", "parallel fixture commit")))
		merge := strings.TrimSpace(fixtureValue(g.input("", identity, "commit-tree", tree, "-p", head, "-p", side, "-m", "fixture merge")))
		fixtureValue(g.output("update-ref", approved.branchRef(), merge, head))
	case "malformed-object":
		raw := fixtureValue(g.output("cat-file", "commit", head))
		for line := range strings.SplitSeq(raw, "\n") {
			if strings.HasPrefix(line, "author ") {
				raw = strings.Replace(raw, line+"\n", line+"\n"+line+"\n", 1)
				break
			}
		}
		malformed := strings.TrimSpace(fixtureValue(g.input(raw, nil, "hash-object", "--literally", "-t", "commit", "-w", "--stdin")))
		fixtureValue(g.output("update-ref", approved.branchRef(), malformed, head))
	}
	if f.fault() == "dirty-candidate" {
		fixtureOK(os.WriteFile(filepath.Join(f.checkout, "late.ignored"), nil, 0600))
	}
	return f.implementationHead()
}

func (f fakeBoundary) refuseImplementation(kind string) int {
	receipt := map[string]any{
		"job_id": f.req.JobID, "attempt": f.req.Attempt, "mode": f.req.Mode,
		"kind": kind, "reason": "fixture refused before work could start", "no_work_started": true,
	}
	if f.req.Review != nil {
		receipt["review_pass"] = f.req.Review.Pass
	}
	f.save("blocked.json", receipt)
	return 17
}

func (f fakeBoundary) implementationCollect() int {
	req := f.req
	var record jobExecution
	fixtureOK(readJobJSON(filepath.Dir(req.EvidenceDir), jobRecordFile, &record))
	attempt := record.Implementation.Attempts[req.Attempt-1]
	claimName := fmt.Sprintf("collector-claim-%d", req.Attempt)
	if req.Resolution != nil {
		claimName = req.Resolution.Claim
		if record.Stage != "resolution" || attempt.Resolution.Assessment.Elapsed == nil ||
			attempt.Resolution.Collection.Elapsed != nil || attempt.Resolution.Collection.Seconds != *req.Implementation.CheckSeconds ||
			requireAbsent(f.dir, "resolution-assess") == nil {
			panic("correction collect lacked its own durable reservation")
		}
	} else if record.Stage != "collect" || attempt.TurnElapsed == nil || !reflect.DeepEqual(attempt.CheckSeconds, req.Implementation.CheckSeconds) {
		panic("collect lacked its durable reservation")
	}
	claim, err := os.OpenFile(filepath.Join(f.dir, claimName),
		os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return 10
	}
	fixtureOK(claim.Close())
	f.implementationFence("writer-fence", req.Attempt)
	if f.fault() == "delayed-writer" && req.Attempt == 1 {
		fixtureOK(os.WriteFile(f.ownership("release-delayed"), nil, 0600))
		if !waitForFile(f.ownership("delayed-result")) ||
			string(fixtureValue(os.ReadFile(f.ownership("delayed-result")))) != "fenced" ||
			requireAbsent(f.dir, "delayed-write") != nil {
			panic("delayed writer ran after the collection fence")
		}
	}
	if f.fault() == "collect-refusal" {
		return f.refuseImplementation("prerequisite")
	}
	initial := f.implementationFacts()
	head := f.implementationHead()
	bundle := filepath.Join(req.ArtifactDir, "candidate.bundle")
	g := planningGit{dir: f.checkout}
	prerequisite, ref := req.Commit, "refs/heads/"+req.Branch
	if f.fault() == "wrong-prerequisite" {
		prerequisite = req.Parent
	}
	if f.fault() == "wrong-ref" {
		fixtureValue(g.output("update-ref", "refs/heads/wrong", head))
		ref = "refs/heads/wrong"
	}
	fixtureValue(g.output("bundle", "create", bundle, ref, "^"+prerequisite))
	switch f.fault() {
	case "drop-collect", "preserve-lost-collect":
		return 12
	case "bad-pack":
		file := fixtureValue(os.OpenFile(bundle, os.O_RDWR, 0))
		info := fixtureValue(file.Stat())
		fixtureOK(file.Truncate(info.Size() - 10))
		fixtureOK(file.Close())
	}
	result := implementationCollection{
		jobObservation: initial.jobObservation, Mode: req.Mode, Attempt: req.Attempt,
		ResolutionSHA256: resolutionDispatchDigest(req.Resolution),
		Context:          initial.Context, Root: req.SessionID, Candidate: head, Fenced: true, WriterQuiescent: true, Quiescent: true,
		Checks: []implementationCheckReceipt{}, Unrun: []string{},
	}
	if f.fault() == "wrong-oid" {
		result.Candidate = req.Commit
	}
	switch f.fault() {
	case "not-quiescent":
		result.Quiescent = false
	case "writer-not-quiescent":
		result.WriterQuiescent = false
	case "no-writer-fence":
		result.Fenced = false
	}
	results, unrun, elapsed := f.implementationChecks(g, head)
	result.Checks, result.Unrun, result.ElapsedMS = results, unrun, &elapsed
	result.BundleSHA256 = fixtureImplementationStream(bundle).SHA256
	if f.implementationHead() != head || f.implementationFacts().jobObservation != initial.jobObservation {
		return 15
	}
	f.save("collected.json", result)
	switch f.fault() {
	case "missing-check-exit", "unicode-check-key":
		file := filepath.Join(req.ArtifactDir, "collected.json")
		data := fixtureValue(os.ReadFile(file))
		word := `"exit":1,`
		replacement := ""
		if f.fault() == "unicode-check-key" {
			word = `"status":"exit",`
			replacement = `"status":"signal","ſtatus":"exit",`
		}
		if !strings.Contains(string(data), word) {
			panic("fixture did not alter the intended check receipt")
		}
		fixtureOK(os.WriteFile(file, []byte(strings.Replace(string(data), word, replacement, 1)), 0600))
	}
	if f.fault() == "duplicate-collect" {
		// The second claim must fail without executing checks.
		if f.implementationCollect() != 10 {
			panic("duplicate collect was accepted")
		}
	}
	return 0
}

func (f fakeBoundary) implementationChecks(g planningGit, head string) ([]implementationCheckReceipt, []string, int64) {
	plan := *f.req.Implementation.Checks
	checks, unrun := []implementationCheckReceipt{}, []string{}
	if len(plan) == 0 {
		return checks, unrun, 0
	}
	checkout := filepath.Join(f.dir, fmt.Sprintf("check-%d", f.req.Attempt))
	fixtureValue(g.output("worktree", "add", "--detach", checkout, head))
	defer func() { fixtureValue(g.output("worktree", "remove", "--force", checkout)) }()
	if requireAbsent(checkout, "isolated-auth-placeholder") != nil {
		panic("check checkout inherited auth")
	}
	verifyGit := func() {
		checkGit := planningGit{dir: checkout}
		if fixtureValue(checkGit.output("rev-parse", "HEAD")) != head+"\n" ||
			fixtureValue(checkGit.output("status", "--porcelain", "--untracked-files=no")) != "" {
			panic("the fixture check changed tracked inputs or revision")
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(*f.req.Implementation.CheckSeconds)*time.Second)
	defer cancel()
	logs := filepath.Join(f.req.Implementation.Context.LogDir, fmt.Sprintf("attempt-%d", f.req.Attempt))
	if f.req.Resolution != nil {
		logs = filepath.Join(f.req.Implementation.Context.LogDir, "resolution")
	}
	fixtureOK(os.MkdirAll(logs, 0700))
	var active time.Duration
	for i, check := range plan {
		verifyGit()
		args := check.Argv
		processCtx := ctx
		stop := func() {}
		if f.fault() == "timeout-check" {
			processCtx, stop = context.WithTimeout(ctx, 15*time.Millisecond)
		}
		cmd := boundedCommand(processCtx, checkout, args[0], args[1:]...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "GIT_CONFIG_GLOBAL=" + os.DevNull,
			"GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0"}
		stdout, stderr := implementationLog(i, "stdout"), implementationLog(i, "stderr")
		outPath, errPath := filepath.Join(logs, stdout), filepath.Join(logs, stderr)
		out := fixtureValue(os.OpenFile(outPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600))
		diagnostic := fixtureValue(os.OpenFile(errPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600))
		cmd.Stdout, cmd.Stderr = out, diagnostic
		started := time.Now()
		runErr := cmd.Run()
		active += time.Since(started)
		receipt := implementationCheckReceipt{Name: check.Name, Argv: check.Argv, Revision: head, Status: "exit", Exit: json.RawMessage("null"), InputsVerified: true}
		switch {
		case processCtx.Err() != nil:
			receipt.Status = "timeout"
		case cmd.ProcessState == nil:
			receipt.Status = "launch"
		case !cmd.ProcessState.Exited():
			receipt.Status = "signal"
		default:
			code := cmd.ProcessState.ExitCode()
			receipt.Exit = fixtureValue(json.Marshal(code))
		}
		stop()
		fixtureOK(out.Close())
		fixtureOK(diagnostic.Close())
		receipt.Stdout, receipt.Stderr = fixtureImplementationStream(outPath), fixtureImplementationStream(errPath)
		transferredOut, transferredErr := filepath.Join(f.req.ArtifactDir, stdout), filepath.Join(f.req.ArtifactDir, stderr)
		copyFixtureFile(outPath, transferredOut)
		copyFixtureFile(errPath, transferredErr)
		verifyGit()
		switch f.fault() {
		case "wrong-check-revision":
			receipt.Revision = f.req.Commit
		case "wrong-check-argv":
			receipt.Argv = []string{"wrong"}
		case "missing-log":
			fixtureOK(os.Remove(transferredErr))
		case "symlink-log":
			fixtureOK(os.Remove(transferredErr))
			fixtureOK(os.Symlink(stdout, transferredErr))
		case "oversized-log":
			fixtureOK(os.Truncate(filepath.Join(f.req.ArtifactDir, stdout), implementationByteLimit+1))
		case "altered-log":
			fixtureOK(os.WriteFile(filepath.Join(f.req.ArtifactDir, stdout), []byte("altered"), 0600))
		case "changed-check-input":
			receipt.InputsVerified = false
		case "missing-empty-log":
			if i == 1 {
				if *receipt.Stderr.Bytes != 0 {
					panic("fixture expected an empty check stream")
				}
				fixtureOK(os.Remove(transferredErr))
			}
		}
		checks = append(checks, receipt)
		if runErr != nil || receipt.Status != "exit" {
			for _, remaining := range plan[i+1:] {
				unrun = append(unrun, remaining.Name)
			}
			break
		}
	}
	if f.fault() == "bad-unrun" {
		unrun = []string{}
	}
	return checks, unrun, int64((active + time.Millisecond - 1) / time.Millisecond)
}

func fixtureImplementationStream(path string) implementationStream {
	data := fixtureValue(os.ReadFile(path))
	count := int64(len(data))
	return implementationStream{&count, fmt.Sprintf("%x", sha256.Sum256(data))}
}

func (f fakeBoundary) implementationIntegrity(candidate string) string {
	root := fixtureValue(os.ReadFile(filepath.Join(f.dir, "original-root")))
	return digestBytes(append(root, candidate...))
}

func (f fakeBoundary) implementationStop() int {
	req := f.req
	switch req.Mode {
	case "implementation_destroy":
		var cleanup jobCleanup
		fixtureOK(readJobJSON(filepath.Dir(req.EvidenceDir), jobCleanupFile, &cleanup))
		if cleanup.Binding != req.jobBinding || cleanup.Confirmed || cleanup.Receipt != filepath.Base(req.ArtifactDir) {
			panic("unrecorded implementation destroy")
		}
		fixtureOK(os.WriteFile(f.ownership("destroy-fence"), nil, 0600))
		if req.ReviewFence && !f.reapReviewWorker() {
			return 12
		}
		if f.fault() == "lost-stop" && requireAbsent(f.dir, "boundary checkout") != nil {
			var record jobExecution
			fixtureOK(readJobJSON(filepath.Dir(req.EvidenceDir), jobRecordFile, &record))
			attempt := record.Implementation.Attempts[len(record.Implementation.Attempts)-1]
			if record.Stage != "collect" && record.Stage != "review" || attempt.Validation != "passed" ||
				attempt.Candidate != f.implementationHead() || !proposalDigest.MatchString(attempt.CollectionSHA256) {
				panic("destroy preceded durable candidate and evidence")
			}
		}
		fixtureOK(os.RemoveAll(f.dir))
		f.save("stopped.json", implementationDestroyed{jobStopped: jobStopped{req.JobID, true, true}, Mode: req.Mode, Fenced: true, ReviewsRemoved: req.ReviewFence && f.fault() != "review-destroy-unacknowledged"})
		if f.fault() == "lost-stop" || f.fault() == "review-lost-stop" {
			return 10
		}
	case "implementation_retain", "implementation_recheck":
		preserve := filepath.Base(filepath.Dir(filepath.Dir(req.ArtifactDir))) == jobPreservationDir
		if preserve {
			var intent jobPreservationIntent
			fixtureOK(readImplementationJSON(filepath.Dir(filepath.Dir(req.ArtifactDir)), "intent.json", &intent))
			claimed := intent.request(req.EvidenceDir, req.ReviewFence)
			claimed.ArtifactDir = req.ArtifactDir
			if !reflect.DeepEqual(req, claimed) || req.SessionID != "" || req.Implementation.Head != "" {
				panic("preservation reached stop without exact root-less intent")
			}
		}
		if req.Mode == "implementation_recheck" && req.Resolution == nil {
			var record jobExecution
			fixtureOK(readJobJSON(filepath.Dir(req.EvidenceDir), jobRecordFile, &record))
			fixtureOK(record.checkImplementationLedger())
			if record.Stage != "verify_retained" || record.Outcome != "pending" {
				panic("retained verification lacked its durable intent")
			}
		}
		if f.fault() == "lost-retain" || f.fault() == "preserve-unreachable" || !preserve &&
			(f.fault() == "preserve-dirty-turn" || f.fault() == "preserve-incomplete-prepare" || f.fault() == "preserve-lost-collect") {
			return 11
		}
		f.implementationFence("retain-fence", req.Attempt)
		if req.SessionID == "" {
			f.implementationFence("retain-fence", int(^uint(0)>>1))
		}
		auth := filepath.Join(f.dir, "isolated-auth-placeholder")
		if err := os.Remove(auth); err != nil && !errors.Is(err, os.ErrNotExist) {
			return 8
		}
		if req.ReviewFence {
			if !f.reapReviewWorker() {
				return 12
			}
			for _, pass := range reviewPasses {
				fixtureOK(os.RemoveAll(filepath.Join(f.dir, reviewOperation(pass))))
				fixtureOK(os.RemoveAll(filepath.Join(f.dir, "replacement-"+pass)))
			}
		}
		removed, only, permanent := false, false, req.SessionID == ""
		receipt := implementationRetained{JobID: req.JobID, Mode: req.Mode, Attempt: req.Attempt,
			ClosedThrough: req.Attempt, ReviewsRemoved: req.ReviewFence && f.fault() != "review-retain-unacknowledged", Quiescent: true, Removed: &removed, ServicesGone: true, AuthGone: true, SandboxWork: &only, PermanentlyFenced: &permanent}
		if preserve {
			// Exercise the all-attempt fence before any checkout observation.
			if !f.implementationFenced("retain-fence", req.Attempt+1) {
				panic("delayed claim would enter before observation")
			}
			if f.fault() == "preserve-dirty-turn" {
				delayed := f
				fixtureOK(readImplementationJSON(filepath.Join(req.EvidenceDir, "implementation-1", "turn"), "invocation.json", &delayed.req))
				if delayed.implementationTurn() != 8 {
					panic("delayed native turn reached the writer")
				}
				fixtureOK(os.Remove(filepath.Join(f.dir, "owned-service-running")))
			}
			only = true
			var locator retainedCheckout
			if err := readImplementationJSON(f.dir, "checkout-owner.json", &locator); err == nil {
				fixtureValue(os.Stat(locator.Checkout))
				receipt.CheckoutLocator = &locator
			} else if !errors.Is(err, os.ErrNotExist) {
				panic(err)
			}
		} else if _, err := os.Stat(f.checkout); err == nil {
			observed := f.implementationFacts()
			head := f.implementationHead()
			only = req.Implementation.Head == "" || !observed.CleanIndex || !observed.CleanWorktree || (head != req.Commit && head != req.Implementation.Head)
			if req.SessionID != "" {
				receipt.Observation, receipt.Context = &observed.jobObservation, &observed.Context
				receipt.Codex, receipt.Skill = observed.Codex, &observed.Skill
				receipt.Root, receipt.Candidate, receipt.Integrity = fixtureID, head, f.implementationIntegrity(head)
				if req.Mode == "implementation_recheck" && f.fault() == "wrong-context" {
					receipt.Context.Private = "replaced"
				}
			}
		}
		if req.Resolution != nil {
			receipt.Resolution = f.resolutionObservation()
		}
		f.save("stopped.json", receipt)
		if req.Mode == "implementation_recheck" && f.fault() == "orphan-during-recheck" {
			fixtureOK(os.Symlink(f.base, filepath.Join(req.EvidenceDir, fmt.Sprintf("implementation-%d", req.Attempt+1))))
		}
	default:
		panic("invalid implementation stop")
	}
	return 0
}

func (f fakeBoundary) reapReviewWorker() bool {
	if requireAbsent(f.base, filepath.Base(f.ownership("review-supervisor-registered"))) == nil {
		return true
	}
	fixtureOK(os.WriteFile(f.ownership("review-stop"), nil, 0600))
	return waitForFile(f.ownership("review-worker-reaped"))
}
