package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
)

type terminalOrigin struct {
	OriginalAttempt int        `json:"original_attempt"`
	Job             jobBinding `json:"job"`
	Terminal        string     `json:"terminal"`
	Fence           string     `json:"fence"`
	Handoff         string     `json:"handoff"`
	ApprovalBundle  string     `json:"approval_bundle"`
	RetainedBundle  string     `json:"retained_bundle"`
	Retained        string     `json:"retained"`
	Allowance       int64      `json:"allowance"`
}
type terminalSource struct {
	terminalOrigin
	record                     jobExecution
	plan                       approvedPlan
	settings                   composeSettings
	daemon                     string
	store, mode, spec, scratch string
}

func removedTerminalOwner(o composeOwner) bool {
	return o.Permanent && !o.ReviewUncertain && o.Volume == (composeClaim{}) && o.Network == (composeClaim{}) && o.Container == (composeClaim{}) && o.GuestCopy == "" && o.RetentionVolumeRoot == ""
}

func (c cli) terminalOriginAt(ctx context.Context, dir, id, scratch string) (s terminalSource, err error) {
	r := &s.record
	if err = readJobJSON(dir, jobRecordFile, r); err != nil {
		return
	}
	expected := jobOutcome{jobRecordedOutcome: jobRecordedOutcome{JobID: id, EvidenceDir: filepath.Join(dir, jobAttemptDir)}}
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" || r.Version != implementationRecordVersion || !r.validAuthority(expected) || !r.managedDirectReview() || r.Stage != "finished" || r.Outcome != "validation_failed" || r.FailedStep != "check" || r.CleanupPending || r.Implementation.BoundaryDisposition != "removed" || len(r.Implementation.Attempts) != 1 || len(r.Implementation.Checks) == 0 || r.Implementation.Prepared == nil {
		return s, errors.New("requires a removed original Managed Compose validation failure")
	}
	if err = errors.Join(checkRecordTemps(dir), r.checkImplementationLedger(), unusedPrivateSlot(dir), checkContinuationTemps(dir), checkRoundEventPins(dir, nil), checkLocalDraftTemps(dir)); err != nil {
		return
	}
	for _, name := range []string{successorRoot, repairRecordFile, repairedRequestFile, pendingPin, correctedClosurePin, correctedInspectionPin, correctedInspectionFile, publicationFile, publicationBlockerFile, managedDraftStopSummaryFile, continuationCollectionFile, nonblockingCollectionPinFile, pendingInspectionFile, roundStoreName, roundReceiptName, "delivery.git", filepath.Join(jobAttemptDir, jobPreservationDir)} {
		if err = requireAbsent(dir, name); err != nil {
			return
		}
	}
	if finalStarted(dir, true) || finalStarted(dir, false) {
		return s, errors.New("separate final verification started")
	}
	a := r.Implementation.Attempts[0]
	balance, reserved := r.implementationBalance()
	if reserved != 0 || balance <= 0 || a.Validation != "check_failed" || a.CheckElapsed == nil || a.FailedExit == nil || a.ReviewManifestSHA256 != "" || len(reviewRecords(a.Reviews)) != 0 {
		return s, errors.New("unsettled or reviewed original attempt")
	}
	if err = r.checkReviewOrphans(); err != nil {
		return
	}
	p, inputs, err := r.recordedImplementationInputs(dir, boundedInputs(ctx))
	if err != nil {
		return s, err
	}
	if p.successor || p.Stages != nil || p.FinalChecks != nil || p.Repair != nil || p.RepairProof != nil || p.isContinuation() || inputs.Book.Config.Version != jobAgreement || p.Setup.Selection != "personal" {
		return s, errors.New("only the original single-plan implementation is eligible")
	}
	if requireAbsent(dir, draftDecisionFile) != nil {
		if err := p.verifyDraftDecisionEvidence(dir); err != nil {
			return s, err
		}
	}
	cleanup, err := checkDeliveryCleanup(dir, *r, boundedInputs(ctx))
	if err != nil {
		return s, err
	}
	owner, err := readManagedReviewOwner(r.EvidenceDir, id, r.Implementation.Prepared.Context.Boundary)
	if err != nil || !removedTerminalOwner(owner) || len(owner.Claims) != 3 || !owner.Claims["prepare"] || !owner.Claims["turn"] || owner.ValidationProof != "" {
		return s, errors.New("original writer fence or claims cannot be verified")
	}
	if _, err = r.verifyImplementationHistory(ctx, p, cleanup, true); err != nil {
		return
	}
	s.settings, err = inputs.Book.boundComposeSettings()
	if err != nil {
		return
	}
	if owner.Image != s.settings.Image || !s.settings.Reviews {
		return s, errors.New("frozen Compose boundary differs from the owner")
	}
	s.daemon = owner.Daemon
	s.plan = p
	s.scratch, err = os.MkdirTemp(scratch, "origin-")
	if err != nil {
		return
	}
	collect := filepath.Join(r.implementationAttemptDir(1), "collect")
	if c.terminalBeforeOriginSnapshot != nil {
		c.terminalBeforeOriginSnapshot(collect)
	}
	receipt, err := readCollectionReceipt(collect)
	if err != nil {
		return s, err
	}
	// Bind the exact receipt bytes used to select the snapshot digest to the
	// same original ledger and collection evidence checked above.
	if digest, err := receipt.digest(ctx, collect); err != nil || digest != a.CollectionSHA256 {
		return s, errors.Join(err, errors.New("original collection evidence changed before snapshot"))
	}
	s.terminalOrigin = terminalOrigin{1, p.binding(), nonblockingTerminalDigest(*r, cleanup), continuationDigest(owner), handoffDigest(p), r.BundleSHA256, receipt.BundleSHA256, a.Candidate, balance}
	for path, hash := range map[string]string{"approved.bundle": s.ApprovalBundle, "candidate.bundle": s.RetainedBundle} {
		parent := collect
		if path == "approved.bundle" {
			parent = r.EvidenceDir
		}
		if err = snapshotDeliveryBundle(ctx, parent, filepath.Join(s.scratch, path), hash); err != nil {
			return
		}
	}
	s.store = filepath.Join(s.scratch, "store.git")
	if err = os.Mkdir(s.store, 0700); err != nil {
		return
	}
	err = inspectImplementationStore(ctx, s.store, filepath.Join(s.scratch, "approved.bundle"), s.scratch, p, p.CommitID, a.Candidate, func(store, mode string) error {
		s.mode = mode
		var buf bytes.Buffer
		if err := boundedImplementationGit(ctx, store, &diffLimit{&buf, implementationByteLimit}, "cat-file", "blob", p.CommitID+":"+p.SpecPath); err != nil {
			return err
		}
		s.spec = buf.String()
		return nil
	})
	return
}

func (s terminalSource) currentLauncher() (string, error) {
	project, err := projectAt(s.plan.Source)
	if err != nil {
		return "", err
	}
	v, b, err := project.verified()
	if err != nil {
		return "", err
	}
	if v.Selection != "personal" || v.Runner != composeRunner || b.Config.Version != jobAgreement || !reflect.DeepEqual(b.Config, composeConfig(s.settings)) {
		return "", errors.New("current verification differs from the approved Compose plan")
	}
	current, err := b.boundComposeSettings()
	if err != nil || !reflect.DeepEqual(current, s.settings) {
		return "", errors.New("Compose settings changed")
	}
	for _, dir := range []string{b.Dir, filepath.Join(s.record.EvidenceDir, "cookbook")} {
		data, err := os.ReadFile(filepath.Join(dir, composeTemplateFile))
		if err != nil || string(data) != composeTemplate {
			return "", errors.New("Compose template changed")
		}
	}
	if err := b.verifyManagedExecutable(); err != nil {
		return "", err
	}
	for _, f := range b.Files {
		if f.Path == composeEntry && proposalDigest.MatchString(f.SHA256) {
			return f.SHA256, nil
		}
	}
	return "", errors.New("current launcher is unbound")
}

type terminalDecision struct {
	Version       int      `json:"version"`
	Decision      string   `json:"decision"`
	JobID         string   `json:"job_id"`
	Handoff       string   `json:"handoff_sha256"`
	Retained      string   `json:"retained_candidate"`
	Candidate     string   `json:"candidate"`
	Patch         string   `json:"patch_sha256"`
	Paths         []string `json:"reviewed_paths"`
	Requirement   string   `json:"requirement"`
	Scope         string   `json:"scope_reason"`
	Blocked       int      `json:"blocked_attempt,omitempty"`
	BlockedDigest string   `json:"blocked_attempt_sha256,omitempty"`
	Groups        []string `json:"blocker_group_sha256s,omitempty"`
}

func sameTerminalSet(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return len(a) > 0 && slices.Equal(a, b) && len(slices.Compact(a)) == len(b)
}
func terminalFile(ctx context.Context, path string) (string, error) {
	r, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	defer r.Close()
	f, err := implementationFile(ctx, r, filepath.Base(path))
	return f.SHA256, err
}
func (s terminalSource) correction(ctx context.Context, path string, d terminalDecision) (string, error) {
	if d.Version != 1 || d.JobID != s.Job.JobID || d.Handoff != s.Handoff || d.Retained != s.Retained || !nonblank(d.Scope) || !nonblank(d.Requirement) || !strings.Contains(s.spec, d.Requirement) || !revisionPattern.MatchString(d.Candidate) || len(d.Candidate) != len(s.Retained) {
		return "", errors.New("invalid correction decision or scope")
	}
	hash, err := terminalFile(ctx, path)
	if err != nil {
		return "", err
	}
	bundle := filepath.Join(s.scratch, "correction.bundle")
	if err := snapshotNamedBundle(ctx, filepath.Dir(path), filepath.Base(path), bundle, hash); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(s.scratch)
	if err != nil {
		return "", err
	}
	defer root.Close()
	const ref = "refs/heads/wranglr-terminal-correction"
	if err := checkBundleHeader(root, "correction.bundle", composeObjectFormat(d.Candidate), s.Retained, d.Candidate, ref); err != nil {
		return "", err
	}
	get := func(args ...string) (string, error) {
		var buf bytes.Buffer
		err := boundedImplementationGit(ctx, s.store, &diffLimit{&buf, implementationByteLimit}, args...)
		return buf.String(), err
	}
	// Compare the complete object inventory, including unadvertised pack members.
	objects := func() (string, error) {
		return get("cat-file", "--batch-all-objects", "--batch-check=%(objectname) %(objecttype)")
	}
	before, err := objects()
	if err != nil {
		return "", err
	}
	if _, err = get("bundle", "verify", bundle); err != nil {
		return "", err
	}
	refs, err := get("bundle", "unbundle", bundle)
	if err != nil || refs != d.Candidate+" "+ref+"\n" {
		return "", errors.New("correction bundle ref mismatch")
	}
	if _, err = get("fsck", "--full", "--strict", "--no-reflogs", "--no-dangling", d.Candidate); err != nil {
		return "", err
	}
	after, err := objects()
	if err != nil {
		return "", err
	}
	reachable, err := get("rev-list", "--objects", "--no-object-names", d.Candidate, "^"+s.Retained)
	if err != nil {
		return "", err
	}
	old, allowed := map[string]bool{}, map[string]bool{}
	for line := range strings.Lines(before) {
		old[line] = true
	}
	for _, oid := range strings.Fields(reachable) {
		allowed[oid] = true
	}
	if old[d.Candidate+" commit\n"] {
		return "", errors.New("correction already present in origin")
	}
	for line := range strings.Lines(after) {
		oid, kind, _ := strings.Cut(strings.TrimSpace(line), " ")
		if !old[line] && (!allowed[oid] || kind == "commit" && oid != d.Candidate) {
			return "", errors.New("unexpected correction pack object")
		}
	}
	identities := s.plan.GitIdentity.identities()
	meta, err := get("log", "-1", "--format=%P%n%an <%ae>%n%cn <%ce>", d.Candidate)
	if err != nil || meta != s.Retained+"\n"+identities[0]+"\n"+identities[1]+"\n" {
		return "", errors.New("wrong correction parent or identity")
	}
	paths, err := get("diff", "--name-only", "-z", "--no-renames", "--ignore-submodules=none", s.Retained, d.Candidate, "--")
	if err != nil {
		return "", err
	}
	changed := strings.Split(strings.TrimSuffix(paths, "\x00"), "\x00")
	if paths == "" || slices.Contains(changed, s.Job.SpecPath) || !sameTerminalSet(changed, d.Paths) {
		return "", errors.New("correction changed the spec or differs from reviewed paths")
	}
	raw, err := get("diff", "--raw", "--no-abbrev", "--no-renames", "-z", "--ignore-submodules=none", s.Retained, d.Candidate, "--")
	if err != nil {
		return "", err
	}
	substantive := false
	for i, row := range strings.Split(raw, "\x00") {
		if i%2 == 0 && row != "" {
			fields := strings.Fields(row)
			if len(fields) == 5 && fields[2] != fields[3] {
				substantive = true
			}
		}
	}
	if !substantive {
		return "", errors.New("mode-only correction")
	}
	var patch bytes.Buffer
	if err := boundedImplementationGit(ctx, s.store, &diffLimit{&patch, implementationByteLimit}, terminalPatchArgs(s.Retained, d.Candidate)...); err != nil {
		return "", err
	}
	if digestBytes(patch.Bytes()) != d.Patch {
		return "", errors.New("correction patch differs from the Lead decision")
	}
	return hash, prepareDeliveryRefs(ctx, inspectedDelivery{store: s.store, candidate: d.Candidate}, s.plan.branchRef())
}

func terminalPatchArgs(parent, candidate string) []string {
	return []string{"diff", "--binary", "--full-index", "--no-ext-diff", "--no-textconv", "--no-color", "--no-renames",
		"--src-prefix=a/", "--dst-prefix=b/", "--diff-algorithm=myers", "--no-indent-heuristic", "--unified=3",
		"--ignore-submodules=none", parent, candidate, "--"}
}
