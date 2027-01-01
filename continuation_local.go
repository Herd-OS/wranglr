package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

const (
	localContinuationVersion = 3
	localReservationPin      = "managed-local-repair-reservation.json"
	localPreparedPin         = "managed-local-repair-child.json"
	localClaimPin            = "managed-local-repair-claim.json"
	localClosurePin          = "managed-local-repair-closure.json"
	localInspectionPin       = "managed-local-repair-inspection.json"
)

type localContinuationDecision struct {
	continuationDecision
	Groups []roundFindingGroup `json:"groups"`
}

func (d localContinuationDecision) writerAssignment() string {
	return d.Assignment + "\nApproved requirement: " + d.Requirement + "\nScope rationale: " + d.ScopeReason
}

type localCandidateEvidence struct {
	Terminal        string                 `json:"terminal_sha256"`
	Execution       string                 `json:"execution_sha256"`
	Cleanup         string                 `json:"cleanup_sha256"`
	Collection      string                 `json:"collection_sha256"`
	ApprovalBundle  string                 `json:"approval_bundle_sha256"`
	CandidateBundle string                 `json:"candidate_bundle_sha256"`
	Reports         []string               `json:"report_sha256s"`
	CheckArtifacts  []implementationStream `json:"check_collection_artifacts,omitempty"`
}

type localContinuationRecord struct {
	Final      *finalAcceptance        `json:"final_validation,omitempty"`
	PreDraft   *preDraftBinding        `json:"pre_draft,omitempty"`
	Origin     localCandidateEvidence  `json:"origin"`
	Groups     []roundFindingGroup     `json:"groups"`
	Candidate  *localCandidateEvidence `json:"candidate_evidence,omitempty"`
	Inspection *roundInspection        `json:"inspection,omitempty"`
}

type localContinuationClosureView struct {
	Closure      string             `json:"closure_sha256"`
	Predecessor  string             `json:"predecessor"`
	Patches      *roundPatchDigests `json:"patches,omitempty"`
	GroupDigests map[string]string  `json:"group_sha256_by_id"`
	Disposition  string             `json:"disposition,omitempty"`
	Reason       string             `json:"reason,omitempty"`
}

type localContinuationReview struct {
	Digest           string               `json:"sha256"`
	OriginalJob      string               `json:"original_job"`
	Base             string               `json:"base"`
	SpecCommit       string               `json:"spec_commit"`
	Start            string               `json:"start"`
	Decision         continuationDecision `json:"bounded_assignment"`
	Groups           []roundFindingGroup  `json:"groups"`
	RemainingSeconds int64                `json:"remaining_active_seconds"`
	LocalOnly        bool                 `json:"local_only"`
}

func (p preparedPlan) isLocalReviewRepair() bool {
	return p.RepairProof != nil && p.RepairProof.LocalReviewRepair
}

func readOneOffContinuation(dir string) (continuationReservation, error) {
	var r continuationReservation
	if err := checkRoundEventPins(dir, nil); err != nil {
		return r, err
	}
	data, err := readJobBytes(dir, continuationFile)
	if err != nil {
		return r, err
	}
	if err := decodeJobJSON(data, &r); err != nil {
		return r, fmt.Errorf("invalid %s: %w", continuationFile, err)
	}
	if r.Local != nil {
		return r, checkPrivateRecord(data)
	}
	return r, nil
}

// Install the immutable transition pin first. An interruption between the pin
// and reservation update spends or fences the slot rather than reopening it.
func writeLocalContinuation(dir, name string, digest string, r continuationReservation) error {
	if err := requireAbsent(dir, name); err != nil {
		return err
	}
	if err := replaceJSON(dir, name, ".continuation-", digest, true); err != nil {
		return err
	}
	return replaceJSON(dir, continuationFile, ".continuation-", r, true)
}

func (r continuationReservation) preparedPin() string {
	return continuationDigest([]string{r.digest(), r.Job, r.Prepared})
}

func (r continuationReservation) closurePin() string {
	return continuationDigest([]any{r.Closed, r.Local.Candidate})
}

func verifyLocalPin(dir, name, digest string, present bool) error {
	if !present {
		return requireAbsent(dir, name)
	}
	var saved string
	if err := readJobJSON(dir, name, &saved); err != nil || saved != digest {
		return errors.Join(err, fmt.Errorf("local repair transition differs from its durable pin %s", name))
	}
	return nil
}

var errLocalRepairJournalConflict = errors.New("local repair journal conflict")

func (r continuationReservation) verifyLocalJournal(dir string) error {
	if r.Closed == nil && r.Local.Candidate != nil {
		return fmt.Errorf("%w: candidate evidence without a closure", errLocalRepairJournalConflict)
	}
	if err := errors.Join(checkContinuationTemps(dir),
		verifyLocalPin(dir, localClosurePin, r.closurePin(), r.Closed != nil),
		verifyLocalPin(dir, localInspectionPin, r.inspectionPin(), r.Local.Inspection != nil)); err != nil {
		return fmt.Errorf("%w: %w", errLocalRepairJournalConflict, err)
	}
	return nil
}

func (p preparedPlan) readOneOffClaim(dir string) (continuationReservation, error) {
	if !p.isLocalReviewRepair() {
		return readLegacyContinuation(dir)
	}
	r, err := p.readLocalClaim(dir)
	if err != nil {
		return r, err
	}
	return r, r.verifyLocalJournal(dir)
}

// The reservation and claim pins bind the child independently of later writes.
func (p preparedPlan) readLocalClaim(dir string) (continuationReservation, error) {
	r, err := readOneOffContinuation(dir)
	if err != nil {
		return r, err
	}
	if r.Version != localContinuationVersion || r.Local == nil || (r.Local.PreDraft != nil) != p.RepairProof.PreDraft || r.ID != p.Repair.Reservation ||
		r.Job != p.JobID || r.Prepared != preparedDigest(p) || r.digest() != p.RepairProof.IntentSHA256 {
		return r, errors.New("local repair differs from its permanently bound reservation")
	}
	return r, errors.Join(verifyLocalPin(dir, localReservationPin, r.digest(), true),
		verifyLocalPin(dir, localPreparedPin, r.preparedPin(), true),
		verifyLocalPin(dir, localClaimPin, r.Claim, r.Claim != ""))
}

func (r jobExecution) verifyLocalStopClaim(dir string) error {
	prepared, _ := readJobPreparation(dir)
	if !prepared.isLocalReviewRepair() && (r.Implementation == nil || !r.Implementation.LocalReviewRepair) {
		return nil
	}
	approved, err := readSealedJob(dir)
	if err != nil {
		return err
	}
	if !approved.isLocalReviewRepair() || r.Implementation != nil && r.Implementation.HandoffSHA256 != handoffDigest(approved) {
		return errors.New("local repair stop lacks its exact sealed handoff")
	}
	origin := filepath.Join(filepath.Dir(dir), approved.Repair.OriginalJob)
	_, err = approved.readClaimedLocalRepair(origin)
	return err
}

// Cleanup needs the pinned child and spent claim even if the original
// draft decision can no longer be replayed.
func (p approvedPlan) readClaimedLocalRepair(dir string) (continuationReservation, error) {
	r, err := p.readLocalClaim(dir)
	if err != nil {
		return r, err
	}
	if r.Claim != handoffDigest(p) {
		return r, errors.New("local repair lacks its exact durable claim")
	}
	return r, r.verifyLocalJournal(dir)
}

func (p preparedPlan) localReviewDigest(b proposalBinding) string {
	return continuationDigest(struct {
		Binding  proposalBinding
		Prepared string
	}{b, preparedDigest(p)})
}

func (p preparedPlan) localReview(b proposalBinding) (*localContinuationReview, error) {
	dir, unlock, err := lockJob(p.Repair.OriginalJob)
	if err != nil {
		return nil, err
	}
	defer unlock()
	r, err := p.readOneOffClaim(dir)
	if err != nil {
		return nil, err
	}
	return &localContinuationReview{p.localReviewDigest(b), r.Decision.OriginalJob, r.Base, r.SpecCommit,
		r.Decision.Candidate, r.Decision, r.Local.Groups, *p.Limits.ActiveSeconds - *r.Carried.ActiveSeconds, true}, nil
}

func requireLocalOrigin(dir string) error {
	return errors.Join(checkContinuationTemps(dir), requireLocalDraftAuthority(dir), requireAbsent(dir, repairRecordFile),
		requireAbsent(dir, filepath.Join(jobAttemptDir, jobPreservationDir)), checkRoundEventPins(dir, nil))
}

func requireLocalDraftAuthority(dir string) error {
	return errors.Join(requireAbsent(dir, publicationFile), requireAbsent(dir, publicationBlockerFile),
		requireAbsent(dir, draftDecisionFile), requireAbsent(dir, managedDraftStopSummaryFile), checkLocalDraftTemps(dir))
}

func checkLocalDraftTemps(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), draftDecisionTemp) {
			return fmt.Errorf("unresolved draft decision write %s", entry.Name())
		}
		if strings.HasPrefix(entry.Name(), ".publication-") {
			return fmt.Errorf("unresolved publication write %s", entry.Name())
		}
	}
	return nil
}

func readLocalCandidateEvidence(dir string, out jobOutcome, imported inspectedDelivery, approvalBundle string) (localCandidateEvidence, error) {
	raw, err := readBoundedJobFile(imported.collectionDir, "collected.json", true)
	if err != nil {
		return localCandidateEvidence{}, err
	}
	if !bytes.Equal(raw, imported.collection.rawReceipt) {
		return localCandidateEvidence{}, errors.New("private collection receipt differs from the verified receipt")
	}
	e := localCandidateEvidence{Terminal: continuationDigest(out), ApprovalBundle: approvalBundle, CandidateBundle: imported.bundleSHA256,
		Collection: digestBytes(raw)}
	for _, item := range []struct {
		dir, file string
		digest    *string
	}{
		{dir, jobRecordFile, &e.Execution},
		{dir, jobCleanupFile, &e.Cleanup},
	} {
		raw, err := readBoundedJobFile(item.dir, item.file, true)
		if err != nil {
			return e, err
		}
		*item.digest = digestBytes(raw)
	}
	for _, r := range out.Reviews {
		e.Reports = append(e.Reports, r.EvidenceSHA256)
	}
	return e, nil
}

type verifiedLocalOrigin struct {
	book     cookbook
	out      jobOutcome
	store    planningGit
	entry    string
	evidence localCandidateEvidence
}

func verifyPrivateTerminal(ctx context.Context, dir string, p approvedPlan, d localContinuationDecision, localOnly bool) (verifiedLocalOrigin, error) {
	var origin verifiedLocalOrigin
	var err error
	if p.Repair != nil || p.PublicationAuthorized || localOnly && (p.DraftIntent != nil || p.Approval.DraftReviewSHA256 != "" ||
		p.Approval.DraftOwnerResponse != "") || d.Rounds != nil || d.AcceptanceSHA256 != "" ||
		d.AutomaticReviewRepair || d.PlanningSeconds == nil || *d.PlanningSeconds < 0 {
		return origin, errors.New("local repair requires an original local implementation and a bounded Lead decision")
	}
	origin.book, err = p.currentCookbook()
	if err != nil {
		return origin, err
	}
	if origin.book.Config.Runner != composeRunner || !origin.book.Config.implementationEnabled() ||
		!origin.book.Config.ImplementationReviews || origin.book.Config.ImplementationReviewResolution {
		return origin, errors.New("local repair requires verified Managed Compose focused reviews without resolution")
	}
	origin.out, err = verifiedContinuationTerminal(ctx, dir, p, d.Candidate)
	if err != nil || origin.out.Outcome != ownerFindingsOutcome || origin.out.Preservation != nil {
		return origin, errors.Join(err, errors.New("local repair requires verified findings and a destructively removed original job"))
	}
	return origin, nil
}

func (origin verifiedLocalOrigin) verifyLocalOrigin(ctx context.Context, dir, scratch string, p approvedPlan, d localContinuationDecision, pre *preDraftBinding, published *verifiedDraftHistory) (verifiedLocalOrigin, error) {
	if pre != nil {
		if err := pre.verify(dir, p, d, origin.out, origin.book, published); err != nil {
			return origin, err
		}
	}
	if *d.PlanningSeconds >= *p.Limits.ActiveSeconds-*origin.out.Consumption.ActiveSeconds {
		return origin, errors.New("local repair has insufficient remaining active allowance")
	}
	writer := d.continuationDecision
	writer.Assignment = d.writerAssignment()
	if err := writer.verifyAssignment(dir, p); err != nil {
		return origin, err
	}
	var record jobExecution
	if err := readJobJSON(dir, jobRecordFile, &record); err != nil {
		return origin, err
	}
	_, frozen, err := record.recordedImplementationInputs(dir, boundedInputs(ctx))
	if err != nil {
		return origin, err
	}
	if !reflect.DeepEqual(origin.book.Config, frozen.Book.Config) ||
		checkImplementationPlan(origin.book.Config, p.RequiredChecks, record.Implementation.Checks) != nil {
		return origin, errors.New("current runner or ordered check definitions differ from frozen evidence")
	}
	ctx, err = pinDeliveryGit(ctx)
	if err != nil {
		return origin, err
	}
	imported, bundle, err := importVerifiedContinuationCandidate(ctx, scratch, p, origin.out)
	if err != nil {
		return origin, err
	}
	origin.store = planningGit{dir: imported.store, bare: true}
	origin.entry, err = origin.store.output("ls-tree", "-z", p.CommitID, "--", p.SpecPath)
	if err != nil {
		return origin, err
	}
	rawSpec, err := origin.store.output("cat-file", "blob", p.CommitID+":"+p.SpecPath)
	if err != nil {
		return origin, err
	}
	if err := d.verifyPrivateGroups(origin.out, rawSpec, pre != nil); err != nil {
		return origin, err
	}
	origin.evidence, err = readLocalCandidateEvidence(dir, origin.out, imported, bundle)
	return origin, err
}

func (d localContinuationDecision) verifyPrivateGroups(out jobOutcome, spec string, preDraft bool) error {
	if len(d.Findings) == 0 || d.AcceptanceSHA256 != "" {
		return errors.New("private repair requires verified selections without separate acceptance evidence")
	}
	selected := make(map[findingPosition]continuationSelection, len(d.Findings))
	for _, pick := range d.Findings {
		key := findingPosition{pick.Pass, pick.Finding}
		if _, ok := selected[key]; ok {
			return errors.New("duplicate selected finding")
		}
		selected[key] = pick
	}
	for _, group := range d.Groups {
		if group.Triage == nil || group.Disposition == "uncertain" || preDraft && group.Disposition == "out_of_scope" {
			return errors.New("private repair requires explicit and resolved Lead triage within the approved scope")
		}
	}
	return errors.Join(checkFindingGroups(out, d.Groups, spec, selected), verifyInitialRoundTriage(d.Groups),
		verifyRoundAssignmentRequirements(d.continuationDecision, d.Groups))
}

func prepareLocalContinuation(ctx context.Context, d localContinuationDecision) (preparedPlan, error) {
	return preparePrivateContinuation(ctx, d, nil)
}

// These identify the evidence supplied by the Lead, independent of the
// binding selected from the sealed job. The local-only command supplies none.
type privateOriginExpectations struct {
	handoff string
	reviews map[string]string
}

func preparePrivateContinuation(ctx context.Context, d localContinuationDecision, expected *privateOriginExpectations) (preparedPlan, error) {
	dir, unlock, err := lockJob(d.OriginalJob)
	if err != nil {
		return preparedPlan{}, err
	}
	defer unlock()
	if err := unusedPrivateSlot(dir); err != nil {
		return preparedPlan{}, fmt.Errorf("private repair slot spent or uncertain, inspect the retained claim: %w", err)
	}
	if expected == nil {
		if err := requireLocalOrigin(dir); err != nil {
			return preparedPlan{}, err
		}
	} else if err := requireAbsent(dir, "delivery.git"); err != nil {
		return preparedPlan{}, err
	}
	p, err := readSealedJob(dir)
	if err != nil {
		return preparedPlan{}, err
	}
	scratch, err := os.MkdirTemp(filepath.Dir(dir), ".local-repair-import-")
	if err != nil {
		return preparedPlan{}, err
	}
	defer os.RemoveAll(scratch)
	origin, err := verifyPrivateTerminal(ctx, dir, p, d, expected == nil)
	if err != nil {
		return preparedPlan{}, err
	}
	// The request identifies evidence. Only the original seal supplies authority.
	var pre *preDraftBinding
	if expected != nil {
		handoff := handoffDigest(p)
		if !p.hasPreDraftGrant() || expected.handoff != handoff {
			return preparedPlan{}, errors.New("private repair does not match the original draft handoff and allowance")
		}
		reviews := make(map[string]string, len(origin.out.Reviews))
		for _, review := range origin.out.Reviews {
			reviews[review.Pass] = review.EvidenceSHA256
		}
		if !reflect.DeepEqual(expected.reviews, reviews) {
			return preparedPlan{}, errors.New("private pre-draft review binding changed")
		}
		pre = &preDraftBinding{Handoff: handoff, Reviews: reviews}
	}
	origin, err = origin.verifyLocalOrigin(ctx, dir, scratch, p, d, pre, nil)
	if err != nil {
		return preparedPlan{}, err
	}
	var entropy [32]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return preparedPlan{}, err
	}
	r := continuationReservation{
		Version: localContinuationVersion, ID: hex.EncodeToString(entropy[:]), OriginalHandoff: handoffDigest(p),
		Base: p.BaseID, SpecCommit: p.CommitID, SpecEntry: origin.entry, SpecPath: p.SpecPath, SpecSHA256: p.Approval.Binding.SHA256,
		Decision: d.continuationDecision,
		Carried:  planningConsumption{origin.out.Consumption.Corrections, new(*origin.out.Consumption.ActiveSeconds + *d.PlanningSeconds)},
		Local:    &localContinuationRecord{PreDraft: pre, Origin: origin.evidence, Groups: d.Groups},
	}
	r.Seed = filepath.Join(filepath.Dir(dir), "continuation-seed-"+r.ID)
	if err := writeLocalContinuation(dir, localReservationPin, r.digest(), r); err != nil {
		return preparedPlan{}, err
	}
	format, err := origin.store.objectFormat()
	if err != nil {
		return preparedPlan{}, err
	}
	seed, err := createContinuationSeed(origin.store, r.Seed, format, p.branchRef(), d.Candidate)
	if err != nil {
		return preparedPlan{}, err
	}
	if err := verifyLocalSeed(ctx, seed, p, r); err != nil {
		return preparedPlan{}, err
	}
	writer := r.Decision
	writer.Assignment = d.writerAssignment()
	job, err := createContinuationPlan(dir, p, origin.book, seed, format, r.ID, r.digest(), origin.entry, writer,
		r.Carried, "", roundReviewTriage(d.Groups, nil), true)
	if err != nil {
		return preparedPlan{}, err
	}
	r.Job, r.Prepared = job.JobID, preparedDigest(job)
	return job, writeLocalContinuation(dir, localPreparedPin, r.preparedPin(), r)
}

func (p approvedPlan) verifyLocalHistory(ctx context.Context, dir string, r continuationReservation, published *verifiedDraftHistory, sealReplay bool) error {
	if !p.RepairProof.PreDraft {
		if err := requireLocalOrigin(dir); err != nil {
			return err
		}
	} else if err := requireLocalDraftAuthority(p.directory()); err != nil {
		return err
	}
	original, err := readSealedJob(dir)
	if err != nil {
		return err
	}
	want := original.planningBrief
	want.Limits.ValidationRepairs = original.continuationAllowance(r.Decision, true)
	want.DraftIntent, want.Repair = nil, p.Repair
	if !reflect.DeepEqual(want, p.planningBrief) || !reflect.DeepEqual(original.Setup, p.Setup) || p.Repair.OriginalJob != original.JobID || p.CommitID != original.CommitID {
		return errors.New("private repair child changed approved scope, runner or checks")
	}
	if p.RepairProof.PreDraft && r.Local.Inspection == nil {
		if err := requireAbsent(dir, "delivery.git"); err != nil {
			return err
		}
	}
	if r.Decision.OriginalJob != original.JobID || r.OriginalHandoff != handoffDigest(original) || r.Base != p.BaseID || r.SpecCommit != p.CommitID ||
		r.SpecPath != p.SpecPath || r.SpecSHA256 != p.Approval.Binding.SHA256 || r.Seed != p.Repair.GitDir ||
		r.Decision.Candidate != p.RepairProof.Start || (localContinuationDecision{r.Decision, nil}).writerAssignment() != p.Repair.Diagnostic ||
		p.RepairProof.Decision != original.Approval.Decision || !reflect.DeepEqual(r.Carried, p.RepairProof.Carried) ||
		p.RepairProof.ReviewTriage != roundReviewTriage(r.Local.Groups, nil) {
		return errors.New("local child differs from its original requirements, decision or carried usage")
	}
	// Only an exact repeat seal can observe a draft created from this closed
	// repair. The caller holds the child lock and has verified the reservation pins.
	if sealReplay && p.RepairProof.PreDraft && r.Closed != nil && r.Local.Candidate != nil &&
		r.Local.Inspection != nil && r.Local.Inspection.Decision == roundAccept && requireAbsent(dir, publicationFile) != nil {
		if !original.hasPreDraftGrant() || original.DraftIntent == nil {
			return errors.New("published repair lacks the original pre-draft grant")
		}
		if err := verifyLocalInspectionBinding(p, r, r.Closed.Revision, r.Closed.Consumption.ActiveSeconds, *r.Local.Inspection); err != nil {
			return err
		}
		ctx, err = pinDeliveryGit(ctx)
		if err != nil {
			return err
		}
		j, history, err := readFinalizationHistory(ctx, dir, original, new(finalizationResult), false)
		if err != nil {
			return err
		}
		if history.original != r.Decision.Candidate || history.candidate != r.Closed.Revision ||
			history.entry != r.SpecEntry || j.Effects[0].Intent.Finalization.Repair != continuationDigest(r) {
			return errors.New("published draft differs from the accepted private repair")
		}
		published = history
	}
	scratch, err := os.MkdirTemp(filepath.Dir(dir), ".local-repair-import-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	d := localContinuationDecision{r.Decision, r.Local.Groups}
	origin, err := verifyPrivateTerminal(ctx, dir, original, d, r.Local.PreDraft == nil)
	if err != nil {
		return err
	}
	replayed, err := origin.verifyLocalOrigin(ctx, dir, scratch, original, d, r.Local.PreDraft, published)
	if err != nil {
		return err
	}
	if replayed.entry != r.SpecEntry || !reflect.DeepEqual(replayed.evidence, r.Local.Origin) ||
		*r.Carried.Corrections != *replayed.out.Consumption.Corrections ||
		*r.Carried.ActiveSeconds != *replayed.out.Consumption.ActiveSeconds+*r.Decision.PlanningSeconds {
		return errors.New("verified local repair origin or carried usage changed")
	}
	seedBrief := p.planningBrief
	seedBrief.BaseID = r.Decision.Candidate
	seed := planningGit{dir: r.Seed, bare: true}
	if err := seed.checkRepairSnapshot(dir, seedBrief, r.Decision.Candidate, composeObjectFormat(r.Decision.Candidate)); err != nil {
		return err
	}
	if err := verifyLocalSeed(ctx, seed, original, r); err != nil {
		return err
	}
	return p.checkApproval(p.Approval)
}

func verifyLocalSeed(ctx context.Context, seed planningGit, original approvedPlan, r continuationReservation) error {
	entry, err := verifyContinuationDelivery(ctx, seed, original, r.Decision.Candidate)
	if err != nil || entry != r.SpecEntry {
		return errors.Join(err, errors.New("local continuation seed history or exact spec changed"))
	}
	return nil
}

type localContinuationUse int

const (
	localFirstSeal localContinuationUse = iota
	localDispatch
	localWriter
	localSealReplay
)

func (p approvedPlan) verifyLocalContinuation(use localContinuationUse) error {
	dir, unlock, err := lockJob(p.Repair.OriginalJob)
	if err != nil {
		return err
	}
	defer unlock()
	r, err := p.readOneOffClaim(dir)
	if err != nil {
		return err
	}
	if !p.RepairProof.PreDraft && strings.TrimSpace(p.Approval.Decision) == strings.TrimSpace(r.Decision.Decision) {
		return errors.New("local repair needs a distinct owner decision for this exact private repair review")
	}
	if use == localSealReplay {
		// A repeated seal can observe a spent slot, but never claim or reopen it.
		if p.PublicationAuthorized || (r.Claim != "" && r.Claim != handoffDigest(p)) ||
			(r.Closed != nil && (r.Claim == "" || r.Closed.HandoffSHA256 != r.Claim)) ||
			(r.Local.Inspection != nil && r.Closed == nil) {
			return errors.New("private seal differs from its recorded authority or claim")
		}
	} else {
		wantClaim := ""
		if use == localWriter {
			wantClaim = handoffDigest(p)
		}
		if r.Closed != nil || r.Claim != wantClaim {
			return errors.New("local reviewed repair slot is already spent or lacks its exact claim")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	if err := p.verifyLocalHistory(ctx, dir, r, nil, use == localSealReplay); err != nil {
		return err
	}
	if use != localFirstSeal {
		if err := requireLocalDraftAuthority(p.directory()); err != nil {
			return err
		}
	}
	if use != localDispatch {
		return nil
	}
	r.Claim = handoffDigest(p)
	return writeLocalContinuation(dir, localClaimPin, r.Claim, r)
}

func localClosure(ctx context.Context, p approvedPlan, r continuationReservation, inspect func(jobOutcome, inspectedDelivery) error) (continuationClosure, *localCandidateEvidence, error) {
	terminal, out, err := roundTerminal(ctx, p)
	if err != nil {
		return terminal.Terminal, nil, err
	}
	closed := terminal.Terminal
	closed.Revision = out.Candidate
	// Compare the durable terminal and evidence before any inspection callback
	// can install this import in the original job's delivery directory.
	finish := func(evidence *localCandidateEvidence, imported inspectedDelivery) (continuationClosure, *localCandidateEvidence, error) {
		if r.Closed != nil && (!reflect.DeepEqual(*r.Closed, closed) || !reflect.DeepEqual(r.Local.Candidate, evidence)) {
			return closed, nil, errors.New("recorded local repair closure differs from verified terminal evidence")
		}
		return closed, evidence, inspect(out, imported)
	}
	if !roundCandidateEligible(out) {
		return finish(nil, inspectedDelivery{})
	}
	if p.RepairProof.PreDraft && (out.LastAttempt != 1 || out.Candidate == p.RepairProof.Start) {
		return closed, nil, errors.New("expected one advancing pre-draft attempt")
	}
	if err := checkContinuationTerminal(p, out, out.Candidate); err != nil {
		return closed, nil, err
	}
	ctx, err = pinDeliveryGit(ctx)
	if err != nil {
		return closed, nil, err
	}
	scratch, err := os.MkdirTemp(p.directory(), ".delivery-")
	if err != nil {
		return closed, nil, err
	}
	defer os.RemoveAll(scratch)
	imported, bundle, err := importVerifiedContinuationCandidate(ctx, scratch, p, out)
	if err != nil {
		return closed, nil, err
	}
	entry, err := implementationGitOutput(ctx, imported.store, "ls-tree", "-z", p.CommitID, "--", p.SpecPath)
	if err != nil || entry != r.SpecEntry {
		return closed, nil, errors.Join(err, errors.New("local repair changed the approved spec entry"))
	}
	evidence, err := readLocalCandidateEvidence(p.directory(), out, imported, bundle)
	if err != nil {
		return closed, nil, err
	}
	// Older closures can still replay from intact evidence. Only a closure
	// already pinned with artifact identities can handle later absence.
	if p.RepairProof.PreDraft && (r.Closed == nil || r.Local.Candidate != nil && len(r.Local.Candidate.CheckArtifacts) != 0) {
		evidence.CheckArtifacts, err = preDraftCheckArtifacts(ctx, p, imported, evidence)
		if err != nil {
			return closed, nil, err
		}
	}
	return finish(&evidence, imported)
}

func verifyLocalInspectionBinding(p approvedPlan, r continuationReservation, candidate string, usage *int64, i roundInspection) error {
	if r.Closed == nil || i.Ordinal != 1 || i.Claim != r.Claim || i.Closure != continuationDigest(*r.Closed) ||
		i.Predecessor != p.RepairProof.Start || i.Candidate != candidate || i.PlanningSeconds == nil ||
		usage == nil || *usage < 0 || *usage > *p.Limits.ActiveSeconds ||
		*i.PlanningSeconds < 0 || *i.PlanningSeconds > *p.Limits.ActiveSeconds-*usage ||
		len(i.Selections) != 0 || i.NextAssignment != nil {
		return errors.New("inspection requires the exact local claim, closure, revisions and known usage")
	}
	return nil
}

func verifyLocalInspection(ctx context.Context, p approvedPlan, r continuationReservation, out jobOutcome, imported inspectedDelivery, i roundInspection) error {
	if err := verifyLocalInspectionBinding(p, r, out.Candidate, out.Consumption.ActiveSeconds, i); err != nil {
		return err
	}
	store := imported.store
	if store == "" {
		if i.Decision == roundStop && i.Reason == "ineligible_terminal" && i.Patches == nil &&
			len(i.Groups)+len(i.Fixes)+len(i.GateEvidence) == 0 && !i.Scope && !i.Exposure && !i.Checks {
			return nil
		}
		return errors.New("ineligible local terminal requires a bound stop without candidate inspection claims")
	}
	patches, err := roundPatches(ctx, store, p, i.Predecessor, i.Candidate)
	if err != nil || i.Patches == nil || *i.Patches != patches {
		return errors.Join(err, errors.New("inspection patch digests differ from the exact repair and outgoing history"))
	}
	requirements, err := implementationGitOutput(ctx, store, "cat-file", "blob", p.CommitID+":"+p.SpecPath)
	if err != nil {
		return err
	}
	if err := errors.Join(verifyRoundGroups(out, i.Groups, requirements), verifyRoundGates(ctx, store, i.Predecessor, i)); err != nil {
		return err
	}
	a := roundAttempt{reserved: &roundReservation{Groups: r.Local.Groups}}
	if err := verifyRoundTriage(ctx, store, p, a, nil, i); err != nil {
		return err
	}
	progress, _, err := checkRoundFixes(ctx, store, a, nil, i)
	if err != nil {
		return err
	}
	for _, fix := range i.Fixes {
		progress = progress && fix.Disposition == "fixed"
	}
	reason := ""
	switch {
	case !i.Scope || !i.Exposure || !i.Checks:
		reason = "inspection_gate"
	case !progress:
		reason = "nonprogress"
	case out.Outcome != "reviews_complete_no_findings" || len(i.Groups) != 0:
		reason = "finding_free_gate"
	case *i.PlanningSeconds == *p.Limits.ActiveSeconds-*out.Consumption.ActiveSeconds:
		reason = "active_limit"
	}
	if p.RepairProof.PreDraft && reason == "" {
		reason, err = i.PreDraft.verify(ctx, p, imported)
		if err != nil {
			return err
		}
		if reason != "" && i.Decision == roundAccept && i.Reason == "" {
			return preDraftAcceptanceStop(reason)
		}
	}
	if reason == "" && i.Decision == roundAccept && i.Reason == "" ||
		reason != "" && i.Decision == roundStop && i.Reason == reason {
		return nil
	}
	return errors.New("inspection decision does not match the verified local repair outcome")
}

func closeLocalContinuation(ctx context.Context, dir string, p approvedPlan, inspection *roundInspection) (continuationClosure, error) {
	r, err := p.readOneOffClaim(dir)
	if err != nil {
		return continuationClosure{}, err
	}
	if inspection != nil && r.Closed == nil {
		return continuationClosure{}, errors.New("record the exact local closure before inspection")
	}
	if r.Local.Inspection != nil && inspection != nil && !reflect.DeepEqual(r.Local.Inspection, inspection) {
		return continuationClosure{}, errors.New("recorded local repair inspection cannot be replaced")
	}
	check := inspection
	if r.Local.Inspection != nil {
		check = r.Local.Inspection
	}
	if err := p.verifyLocalHistory(ctx, dir, r, nil, false); err != nil {
		return continuationClosure{}, err
	}
	view := &localContinuationClosureView{
		Predecessor: p.RepairProof.Start, GroupDigests: make(map[string]string),
	}
	for _, group := range r.Local.Groups {
		if group.blocks() {
			view.GroupDigests[group.ID] = continuationDigest(group)
		}
	}
	if p.RepairProof.PreDraft && r.Closed != nil && r.Local.Inspection != nil && check.Decision == roundStop && check.Reason == missingPrivateReceiptReason {
		result := *r.Closed
		view.Closure, view.Disposition, view.Reason = check.Closure, check.Decision, check.Reason
		result.Local = view
		return result, nil
	}
	var accepted *finalAcceptance
	if p.Stages != nil && p.RepairProof.PreDraft && inspection != nil {
		if err := pendingUnchanged(dir, inspection); err != nil {
			return continuationClosure{}, err
		}
	}
	closed, evidence, err := localClosure(ctx, p, r, func(out jobOutcome, imported inspectedDelivery) error {
		store := imported.store
		if store != "" {
			patches, err := roundPatches(ctx, store, p, view.Predecessor, out.Candidate)
			if err != nil {
				return err
			}
			view.Patches = &patches
		}
		if check == nil {
			return nil
		}
		view.Disposition = check.Decision
		if p.RepairProof.PreDraft {
			view.Reason = check.Reason
		}
		err := verifyLocalInspection(ctx, p, r, out, imported, *check)
		if err == nil {
			accepted, err = inspectPrivateFinal(ctx, dir, p, r, out, imported, *check, r.Local.Inspection == nil)
		}
		var stop preDraftAcceptanceStop
		if r.Local.Inspection == nil && errors.As(err, &stop) {
			stopped := *check
			stopped.Decision, stopped.Reason = roundStop, string(stop)
			inspection = &stopped
			view.Disposition = roundStop
			view.Reason = stopped.Reason
			return nil
		}
		return err
	})
	if err != nil {
		if inspection == nil || r.Local.Inspection != nil ||
			!(inspection.Decision == roundAccept && inspection.Reason == "" ||
				inspection.Decision == roundStop && inspection.Reason == "acceptance_check") ||
			!inspection.Scope || !inspection.Exposure || !inspection.Checks || inspection.Patches == nil ||
			!missingPrivateCheckArtifact(ctx, p, r, err) {
			return closed, err
		}
		if err := verifyLocalInspectionBinding(p, r, r.Closed.Revision, r.Closed.Consumption.ActiveSeconds, *inspection); err != nil {
			return closed, err
		}
		// Record only the bound charge and stop. The proposed inspection never
		// verified against a candidate import, so retain the previous closure.
		inspection = &roundInspection{
			Ordinal: inspection.Ordinal, Claim: inspection.Claim, Closure: inspection.Closure,
			Predecessor: inspection.Predecessor, Candidate: inspection.Candidate, PlanningSeconds: inspection.PlanningSeconds,
			Decision: roundStop, Reason: missingPrivateReceiptReason,
		}
		closed = *r.Closed
		view.Disposition, view.Reason = inspection.Decision, inspection.Reason
	}
	view.Closure = continuationDigest(closed)
	result := closed
	result.Local = view
	if r.Closed != nil && (inspection == nil || r.Local.Inspection != nil) {
		return result, nil
	}
	if inspection != nil {
		if accepted != nil {
			fresh, cancel := metadataContext(checkerParent(ctx))
			defer cancel()
			current, err := p.readOneOffClaim(dir)
			if err != nil || !reflect.DeepEqual(current, r) {
				return result, errors.New("repair reservation changed before acceptance")
			}
			if err := p.verifyLocalHistory(fresh, dir, r, nil, false); err != nil {
				return result, err
			}
			_, _, err = localClosure(fresh, p, r, func(out jobOutcome, imported inspectedDelivery) error {
				if err := verifyLocalInspection(fresh, p, r, out, imported, *inspection); err != nil {
					return err
				}
				f, result, err := readFinal(fresh, p, false)
				if err != nil || f.Selection != accepted.Pending || continuationDigest(result) != accepted.Pass {
					return errors.Join(err, errors.New("final pass changed before acceptance"))
				}
				return nil
			})
			if err != nil {
				return result, err
			}
			r.Local.Final = accepted
		}
		r.Local.Inspection = inspection
		return result, writeLocalContinuation(dir, localInspectionPin, r.inspectionPin(), r)
	}
	r.Closed, r.Local.Candidate = &closed, evidence
	return result, writeLocalContinuation(dir, localClosurePin, r.closurePin(), r)
}

func verifyLocalContinuationCollection(ctx context.Context, p approvedPlan, revision string, options collectOptions) error {
	if p.RepairProof.PreDraft {
		return errors.New("collect the accepted pre-draft repair through the original job")
	}
	if options.forDraft || options.acceptanceFile != "" {
		return errors.New("local repair permits only ordinary private collection")
	}
	dir, unlock, err := lockJob(p.Repair.OriginalJob)
	if err != nil {
		return err
	}
	defer unlock()
	r, err := p.readOneOffClaim(dir)
	if err != nil {
		return err
	}
	if r.Claim != handoffDigest(p) || r.Closed == nil || r.Closed.Revision != revision ||
		r.Local.Inspection == nil || r.Local.Inspection.Decision != roundAccept {
		return errors.New("local repair collection needs exact removal, closure and successful inspection")
	}
	_, err = closeLocalContinuation(ctx, dir, p, nil)
	return err
}
