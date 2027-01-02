package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (g composeGuestRun) prepareComposeReview(ctx context.Context) error {
	req := g.req.Job
	if !validComposeReviewRequest(req) {
		return errors.New("invalid review assignment")
	}
	if t := req.Review.Terminal; t != nil {
		if g.state.Terminal == "" || g.state.Terminal != t.Intent || g.state.Identity == nil || g.state.Implementation != nil || g.state.Session != "" || g.state.Candidate != req.Review.Candidate || req.Checkout != composeWork+"/checkout" || req.Codex != composeDiscoveryVersion {
			return errors.New("review differs from the terminal verification seed")
		}
		parent, err := composeGitOutput(ctx, g.checkout(), "rev-list", "--parents", "-1", g.state.Candidate)
		if err != nil || parent != g.state.Candidate+" "+t.Parent+"\n" {
			return errors.New("terminal review has a different retained parent")
		}
	} else if (req.Attempt == 2) != (g.state.ValidationProof != "") || g.state.Implementation == nil || g.state.Identity == nil ||
		g.state.Candidate != req.Review.Candidate || g.state.Prepared.Checkout != req.Checkout ||
		g.state.Prepared.Codex != req.Codex || !sessionPattern.MatchString(g.state.Session) {
		return errors.New("review differs from the fenced managed writer collection")
	}
	if err := requireAbsent(filepath.Dir(g.authSource), filepath.Base(g.authSource)); err != nil {
		return errors.New("offline review preparation must have no login mount")
	}
	d := req.Review
	view := filepath.Join(g.dir, filepath.Base(composeReviewView))
	if err := g.verifyCandidate(ctx, d.Candidate); err != nil {
		return err
	}
	root, err := os.OpenRoot(g.in)
	if err != nil {
		return err
	}
	defer root.Close()
	for name, digest := range map[string]string{"approved.bundle": d.ApprovedBundle.SHA256, "candidate.bundle": d.CandidateBundle.SHA256} {
		got, err := implementationFile(ctx, root, name)
		if err != nil || got.SHA256 != digest {
			return errors.New("review bundle differs from the verified transfer identity")
		}
	}
	ref, format := "refs/heads/"+req.Branch, composeObjectFormat(req.Commit)
	if err := checkBundleHeader(root, "candidate.bundle", format, req.executionStart(), d.Candidate, ref); err != nil {
		return err
	}
	if err := os.Mkdir(view, 0755); err != nil {
		return err
	}
	schema := filepath.Join(g.in, "schema.json")
	if err := checkComposeReviewSchema(schema, d.SchemaSHA256); err != nil {
		return err
	}
	if err := os.Chmod(schema, 0444); err != nil {
		return err
	}
	if err := os.Rename(schema, filepath.Join(view, "schema.json")); err != nil {
		return err
	}
	observer := g
	observer.dir = view
	if err := observer.importBundle(ctx, req.jobBinding, nil); err != nil {
		return err
	}
	bundle := filepath.Join(g.in, "candidate.bundle")
	checkout := observer.checkout()
	if err := composeGitRun(ctx, checkout, io.Discard, "bundle", "verify", bundle); err != nil {
		return err
	}
	got, err := composeGitOutput(ctx, checkout, "bundle", "unbundle", bundle)
	if err != nil || got != d.Candidate+" "+ref+"\n" {
		return errors.New("review candidate bundle did not import the exact expected revision")
	}
	if err := composeGitRun(ctx, checkout, io.Discard, "fsck", "--strict", "--full", "--no-reflogs", "--no-dangling", req.Commit, d.Candidate); err != nil {
		return err
	}
	if err := checkoutComposeRevision(ctx, checkout, ref, d.Candidate); err != nil {
		return err
	}
	observer.state.Identity = g.state.Identity
	if err := observer.verifyCandidate(ctx, d.Candidate); err != nil {
		return err
	}
	if !strings.HasPrefix(observer.state.SpecEntry, d.SpecMode+" ") {
		return errors.New("review spec mode differs from the sealed spec")
	}
	if err := g.chown(checkout, composeNativeUID); err != nil {
		return err
	}
	if err := g.stageComposeReviewChecks(ctx, view); err != nil {
		return err
	}
	authority := implementationContext{jobContext: jobContext{Checkout: digestBytes([]byte(g.req.Owner + "/checkout")), Workdir: req.Checkout}}
	if d.Terminal == nil {
		authority = g.state.Implementation.Context
	}
	return saveJSON(g.out, "review-prepared.json", composePreparedReview{
		SpecEntry: observer.state.SpecEntry, GitConfig: observer.state.GitConfig,
		Authority: composeReviewGit(req, authority.Checkout, authority.Workdir),
	})
}

func (g composeGuestRun) stageComposeReviewChecks(ctx context.Context, view string) error {
	checks := filepath.Join(view, "checks")
	if err := os.Mkdir(checks, 0755); err != nil {
		return err
	}
	move := func(name string) error {
		return os.Rename(filepath.Join(g.in, name), filepath.Join(checks, name))
	}
	if err := move(reviewManifestFile); err != nil {
		return err
	}
	d := g.req.Job.Review
	var manifest reviewManifest
	if err := readJSON(checks, reviewManifestFile, &manifest); err != nil || len(manifest.Checks) != g.req.Position {
		return errors.New("transferred review stream inventory differs from the sealed manifest")
	}
	if err := visitReviewStreams(manifest, func(name string, _ implementationStream) error { return move(name) }); err != nil {
		return err
	}
	entries, err := os.ReadDir(g.in)
	if err != nil || len(entries) != 3 {
		return errors.New("unexpected extra review preparation input")
	}
	if _, err := readComposeReviewManifest(ctx, checks, *d); err != nil {
		return err
	}
	return g.chown(checks, composeNativeUID)
}

func composeReviewGit(req jobRequest, checkout, dir string) reviewGit {
	return reviewGit{
		Checkout: checkout, Workdir: dir, Ref: "refs/heads/" + req.Branch, Candidate: req.Review.Candidate,
		Commit: req.Commit, Parent: req.Parent, SpecSHA256: req.SpecSHA256, SpecMode: req.Review.SpecMode,
		VerifiedHistory: true, CleanIndex: true, CleanWorktree: true, SelfContainedGit: true,
	}
}

func (g composeGuestRun) reviewView(ctx context.Context, view, id string) (reviewObservation, error) {
	req := g.req.Job
	prepared := g.req.Review
	if prepared == nil || prepared.Authority != composeReviewGit(req,
		digestBytes([]byte(g.req.Owner+"/checkout")), req.Checkout) ||
		!proposalDigest.MatchString(prepared.GitConfig) || !strings.HasPrefix(prepared.SpecEntry, req.Review.SpecMode+" ") {
		return reviewObservation{}, errors.New("review view lacks the exact prepared Git binding")
	}
	observer := g
	observer.dir, observer.state.GitConfig, observer.state.SpecEntry = view, prepared.GitConfig, prepared.SpecEntry
	if err := observer.verifyCheckout(ctx, observer.checkout(), req.Review.Candidate, true); err != nil {
		return reviewObservation{}, err
	}
	if req.ReviewBaseline != "" {
		if _, err := composeGitOutput(ctx, observer.checkout(), "merge-base", "--is-ancestor", req.ReviewBaseline, req.Review.Candidate); err != nil {
			return reviewObservation{}, errors.New("cumulative review baseline is absent from the reviewed history")
		}
	}
	if _, err := readComposeReviewManifest(ctx, filepath.Join(view, "checks"), *req.Review); err != nil {
		return reviewObservation{}, err
	}
	if err := checkComposeReviewSchema(filepath.Join(view, "schema.json"), req.Review.SchemaSHA256); err != nil {
		return reviewObservation{}, err
	}
	return reviewObservation{
		Boundary: g.req.Owner, Authority: prepared.Authority, View: composeReviewGit(req, id, composeReviewView),
		WriterFenced: true, Quiescent: true, ReadOnlyTree: true, ReadOnlyGit: true, ReadOnlyChecks: true,
		ManifestSHA256: req.Review.ManifestSHA256, Baseline: req.reviewBaseline(),
	}, nil
}

func (g composeGuestRun) runComposeReview(control context.Context) (err error) {
	req := g.req.Job
	if !validComposeReviewRequest(req) || validateComposeBinding(req.jobBinding) != nil || g.req.Version != jobAgreement ||
		g.req.BudgetMS != req.Seconds*1000 {
		return errors.New("invalid isolated managed review assignment")
	}
	instructions, err := composeReviewInstructions(req.Review)
	if err != nil {
		return err
	}
	// Starting above the checkout keeps Codex project discovery out of candidate-controlled paths.
	dir := g.nativeDir + "-" + rand.Text()
	files, err := composeReviewNativeFiles(dir, filepath.Join(g.reviewViewDir, "checkout"), instructions)
	if err != nil {
		return err
	}
	p := composeDiscovery{dir: dir, checkout: g.reviewViewDir, home: filepath.Join(dir, "codex"),
		codex: g.codex, files: files, nativeUID: composeNativeUID}
	if err := g.stageNative(p); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, removeComposeNative(p.dir)) }()
	probe := g.action == composeReviewProbe
	if probe {
		if err := requireAbsent(filepath.Dir(g.authSource), filepath.Base(g.authSource)); err != nil {
			return err
		}
	}
	if err := g.preflight(control, p); err != nil {
		return err
	}
	if err := g.reviewMount(control, p, req); err != nil {
		return err
	}
	if err := g.reap(); err != nil {
		return err
	}
	pre, err := g.reviewView(control, p.checkout, rand.Text())
	if err != nil {
		return err
	}
	if probe {
		return saveJSON(g.out, "review-probe.json", pre)
	}
	return g.launchComposeReview(p, pre, instructions)
}

func (g composeGuestRun) launchComposeReview(p composeDiscovery, pre reviewObservation, instructions string) error {
	req := g.req.Job
	schema := filepath.Join(p.checkout, "schema.json")
	result := filepath.Join(p.dir, "tmp", "native-result.json")
	if _, err := copyComposeAuth(g.authSource, p.home, g.chown, g.authOwner); err != nil {
		return g.refuseGuestComposeReview("authentication", "approved isolated login is unavailable or unsafe")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(g.req.BudgetMS)*time.Millisecond)
	cmd := p.command(ctx, p.codex, composeReviewArgs(schema, result)...)
	cmd.Stdin = strings.NewReader(req.Prompt)
	run, runErr := g.process(ctx, cmd, g.out, "stdout", "stderr")
	cancel()
	postCtx, cancelPost := context.WithTimeout(context.Background(), operationTimeout)
	defer cancelPost()
	auth := removeComposeNative(filepath.Join(p.home, composeNativeAuthName))
	terminal := req.Review.Terminal != nil
	var reportDigest string
	var reportSaveErr error
	if terminal && run.Status != "launch" {
		// Keep bounded output while the native directory still exists.
		// Postflight and the native events determine whether it can qualify.
		reportDigest, reportSaveErr = g.admitTerminalReviewReport(result)
	}
	if !terminal {
		var preserved error
		if _, err := os.Lstat(result); err == nil {
			preserved = g.admitLastMessage(result)
		} else if !errors.Is(err, os.ErrNotExist) {
			preserved = err
		}
		if preserved != nil {
			return errors.Join(runErr, auth, preserved)
		}
	}
	if runErr != nil || auth != nil {
		return errors.Join(runErr, auth, reportSaveErr)
	}
	if run.Status == "launch" {
		return g.refuseGuestComposeReview("process_start", "native reviewer could not start")
	}
	post, err := g.reviewView(postCtx, p.checkout, pre.View.Checkout)
	if err != nil || post != pre {
		return errors.Join(err, errors.New("managed review view changed after native exit"), reportSaveErr)
	}
	if err := p.checkFiles(postCtx); err != nil {
		if reportSaveErr != nil {
			return errors.Join(err, reportSaveErr)
		}
		return err
	}
	receipt := reviewReceipt{jobBinding: req.jobBinding, reviewIdentity: req.Review.reviewIdentity, Protocol: req.Review.Protocol,
		Direct: &composeDirectReviewEvidence{digestBytes([]byte(instructions)), 1}, AuthRemoved: true,
		Attempt: req.Attempt, Mode: req.Mode, Codex: req.Codex, NativeStatus: run.Status, ElapsedMS: &run.Elapsed,
		Pre: pre, Post: post, Context: jobContext{g.req.Owner, pre.View.Checkout, p.home, composeReviewView, composeReviewPolicy},
		ApprovalPolicy: "never", FreshHome: true, IsolatedInputs: true, Route: composeDirectReviewRoute}
	receipt.NativeExit, _ = json.Marshal(run.Exit)
	if run.code() == nil {
		receipt.Root, err = readNativeEvents(g.out, true)
		if err != nil {
			if reportSaveErr != nil {
				return errors.Join(err, reportSaveErr)
			}
			return err
		}
		if terminal {
			receipt.ReportSHA256 = reportDigest
		} else {
			report, err := readJobBytes(g.out, "result.json")
			if err != nil {
				return err
			}
			receipt.ReportSHA256 = digestBytes(report)
		}
	}
	return errors.Join(reportSaveErr, saveJSON(g.out, "native-status.json", run), saveJSON(g.out, "review.json", receipt))
}

const terminalUnsavedReviewReport = "unsaved-review-report.json"

var errComposeReviewReportSave = errors.New("guest could not save the captured native review report")

// A disqualified output has no digest. Once bounded bytes have been read,
// a staging error leaves their digest and a separate custody failure marker.
func (g composeGuestRun) admitTerminalReviewReport(path string) (string, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", errors.Join(errComposeReviewReportSave, err)
	}
	if !info.Mode().IsRegular() || info.Size() > smallFileLimit {
		return "", nil
	}
	read := g.readTerminalReport
	if read == nil {
		read = readJobBytes
	}
	report, err := read(filepath.Dir(path), filepath.Base(path))
	if err != nil {
		return "", errors.Join(errComposeReviewReportSave, err)
	}
	digest := digestBytes(report)
	saveFailure := func(err error) (string, error) {
		// Preserve the read bytes if the diagnostic output can still be written.
		retained := writeSyncedFile(filepath.Join(g.out, terminalUnsavedReviewReport), report)
		return digest, errors.Join(errComposeReviewReportSave, err, retained)
	}
	staged, err := os.CreateTemp(filepath.Dir(g.out), ".review-report-")
	if err != nil {
		return saveFailure(err)
	}
	defer os.Remove(staged.Name())
	_, err = staged.Write(report)
	if err := errors.Join(err, staged.Close()); err != nil {
		return saveFailure(err)
	}
	rename := g.renameTerminalReport
	if rename == nil {
		rename = os.Rename
	}
	if err := rename(staged.Name(), filepath.Join(g.out, "result.json")); err != nil {
		return saveFailure(err)
	}
	return digest, nil
}

func composeReviewArgs(schema, result string) []string {
	return []string{"exec", "--strict-config", "--skip-git-repo-check", "--ignore-rules", "--ephemeral",
		"--json", "--output-schema", schema, "--output-last-message", result, "-"}
}

func (g composeGuestRun) refuseGuestComposeReview(kind, reason string) error {
	for _, name := range []string{"stdout", "stderr"} {
		if err := os.WriteFile(filepath.Join(g.out, name), nil, 0600); err != nil {
			return err
		}
	}
	return errors.Join(saveComposeReviewRefusal(g.out, g.req.Job, kind, reason),
		saveJSON(g.out, "native-status.json", composeNativeStatus{Status: "launch"}))
}

func verifyComposeReviewMount(ctx context.Context, p composeDiscovery, req jobRequest) error {
	helper, err := stageComposeReadOnlyHelper(ctx, p.dir, composeGuestBinary)
	if err != nil {
		return err
	}
	cmd := p.command(ctx, helper, composeRunner, "review-view-check",
		req.Review.Candidate, req.Review.CollectionSHA256, req.Review.ManifestSHA256)
	if err := errors.Join(cmd.Run(), removeComposeNative(helper)); err != nil {
		return errors.Join(errComposeReadOnlyMount, err)
	}
	return nil
}

func composeReviewViewCheck(candidate, collection, manifest string) error {
	cwd, err := os.Getwd()
	if err != nil || cwd != composeReviewView || !revisionPattern.MatchString(candidate) ||
		os.Getuid() != composeNativeUID || os.Geteuid() != composeNativeUID ||
		os.Getgid() != composeNativeUID || os.Getegid() != composeNativeUID {
		return errComposeReadOnlyMount
	}
	for _, name := range []string{"checkout", ".runner"} {
		if err := requireAbsent(composeWork, name); err != nil {
			return errors.New("review exposes writer or supervisor storage")
		}
	}
	file, err := os.Open(composeGuestAuth)
	if err == nil {
		_ = file.Close()
		return errors.New("review UID can read the mounted login source")
	}
	if !errors.Is(err, os.ErrPermission) && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	checkout, checks := filepath.Join(cwd, "checkout"), filepath.Join(cwd, "checks")
	head, err := composeGitOutput(ctx, checkout, "rev-parse", "--verify", "HEAD")
	if err != nil || head != candidate+"\n" {
		return errComposeReadOnlyMount
	}
	if err := verifyComposeTree(ctx, checkout, candidate); err != nil {
		return err
	}
	if _, err := readComposeReviewManifest(ctx, checks, reviewDispatch{reviewIdentity: reviewIdentity{
		Candidate: candidate, CollectionSHA256: collection, ManifestSHA256: manifest,
	}}); err != nil {
		return err
	}
	for _, dir := range []string{checkout, filepath.Join(checkout, ".git", "refs", "heads"), checks} {
		if err := requireComposeMountReadOnly(dir); err != nil {
			return err
		}
	}
	scratch, err := os.CreateTemp(os.Getenv("TMPDIR"), "mount-probe-")
	if err != nil {
		return err
	}
	return errors.Join(scratch.Close(), os.Remove(scratch.Name()))
}
