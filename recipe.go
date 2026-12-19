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
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	readinessTimeout = 15 * time.Second
	operationTimeout = 3 * time.Minute
	stopTimeout      = time.Minute
)

type recipeRequest struct {
	Version        int    `json:"version"`
	ProofID        string `json:"proof_id,omitempty"`
	ProjectRoot    string `json:"project_root,omitempty"`
	SourceCheckout string `json:"source_checkout,omitempty"`
	Revision       string `json:"revision,omitempty"`
	EvidenceDir    string `json:"evidence_dir,omitempty"`
	ArtifactDir    string `json:"artifact_dir,omitempty"`
	Mode           string `json:"mode,omitempty"`
	SessionID      string `json:"session_id,omitempty"`
}

func (b cookbook) prerequisites() error {
	for _, name := range b.Config.Prerequisites {
		if name == "" || filepath.Base(name) != name || strings.HasPrefix(name, "-") {
			return fmt.Errorf("invalid prerequisite executable name %q", name)
		}
		if _, err := exec.LookPath(name); err != nil {
			return fmt.Errorf("install the selected cookbook's prerequisite %q and make it available on PATH: %w", name, err)
		}
	}
	return nil
}

func (b cookbook) recipeCommand(ctx context.Context, operation recipeOperation, request []byte) (*exec.Cmd, func(), error) {
	return b.recipeCommandAt(ctx, operation, request, "")
}

var runningRecipeLauncher = sync.OnceValues(func() (fileIdentity, error) {
	executable, err := os.Executable()
	if err != nil {
		return fileIdentity{}, err
	}
	return runningComposeLauncher(executable)
})

func (b cookbook) recipeCommandAt(ctx context.Context, operation recipeOperation, request []byte, invocationDir string) (*exec.Cmd, func(), error) {
	args := operation.args
	path := filepath.Clean(args[0])
	var executable fileIdentity
	root, err := os.OpenRoot(b.Dir)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	stopInputs := []string{path}
	for _, input := range b.Config.StopInputs {
		stopInputs = append(stopInputs, filepath.Clean(input))
	}
	identify := inputIdentifier(identifyFile)
	if b.Config.Runner == composeRunner {
		if operation.name == "turn" {
			// Check the native host home before dropping CODEX_HOME from the
			// recipe environment. The managed runner rechecks the source file.
			settings, err := b.boundComposeSettings()
			if err != nil {
				return nil, nil, err
			}
			if err := checkHostCodexScope(settings.AuthFile, ""); err != nil {
				return nil, nil, err
			}
		}
		identify = boundedInputs(ctx)
	}
	for _, file := range b.Files {
		if operation.name == "stop" && !slices.Contains(stopInputs, file.Path) {
			continue
		}
		if err := file.verifyWith(root, identify); err != nil {
			return nil, nil, fmt.Errorf("%w before %s", err, operation.name)
		}
		if file.Path == path {
			executable = file
		}
	}
	managed := b.Config.Runner == composeRunner
	var scratch, snapshot string
	var cleanup func()
	if managed && invocationDir != "" && operation.name != "stop" {
		running, err := runningRecipeLauncher()
		if err != nil {
			return nil, nil, err
		}
		if running.SHA256 != executable.SHA256 {
			// Supported frozen launchers may use os.Executable as their guest
			// bind source. Give them a private copy in durable invocation
			// state and keep host scratch scoped to their host subprocesses.
			scratch, err = hostScratch()
			if err != nil {
				return nil, nil, err
			}
			staging, err := canonicalPath(filepath.Dir(invocationDir))
			if err != nil {
				return nil, nil, fmt.Errorf("locate private staging for the frozen managed launcher: %w", err)
			}
			scratchTarget, err := filepath.EvalSymlinks(scratch)
			if err != nil {
				return nil, nil, fmt.Errorf("%w: resolve frozen launcher scratch %q: %w", errScratch, scratch, err)
			}
			if within(scratchTarget, staging) {
				return nil, nil, fmt.Errorf("%w: frozen managed launcher staging %q is inside selected directory %q", errScratch, staging, scratch)
			}
			snapshot, cleanup, err = pinManagedExecutable(ctx, root, executable, staging)
			if err != nil {
				return nil, nil, err
			}
		}
	}
	if snapshot == "" {
		snapshot, cleanup, err = pinExecutable(ctx, root, executable, managed)
		if err != nil {
			return nil, nil, err
		}
		scratch = filepath.Dir(snapshot)
	}
	cmd := boundedCommand(ctx, b.Dir, snapshot, args[1:]...)
	cmd.Stdin = bytes.NewReader(request)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	for _, key := range []string{"HOME", "USER", "LOGNAME", "LANG", "LC_ALL", "XDG_RUNTIME_DIR"} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	cmd.Env = append(cmd.Env, "TMPDIR="+scratch)
	if dir := os.Getenv("TMPDIR"); dir == "" || dir == os.Getenv(defaultScratchEnv) {
		cmd.Env = append(cmd.Env, defaultScratchEnv+"="+scratch)
	}
	// Bound the local wrapper and its children. Stop still needs independently
	// observed quiescence inside the recipe's boundary.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	return cmd, cleanup, nil
}

// Execute a private copy of the bytes that were verified. A concurrent save
// to the cookbook path cannot substitute a different entry point at exec.
func pinManagedExecutable(ctx context.Context, root *os.Root, executable fileIdentity, staging string) (string, func(), error) {
	file, err := os.CreateTemp(staging, "wranglr-recipe-")
	if err != nil {
		return "", nil, fmt.Errorf("%w: create verified recipe copy in %q: %w", errScratch, staging, err)
	}
	cleanup := scratchFileCleanup(file)
	err = streamManagedFile(ctx, root, executable, file)
	if err := finishRecipeCopy(file, err); err != nil {
		cleanup()
		return "", nil, err
	}
	return file.Name(), cleanup, nil
}

func pinExecutable(ctx context.Context, root *os.Root, executable fileIdentity, managed bool) (string, func(), error) {
	if managed {
		scratch, err := hostScratch()
		if err != nil {
			return "", nil, err
		}
		return pinManagedExecutable(ctx, root, executable, scratch)
	}
	path, err := filepath.Rel(root.Name(), executable.Target)
	if err != nil {
		return "", nil, err
	}
	source, err := regularFile(root, path)
	if err != nil {
		return "", nil, err
	}
	defer source.Close()
	file, err := hostTempFile("wranglr-recipe-")
	if err != nil {
		return "", nil, err
	}
	cleanup := scratchFileCleanup(file)
	hash := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(file, hash), source)
	if err := finishRecipeCopy(file, copyErr); err != nil {
		cleanup()
		return "", nil, err
	}
	if fmt.Sprintf("%x", hash.Sum(nil)) != executable.SHA256 {
		cleanup()
		return "", nil, fmt.Errorf("cookbook executable %q changed while preparing to run it", executable.Path)
	}
	return file.Name(), cleanup, nil
}

func scratchFileCleanup(file *os.File) func() {
	info, _ := file.Stat()
	return scratchEntryCleanup(file.Name(), info)
}

func finishRecipeCopy(file *os.File, copyErr error) error {
	var pe *os.PathError
	if errors.As(copyErr, &pe) && pe.Path == file.Name() {
		copyErr = fmt.Errorf("%w: write verified recipe copy: %w", errScratch, copyErr)
	}
	err := errors.Join(file.Chmod(0700), file.Sync(), file.Close())
	if err != nil {
		err = fmt.Errorf("%w: finalize verified recipe copy %q: %w", errScratch, file.Name(), err)
	}
	return errors.Join(copyErr, err)
}

func runRecipe(cmd *exec.Cmd) error {
	err := cmd.Run()
	if err != nil && cmd.Process == nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: could not run the verified recipe copy %q (TMPDIR must allow execution): %w", errScratch, cmd.Path, err)
	}
	return err
}

func (b cookbook) ready(root string) error {
	return b.readyContext(context.Background(), root)
}

func (b cookbook) readyContext(ctx context.Context, root string) error {
	_, err := b.checkReadiness(ctx, root, false)
	return err
}

func (b cookbook) checkReadiness(ctx context.Context, root string, privateJob bool) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, readinessTimeout)
	defer cancel()
	request, err := encodeRecipeRequest(recipeRequest{Version: 1, ProjectRoot: root})
	if err != nil {
		return "", err
	}
	cmd, cleanup, err := b.recipeCommand(ctx, recipeOperation{"readiness", b.Config.Readiness}, request)
	if err != nil {
		return "", err
	}
	defer cleanup()
	var out, diagnostics limitedOutput
	cmd.Stdout, cmd.Stderr = &out, &diagnostics
	if err := runRecipe(cmd); err != nil {
		if b.Config.Runner == composeRunner && cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 1 {
			dir := filepath.Dir(cmd.Path)
			if failure := readClientScratchFailure(&out, dir, slices.Contains(cmd.Env, defaultScratchEnv+"="+dir)); failure != nil {
				return "", failure
			}
		}
		if message := strings.TrimSpace(diagnostics.buffer.String()); !privateJob && message != "" {
			return "", fmt.Errorf("recipe readiness failed: %w: %s", errors.Join(err, ctx.Err()), message)
		}
		return "", fmt.Errorf("recipe readiness failed: %w", errors.Join(err, ctx.Err()))
	}
	var result struct {
		Resolution json.RawMessage `json:"review_resolution,omitempty"`
		Ready      bool            `json:"ready"`
		Reason     string          `json:"reason"`
	}
	if b.Config.ImplementationReviewResolution {
		err = decodeJobJSONWithKeys(out.buffer.Bytes(), &result, true)
	} else {
		err = json.Unmarshal(out.buffer.Bytes(), &result)
	}
	if out.truncated || err != nil {
		return "", errors.New("recipe readiness must return a JSON result")
	}
	if !result.Ready {
		if privateJob || strings.TrimSpace(result.Reason) == "" {
			return "", errors.New("selected recipe is unready; inspect its readiness check")
		}
		return "", fmt.Errorf("selected recipe is unready: %s", result.Reason)
	}
	if !b.Config.ImplementationReviewResolution {
		return "", nil
	}
	var support *resolutionReadiness
	if len(result.Resolution) != 0 {
		if err := decodeJobJSONWithKeys(result.Resolution, &support, true); err != nil {
			return "", errors.New("invalid review resolution readiness evidence")
		}
	}
	if err := support.check(b.Config.Boundary); err != nil {
		return "", err
	}
	return support.Codex, nil
}

type limitedOutput struct {
	buffer    bytes.Buffer
	truncated bool
}

const limitedOutputBytes = 16 << 10

func (out *limitedOutput) Write(data []byte) (int, error) {
	remaining := limitedOutputBytes - out.buffer.Len()
	if len(data) > remaining {
		out.truncated = true
	}
	_, _ = out.buffer.Write(data[:min(len(data), remaining)])
	return len(data), nil
}

type resolutionReadiness struct {
	Boundary      string `json:"boundary"`
	Codex         string `json:"codex_version"`
	Policy        string `json:"sandbox_policy"`
	Approval      string `json:"approval_policy"`
	OriginalChild bool   `json:"saved_original_child_supported"`
}

func (r *resolutionReadiness) check(boundary string) error {
	if r == nil || r.Boundary != boundary || r.Policy != "read-only" || r.Approval != "never" || !r.OriginalChild {
		return errors.New("review resolution requires verified saved original-reviewer support in the approved read-only runtime")
	}
	return requireToolVersion("review resolution Codex", "codex-cli ", r.Codex, minimumCodex)
}

type proofSummary struct {
	ResolutionCodex                                                            string `json:",omitempty"`
	ID, Revision, SessionID, ResumedID                                         string
	StopEvidence                                                               string
	OwnerConfirmed, ReadinessPassed, Prepared, Validated, Collected, Quiescent bool
}

type readinessEvidence struct {
	ResolutionCodex string `json:"resolution_codex_version,omitempty"`
	ProofID         string `json:"proof_id"`
	Ready           bool   `json:"ready"`
}

var (
	revisionPattern = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)
	sessionPattern  = regexp.MustCompile(`^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
)

func (p proofSummary) complete() bool {
	return strings.HasPrefix(p.ID, "setup-") && revisionPattern.MatchString(p.Revision) &&
		sessionPattern.MatchString(p.SessionID) && p.ResumedID == p.SessionID &&
		validStopDir(p.StopEvidence) &&
		p.OwnerConfirmed && p.ReadinessPassed && p.Prepared && p.Validated && p.Collected && p.Quiescent
}

func (b cookbook) prove(ctx context.Context, root, id, evidence, pinnedRevision string) (proofSummary, error) {
	proof := proofSummary{ID: id, OwnerConfirmed: true}
	if err := b.prerequisites(); err != nil {
		return proof, err
	}
	resolutionCodex, err := b.checkReadiness(ctx, root, false)
	if err != nil {
		return proof, err
	}
	proof.ResolutionCodex = resolutionCodex
	if err := saveJSON(evidence, "readiness.json", readinessEvidence{ProofID: id, Ready: true, ResolutionCodex: resolutionCodex}); err != nil {
		return proof, err
	}
	proof.ReadinessPassed = true
	proof.Revision = pinnedRevision
	if proof.Revision == "" {
		proof.Revision, err = setupSourceRevision(root)
		if err != nil {
			return proof, err
		}
	}
	request := recipeRequest{Version: 1, ProofID: id, Revision: proof.Revision, EvidenceDir: evidence}
	pending := filepath.Join(evidence, "cleanup-pending")
	if err := os.WriteFile(pending, []byte(id+"\n"), 0600); err != nil {
		return proof, err
	}
	ctx, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer cancel()
	runErr := b.runProof(ctx, root, request, &proof)
	stopDir, stopErr := b.stopProof(request)
	proof.StopEvidence = filepath.Base(stopDir)
	proof.Quiescent = stopErr == nil
	if proof.Quiescent {
		stopErr = os.Remove(pending)
	}
	return proof, errors.Join(runErr, stopErr)
}

func setupSourceRevision(root string) (string, error) {
	raw, err := gitOutput(root, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", fmt.Errorf("setup proof requires a committed source revision: %w", err)
	}
	revision := strings.TrimSpace(string(raw))
	if !revisionPattern.MatchString(revision) {
		return "", errors.New("could not determine the source commit")
	}
	return revision, nil
}

type preparedResult struct {
	ProofID      string `json:"proof_id"`
	Revision     string `json:"revision"`
	Checkout     string `json:"checkout"`
	Independent  bool   `json:"independent_checkout"`
	PrivateState bool   `json:"private_codex_state"`
}

type collectedResult struct {
	ProofID           string `json:"proof_id"`
	Revision          string `json:"revision"`
	Checkout          string `json:"checkout"`
	ValidationCommand string `json:"validation_command"`
	ValidationExit    *int   `json:"validation_exit"`
}

func (b cookbook) runProof(ctx context.Context, root string, request recipeRequest, proof *proofSummary) error {
	prepare := request
	prepare.SourceCheckout = root
	dir, err := b.operation(ctx, recipeOperation{"prepare", b.Config.Prepare}, operationTimeout, prepare)
	if err != nil {
		return err
	}
	prepared, err := checkPrepared(dir, root, *proof)
	if err != nil {
		return err
	}
	proof.Prepared = true

	start := request
	start.Mode = "start"
	startDir, err := b.operation(ctx, recipeOperation{"turn", b.Config.Turn}, operationTimeout, start)
	if err != nil {
		return err
	}
	proof.SessionID, err = readTurn(startDir)
	if err != nil {
		return fmt.Errorf("start evidence: %w", err)
	}
	resume := request
	resume.Mode, resume.SessionID = "resume", proof.SessionID
	resumeDir, err := b.operation(ctx, recipeOperation{"turn", b.Config.Turn}, operationTimeout, resume)
	if err != nil {
		return err
	}
	proof.ResumedID, err = readTurn(resumeDir)
	if err != nil {
		return fmt.Errorf("resume evidence: %w", err)
	}
	if proof.ResumedID != proof.SessionID {
		return errors.New("proof continuation did not resume the exact root session ID")
	}

	dir, err = b.operation(ctx, recipeOperation{"collect", b.Config.Collect}, operationTimeout, request)
	if err != nil {
		return err
	}
	if err := checkCollected(dir, prepared); err != nil {
		return err
	}
	proof.Validated, proof.Collected = true, true
	return nil
}

func checkPrepared(dir, root string, proof proofSummary) (preparedResult, error) {
	var result preparedResult
	if err := readJSON(dir, "prepared.json", &result); err != nil {
		return result, fmt.Errorf("prepare evidence: %w", err)
	}
	if result.ProofID != proof.ID || result.Checkout == "" || result.Checkout == root ||
		result.Revision != proof.Revision || !result.Independent || !result.PrivateState {
		return result, errors.New("prepare did not confirm the expected independent checkout and private Codex state")
	}
	return result, nil
}

func checkCollected(dir string, prepared preparedResult) error {
	var result collectedResult
	if err := readJSON(dir, "collected.json", &result); err != nil {
		return fmt.Errorf("collect evidence: %w", err)
	}
	if result.ProofID != prepared.ProofID || result.Revision != prepared.Revision || result.Checkout != prepared.Checkout ||
		strings.TrimSpace(result.ValidationCommand) == "" || result.ValidationExit == nil || *result.ValidationExit != 0 {
		return errors.New("collect did not confirm the expected source revision, checkout and successful validation")
	}
	artifacts, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer artifacts.Close()
	log, err := regularFile(artifacts, "validation.log")
	if err != nil {
		return fmt.Errorf("collect validation.log: %w", err)
	}
	log.Close()
	// This closed schema has exactly one successful value, so accepting it at
	// both turn and collect verifies equality without comparing JSON formatting.
	for _, name := range []string{"start", "resume"} {
		if err := finalResult(dir, name+".json"); err != nil {
			return fmt.Errorf("collect %s proof result: %w", name, err)
		}
	}
	return nil
}

func readTurn(dir string) (string, error) {
	if err := finalResult(dir, "result.json"); err != nil {
		return "", fmt.Errorf("final proof result: %w", err)
	}
	id, err := readNativeEvents(dir, false)
	if err != nil {
		return "", err
	}
	return id, nil
}

func finalResult(dir, file string) error {
	var result map[string]json.RawMessage
	if err := readJSON(dir, file, &result); err != nil {
		return err
	}
	if len(result) != 1 || string(result["ok"]) != "true" {
		return errors.New("expected exactly a successful proof result")
	}
	return nil
}

func (b cookbook) stopProof(request recipeRequest) (string, error) {
	dir, err := b.operation(context.Background(), recipeOperation{"stop", b.Config.Stop}, stopTimeout, request)
	if err == nil {
		err = checkStopped(dir, request.ProofID)
	}
	if err != nil {
		return dir, fmt.Errorf("proof cleanup is unconfirmed: %w", err)
	}
	return dir, nil
}

func validStopDir(name string) bool {
	return strings.HasPrefix(name, "stop-") && filepath.Base(name) == name
}

func checkStopped(dir, proofID string) error {
	var result struct {
		ProofID          string `json:"proof_id"`
		Quiescent        bool   `json:"quiescent"`
		ResourcesRemoved bool   `json:"proof_resources_removed"`
	}
	if err := readJSON(dir, "stopped.json", &result); err != nil {
		return err
	}
	if result.ProofID != proofID || !result.Quiescent || !result.ResourcesRemoved {
		return errors.New("quiescence and resource removal were unconfirmed in the actual execution environment")
	}
	return nil
}

// Recheck the attempt's structured evidence at handoff, after interactive
// Codex exited. A claimed summary or a successful session exit is insufficient.
func verifyEvidence(attemptDir, root string, proof proofSummary) error {
	evidence := filepath.Join(attemptDir, "evidence")
	if dir, err := confinedPath(attemptDir, "evidence"); err != nil || dir != evidence {
		return errors.New("the attempt's private proof evidence directory is unavailable")
	}
	var readiness readinessEvidence
	if err := readJSON(evidence, "readiness.json", &readiness); err != nil {
		return fmt.Errorf("readiness evidence: %w", err)
	}
	if readiness.ProofID != proof.ID || !readiness.Ready || readiness.ResolutionCodex != proof.ResolutionCodex {
		return errors.New("readiness evidence does not confirm a successful check for this attempt")
	}
	dirs := make(map[string]string)
	for _, step := range []string{"prepare", "start", "resume", "collect", "stop"} {
		name := step
		if step == "stop" {
			if !validStopDir(proof.StopEvidence) {
				return errors.New("invalid stop evidence directory")
			}
			name = proof.StopEvidence
		}
		relative := filepath.Join("evidence", name)
		dir, err := confinedPath(attemptDir, relative)
		if err != nil {
			return err
		}
		if dir != filepath.Join(attemptDir, relative) {
			return fmt.Errorf("unexpected evidence directory for %s", step)
		}
		var status struct {
			Exit *int `json:"exit"`
		}
		if err := readJSON(dir, "exit.json", &status); err != nil {
			return fmt.Errorf("%s process status: %w", step, err)
		}
		if status.Exit == nil || *status.Exit != 0 {
			return fmt.Errorf("%s process did not exit successfully", step)
		}
		dirs[step] = dir
	}
	prepared, err := checkPrepared(dirs["prepare"], root, proof)
	if err != nil {
		return err
	}
	for _, step := range []string{"start", "resume"} {
		id, err := readTurn(dirs[step])
		if err != nil {
			return fmt.Errorf("%s evidence: %w", step, err)
		}
		if id != proof.SessionID {
			return fmt.Errorf("%s evidence does not match the exact root session ID", step)
		}
	}
	if err := checkCollected(dirs["collect"], prepared); err != nil {
		return err
	}
	return checkStopped(dirs["stop"], proof.ID)
}

func (b cookbook) operation(ctx context.Context, operation recipeOperation, timeout time.Duration, data recipeRequest) (string, error) {
	label := operation.name
	if operation.name == "turn" {
		label = data.Mode
	}
	dir := filepath.Join(data.EvidenceDir, label)
	var err error
	if operation.name == "stop" {
		dir, err = os.MkdirTemp(data.EvidenceDir, "stop-")
	} else {
		err = os.Mkdir(dir, 0700)
	}
	if err != nil {
		return "", err
	}
	if operation.name == "turn" {
		const schema = `{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}`
		if err := os.WriteFile(filepath.Join(dir, "result.schema.json"), []byte(schema), 0600); err != nil {
			return "", err
		}
	}
	data.ArtifactDir = dir
	request, err := encodeRecipeRequest(data)
	if err != nil {
		return "", err
	}
	invocation := b.invokeRecipe(ctx, operation, timeout, request, dir)
	if invocation.command == nil {
		return "", invocation.err
	}
	evidenceErr := saveJSON(dir, "exit.json", struct {
		Exit int `json:"exit"`
	}{invocation.command.ProcessState.ExitCode()})
	if err := errors.Join(invocation.err, evidenceErr, invocation.contextErr); err != nil {
		var changed bool
		if b.Config.Runner == composeRunner && operation.name == "turn" &&
			readJSON(dir, composeSetupAuthBlocker, &changed) == nil && changed {
			err = errors.Join(err, errComposeAuthRefresh)
		}
		return dir, fmt.Errorf("%s: %w", label, err)
	}
	return dir, nil
}

func encodeRecipeRequest(data any) ([]byte, error) {
	request, err := json.Marshal(data)
	return append(request, '\n'), err
}

type recipeInvocation struct {
	command    *exec.Cmd
	contextErr error
	err        error
	elapsed    time.Duration
}

func (b cookbook) invokeRecipe(ctx context.Context, operation recipeOperation, timeout time.Duration, request []byte, dir string, files ...*os.File) (invocation recipeInvocation) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	defer func() { invocation.contextErr = ctx.Err() }()
	cmd, cleanup, err := b.recipeCommandAt(ctx, operation, request, dir)
	if err != nil {
		return recipeInvocation{err: err}
	}
	defer cleanup()
	stdout, err := os.OpenFile(filepath.Join(dir, "stdout"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return recipeInvocation{err: err}
	}
	defer stdout.Close()
	stderr, err := os.OpenFile(filepath.Join(dir, "stderr"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return recipeInvocation{err: err}
	}
	defer stderr.Close()
	cmd.Stdout, cmd.Stderr, cmd.ExtraFiles = stdout, stderr, files
	started := time.Now()
	runErr := runRecipe(cmd)
	return recipeInvocation{command: cmd, err: runErr, elapsed: time.Since(started)}
}
