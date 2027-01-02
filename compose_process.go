package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"syscall"
	"time"
)

func (g composeGuestRun) nativeLayout() (composeDiscovery, error) {
	implementation := g.req.Job.Implementation != nil
	files, err := composeNativeFiles(g.nativeDir, implementation)
	return composeDiscovery{dir: g.nativeDir, checkout: g.checkout(), home: filepath.Join(g.nativeDir, "codex"), codex: g.codex, files: files, nativeUID: composeNativeUID}, err
}

func (g composeGuestRun) stageNative(p composeDiscovery) (err error) {
	if err := os.Mkdir(p.dir, 0755); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, removeComposeNative(p.dir))
		}
	}()
	for _, dir := range []string{"home", "tmp", "codex"} {
		if err := os.Mkdir(filepath.Join(p.dir, dir), 0700); err != nil {
			return err
		}
	}
	if err := p.stageFiles(); err != nil {
		return err
	}
	for _, dir := range []string{"home", "tmp", "codex"} {
		if err := g.chown(filepath.Join(p.dir, dir), composeNativeUID); err != nil {
			return err
		}
	}
	if err := os.Mkdir(filepath.Join(p.dir, "tmp", "runtime"), 0700); err != nil {
		return err
	}
	if err := g.chown(filepath.Join(p.dir, "tmp", "runtime"), composeNativeUID); err != nil {
		return err
	}
	if err := g.protect(p); err != nil {
		return err
	}
	return nil
}

func (g composeGuestRun) prepareNative(ctx context.Context) (err error) {
	p, err := g.nativeLayout()
	if err != nil {
		return err
	}
	if g.req.Version == jobAgreement {
		if err := checkComposeSkill(g.in, g.req.Job.Skill); err != nil {
			return err
		}
	}
	if g.req.Job.Implementation != nil {
		identity := g.req.Job.Implementation.Identity
		if identity == nil {
			return errors.New("approved Git identity missing")
		}
		for _, value := range []string{identity.AuthorName, identity.AuthorEmail, identity.CommitterName, identity.CommitterEmail} {
			if value == "" || value != strings.TrimSpace(value) || strings.ContainsAny(value, "<>\r\n\x00") {
				return errors.New("invalid approved Git identity")
			}
		}
		role, err := os.ReadFile(filepath.Join(g.in, "role.toml"))
		if err != nil || !bytes.Equal(role, p.files[implementerFile]) || g.req.Job.Implementation.Role != g.composeRole() {
			return errors.New("transferred role is different from the pinned implementer")
		}
	}
	if err := g.stageNative(p); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, removeComposeNative(p.dir)) }()
	return g.preflight(ctx, p)
}

func verifyComposeNative(ctx context.Context, p composeDiscovery) error {
	root, err := os.OpenRoot(filepath.Dir(p.codex))
	if err != nil {
		return err
	}
	defer root.Close()
	if !matchesComposeExecutable(ctx, root, filepath.Base(p.codex), composeDiscoveryRuntime) {
		return errors.New("job image does not contain the pinned Linux amd64 Codex executable")
	}
	if !matchesComposeExecutable(ctx, root, "codex-code-mode-host", composeCodeModeHost) ||
		!matchesComposeExecutable(ctx, root, "codex-exec-server", composeExecServer) {
		return errComposeModelTools
	}
	version, err := p.command(ctx, p.codex, "--version").Output()
	if err != nil || strings.TrimSpace(string(version)) != composeDiscoveryVersion {
		return errors.New("job image runtime version differs from discovery")
	}
	return p.discover(ctx)
}

func matchesComposeExecutable(ctx context.Context, root *os.Root, name, digest string) bool {
	identity, err := identifyInputFile(ctx, root, name, nil)
	return err == nil && identity.Target == filepath.Join(root.Name(), name) &&
		identity.Mode.Perm()&0005 == 0005 && identity.Mode.Perm()&0022 == 0 && identity.SHA256 == digest
}

func (g *composeGuestRun) turn(control context.Context) (turnErr error) {
	p, err := g.nativeLayout()
	if err != nil {
		return err
	}
	req := g.req.Job
	operation := g.req.Proof
	schema := jobResultSchema
	prompt := fmt.Sprintf("$wranglr-execution\nUse sandbox readiness mode. Read the approved spec %q from the raw committed Git blob at %s and return the exact readiness schema. Use only read-only inspection.", req.SpecPath, req.Commit)
	head := req.executionStart()
	switch {
	case g.req.Version == 1:
		schema = `{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}`
		prompt = "This is the Wranglr setup proof in the disposable job. Reply with {\"ok\":true}. Use read-only inspection only."
		head = operation.Revision
		if _, err := os.Lstat(filepath.Join(g.private(), "validated.json")); err != nil {
			return errors.New("setup project validation has not completed")
		}
		if operation.Mode != "start" && (operation.Mode != "resume" || !sessionPattern.MatchString(operation.SessionID) || g.state.Session != operation.SessionID) {
			return errors.New("setup continuation does not match the exact observed root")
		}
	case req.Implementation != nil:
		schema, prompt = implementationResultSchema, req.Prompt
		if req.Implementation.FinalRepair != nil {
			head = req.Implementation.FinalRepair.Head
		}
		if req.Mode == validationRepairMode {
			head = req.Implementation.Head
			diagnostics, err := g.repairDiagnostics(control)
			if err != nil {
				return g.refuseTurn("isolation", "failed collection diagnostics differ from repair assignment")
			}
			prompt += diagnostics
		}
	}
	if g.req.Version == jobAgreement {
		if err := g.checkTurnBinding(true); err != nil {
			return g.refuseTurn("isolation", "prepared launch binding changed")
		}
	}
	if err := g.verifyCheckout(control, g.checkout(), head, true); err != nil {
		return g.refuseTurn("isolation", "prepared Git binding changed")
	}
	if err := g.stageNative(p); err != nil {
		return g.refuseTurn("isolation", "private native state could not be staged")
	}
	defer func() { turnErr = errors.Join(turnErr, removeComposeNative(p.dir)) }()
	if err := g.preflight(control, p); err != nil {
		if errors.Is(err, errComposeModelTools) {
			if req.Implementation == nil {
				return errComposeModelTools
			}
			return g.refuseTurn("isolation", errComposeModelTools.Error())
		}
		return g.refuseTurn("isolation", "pinned runtime, explicit role, native skill verification failed")
	}
	if g.action == composeReadOnlyTurn {
		if err := g.readOnly(control, p, head); err != nil {
			return err
		}
	}
	if err := g.reap(); err != nil {
		return g.refuseTurn("isolation", "preflight did not reach quiescence")
	}
	contents, err := os.ReadFile(filepath.Join(g.in, "schema.json"))
	if err != nil || string(contents) != schema || strings.TrimSpace(prompt) == "" {
		return g.refuseTurn("isolation", "supplied result schema or prompt is invalid")
	}
	program := filepath.Join(p.dir, "tmp")
	result := filepath.Join(program, "native-result.json")
	schemaDest := filepath.Join(program, "native-schema.json")
	for _, p := range []string{result, schemaDest} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := os.WriteFile(schemaDest, contents, 0444); err != nil {
		return err
	}
	if err := errors.Join(p.checkFiles(control), g.verifyCheckout(control, g.checkout(), head, true)); err != nil {
		return g.refuseTurn("isolation", "verified launch inputs changed")
	}
	args := []string{"exec", "--strict-config", "--json", "--output-schema", schemaDest, "--output-last-message", result}
	if operation.Mode == "resume" {
		args = append(args, "resume", operation.SessionID)
	}
	args = append(args, "-")
	if operation.Mode == "resume" {
		if err := g.restoreComposeRollout(control, p); err != nil {
			return errors.New("exact setup session state could not be restored")
		}
	}
	if req.Implementation != nil && !g.verifyWriterGitIdentity(control, p) {
		return g.refuseTurn("isolation", "approved writer Git identity could not be verified")
	}
	authDigest, err := copyComposeAuth(g.authSource, p.home, g.chown, g.authOwner)
	if err != nil {
		return g.refuseTurn("authentication", "approved isolated native login file is unavailable or unsafe")
	}
	if operation.Mode == "resume" && g.state.SetupLoginHash != fmt.Sprintf("%x", authDigest) {
		return errComposeAuthRefresh
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(g.req.BudgetMS)*time.Millisecond)
	defer cancel()
	cmd := p.command(ctx, p.codex, args...)
	cmd.Stdin = strings.NewReader(prompt)
	if g.state.Identity != nil {
		cmd.Env = append(cmd.Env, g.state.Identity.environment()...)
	}
	run, runErr := g.process(ctx, cmd, g.out, "stdout", "stderr")
	postflight, cancelPostflight := context.WithTimeout(context.Background(), operationTimeout)
	defer cancelPostflight()
	authPath := filepath.Join(p.home, composeNativeAuthName)
	var refreshErr error
	if g.req.Version == 1 && operation.Mode == "start" && run.Status == "exit" && run.code() == nil {
		h := sha256.New()
		writer := &composeLimitedWriter{w: h, left: smallFileLimit}
		if err := copyComposeOutput(postflight, authPath, writer); err != nil || !bytes.Equal(h.Sum(nil), authDigest[:]) {
			refreshErr = errComposeAuthRefresh
		}
	}
	if err := removeComposeNative(authPath); err != nil {
		runErr = errors.Join(runErr, err)
	}
	if run.Status == "launch" && runErr == nil {
		return g.refuseTurn("process_start", "native executable could not start")
	}
	var preserved error
	if _, e := os.Lstat(result); e == nil {
		preserved = g.admitLastMessage(result)
	} else if !errors.Is(e, os.ErrNotExist) {
		preserved = e
	}
	if err := errors.Join(saveJSON(g.out, "native-status.json", run), runErr, preserved, refreshErr); err != nil {
		return err
	}
	if g.action == composeReadOnlyTurn {
		if err := g.verifyCheckout(postflight, g.checkout(), head, true); err != nil {
			return errors.New("read-only turn checkout could not be verified after native execution")
		}
	}
	code := run.code()
	if g.req.Version == 1 {
		if code != nil {
			return nil
		}
		root, err := readNativeEvents(g.out, true)
		if err != nil || operation.Mode == "resume" && root != g.state.Session {
			return errors.New("setup proof did not observe the expected native root")
		}
		if err := finalResult(g.out, "result.json"); err != nil {
			return err
		}
		raw, err := os.ReadFile(filepath.Join(g.out, "result.json"))
		if err != nil {
			return err
		}
		if err := writeSyncedFile(filepath.Join(g.private(), operation.Mode+".json"), raw); err != nil {
			return err
		}
		if operation.Mode == "start" {
			rel, err := g.saveComposeRollout(postflight, p, root)
			if err != nil {
				return errors.New("exact native setup session state could not be preserved")
			}
			g.state.SetupRollout = rel
			g.state.SetupLoginHash = fmt.Sprintf("%x", authDigest)
		} else {
			g.state.SetupLoginHash = ""
		}
		g.state.Session = root
		return g.save()
	}
	if g.state.Implementation == nil {
		if run.Status != "exit" {
			return nil
		}
		if err := saveJSON(g.out, "turn.json", jobTurnEvidence{g.state.Prepared, run.Exit, &run.Elapsed}); err != nil {
			return err
		}
		if code != nil {
			return nil
		}
		if _, err := readNativeEvents(g.out, true); err != nil {
			return err
		}
		raw, err := os.ReadFile(filepath.Join(p.dir, composeSkillPath))
		if err != nil {
			return err
		}
		expected := jobResult{true, req.SpecSHA256, readinessMarker(raw)}
		if err := checkJobResult(g.out, expected); err != nil {
			return err
		}
		g.state.Readiness = &expected
		return g.save()
	}
	turn := implementationTurn{implementationPrepared: *g.state.Implementation, Head: head, NativeStatus: run.Status, ElapsedMS: &run.Elapsed}
	turn.Mode, turn.Attempt = req.Mode, req.Attempt
	turn.ValidationProof = req.Implementation.validationProof()
	turn.NativeExit, _ = json.Marshal(run.Exit)
	if err := saveJSON(g.out, "turn.json", turn); err != nil {
		return err
	}
	if code == nil {
		root, err := readNativeEvents(g.out, true)
		if err != nil {
			return err
		}
		if err := requireComposeResult(g.out); err != nil {
			return err
		}
		if req.Mode == validationRepairMode || req.Implementation.FinalRepair != nil {
			if root == g.state.Session || req.Implementation.FinalRepair != nil && root == req.Implementation.FinalRepair.Root {
				return errors.New("validation repair reused the original root")
			}
			result, err := checkImplementationResult(g.out, head)
			if err != nil {
				return err
			}
			if result.Blocker != nil {
				if err := g.verifyCheckout(postflight, g.checkout(), head, true); err != nil {
					return fmt.Errorf("validation repair blocker did not preserve the failed checkout: %w", err)
				}
			}
			g.state.ValidationProof = turn.ValidationProof
		}
		turn.Root, g.state.Session = root, root
		if err := g.save(); err != nil {
			return err
		}
	}
	return saveJSON(g.out, "turn.json", turn)
}

var composeGitIdentityRecord = regexp.MustCompile(`^([^<>\r\n\x00]+ <[^<>\r\n\x00]+>) [0-9]+ [+-][0-9]{4}\n$`)

func (g composeGuestRun) verifyWriterGitIdentity(control context.Context, p composeDiscovery) bool {
	id := g.state.Identity
	if id == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(control, nativeTimeout)
	defer cancel()
	env := composeWriterShellEnvironment(p.dir)
	probe := func(args ...string) (string, bool) {
		// Use the same credentials and checkout as the native launch. Git
		// resolves the repository through ownership without a safe.directory override.
		cmd := p.command(ctx, "/usr/bin/git", args...)
		cmd.Env = make([]string, 0, len(env))
		for key, value := range env {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
		var stdout bytes.Buffer
		capture := &composeLimitedWriter{w: &stdout, left: smallFileLimit}
		cmd.Stdout = capture
		run := g.identityProbe
		if run == nil {
			run = (*exec.Cmd).Run
		}
		err := run(cmd)
		return stdout.String(), err == nil && !capture.failed && ctx.Err() == nil
	}
	for _, check := range []struct{ key, value string }{
		{"author.name", id.AuthorName}, {"author.email", id.AuthorEmail},
		{"committer.name", id.CommitterName}, {"committer.email", id.CommitterEmail},
	} {
		val, ok := probe("config", "--local", "--no-includes", "--null", "--get-all", check.key)
		if !ok || val != check.value+"\x00" {
			return false
		}
	}
	identities := id.identities()
	for i, variable := range []string{"GIT_AUTHOR_IDENT", "GIT_COMMITTER_IDENT"} {
		val, ok := probe("var", variable)
		match := composeGitIdentityRecord.FindStringSubmatch(val)
		if !ok || match == nil || match[1] != identities[i] {
			return false
		}
	}
	return true
}

func (g composeGuestRun) admitLastMessage(path string) error {
	f, err := os.OpenFile(filepath.Join(g.out, "result.json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	writer := &composeLimitedWriter{w: f, left: smallFileLimit}
	return errors.Join(copyComposeOutput(context.Background(), path, writer), f.Close())
}

func (g composeGuestRun) refuseTurn(kind, reason string) error {
	req := g.req.Job
	if req.Implementation == nil {
		return errors.New(reason)
	}
	for _, name := range []string{"stdout", "stderr"} {
		path := filepath.Join(g.out, name)
		if err := os.WriteFile(path, nil, 0600); err != nil {
			return err
		}
	}
	if err := saveJSON(g.out, "blocked.json", map[string]any{"job_id": req.JobID, "attempt": req.Attempt, "mode": req.Mode,
		"kind": kind, "reason": reason, "no_work_started": true,
	}); err != nil {
		return err
	}
	return saveJSON(g.out, "native-status.json", composeNativeStatus{Status: "launch"})
}

func composeRunProcess(ctx context.Context, cmd *exec.Cmd, out, stdout, stderr string) (composeNativeStatus, error) {
	return captureComposeProcess(ctx, cmd, out, stdout, stderr, composeReap)
}

func captureComposeProcess(ctx context.Context, cmd *exec.Cmd, out, stdout, stderr string, reap func() error) (composeNativeStatus, error) {
	// Only configured checks use implementationLog streams.
	var sample func() composeTaskSample
	if strings.HasPrefix(stderr, "check-") {
		root, localEvents := composeTaskRoot()
		sample = func() composeTaskSample { return sampleComposeTasks(root, localEvents) }
	}
	return superviseComposeProcess(ctx, cmd, out, stdout, stderr, reap, sample)
}

func superviseComposeProcess(ctx context.Context, cmd *exec.Cmd, out, stdout, stderr string, reap func() error, sample func() composeTaskSample) (composeNativeStatus, error) {
	var status composeNativeStatus
	files := make([]*os.File, 0, 2)
	for _, name := range []string{stdout, stderr} {
		f, err := os.OpenFile(filepath.Join(out, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			for _, opened := range files {
				_ = opened.Close()
			}
			return status, err
		}
		files = append(files, f)
	}
	defer files[0].Close()
	defer files[1].Close()
	stdoutCapture := &composeLimitedWriter{w: files[0], left: implementationByteLimit}
	stderrCapture := &composeLimitedWriter{w: files[1], left: implementationByteLimit}
	cmd.Stdout, cmd.Stderr = stdoutCapture, stderrCapture
	var taskOut, taskErr composeTaskStream
	var before composeTaskSample
	if sample != nil {
		before = sample()
		taskOut.Writer, taskErr.Writer = stdoutCapture, stderrCapture
		cmd.Stdout, cmd.Stderr = &taskOut, &taskErr
	}
	recordExhaustion := func() {
		if evidence, ok := ctx.Value(composeDiagnosticKey{}).(*composeTaskEvidence); ok {
			*evidence = composeTaskEvidence(sample().diagnostic(before))
		}
	}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	start := time.Now()
	if err := ctx.Err(); err != nil {
		return status, err
	}
	if err := cmd.Start(); err != nil {
		if sample != nil && errors.Is(err, syscall.EAGAIN) {
			recordExhaustion()
		}
		status.Status, status.Elapsed = "launch", 1
		return status, nil
	}
	err := cmd.Wait()
	processContext := ctx.Err()
	status.Elapsed = int64((time.Since(start) + time.Millisecond - 1) / time.Millisecond)
	if reapErr := reap(); reapErr != nil {
		return status, reapErr
	}
	if taskOut.exhausted || taskErr.exhausted {
		recordExhaustion()
	}
	if stdoutCapture.failed || stderrCapture.failed {
		return status, errors.New("process stream exceeded transfer limits or could not be captured")
	}
	switch {
	case errors.Is(processContext, context.DeadlineExceeded):
		status.Status = "timeout"
	case processContext != nil:
		status.Status = "canceled"
	case errors.Is(err, exec.ErrWaitDelay):
		return status, errors.New("process streams did not close within the boundary grace period")
	case cmd.ProcessState != nil && cmd.ProcessState.Exited():
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) {
			return status, errors.New("could not preserve the original process streams")
		}
		code := cmd.ProcessState.ExitCode()
		status.Status, status.Exit = "exit", &code
	case cmd.ProcessState != nil:
		status.Status = "signal"
	default:
		return status, errors.New("missing observed process status")
	}
	return status, nil
}

func composeReap() error {
	if os.Getpid() != 1 {
		return errors.New("cannot reap outside the owned PID namespace")
	}
	if err := syscall.Kill(-1, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	deadline := time.Now().Add(time.Second)
	for {
		var status syscall.WaitStatus
		pid, err := syscall.Wait4(-1, &status, syscall.WNOHANG, nil)
		if errors.Is(err, syscall.ECHILD) {
			return nil
		}
		if err != nil {
			return err
		}
		if pid == 0 {
			if !time.Now().Before(deadline) {
				return errors.New("descendants did not quiesce inside the job namespace")
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
}

func (g *composeGuestRun) check(control context.Context) (err error) {
	phase := composeGuestCheckInputs
	defer func() {
		if err != nil {
			err = errors.Join(phase, err)
		}
	}()
	isProof := g.action == "proof-validate"
	candidate := g.state.Candidate
	if isProof {
		if g.req.Version != 1 || g.state.Session != "" {
			return errors.New("setup validation must run before the first proof turn")
		}
		candidate = g.req.Proof.Revision
	} else if g.req.Job.Mode == finalMode {
		if g.state.Implementation != nil || g.state.Session != "" || g.req.Job.Implementation == nil || candidate == "" || g.req.Job.Implementation.Head != candidate {
			return errors.New("invalid final check boundary")
		}
	} else if err := g.checkTurnBinding(false); err != nil {
		return err
	} else if candidate == "" || g.req.Job.Implementation.Head != candidate {
		return errors.New("no sealed candidate for checks")
	}
	if g.state.Terminal != g.req.Terminal {
		return errors.New("check intent differs from the offline seed")
	}
	var dispatch string
	if g.state.Terminal != "" {
		i := g.req.Position
		if isProof || g.req.Job.Mode != finalMode || g.req.Owner != g.state.Owner ||
			i < 0 || i >= len(g.state.TerminalPlan) || i != g.state.TerminalNext ||
			!reflect.DeepEqual(g.state.TerminalPlan[i], g.req.Check) {
			return errors.New("check position or command differs from the offline seed")
		}
		dispatch = terminalCheckDispatch(g.state.Terminal, g.state.Owner, i, candidate)
	}
	if err := validateImplementationChecks([]implementationCheck{g.req.Check}); err != nil {
		return err
	}
	if err := g.verifyCheckout(control, g.checkout(), candidate, true); err != nil {
		return err
	}
	phase = composeGuestCheckStage
	checkout, checkState, err := g.stageCheck(control, candidate)
	if err != nil {
		return err
	}
	defer os.RemoveAll(checkout)
	if err := checkState.verifyCheckout(control, checkout, candidate, true); err != nil {
		return err
	}
	phase = composeGuestCheckAuth
	if g.authSource == "" || requireAbsent(filepath.Dir(g.authSource), filepath.Base(g.authSource)) != nil {
		return errors.New("auth must be absent from validation containers")
	}
	phase = composeGuestCheckProcess
	check := g.req.Check
	executable, err := composeCheckExecutable(checkout, check.Argv[0])
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(g.req.BudgetMS)*time.Millisecond)
	defer cancel()
	cmd := boundedCommand(ctx, checkout, executable, check.Argv[1:]...)
	cmd.Args[0] = check.Argv[0]
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=" + filepath.Join(checkout, ".git", "check-home"), "TMPDIR=/tmp",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=", "LC_ALL=C"}
	staged := !isProof && (g.state.StagesSHA256 != "" || g.req.Job.Mode == finalMode)
	verifyHistory := func(ctx context.Context) error {
		if !staged {
			return nil
		}
		return composeGitRun(ctx, checkout, io.Discard, "rev-list", "--objects", "--missing=error", candidate)
	}
	if err := verifyHistory(control); err != nil {
		return err
	}
	base := ""
	if !isProof && g.state.StagesSHA256 != "" {
		base = g.state.Prepared.executionStart()
		if !revisionPattern.MatchString(base) || composeGitRun(control, checkout, io.Discard, "merge-base", "--is-ancestor", base, candidate) != nil {
			return errors.New("missing authenticated comparison history")
		}
		cmd.Env = append(cmd.Env, "WRANGLR_CHECK_BASE_OID="+base)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Credential: &syscall.Credential{Uid: composeCheckUID, Gid: composeCheckUID}}
	out, diagnostic := implementationLog(g.req.Position, "stdout"), implementationLog(g.req.Position, "stderr")
	g.taskEvidence = ""
	ctx = context.WithValue(ctx, composeDiagnosticKey{}, &g.taskEvidence)
	status, err := g.process(ctx, cmd, g.out, out, diagnostic)
	if err != nil {
		return err
	}
	phase = composeGuestCheckPostflight
	verify, cancelVerify := context.WithTimeout(context.Background(), operationTimeout)
	defer cancelVerify()
	if err := errors.Join(checkState.verifyCheckout(verify, checkout, candidate, false), g.verifyCheckout(verify, g.checkout(), candidate, true)); err != nil {
		return err
	}
	if err := verifyHistory(verify); err != nil {
		return err
	}
	if base != "" && composeGitRun(verify, checkout, io.Discard, "merge-base", "--is-ancestor", base, candidate) != nil {
		return errors.New("comparison history changed")
	}
	phase = composeGuestCheckResult
	if isProof {
		return g.finishProofCheck(verify, status, out, diagnostic)
	}
	root, err := os.OpenRoot(g.out)
	if err != nil {
		return err
	}
	defer root.Close()
	stdout, err := implementationFile(verify, root, out)
	if err != nil {
		return err
	}
	stderr, err := implementationFile(verify, root, diagnostic)
	if err != nil {
		return err
	}
	exit, _ := json.Marshal(status.Exit)
	evidence := composeCheckTransfer{
		implementationCheckReceipt{TerminalDispatch: dispatch, Name: check.Name, Argv: check.Argv, Revision: candidate, Status: status.Status, Exit: exit,
			Stdout: stdout, Stderr: stderr, InputsVerified: true}, status.Elapsed,
	}
	if dispatch != "" {
		g.state.TerminalNext++
		if err := g.save(); err != nil {
			return err
		}
	}
	return saveJSON(g.out, "check.json", evidence)
}

func composeCheckExecutable(checkout, path string) (string, error) {
	if filepath.IsAbs(path) {
		return path, nil
	}
	if strings.Contains(path, "/") {
		if !filepath.IsLocal(path) {
			return "", errors.New("check argv escapes the exact check checkout")
		}
		return filepath.Join(checkout, path), nil
	}
	for _, base := range []string{"/usr/local/bin", "/usr/bin", "/bin"} {
		p := filepath.Join(base, path)
		info, err := os.Stat(p)
		if err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 {
			return p, nil
		}
	}
	// Pass the absent path through process launch to record an infrastructure exit.
	return filepath.Join("/usr/bin", path), nil
}

func (g composeGuestRun) stageCheck(ctx context.Context, candidate string) (string, composeGuestRun, error) {
	dir, err := os.MkdirTemp(g.dir, "check-")
	if err != nil {
		return "", g, err
	}
	bundle := filepath.Join(g.in, "check.bundle")
	ref := "refs/heads/" + g.req.Job.Branch
	branch := "wranglr-check"
	if g.req.Version == 1 {
		ref = "refs/heads/wranglr-proof"
	}
	if _, err := composeGitOutput(ctx, g.checkout(), "bundle", "create", bundle, ref); err != nil {
		return dir, g, err
	}
	if err := importComposeBundle(ctx, dir, bundle, composeObjectFormat(candidate), candidate+" "+ref+"\n"); err != nil {
		return dir, g, err
	}
	if err := composeConfigureGit(ctx, dir, nil); err != nil {
		return dir, g, err
	}
	if err := checkoutComposeRevision(ctx, dir, "refs/heads/"+branch, candidate); err != nil {
		return dir, g, err
	}
	if err := os.Mkdir(filepath.Join(dir, ".git", "check-home"), 0700); err != nil {
		return dir, g, err
	}
	raw, err := os.ReadFile(filepath.Join(dir, ".git", "config"))
	if err != nil {
		return dir, g, err
	}
	g.state.GitConfig = digestBytes(raw)
	return dir, g, g.chown(dir, composeCheckUID)
}

func (g composeGuestRun) finishProofCheck(ctx context.Context, status composeNativeStatus, stdout, stderr string) error {
	if status.code() != nil {
		return errors.New("setup project validation did not pass")
	}
	log, err := os.OpenFile(filepath.Join(g.private(), "validation.log"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	writer := &composeLimitedWriter{w: log, left: implementationByteLimit}
	err = errors.Join(copyComposeOutput(ctx, filepath.Join(g.out, stdout), writer), copyComposeOutput(ctx, filepath.Join(g.out, stderr), writer), log.Close())
	if err != nil {
		return err
	}
	for _, name := range []string{stdout, stderr} {
		if err := os.Remove(filepath.Join(g.out, name)); err != nil {
			return err
		}
	}
	argv, err := json.Marshal(g.req.Check.Argv)
	if err != nil {
		return err
	}
	return saveJSON(g.private(), "validated.json", collectedResult{g.req.Proof.ProofID, g.req.Proof.Revision, g.checkout(), string(argv), status.Exit})
}

func (g composeGuestRun) proofCollect(ctx context.Context) error {
	if g.req.Version != 1 || !sessionPattern.MatchString(g.state.Session) {
		return errors.New("setup proof turns did not complete")
	}
	if err := g.verifyCheckout(ctx, g.checkout(), g.req.Proof.Revision, true); err != nil {
		return err
	}
	for _, pair := range [][2]string{{"validated.json", "collected.json"}, {"validation.log", "validation.log"}, {"start.json", "start.json"}, {"resume.json", "resume.json"}} {
		f, err := os.OpenFile(filepath.Join(g.out, pair[1]), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		if err := errors.Join(copyComposeOutput(ctx, filepath.Join(g.private(), pair[0]), f), f.Close()); err != nil {
			return err
		}
	}
	return nil
}

func requireComposeResult(dir string) error {
	info, err := os.Lstat(filepath.Join(dir, "result.json"))
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("missing bounded native last message")
	}
	return nil
}

func protectComposeNative(p composeDiscovery) error {
	// The user can update sessions and runtime state inside CODEX_HOME. The
	// sticky, root-owned directory protects the launch configuration itself.
	if err := os.Chown(p.home, 0, composeNativeUID); err != nil {
		return err
	}
	if err := os.Chmod(p.home, 0770|os.ModeSticky); err != nil {
		return err
	}
	for _, path := range []string{"skills", "skills/" + executionSkillName, "skills/" + executionSkillName + "/agents", "agents"} {
		full := filepath.Join(p.home, path)
		if _, err := os.Lstat(full); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if err := os.Chown(full, 0, composeNativeUID); err != nil {
			return err
		}
		if err := os.Chmod(full, 0750); err != nil {
			return err
		}
	}
	system := filepath.Join(p.home, "skills", ".system")
	if err := os.MkdirAll(system, 0700); err != nil {
		return err
	}
	if err := os.Chown(system, composeNativeUID, composeNativeUID); err != nil {
		return err
	}
	for path := range p.files {
		full := filepath.Join(p.dir, path)
		if err := os.Chown(full, 0, composeNativeUID); err != nil {
			return err
		}
		if err := os.Chmod(full, 0640); err != nil {
			return err
		}
	}
	return nil
}
