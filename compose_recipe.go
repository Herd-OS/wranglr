package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
)

type composeRecipeExit int

func (n composeRecipeExit) Error() string { return fmt.Sprintf("native exit %d", n) }

func (c cli) composeRecipeStatus(err error) int {
	var exit composeRecipeExit
	if errors.As(err, &exit) {
		return int(exit)
	}
	return c.report(err)
}

type composeNativeStatus struct {
	Status  string
	Exit    *int
	Elapsed int64
}

func (s composeNativeStatus) code() error {
	if s.Status == "exit" && s.Exit != nil {
		if *s.Exit == 0 {
			return nil
		}
		return composeRecipeExit(*s.Exit)
	}
	return composeRecipeExit(1)
}

type composeRecipe struct {
	cli
	authOwner composeAuthOwner
}

func (c composeRecipe) lockOwner(evidence, id string, settings composeSettings, strict bool) (composeEngine, func(), error) {
	e, close, err := lockComposeOwner(evidence, id, settings, strict)
	e.authOwner = c.authOwner
	return e, close, err
}

func (c composeRecipe) managedCompose(operation string) error {
	if operation == "inventory" {
		return c.composeInventory()
	}
	switch operation {
	case "readiness", "prepare", "turn", "collect", "stop":
	default:
		return errors.New("unknown managed Compose operation")
	}
	data, err := io.ReadAll(io.LimitReader(c.in, smallFileLimit+1))
	if err != nil || len(data) > smallFileLimit {
		return errors.New("invalid managed Compose request size")
	}
	root, err := os.OpenRoot(".")
	if err != nil {
		return err
	}
	defer root.Close()
	raw, err := readFile(root, composeSettingsFile)
	if err != nil {
		return err
	}
	settings, err := parseComposeSettings(raw)
	if err != nil {
		return err
	}
	if operation != "stop" {
		template, err := readFile(root, composeTemplateFile)
		if err != nil || string(template) != composeTemplate {
			return errors.New("frozen Compose template differs from the shipped kit")
		}
	}
	var version struct{ Version int }
	if err := json.Unmarshal(data, &version); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), composeTimeout(maxImplementationSeconds)+operationTimeout)
	defer cancel()
	switch version.Version {
	case 1:
		var req recipeRequest
		if err := decodeJobJSONWithKeys(data, &req, true); err != nil {
			return err
		}
		return c.managedProof(ctx, operation, settings, req)
	case jobAgreement:
		var req jobRequest
		if err := decodeJobJSONWithKeys(data, &req, true); err != nil {
			return err
		}
		return c.managedJob(ctx, operation, settings, req)
	default:
		return errors.New("unsupported managed Compose request version")
	}
}

func (c cli) composeInventory() error {
	root, err := os.OpenRoot(".")
	if err != nil {
		return err
	}
	defer root.Close()
	configData, err := readFile(root, "wranglr.toml")
	if err != nil {
		return err
	}
	conf, err := parseCookbookConfig(configData)
	if err != nil || conf.Runner != composeRunner {
		return errors.New("expected the frozen managed Compose inventory")
	}
	if _, err := verifyComposeKitMetadata(root, configData); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	entry, err := identifyInputFile(ctx, root, composeEntry, nil)
	if err != nil || entry.Mode.Perm()&0111 == 0 {
		return errors.New("frozen managed entry point is missing or cannot execute")
	}
	return json.NewEncoder(c.out).Encode(struct {
		Runner             string
		Inputs, StopInputs []string
	}{conf.Runner, conf.Inputs, conf.StopInputs})
}

func (c cli) managedReadiness(ctx context.Context, settings composeSettings, request recipeRequest) error {
	if request.ProjectRoot == "" || request.ProofID != "" || request.Mode != "" {
		return errors.New("invalid v1 managed readiness request")
	}
	dir, cleanup, err := hostTempDir("wranglr-compose-client-")
	if err != nil {
		return c.clientScratchError(err)
	}
	defer cleanup()
	e, err := newComposeEngine(dir, settings)
	if err != nil {
		return c.clientScratchError(err)
	}
	if err := e.readiness(ctx); err != nil {
		return err
	}
	return json.NewEncoder(c.out).Encode(map[string]bool{"ready": true})
}

func checkComposeArtifactDir(evidence, artifact string) error {
	if !filepath.IsAbs(artifact) || filepath.Clean(artifact) != artifact || !within(evidence, artifact) || artifact == evidence {
		return errors.New("managed Compose artifacts require a private invocation directory")
	}
	actual, err := canonicalPath(artifact)
	if err != nil || actual != artifact {
		return errors.New("managed Compose artifact path traverses a link")
	}
	return nil
}

func (c composeRecipe) managedProof(ctx context.Context, op string, settings composeSettings, req recipeRequest) error {
	if op == "readiness" {
		return c.managedReadiness(ctx, settings, req)
	}
	if !strings.HasPrefix(req.ProofID, "setup-") || !revisionPattern.MatchString(req.Revision) {
		return errors.New("invalid managed setup proof binding")
	}
	if err := checkComposeArtifactDir(req.EvidenceDir, req.ArtifactDir); err != nil {
		return err
	}
	e, close, err := c.lockOwner(req.EvidenceDir, req.ProofID, settings, false)
	if err != nil {
		return err
	}
	defer close()
	if err := e.bindDaemon(ctx); err != nil {
		return err
	}
	if op == "stop" {
		if err := e.stop(ctx, false); err != nil {
			return err
		}
		return saveJSON(req.ArtifactDir, "stopped.json", map[string]any{"proof_id": req.ProofID, "quiescent": true, "proof_resources_removed": true})
	}
	if err := e.readiness(ctx); err != nil {
		return err
	}
	reqWire := composeGuestRequest{Version: 1, Proof: recipeRequest{Version: 1, ProofID: req.ProofID, Revision: req.Revision, SessionID: req.SessionID, Mode: req.Mode}}
	switch op {
	case "prepare":
		if err := e.claim("prepare"); err != nil {
			return err
		}
		scratch, err := os.MkdirTemp(e.dir, "proof-bundle-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(scratch)
		bundle := filepath.Join(scratch, "approved.bundle")
		head, err := implementationGitOutput(ctx, req.SourceCheckout, "rev-parse", "--verify", "HEAD")
		if err != nil || strings.TrimSpace(head) != req.Revision {
			return errors.New("setup proof source HEAD changed")
		}
		if err := boundedImplementationGit(ctx, req.SourceCheckout, io.Discard, "bundle", "create", bundle, "HEAD"); err != nil {
			return err
		}
		if err := e.exchange(ctx, "prepare", reqWire, map[string]composeTransferFile{"approved.bundle": composeLocalFile(bundle)}, req.ArtifactDir, map[string]int64{"prepared.json": smallFileLimit}); err != nil {
			return err
		}
		reqWire.Check, err = settings.setupCheck()
		if err != nil {
			return err
		}
		reqWire.BudgetMS = (operationTimeout - 30*time.Second).Milliseconds()
		if err := e.exchange(ctx, "proof-validate", reqWire, nil, req.ArtifactDir, map[string]int64{
			implementationLog(0, "stdout"): implementationByteLimit, implementationLog(0, "stderr"): implementationByteLimit,
		}); err != nil {
			return err
		}
		if err := e.exchange(ctx, composeReadOnlyProbe, reqWire, nil, req.ArtifactDir, map[string]int64{"read-only.json": smallFileLimit}); err != nil {
			return err
		}
		var prepared preparedResult
		var readOnly composeReadOnlyEvidence
		if err := errors.Join(readJSON(req.ArtifactDir, "prepared.json", &prepared), readJSON(req.ArtifactDir, "read-only.json", &readOnly)); err != nil ||
			readOnly != composeReadOnlyResult(req.Revision, prepared.Checkout) {
			return errors.New("setup prepare did not receive the Docker read-only mount proof")
		}
		return nil
	case "turn":
		if !e.owner.Claims["prepare"] || (req.Mode != "start" && (req.Mode != "resume" || !sessionPattern.MatchString(req.SessionID) || !e.owner.Claims["start"])) {
			return errors.New("unsupported or unprepared setup proof turn")
		}
		if err := e.claim(req.Mode); err != nil {
			return err
		}
		reqWire.BudgetMS = (operationTimeout - 30*time.Second).Milliseconds()
		files := map[string]composeTransferFile{"schema.json": composeLocalFile(filepath.Join(req.ArtifactDir, "result.schema.json"))}
		return c.composeTurnExchange(ctx, &e, reqWire, files, req.ArtifactDir)
	case "collect":
		if !e.owner.Claims["resume"] {
			return errors.New("setup proof resume is missing")
		}
		if err := e.claim("collect"); err != nil {
			return err
		}
		return e.exchange(ctx, "proof-collect", reqWire, nil, req.ArtifactDir, map[string]int64{
			"collected.json": smallFileLimit, "validation.log": implementationByteLimit, "start.json": smallFileLimit, "resume.json": smallFileLimit,
		})
	}
	return errors.New("invalid v1 managed operation")
}

func (c composeRecipe) managedJob(ctx context.Context, op string, settings composeSettings, req jobRequest) error {
	if req.Resolution != nil || req.Context != nil || req.Integrity != "" ||
		req.ReviewFence && (!settings.Reviews || op != "stop" || req.Mode != "implementation_destroy" && req.Mode != "implementation_retain") {
		return errors.New("managed Compose does not enable checkpoints, review or resumed implementation")
	}
	if err := checkComposeArtifactDir(req.EvidenceDir, req.ArtifactDir); err != nil {
		return err
	}
	if err := validateComposeBinding(req.jobBinding); err != nil {
		return err
	}
	if req.Mode == finalMode && op == "collect" {
		return c.managedFinal(ctx, settings, req)
	}
	if req.Review != nil {
		return c.managedComposeReview(ctx, op, settings, req)
	}
	implement := req.Implementation != nil
	valid := false
	if op == "stop" {
		valid = req.Mode == "" && req.Attempt == 0 && !implement ||
			req.Mode == "implementation_destroy" && req.Attempt == 0 && !implement ||
			req.Mode == "implementation_retain" && (req.Attempt == 1 || req.Attempt == 2) && implement && req.SessionID == ""
	} else {
		valid = req.Mode == "" && req.Attempt == 0 && !implement ||
			req.Mode == "implement" && req.Attempt == 1 && implement && req.Implementation.Failure == nil && (req.SessionID == "" || op == "collect") ||
			req.Mode == validationRepairMode && req.Attempt == 2 && implement && req.Implementation.Failure != nil && (op == "turn" && req.SessionID == "" || op == "collect")
	}
	if !valid {
		return errors.New("managed Compose requires an authorized foreground operation")
	}
	var dispatch *net.UnixConn
	successor := implement && req.Implementation.FinalRepair != nil && op != "stop"
	if op != "stop" && (filepath.Base(filepath.Dir(filepath.Dir(req.EvidenceDir))) == successorRoot) != successor {
		return errors.New("invalid final repair operation")
	}
	if successor && op == "prepare" {
		dir := filepath.Dir(req.EvidenceDir)
		var r jobExecution
		if err := readJobJSON(dir, jobRecordFile, &r); err != nil || r.Implementation == nil || r.Stage != "prepare" || r.EvidenceDir != req.EvidenceDir || !reflect.DeepEqual(req.Implementation.FinalRepair, r.Implementation.FinalRepair) {
			return errors.New("missing repair preparation")
		}
		p, err := readSealedJob(dir)
		if err != nil {
			return err
		}
		if err := p.verifySuccessor(ctx, r); err != nil {
			return err
		}
		bundle, err := finalBundle(ctx, req.EvidenceDir)
		if err != nil || bundle != req.Implementation.FinalRepair.Bundle || req.Bundle != filepath.Join(req.EvidenceDir, "candidate.bundle") {
			return errors.New("failed bundle changed")
		}
	}
	if req.Mode == validationRepairMode || successor && op != "prepare" {
		var err error
		dispatch, err = openValidationDispatchPeer()
		if err != nil {
			return err
		}
		defer dispatch.Close()
	}
	retain := op == "stop" && req.Mode == "implementation_retain"
	reviewRetain := retain && req.ReviewFence
	e, close, err := c.lockOwner(req.EvidenceDir, req.JobID, settings, reviewRetain)
	if err != nil {
		return err
	}
	defer close()
	if reviewRetain {
		if err := checkComposeOwnerReplacement(e.dir); err != nil {
			return err
		}
		if e.owner.Daemon == "" && (e.owner.Volume != (composeClaim{}) ||
			e.owner.Network != (composeClaim{}) || e.owner.Container != (composeClaim{})) {
			return errors.New("managed Compose resource claims lack a registered Docker daemon")
		}
	}
	if err := e.bindDaemon(ctx); err != nil {
		return err
	}
	if op == "stop" {
		if err := e.stopBoundary(ctx, retain, reviewRetain); err != nil {
			return err
		}
		if reviewRetain {
			if err := verifyRetainedManagedReviews(req.EvidenceDir, e.owner); err != nil {
				return err
			}
			// Keep the registered identity until both boundary and review proof pass.
			if e.owner.Container != (composeClaim{}) {
				e.owner.Container = composeClaim{}
				if err := e.save(); err != nil {
					return err
				}
			}
		}
		stopped := jobStopped{req.JobID, true, !retain}
		switch req.Mode {
		case "implementation_destroy":
			return saveJSON(req.ArtifactDir, "stopped.json", implementationDestroyed{jobStopped: stopped, Mode: req.Mode, Fenced: true, ReviewsRemoved: req.ReviewFence})
		case "implementation_retain":
			no, yes := false, true
			return saveJSON(req.ArtifactDir, "stopped.json", implementationRetained{
				JobID: req.JobID, Mode: req.Mode, Attempt: req.Attempt, ClosedThrough: req.Attempt, Quiescent: true, Removed: &no,
				ServicesGone: true, AuthGone: true, PermanentlyFenced: &yes, SandboxWork: &yes, ReviewsRemoved: req.ReviewFence,
			})
		default:
			return saveJSON(req.ArtifactDir, "stopped.json", stopped)
		}
	}
	if err := e.readiness(ctx); err != nil {
		return err
	}
	if op != "prepare" && !e.owner.Claims["prepare"] || op == "collect" && !e.owner.Claims["turn"] {
		return errors.New("managed Compose operation lacks its preceding claim")
	}
	claim := op
	if successor && dispatch != nil {
		commitment, err := admitFinalRepair(ctx, op, req)
		if err != nil {
			return err
		}
		live, cancel, err := authorizeValidationDispatch(ctx, dispatch, commitment)
		if err != nil {
			return err
		}
		defer cancel()
		ctx = live
	} else if dispatch != nil {
		commitment, err := e.admitValidationRepair(ctx, op, req)
		if err != nil {
			return err
		}
		live, cancel, err := authorizeValidationDispatch(ctx, dispatch, commitment)
		if err != nil {
			return err
		}
		defer cancel()
		ctx = live
		proof := req.Implementation.validationProof()
		if op == "turn" && e.owner.ValidationProof != "" || op == "collect" && e.owner.ValidationProof != proof {
			return errors.New("validation repair claim changed")
		}
		e.owner.ValidationProof = proof
		claim = "validation-" + op
		if err := checkValidationDispatch(ctx, dispatch); err != nil {
			return err
		}
	}
	if err := e.claim(claim); err != nil {
		return err
	}
	if dispatch != nil {
		if err := checkValidationDispatch(ctx, dispatch); err != nil {
			return err
		}
	}
	wire := jobRequest{Version: req.Version, jobBinding: req.jobBinding, Checkout: req.Checkout, Codex: req.Codex,
		Skill: req.Skill, Seconds: req.Seconds, Mode: req.Mode, Attempt: req.Attempt, SessionID: req.SessionID, Prompt: req.Prompt}
	if implement {
		d := req.Implementation
		wire.Implementation = &implementationDispatch{FinalRepair: d.FinalRepair, StagesSHA256: d.StagesSHA256, Grant: d.Grant, Failure: d.Failure, Context: d.Context, Role: d.Role, Identity: d.Identity, Head: d.Head}
	}
	env := composeGuestRequest{Version: jobAgreement, Job: wire}
	switch op {
	case "prepare":
		files, err := composeJobInputs(req)
		if err != nil {
			return err
		}
		return e.exchange(ctx, op, env, files, req.ArtifactDir, map[string]int64{"prepared.json": smallFileLimit})
	case "turn":
		if req.Seconds <= 0 || req.Seconds > maxImplementationSeconds {
			return errors.New("invalid managed turn deadline")
		}
		env.BudgetMS = req.Seconds * 1000
		return c.composeTurnExchange(ctx, &e, env, map[string]composeTransferFile{"schema.json": composeLocalFile(req.Schema)}, req.ArtifactDir)
	case "collect":
		if !implement {
			return e.exchange(ctx, "collect", env, nil, req.ArtifactDir, map[string]int64{"collected.json": smallFileLimit})
		}
		return e.collectImplementation(ctx, env, *req.Implementation, req.ArtifactDir)
	}
	return errors.New("invalid v2 managed operation")
}

func composeJobInputs(req jobRequest) (map[string]composeTransferFile, error) {
	if req.Skill == nil || !filepath.IsAbs(req.Bundle) || !filepath.IsAbs(req.SkillDir) ||
		!within(req.EvidenceDir, req.Bundle) || !within(req.EvidenceDir, req.SkillDir) {
		return nil, errors.New("invalid managed prepare input paths")
	}
	files := map[string]composeTransferFile{
		"approved.bundle": composeLocalFile(req.Bundle),
		"plugin.json":     composeLocalFile(filepath.Join(req.EvidenceDir, "plugin.json")),
		"skill.md":        composeLocalFile(filepath.Join(req.SkillDir, "SKILL.md")),
		"skill-ui.yaml":   composeLocalFile(filepath.Join(req.SkillDir, "agents/openai.yaml")),
	}
	if req.Implementation != nil {
		if !filepath.IsAbs(req.Implementation.RoleFile) || !within(req.EvidenceDir, req.Implementation.RoleFile) || req.Implementation.Identity == nil {
			return nil, errors.New("invalid managed implementation role transfer")
		}
		files["role.toml"] = composeLocalFile(req.Implementation.RoleFile)
	}
	return files, nil
}

func (c cli) composeTurnExchange(ctx context.Context, e *composeEngine, req composeGuestRequest, files map[string]composeTransferFile, artifact string) error {
	scratch, err := os.MkdirTemp(e.dir, "turn-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	receipt := "turn.json"
	if req.Job.Review != nil {
		receipt = "review.json"
	}
	exchangeErr := e.receiveComposeTurn(ctx, req, files, scratch, receipt)
	if exchangeErr != nil && !errors.Is(exchangeErr, errComposeBoundary) {
		return exchangeErr
	}
	for name, dst := range map[string]io.Writer{"stdout": c.out, "stderr": c.err} {
		err := copyComposeOutput(ctx, filepath.Join(scratch, name), dst)
		if err != nil && !(exchangeErr != nil && errors.Is(err, os.ErrNotExist)) {
			return err
		}
	}
	for _, name := range []string{"result.json", receipt, "blocked.json"} {
		from := filepath.Join(scratch, name)
		if _, err := os.Lstat(from); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if err := publishComposeOutput(ctx, from, filepath.Join(artifact, name)); err != nil {
			return err
		}

	}
	if exchangeErr != nil {
		if composeTurnAction(req) == composeReviewTurn {
			return exchangeErr
		}
		if req.Version == 1 && errors.Is(exchangeErr, errComposeAuthRefresh) {
			// Preserve original native streams and put the boundary diagnostic
			// in separate setup-only evidence.
			if err := saveJSON(artifact, composeSetupAuthBlocker, true); err != nil {
				return err
			}
		}
		return composeRecipeExit(1)
	}
	var status composeNativeStatus
	if err := readJSON(scratch, "native-status.json", &status); err != nil {
		return err
	}
	return status.code()
}

func (e *composeEngine) receiveComposeTurn(ctx context.Context, req composeGuestRequest, files map[string]composeTransferFile, dir, receipt string) error {
	return e.exchange(ctx, composeTurnAction(req), req, files, dir, composeTurnOutputs(receipt))
}

func composeTurnOutputs(receipt string) map[string]int64 {
	return map[string]int64{
		"stdout": implementationByteLimit, "stderr": implementationByteLimit, "result.json": smallFileLimit,
		"blocked.json": smallFileLimit, receipt: smallFileLimit, "native-status.json": smallFileLimit,
	}
}

func copyComposeOutput(ctx context.Context, path string, out io.Writer) error {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer root.Close()
	file, size, err := openImplementationFile(root, filepath.Base(path))
	if err != nil {
		return err
	}
	defer file.Close()
	n, err := io.Copy(out, io.LimitReader(contextReader{ctx, file}, size+1))
	if n != size {
		return errors.Join(err, io.ErrUnexpectedEOF)
	}
	return err
}

func (e *composeEngine) collectImplementation(ctx context.Context, wire composeGuestRequest, d implementationDispatch, artifact string) error {
	req := wire.Job
	if d.Checks == nil || d.CheckSeconds == nil || *d.CheckSeconds < 0 || *d.CheckSeconds > maxImplementationSeconds ||
		(len(*d.Checks) > 0 && *d.CheckSeconds == 0) || !sessionPattern.MatchString(req.SessionID) {
		return errors.New("invalid managed check reservation")
	}
	if err := validateImplementationChecks(*d.Checks); err != nil {
		return err
	}
	for _, check := range *d.Checks {
		found := false
		for _, approved := range e.settings.Checks {
			if reflect.DeepEqual(check, approved) {
				found = true
				break
			}
		}
		if !found {
			return errors.New("sealed check mapping differs from frozen managed settings")
		}
	}
	allowed := map[string]int64{"collected.json": smallFileLimit, "candidate.bundle": implementationByteLimit}
	if err := e.exchange(ctx, "collect", wire, nil, artifact, allowed); err != nil {
		return err
	}
	var result implementationCollection
	if err := readJSON(artifact, "collected.json", &result); err != nil {
		return err
	}
	if result.ElapsedMS == nil || result.Checks == nil || result.Unrun == nil {
		return errors.New("missing observed candidate collection fields")
	}
	bytesLeft, err := composeEvidenceBudget(artifact, composeTransferLimit, smallFileLimit)
	if err != nil {
		return err
	}
	remaining := *d.CheckSeconds * 1000
	for i, check := range *d.Checks {
		if remaining <= 0 {
			return fmt.Errorf("check budget exhausted before %q at %s", check.Name, result.Candidate)
		}
		wire.Check, wire.Position, wire.BudgetMS = check, i, remaining
		dir, err := os.MkdirTemp(e.dir, "check-")
		if err != nil {
			return err
		}
		checkResult, elapsed, err := e.runCheck(ctx, wire, dir, artifact, &bytesLeft)
		cleanup := os.RemoveAll(dir)
		if err := errors.Join(err, cleanup); err != nil {
			return fmt.Errorf("check %q at %s: %w", check.Name, result.Candidate, err)
		}
		if checkResult.Revision != result.Candidate || checkResult.Name != check.Name || !reflect.DeepEqual(checkResult.Argv, check.Argv) || !checkResult.InputsVerified || elapsed < 0 {
			return fmt.Errorf("invalid receipt for %q at %s", check.Name, result.Candidate)
		}
		*result.ElapsedMS += elapsed
		remaining -= elapsed
		result.Checks = append(result.Checks, checkResult)
		if checkResult.Status != "exit" || !bytes.Equal(checkResult.Exit, []byte("0")) {
			for _, unrun := range (*d.Checks)[i+1:] {
				result.Unrun = append(result.Unrun, unrun.Name)
			}
			break
		}
	}
	return replaceJSON(artifact, "collected.json", ".collect-", result, true)
}

func (e *composeEngine) runCheck(ctx context.Context, wire composeGuestRequest, dir, artifact string, bytesLeft *int64) (implementationCheckReceipt, int64, error) {
	var result composeCheckTransfer
	out := implementationLog(wire.Position, "stdout")
	diagnostic := implementationLog(wire.Position, "stderr")
	exchangeErr := e.exchange(ctx, "check", wire, nil, dir, map[string]int64{
		out: implementationByteLimit, diagnostic: implementationByteLimit, "check.json": smallFileLimit,
	})
	if exchangeErr != nil && !errors.Is(exchangeErr, errComposeBoundary) {
		return result.Receipt, 0, exchangeErr
	}

	if wire.Terminal != "" {
		// Boundary failures can carry diagnostic streams without a receipt.
		// Keep those transfers out of the terminal check evidence slots.
		if exchangeErr != nil {
			return result.Receipt, 0, exchangeErr
		}
		if err := readJSON(dir, "check.json", &result); err != nil {
			return result.Receipt, 0, err
		}
		head := wire.Job.Implementation.Head
		if result.Receipt.Revision != head || result.Receipt.TerminalDispatch != terminalCheckDispatch(wire.Terminal, e.owner.Name, wire.Position, head) {
			return result.Receipt, 0, errors.New("terminal check transfer belongs to a different dispatch")
		}
		if result.Receipt.Name != wire.Check.Name || !slices.Equal(result.Receipt.Argv, wire.Check.Argv) ||
			!result.Receipt.InputsVerified || result.Elapsed <= 0 || result.Elapsed > wire.BudgetMS {
			return result.Receipt, 0, errors.New("terminal check receipt differs from the dispatched command or budget")
		}
		files, err := os.OpenRoot(dir)
		if err != nil {
			return result.Receipt, 0, err
		}
		_, verifyErr := verifyImplementationCheck(ctx, files, wire.Position, wire.Check, result.Receipt)
		if err := errors.Join(verifyErr, files.Close()); err != nil {
			return result.Receipt, 0, err
		}
	}

	for _, name := range []string{out, diagnostic} {
		info, err := os.Lstat(filepath.Join(dir, name))
		if exchangeErr != nil && errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || info.Size() > *bytesLeft {
			return result.Receipt, 0, errors.New("managed check evidence exceeds the remaining aggregate artifact budget")
		}
		*bytesLeft -= info.Size()
	}
	for _, name := range []string{out, diagnostic} {
		if exchangeErr != nil {
			if _, err := os.Lstat(filepath.Join(dir, name)); errors.Is(err, os.ErrNotExist) {
				continue
			}
		}
		if err := publishComposeOutput(ctx, filepath.Join(dir, name), filepath.Join(artifact, name)); err != nil {
			return result.Receipt, 0, err
		}
	}
	if exchangeErr != nil {
		return result.Receipt, 0, exchangeErr
	}
	if wire.Terminal == "" {
		if err := readJSON(dir, "check.json", &result); err != nil {
			return result.Receipt, 0, err
		}
	}
	return result.Receipt, result.Elapsed, nil
}

func publishComposeOutput(ctx context.Context, from, to string) error {
	f, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	return errors.Join(copyComposeOutput(ctx, from, f), f.Close())
}

type composeCheckTransfer struct {
	Receipt implementationCheckReceipt
	Elapsed int64
}

func composeEvidenceBudget(dir string, limit, reserve int64) (int64, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	// collected.json will be replaced and the host writes exit.json later.
	left := limit - 2*reserve
	for _, entry := range entries {
		if entry.Name() == "collected.json" || entry.Name() == "exit.json" {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			return 0, errors.New("invalid managed evidence inventory")
		}
		left -= info.Size()
	}
	if left < 0 {
		return 0, errors.New("managed evidence exceeds the aggregate host limit")
	}
	return left, nil
}
