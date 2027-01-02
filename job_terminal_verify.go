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

func captureTerminalReview(ctx context.Context, e *composeEngine, req jobRequest) error {
	dir := req.ArtifactDir
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	if err := writeSyncedFile(req.Schema, []byte(reviewResultSchema)); err != nil {
		return err
	}
	if err := replaceJSON(dir, "invocation.json", ".pending-", req, true); err != nil {
		return err
	}
	if err := syncDirectory(req.EvidenceDir); err != nil {
		return err
	}
	out, err := os.OpenFile(filepath.Join(dir, "stdout"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	diag, err := os.OpenFile(filepath.Join(dir, "stderr"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		out.Close()
		return err
	}
	defer out.Close()
	defer diag.Close()
	if err := e.verifyNoProjectResources(ctx, "container"); err != nil {
		return err
	}
	e.reviewOperation = reviewOperation(req.Review.Pass)
	if err := e.claim(e.reviewOperation); err != nil {
		return err
	}
	start := time.Now()
	err = (cli{out: out, err: diag}).exchangeComposeReview(ctx, e, req)
	status := jobProcessStatus{Started: true, WallMilliseconds: time.Since(start).Milliseconds(), Interrupted: ctx.Err() != nil}
	if err == nil {
		status.Exit = new(0)
	}
	return errors.Join(err, out.Sync(), diag.Sync(), replaceJSON(dir, "exit.json", ".pending-", status, true))
}

func saveTerminalReviewerIdentity(dir string, identity terminalReviewerIdentity) error {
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
	return replaceJSON(dir, terminalReviewerIdentityFile, ".identity-", identity, true)
}

func (s terminalSource) verifiedReview(ctx context.Context, req jobRequest, owner composeOwner, ids reviewNativeIdentities, capture func(terminalReviewerIdentity) error, reportCtx context.Context) (reviewSummary, error) {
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
	authority := jobContext{Boundary: owner.Name, Checkout: digestBytes([]byte(owner.Name + "/checkout")), Workdir: req.Checkout}
	binding := terminalReviewBinding{owner, invocation, capture, reportCtx}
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
	}, ctx)
	if err != nil {
		return reviewSummary{}, err
	}
	if summary.State != coverage || summary.Report == nil || summary.EvidenceSHA256 != pass.EvidenceSHA256 || summary.rawSHA256 != pass.ReportSHA256 {
		return reviewSummary{}, errors.New("review coverage or digest changed")
	}
	return summary, nil
}

func (s terminalSource) replayFailedReviewer(ctx context.Context, root string, a terminalAttempt, owner composeOwner, ids reviewNativeIdentities) error {
	next := len(a.Reviews)
	if a.ElapsedMS <= 0 {
		// Unmeasured attempts spend the full reservation and cannot retry.
		return nil
	}
	mayRetry := a.Ordinal == 1 && a.Balance > 0 && !a.Findings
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
		if present || mayRetry && owner.Claims[operation] {
			return errors.New("review effects lack a completed cleanup phase")
		}
		if err := errors.Join(requireAbsent(dir, "review.json"), requireAbsent(dir, managedReviewCleanupFile)); err != nil {
			return err
		}
		return nil
	}
	if !present && a.ReviewerIdentities && !mayRetry {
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
	var reportCtx context.Context
	if !a.ReviewerIdentities && mayRetry {
		// Older measurements could lose a validated finding after cancellation.
		// Check for findings when a report can be validated. Identity replay
		// itself only requires the exact authenticated capture.
		reportCtx = ctx
	}
	authenticated := false
	summary, err := s.verifiedReview(ctx, req, owner, ids, func(identity terminalReviewerIdentity) error {
		if err := verifyTerminalReviewerIdentity(dir, identity, a.ReviewerIdentities); err != nil {
			return err
		}
		authenticated = true
		return nil
	}, reportCtx)
	if !authenticated {
		return errors.Join(err, errors.New("unverified terminal reviewer identity"))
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
		seconds := int64(time.Until(deadline) / time.Second)
		req, err := s.reviewRequest(ctx, root, *a, e.owner, pass, seconds)
		if err != nil {
			return err
		}
		captureErr := captureTerminalReview(ctx, e, req)
		var owner composeOwner
		if err := readReviewRetentionOwner(e.dir, &owner); err != nil {
			return errors.Join(captureErr, err)
		}
		if !owner.Claims[reviewOperation(pass)+"-complete"] {
			return errors.Join(captureErr, errors.New("review lacks a completed cleanup phase"))
		}
		if err := syncDirectory(e.dir); err != nil {
			return errors.Join(captureErr, err)
		}
		// Once the native capture is available, finish authentication even
		// if the verification deadline or caller has canceled report work.
		auth, stop := context.WithTimeout(context.WithoutCancel(ctx), operationTimeout)
		var reportCtx context.Context
		if captureErr == nil {
			reportCtx = ctx
		}
		summary, err := s.verifiedReview(auth, req, owner, ids, func(identity terminalReviewerIdentity) error {
			if err := saveTerminalReviewerIdentity(req.ArtifactDir, identity); err != nil {
				return err
			}
			if c.terminalReviewerCaptured != nil {
				c.terminalReviewerCaptured(req.ArtifactDir, cancel)
			}
			return nil
		}, reportCtx)
		stop()
		if summary.Report != nil && len(summary.Report.Findings) > 0 {
			a.Findings = true
		}
		if err := errors.Join(captureErr, err); err != nil {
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
