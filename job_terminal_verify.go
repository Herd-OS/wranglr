package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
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

const terminalReviewCoverageError = "focused review is incomplete or rejected"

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

func (s terminalSource) verifiedReview(ctx context.Context, req jobRequest, owner composeOwner, ids reviewNativeIdentities) (reviewSummary, error) {
	var saved jobRequest
	var status jobProcessStatus
	dir := req.ArtifactDir
	invocation, err := readJobBytes(dir, "invocation.json")
	if err != nil {
		return reviewSummary{}, err
	}
	if err := errors.Join(decodeJobJSONWithKeys(invocation, &saved, true), readImplementationJSON(dir, "exit.json", &status), syncImplementationInventory(dir, "turn", req, true)); err != nil {
		return reviewSummary{}, err
	}
	if !reflect.DeepEqual(saved, req) || !status.successful() {
		return reviewSummary{}, errors.New("review invocation mismatch")
	}
	authority := jobContext{Boundary: owner.Name, Checkout: digestBytes([]byte(owner.Name + "/checkout")), Workdir: req.Checkout}
	binding := terminalReviewBinding{owner, invocation}
	run, err := s.record.readBoundReview(ctx, dir, s.store, req, status, ids, authority, &binding)
	if err != nil {
		return reviewSummary{}, err
	}
	return run.Summary, nil
}

func (s terminalSource) replayReview(ctx context.Context, root string, a terminalAttempt, owner composeOwner, ids reviewNativeIdentities, pass terminalPass, coverage string) (reviewSummary, error) {
	req, err := s.reviewRequest(ctx, root, a, owner, pass.Pass, pass.Seconds)
	if err != nil {
		return reviewSummary{}, err
	}
	summary, err := s.verifiedReview(ctx, req, owner, ids)
	if err != nil {
		return reviewSummary{}, err
	}
	if summary.State != coverage || summary.Report == nil || summary.EvidenceSHA256 != pass.EvidenceSHA256 || summary.rawSHA256 != pass.ReportSHA256 {
		return reviewSummary{}, errors.New("review coverage or digest changed")
	}
	return summary, nil
}

func (s terminalSource) replayIncompleteReview(ctx context.Context, root string, a terminalAttempt, owner composeOwner, ids reviewNativeIdentities) error {
	next := len(a.Reviews)
	if p := a.IncompleteReview; p != nil {
		if a.ElapsedMS <= 0 || next >= len(reviewPasses) || p.Pass != reviewPasses[next] {
			return errors.New("unexpected incomplete review")
		}
		_, err := s.replayReview(ctx, root, a, owner, ids, *p, "incomplete")
		return err
	}

	// Earlier measurements only recorded the completed prefix. The sealed
	// failure and capture still let us reverify the next review in full.
	if a.ElapsedMS <= 0 || next >= len(reviewPasses) {
		return nil
	}
	evidence := a.evidence(root)
	var failure string
	if err := readImplementationJSON(evidence, "failure.json", &failure); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if failure != terminalReviewCoverageError {
		return nil
	}
	pass := reviewPasses[next]
	var saved jobRequest
	if err := readImplementationJSON(filepath.Join(evidence, reviewOperation(pass)), "invocation.json", &saved); err != nil {
		return err
	}
	req, err := s.reviewRequest(ctx, root, a, owner, pass, saved.Seconds)
	if err != nil {
		return err
	}
	summary, err := s.verifiedReview(ctx, req, owner, ids)
	if err == nil && summary.State != "incomplete" && summary.State != "rejected" {
		return errors.New("review coverage conflicts with the recorded failure")
	}
	return err
}

func (s terminalSource) verifyCandidate(ctx context.Context, root string, a *terminalAttempt, e *composeEngine, ids reviewNativeIdentities) error {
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
		if err := captureTerminalReview(ctx, e, req); err != nil {
			return err
		}
		summary, err := s.verifiedReview(ctx, req, e.owner, ids)
		if err != nil {
			return err
		}
		if summary.Report != nil && len(summary.Report.Findings) > 0 {
			a.Findings = true
		}
		verified := terminalPass{pass, summary.EvidenceSHA256, summary.rawSHA256, seconds}
		if summary.State == "incomplete" && summary.Report != nil {
			a.IncompleteReview = &verified
		}
		if summary.State != "complete" || summary.Report == nil {
			return errors.New(terminalReviewCoverageError)
		}
		a.Reviews = append(a.Reviews, verified)
	}
	return ctx.Err()
}
