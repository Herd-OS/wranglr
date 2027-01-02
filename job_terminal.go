package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"time"
)

const (
	terminalRunning  = "terminal_candidate_cleanup_unverified"
	terminalFailed   = "terminal_candidate_failed"
	terminalPending  = "terminal_candidate_triage_required"
	terminalBlocked  = "terminal_candidate_blocked"
	terminalPromote  = "promotion_pending"
	terminalAccepted = "terminal_candidate_accepted"
	terminalState    = "verification.json"
)

type terminalInput struct {
	Ordinal    int              `json:"ordinal"`
	Invocation string           `json:"invocation"`
	Bundle     string           `json:"bundle"`
	Decision   terminalDecision `json:"decision"`
	Runner     string           `json:"runner_sha256"`
	Reserved   int64            `json:"reserved"`
}
type terminalAttempt struct {
	terminalInput
	Evidence    string          `json:"evidence_sha256"`
	EvidenceDir string          `json:"evidence_directory"`
	State       string          `json:"state"`
	Checks      string          `json:"checks"`
	Manifest    string          `json:"manifest"`
	Cleanup     string          `json:"cleanup"`
	Reviews     []terminalPass  `json:"reviews"`
	Findings    bool            `json:"findings"`
	Triage      *terminalTriage `json:"triage"`
	ElapsedMS   int64           `json:"elapsed_ms"`
	Charge      int64           `json:"charge"`
	Balance     int64           `json:"balance"`
}
type terminalRecord struct {
	Origin   terminalOrigin    `json:"origin"`
	Attempts []terminalAttempt `json:"attempts"`
}
type terminalTriage struct {
	JobID      string              `json:"job_id"`
	Handoff    string              `json:"handoff_sha256"`
	Attempt    int                 `json:"attempt"`
	Invocation string              `json:"invocation"`
	Candidate  string              `json:"candidate"`
	Reviews    map[string]string   `json:"reviews"`
	Groups     []roundFindingGroup `json:"groups"`
}
type terminalResult struct {
	Outcome    string `json:"outcome"`
	JobID      string `json:"job_id"`
	Retained   string `json:"retained_candidate,omitempty"`
	Candidate  string `json:"candidate,omitempty"`
	Attempt    int    `json:"attempt,omitempty"`
	Invocation string `json:"invocation,omitempty"`
	Receipt    string `json:"receipt,omitempty"`
	Evidence   string `json:"evidence,omitempty"`
	Reason     string `json:"reason,omitempty"`
	Next       string `json:"next_action,omitempty"`
}
type terminalOptions struct {
	id, bundle, decision, triage string
	retry                        bool
}

func (c cli) acceptTerminal(args []string) int {
	var opt terminalOptions
	switch {
	case len(args) == 3 && args[1] == "--triage" && args[2] != "":
		opt.triage = args[2]
	case (len(args) == 5 || len(args) == 6 && args[5] == "--retry") && args[1] == "--correction-bundle" && args[3] == "--decision" && args[2] != "" && args[4] != "":
		opt.bundle, opt.decision, opt.retry = args[2], args[4], len(args) == 6
	default:
		fmt.Fprint(c.err, jobUsage)
		return 2
	}
	opt.id = args[0]
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	result, err := c.terminalJob(ctx, opt)
	if err != nil {
		result = terminalResult{JobID: opt.id, Outcome: "terminal_candidate_refused", Reason: err.Error(), Next: "Inspect the original job and private verification evidence before resubmitting exact inputs."}
	}
	if err := json.NewEncoder(c.out).Encode(result); err != nil {
		return c.report(err)
	}
	if result.Outcome != terminalAccepted {
		return 1
	}
	return 0
}

func terminalPrivate(path string, v any) error {
	info, err := os.Lstat(path)
	if err != nil || info.Mode() != 0600 {
		return errors.New("expected a private regular mode 0600 decision")
	}
	raw, err := readBoundedJobFile(filepath.Dir(path), filepath.Base(path), true)
	if err != nil {
		return err
	}
	return decodeExactTriage(raw, v)
}

func (d terminalDecision) eligible(first *terminalAttempt) error {
	if first == nil {
		if d.Decision != "verify_terminal_correction" || d.Blocked != 0 || d.BlockedDigest != "" || d.Groups != nil {
			return errors.New("expected the initial correction decision")
		}
		return nil
	}
	if first.State != terminalBlocked || first.Triage == nil || d.Decision != "verify_terminal_replacement" || d.Blocked != 1 || d.BlockedDigest != continuationDigest(first) || d.Candidate == first.Decision.Candidate || d.Patch == first.Decision.Patch {
		return errors.New("replacement must bind a distinct sibling to the terminal blocker")
	}
	var groups []string
	for _, g := range first.Triage.Groups {
		if g.blocks() {
			groups = append(groups, continuationDigest(g))
		}
	}
	if !sameTerminalSet(groups, d.Groups) {
		return errors.New("replacement must cover all verified blocker groups")
	}
	return nil
}

func (t terminalTriage) disposition(s terminalSource, a terminalAttempt, reviews []reviewSummary) (string, error) {
	if !a.Findings || t.JobID != s.Job.JobID || t.Handoff != s.Handoff || t.Attempt != a.Ordinal || t.Invocation != a.Invocation || t.Candidate != a.Decision.Candidate || len(t.Reviews) != len(reviewPasses) || len(reviews) != len(reviewPasses) {
		return "", errors.New("triage does not bind the complete review attempt")
	}
	for _, r := range reviews {
		if t.Reviews[r.Pass] != r.EvidenceSHA256 {
			return "", errors.New("triage report changed")
		}
	}
	if err := errors.Join(verifyInitialRoundTriage(t.Groups), verifyRoundGroups(jobOutcome{Reviews: reviews}, t.Groups, s.spec)); err != nil {
		return "", err
	}
	state := terminalPromote
	for _, g := range t.Groups {
		if g.Triage == nil || g.Disposition != "blocker" && g.Disposition != "dismissed" && g.Disposition != "deferred" {
			return "", errors.New("unresolved finding disposition")
		}
		if g.blocks() {
			state = terminalBlocked
		}
	}
	return state, nil
}

func (r terminalRecord) save(root string) error {
	return replaceJSON(root, terminalState, ".verification-", r, true)
}
func (r terminalRecord) last() *terminalAttempt { return &r.Attempts[len(r.Attempts)-1] }

func (c cli) terminalJob(ctx context.Context, opt terminalOptions) (out terminalResult, err error) {
	dir, unlock, err := lockJob(opt.id)
	if err != nil {
		return out, err
	}
	defer unlock()
	ctx, err = pinDeliveryGit(ctx)
	if err != nil {
		return out, err
	}
	scratch, err := os.MkdirTemp(dir, ".terminal-")
	if err != nil {
		return out, err
	}
	defer os.RemoveAll(scratch)
	s, err := terminalOriginAt(ctx, dir, opt.id, scratch)
	if err != nil {
		return out, err
	}
	root := filepath.Join(dir, "terminal-acceptance")
	record := terminalRecord{Origin: s.terminalOrigin}
	if _, err := os.Lstat(root); err == nil {
		if _, err := jobEvidenceDirectory(dir, filepath.Base(root)); err != nil {
			return out, err
		}
		record = terminalRecord{}
		if err := readImplementationJSON(root, terminalState, &record); err != nil {
			return out, err
		}
		if record.Origin != s.terminalOrigin || len(record.Attempts) < 1 || len(record.Attempts) > 2 {
			return out, errors.New("changed origin or verification ledger")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return out, err
	}
	entries, err := os.ReadDir(root)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return out, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if name == terminalState || name == "accepted" || strings.HasPrefix(name, ".promotion-") {
			continue
		}
		matched := false
		for _, attempt := range record.Attempts {
			if name == attempt.Invocation && entry.IsDir() {
				matched = true
			}
		}
		if !matched {
			return out, errors.New("unresolved verification record or orphaned invocation")
		}
	}
	var d terminalDecision
	var hash string
	if opt.triage == "" {
		if err := terminalPrivate(opt.decision, &d); err != nil {
			return out, err
		}
		hash, err = terminalFile(ctx, opt.bundle)
		if err != nil {
			return out, err
		}
	}
	selected, reviews, err := record.replay(ctx, s, root, scratch)
	if errors.Is(err, errTerminalRemoval) {
		return record.result(root), nil
	}
	if err != nil {
		return out, err
	}
	var last *terminalAttempt
	balance := s.Allowance
	if len(record.Attempts) > 0 {
		last = record.last()
		balance = last.Balance
	}
	if last == nil || last.State != terminalPromote {
		if err := requireAbsent(root, "accepted"); err != nil && !errors.Is(err, os.ErrNotExist) {
			return out, err
		}
	}
	switch {
	case opt.triage != "":
		var triage terminalTriage
		if err := terminalPrivate(opt.triage, &triage); err != nil {
			return out, err
		}
		if last == nil {
			return out, errors.New("no pending attempt")
		}
		if last.Triage != nil {
			if !reflect.DeepEqual(*last.Triage, triage) {
				return out, errors.New("conflicting recorded triage")
			}
		} else {
			if last.State != terminalPending {
				return out, errors.New("no pending review findings")
			}
			state, err := triage.disposition(selected, *last, reviews)
			if err != nil {
				return out, err
			}
			last.Triage, last.State = &triage, state
			if err := record.save(root); err != nil {
				return out, err
			}
		}
	case last != nil && reflect.DeepEqual(d, last.Decision) && hash == last.Bundle && (!opt.retry || last.Ordinal == 2 && record.Attempts[0].State == terminalFailed):
	// An exact repeat is read-only except for an interrupted promotion.
	default:
		if len(record.Attempts) >= 2 || balance <= 0 {
			return out, errors.New("terminal verification allowance exhausted")
		}
		if opt.retry {
			if last == nil || last.State != terminalFailed || last.Findings || !reflect.DeepEqual(d, last.Decision) || hash != last.Bundle {
				return out, errors.New("retry requires an identical settled non-finding failure")
			}
		} else if err := d.eligible(last); err != nil {
			return out, err
		}
		got, err := s.correction(ctx, opt.bundle, d)
		if err != nil {
			return out, err
		}
		if got != hash {
			return out, errors.New("bundle changed during admission")
		}
		book, err := s.currentKit()
		if err != nil {
			return out, err
		}
		if err := checkComposeAuthWithOwner(s.settings.AuthFile, s.plan.Source, c.setupAuthOwner); err != nil {
			return out, err
		}
		if err := ctx.Err(); err != nil {
			return out, err
		}
		if last == nil {
			if err := os.Mkdir(root, 0700); err != nil {
				return out, err
			}
		}
		var runner string
		for _, f := range book.Files {
			if f.Path == composeEntry {
				runner = f.SHA256
			}
		}
		if !proposalDigest.MatchString(runner) {
			return out, errors.New("current launcher is unbound")
		}
		a := terminalAttempt{terminalInput: terminalInput{len(record.Attempts) + 1, rand.Text(), hash, d, runner, balance}, State: terminalRunning}
		a.EvidenceDir = a.evidence(root)
		if err := os.MkdirAll(a.evidence(root), 0700); err != nil {
			return out, err
		}
		if err := snapshotDeliveryBundle(ctx, s.scratch, filepath.Join(a.evidence(root), "correction.bundle"), hash); err != nil {
			return out, err
		}
		if err := syncEvidence(filepath.Join(root, a.Invocation)); err != nil {
			return out, err
		}
		record.Attempts = append(record.Attempts, a)
		if err := errors.Join(record.save(root), syncDirectory(dir)); err != nil {
			return out, err
		}
		last = record.last()
		if err := s.execute(ctx, root, last, c.setupAuthOwner); err != nil {
			return record.result(root), nil
		}
		if err := record.save(root); err != nil {
			return out, err
		}
		if last.State == terminalPending {
			if _, _, err := record.replay(ctx, s, root, scratch); err != nil {
				return out, err
			}
		}
	}
	if last.State == terminalPromote {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		var saved terminalRecord
		if err := readImplementationJSON(root, terminalState, &saved); err != nil || !reflect.DeepEqual(saved, record) {
			return out, errors.New("verification record changed before promotion")
		}
		selected, _, err = record.replay(ctx, s, root, scratch)
		if err != nil {
			return out, err
		}
		if err := record.promote(ctx, root, selected); err != nil {
			return out, err
		}
	}
	return record.result(root), nil
}

func (r terminalRecord) result(root string) terminalResult {
	a := r.last()
	out := terminalResult{JobID: r.Origin.Job.JobID, Retained: r.Origin.Retained, Candidate: a.Decision.Candidate, Attempt: a.Ordinal, Invocation: a.Invocation, Outcome: a.State, Evidence: filepath.Join(root, terminalState)}
	switch a.State {
	case terminalPromote:
		out.Outcome = terminalAccepted
		out.Receipt = filepath.Join(root, "accepted", "receipt.json")
	case terminalPending:
		out.Next = "Inspect private reports and submit exact --triage."
	case terminalBlocked:
		out.Next = "Inspect the verified blocker groups before considering a sibling replacement."
	case terminalRunning:
		out.Reason = "Disposable removal or settlement is unconfirmed."
		out.Next = "Reconcile the same invocation before proceeding."
	case terminalFailed:
		out.Reason = "Fresh verification failed or was interrupted."
		out.Next = "Inspect private evidence and retry only if eligible."
	}
	return out
}

func (s terminalSource) execute(ctx context.Context, root string, a *terminalAttempt, auth composeAuthOwner) error {
	start := time.Now()
	run, cancel := context.WithTimeout(ctx, time.Duration(a.Reserved)*time.Second)
	defer cancel()
	e, release, err := lockComposeOwner(a.evidence(root), s.Job.JobID, s.settings, true)
	if err != nil {
		return err
	}
	defer release()
	e.authOwner = auth
	if err = e.bindDaemon(run); err != nil || e.owner.Daemon != s.daemon {
		return errors.New("Docker daemon changed")
	}
	if err = e.claim(a.intent(s)); err != nil {
		return err
	}
	verifyErr := s.verifyCandidate(run, root, a, &e)
	if verifyErr != nil {
		if err := replaceJSON(a.evidence(root), "failure.json", ".failure-", verifyErr.Error(), true); err != nil {
			verifyErr = errors.Join(verifyErr, err)
		}
	}
	elapsed := time.Since(start)
	clean, stop := context.WithTimeout(context.Background(), operationTimeout)
	defer stop()
	if err = e.stopBoundary(clean, false, false); err != nil || !removedTerminalOwner(e.owner) {
		return errors.New("removal unverified")
	}
	measured := terminalMeasurement{a.intent(s), int64((elapsed + time.Millisecond - 1) / time.Millisecond), a.Findings, verifyErr == nil, a.Checks, a.Manifest, a.Reviews}
	if err := replaceJSON(a.evidence(root), "measurement.json", ".measured-", measured, true); err != nil {
		return err
	}
	if err := syncEvidence(a.evidence(root)); err != nil {
		return err
	}
	a.Evidence, err = a.evidenceDigest(clean, root)
	if err != nil {
		return err
	}
	a.applyMeasurement(e.owner, measured)
	return nil
}

type terminalMeasurement struct {
	Intent       string         `json:"intent"`
	Milliseconds int64          `json:"milliseconds"`
	Findings     bool           `json:"findings"`
	Complete     bool           `json:"complete"`
	Checks       string         `json:"checks"`
	Manifest     string         `json:"manifest"`
	Reviews      []terminalPass `json:"reviews"`
}

func (a *terminalAttempt) applyMeasurement(owner composeOwner, m terminalMeasurement) {
	a.Findings, a.Checks, a.Manifest, a.Reviews = m.Findings, m.Checks, m.Manifest, m.Reviews
	a.State = terminalFailed
	if m.Complete && m.Milliseconds > 0 && m.Milliseconds <= a.Reserved*1000 {
		a.State = terminalPromote
		if m.Findings {
			a.State = terminalPending
		}
	}
	a.settle(owner, m.Milliseconds)
}

func (a *terminalAttempt) settle(owner composeOwner, elapsed int64) {
	a.Cleanup = continuationDigest(owner)
	a.ElapsedMS = elapsed
	a.Charge = a.Reserved
	if elapsed > 0 && elapsed <= a.Reserved*1000 {
		a.Charge = implementationCharge(elapsed, a.Reserved)
	}
	a.Balance = a.Reserved - a.Charge
}
func (s terminalSource) reconcile(root string, a *terminalAttempt) error {
	evidence := a.evidence(root)
	dir := filepath.Join(filepath.Dir(evidence), "compose-owner")
	if err := checkComposeArtifactDir(root, dir); err != nil {
		return err
	}
	if err := checkComposeOwnerReplacement(dir); err != nil {
		return err
	}
	e, close, err := lockComposeOwner(evidence, s.Job.JobID, s.settings, true)
	if err != nil {
		return err
	}
	defer close()
	if !e.owner.Claims[a.intent(s)] || e.owner.Daemon != s.daemon {
		return errors.New("unknown terminal boundary")
	}
	clean, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	if err := e.bindDaemon(clean); err != nil {
		return err
	}
	if err := e.stopBoundary(clean, false, false); err != nil || !removedTerminalOwner(e.owner) {
		return errors.New("unconfirmed removal")
	}
	a.Evidence, err = a.evidenceDigest(clean, root)
	if err != nil {
		return err
	}
	var measured terminalMeasurement
	if err := readImplementationJSON(evidence, "measurement.json", &measured); err != nil || measured.Intent != a.intent(s) || measured.Milliseconds <= 0 || measured.Milliseconds > a.Reserved*1000 {
		measured = terminalMeasurement{}
	}
	a.applyMeasurement(e.owner, measured)
	return nil
}

func (s terminalSource) replay(ctx context.Context, root string, a terminalAttempt, ids reviewNativeIdentities) ([]reviewSummary, error) {
	evidence := a.evidence(root)
	dir := filepath.Join(filepath.Dir(evidence), "compose-owner")
	var owner composeOwner
	if err := checkComposeArtifactDir(root, dir); err != nil {
		return nil, err
	}
	if err := errors.Join(checkComposeOwnerReplacement(dir), readReviewRetentionOwner(dir, &owner)); err != nil {
		return nil, err
	}
	if !removedTerminalOwner(owner) || owner.Daemon != s.daemon || owner.Name != composeOwnerName(evidence, owner.Nonce) || owner.Binding != s.Job.JobID || owner.Image != s.settings.Image || !owner.Claims[a.intent(s)] || owner.Claims["turn"] || owner.Claims["prepare"] {
		return nil, errors.New("terminal removal or invocation changed")
	}
	digest, err := a.evidenceDigest(ctx, root)
	if err != nil || digest != a.Evidence {
		return nil, errors.New("private verification evidence changed")
	}
	if a.ElapsedMS != 0 {
		var m terminalMeasurement
		if err := readImplementationJSON(evidence, "measurement.json", &m); err != nil || m.Intent != a.intent(s) || m.Milliseconds != a.ElapsedMS || m.Findings != a.Findings || m.Checks != a.Checks || m.Manifest != a.Manifest || !reflect.DeepEqual(m.Reviews, a.Reviews) || (m.Complete && m.Milliseconds <= a.Reserved*1000) != (a.State != terminalFailed) {
			return nil, errors.New("contradictory elapsed time or verdict")
		}
	}
	settled := a
	settled.settle(owner, a.ElapsedMS)
	if settled.Charge != a.Charge || settled.Balance != a.Balance || settled.Cleanup != a.Cleanup {
		return nil, errors.New("changed settlement")
	}
	if a.State == terminalFailed {
		if a.Triage != nil {
			return nil, errors.New("failed attempt contains triage")
		}
		// Even an incomplete sequence can have verified earlier reports. Their
		// native identities cannot be reused by a same-head retry.
		for i, pass := range a.Reviews {
			if i >= len(reviewPasses) || pass.Pass != reviewPasses[i] {
				return nil, errors.New("unexpected failed review sequence")
			}
			var receipt reviewReceipt
			if err := readImplementationJSON(filepath.Join(evidence, reviewOperation(pass.Pass)), "review.json", &receipt); err != nil {
				return nil, err
			}
			ids.roots[receipt.Root] = true
			ids.views[receipt.Context.Checkout] = true
			ids.homes[receipt.Context.Private] = true
		}
		return nil, nil
	}
	if a.ElapsedMS <= 0 || a.ElapsedMS > a.Reserved*1000 || len(a.Reviews) != len(reviewPasses) || !owner.Claims["terminal-checks"] || len(owner.Claims) != 2+2*len(reviewPasses) {
		return nil, errors.New("incomplete verification")
	}
	var summaries []reviewSummary

	findings := false
	for i, p := range a.Reviews {
		if p.Pass != reviewPasses[i] {
			return nil, errors.New("review sequence changed")
		}
		req, err := s.reviewRequest(ctx, root, a, owner, p.Pass, p.Seconds)
		if err != nil {
			return nil, err
		}
		summary, err := s.verifiedReview(ctx, req, owner, ids)
		if err != nil {
			return nil, err
		}
		if summary.EvidenceSHA256 != p.EvidenceSHA256 || summary.rawSHA256 != p.ReportSHA256 {
			return nil, errors.New("review digest changed")
		}
		findings = findings || len(summary.Report.Findings) > 0
		summaries = append(summaries, summary)
	}
	state := terminalPromote
	if findings {
		state = terminalPending
	}
	if a.Triage != nil {
		var err error
		state, err = a.Triage.disposition(s, a, summaries)
		if err != nil {
			return nil, err
		}
	}
	if a.State != state || a.Findings != findings {
		return nil, errors.New("attempt outcome conflicts with verified evidence")
	}
	return summaries, nil
}

func (r terminalRecord) promote(ctx context.Context, root string, s terminalSource) error {
	destination := filepath.Join(root, "accepted")
	if _, err := os.Lstat(destination); err == nil {
		if _, err := jobEvidenceDirectory(root, "accepted"); err != nil {
			return err
		}
		var saved terminalRecord
		if err := readImplementationJSON(destination, "receipt.json", &saved); err != nil || !reflect.DeepEqual(r, saved) {
			return errors.New("conflicting acceptance destination")
		}
		store, err := jobEvidenceDirectory(destination, "candidate.git")
		if err != nil {
			return err
		}
		for _, name := range []string{"objects/info/alternates", "objects/info/http-alternates", "shallow", "info/grafts"} {
			if err := requireAbsent(store, name); err != nil {
				return err
			}
		}
		ref, err := implementationGitOutput(ctx, store, "symbolic-ref", "--no-recurse", "HEAD")
		if err != nil || ref != s.plan.branchRef()+"\n" {
			return errors.New("installed topic changed")
		}
		refs, err := implementationGitOutput(ctx, store, "for-each-ref", "--format=%(objectname) %(refname) %(symref)")
		if err != nil || refs != r.last().Decision.Candidate+" "+s.plan.branchRef()+" \n" {
			return errors.New("installed head changed")
		}
		if _, err := implementationGitOutput(ctx, store, "fsck", "--full", "--strict"); err != nil {
			return err
		}
		return errors.Join(syncDirectory(root), ctx.Err())
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	stage, err := os.MkdirTemp(root, ".promotion-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := os.Rename(s.store, filepath.Join(stage, "candidate.git")); err != nil {
		return err
	}
	if err := replaceJSON(stage, "receipt.json", ".receipt-", r, true); err != nil {
		return err
	}
	if err := syncEvidence(stage); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := renameDeliveryStore(stage, destination); err != nil {
		return err
	}
	return errors.Join(syncDirectory(root), ctx.Err())
}

var errTerminalRemoval = errors.New("terminal removal remains unresolved")

// Replay in order. A replacement is never admitted or promoted from just the
// digest of a previous blocker, even when its own fresh reviews are clean.
func (record terminalRecord) replay(ctx context.Context, s terminalSource, root, scratch string) (terminalSource, []reviewSummary, error) {
	var err error
	dir := filepath.Dir(root)
	var reviews []reviewSummary
	var selected terminalSource
	var last *terminalAttempt
	balance := s.Allowance
	ids := s.record.reviewIdentities()
	for i := range record.Attempts {
		a := &record.Attempts[i]
		if !proposalDigest.MatchString(a.Runner) || a.Reserved != balance || balance <= 0 || a.Ordinal != i+1 || len(a.Invocation) != len(rand.Text()) || !filepath.IsLocal(a.Invocation) || filepath.Base(a.Invocation) != a.Invocation || strings.ContainsAny(a.Invocation, "./\\") {
			return selected, nil, errors.New("invalid verification reservation")
		}
		if i == 1 && a.Invocation == last.Invocation {
			return selected, nil, errors.New("invocation reused")
		}
		if last != nil && last.State == terminalFailed && !last.Findings {
			if a.Bundle != last.Bundle || !reflect.DeepEqual(a.Decision, last.Decision) {
				return selected, nil, errors.New("changed retry inputs")
			}
		} else if err := a.Decision.eligible(last); err != nil {
			return selected, nil, err
		}
		selected, err = terminalOriginAt(ctx, dir, s.Job.JobID, scratch)
		if err != nil || selected.terminalOrigin != record.Origin {
			return selected, nil, errors.New("original provenance changed")
		}
		if a.Decision.JobID != s.Job.JobID || a.EvidenceDir != a.evidence(root) {
			return selected, nil, errors.New("changed job binding")
		}
		if err := checkComposeArtifactDir(root, a.evidence(root)); err != nil {
			return selected, nil, err
		}
		pinned := filepath.Join(a.evidence(root), "correction.bundle")
		got, err := selected.correction(ctx, pinned, a.Decision)
		if err != nil || got != a.Bundle {
			return selected, nil, errors.New("pinned correction changed")
		}
		if a.State == terminalRunning {
			if i != len(record.Attempts)-1 {
				return selected, nil, errors.New("unsettled prior attempt")
			}
			if err := s.reconcile(root, a); err != nil {
				return selected, nil, errTerminalRemoval
			}
			if err := record.save(root); err != nil {
				return selected, nil, err
			}
		}
		reviews, err = selected.replay(ctx, root, *a, ids)
		if err != nil {
			return selected, nil, err
		}
		balance = a.Balance
		last = a
	}

	return selected, reviews, nil
}

// Bind partial runs too. A failed run with findings cannot be substituted for
// an eligible retry by deleting a report or rolling back the host verdict.
func (a terminalAttempt) evidenceDigest(ctx context.Context, root string) (string, error) {
	dir := a.evidence(root)
	inventory := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() {
			return errors.New("unexpected verification artifact")
		}
		digest, err := terminalFile(ctx, path)
		if err != nil {
			return err
		}
		inventory[strings.TrimPrefix(path, dir+"/")] = digest
		return nil
	})
	if err != nil {
		return "", err
	}
	return continuationDigest(inventory), nil
}
