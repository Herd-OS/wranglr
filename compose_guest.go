package main

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
)

const (
	composeWork      = "/job"
	composeNativeDir = "/tmp/wranglr-native"
	composeNativeUID = 65534
	composeCheckUID  = 65533
)

type composeGuestState struct {
	Terminal        string                `json:",omitempty"`
	TerminalPlan    []implementationCheck `json:",omitempty"`
	TerminalNext    int                   `json:",omitempty"`
	FinalRepair     string                `json:",omitempty"`
	StagesSHA256    string                `json:",omitempty"`
	ValidationGrant string
	ValidationProof string
	Owner           string
	Proof           recipeRequest
	Prepared        jobPrepared
	Implementation  *implementationPrepared
	SpecEntry       string
	GitConfig       string
	Identity        *planningIdentity
	Session         string
	SetupRollout    string
	SetupLoginHash  string `json:",omitempty"`
	Readiness       *jobResult
	Candidate       string
}

type composeGuestRun struct {
	dir, in, out  string
	action        string
	taskEvidence  composeTaskEvidence
	req           composeGuestRequest
	state         composeGuestState
	chown         func(string, int) error
	process       func(context.Context, *exec.Cmd, string, string, string) (composeNativeStatus, error)
	codex         string
	preflight     func(context.Context, composeDiscovery) error
	identityProbe func(*exec.Cmd) error
	readOnly      func(context.Context, composeDiscovery, string) error
	protect       func(composeDiscovery) error
	reap          func() error
	nativeDir     string
	authSource    string
	authOwner     composeAuthOwner
	reviewViewDir string
	reviewMount   func(context.Context, composeDiscovery, jobRequest) error

	readTerminalReport   func(string, string) ([]byte, error)
	renameTerminalReport func(string, string) error
}

func (c cli) composeGuest(action string) error {
	if os.Getuid() != 0 || os.Getpid() != 1 {
		if composeOfflineOperation(action) {
			return composeGuestSupervisor
		}
		return errors.New("managed guest must be the root supervisor in the disposable container PID namespace")
	}
	return c.runComposeGuest(composeGuestRun{
		dir: composeWork, action: action, chown: composeChownTree, process: composeRunProcess,
		codex: composeGuestCodex, preflight: verifyComposeNative, protect: protectComposeNative,
		readOnly: verifyComposeReadOnly, reap: composeReap, nativeDir: composeNativeDir, authSource: composeGuestAuth,
		reviewViewDir: composeReviewView, reviewMount: verifyComposeReviewMount,
	})
}

func (c cli) runComposeGuest(g composeGuestRun) (err error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	action := g.action
	phase := composeGuestWorkspace
	defer func() {
		if err != nil && composeOfflineOperation(action) {
			err = phase
		}
	}()
	private := g.private()
	if composeReviewViewAction(action) {
		private = "/tmp"
	}
	if err := os.Mkdir(private, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	dir, err := os.MkdirTemp(private, "operation-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	g.in, g.out = filepath.Join(dir, "in"), filepath.Join(dir, "out")
	for _, path := range []string{g.in, g.out} {
		if err := os.Mkdir(path, 0700); err != nil {
			return err
		}
	}
	// A detached or broken attach must not leave the supervisor reading stdin forever.
	phase = composeGuestRequestInput
	timer := time.AfterFunc(operationTimeout, func() { _ = os.Stdin.Close() })
	allowed := map[string]int64{"request.json": smallFileLimit}
	switch action {
	case "prepare":
		allowed["approved.bundle"] = implementationByteLimit
		for _, name := range []string{"plugin.json", "skill.md", "skill-ui.yaml", "role.toml"} {
			allowed[name] = smallFileLimit
		}
	case "turn", composeReadOnlyTurn:
		allowed["schema.json"] = smallFileLimit
	case composeReviewPrepare:
		// The curated inventory is checked again against the manifest after extraction.
		for i := range 9999 {
			for _, stream := range []string{"stdout", "stderr"} {
				allowed[implementationLog(i, stream)] = implementationByteLimit
			}
		}
		allowed["approved.bundle"], allowed["candidate.bundle"] = implementationByteLimit, implementationByteLimit
		allowed[reviewManifestFile] = smallFileLimit
		allowed["schema.json"] = smallFileLimit
	case composeReviewTurn, composeReviewProbe, composeReviewClear:
	case "collect", "check", "proof-validate", "proof-collect", composeReadOnlyProbe:
	default:
		return errors.New("unrecognized managed guest operation")
	}
	err = readComposeArchive(ctx, c.in, g.in, allowed, nil)
	timer.Stop()
	if err != nil {
		return err
	}
	if err := readJSON(g.in, "request.json", &g.req); err != nil {
		return err
	}
	if !strings.HasPrefix(g.req.Owner, "wranglr-") ||
		(g.req.Version != 1 && g.req.Version != jobAgreement) ||
		g.req.BudgetMS < 0 || g.req.BudgetMS > maxImplementationSeconds*1000 {
		return errors.New("invalid managed guest request")
	}
	if (g.req.Version == 1 && g.req.Job.Implementation != nil) ||
		(composeModelTurn(action) && action != composeTurnAction(g.req)) {
		return errors.New("managed turn does not match its approved mount policy")
	}
	if action != "prepare" && !composeReviewViewAction(action) {
		phase = composeGuestPreparedState
		if err := readJSON(private, "state.json", &g.state); err != nil {
			return err
		}
		if g.state.Owner != g.req.Owner || g.req.Version == 1 && (g.state.Proof.ProofID != g.req.Proof.ProofID || g.state.Proof.Revision != g.req.Proof.Revision) ||
			g.req.Version == jobAgreement && g.state.Prepared.jobBinding != g.req.Job.jobBinding {
			return errors.New("managed guest identity differs from preparation")
		}
	}
	phase = composeGuestWorkspace
	if err := g.pinGuestOutput(); err != nil {
		return err
	}
	control, cancelControl := context.WithTimeout(ctx, operationTimeout)
	defer cancelControl()
	switch action {
	case "prepare":
		err = g.prepare(control)
	case "turn", composeReadOnlyTurn:
		err = g.turn(control)
	case composeReadOnlyProbe:
		err = g.probeReadOnly(control)
	case "collect":
		err = g.collect(control)
	case "check", "proof-validate":
		err = g.check(control)
	case "proof-collect":
		err = g.proofCollect(control)
	case composeReviewPrepare:
		err = g.prepareComposeReview(control)
	case composeReviewTurn, composeReviewProbe:
		err = g.runComposeReview(control)
	case composeReviewClear:
		err = removeComposeNative(filepath.Join(g.dir, filepath.Base(composeReviewView)))
	}
	if err != nil {
		// Preserve only already captured artifacts. The marker is consumed
		// by the host transport and never admitted as job evidence.
		var offline composeOfflineFailure
		if action == "prepare" {
			offline = composeGuestPrepare
		} else if composeOfflineOperation(action) {
			errors.As(err, &offline)
		}
		phase = composeGuestTransfer
		if err := saveJSON(g.out, composeBoundaryErrorFile, composeBoundaryFailure{ReadOnlyMount: errors.Is(err, errComposeReadOnlyMount),
			AuthRefresh: errors.Is(err, errComposeAuthRefresh), RoleConflict: errors.Is(err, errComposeRoleConflict),
			ModelTools: errors.Is(err, errComposeModelTools), Offline: offline,
			ReviewReportSave: errors.Is(err, errComposeReviewReportSave)}); err != nil {
			return err
		}
	}
	phase = composeGuestTransfer
	items, err := os.ReadDir(g.out)
	if err != nil {
		return err
	}
	files := map[string]composeTransferFile{}
	for _, item := range items {
		files[item.Name()] = composeLocalFile(filepath.Join(g.out, item.Name()))
	}
	transfer, cancelTransfer := context.WithTimeout(ctx, operationTimeout)
	defer cancelTransfer()
	return writeComposeArchive(transfer, c.out, files, g.taskEvidence)
}

func (g *composeGuestRun) pinGuestOutput() error {
	var name string
	switch g.action {
	case "turn", composeReadOnlyTurn:
		name = "readiness"
		if g.req.Version == 1 {
			switch g.req.Proof.Mode {
			case "start", "resume":
				name = "proof-" + g.req.Proof.Mode
			default:
				return errors.New("unknown setup turn claim")
			}
		} else if g.req.Job.Implementation != nil {
			name = "writer"
		}
	case "check":
		if g.req.Position < 0 || g.req.Position > 9998 {
			return errors.New("unsupported check ordinal")
		}
		name = fmt.Sprintf("check-%04d", g.req.Position+1)
	default:
		return nil
	}
	if g.req.Job.Mode == validationRepairMode {
		name = "validation-" + name
	}
	parent := filepath.Join(g.private(), "captured")
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	g.out = filepath.Join(parent, name)
	// Keep raw output across attach loss. Destroy removes the job volume;
	// terminal retention preserves these files with the unreturned work.
	return os.Mkdir(g.out, 0700)
}

func (g composeGuestRun) private() string  { return filepath.Join(g.dir, ".runner") }
func (g composeGuestRun) checkout() string { return filepath.Join(g.dir, "checkout") }
func (g composeGuestRun) save() error {
	return replaceJSON(g.private(), "state.json", ".state-", g.state, true)
}

func (g *composeGuestRun) prepare(ctx context.Context) error {
	if err := requireAbsent(g.private(), "state.json"); err != nil {
		return err
	}
	req := g.req.Job
	if req.Mode == finalMode {
		return g.prepareFinal(ctx)
	}
	g.state.Owner = g.req.Owner
	binding := req.jobBinding
	if g.req.Version == 1 {
		g.state.Proof = g.req.Proof
		binding.Commit = g.req.Proof.Revision
		if !revisionPattern.MatchString(binding.Commit) {
			return errors.New("invalid setup revision")
		}
	} else if err := validateComposeBinding(binding); err != nil {
		return err
	}
	seed := binding
	if req.Implementation != nil && req.Implementation.FinalRepair != nil {
		seed.Start = req.Implementation.FinalRepair.Head
		g.state.FinalRepair = continuationDigest(req.Implementation.FinalRepair)
	}
	if err := g.importBundle(ctx, seed, req.Implementation); err != nil {
		return err
	}
	if err := g.prepareNative(ctx); err != nil {
		return err
	}
	if g.req.Version == 1 {
		if err := g.save(); err != nil {
			return err
		}
		return saveJSON(g.out, "prepared.json", preparedResult{g.req.Proof.ProofID, binding.Commit, g.checkout(), true, true})
	}
	var specErr error
	g.state.SpecEntry, specErr = composeSpecEntry(ctx, g.checkout(), binding, binding.Commit)
	if specErr != nil {
		return specErr
	}
	if err := g.verifyCheckout(ctx, g.checkout(), seed.executionStart(), true); err != nil {
		return err
	}
	prepared := jobPrepared{
		jobObservation: jobObservation{binding, g.checkout(), true, true, true},
		Independent:    true, PrivateState: true, Skill: *req.Skill, Codex: composeDiscoveryVersion,
	}
	g.state.Prepared = prepared
	if req.Implementation != nil {
		expected := req.Implementation
		g.state.StagesSHA256 = expected.StagesSHA256
		g.state.ValidationGrant = expected.Grant
		role := g.composeRole()
		if expected.Head != seed.executionStart() || expected.Role != role {
			return errors.New("prepared implementation differs from the approved head or role")
		}
		if err := os.Mkdir(filepath.Join(g.private(), "checks"), 0700); err != nil {
			return err
		}
		g.state.Implementation = &implementationPrepared{jobPrepared: prepared, Mode: req.Mode, Attempt: req.Attempt,
			Context: implementationContext{jobContext: jobContext{
				Boundary: g.req.Owner, Checkout: digestBytes([]byte(g.req.Owner + "/checkout")),
				Private: digestBytes([]byte(g.req.Owner + "/codex")), Workdir: g.checkout(), Policy: "danger-full-access",
			}, LogDir: filepath.Join(g.private(), "checks"), Isolated: true, SkillResolved: true, Role: role},
		}
		if err := g.save(); err != nil {
			return err
		}
		return saveJSON(g.out, "prepared.json", g.state.Implementation)
	}
	if err := g.save(); err != nil {
		return err
	}
	return saveJSON(g.out, "prepared.json", prepared)
}

func validateComposeBinding(binding jobBinding) error {
	if binding.Start != "" && (!revisionPattern.MatchString(binding.Start) || len(binding.Start) != len(binding.Commit) ||
		binding.Start == binding.Commit || binding.Start == binding.Parent || !nonblank(binding.Assignment) || len(binding.Assignment) > 4096) ||
		binding.Start == "" && binding.Assignment != "" {
		return errors.New("invalid managed continuation binding")
	}
	if binding.ReviewBaseline != "" && (binding.Start == "" || !revisionPattern.MatchString(binding.ReviewBaseline) ||
		len(binding.ReviewBaseline) != len(binding.Commit) || binding.ReviewBaseline == binding.Commit || binding.ReviewBaseline == binding.Parent) {
		return errors.New("invalid managed cumulative review baseline")
	}
	if !strings.HasPrefix(binding.JobID, "plan-") || !revisionPattern.MatchString(binding.Commit) ||
		!revisionPattern.MatchString(binding.Parent) || len(binding.Commit) != len(binding.Parent) ||
		!proposalDigest.MatchString(binding.SpecSHA256) || filepath.Clean(binding.SpecPath) != binding.SpecPath ||
		!filepath.IsLocal(binding.SpecPath) || binding.Branch == "" || strings.HasPrefix(binding.Branch, "-") ||
		strings.ContainsAny(binding.Branch+binding.SpecPath, "\x00\r\n") {
		return errors.New("invalid managed Git binding")
	}
	return nil
}

func (g *composeGuestRun) importBundle(ctx context.Context, binding jobBinding, implementation *implementationDispatch) error {
	dir := g.checkout()
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	format := composeObjectFormat(binding.Commit)
	bundle := filepath.Join(g.in, "approved.bundle")
	ref := "HEAD"
	if g.req.Version == jobAgreement {
		ref = "refs/heads/" + binding.Branch
	}
	if err := importComposeBundle(ctx, dir, bundle, format, binding.executionStart()+" "+ref+"\n"); err != nil {
		return err
	}
	if g.req.Version == jobAgreement {
		parent, err := composeGitOutput(ctx, dir, "rev-list", "--parents", "-n", "1", binding.Commit)
		if err != nil || parent != binding.Commit+" "+binding.Parent+"\n" {
			return errors.New("sealed revision does not have its single approved parent")
		}
		changed, err := composeGitOutput(ctx, dir, "diff-tree", "-r", "--no-commit-id", "--name-status", "-z", binding.Parent, binding.Commit)
		if err != nil || changed != "A\x00"+binding.SpecPath+"\x00" {
			return errors.New("sealed revision does not add only the approved spec")
		}
		if binding.Start != "" {
			entry, err := composeSpecEntry(ctx, dir, binding, binding.Commit)
			if err != nil {
				return err
			}
			get := func(args ...string) (string, error) { return composeGitOutput(ctx, dir, args...) }
			if err := verifyContinuationSpecHistory(get, binding.Commit, binding.Start, binding.SpecPath, entry); err != nil {
				return err
			}
			if binding.ReviewBaseline != "" {
				if _, err := get("merge-base", "--is-ancestor", binding.ReviewBaseline, binding.Start); err != nil {
					return errors.New("cumulative review baseline is outside writer start history")
				}
			}
		}
	} else {
		ref = "refs/heads/wranglr-proof"
	}
	identity := (*planningIdentity)(nil)
	if implementation != nil {
		identity = implementation.Identity
	}
	if err := composeConfigureGit(ctx, dir, identity); err != nil {
		return err
	}
	if err := checkoutComposeRevision(ctx, dir, ref, binding.executionStart()); err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(dir, ".git", "config"))
	if err != nil {
		return err
	}
	g.state.GitConfig = digestBytes(data)
	g.state.Identity = identity
	if err := g.verifyCheckout(ctx, dir, binding.executionStart(), true); err != nil {
		return err
	}
	return g.chown(dir, composeNativeUID)
}

func composeObjectFormat(oid string) string {
	if len(oid) == 64 {
		return "sha256"
	}
	return "sha1"
}

func composeConfigureGit(ctx context.Context, dir string, id *planningIdentity) error {
	info := filepath.Join(dir, ".git", "info")
	if err := os.MkdirAll(info, 0700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(info, "attributes"), []byte(rawCheckoutAttributes), 0600); err != nil {
		return err
	}
	settings := map[string]string{"core.hooksPath": "/dev/null", "core.fsmonitor": "false", "core.autocrlf": "false", "core.filemode": "true", "credential.helper": "", "submodule.recurse": "false", "commit.gpgsign": "false"}
	if id != nil {
		settings["author.name"], settings["author.email"] = id.AuthorName, id.AuthorEmail
		settings["committer.name"], settings["committer.email"] = id.CommitterName, id.CommitterEmail
	}
	for key, value := range settings {
		if _, err := composeGitOutput(ctx, dir, "config", "--local", "--", key, value); err != nil {
			return err
		}
	}
	return nil
}

func (g composeGuestRun) verifyGitMetadata(ctx context.Context, dir string, expected string) error {
	for _, path := range []string{dir, filepath.Join(dir, ".git"), filepath.Join(dir, ".git", "objects"), filepath.Join(dir, ".git", "refs")} {
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() {
			return errors.New("checkout Git metadata is not independent")
		}
	}
	for _, name := range []string{"objects/info/alternates", "objects/info/http-alternates", "config.worktree", "commondir", "shallow", "info/grafts", "refs/replace"} {
		if err := requireAbsent(filepath.Join(dir, ".git"), name); err != nil {
			return errors.New("unsafe inherited Git metadata")
		}
	}
	root, err := os.OpenRoot(filepath.Join(dir, ".git"))
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := identifyInputFile(ctx, root, "config", nil)
	if err != nil || info.Target != filepath.Join(dir, ".git", "config") || info.SHA256 != expected {
		return errors.New("checkout Git configuration changed")
	}
	attributes, err := identifyInputFile(ctx, root, "info/attributes", []byte(rawCheckoutAttributes))
	if err != nil || attributes.Target != filepath.Join(dir, ".git", "info", "attributes") {
		return errors.New("checkout Git attributes changed")
	}
	return nil
}

func (g composeGuestRun) verifyCheckout(ctx context.Context, dir, head string, all bool) error {
	if err := g.verifyGitMetadata(ctx, dir, g.state.GitConfig); err != nil {
		return err
	}
	binding := g.req.Job.jobBinding
	wantRef := "refs/heads/" + binding.Branch
	if g.req.Version == 1 {
		wantRef = "refs/heads/wranglr-proof"
	}
	if dir != g.checkout() {
		wantRef = "refs/heads/wranglr-check"
	}
	symbolic, err := composeGitOutput(ctx, dir, "symbolic-ref", "HEAD")
	if err != nil || symbolic != wantRef+"\n" {
		return errors.New("checkout HEAD is not the direct expected topic")
	}
	direct, err := composeGitOutput(ctx, dir, "for-each-ref", "--format=%(refname) %(objectname) %(symref)", "--", wantRef)
	if err != nil || direct != wantRef+" "+head+" \n" {
		return errors.New("checkout has the wrong full revision")
	}
	root, err := composeGitOutput(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil || root != dir+"\n" {
		return errors.New("Git disagrees about the exact checkout boundary")
	}
	if err := composeIndexFlags(ctx, dir); err != nil {
		return err
	}
	args := []string{"status", "--porcelain=v1", "-z", "--untracked-files=no", "--ignore-submodules=none"}
	if all {
		args = []string{"status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignored", "--ignore-submodules=none"}
	}
	status, err := composeGitOutput(ctx, dir, args...)
	if err != nil || status != "" {
		return errors.New("checkout contains changed or unapproved paths")
	}
	if err := verifyComposeTree(ctx, dir, head); err != nil {
		return err
	}
	if g.req.Version == jobAgreement && g.state.SpecEntry != "" {
		entry, err := composeSpecEntry(ctx, dir, binding, head)
		if err != nil || entry != g.state.SpecEntry {
			return errors.New("checkout changes the approved spec bytes or mode")
		}
	}
	return nil
}

type composeIndexScanner struct{ pending []byte }

func (s *composeIndexScanner) Write(p []byte) (int, error) {
	for _, b := range p {
		if b == 0 {
			if len(s.pending) < 3 || s.pending[0] != 'H' || s.pending[1] != ' ' {
				return 0, errors.New("Git index has unresolved or hidden tracked entries")
			}
			s.pending = s.pending[:0]
		} else {
			if len(s.pending) >= 1<<16 {
				return 0, errors.New("Git index entry exceeds supported length")
			}
			s.pending = append(s.pending, b)
		}
	}
	return len(p), nil
}

func composeIndexFlags(ctx context.Context, dir string) error {
	var scanner composeIndexScanner
	if err := composeGitRun(ctx, dir, &scanner, "ls-files", "-v", "-z"); err != nil {
		return err
	}
	if len(scanner.pending) != 0 {
		return errors.New("incomplete Git tracked file inventory")
	}
	return nil
}

func composeSpecEntry(ctx context.Context, dir string, binding jobBinding, head string) (string, error) {
	entry, err := composeGitOutput(ctx, dir, "ls-tree", "-z", head, "--", binding.SpecPath)
	if err != nil || (!strings.HasPrefix(entry, "100644 blob ") && !strings.HasPrefix(entry, "100755 blob ")) ||
		!strings.HasSuffix(entry, "\t"+binding.SpecPath+"\x00") || strings.Count(entry, "\x00") != 1 {
		return "", errors.New("approved spec is not one regular Git blob")
	}
	hash := sha256.New()
	limit := &composeLimitedWriter{w: hash, left: smallFileLimit}
	if err := composeGitRun(ctx, dir, limit, "cat-file", "blob", head+":"+binding.SpecPath); err != nil {
		return "", err
	}
	if fmt.Sprintf("%x", hash.Sum(nil)) != binding.SpecSHA256 {
		return "", errors.New("approved raw spec digest changed")
	}
	return entry, nil
}

func (g composeGuestRun) composeRole() fileDigest {
	data, _ := jobInstruction(implementerSource, false)
	return fileDigest{implementerFile, digestBytes(data)}
}

func (g composeGuestRun) collect(ctx context.Context) error {
	req := g.req.Job
	if g.state.Implementation == nil {
		if g.state.Readiness == nil || req.Checkout != g.checkout() {
			return errors.New("managed readiness result is missing")
		}
		if err := g.verifyCheckout(ctx, g.checkout(), req.executionStart(), true); err != nil {
			return err
		}
		return saveJSON(g.out, "collected.json", jobCollected{g.state.Prepared.jobObservation, *g.state.Readiness})
	}
	if err := g.checkTurnBinding(false); err != nil {
		return err
	}
	if req.SessionID != g.state.Session || !sessionPattern.MatchString(g.state.Session) {
		return errors.New("collection does not match the observed native root")
	}
	candidate := req.Implementation.Head
	if !revisionPattern.MatchString(candidate) || len(candidate) != len(req.Commit) || candidate == req.executionStart() {
		return errors.New("candidate is not a new approved-format OID")
	}
	if err := g.verifyCandidate(ctx, candidate); err != nil {
		return err
	}
	ref := "refs/heads/" + req.Branch
	bundle := filepath.Join(g.out, "candidate.bundle")
	if err := composeGitRun(ctx, g.checkout(), io.Discard, "bundle", "create", bundle, ref, "^"+req.executionStart()); err != nil {
		return err
	}
	root, err := os.OpenRoot(g.out)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := checkBundleHeader(root, "candidate.bundle", composeObjectFormat(req.Commit), req.executionStart(), candidate, ref); err != nil {
		return err
	}
	hash, err := implementationFile(ctx, root, "candidate.bundle")
	if err != nil {
		return err
	}
	g.state.Candidate = candidate
	if err := g.save(); err != nil {
		return err
	}
	zero := int64(0)
	result := implementationCollection{ValidationProof: req.Implementation.validationProof(), jobObservation: g.state.Prepared.jobObservation, Mode: req.Mode, Attempt: req.Attempt, Context: g.state.Implementation.Context,
		Root: g.state.Session, Candidate: candidate, BundleSHA256: hash.SHA256, Fenced: true, WriterQuiescent: true, Quiescent: true, ElapsedMS: &zero,
		Checks: []implementationCheckReceipt{}, Unrun: []string{},
	}
	return saveJSON(g.out, "collected.json", result)
}

func (g composeGuestRun) verifyCandidate(ctx context.Context, candidate string) error {
	if err := g.verifyCheckout(ctx, g.checkout(), candidate, true); err != nil {
		return err
	}
	req := g.req.Job
	history, err := composeGitOutput(ctx, g.checkout(), "rev-list", "--reverse", "--parents", req.executionStart()+".."+candidate)
	if err != nil {
		return err
	}
	parent := req.executionStart()
	for row := range strings.SplitSeq(strings.TrimSpace(history), "\n") {
		fields := strings.Fields(row)
		if len(fields) != 2 || fields[1] != parent {
			return errors.New("managed candidate must extend the approved revision linearly")
		}
		entry, err := composeSpecEntry(ctx, g.checkout(), req.jobBinding, fields[0])
		if err != nil || entry != g.state.SpecEntry {
			return errors.New("managed candidate history changed the approved spec")
		}
		who, err := composeGitOutput(ctx, g.checkout(), "log", "-1", "--format=%an <%ae>%n%cn <%ce>", fields[0])
		identity := g.state.Identity.identities()
		if err != nil || who != identity[0]+"\n"+identity[1]+"\n" {
			return errors.New("managed candidate used an unapproved Git identity")
		}
		parent = fields[0]
	}
	if req.Mode == validationRepairMode {
		failed := req.Implementation.Failure.Candidate
		trees, err := composeGitOutput(ctx, g.checkout(), "rev-parse", failed+"^{tree}", candidate+"^{tree}")
		ids := strings.Fields(trees)
		if err != nil || len(ids) != 2 || ids[0] == ids[1] || !strings.Contains(history, " "+failed+"\n") {
			return errors.New("managed repair must extend and change the failed candidate")
		}
	}
	if req.Start != "" && req.ReviewBaseline == "" {
		headTree, err := composeGitOutput(ctx, g.checkout(), "rev-parse", candidate+"^{tree}")
		baseTree, baseErr := composeGitOutput(ctx, g.checkout(), "rev-parse", req.Start+"^{tree}")
		if err != nil || baseErr != nil || headTree == baseTree {
			return errors.New("managed continuation requires a repair tree delta")
		}
	}
	if parent != candidate {
		return errors.New("managed candidate differs from the observed direct topic")
	}
	return nil
}

func (g composeGuestRun) checkTurnBinding(turn bool) error {
	req := g.req.Job
	prepared := g.state.Prepared
	if req.Checkout != prepared.Checkout || turn && (req.Codex != prepared.Codex || !reflect.DeepEqual(req.Skill, &prepared.Skill)) {
		return errors.New("managed dispatch differs from the prepared checkout, runtime or skill")
	}
	if req.Implementation == nil || g.state.Implementation == nil {
		if req.Implementation != nil || g.state.Implementation != nil {
			return errors.New("managed dispatch changed its operation mode")
		}
		return nil
	}
	p := g.state.Implementation
	d := req.Implementation
	head := req.executionStart()
	if d.FinalRepair != nil {
		if g.state.FinalRepair != continuationDigest(d.FinalRepair) {
			return errors.New("final repair binding changed")
		}
		head = d.FinalRepair.Head
	} else if g.state.FinalRepair != "" {
		return errors.New("missing final repair proof")
	}
	if d.StagesSHA256 != g.state.StagesSHA256 || d.StagesSHA256 != "" && (!proposalDigest.MatchString(d.StagesSHA256) || req.jobBinding != prepared.jobBinding) || d.Grant != g.state.ValidationGrant {
		return errors.New("managed approval changed")
	}
	if req.Mode == validationRepairMode {
		if req.Attempt != 2 || d.Failure == nil || !proposalDigest.MatchString(d.Grant) ||
			turn && (g.state.ValidationProof != "" || d.Head != g.state.Candidate || req.SessionID != "") ||
			!turn && (g.state.ValidationProof != d.validationProof() || g.state.Session != req.SessionID || g.state.Session == d.Failure.Root) {
			return errors.New("invalid validation repair boundary")
		}
	} else if req.Attempt != 1 || req.Mode != "implement" || d.Failure != nil || g.state.ValidationProof != "" || turn && d.Head != head {
		return errors.New("invalid managed initial writer binding")
	}
	if req.Implementation.Context == nil || *req.Implementation.Context != p.Context ||
		req.Implementation.Role != p.Context.Role {
		return errors.New("managed dispatch differs from the pinned implementation context")
	}
	return nil
}

func composeChownTree(dir string, uid int) error {
	return filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Lchown(path, uid, uid)
	})
}

func checkComposeSkill(dir string, skill *jobSkill) error {
	if skill == nil || skill.Plugin != pluginID || skill.Version != pluginVersion || skill.Name != executionSkillName ||
		!slices.EqualFunc(skill.Files, []fileDigest{{Path: "SKILL.md"}, {Path: "agents/openai.yaml"}}, func(a, b fileDigest) bool { return a.Path == b.Path }) {
		return errors.New("invalid packaged execution skill identity")
	}
	for _, file := range []struct{ name, source, digest string }{
		{"plugin.json", "", skill.Manifest},
		{"skill.md", executionSkillDir + "/SKILL.md", skill.Files[0].SHA256},
		{"skill-ui.yaml", executionSkillDir + "/agents/openai.yaml", skill.Files[1].SHA256},
	} {
		data := sourcePluginManifest
		if file.source != "" {
			var err error
			data, err = jobInstruction(file.source, false)
			if err != nil {
				return err
			}
		}
		from, err := os.ReadFile(filepath.Join(dir, file.name))
		if err != nil || digestBytes(from) != digestBytes(data) {
			return errors.New("transferred execution skill differs from the shipped package")
		}
		if digestBytes(from) != file.digest {
			return errors.New("transferred execution skill differs from its sealed digest")
		}
	}
	return nil
}

func composeGitRun(ctx context.Context, dir string, output io.Writer, args ...string) error {
	return boundedImplementationGit(ctx, dir, output, append([]string{"-c", "safe.directory=" + dir}, args...)...)
}

func composeGitOutput(ctx context.Context, dir string, args ...string) (string, error) {
	return implementationGitOutput(ctx, dir, append([]string{"-c", "safe.directory=" + dir}, args...)...)
}

// verifyComposeTree compares worktree bytes directly with committed blob
// identities. The writable Git index is checked separately and its stat cache
// cannot provide the tracked-content evidence for a receipt.
func verifyComposeTree(ctx context.Context, dir, head string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	scan := composeTreeWriter{ctx: ctx, root: root, format: composeObjectFormat(head)}
	if err := composeGitRun(ctx, dir, &scan, "ls-tree", "-r", "-z", "--full-tree", head); err != nil {
		return errors.Join(scan.failure, err)
	}
	if len(scan.pending) != 0 {
		return errors.New("incomplete committed worktree inventory")
	}
	return nil
}

type composeTreeWriter struct {
	ctx     context.Context
	root    *os.Root
	format  string
	pending []byte
	failure error
}

func (w *composeTreeWriter) Write(data []byte) (int, error) {
	for _, b := range data {
		if b != 0 {
			if len(w.pending) >= 1<<16 {
				return 0, errors.New("committed path is too long")
			}
			w.pending = append(w.pending, b)
			continue
		}
		if err := w.entry(string(w.pending)); err != nil {
			w.failure = err
			return 0, err
		}
		w.pending = w.pending[:0]
	}
	return len(data), nil
}

func (w *composeTreeWriter) entry(row string) error {
	header, path, ok := strings.Cut(row, "\t")
	fields := strings.Fields(header)
	if !ok || len(fields) != 3 || fields[1] != "blob" || !filepath.IsLocal(path) || filepath.Clean(path) != path {
		return errors.New("managed Compose requires regular tracked files and symlinks, with no Git submodules")
	}
	directory := filepath.Dir(path)
	if directory != "." {
		resolved, err := confinedPath(w.root.Name(), directory)
		if err != nil || resolved != filepath.Join(w.root.Name(), directory) {
			return errors.New("tracked parent path was replaced")
		}
	}
	var h hash.Hash
	if w.format == "sha256" {
		h = sha256.New()
	} else {
		h = sha1.New()
	}
	switch fields[0] {
	case "120000":
		value, err := w.root.Readlink(path)
		if err != nil {
			return fmt.Errorf("tracked symlink %q changed", path)
		}
		fmt.Fprintf(h, "blob %d\x00%s", len(value), value)
	case "100644", "100755":
		info, err := w.root.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || (info.Mode().Perm()&0100 != 0) != (fields[0] == "100755") {
			return fmt.Errorf("tracked file %q changed its type or mode", path)
		}
		f, err := openCheckedEvidenceFile(w.root, path, info)
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "blob %d\x00", info.Size())
		n, copyErr := io.Copy(h, io.LimitReader(contextReader{w.ctx, f}, info.Size()+1))
		if err := errors.Join(copyErr, f.Close()); err != nil {
			return err
		}
		if n != info.Size() {
			return fmt.Errorf("tracked file %q changed during inspection", path)
		}
	default:
		return errors.New("unsupported committed Git file mode")
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != fields[2] {
		return fmt.Errorf("tracked file %q does not match the committed blob", path)
	}
	return w.ctx.Err()
}

func importComposeBundle(ctx context.Context, dir, bundle, format, expectedRef string) error {
	for _, args := range [][]string{{"init", "--quiet", "--template=", "--object-format=" + format}, {"bundle", "verify", bundle}} {
		if _, err := composeGitOutput(ctx, dir, args...); err != nil {
			return err
		}
	}
	ref, err := composeGitOutput(ctx, dir, "bundle", "unbundle", bundle)
	if err != nil || ref != expectedRef {
		return errors.New("bundle does not import the exact expected direct revision and ref")
	}
	return nil
}

func checkoutComposeRevision(ctx context.Context, dir, ref, revision string) error {
	for _, args := range [][]string{{"update-ref", ref, revision}, {"symbolic-ref", "HEAD", ref}, {"read-tree", "--reset", "-u", revision}} {
		if _, err := composeGitOutput(ctx, dir, args...); err != nil {
			return err
		}
	}
	return nil
}
