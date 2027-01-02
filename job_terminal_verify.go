package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
)

// The seed is an offline Git import. It never contains native writer state.
type terminalReviewSource struct {
	Intent      string `json:"intent"`
	Parent      string `json:"parent"`
	Patch       string `json:"patch"`
	Requirement string `json:"requirement"`
	Scope       string `json:"scope"`
}
type terminalChecks struct {
	Intent   string                       `json:"intent"`
	Boundary string                       `json:"boundary"`
	Seed     string                       `json:"seed"`
	Bundle   string                       `json:"bundle"`
	Plan     []implementationCheck        `json:"plan"`
	Receipts []implementationCheckReceipt `json:"receipts"`
}
type terminalPass struct {
	Pass           string `json:"pass"`
	EvidenceSHA256 string `json:"evidence_sha256"`
	ReportSHA256   string `json:"report_sha256"`
	Seconds        int64  `json:"seconds"`
}

const terminalReviewerIdentityFile = "reviewer-identity.json"

type terminalReviewerIdentity struct {
	Phase  managedReviewCleanup `json:"phase"`
	Root   string               `json:"root"`
	View   string               `json:"view"`
	Home   string               `json:"home"`
	Events string               `json:"events_sha256"`
}

func (a terminalAttempt) evidence(root string) string {
	return filepath.Join(root, a.Invocation, a.Decision.JobID, "evidence")
}
func (a terminalAttempt) intent(s terminalSource) string {
	return continuationDigest(struct {
		Origin terminalOrigin
		Input  terminalInput
	}{s.terminalOrigin, a.terminalInput})
}

func terminalCheckDispatch(intent, owner string, position int, head string) string {
	return continuationDigest(struct {
		Intent, Owner, Head string
		Position            int
	}{intent, owner, head, position})
}

func (s terminalSource) verifyChecks(ctx context.Context, root string, a terminalAttempt, owner composeOwner) (reviewManifest, error) {
	var m reviewManifest
	dir := a.evidence(root)
	var result terminalChecks
	if err := readImplementationJSON(dir, "checks.json", &result); err != nil {
		return m, err
	}
	if result.Intent != a.intent(s) || result.Boundary != owner.Name || !reflect.DeepEqual(result.Plan, s.record.Implementation.Checks) || len(result.Receipts) != len(result.Plan) || a.Checks != continuationDigest(result) {
		return m, errors.New("check receipts differ from the reserved plan")
	}
	if err := s.verifyTerminalTransport(ctx, dir, result); err != nil {
		return m, err
	}
	files, err := os.OpenRoot(dir)
	if err != nil {
		return m, err
	}
	defer files.Close()
	for i, r := range result.Receipts {
		check := result.Plan[i]
		verdict, err := verifyImplementationCheck(ctx, files, i, check, r)
		if err != nil || verdict != "passed" || r.TerminalDispatch != terminalCheckDispatch(result.Intent, owner.Name, i, a.Decision.Candidate) || r.Revision != a.Decision.Candidate || !r.InputsVerified || r.Name != check.Name || !slices.Equal(r.Argv, check.Argv) {
			return m, fmt.Errorf("invalid or failed check %q", check.Name)
		}
	}
	return reviewManifest{a.Decision.Candidate, a.Checks, result.Receipts, []string{}}, nil
}

func (s terminalSource) verifyTerminalTransport(ctx context.Context, dir string, checks terminalChecks) error {
	for name, hash := range map[string]string{"approved.bundle": s.ApprovalBundle, "candidate.bundle": checks.Bundle, "seed.bundle": checks.Seed} {
		got, err := terminalFile(ctx, filepath.Join(dir, name))
		if err != nil || got != hash {
			return errors.New("verification transport changed")
		}
	}
	return nil
}

func (s terminalSource) stageTerminalChecks(ctx context.Context, dir string, a terminalAttempt, owner composeOwner) error {
	if err := snapshotDeliveryBundle(ctx, s.scratch, filepath.Join(dir, "approved.bundle"), s.ApprovalBundle); err != nil {
		return err
	}
	result := terminalChecks{Intent: a.intent(s), Boundary: owner.Name, Plan: s.record.Implementation.Checks}
	for name, hash := range map[string]*string{"seed.bundle": &result.Seed, "candidate.bundle": &result.Bundle} {
		path := filepath.Join(dir, name)
		args := []string{"bundle", "create", path, s.plan.branchRef()}
		if name == "candidate.bundle" {
			args = append(args, "^"+s.Job.Commit)
		}
		if _, err := implementationGitOutput(ctx, s.store, args...); err != nil {
			return err
		}
		digest, err := terminalFile(ctx, path)
		if err != nil {
			return err
		}
		*hash = digest
	}
	return replaceJSON(dir, "checks.json", ".pending-", result, true)
}

func (s terminalSource) readTerminalSeed(ctx context.Context, dir string, a terminalAttempt, owner string) (terminalChecks, error) {
	var result terminalChecks
	if err := readImplementationJSON(dir, "checks.json", &result); err != nil {
		return result, err
	}
	if result.Intent != a.intent(s) || result.Boundary != owner || !reflect.DeepEqual(result.Plan, s.record.Implementation.Checks) ||
		len(result.Receipts) != 0 || (a.Transport != "" && continuationDigest(result) != a.Transport) {
		return result, errors.New("changed offline checker seed")
	}
	return result, s.verifyTerminalTransport(ctx, dir, result)
}

func (s terminalSource) runChecks(ctx context.Context, root string, a *terminalAttempt, e *composeEngine) error {
	dir := a.evidence(root)
	if a.Transport == "" {
		return errors.New("missing prelaunch transport pin")
	}
	result, err := s.readTerminalSeed(ctx, dir, *a, e.owner.Name)
	if err != nil {
		return err
	}
	wire := composeGuestRequest{Version: jobAgreement, Terminal: result.Intent, TerminalPlan: result.Plan, Job: jobRequest{Version: jobAgreement, Mode: finalMode, jobBinding: s.Job, Implementation: &implementationDispatch{Head: a.Decision.Candidate, Identity: &s.plan.GitIdentity}}}
	tmp, err := os.MkdirTemp(e.dir, "seed-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	seed := filepath.Join(tmp, "seed.bundle")
	if err := snapshotDeliveryBundle(ctx, dir, seed, result.Seed); err != nil {
		return err
	}
	if !e.owner.Claims["terminal-checks"] {
		if err := e.claim("terminal-checks"); err != nil {
			return err
		}
	}
	if err := e.exchange(ctx, "prepare", wire, map[string]composeTransferFile{"approved.bundle": composeLocalFile(seed)}, tmp, map[string]int64{"prepared.json": smallFileLimit}); err != nil {
		return err
	}
	wire.TerminalPlan = nil
	var head string
	if err := readJSON(tmp, "prepared.json", &head); err != nil || head != a.Decision.Candidate {
		return errors.New("wrong offline checker head")
	}
	files, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer files.Close()
	left := int64(composeTransferLimit - smallFileLimit)
	deadline, _ := ctx.Deadline()
	for i, check := range result.Plan {
		wire.Position, wire.Check, wire.BudgetMS = i, check, time.Until(deadline).Milliseconds()
		if wire.BudgetMS <= 0 {
			return context.DeadlineExceeded
		}
		capture, err := os.MkdirTemp(tmp, "check-")
		if err != nil {
			return err
		}
		receipt, _, err := e.runCheck(ctx, wire, capture, dir, &left)
		if err != nil {
			return err
		}
		result.Receipts = append(result.Receipts, receipt)
		if err := replaceJSON(dir, "checks.json", ".pending-", result, true); err != nil {
			return err
		}
		verdict, err := verifyImplementationCheck(ctx, files, i, check, receipt)
		if err != nil || verdict != "passed" {
			return fmt.Errorf("check %q did not pass (%s)", check.Name, verdict)
		}
	}
	a.Checks = continuationDigest(result)
	manifest, err := s.verifyChecks(ctx, root, *a, e.owner)
	if err != nil {
		return err
	}
	a.Manifest, err = stageReviewManifest(ctx, filepath.Join(dir, "review-checks"), dir, manifest)
	if err != nil {
		return err
	}
	return stageReviewAssets(dir, false)
}

func (s terminalSource) reviewRequest(ctx context.Context, root string, a terminalAttempt, owner composeOwner, pass string, seconds int64) (jobRequest, error) {
	var req jobRequest
	dir := a.evidence(root)
	manifest, err := s.verifyChecks(ctx, root, a, owner)
	if err != nil {
		return req, err
	}
	if err := verifyReviewManifest(ctx, dir, a.Manifest, manifest); err != nil {
		return req, err
	}
	role, skill, err := reviewAssets(dir, pass, false, boundedInputs(ctx))
	if err != nil {
		return req, err
	}
	d := a.Decision
	candidate := filepath.Join(dir, "candidate.bundle")
	digest, err := terminalFile(ctx, candidate)
	if err != nil {
		return req, err
	}
	review := &reviewDispatch{Terminal: &terminalReviewSource{a.intent(s), s.Retained, d.Patch, d.Requirement, d.Scope},
		reviewIdentity: reviewIdentity{pass, d.Candidate, s.mode, a.Checks, a.Manifest, role, skill, "", digestBytes([]byte(reviewResultSchema))},
		Protocol:       reviewProtocol{Version: managedReviewVersion, Ordinal: 1}, CheckNames: reviewCheckNames(manifest),
		CheckDir: filepath.Join(dir, "review-checks"), ApprovedBundle: fileDigest{filepath.Join(dir, "approved.bundle"), s.ApprovalBundle}, CandidateBundle: fileDigest{candidate, digest}}
	prompt := composeManagedReviewBrief(s.Job, *review)
	review.BriefSHA256 = digestBytes([]byte(prompt))
	capture := filepath.Join(dir, reviewOperation(pass))
	req = jobRequest{Version: jobAgreement, jobBinding: s.Job, EvidenceDir: dir, ArtifactDir: capture, Mode: "review", Attempt: a.Ordinal, Seconds: seconds, Prompt: prompt, Codex: composeDiscoveryVersion, Checkout: composeWork + "/checkout", Review: review, Schema: filepath.Join(capture, "result.schema.json")}
	if !validComposeReviewRequest(req) || seconds > a.Reserved {
		return req, errors.New("unbound terminal review")
	}
	return req, nil
}

func (c cli) captureTerminalReview(ctx context.Context, s terminalSource, e *composeEngine, req jobRequest, ids reviewNativeIdentities, cancel context.CancelFunc) (reviewSummary, error) {
	dir := req.ArtifactDir
	var summary reviewSummary
	if err := os.Mkdir(dir, 0700); err != nil {
		return summary, err
	}
	if err := writeSyncedFile(req.Schema, []byte(reviewResultSchema)); err != nil {
		return summary, err
	}
	if err := replaceJSON(dir, "invocation.json", ".pending-", req, true); err != nil {
		return summary, err
	}
	if err := syncDirectory(req.EvidenceDir); err != nil {
		return summary, err
	}
	if err := e.verifyNoProjectResources(ctx, "container"); err != nil {
		return summary, err
	}
	if err := ctx.Err(); err != nil {
		return summary, err
	}
	e.reviewOperation = reviewOperation(req.Review.Pass)
	if err := e.claim(e.reviewOperation); err != nil {
		return summary, err
	}
	start := time.Now()
	var verdictErr error
	onReceived := func(stage string) {
		if c.terminalReviewReceived != nil {
			c.terminalReviewReceived(stage, cancel)
		}
	}
	finish := func(finalize context.Context, stage string) error {
		if err := requireAbsent(stage, composeBoundaryErrorFile); err != nil {
			if marker, readErr := readComposeBoundaryFailure(stage); readErr == nil && marker.ReviewReportSave {
				return errComposeReviewReportSave
			}
			return err
		}
		if err := requireAbsent(stage, terminalUnsavedReviewReport); err != nil {
			return err
		}
		var native composeNativeStatus
		if err := readJSON(stage, "native-status.json", &native); err != nil {
			return err
		}
		launchRefused := native.Status == "launch" && native.Exit == nil && native.Elapsed == 0
		status := jobProcessStatus{Started: true, Exit: native.Exit, WallMilliseconds: time.Since(start).Milliseconds(), Interrupted: ctx.Err() != nil}
		names := []string{"stdout", "stderr"}
		phaseEvidence := "review.json"
		if launchRefused {
			status.Exit = new(1)
			for _, name := range []string{"review.json", "result.json"} {
				if err := requireAbsent(stage, name); err != nil {
					return err
				}
			}
			phaseEvidence = "blocked.json"
			names = append(names, phaseEvidence)
		} else {
			if err := requireAbsent(stage, "blocked.json"); err != nil {
				return err
			}
			var receipt reviewReceipt
			if err := readImplementationJSON(stage, "review.json", &receipt); err != nil {
				return err
			}
			if err := checkTerminalNativeReceipt(native, receipt); err != nil {
				return err
			}
			names = append(names, phaseEvidence)
			if receipt.ReportSHA256 != "" {
				raw, err := readJobBytes(stage, "result.json")
				if err != nil || native.code() != nil || digestBytes(raw) != receipt.ReportSHA256 {
					return errors.Join(err, errors.New("captured report differs from its receipt"))
				}
				names = append(names, "result.json")
			} else if err := requireAbsent(stage, "result.json"); err != nil {
				if native.code() == nil {
					return err
				}
				names = append(names, "result.json")
			}
		}
		if native.code() != nil {
			names = append(names, "native-status.json")
		}
		for _, name := range names {
			if err := publishComposeOutput(finalize, filepath.Join(stage, name), filepath.Join(dir, name)); err != nil {
				return err
			}
		}
		if err := finalize.Err(); err != nil {
			return err
		}
		if err := replaceJSON(dir, "exit.json", ".pending-", status, true); err != nil {
			return err
		}
		if err := finalize.Err(); err != nil {
			return err
		}
		if err := writeManagedReviewCleanupFor(req, e.owner, e.reviewOperation, phaseEvidence); err != nil {
			return err
		}
		if err := finalize.Err(); err != nil {
			return err
		}
		if err := syncEvidence(dir); err != nil {
			return err
		}
		if err := finalize.Err(); err != nil {
			return err
		}
		if err := e.claim(e.reviewOperation + "-complete"); err != nil {
			return err
		}
		var owner composeOwner
		if err := readReviewRetentionOwner(e.dir, &owner); err != nil {
			return err
		}
		if !reflect.DeepEqual(owner, e.owner) {
			return errors.New("completed review owner changed")
		}
		authenticated := false
		deadline, _ := finalize.Deadline()
		reportCtx, stopReport := context.WithDeadline(ctx, deadline)
		defer stopReport()
		summary, verdictErr = s.verifiedReview(finalize, req, owner, ids, func(identity terminalReviewerIdentity) error {
			if err := finalize.Err(); err != nil {
				return err
			}
			if err := c.saveTerminalReviewerIdentity(dir, identity); err != nil {
				return err
			}
			if err := finalize.Err(); err != nil {
				return err
			}
			authenticated = true
			if c.terminalReviewerCaptured != nil {
				c.terminalReviewerCaptured(dir, cancel)
			}
			return nil
		}, reportCtx, false)
		if errors.Is(verdictErr, errTerminalReviewRootReused) || errors.Is(verdictErr, errTerminalReviewFailed) || errors.Is(verdictErr, errTerminalReviewRefused) {
			return nil
		}
		if !authenticated {
			return errors.Join(verdictErr, errors.New("unverified terminal reviewer identity"))
		}
		return nil
	}
	err := c.exchangeComposeReview(ctx, e, req, onReceived, finish)
	if err != nil {
		return summary, err
	}
	if verdictErr != nil {
		return summary, verdictErr
	}
	return summary, ctx.Err()
}

func (c cli) saveTerminalReviewerIdentity(dir string, identity terminalReviewerIdentity) error {
	if err := requireAbsent(dir, terminalReviewerIdentityFile); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	// The cleanup proof and invocation are already synced. Sync the
	// transferred receipt and native events before publishing their identity.
	for _, name := range []string{"review.json", "stdout"} {
		f, _, err := openImplementationFile(root, name)
		if err != nil {
			return err
		}
		if err := errors.Join(f.Sync(), f.Close()); err != nil {
			return err
		}
	}
	if err := replaceJSONFile(dir, terminalReviewerIdentityFile, ".identity-", identity, true); err != nil {
		return err
	}
	if c.terminalReviewSync != nil {
		return c.terminalReviewSync(dir)
	}
	return syncDirectory(dir)
}

func checkTerminalNativeReceipt(native composeNativeStatus, receipt reviewReceipt) error {
	exit, err := implementationExit(receipt.NativeExit)
	if err != nil || !reflect.DeepEqual(exit, native.Exit) || receipt.NativeStatus != native.Status ||
		receipt.ElapsedMS == nil || *receipt.ElapsedMS != native.Elapsed {
		return errors.New("native review status differs from its receipt")
	}
	switch {
	case native.Status == "exit" && exit != nil, (native.Status == "signal" || native.Status == "timeout") && exit == nil:
		return nil
	default:
		return errors.New("native review exit is unresolved")
	}
}

func verifyTerminalReviewRefusal(ctx context.Context, req jobRequest, owner composeOwner, native composeNativeStatus) error {
	dir := req.ArtifactDir
	var status jobProcessStatus
	if err := readImplementationJSON(dir, "exit.json", &status); err != nil {
		return err
	}
	if native.Exit != nil || native.Elapsed != 0 || !status.Started || status.Exit == nil || *status.Exit != 1 || status.TimedOut {
		return errors.New("native launch refusal differs from its wrapper status")
	}
	operation := reviewOperation(req.Review.Pass)
	proof, err := managedReviewCleanupFor(dir, owner, operation, "blocked.json")
	if err != nil {
		return err
	}
	if err := checkManagedReviewPhase(dir, owner, operation, proof); err != nil {
		return err
	}
	status.Interrupted = false // The stored native launch refusal establishes the outcome.
	outcome, _, refusal := readImplementationRefusal(ctx, dir, req, status)
	if outcome != "blocked" {
		return refusal
	}
	return fmt.Errorf("%w: %v", errTerminalReviewRefused, refusal)
}

func (s terminalSource) verifiedReview(ctx context.Context, req jobRequest, owner composeOwner, ids reviewNativeIdentities, capture func(terminalReviewerIdentity) error, reportCtx context.Context, inspectFindings bool) (reviewSummary, error) {
	var saved jobRequest
	dir := req.ArtifactDir
	invocation, err := readJobBytes(dir, "invocation.json")
	if err != nil {
		return reviewSummary{}, err
	}
	if err := decodeJobJSONWithKeys(invocation, &saved, true); err != nil {
		return reviewSummary{}, err
	}
	if !reflect.DeepEqual(saved, req) {
		return reviewSummary{}, errors.New("review invocation mismatch")
	}
	if requireAbsent(dir, "native-status.json") != nil {
		var native composeNativeStatus
		if err := readJSON(dir, "native-status.json", &native); err != nil {
			return reviewSummary{}, err
		}
		if native.Status == "launch" {
			return reviewSummary{}, verifyTerminalReviewRefusal(ctx, req, owner, native)
		}
	}
	authority := jobContext{Boundary: owner.Name, Checkout: digestBytes([]byte(owner.Name + "/checkout")), Workdir: req.Checkout}
	binding := terminalReviewBinding{owner, invocation, capture, reportCtx, inspectFindings}
	run, err := s.record.readBoundReview(ctx, dir, s.store, req, jobProcessStatus{}, ids, authority, &binding)
	return run.Summary, err
}

func terminalIdentityPresent(dir string) (bool, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	present := false
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".identity-") {
			return false, errors.New("unresolved terminal reviewer identity publication")
		}
		if entry.Name() == terminalReviewerIdentityFile {
			present = true
		}
	}
	return present, nil
}

func verifyTerminalReviewerIdentity(dir string, identity terminalReviewerIdentity, required bool) error {
	present, err := terminalIdentityPresent(dir)
	if err != nil || !present && !required {
		return err
	}
	var saved terminalReviewerIdentity
	if err := readImplementationJSON(dir, terminalReviewerIdentityFile, &saved); err != nil {
		return err
	}
	if saved != identity {
		return errors.New("terminal reviewer identity changed")
	}
	return nil
}

func (s terminalSource) replayReview(ctx context.Context, root string, a terminalAttempt, owner composeOwner, ids reviewNativeIdentities, pass terminalPass, coverage string) (reviewSummary, error) {
	req, err := s.reviewRequest(ctx, root, a, owner, pass.Pass, pass.Seconds)
	if err != nil {
		return reviewSummary{}, err
	}
	summary, err := s.verifiedReview(ctx, req, owner, ids, func(identity terminalReviewerIdentity) error {
		return verifyTerminalReviewerIdentity(req.ArtifactDir, identity, a.ReviewerIdentities)
	}, ctx, false)
	if err != nil {
		return reviewSummary{}, err
	}
	if summary.State != coverage || summary.Report == nil || summary.EvidenceSHA256 != pass.EvidenceSHA256 || summary.rawSHA256 != pass.ReportSHA256 {
		return reviewSummary{}, errors.New("review coverage or digest changed")
	}
	return summary, nil
}

func (s terminalSource) replayFailedReviewer(ctx context.Context, root string, a terminalAttempt, owner composeOwner, ids reviewNativeIdentities, inspectFindings bool) error {
	next := len(a.Reviews)
	if a.ElapsedMS <= 0 {
		// Unmeasured attempts spend the full reservation and cannot retry.
		return nil
	}
	mayRetry := a.Ordinal == 1 && a.Balance > 0 && !a.Findings
	// The settled envelope and cleanup have already been replayed. Plain
	// inspection can repeat an unchanged failure. Only retry admission
	// requires proof of no reviewer activity or an authenticated distinct
	// identity and report inspection for every reviewer that ran.
	retryAdmission := mayRetry && inspectFindings
	var reportCtx context.Context
	if retryAdmission {
		// Inspect the exact uncredited capture under one deadline, including
		// native events and any Git lookups needed to verify findings.
		bounded, stop := context.WithTimeout(ctx, operationTimeout)
		defer stop()
		ctx, reportCtx = bounded, bounded
	}
	allowed := map[string]bool{a.intent(s): true, "terminal-checks": true}
	for i, pass := range reviewPasses {
		operation := reviewOperation(pass)
		if i <= next {
			allowed[operation], allowed[operation+"-complete"] = true, true
		} else if err := requireAbsent(a.evidence(root), operation); err != nil {
			return err
		}
	}
	for claim, present := range owner.Claims {
		if !present || !allowed[claim] {
			return errors.New("unknown terminal review claim")
		}
	}
	if p := a.IncompleteReview; p != nil {
		if next >= len(reviewPasses) || p.Pass != reviewPasses[next] {
			return errors.New("unexpected incomplete review")
		}
		_, err := s.replayReview(ctx, root, a, owner, ids, *p, "incomplete")
		return err
	}
	if next >= len(reviewPasses) {
		return nil
	}
	pass := reviewPasses[next]
	operation := reviewOperation(pass)
	dir := filepath.Join(a.evidence(root), operation)
	present, err := terminalIdentityPresent(dir)
	if err != nil {
		return err
	}
	if !owner.Claims[operation+"-complete"] {
		if present || retryAdmission && owner.Claims[operation] {
			return errors.New("review effects lack a completed cleanup phase")
		}
		if err := errors.Join(requireAbsent(dir, "review.json"), requireAbsent(dir, "result.json"),
			requireAbsent(dir, "native-status.json"), requireAbsent(dir, managedReviewCleanupFile)); err != nil {
			return err
		}
		return nil
	}
	if !present && a.ReviewerIdentities && !mayRetry && requireAbsent(dir, "native-status.json") == nil {
		// An unqualified reviewer in an exhausted attempt can have no
		// authenticated identity. No subsequent dispatch can use this attempt.
		return nil
	}
	var saved jobRequest
	if err := readImplementationJSON(dir, "invocation.json", &saved); err != nil {
		return err
	}
	req, err := s.reviewRequest(ctx, root, a, owner, pass, saved.Seconds)
	if err != nil {
		return err
	}
	authenticated := false
	summary, err := s.verifiedReview(ctx, req, owner, ids, func(identity terminalReviewerIdentity) error {
		if err := verifyTerminalReviewerIdentity(dir, identity, a.ReviewerIdentities); err != nil {
			return err
		}
		authenticated = true
		return nil
	}, reportCtx, reportCtx != nil)
	if !present {
		if errors.Is(err, errTerminalReviewRefused) ||
			!retryAdmission && (errors.Is(err, errTerminalReviewFailed) || errors.Is(err, errTerminalReviewRootReused)) {
			return ctx.Err()
		}
	}
	if !authenticated {
		return errors.Join(err, errors.New("unverified terminal reviewer identity"))
	}
	if err != nil {
		return err
	}
	if summary.Report != nil && len(summary.Report.Findings) > 0 {
		return errors.New("failed attempt has a verified review finding")
	}
	return ctx.Err()
}

func (c cli) verifyCandidate(ctx context.Context, s terminalSource, root string, a *terminalAttempt, e *composeEngine, ids reviewNativeIdentities, cancel context.CancelFunc) error {
	if err := s.runChecks(ctx, root, a, e); err != nil {
		return err
	}
	deadline, _ := ctx.Deadline()
	for _, pass := range reviewPasses {
		if err := ctx.Err(); err != nil {
			return err
		}
		seconds := int64(time.Until(deadline) / time.Second)
		req, err := s.reviewRequest(ctx, root, *a, e.owner, pass, seconds)
		if err != nil {
			return err
		}
		summary, err := c.captureTerminalReview(ctx, s, e, req, ids, cancel)
		if summary.Report != nil && len(summary.Report.Findings) > 0 {
			a.Findings = true
		}
		if err != nil {
			return err
		}
		verified := terminalPass{pass, summary.EvidenceSHA256, summary.rawSHA256, seconds}
		if summary.State == "incomplete" && summary.Report != nil {
			a.IncompleteReview = &verified
		}
		if summary.State != "complete" || summary.Report == nil {
			return errors.New("focused review is incomplete or rejected")
		}
		a.Reviews = append(a.Reviews, verified)
	}
	return ctx.Err()
}
