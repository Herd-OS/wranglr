package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

const continuationFile = "managed-continuation.json"

type continuationSelection struct {
	Pass         string         `json:"pass"`
	ReportSHA256 string         `json:"report_sha256"`
	Finding      int            `json:"finding"`
	Location     reviewLocation `json:"location"`
}

type continuationDecision struct {
	Rounds                *roundPrepareInput      `json:"rounds,omitempty"`
	AutomaticReviewRepair bool                    `json:"automatic_review_repair,omitempty"`
	OriginalJob           string                  `json:"original_job"`
	Candidate             string                  `json:"candidate"`
	Decision              string                  `json:"decision"`
	Requirement           string                  `json:"requirement"`
	Assignment            string                  `json:"assignment"`
	ScopeReason           string                  `json:"scope_reason"`
	PlanningSeconds       *int64                  `json:"planning_seconds"`
	Findings              []continuationSelection `json:"findings,omitempty"`
	AcceptanceSHA256      string                  `json:"acceptance_sha256,omitempty"`
	ValidationRepairs     validationAllowance     `json:"validation_repairs,omitempty"`
}

type continuationAcceptance struct {
	Candidate string        `json:"candidate"`
	Finding   reviewFinding `json:"finding"`
}

type continuationReservation struct {
	Local             *localContinuationRecord `json:"local,omitempty"`
	Version           int                      `json:"version"`
	ID                string                   `json:"id"`
	OriginalHandoff   string                   `json:"original_handoff_sha256"`
	PublicationSHA256 string                   `json:"publication_sha256"`
	CollectionSHA256  string                   `json:"collection_sha256"`
	Base              string                   `json:"base"`
	SpecCommit        string                   `json:"spec_commit"`
	SpecEntry         string                   `json:"spec_entry"`
	SpecPath          string                   `json:"spec_path"`
	SpecSHA256        string                   `json:"spec_sha256"`
	Decision          continuationDecision     `json:"lead_decision"`
	Observed          continuationObservation  `json:"draft_observation"`
	TerminalSHA256    string                   `json:"terminal_sha256"`
	Carried           planningConsumption      `json:"carried"`
	Seed              string                   `json:"seed"`
	Job               string                   `json:"job,omitempty"`
	Prepared          string                   `json:"prepared_sha256,omitempty"`
	Claim             string                   `json:"claim_sha256,omitempty"`
	Closed            *continuationClosure     `json:"closed,omitempty"`
}

func (r continuationReservation) digest() string {
	r.Job, r.Prepared, r.Claim, r.Closed = "", "", "", nil
	if r.Local != nil {
		local := *r.Local
		local.Candidate, local.Inspection, local.Final = nil, nil, nil
		r.Local = &local
	}
	return continuationDigest(r)
}

func readLegacyContinuation(dir string) (continuationReservation, error) {
	if err := requireAbsent(dir, localReservationPin); err != nil {
		return continuationReservation{}, err
	}
	r, err := readOneOffContinuation(dir)
	if err == nil && (r.Version != 1 || r.Local != nil) {
		err = errors.New("draft continuation requires a draft reservation")
	}
	return r, err
}

func continuationDigest(v any) string {
	data, _ := json.Marshal(v)
	return digestBytes(data)
}

func verifyContinuationSpecHistory(get func(...string) (string, error), spec, start, path, entry string) error {
	if !revisionPattern.MatchString(start) || start == spec || !strings.HasSuffix(entry, "\x00") {
		return errors.New("continuation requires a strict extension of the approved spec commit")
	}
	history, err := get("rev-list", "--reverse", "--parents", spec+".."+start)
	if err != nil {
		return err
	}
	parent := spec
	for line := range strings.SplitSeq(strings.TrimSpace(history), "\n") {
		row := strings.Fields(line)
		if len(row) != 2 || row[1] != parent {
			return errors.New("continuation start does not retain the linear original candidate history")
		}
		observed, err := get("ls-tree", "-z", row[0], "--", path)
		if err != nil || observed != entry {
			return errors.New("original candidate history changed or reintroduced the approved spec")
		}
		parent = row[0]
	}
	if parent != start {
		return errors.New("continuation start differs from the verified history tip")
	}
	return nil
}

func checkContinuationTemps(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".continuation-") || strings.HasPrefix(entry.Name(), ".publication-") ||
			strings.HasPrefix(entry.Name(), ".repair-") || strings.HasPrefix(entry.Name(), ".delivery-") {
			return errors.New("continuation requires reconciled publication, delivery and reservation records")
		}
	}
	return nil
}

func prepareContinuation(ctx context.Context, decision continuationDecision, remote continuationRemote) (preparedPlan, error) {
	if decision.Rounds != nil {
		return prepareContinuationRound(ctx, decision, remote)
	}
	dir, unlock, err := lockJob(decision.OriginalJob)
	if err != nil {
		return preparedPlan{}, err
	}
	defer unlock()
	if err := errors.Join(checkContinuationTemps(dir), requireAbsent(dir, continuationFile),
		requireAbsent(dir, repairRecordFile), requireAbsent(dir, managedDraftStopSummaryFile), checkRoundEventPins(dir, nil)); err != nil {
		return preparedPlan{}, fmt.Errorf("one continuation slot requires a fresh reservation: %w", err)
	}
	original, err := readSealedJob(dir)
	if err != nil {
		return preparedPlan{}, err
	}
	if decision.AutomaticReviewRepair && original.hasDraftRounds() {
		return preparedPlan{}, errors.New("new automatic repair authority requires an exact round reservation")
	}
	journal, draft, journalSHA, err := readOriginalDraft(dir, original, decision.Candidate)
	if err != nil {
		return preparedPlan{}, err
	}
	project, err := projectAt(original.Source)
	if err != nil {
		return preparedPlan{}, err
	}
	book, err := project.match(original.Setup)
	if err != nil {
		return preparedPlan{}, err
	}
	if book.Config.Version != jobAgreement || book.Config.Runner != composeRunner ||
		!book.Config.implementationEnabled() || !book.Config.ImplementationReviews || book.Config.ImplementationReviewResolution {
		return preparedPlan{}, errors.New("reviewed continuation requires verified Managed Compose v2 implementation and focused reviews")
	}
	original, err = selectedPlan(original)
	if err != nil {
		return preparedPlan{}, err
	}
	out, err := verifiedContinuationTerminal(ctx, original.executionDir(), original, decision.Candidate)
	if err != nil {
		return preparedPlan{}, err
	}
	if err := decision.verifyFinding(ctx, dir, original, out); err != nil {
		return preparedPlan{}, err
	}
	finalSeconds := int64(0)
	if original.Stages != nil {
		_, pass, err := readFinal(ctx, original, false)
		if err != nil {
			return preparedPlan{}, err
		}
		finalSeconds = pass.Seconds
	}
	if decision.PlanningSeconds == nil || *decision.PlanningSeconds < 0 ||
		*decision.PlanningSeconds >= *original.Limits.ActiveSeconds-*out.Consumption.ActiveSeconds-finalSeconds {
		return preparedPlan{}, errors.New("continuation requires known planning time and remaining active allowance")
	}
	store := planningGit{dir: filepath.Join(original.executionDir(), "delivery.git"), bare: true}
	entry, err := verifyContinuationDelivery(ctx, store, original, decision.Candidate)
	if err != nil {
		return preparedPlan{}, err
	}
	collection, collectionSHA, err := verifyContinuationCollection(original.executionDir(), original, out)
	if err != nil {
		return preparedPlan{}, err
	}
	if err := journal.checkDelivery(ctx, collection, entry); err != nil {
		return preparedPlan{}, err
	}
	destination := *original.DraftIntent
	observed, err := remote.observe(ctx, destination, draft)
	if err != nil {
		return preparedPlan{}, err
	}
	if err := observed.check(draft, destination, original.BaseID, decision.Candidate); err != nil {
		return preparedPlan{}, err
	}
	var entropy [32]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return preparedPlan{}, err
	}
	reservation := continuationReservation{
		Version: 1, ID: hex.EncodeToString(entropy[:]), OriginalHandoff: handoffDigest(original),
		PublicationSHA256: journalSHA, CollectionSHA256: collectionSHA, Base: original.BaseID, SpecCommit: original.CommitID,
		SpecEntry: entry, SpecPath: original.SpecPath, SpecSHA256: original.Approval.Binding.SHA256,
		Decision: decision, Observed: observed, TerminalSHA256: continuationDigest(out),
		Carried: planningConsumption{Corrections: out.Consumption.Corrections,
			ActiveSeconds: new(*out.Consumption.ActiveSeconds + *decision.PlanningSeconds + finalSeconds)},
	}
	jobs := filepath.Dir(dir)
	reservation.Seed = filepath.Join(jobs, "continuation-seed-"+reservation.ID)
	if err := replaceJSON(dir, continuationFile, ".continuation-", reservation, true); err != nil {
		return preparedPlan{}, err
	}
	format, err := store.objectFormat()
	if err != nil {
		return preparedPlan{}, err
	}
	seed, err := createContinuationSeed(store, reservation.Seed, format, original.branchRef(), decision.Candidate)
	if err != nil {
		return preparedPlan{}, err
	}
	job, err := createContinuationPlan(dir, original, book, seed, format, reservation.ID, reservation.digest(),
		entry, decision, reservation.Carried, "", "", false)
	if err != nil {
		return preparedPlan{}, err
	}
	reservation.Job, reservation.Prepared = job.JobID, preparedDigest(job)
	return job, replaceJSON(dir, continuationFile, ".continuation-", reservation, true)
}

func createContinuationPlan(dir string, original approvedPlan, book cookbook, seed planningGit, format, id, reservation,
	entry string, decision continuationDecision, carried planningConsumption, baseline, triage string, local bool) (preparedPlan, error) {
	brief := original.planningBrief
	brief.Limits.ValidationRepairs = original.continuationAllowance(decision, local)
	brief.PublicationAuthorized, brief.DraftIntent = false, nil
	brief.Repair = &repairInput{OriginalJob: original.JobID, Reservation: id, GitDir: seed.dir,
		Ref: original.branchRef(), Diagnostic: decision.Assignment, ReviewedContinuation: true}
	if err := errors.Join(brief.validate(), book.Config.checkManagedPlan(brief)); err != nil {
		return preparedPlan{}, err
	}
	seedBrief := brief
	seedBrief.BaseID = decision.Candidate
	if err := seed.checkRepairSnapshot(dir, seedBrief, decision.Candidate, format); err != nil {
		return preparedPlan{}, err
	}
	mode, _, _ := strings.Cut(entry, " ")
	proof := &repairProof{IntentSHA256: reservation, SpecPath: original.SpecPath,
		SpecSHA256: original.Approval.Binding.SHA256, SpecMode: mode, Appendix: original.CommitID,
		Decision: original.Approval.Decision, Carried: carried, Start: decision.Candidate, ReviewBaseline: baseline, ReviewTriage: triage}
	proof.LocalReviewRepair = local
	proof.PreDraft = local && original.hasPreDraftGrant()
	return createPlan(filepath.Dir(dir), brief, original.Setup, book, seed, format, proof)
}

func verifiedContinuationTerminal(ctx context.Context, dir string, p approvedPlan, candidate string) (jobOutcome, error) {
	if !p.Setup.hasBoundManagedRunner() || !revisionPattern.MatchString(candidate) || len(candidate) != len(p.CommitID) ||
		*p.Limits.CorrectionsPerCategory != 0 {
		return jobOutcome{}, errors.New("reviewed continuation requires an exact Managed Compose candidate with zero runtime corrections")
	}
	out, err := verifiedRepairUsage(ctx, dir, p.JobID)
	if err != nil {
		return out, err
	}
	return out, checkContinuationTerminal(p, out, candidate)
}

func checkContinuationTerminal(p approvedPlan, out jobOutcome, candidate string) error {
	wantValidation := "passed"
	if len(p.RequiredChecks) == 0 {
		wantValidation = "no_checks_required"
	}
	if out.Candidate != candidate || out.BoundaryState != "removed" ||
		out.Validation != wantValidation || (out.Outcome != ownerFindingsOutcome && out.Outcome != "reviews_complete_no_findings") ||
		*out.ValidationCorrections != 0 || out.Resolution != nil || len(out.Reviews) != len(reviewPasses) {
		return errors.New("continuation requires exact validated and completely reviewed candidate, reconciled usage and confirmed removal")
	}
	for i, pass := range reviewPasses {
		r := out.Reviews[i]
		if r.Pass != pass || r.Report == nil || r.Report.Pass != pass || r.Report.Candidate != candidate ||
			r.Report.Coverage != "complete" || len(r.Report.Gaps) != 0 || !proposalDigest.MatchString(r.EvidenceSHA256) {
			return errors.New("continuation review evidence is incomplete or changed")
		}
	}
	return nil
}

func (d continuationDecision) verifyAssignment(dir string, p approvedPlan) error {
	if p.successor {
		dir = p.executionDir()
	}
	assignment := repairInput{OriginalJob: p.JobID, Reservation: strings.Repeat("0", 64), Ref: p.branchRef(),
		GitDir: filepath.Join(dir, "delivery.git"), Diagnostic: d.Assignment, ReviewedContinuation: true}
	if err := assignment.validate(false); err != nil {
		return err
	}
	if !nonblank(d.Decision) || !nonblank(d.Requirement) || !nonblank(d.ScopeReason) {
		return errors.New("record the explicit Lead repair decision, approved requirement and in-scope reason")
	}
	return nil
}

func (d continuationDecision) verifyFinding(ctx context.Context, dir string, p approvedPlan, out jobOutcome) error {
	if err := d.verifyAssignment(dir, p); err != nil {
		return err
	}
	if d.AutomaticReviewRepair && out.Outcome != ownerFindingsOutcome {
		return errors.New("automatic review repair requires verified original review findings")
	}
	if out.Outcome == ownerFindingsOutcome {
		if len(d.Findings) == 0 || len(d.Findings) > 3 || d.AcceptanceSHA256 != "" {
			return errors.New("explicitly select one to three verified open review findings")
		}
		selected := make(map[[2]string]bool)
		for _, f := range d.Findings {
			key := [2]string{f.Pass, fmt.Sprint(f.Finding)}
			if selected[key] {
				return errors.New("duplicate selected finding")
			}
			selected[key] = true
			matched := false
			for _, review := range out.Reviews {
				if review.Pass == f.Pass && review.EvidenceSHA256 == f.ReportSHA256 &&
					f.Finding >= 0 && f.Finding < len(review.Report.Findings) &&
					reflect.DeepEqual(review.Report.Findings[f.Finding].Location, f.Location) {
					matched = true
				}
			}
			if !matched {
				return errors.New("selected finding does not match the exact verified review")
			}
		}
		return nil
	}
	data, err := readBoundedJobFile(dir, "lead-acceptance-finding.json", true)
	var a continuationAcceptance
	if len(d.Findings) != 0 || err != nil || digestBytes(data) != d.AcceptanceSHA256 ||
		json.Unmarshal(data, &a) != nil || a.Candidate != out.Candidate ||
		!nonblank(a.Finding.Observation) || !nonblank(a.Finding.Impact) {
		return errors.New("finding-free reviews require substantive private Lead acceptance evidence at the exact candidate")
	}
	if a.Finding.Location.Kind != "source" && a.Finding.Location.Kind != "requirement" {
		return errors.New("Lead acceptance finding must identify an exact source or requirement location")
	}
	req := jobRequest{jobBinding: p.binding(), Review: &reviewDispatch{Candidate: out.Candidate}}
	return a.Finding.Location.check(ctx, filepath.Join(p.executionDir(), "delivery.git"), req, nil, make(map[[2]string]bool), 0)
}

func createContinuationSeed(source planningGit, path, format, ref, head string) (planningGit, error) {
	seed := planningGit{dir: path, bare: true}
	if err := os.Mkdir(path, 0700); err != nil {
		return seed, err
	}
	if _, err := seed.output("init", "--bare", "--template=", "--object-format="+format); err != nil {
		return seed, err
	}
	pack, err := os.CreateTemp(path, ".snapshot-")
	if err != nil {
		return seed, err
	}
	defer pack.Close()
	defer os.Remove(pack.Name())
	if err := source.run(strings.NewReader(head+"\n"), pack, nil, "pack-objects", "--stdout", "--revs"); err != nil {
		return seed, err
	}
	if _, err := pack.Seek(0, io.SeekStart); err != nil {
		return seed, err
	}
	if err := seed.run(pack, io.Discard, nil, "index-pack", "--stdin"); err != nil {
		return seed, err
	}
	for _, args := range [][]string{{"update-ref", ref, head}, {"symbolic-ref", "HEAD", ref},
		{"fsck", "--strict", "--full", "--no-reflogs", "--no-dangling", head}} {
		if _, err := seed.output(args...); err != nil {
			return seed, err
		}
	}
	return seed, nil
}

func (p approvedPlan) verifyContinuationBinding(dispatch bool) error {
	if p.isLocalReviewRepair() {
		if dispatch {
			return p.verifyLocalContinuation(localDispatch)
		}
		return p.verifyLocalContinuation(localFirstSeal)
	}
	if p.RepairProof.ReviewBaseline != "" {
		ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
		defer cancel()
		return p.verifyRoundBinding(ctx, dispatch, roundDispatchRemote)
	}
	dir, unlock, err := lockJob(p.Repair.OriginalJob)
	if err != nil {
		return err
	}
	defer unlock()
	original, err := readSealedJob(dir)
	if err != nil {
		return err
	}
	if err := errors.Join(checkContinuationTemps(dir), requireAbsent(dir, repairRecordFile)); err != nil {
		return err
	}
	r, err := readLegacyContinuation(dir)
	if err != nil {
		return err
	}
	if p.stageDigest() != original.stageDigest() || p.Limits.ValidationRepairs != original.continuationAllowance(r.Decision, false) || r.Version != 1 || r.ID != p.Repair.Reservation || r.Job != p.JobID || r.Prepared != preparedDigest(p.preparedPlan) ||
		r.OriginalHandoff != handoffDigest(original) || r.digest() != p.RepairProof.IntentSHA256 ||
		r.SpecCommit != p.CommitID || r.Base != p.BaseID || r.Decision.Candidate != p.RepairProof.Start ||
		r.Decision.Assignment != p.Repair.Diagnostic || r.Seed != p.Repair.GitDir {
		return errors.New("continuation differs from the durable original reservation")
	}
	if r.Claim != "" || r.Closed != nil {
		return errors.New("the reviewed continuation slot is already spent")
	}
	journal, _, sha, err := readOriginalDraft(dir, original, r.Decision.Candidate)
	if err != nil || sha != r.PublicationSHA256 {
		return errors.Join(err, errors.New("original publication record changed"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	original, err = selectedPlan(original)
	if err != nil {
		return err
	}
	out, err := verifiedContinuationTerminal(ctx, original.executionDir(), original, r.Decision.Candidate)
	if err != nil || continuationDigest(out) != r.TerminalSHA256 {
		return errors.Join(err, errors.New("original terminal evidence changed"))
	}
	collection, collectionSHA, err := verifyContinuationCollection(original.executionDir(), original, out)
	if err != nil || collectionSHA != r.CollectionSHA256 {
		return errors.Join(err, errors.New("original collection evidence changed"))
	}
	if err := r.Decision.verifyFinding(ctx, dir, original, out); err != nil {
		return err
	}
	store := planningGit{dir: filepath.Join(original.executionDir(), "delivery.git"), bare: true}
	entry, err := verifyContinuationDelivery(ctx, store, original, r.Decision.Candidate)
	if err != nil || entry != r.SpecEntry {
		return errors.Join(err, errors.New("original delivery changed"))
	}
	if err := journal.checkDelivery(ctx, collection, entry); err != nil {
		return err
	}
	if err := p.verifyOneOffSeed(dir, r); err != nil {
		return err
	}
	if !dispatch {
		return nil
	}
	r.Claim = handoffDigest(p)
	return replaceJSON(dir, continuationFile, ".continuation-", r, true)
}

type continuationClosure struct {
	Local                 *localContinuationClosureView `json:"local,omitempty"`
	Revision              string                        `json:"candidate,omitempty"`
	Round                 *roundClosureView             `json:"round,omitempty"`
	HandoffSHA256         string                        `json:"handoff_sha256"`
	TerminalSHA256        string                        `json:"terminal_sha256"`
	Outcome               string                        `json:"outcome"`
	Boundary              string                        `json:"boundary"`
	Consumption           planningConsumption           `json:"consumption"`
	ValidationCorrections int                           `json:"validation_corrections"`
	ReviewCorrections     int64                         `json:"review_corrections"`
}

func (p approvedPlan) verifyRecordedContinuationClaim() error {
	dir := filepath.Join(filepath.Dir(p.directory()), p.Repair.OriginalJob)
	if p.isLocalReviewRepair() {
		r, err := p.readClaimedLocalRepair(dir)
		if err != nil {
			return err
		}
		if err := p.checkApproval(p.Approval); err != nil {
			return err
		}
		if r.Local.PreDraft != nil {
			original, err := readSealedJob(dir)
			if err != nil {
				return err
			}
			return r.Local.PreDraft.verifyGrant(dir, original, r.Decision)
		}
		return nil
	}
	if p.RepairProof.ReviewBaseline != "" {
		c, attempts, err := readContinuationRounds(dir)
		if err != nil {
			return err
		}
		for _, a := range attempts {
			if a.claim != "" && a.binds(p, c.Origin) {
				return nil
			}
		}
		return errors.New("automatic repair lacks its exact durable claim")
	}
	r, err := p.readOneOffClaim(dir)
	if err != nil {
		return err
	}
	if r.ID != p.Repair.Reservation || r.Job != p.JobID ||
		r.Prepared != preparedDigest(p.preparedPlan) || r.digest() != p.RepairProof.IntentSHA256 ||
		r.Claim != handoffDigest(p) {
		return errors.New("continued implementation lacks its original exact durable claim")
	}
	return nil
}

func continuationClosedOutcome(ctx context.Context, dir string, p approvedPlan) (continuationClosure, error) {
	out, err := verifiedRepairUsage(ctx, dir, p.JobID)
	if err != nil {
		return continuationClosure{}, err
	}
	return continuationClosureForOutcome(p, out)
}

func continuationClosureForOutcome(p approvedPlan, out jobOutcome) (continuationClosure, error) {
	if *out.ValidationCorrections != 0 || out.Resolution != nil ||
		*out.Consumption.Corrections != *p.Approval.Consumption.Corrections ||
		*out.Consumption.ActiveSeconds < *p.Approval.Consumption.ActiveSeconds ||
		*out.Consumption.ActiveSeconds > *p.Limits.ActiveSeconds {
		return continuationClosure{}, errors.New("continuation requires a known terminal disposition and reconciled cumulative usage")
	}
	return continuationClosure{
		HandoffSHA256: handoffDigest(p), TerminalSHA256: continuationDigest(out), Outcome: out.Outcome,
		Boundary: out.BoundaryState, Consumption: *out.Consumption,
	}, nil
}

func closeContinuation(ctx context.Context, id string) (continuationClosure, error) {
	return closeContinuationWithInspection(ctx, id, nil)
}

func closeContinuationWithInspection(ctx context.Context, id string, inspection *roundInspection) (continuationClosure, error) {
	return closeContinuationInput(ctx, id, inspection, nil)
}

func closeContinuationInput(ctx context.Context, id string, inspection *roundInspection, raw []byte) (continuationClosure, error) {
	dir, unlock, err := lockJob(id)
	if err != nil {
		return continuationClosure{}, err
	}
	defer unlock()
	p, err := readSealedJob(dir)
	if err != nil {
		return continuationClosure{}, err
	}
	if !p.isContinuation() {
		return continuationClosure{}, errors.New("job is not a Managed Compose reviewed continuation")
	}
	originalDir, release, err := lockJob(p.Repair.OriginalJob)
	if err != nil {
		return continuationClosure{}, err
	}
	defer release()
	if err := checkContinuationTemps(originalDir); err != nil {
		return continuationClosure{}, err
	}
	if err := p.verifyRecordedContinuationClaim(); err != nil {
		return continuationClosure{}, err
	}
	if p.RepairProof.ReviewBaseline != "" {
		return closeContinuationRound(ctx, originalDir, p, inspection)
	}
	if p.isLocalReviewRepair() {
		if raw != nil {
			if err := json.Unmarshal(raw, new(privateFindingFields)); err != nil {
				return continuationClosure{}, err
			}
		}
		return closeLocalContinuation(ctx, originalDir, p, inspection)
	}
	if inspection != nil {
		return continuationClosure{}, errors.New("inspection requires a version 2 automatic repair round")
	}
	closed, err := continuationClosedOutcome(ctx, dir, p)
	if err != nil {
		return closed, err
	}
	r, err := readLegacyContinuation(originalDir)
	if err != nil {
		return closed, err
	}
	if r.Closed != nil {
		if !reflect.DeepEqual(*r.Closed, closed) {
			return closed, errors.New("terminal continuation disposition changed after closure")
		}
		return closed, nil
	}
	r.Closed = &closed
	return closed, replaceJSON(originalDir, continuationFile, ".continuation-", r, true)
}

func (p approvedPlan) verifyOneOffSeed(dir string, r continuationReservation) error {
	if r.Seed != p.Repair.GitDir || p.Stages != nil && r.Seed != filepath.Join(filepath.Dir(dir), "continuation-seed-"+r.ID) {
		return errors.New("continuation seed changed")
	}
	seedBrief := p.planningBrief
	seedBrief.BaseID = r.Decision.Candidate
	seed := planningGit{dir: r.Seed, bare: true}
	format := composeObjectFormat(r.Decision.Candidate)
	if err := seed.checkRepairSnapshot(dir, seedBrief, r.Decision.Candidate, format); err != nil {
		return err
	}
	if _, err := seed.output("fsck", "--strict", "--full", "--no-reflogs", "--no-dangling", r.Decision.Candidate); err != nil {
		return err
	}
	return nil
}
