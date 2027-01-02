package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
)

const (
	pendingSeal     = "seal-pending.json"
	handoffFile     = "approved.json"
	sealBindingFile = "seal-binding"

	boundDraftSealVersion = 2
)

var proposalDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

func digestBytes(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func readPlanningFile(dir, path string) ([]byte, os.FileMode, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, 0, err
	}
	defer root.Close()
	info, err := root.Lstat(path)
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() {
		return nil, 0, fmt.Errorf("%q must be a regular file without a symlink leaf", path)
	}
	file, err := root.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	return data, info.Mode(), err
}

func (p preparedPlan) checkMetadata() error {
	metadata := filepath.Join(p.Checkout, ".git")
	for _, path := range []string{p.Checkout, metadata, filepath.Join(metadata, "objects"), filepath.Join(metadata, "refs")} {
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() {
			return fmt.Errorf("planning checkout Git metadata must be independent; expected a directory at %q", path)
		}
	}
	if err := filepath.WalkDir(metadata, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && !entry.Type().IsRegular() {
			return fmt.Errorf("planning checkout Git metadata must be independent; unexpected file type at %q", path)
		}
		return nil
	}); err != nil {
		return err
	}
	config, _, err := readPlanningFile(metadata, "config")
	if err != nil || digestBytes(config) != p.GitConfigSHA256 {
		return errors.New("planning checkout Git config changed")
	}
	attributes, _, err := readPlanningFile(metadata, "info/attributes")
	if err != nil || string(attributes) != rawCheckoutAttributes {
		return errors.New("planning checkout raw-byte attributes changed")
	}
	for _, path := range []string{"commondir", "objects/info/alternates", "shallow"} {
		if _, err := os.Lstat(filepath.Join(metadata, path)); !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("planning checkout has unexpected Git metadata %q", path)
		}
	}
	return nil
}

// Check the real index, then use a fresh index to hash tracked working files.
// This avoids trusting cached stat data or flags in the real index.
func (p preparedPlan) checkCheckout(commit, untrackedSpec string) error {
	if err := p.checkMetadata(); err != nil {
		return err
	}
	path, err := resolveSpecPath(p.Checkout, p.SpecPath)
	if err != nil {
		return err
	}
	if path != p.SpecPath {
		return errors.New("recorded spec path no longer resolves to itself")
	}
	if err := p.checkTopicBranch(); err != nil {
		return err
	}
	g := p.git()
	id, err := g.output("show-ref", "--verify", "--hash", p.branchRef())
	if err != nil || id != commit+"\n" {
		return fmt.Errorf("topic branch must point to %s; preserve Git and job state for reconciliation", commit)
	}
	scratch, cleanup, err := g.temporaryIndex()
	if err != nil {
		return err
	}
	defer cleanup()
	if _, err := scratch.output("read-tree", commit); err != nil {
		return err
	}
	expected, err := scratch.output("ls-files", "--stage", "-v", "-z")
	if err != nil {
		return err
	}
	index, err := g.output("ls-files", "--stage", "-v", "-z")
	if err != nil {
		return err
	}
	if index != expected {
		return errors.New("planning checkout index differs from the recorded commit")
	}
	// The same staged row can also represent intent-to-add for an empty file.
	if _, err := g.output("diff-index", "--cached", "--ita-invisible-in-index", "--quiet", commit, "--"); err != nil {
		return fmt.Errorf("planning checkout index differs from the recorded commit: %w", err)
	}
	if err := p.checkWorktreePaths(expected, untrackedSpec); err != nil {
		return err
	}
	if _, err := scratch.output("update-index", "--really-refresh"); err != nil {
		return fmt.Errorf("check for changes to tracked files: %w", err)
	}
	return nil
}

func (p preparedPlan) checkTopicBranch() error {
	g := p.git()
	ref, err := g.output("symbolic-ref", "--no-recurse", "HEAD")
	if err != nil || ref != p.branchRef()+"\n" {
		return errors.New("checkout is no longer on the recorded topic branch")
	}
	if _, err := g.output("symbolic-ref", "-q", "--no-recurse", p.branchRef()); !gitExited(err, 1) {
		return errors.New("recorded topic branch must be a direct ref")
	}
	return nil
}

func (p preparedPlan) checkWorktreePaths(index, untrackedSpec string) error {
	paths := map[string]bool{".": true}
	add := func(path string, directory bool) {
		paths[path] = directory
		for parent := filepath.Dir(path); !paths[parent]; parent = filepath.Dir(parent) {
			paths[parent] = true
		}
	}
	for entry := range strings.SplitSeq(strings.TrimSuffix(index, "\x00"), "\x00") {
		mode, path, ok := strings.Cut(entry, "\t")
		if !ok {
			continue
		}
		gitlink := strings.HasPrefix(mode, "H 160000 ")
		if gitlink && within(path, p.SpecPath) {
			return fmt.Errorf("spec path enters submodule %q", path)
		}
		add(path, gitlink)
	}
	if untrackedSpec != "" {
		add(untrackedSpec, false)
	}
	return filepath.WalkDir(p.Checkout, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(p.Checkout, path)
		if err != nil {
			return err
		}
		if relative == ".git" {
			return filepath.SkipDir
		}
		if directory, ok := paths[relative]; !ok || directory != entry.IsDir() {
			return fmt.Errorf("unexpected checkout path %q; unrelated files, including ignored files, are forbidden", relative)
		}
		return nil
	})
}

func (p preparedPlan) currentProposal() ([]byte, os.FileMode, error) {
	untracked := p.SpecPath
	if p.isContinuation() {
		untracked = ""
	}
	if err := p.checkCheckout(p.executionStart(), untracked); err != nil {
		return nil, 0, err
	}
	data, mode, err := readPlanningFile(p.Checkout, p.SpecPath)
	if err == nil && p.RepairProof != nil && (digestBytes(data) != p.RepairProof.SpecSHA256 || regularGitMode(mode) != p.RepairProof.SpecMode) {
		return nil, 0, errors.New("repair proposal must restore the exact approved spec bytes and mode")
	}
	return data, mode, err
}

func (p preparedPlan) proposalPath(digest string) string {
	return filepath.Join(p.directory(), "proposal-"+digest+".md")
}

func (p preparedPlan) review() (reviewProposal, error) {
	if err := p.requireUnsealed(); err != nil {
		return reviewProposal{}, err
	}
	data, _, err := p.currentProposal()
	if err != nil {
		return reviewProposal{}, err
	}
	digest := digestBytes(data)
	copyPath := p.proposalPath(digest)
	if err := saveProposal(copyPath, data); err != nil {
		return reviewProposal{}, err
	}
	if p.Stages != nil {
		project, err := projectAt(p.Source)
		if err != nil {
			return reviewProposal{}, err
		}
		book, err := project.match(p.Setup)
		if err != nil {
			return reviewProposal{}, err
		}
		if err := p.checkStages(book.Config); err != nil {
			return reviewProposal{}, err
		}
	}
	proposal := reviewProposal{Stages: p.Stages, Binding: proposalBinding{p.stageDigest(), p.JobID, p.SpecPath, p.BaseID, digest, p.Limits.ValidationRepairs}, Copy: copyPath}
	if p.Setup.Runner == composeRunner {
		proposal.ValidationRepairScope = "Zero additional validation repair writers per job."
		if p.Limits.ValidationRepairs == grantRepair {
			proposal.ValidationRepairScope = "One additional writer action per eligible job after the first verified deterministic required-check failure. Diagnose and repair only within the approved assignment, then rerun all checks. This may also cover the first candidate of a bounded reviewed continuation only when its exact approval covers the action."
		}
	}
	if p.Stages != nil && p.Limits.ValidationRepairs == grantRepair {
		proposal.ValidationRepairScope = "One additional writer per eligible job for the first classified focused or final failure. Recheck the exact correction, repeat focused reviews, inspect and select it separately, then run its final suite within the remaining time."
	}
	if p.isLocalReviewRepair() && !p.RepairProof.PreDraft {
		proposal.LocalRepair, err = p.localReview(proposal.Binding)
		if err != nil {
			return reviewProposal{}, err
		}
	}
	if p.DraftIntent != nil {
		proposal.DraftReviewSHA256 = p.draftReviewDigest(proposal.Binding)
		policy := p.preDraftPolicy()
		if err := p.preDraftEligibility(policy); err != nil {
			proposal.PreDraftLimitation = err.Error()
			// Post-open rounds have their own requirements, independent of the
			// host and live login prerequisites for private repair.
			if p.canReviewDraftRounds() {
				proposal.RoundPolicy = new(p.roundPolicy())
				proposal.DraftReviewSHA256 = p.fallbackDraftReviewDigest(proposal.Binding)
			}
		} else {
			proposal.DraftReviewSHA256 = p.roundsDraftReviewDigest(proposal.Binding)
			proposal.RoundPolicy = new(p.roundPolicy())
			proposal.PreDraft = &policy
		}
		// Once this job emits a round policy, pin every subsequent
		// review, including a review after eligibility changes.
		dir := p.directory()
		if proposal.RoundPolicy != nil || requireAbsent(dir, draftReviewFile) != nil {
			review := reviewedDraft{proposal.Binding, proposal.DraftReviewSHA256}
			if err := replaceJSON(dir, draftReviewFile, ".draft-reviewed-", review, true); err != nil {
				return reviewProposal{}, err
			}
		}
	}
	return proposal, nil
}

func saveProposal(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".proposal-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	if err := os.Link(file.Name(), path); !errors.Is(err, os.ErrExist) {
		return err
	}
	previous, _, err := readPlanningFile(filepath.Dir(path), filepath.Base(path))
	if err != nil {
		return err
	}
	if !bytes.Equal(previous, data) {
		return errors.New("existing review copy differs; preserve proposal evidence for reconciliation")
	}
	return nil
}

func checkContinuationSealTemps(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".continuation-seal-") {
			return errors.New("reviewed continuation seal is incomplete; preserve the recorded state")
		}
	}
	return nil
}

func (p preparedPlan) requireUnsealed() error {
	for _, name := range []string{pendingSeal, handoffFile} {
		if _, err := os.Lstat(filepath.Join(p.directory(), name)); !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("planning job has %s; preserve Git and job state for reconciliation or verify the exact existing approval", name)
		}
	}
	if p.DraftIntent != nil {
		if err := requireAbsent(p.directory(), sealBindingFile); err != nil {
			return fmt.Errorf("unsealed job has private seal binding evidence; reconcile job state: %w", err)
		}
		sealed, err := p.draftPreparationSealed(p.directory())
		if err != nil {
			return err
		}
		if sealed {
			return errors.New("unsealed job has a sealed draft preparation; reconcile job state")
		}
	}
	return nil
}

func (p preparedPlan) checkApproval(approval planningApproval) error {
	binding := approval.Binding
	if binding != (proposalBinding{p.stageDigest(), p.JobID, p.SpecPath, p.BaseID, binding.SHA256, p.Limits.ValidationRepairs}) || !proposalDigest.MatchString(binding.SHA256) {
		return errors.New("approval binding does not match the job, spec path, base and a raw SHA-256 digest or validation repair allowance")
	}
	if strings.TrimSpace(approval.Decision) == "" {
		return errors.New("explicit owner approval requires a decision reference")
	}
	preDraft := p.reviewedPreDraftPolicy(approval)
	fallback := p.reviewedDraftFallback(approval)
	if digest := approval.DraftReviewSHA256; digest != "" {
		if p.DraftIntent == nil || (string(digest) != p.draftReviewDigest(binding) &&
			string(digest) != p.legacyDraftReviewDigest(binding) && string(digest) != p.legacyRoundsDigest(binding) && preDraft == nil && !fallback) {
			return errors.New("draft_review_sha256 does not match an eligible prepared draft intent and the approved binding")
		}
	}
	if (approval.DraftOwnerResponse != "" || preDraft != nil || fallback) &&
		(p.DraftIntent == nil || approval.DraftReviewSHA256 == "" || !p.Setup.hasBoundManagedRunner() ||
			!exactDraftSelection(approval.DraftOwnerResponse, p.DraftIntent.Repository)) {
		return errors.New("draft_owner_response must be the exact unrestricted standard draft choice")
	}
	corrections, seconds := approval.Consumption.Corrections, approval.Consumption.ActiveSeconds
	if corrections == nil || seconds == nil || *corrections < 0 || *seconds < 0 {
		return errors.New("provide known nonnegative planning corrections and active seconds")
	}
	if !p.Limits.allowsPlanningCorrections(corrections, p.Setup, (p.Repair == nil && p.RepairProof == nil) || p.isContinuation()) ||
		*seconds > *p.Limits.ActiveSeconds {
		return errors.New("planning consumption exceeds the agreed limits")
	}
	if p.RepairProof != nil && p.RepairProof.ReviewBaseline != "" && *seconds != *p.RepairProof.Carried.ActiveSeconds {
		return errors.New("automatic round seal must retain the exact carried active charge")
	}
	if p.isContinuation() && (*corrections != *p.RepairProof.Carried.Corrections || *seconds >= *p.Limits.ActiveSeconds) {
		return errors.New("continuation permits no additional planning corrections and requires remaining active time")
	}
	if p.isLocalReviewRepair() && p.RepairProof.PreDraft {
		if approval.LocalRepairSHA256 != "" || approval.Decision != p.RepairProof.Decision || *seconds != *p.RepairProof.Carried.ActiveSeconds {
			return errors.New("pre-draft repair must retain the original decision and exact usage")
		}
	} else if p.isLocalReviewRepair() {
		if approval.LocalRepairSHA256 != p.localReviewDigest(binding) || strings.TrimSpace(approval.Decision) == strings.TrimSpace(p.RepairProof.Decision) {
			return errors.New("local repair needs a distinct owner decision for this exact private repair review")
		}
	} else if approval.LocalRepairSHA256 != "" {
		return errors.New("local review approval applies only to a local repair")
	}
	if proof := p.RepairProof; proof != nil && (!p.isLocalReviewRepair() && approval.Decision != proof.Decision || binding.SHA256 != proof.SpecSHA256 ||
		*corrections < *proof.Carried.Corrections || *seconds < *proof.Carried.ActiveSeconds) {
		return errors.New("repair approval must match the reservation decision, appendix and carried consumption")
	}
	return nil
}

func (p preparedPlan) seal(approval planningApproval) (approvedPlan, error) {
	draftRounds := false
	if p.Setup.Runner == composeRunner {
		project, err := projectAt(p.Source)
		if err != nil {
			return approvedPlan{}, err
		}
		book, err := project.match(p.Setup)
		if err != nil {
			return approvedPlan{}, err
		}
		if err := errors.Join(book.Config.checkManagedPlan(p.planningBrief), p.checkStages(book.Config)); err != nil {
			return approvedPlan{}, err
		}
		draftRounds = p.supportsDraftRounds(book.Config)
	}
	if err := p.checkApproval(approval); err != nil {
		return approvedPlan{}, err
	}
	if (approvedPlan{preparedPlan: p, Approval: approval}).hasDraftRounds() && !draftRounds {
		return approvedPlan{}, errors.New("review no longer supports the automatic draft repair policy")
	}
	dir := p.directory()
	if p.isContinuation() {
		if err := checkContinuationSealTemps(dir); err != nil {
			return approvedPlan{}, err
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, handoffFile)); err == nil {
		return p.confirmSeal(approval)
	} else if !errors.Is(err, os.ErrNotExist) {
		return approvedPlan{}, err
	}
	if err := p.requireUnsealed(); err != nil {
		return approvedPlan{}, err
	}
	if p.DraftIntent != nil {
		if err := requireAbsent(dir, draftDecisionFile); err != nil {
			return approvedPlan{}, fmt.Errorf("unsealed job has draft decision evidence; reconcile job state: %w", err)
		}
	}
	if err := p.checkFreshDraftReview(approval, draftRounds); err != nil {
		return approvedPlan{}, err
	}
	if policy := p.reviewedPreDraftPolicy(approval); policy != nil {
		if err := p.preDraftEligibility(*policy); err != nil {
			return approvedPlan{}, err
		}
		if *approval.Consumption.ActiveSeconds >= *p.Limits.ActiveSeconds {
			return approvedPlan{}, errors.New("draft implementation requires remaining active time")
		}
	}
	digest := approval.Binding.SHA256
	copyBytes, _, err := readPlanningFile(dir, filepath.Base(p.proposalPath(digest)))
	if err != nil {
		return approvedPlan{}, fmt.Errorf("read approved review copy: %w", err)
	}
	if digestBytes(copyBytes) != digest {
		return approvedPlan{}, errors.New("review copy does not match the approved digest")
	}

	if p.isContinuation() {
		result := approvedPlan{preparedPlan: p, Approval: approval, CommitID: p.RepairProof.Appendix}
		if err := result.verifyContinuationBinding(false); err != nil {
			return approvedPlan{}, err
		}
		if err := result.checkSealedCheckout(); err != nil {
			return approvedPlan{}, err
		}
		return result, replaceJSON(dir, handoffFile, ".continuation-seal-", result, true)
	}
	return p.sealReviewed(approval, copyBytes)
}

func (p preparedPlan) sealReviewed(approval planningApproval, copyBytes []byte) (result approvedPlan, sealErr error) {
	if err := p.checkMetadata(); err != nil {
		return approvedPlan{}, err
	}
	indexPath := filepath.Join(p.Checkout, ".git", "index")
	indexLock := indexPath + ".lock"
	lock, err := os.OpenFile(indexLock, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return approvedPlan{}, fmt.Errorf("lock planning checkout index: %w", err)
	}
	indexInstalled := false
	defer func() {
		if !indexInstalled {
			os.Remove(indexLock)
		}
	}()
	if err := lock.Close(); err != nil {
		return approvedPlan{}, err
	}
	data, mode, err := p.currentProposal()
	if err != nil {
		return approvedPlan{}, err
	}
	if !bytes.Equal(copyBytes, data) {
		return approvedPlan{}, errors.New("working spec differs from the approved review copy")
	}
	g := p.git()
	scratch, cleanup, err := g.temporaryIndex()
	if err != nil {
		return approvedPlan{}, err
	}
	defer cleanup()

	dir := p.directory()
	// Reserve the exact record size and preserve intent before creating objects.
	result = approvedPlan{preparedPlan: p, Approval: approval, CommitID: strings.Repeat("0", len(p.BaseID))}
	durable := p.DraftIntent != nil
	if err := replaceJSON(dir, pendingSeal, ".wranglr-", result, durable); err != nil {
		return approvedPlan{}, err
	}
	defer func() {
		if sealErr != nil {
			sealErr = fmt.Errorf("seal interrupted; preserve checkout and %q for reconciliation: %w", filepath.Join(dir, pendingSeal), sealErr)
		}
	}()
	result.CommitID, err = p.createSpecCommit(scratch, data, mode)
	if err != nil {
		return approvedPlan{}, err
	}
	if err := p.verifySpecCommit(result.CommitID, approval.Binding.SHA256); err != nil {
		return approvedPlan{}, err
	}
	if err := replaceJSON(dir, pendingSeal, ".wranglr-", result, durable); err != nil {
		return approvedPlan{}, err
	}
	// Install the prepared index under Git's existing lock before advancing the
	// branch. Other Git writers cannot stage changes that the seal would lose.
	if err := os.Rename(scratch.index, indexLock); err != nil {
		return approvedPlan{}, err
	}
	if err := p.advanceTopic(result.CommitID); err != nil {
		return approvedPlan{}, err
	}
	if err := os.Rename(indexLock, indexPath); err != nil {
		return approvedPlan{}, err
	}
	indexInstalled = true
	if err := p.checkCheckout(result.CommitID, ""); err != nil {
		return approvedPlan{}, err
	}
	if approval.DraftOwnerResponse != "" {
		evidence := result.draftDecisionEvidence()
		if err := replaceJSON(dir, draftDecisionFile, draftDecisionTemp, evidence, true); err != nil {
			return approvedPlan{}, err
		}
	}
	if durable {
		// Install the private binding while the pending seal still fences
		// admission. A partial write leaves an unresolved seal.
		if err := writeSyncedFile(filepath.Join(dir, sealBindingFile), result.sealBinding()); err != nil {
			return approvedPlan{}, err
		}
		if err := syncDirectory(dir); err != nil {
			return approvedPlan{}, err
		}
		if p.Version == 1 {
			// Keep the historical handoff format and record the transition
			// in the required private preparation evidence.
			marker := sealedDraftPreparationPrefix + preparedDigest(p)
			if err := replaceJSON(dir, draftPreparationFile, ".draft-prepared-", marker, true); err != nil {
				return approvedPlan{}, err
			}
		}
	}
	if err := os.Rename(filepath.Join(dir, pendingSeal), filepath.Join(dir, handoffFile)); err != nil {
		return approvedPlan{}, err
	}
	if durable {
		if err := syncDirectory(dir); err != nil {
			return approvedPlan{}, err
		}
	}
	return result, nil
}

func (p preparedPlan) createSpecCommit(index planningGit, data []byte, mode os.FileMode) (string, error) {
	g := p.git()
	if _, err := index.output("read-tree", p.BaseID); err != nil {
		return "", err
	}
	blob, err := g.input(string(data), nil, "hash-object", "-w", "--stdin", "--no-filters")
	if err != nil {
		return "", err
	}
	entry := strings.Join([]string{regularGitMode(mode), strings.TrimSpace(blob), p.SpecPath}, ",")
	if _, err := index.output("update-index", "--add", "--cacheinfo", entry); err != nil {
		return "", err
	}
	tree, err := index.output("write-tree")
	if err != nil {
		return "", err
	}
	commit, err := g.input("", p.GitIdentity.environment(), "commit-tree", strings.TrimSpace(tree), "-p", p.BaseID,
		"--no-gpg-sign", "-m", "docs: add approved spec for "+strconv.Quote(p.PhaseID))
	return strings.TrimSpace(commit), err
}

func regularGitMode(mode os.FileMode) string {
	if mode&0100 != 0 {
		return "100755"
	}
	return "100644"
}

func (p preparedPlan) verifySpecCommit(commit, digest string) error {
	if !revisionPattern.MatchString(commit) {
		return errors.New("handoff does not identify a full spec commit")
	}
	g := p.git()
	parents, err := g.output("rev-list", "--parents", "-n", "1", commit)
	if err != nil || parents != commit+" "+p.BaseID+"\n" {
		return errors.New("spec commit must have the approved base as sole parent")
	}
	diff, err := g.output("diff-tree", "-r", "--no-commit-id", "--name-status", "-z", p.BaseID, commit)
	if err != nil || diff != "A\x00"+p.SpecPath+"\x00" {
		return errors.New("spec commit must add only the recorded spec path")
	}
	entry, err := g.output("ls-tree", "-z", commit, "--", p.SpecPath)
	if err != nil || (!strings.HasPrefix(entry, "100644 blob ") && !strings.HasPrefix(entry, "100755 blob ")) {
		return errors.New("committed spec must be a regular file")
	}
	if p.RepairProof != nil && !strings.HasPrefix(entry, p.RepairProof.SpecMode+" blob ") {
		return errors.New("sealed repair spec mode differs from the approved appendix")
	}
	data, err := g.output("cat-file", "blob", commit+":"+p.SpecPath)
	if err != nil || digestBytes([]byte(data)) != digest {
		return errors.New("committed spec does not match the approved raw bytes")
	}
	identities := p.GitIdentity.identities()
	actual, err := g.output("log", "-1", "--format=%an <%ae>%n%cn <%ce>", commit)
	if err != nil || actual != identities[0]+"\n"+identities[1]+"\n" {
		return errors.New("spec commit does not use the recorded Git identities")
	}
	return nil
}

func (p preparedPlan) confirmSeal(approval planningApproval) (approvedPlan, error) {
	dir := p.directory()
	if _, err := os.Lstat(filepath.Join(dir, pendingSeal)); !errors.Is(err, os.ErrNotExist) {
		return approvedPlan{}, errors.New("pending seal and approved handoff coexist; reconcile Git and job state")
	}
	var result approvedPlan
	read := readJSON
	if p.isLocalReviewRepair() {
		read = p.readPlanRecord
	}
	if err := read(dir, handoffFile, &result); err != nil {
		return approvedPlan{}, err
	}
	if !reflect.DeepEqual(result.preparedPlan, p) || !reflect.DeepEqual(result.Approval, approval) {
		return approvedPlan{}, errors.New("existing handoff is inconsistent with the preparation or supplied approval")
	}
	if err := result.verifySealBinding(); err != nil {
		return approvedPlan{}, err
	}
	if err := result.checkSealedCheckout(); err != nil {
		return approvedPlan{}, err
	}
	if p.isLocalReviewRepair() {
		if err := result.verifyLocalContinuation(localSealReplay); err != nil {
			return approvedPlan{}, err
		}
	}
	if err := result.verifySealedDraftApproval(); err != nil {
		return approvedPlan{}, err
	}
	return result, nil
}

func (p approvedPlan) checkSealedCheckout() error {
	if err := validateRelativePath(p.Checkout, p.SpecPath); err != nil {
		return err
	}
	if err := p.checkCheckout(p.binding().executionStart(), ""); err != nil {
		return err
	}
	if err := p.verifySpecCommit(p.CommitID, p.Approval.Binding.SHA256); err != nil {
		return err
	}
	if p.isContinuation() {
		g := p.git()
		entry, err := g.output("ls-tree", "-z", p.CommitID, "--", p.SpecPath)
		if err != nil {
			return err
		}
		return verifyContinuationSpecHistory(g.output, p.CommitID, p.RepairProof.Start, p.SpecPath, entry)
	}
	return nil
}

func (p approvedPlan) sealBinding() []byte {
	return []byte(handoffDigest(p) + "\n")
}

func (p approvedPlan) verifySealBinding() error {
	if p.Version != boundDraftSealVersion {
		if p.DraftIntent == nil {
			return requireAbsent(p.directory(), sealBindingFile)
		}
		sealed, err := p.draftPreparationSealed(p.directory())
		if err != nil {
			return err
		}
		if !sealed {
			return requireAbsent(p.directory(), sealBindingFile)
		}
	}
	data, err := readBoundedJobFile(p.directory(), sealBindingFile, true)
	if err != nil || !bytes.Equal(data, p.sealBinding()) {
		return errors.Join(err, errors.New("private seal binding does not match the exact sealed approval"))
	}
	return nil
}
