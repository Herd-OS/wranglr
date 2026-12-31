package main

import (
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

var roundDispatchRemote continuationRemote = hostContinuationRemote{}

type verifiedRoundOrigin struct {
	p            approvedPlan
	journal      publicationJournal
	origin       roundOrigin
	out          jobOutcome
	collection   continuationCollection
	requirements string
}

func verifyRoundOrigin(ctx context.Context, dir string, p approvedPlan, published string) (verifiedRoundOrigin, error) {
	var v verifiedRoundOrigin
	if err := errors.Join(checkContinuationTemps(dir), requireAbsent(dir, repairRecordFile),
		requireAbsent(dir, publicationBlockerFile), p.verifyRoundGrant(dir)); err != nil {
		return v, err
	}
	journal, draft, pubSHA, err := readOriginalDraft(dir, p, published)
	if err != nil {
		return v, err
	}
	p, err = selectedPlan(p)
	if err != nil {
		return v, err
	}
	out, err := verifiedContinuationTerminal(ctx, p.executionDir(), p, published)
	if err != nil || out.Outcome != ownerFindingsOutcome {
		return v, errors.Join(err, errors.New("automatic rounds require verified original actionable findings"))
	}
	collected, collectionSHA, err := verifyContinuationCollection(p.executionDir(), p, out)
	if err != nil {
		return v, err
	}
	store := planningGit{dir: collected.Result.DeliveryGitDir, bare: true}
	entry, err := verifyContinuationDelivery(ctx, store, p, published)
	if err != nil {
		return v, err
	}
	if err := journal.checkDelivery(ctx, collected, entry); err != nil {
		return v, err
	}
	origin := roundOrigin{p.JobID, handoffDigest(p), continuationDigest(p.draftDecisionEvidence()),
		pubSHA, collectionSHA, continuationDigest(out), draft, published, entry}
	spec, _, err := readPlanningFile(dir, filepath.Base(p.proposalPath(p.Approval.Binding.SHA256)))
	if err != nil || digestBytes(spec) != p.Approval.Binding.SHA256 {
		return v, errors.Join(err, errors.New("the exact approved requirements are unavailable"))
	}
	return verifiedRoundOrigin{p, journal, origin, out, collected, string(spec)}, nil
}

func roundCarried(v verifiedRoundOrigin, prior []roundAttempt, d continuationDecision) (planningConsumption, error) {
	var carried planningConsumption
	if d.PlanningSeconds == nil || *d.PlanningSeconds < 0 {
		return carried, errors.New("automatic repair requires known chargeable planning time")
	}
	consumed := *v.out.Consumption
	if v.p.Stages != nil && len(prior) == 0 {
		_, pass, err := readFinal(context.Background(), v.p, false)
		if err != nil {
			return carried, err
		}
		consumed.ActiveSeconds = new(*consumed.ActiveSeconds + pass.Seconds)
	}
	inspectionSeconds := int64(0)
	if len(prior) > 0 {
		tip := prior[len(prior)-1]
		if tip.inspection == nil || tip.inspection.Decision != roundAdvance {
			return carried, errors.New("automatic rounds require a single verified advance at the chain tip")
		}
		if *d.PlanningSeconds != 0 {
			return carried, errors.New("the recorded advance must include all planning for the exact next assignment")
		}
		consumed, inspectionSeconds = tip.closed.Terminal.Consumption, *tip.inspection.PlanningSeconds
	}
	remaining := *v.p.Limits.ActiveSeconds - *consumed.ActiveSeconds
	if inspectionSeconds >= remaining || *d.PlanningSeconds >= remaining-inspectionSeconds {
		return carried, errors.New("automatic review repair has insufficient remaining active allowance")
	}
	return planningConsumption{consumed.Corrections, new(*consumed.ActiveSeconds + inspectionSeconds + *d.PlanningSeconds)}, nil
}

func verifyRoundReservation(ctx context.Context, dir string, v verifiedRoundOrigin, prior []roundAttempt,
	previous string, a roundAttempt, out jobOutcome, requireSeed bool) error {
	r := a.reserved
	d := r.Decision
	if !d.AutomaticReviewRepair || d.Rounds.Ordinal != a.ordinal || d.Candidate != out.Candidate ||
		d.AcceptanceSHA256 != "" || !validRoundJob(d.OriginalJob) {
		return errors.New("automatic reservation does not match the exact verified predecessor")
	}
	if err := d.verifyFinding(ctx, dir, v.p, out); err != nil {
		return err
	}
	if err := verifyRoundGroups(out, r.Groups, v.requirements); err != nil {
		return err
	}
	if len(prior) == 0 {
		if err := verifyInitialRoundTriage(r.Groups); err != nil {
			return err
		}
	}
	if err := verifyRoundSelections(r.Groups, d.Findings); err != nil {
		return err
	}
	if err := verifyRoundAssignmentRequirements(d, r.Groups); err != nil {
		return err
	}
	carried, err := roundCarried(v, prior, d)
	if err != nil || !reflect.DeepEqual(carried, r.Carried) {
		return errors.Join(err, errors.New("automatic reservation does not retain the reconciled cumulative charge"))
	}
	if len(prior) == 0 {
		if d.Rounds.Previous != "" || len(d.Rounds.InitialGroups) != 0 ||
			r.Seed != filepath.Join(filepath.Dir(dir), "continuation-seed-"+r.ID) || r.SeedHash != "" {
			return errors.New("first automatic round must use the original draft as its only predecessor")
		}
	} else {
		tip := prior[len(prior)-1]
		if d.Rounds.Previous != previous || len(d.Rounds.InitialGroups) != 0 ||
			!reflect.DeepEqual(d.assignment(), *tip.inspection.NextAssignment) ||
			!reflect.DeepEqual(tip.inspection.Groups, r.Groups) || !reflect.DeepEqual(tip.inspection.Selections, d.Findings) ||
			r.Seed != filepath.Join(filepath.Dir(dir), tip.prepared.Job, roundStoreName) ||
			tip.closed.Seed == nil || continuationDigest(*tip.closed.Seed) != r.SeedHash {
			return errors.New("reservation is missing the exact previous advance and private seed binding")
		}
	}
	if a.prepared != nil {
		pin, err := readBoundedJobFile(dir, roundPrepareMarker(a.ordinal), true)
		if err != nil || string(pin) != a.reservation {
			return errors.Join(err, errors.New("automatic round lacks the exact preparation marker"))
		}
	}
	if !requireSeed {
		return nil
	}
	entry, err := verifyContinuationDelivery(ctx, planningGit{dir: r.Seed, bare: true}, v.p, d.Candidate)
	if err != nil || entry != v.origin.SpecEntry {
		return errors.Join(err, errors.New("automatic seed refs or approved history changed"))
	}
	return nil
}

func verifyRoundAssignmentRequirements(d continuationDecision, groups []roundFindingGroup) error {
	for _, group := range groups {
		if group.blocks() && (!strings.Contains(d.Requirement, group.Requirement) ||
			!strings.Contains(d.Assignment, group.Requirement)) {
			return errors.New("writer assignment must carry every selected group's approved requirement")
		}
	}
	return nil
}

func (a roundAttempt) verifyChild(p approvedPlan, v verifiedRoundOrigin, prior []roundAttempt) error {
	brief := v.p.planningBrief
	brief.Limits.ValidationRepairs = v.p.continuationAllowance(a.reserved.Decision, false)
	brief.DraftIntent, brief.PublicationAuthorized, brief.Repair = nil, false, p.Repair
	if !a.binds(p, v.origin) || !p.isContinuation() || !reflect.DeepEqual(brief, p.planningBrief) ||
		!reflect.DeepEqual(v.p.Setup, p.Setup) || p.CommitID != v.p.CommitID ||
		p.SpecPath != v.p.SpecPath || p.RepairProof.Appendix != v.p.CommitID ||
		p.RepairProof.SpecSHA256 != v.p.Approval.Binding.SHA256 ||
		p.Approval.Binding.SHA256 != v.p.Approval.Binding.SHA256 || p.Approval.Decision != v.p.Approval.Decision ||
		p.RepairProof.ReviewTriage != roundReviewTriage(a.reserved.Groups, prior) ||
		!reflect.DeepEqual(a.reserved.Carried, p.RepairProof.Carried) || !reflect.DeepEqual(a.reserved.Carried, p.Approval.Consumption) {
		return errors.New("automatic child changed its original scope, setup, approval or allowance")
	}
	return nil
}

// replay verifies the complete inspected prefix. The final attempt may still
// be reserved, prepared, claimed or closed. A caller must check its own stage.
func (v verifiedRoundOrigin) replay(ctx context.Context, dir string, c continuationRounds, attempts []roundAttempt) (jobOutcome, error) {
	if v.origin != c.Origin {
		return jobOutcome{}, errors.New("automatic chain no longer binds the original grant, draft and delivery")
	}
	out, previous := v.out, continuationDigest(v.origin)
	for n, a := range attempts {
		if err := verifyRoundReservation(ctx, dir, v, attempts[:n], previous, a, out, a.prepared != nil); err != nil {
			return out, err
		}
		if a.closed == nil {
			break
		}
		childDir := filepath.Join(filepath.Dir(dir), a.prepared.Job)
		p, err := readSealedJob(childDir)
		if err != nil {
			return out, err
		}
		if err := a.verifyChild(p, v, attempts[:n]); err != nil {
			return out, err
		}
		out, err = verifyRoundClosure(ctx, p, v.origin, a)
		if err != nil {
			return out, err
		}
		if a.inspection == nil {
			break
		}
		store := filepath.Join(childDir, roundStoreName)
		if err := verifyRoundInspection(ctx, store, p, v, a, attempts[:n], out, *a.inspection); err != nil {
			return out, err
		}
		previous = continuationDigest(c.Events[n*5+4])
	}
	return out, nil
}

func prepareContinuationRound(ctx context.Context, d continuationDecision, remote continuationRemote) (preparedPlan, error) {
	dir, unlock, err := lockJob(d.OriginalJob)
	if err != nil {
		return preparedPlan{}, err
	}
	defer unlock()
	if err := requireAbsent(dir, managedDraftStopSummaryFile); err != nil {
		return preparedPlan{}, err
	}
	p, err := readSealedJob(dir)
	if err != nil {
		return preparedPlan{}, err
	}
	project, err := projectAt(p.Source)
	if err != nil {
		return preparedPlan{}, err
	}
	book, err := project.match(p.Setup)
	if err != nil {
		return preparedPlan{}, err
	}
	published := d.Candidate
	c := continuationRounds{Version: 2}
	var attempts []roundAttempt
	if err := requireAbsent(dir, continuationFile); err != nil {
		c, attempts, err = readContinuationRounds(dir)
		if err != nil {
			return preparedPlan{}, err
		}
		published = c.Origin.Published
	} else if err := checkRoundEventPins(dir, nil); err != nil {
		return preparedPlan{}, err
	}
	v, err := verifyRoundOrigin(ctx, dir, p, published)
	if err != nil {
		return preparedPlan{}, err
	}
	out := v.out
	if len(attempts) > 0 {
		out, err = v.replay(ctx, dir, c, attempts)
		if err != nil {
			return preparedPlan{}, err
		}
	}
	if len(attempts) > 0 {
		tip := attempts[len(attempts)-1]
		if tip.prepared == nil {
			resume := d
			input := *d.Rounds
			input.InitialGroups = nil
			resume.Rounds = &input
			if !reflect.DeepEqual(tip.reserved.Decision, resume) ||
				(tip.ordinal == 1 && !reflect.DeepEqual(tip.reserved.Groups, d.Rounds.InitialGroups)) ||
				requireAbsent(dir, roundPrepareMarker(tip.ordinal)) != nil {
				return preparedPlan{}, errors.New("the reserved preparation must be reconciled without replacement")
			}
			return stageReservedRound(ctx, dir, &c, v, book, tip, attempts[:len(attempts)-1], remote)
		}
	}
	ordinal := len(attempts) + 1
	if ordinal == 1 && !usesRoundTriage(d.Rounds.InitialGroups) {
		return preparedPlan{}, errors.New("a fresh automatic reservation requires typed Lead triage for all initial groups")
	}
	if d.Rounds.Ordinal != ordinal || ordinal > automaticRepairLimit || ordinal > 1 && len(d.Rounds.InitialGroups) != 0 {
		return preparedPlan{}, errors.New("automatic repair requires the next unspent ordinal within the original ceiling")
	}
	carried, err := roundCarried(v, attempts, d)
	if err != nil {
		return preparedPlan{}, err
	}
	var entropy [32]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return preparedPlan{}, err
	}
	r := roundReservation{ID: hex.EncodeToString(entropy[:]), Decision: d, Carried: carried, Groups: d.Rounds.InitialGroups}
	r.Seed = filepath.Join(filepath.Dir(dir), "continuation-seed-"+r.ID)
	if len(attempts) == 0 {
		c.Origin = v.origin
	} else {
		tip := attempts[len(attempts)-1]
		r.Seed = filepath.Join(filepath.Dir(dir), tip.prepared.Job, roundStoreName)
		r.SeedHash = continuationDigest(*tip.closed.Seed)
		r.Groups = tip.inspection.Groups
	}
	input := *d.Rounds
	input.InitialGroups = nil
	r.Decision.Rounds = &input
	a := roundAttempt{ordinal: ordinal, reserved: &r}
	if err := verifyRoundReservation(ctx, dir, v, attempts, c.tip(), a, out, ordinal > 1); err != nil {
		return preparedPlan{}, err
	}
	if err := observeRoundDraft(ctx, dir, v, remote); err != nil {
		return preparedPlan{}, err
	}
	persisted := r
	if ordinal > 1 {
		persisted.Groups = nil
	}
	if err := c.append(dir, roundEvent{Ordinal: ordinal, Reserved: &persisted}); err != nil {
		return preparedPlan{}, err
	}
	a.reservation = c.tip()
	return stageReservedRound(ctx, dir, &c, v, book, a, attempts, nil)
}

func roundPrepareMarker(ordinal int) string {
	return fmt.Sprintf("managed-round-preparation-%d", ordinal)
}

func stageReservedRound(ctx context.Context, dir string, c *continuationRounds, v verifiedRoundOrigin, book cookbook,
	a roundAttempt, prior []roundAttempt, resumeRemote continuationRemote) (preparedPlan, error) {
	if resumeRemote != nil {
		if err := observeRoundDraft(ctx, dir, v, resumeRemote); err != nil {
			return preparedPlan{}, err
		}
	}
	if err := writeSyncedFile(filepath.Join(dir, roundPrepareMarker(a.ordinal)), []byte(a.reservation)); err != nil {
		return preparedPlan{}, err
	}
	if err := syncDirectory(dir); err != nil {
		return preparedPlan{}, err
	}
	r := a.reserved
	d := r.Decision
	seed := planningGit{dir: r.Seed, bare: true}
	format := composeObjectFormat(d.Candidate)
	if a.ordinal == 1 {
		source := planningGit{dir: v.collection.Result.DeliveryGitDir, bare: true}
		var err error
		if seed, err = createContinuationSeed(source, r.Seed, format, v.p.branchRef(), v.origin.Published); err != nil {
			return preparedPlan{}, err
		}
	}
	child, err := createContinuationPlan(dir, v.p, book, seed, format, r.ID, a.reservation, v.origin.SpecEntry,
		d, r.Carried, v.origin.Published, roundReviewTriage(r.Groups, prior), false)
	if err != nil {
		return preparedPlan{}, err
	}
	prepared := &roundPrepared{child.JobID, preparedDigest(child)}
	return child, c.append(dir, roundEvent{Ordinal: a.ordinal, Prepared: prepared})
}

func observeRoundDraft(ctx context.Context, dir string, v verifiedRoundOrigin, remote continuationRemote) error {
	dest := *v.p.DraftIntent
	o, err := remote.observe(ctx, dest, v.origin.Draft)
	if err := errors.Join(err, o.check(v.origin.Draft, dest, v.p.BaseID, v.origin.Published)); err != nil {
		return errors.Join(err, savePublicationBlocker(dir, o, err))
	}
	return nil
}

func (p approvedPlan) verifyRoundBinding(ctx context.Context, dispatch bool, remote continuationRemote) error {
	return p.verifyRoundAdmission(ctx, dispatch, false, remote)
}

func (p approvedPlan) verifyRoundAdmission(ctx context.Context, dispatch, spent bool, remote continuationRemote) error {
	dir, unlock, err := lockJob(p.Repair.OriginalJob)
	if err != nil {
		return err
	}
	defer unlock()
	if err := requireAbsent(dir, managedDraftStopSummaryFile); err != nil {
		return err
	}
	c, attempts, err := readContinuationRounds(dir)
	if err != nil {
		return err
	}
	a := attempts[len(attempts)-1]
	if (a.claim != "") != spent || !a.binds(p, c.Origin) {
		return errors.New("automatic writer slot already spent or differs from the exact prepared tip")
	}
	original, err := readSealedJob(dir)
	if err != nil {
		return err
	}
	v, err := verifyRoundOrigin(ctx, dir, original, c.Origin.Published)
	if err != nil {
		return err
	}
	if err := a.verifyChild(p, v, attempts[:len(attempts)-1]); err != nil {
		return err
	}
	if _, err := v.replay(ctx, dir, c, attempts); err != nil {
		return err
	}
	if !dispatch && !spent {
		return nil
	}
	if err := observeRoundDraft(ctx, dir, v, remote); err != nil {
		return err
	}
	if spent {
		return nil
	}
	return c.append(dir, roundEvent{Ordinal: a.ordinal, Claim: handoffDigest(p)})
}

func roundTerminal(ctx context.Context, p approvedPlan) (roundClosed, jobOutcome, error) {
	out, err := verifiedRepairUsage(ctx, p.executionDir(), p.JobID)
	if err != nil || out.BoundaryState != "removed" || out.Preservation != nil {
		return roundClosed{}, out, errors.Join(err, errors.New("automatic closure requires a reconciled terminal with confirmed removal"))
	}
	closure, err := continuationClosureForOutcome(p, out)
	return roundClosed{Terminal: closure, Revision: out.Candidate}, out, err
}

func verifyRoundClosure(ctx context.Context, p approvedPlan, origin roundOrigin, a roundAttempt) (jobOutcome, error) {
	if err := checkContinuationTemps(p.directory()); err != nil {
		return jobOutcome{}, err
	}
	closed, out, err := roundTerminal(ctx, p)
	if err != nil {
		return out, err
	}
	if roundCandidateEligible(out) {
		receipt, err := readRoundSeedReceipt(p.directory())
		if err != nil {
			return out, err
		}
		if err := verifyRoundCandidate(ctx, p, origin, a, out, receipt); err != nil {
			return out, err
		}
		closed.Seed = receipt
	} else if err := requireAbsent(p.directory(), roundStoreName); err != nil {
		return out, errors.New("an ineligible terminal has conflicting private seed evidence")
	}
	if !reflect.DeepEqual(closed, *a.closed) {
		return out, errors.New("automatic repair closure differs from the exact verified terminal and private seed")
	}
	return out, nil
}

func readRoundSeedReceipt(dir string) (*roundSeedReceipt, error) {
	store := filepath.Join(dir, roundStoreName)
	if err := checkContinuationTemps(store); err != nil {
		return nil, err
	}
	data, err := readBoundedJobFile(store, roundReceiptName, true)
	if err != nil {
		return nil, err
	}
	var receipt roundSeedReceipt
	if err := decodeJobJSONWithKeys(data, &receipt, true); err != nil {
		return nil, err
	}
	return &receipt, nil
}

func roundCandidateEligible(out jobOutcome) bool {
	return out.Outcome == ownerFindingsOutcome || out.Outcome == "reviews_complete_no_findings"
}

// Replays authoritative ordered checks and reviews from the same bound bytes
// imported into the private seed. On replay, the installed seed is checked
// independently of the bundles and must match the entire typed receipt.
func verifyRoundCandidate(ctx context.Context, p approvedPlan, origin roundOrigin, a roundAttempt, out jobOutcome, retained *roundSeedReceipt) error {
	if !revisionPattern.MatchString(out.Candidate) || len(out.Candidate) != len(p.CommitID) {
		return errors.New("private seed requires an exact candidate object ID")
	}
	if err := checkContinuationTerminal(p, out, out.Candidate); err != nil {
		return err
	}
	ctx, err := pinDeliveryGit(ctx)
	if err != nil {
		return err
	}
	dir := p.executionDir()
	scratch, err := os.MkdirTemp(dir, ".delivery-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	selected, approvalBundle, err := importVerifiedContinuationCandidate(ctx, scratch, p, out)
	if err != nil {
		return err
	}
	get := func(args ...string) (string, error) { return implementationGitOutput(ctx, selected.store, args...) }
	if _, err := get("merge-base", "--is-ancestor", origin.Published, p.RepairProof.Start); err != nil {
		return err
	}
	entry, err := get("ls-tree", "-z", p.CommitID, "--", p.SpecPath)
	if err != nil || entry != origin.SpecEntry {
		return errors.Join(err, errors.New("imported private candidate changed the original spec entry"))
	}
	target, identityPath := filepath.Join(dir, roundStoreName), selected.store
	if retained != nil {
		identityPath = target
		entry, err := verifyContinuationDelivery(ctx, planningGit{dir: target, bare: true}, p, out.Candidate)
		if err != nil || entry != origin.SpecEntry {
			return errors.Join(err, errors.New("installed private round seed changed"))
		}
	}
	identity, err := continuationStoreIdentity(identityPath, target)
	if err != nil {
		return err
	}
	receipt := roundSeedReceipt{Origin: continuationDigest(origin), Ordinal: a.ordinal, Claim: a.claim,
		Revision: out.Candidate, Terminal: continuationDigest(out), ApprovalBundle: approvalBundle,
		CandidateBundle: selected.bundleSHA256, Store: identity}
	for _, review := range out.Reviews {
		receipt.Reports = append(receipt.Reports, review.EvidenceSHA256)
	}
	if retained != nil {
		if !reflect.DeepEqual(receipt, *retained) {
			return errors.New("private seed receipt differs from verified terminal, bundle, reports or store")
		}
		return nil
	}
	if err := replaceJSON(selected.store, roundReceiptName, ".continuation-seed-", receipt, true); err != nil {
		return err
	}
	return publishDeliveryStore(ctx, selected, p.branchRef(), target, nil, hostOwnerAcceptanceStorage, true)
}

// Import a verified candidate into caller-owned scratch without publishing it.
func importVerifiedContinuationCandidate(ctx context.Context, scratch string, p approvedPlan, out jobOutcome) (inspectedDelivery, string, error) {
	dir := p.executionDir()
	var record jobExecution
	if err := readJobJSON(dir, jobRecordFile, &record); err != nil {
		return inspectedDelivery{}, "", err
	}
	evidence := filepath.Join(dir, jobAttemptDir)
	cleanup, err := checkDeliveryCleanup(dir, record, boundedInputs(ctx))
	if err != nil {
		return inspectedDelivery{}, "", err
	}
	importer := deliveryImport{scratch: scratch, approvalBundle: filepath.Join(scratch, "approved.bundle")}
	if err := snapshotDeliveryBundle(ctx, evidence, importer.approvalBundle, record.BundleSHA256); err != nil {
		return inspectedDelivery{}, "", err
	}
	_, historyErr, reviewErr := record.verifyImplementationEvidence(ctx, p, cleanup, &importer)
	if err := errors.Join(historyErr, reviewErr); err != nil {
		return inspectedDelivery{}, "", err
	}
	selected := importer.selected
	if selected.store == "" || selected.candidate != out.Candidate || selected.validation != out.Validation {
		return inspectedDelivery{}, "", errors.New("private seed must import the exact validated candidate")
	}
	return selected, record.BundleSHA256, nil
}

func closeContinuationRound(ctx context.Context, dir string, p approvedPlan, inspection *roundInspection) (continuationClosure, error) {
	var result continuationClosure
	if err := requireAbsent(dir, managedDraftStopSummaryFile); err != nil {
		return result, err
	}
	c, attempts, err := readContinuationRounds(dir)
	if err != nil {
		return result, err
	}
	a := attempts[len(attempts)-1]
	if a.claim == "" || !a.binds(p, c.Origin) {
		return result, errors.New("automatic closure requires the exact current claimed writer")
	}
	original, err := readSealedJob(dir)
	if err != nil {
		return result, err
	}
	v, err := verifyRoundOrigin(ctx, dir, original, c.Origin.Published)
	if err != nil {
		return result, err
	}
	if err := a.verifyChild(p, v, attempts[:len(attempts)-1]); err != nil {
		return result, err
	}
	out, err := v.replay(ctx, dir, c, attempts)
	if err != nil {
		return result, err
	}
	if selectedExecution(p.directory()) != p.directory() {
		p.successor = true
		view, _, _, err := correctedRound(ctx, p, v, c, attempts, inspection, true)
		return view, err
	}
	if a.closed == nil {
		closed, terminal, err := roundTerminal(ctx, p)
		if err != nil {
			return result, err
		}
		out = terminal
		if err := checkContinuationTemps(p.directory()); err != nil {
			return result, err
		}
		if roundCandidateEligible(out) {
			var retained *roundSeedReceipt
			if requireAbsent(p.directory(), roundStoreName) != nil {
				retained, err = readRoundSeedReceipt(p.directory())
				if err != nil {
					return result, err
				}
			}
			if err := verifyRoundCandidate(ctx, p, c.Origin, a, out, retained); err != nil {
				return result, err
			}
			closed.Seed, err = readRoundSeedReceipt(p.directory())
			if err != nil {
				return result, err
			}
		} else if err := requireAbsent(p.directory(), roundStoreName); err != nil {
			return result, err
		}
		a.closed = &closed
		if err := c.append(dir, roundEvent{Ordinal: a.ordinal, Closed: a.closed}); err != nil {
			return result, err
		}
	}
	if inspection != nil {
		if a.inspection != nil && !reflect.DeepEqual(*a.inspection, *inspection) {
			return result, errors.New("the recorded round inspection is immutable")
		}
		if a.inspection == nil {
			store := filepath.Join(p.directory(), roundStoreName)
			if err := verifyRoundInspection(ctx, store, p, v, a, attempts[:len(attempts)-1], out, *inspection); err != nil {
				return result, err
			}
			if err := c.append(dir, roundEvent{Ordinal: a.ordinal, Inspection: inspection}); err != nil {
				return result, err
			}
		}
	}
	result = a.closed.Terminal
	result.Round = &roundClosureView{Ordinal: a.ordinal, Previous: c.tip(), Closure: continuationDigest(*a.closed),
		Candidate: a.closed.Revision, GroupDigests: make(map[string]string)}
	for _, attempt := range attempts[:len(attempts)-1] {
		for _, fix := range attempt.inspection.Fixes {
			if fix.Disposition == "fixed" || fix.Disposition == "holds" {
				result.Round.GroupDigests[fix.ID] = fix.GroupSHA256
			}
		}
	}
	for _, group := range a.reserved.Groups {
		if group.blocks() {
			result.Round.GroupDigests[group.ID] = continuationDigest(group)
		}
	}
	if a.closed.Seed != nil {
		result.Round.Store = filepath.Join(p.directory(), roundStoreName)
		patches, err := roundPatches(ctx, result.Round.Store, p, c.Origin.Published, a.closed.Revision)
		if err != nil {
			return result, fmt.Errorf("read closed round patch bindings: %w", err)
		}
		result.Round.Patches = &patches
	}
	return result, nil
}

type roundClosureView struct {
	GroupDigests map[string]string  `json:"group_sha256_by_id,omitempty"`
	Ordinal      int                `json:"ordinal"`
	Previous     string             `json:"chain_tip_sha256"`
	Closure      string             `json:"closure_sha256"`
	Candidate    string             `json:"candidate,omitempty"`
	Store        string             `json:"private_evidence_store,omitempty"`
	Patches      *roundPatchDigests `json:"patches,omitempty"`
}
