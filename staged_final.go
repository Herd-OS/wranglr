package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"time"
)

type finalIntent struct {
	Version                                                int
	Handoff, Stages, Revision, Bundle, Terminal, Selection string
	Cleanup                                                bool
	Seconds                                                int64
}

type finalStageResult struct {
	Intent, Receipt, Process, Outcome string
	Seconds                           int64
}

func (p approvedPlan) finalDir(cleanup bool) string {
	name := finalStageName(cleanup)
	return filepath.Join(p.executionDir(), name, p.JobID)
}

// Keep consumption evidence outside the disposable checker tree. A partial
// write, or either side surviving alone, is an unresolved attempt.
func finalStageName(cleanup bool) string {
	if cleanup {
		return "cleanup-validation"
	}
	return "final-validation"
}

func finalStarted(dir string, cleanup bool) bool {
	name := finalStageName(cleanup)
	return requireAbsent(dir, name) != nil || requireAbsent(dir, name+".launch") != nil || requireAbsent(dir, name+".settled") != nil
}

func pinFinal(dir, name, digest string) error {
	data, err := json.Marshal(digest)
	if err != nil {
		return err
	}
	if err := writeSyncedFile(filepath.Join(dir, name), data); err != nil {
		return err
	}
	return syncDirectory(dir)
}

func (f finalIntent) launchDigest(p approvedPlan) string {
	return continuationDigest(struct {
		Successor bool
		Intent    finalIntent
	}{p.successor, f})
}

func (f finalIntent) checkLaunch(p approvedPlan) error {
	if finalStarted(p.executionDir(), !f.Cleanup) {
		return errors.New("conflicting final validation stages")
	}
	dir := p.finalDir(f.Cleanup)
	for _, path := range []string{filepath.Dir(dir), dir} {
		if info, err := os.Lstat(path); err != nil || !info.IsDir() {
			return errors.New("missing or indirect final validation directory")
		}
	}
	var saved finalIntent
	if err := readJobJSON(dir, "intent.json", &saved); err != nil || saved != f {
		return errors.New("final validation intent changed")
	}
	return verifyLocalPin(p.executionDir(), finalStageName(f.Cleanup)+".launch", f.launchDigest(p), true)
}

func (f finalIntent) request(p approvedPlan) jobRequest {
	dir := p.finalDir(f.Cleanup)
	evidence := filepath.Join(dir, "evidence")
	return jobRequest{Version: jobAgreement, jobBinding: p.binding(), Mode: finalMode, EvidenceDir: evidence, ArtifactDir: filepath.Join(evidence, "collect"), Bundle: filepath.Join(dir, "candidate.bundle"), Implementation: &implementationDispatch{Head: f.Revision, StagesSHA256: p.stageDigest(), Checks: &p.Stages.Final, CheckSeconds: &f.Seconds}}
}

func finalBundle(ctx context.Context, dir string) (string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	file, err := implementationFile(ctx, root, "candidate.bundle")
	return file.SHA256, err
}

func (f finalIntent) verify(ctx context.Context, p approvedPlan) error {
	if f.Version != 1 || p.Stages == nil || f.Handoff != handoffDigest(p) || f.Stages != p.stageDigest() || !revisionPattern.MatchString(f.Revision) || !proposalDigest.MatchString(f.Selection) || !proposalDigest.MatchString(f.Terminal) || f.Seconds <= 0 || f.Seconds > *p.Limits.ActiveSeconds {
		return errors.New("invalid final validation reservation")
	}
	if err := f.checkLaunch(p); err != nil {
		return err
	}
	dir := p.finalDir(f.Cleanup)
	digest, err := finalBundle(ctx, dir)
	if err != nil || digest != f.Bundle {
		return errors.New("final candidate bundle changed")
	}
	var record jobExecution
	if err := readJobJSON(p.executionDir(), jobRecordFile, &record); err != nil {
		return err
	}
	if record.Implementation == nil || record.Implementation.StagesSHA256 != f.Stages || record.Implementation.HandoffSHA256 != f.Handoff {
		return errors.New("final validation lacks the sealed writer")
	}
	book, err := record.verifyFrozenCookbook(false, boundedInputs(ctx))
	if err != nil {
		return err
	}
	if err := p.checkStages(book.Config); err != nil {
		return err
	}
	if f.Cleanup {
		return f.verifyCleanup(ctx, p)
	}
	out, err := verifiedContinuationTerminal(ctx, p.executionDir(), p, f.Revision)
	if err != nil || continuationDigest(out) != f.Terminal || out.RemainingSeconds == nil || f.Seconds > *out.RemainingSeconds {
		return errors.Join(err, errors.New("final validation requires the exact reviewed terminal and remaining budget"))
	}
	if p.isLocalReviewRepair() && p.RepairProof.PreDraft {
		original := filepath.Join(filepath.Dir(p.executionDir()), p.Repair.OriginalJob)
		var pending pendingInspection
		if err := readJobJSON(original, pendingInspectionFile, &pending); err != nil || verifyLocalPin(original, pendingPin, f.Selection, true) != nil || pending.Inspection != continuationDigest(pending.Request) || continuationDigest(pending) != f.Selection || pending.Revision != f.Revision || pending.Terminal != f.Terminal || pending.Child != f.Handoff || pending.Stages != f.Stages || pending.Seconds != f.Seconds {
			return errors.New("pending final inspection changed")
		}
	} else {
		collection, _, err := verifyCollectionReceipt(p.executionDir(), p, out, !p.isContinuation())
		if err != nil {
			return err
		}
		if collection.Nonblocking != nil {
			if err := collection.replayNonblocking(ctx, p.executionDir(), p, out); err != nil {
				return err
			}
		}
		selection := continuationDigest(collection)
		seconds := *out.RemainingSeconds
		if p.binding().ReviewBaseline != "" {
			original := filepath.Join(filepath.Dir(p.directory()), p.Repair.OriginalJob)
			chain, attempts, err := readContinuationRounds(original)
			if err != nil || len(attempts) == 0 {
				return errors.Join(err, errors.New("missing final round"))
			}
			a := attempts[len(attempts)-1]
			inspection := a.inspection
			if p.successor {
				var successor correctedInspection
				if err := readJobJSON(p.executionDir(), correctedInspectionFile, &successor); err != nil || successor.verifyPins(p) != nil || successor.Previous != chain.tip() {
					return errors.New("changed corrected inspection")
				}
				inspection = &successor.Inspection
			}
			if !a.binds(p, chain.Origin) || inspection == nil || inspection.Decision != roundAccept || inspection.Candidate != f.Revision || inspection.PlanningSeconds == nil || *inspection.PlanningSeconds < 0 {
				return errors.New("invalid terminal round inspection")
			}
			seconds -= *inspection.PlanningSeconds
			selection = roundFinalSelection(collection, inspection)
		}
		if seconds != f.Seconds || selection != f.Selection {
			return errors.Join(err, errors.New("selected final collection changed"))
		}
	}
	return nil
}

func roundFinalSelection(c continuationCollection, i *roundInspection) string {
	return continuationDigest([]string{continuationDigest(c), continuationDigest(i)})
}

func (f finalIntent) verifyCleanup(ctx context.Context, p approvedPlan) error {
	var j publicationJournal
	dir := p.executionDir()
	if err := readJobJSON(dir, publicationFile, &j); err != nil || len(j.Effects) < 2 || len(j.Effects) > 3 || j.Prepared == nil || j.Prepared.Final != f.Revision || j.Prepared.Binding != f.Selection {
		return errors.New("missing bound cleanup preparation")
	}
	if p.DraftIntent == nil || j.Effects[0].Intent.Kind != "push" || j.Effects[1].Intent.Kind != "create" || j.Effects[1].Disposition == nil {
		return errors.New("invalid cleanup history")
	}
	if err := j.verifyCleanupRecord(); err != nil {
		return err
	}
	pair := publicationJournal{Effects: j.Effects[:2]}
	if _, _, _, err := pair.confirmedPair(p, j.Prepared.Parent, continuationDigest(pair)); err != nil {
		return err
	}
	r, err := readOneOffContinuation(dir)
	if err != nil || r.Local == nil || r.Local.Final == nil {
		return errors.New("missing parent acceptance")
	}
	child, err := readSealedJob(filepath.Join(filepath.Dir(dir), r.Job))
	if err != nil {
		return err
	}
	parent, pass, err := readFinal(ctx, child, false)
	if err != nil || parent.Terminal != f.Terminal || parent.Revision != j.Prepared.Parent || parent.Seconds-pass.Seconds != f.Seconds || continuationDigest(pass) != r.Local.Final.Pass {
		return errors.Join(err, errors.New("cleanup parent or budget changed"))
	}
	store := planningGit{dir: filepath.Join(dir, "delivery.git"), bare: true}
	return store.verifyCleanup(p, j.Prepared.Parent, f.Revision, j.Effects[0].Intent.SpecEntry)
}

func (f finalIntent) inspect(ctx context.Context, p approvedPlan) (finalStageResult, error) {
	var result finalStageResult
	if err := f.verify(ctx, p); err != nil {
		return result, err
	}
	req := f.request(p)
	dir := req.ArtifactDir
	var saved jobRequest
	var status jobProcessStatus
	var receipt finalChecksReceipt
	var owner composeOwner
	if err := errors.Join(readImplementationJSON(dir, "invocation.json", &saved), readImplementationJSON(dir, "exit.json", &status), readImplementationJSON(dir, "collected.json", &receipt), readJobJSON(filepath.Join(filepath.Dir(req.EvidenceDir), "compose-owner"), composeJournal, &owner), syncImplementationInventory(dir, "collect", req, true)); err != nil {
		return result, err
	}
	if !reflect.DeepEqual(saved, req) || !status.successful() || status.WallMilliseconds > 1000*f.Seconds || receipt.Intent != continuationDigest(f) || receipt.Elapsed <= 0 || receipt.Elapsed > status.WallMilliseconds || len(receipt.Checks) == 0 || len(receipt.Checks) > len(p.Stages.Final) {
		return result, errors.New("final checker execution differs from its reservation")
	}
	if owner.Binding != p.JobID || !owner.Permanent || owner.Daemon == "" || owner.Nonce == "" || owner.Name != composeOwnerName(req.EvidenceDir, owner.Nonce) || owner.Container != (composeClaim{}) || owner.Network != (composeClaim{}) || owner.Volume != (composeClaim{}) || !owner.Claims[finalMode] || len(owner.Claims) != 1 || continuationDigest(owner) != receipt.Owner {
		return result, errors.New("final checker cleanup is unconfirmed")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return result, err
	}
	defer root.Close()
	outcome := "passed"
	for i, r := range receipt.Checks {
		check := p.Stages.Final[i]
		if outcome != "passed" || r.Name != check.Name || !reflect.DeepEqual(r.Argv, check.Argv) || !r.InputsVerified || r.Revision != f.Revision {
			return result, errors.New("invalid ordered final receipt")
		}
		outcome, err = verifyImplementationCheck(ctx, root, i, check, r)
		if err != nil {
			return result, err
		}
	}
	for i := len(receipt.Checks); i < len(p.Stages.Final); i++ {
		if err := errors.Join(requireAbsent(dir, implementationLog(i, "stdout")), requireAbsent(dir, implementationLog(i, "stderr"))); err != nil {
			return result, errors.New("unexpected streams after final check termination")
		}
	}
	if outcome == "passed" && len(receipt.Checks) != len(p.Stages.Final) {
		return result, errors.New("incomplete final check list")
	}
	process, err := implementationEvidenceDigest(ctx, dir, "invocation.json", "exit.json", "stdout", "stderr")
	if err != nil {
		return result, err
	}
	return finalStageResult{receipt.Intent, continuationDigest(receipt), process, outcome, (status.WallMilliseconds + 999) / 1000}, nil
}

func readFinalResult(ctx context.Context, p approvedPlan, cleanup bool) (finalIntent, finalStageResult, error) {
	var f finalIntent
	var result finalStageResult
	dir := p.finalDir(cleanup)
	if err := errors.Join(readJobJSON(dir, "intent.json", &f), readJobJSON(dir, "result.json", &result)); err != nil {
		return f, result, err
	}
	actual, err := f.inspect(ctx, p)
	if err != nil || f.Cleanup != cleanup || actual != result {
		return f, result, errors.Join(err, errors.New("stale final validation evidence"))
	}
	if err := verifyLocalPin(p.executionDir(), finalStageName(cleanup)+".settled", continuationDigest(result), true); err != nil {
		return f, result, err
	}
	return f, result, nil
}

func readFinal(ctx context.Context, p approvedPlan, cleanup bool) (finalIntent, finalStageResult, error) {
	f, result, err := readFinalResult(ctx, p, cleanup)
	if err != nil {
		return f, result, err
	}
	if result.Outcome != "passed" {
		return f, result, fmt.Errorf("final validation at %s stopped (%s)", f.Revision, result.Outcome)
	}
	return f, result, nil
}

type stageParent struct{}

func metadataContext(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithValue(parent, stageParent{}, parent), operationTimeout)
}
func checkerParent(ctx context.Context) context.Context {
	if p, ok := ctx.Value(stageParent{}).(context.Context); ok {
		return p
	}
	return ctx
}

func ensureFinal(ctx context.Context, p approvedPlan, store, head, terminal, selection string, seconds int64, cleanup, launch bool) (string, error) {
	if p.Stages == nil {
		return "", nil
	}
	if seconds <= 0 {
		return "", errors.New("no remaining final validation time")
	}
	dir := p.finalDir(cleanup)
	f := finalIntent{1, handoffDigest(p), p.stageDigest(), head, "", terminal, selection, cleanup, seconds}
	if launch && !finalStarted(p.executionDir(), cleanup) && !finalStarted(p.executionDir(), !cleanup) {
		var record jobExecution
		if err := readJobJSON(p.executionDir(), jobRecordFile, &record); err != nil {
			return "", err
		}
		book, err := record.verifyFrozenCookbook(false, boundedInputs(ctx))
		if err != nil {
			return "", err
		}
		if err := p.checkStages(book.Config); err != nil {
			return "", err
		}
		if err := os.Mkdir(filepath.Dir(dir), 0700); err != nil {
			return "", err
		}
		if err := os.Mkdir(dir, 0700); err != nil {
			return "", err
		}
		if err := boundedImplementationGit(ctx, store, io.Discard, "bundle", "create", filepath.Join(dir, "candidate.bundle"), p.branchRef()); err != nil {
			return "", err
		}
		f.Bundle, err = finalBundle(ctx, dir)
		if err != nil {
			return "", err
		}
		if err := replaceJSON(dir, "intent.json", ".final-", f, true); err != nil {
			return "", err
		}
		if err := pinFinal(p.executionDir(), finalStageName(cleanup)+".launch", f.launchDigest(p)); err != nil {
			return "", err
		}
		if err := f.verify(ctx, p); err != nil {
			return "", err
		}
		req := f.request(p)
		budget := time.Duration(seconds) * time.Second
		check, cancel := context.WithTimeout(checkerParent(ctx), budget)
		_, status, err := book.invokeJobOperation(check, recipeOperation{"collect", book.Config.Collect}, budget, req, req.ArtifactDir)
		cancel()
		if err != nil || !status.persisted || !status.successful() {
			return "", errors.Join(err, errors.New("final checker launch or removal unresolved"))
		}
		fresh, stop := metadataContext(checkerParent(ctx))
		defer stop()
		ctx = fresh
		result, err := f.inspect(ctx, p)
		if err != nil {
			return "", err
		}
		if err := replaceJSON(dir, "result.json", ".final-", result, true); err != nil {
			return "", err
		}
		if err := pinFinal(p.executionDir(), finalStageName(cleanup)+".settled", continuationDigest(result)); err != nil {
			return "", err
		}
		if result.Outcome == "check_failed" && !cleanup && !p.successor && p.Limits.ValidationRepairs == grantRepair {
			return "", errors.Join(fmt.Errorf("final check failed at %s", head), launchFinalRepair(checkerParent(ctx), p))
		}
	}
	saved, result, err := readFinal(ctx, p, cleanup)
	if err != nil {
		return "", err
	}
	f.Bundle = saved.Bundle
	if saved != f {
		return "", errors.New("final pass belongs to another selection")
	}
	return continuationDigest(result), nil
}

func deliveryFinal(ctx context.Context, p approvedPlan, out jobOutcome, collection continuationCollection) (string, error) {
	if p.Stages == nil {
		return "", nil
	}
	if out.RemainingSeconds == nil {
		return "", errors.New("unknown final budget")
	}
	return ensureFinal(ctx, p, collection.Result.DeliveryGitDir, out.Candidate, continuationDigest(out), continuationDigest(collection), *out.RemainingSeconds, false, true)
}

// Reopen the selected local artifacts after remote observation, before
// committing an effect intent. Historical checks never launch a process.
func publicationPass(ctx context.Context, p approvedPlan, i publicationIntent, live bool) (string, error) {
	if p.Stages == nil {
		return "", nil
	}
	selected := p
	var repair continuationReservation
	var err error
	if i.Continuation != nil {
		if !filepath.IsLocal(i.Continuation.NewJob) || filepath.Base(i.Continuation.NewJob) != i.Continuation.NewJob {
			return "", errors.New("invalid continuation job")
		}
		selected, err = readSealedJob(filepath.Join(filepath.Dir(p.directory()), i.Continuation.NewJob))
		if err != nil || handoffDigest(selected) != i.Continuation.NewHandoffSHA256 {
			return "", errors.New("continuation handoff changed")
		}
	} else if i.Finalization != nil && i.Kind != "cleanup" {
		repair, err = readOneOffContinuation(p.directory())
		if err != nil || repair.Local == nil || repair.Local.Final == nil || repair.Local.Inspection == nil || repair.Local.Inspection.Decision != roundAccept || continuationDigest(repair) != i.Finalization.Repair {
			return "", errors.New("missing joined private acceptance")
		}
		selected, err = readSealedJob(filepath.Join(filepath.Dir(p.directory()), repair.Job))
		if err != nil || repair.Claim != handoffDigest(selected) {
			return "", errors.New("private handoff changed")
		}
	}
	if selected, err = selectedPlan(selected); err != nil {
		return "", err
	}
	if selected.stageDigest() != p.stageDigest() {
		return "", errors.New("inherited validation stages changed")
	}
	f, result, err := readFinal(ctx, selected, i.Kind == "cleanup")
	if err != nil {
		return "", err
	}
	pass := continuationDigest(result)
	if f.Revision != i.New || repair.Local != nil && (repair.Local.Final.Pass != pass || repair.Local.Final.Pending != f.Selection) {
		return "", errors.New("different candidate or pending inspection")
	}
	if live {
		store := planningGit{dir: filepath.Join(selected.executionDir(), "delivery.git"), bare: true}
		if repair.Local != nil {
			store.dir = filepath.Join(p.directory(), "delivery.git")
			var receipt continuationCollection
			var pending pendingInspection
			if err := errors.Join(readJobJSON(store.dir, continuationCollectionFile, &receipt), readJobJSON(p.directory(), pendingInspectionFile, &pending), verifyLocalPin(p.directory(), preDraftCollectionPin, i.Finalization.Receipt, true)); err != nil || continuationDigest(receipt) != i.Finalization.Receipt || continuationDigest(pending) != f.Selection || pending.Inspection != continuationDigest(repair.Local.Inspection) {
				return "", errors.Join(err, errors.New("private delivery or inspection changed"))
			}
		}
		if i.Kind == "cleanup" {
			if err := store.requireFinal(p, i.Old, i.New, i.SpecEntry); err != nil {
				return "", err
			}
		} else if entry, err := verifyContinuationDelivery(ctx, store, selected, i.New); err != nil || entry != i.SpecEntry {
			return "", errors.Join(err, errors.New("selected delivery changed"))
		}
	}
	return pass, nil
}

func (j publicationJournal) checkFinalHistory(p approvedPlan) error {
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	for _, e := range j.Effects {
		pass, err := publicationPass(ctx, p, e.Intent, false)
		if err != nil || pass != e.Final {
			return errors.Join(err, errors.New("publication history lacks its final receipt"))
		}
	}
	return nil
}

func reportFinalStatus(ctx context.Context, dir string, out *jobOutcome) error {
	if out.Focused == "" {
		return nil
	}
	p, err := readSealedJob(dir)
	if err != nil {
		return err
	}
	cleanup := finalStarted(dir, true)
	if !cleanup && !finalStarted(dir, false) {
		return nil
	}
	f, result, err := readFinalResult(ctx, p, cleanup)
	if err != nil {
		out.Final = "unresolved"
		out.ReservedSeconds = f.Seconds
		out.RemainingSeconds = nil
		return err
	}
	out.Final = result.Outcome
	if out.RemainingSeconds != nil && out.Consumption != nil && out.Consumption.ActiveSeconds != nil {
		spent := *out.RemainingSeconds - f.Seconds + result.Seconds
		*out.RemainingSeconds -= spent
		*out.Consumption.ActiveSeconds += spent
	}
	return nil
}

// A killed checker can leave resources even though the writer has already
// been removed. Fence only its own owner. A stop never settles a disputed
// reservation or synthesizes a result.
func stopFinalChecker(ctx context.Context, dir string) error {
	for _, cleanup := range []bool{false, true} {
		if !finalStarted(dir, cleanup) {
			continue
		}
		p, err := readSealedJob(dir)
		if err != nil {
			return err
		}
		stage := p.finalDir(cleanup)
		var f finalIntent
		if err := readJobJSON(stage, "intent.json", &f); err != nil || p.Stages == nil || f.Handoff != handoffDigest(p) || f.Stages != p.stageDigest() || f.Cleanup != cleanup || f.checkLaunch(p) != nil {
			return errors.New("cannot identify interrupted checker")
		}
		req := f.request(p)
		var owner composeOwner
		if err := readJobJSON(filepath.Join(stage, "compose-owner"), composeJournal, &owner); err != nil || owner.Binding != p.JobID || owner.Nonce == "" || owner.Name != composeOwnerName(req.EvidenceDir, owner.Nonce) || !owner.Claims[finalMode] || len(owner.Claims) != 1 {
			return errors.New("cannot verify interrupted checker ownership")
		}
		if owner.Permanent && owner.Container == (composeClaim{}) && owner.Network == (composeClaim{}) && owner.Volume == (composeClaim{}) {
			continue
		}
		var record jobExecution
		if err := readJobJSON(dir, jobRecordFile, &record); err != nil {
			return err
		}
		if record.Binding != p.binding() || record.Implementation == nil || record.Implementation.HandoffSHA256 != f.Handoff {
			return errors.New("checker handoff changed")
		}
		book, err := record.verifyFrozenCookbook(true, boundedInputs(ctx))
		if err != nil {
			return err
		}
		record.EvidenceDir = req.EvidenceDir
		previous, err := record.readCleanup(stage)
		if err != nil {
			return err
		}
		if err := record.destroyJob(ctx, stage, book, nextStopEvidence(), previous); err != nil {
			return err
		}
	}
	return nil
}

// Called with the publication locks held. Reconstruct the authorization
// from disk after observation, including the previous effects and their passes.
func (j publicationJournal) reopenSelection(ctx context.Context, p approvedPlan, i publicationIntent) error {
	dir := p.directory()
	if err := errors.Join(checkContinuationTemps(dir), requireAbsent(dir, publicationBlockerFile), requireAbsent(dir, managedDraftStopSummaryFile), modernDraftGrant(dir, p, draftInitialPush, draftCreate)); err != nil {
		return err
	}
	var raw []byte
	if len(j.Effects) == 0 {
		if err := requireAbsent(dir, publicationFile); err != nil {
			return err
		}
	} else {
		var saved publicationJournal
		var err error
		raw, err = readBoundedJobFile(dir, publicationFile, true)
		if err != nil || decodeJobJSONWithKeys(raw, &saved, true) != nil || continuationDigest(saved) != continuationDigest(j) {
			return errors.New("publication journal changed after selection")
		}
		// The continuation selectors authenticate the confirmed pair below.
		if i.Continuation == nil {
			if err := saved.checkFinalHistory(p); err != nil {
				return err
			}
		}
	}
	if c := i.Continuation; c != nil {
		if !validRoundJob(c.NewJob) || c.Inspection.NewJob != c.NewJob || c.Inspection.OriginalJob != p.JobID {
			return errors.New("invalid continuation selection")
		}
		selectUpdate := selectOneOffUpdate
		if c.RoundTip != "" {
			selectUpdate = selectRoundUpdate
		}
		u, err := selectUpdate(ctx, dir, filepath.Join(filepath.Dir(dir), c.NewJob), p, c.Inspection)
		if err != nil {
			return err
		}
		u.intent.Before = i.Before
		if continuationDigest(u.intent) != continuationDigest(i) || continuationDigest(u.journal) != continuationDigest(j) {
			return errors.New("selected continuation changed")
		}
		return nil
	}
	// Cleanup already replays the full published repair after observation.
	if i.Kind == "cleanup" {
		return modernDraftGrant(dir, p, draftFastForward)
	}
	if err := checkRoundEventPins(dir, nil); err != nil {
		return err
	}
	if b := i.Finalization; b != nil {
		if err := modernDraftGrant(dir, p, draftFastForward); err != nil {
			return err
		}
		var history *verifiedDraftHistory
		if i.Kind == "create" {
			history = &verifiedDraftHistory{digestBytes(raw), b.Original, b.Candidate, i.SpecEntry}
		}
		out, collection, err := verifyPrivateRepair(ctx, dir, p, false, history)
		if err != nil || out.Candidate != i.New || continuationDigest(collection) != b.Receipt || collection.StoreIdentity != i.StoreIdentity {
			return errors.Join(err, errors.New("private acceptance or collection changed"))
		}
		var request draftPublicationInput
		if err := readJobJSON(dir, repairedRequestFile, &request); err != nil || continuationDigest(request) != b.Request {
			return errors.New("private draft request changed")
		}
		return nil
	}
	if err := requireAbsent(dir, continuationFile); err != nil {
		return err
	}
	if p.hasPreDraftGrant() {
		if err := unusedPrivateSlot(dir); err != nil {
			return err
		}
	}
	selected, err := selectedPlan(p)
	if err != nil {
		return err
	}
	store := filepath.Join(selected.executionDir(), "delivery.git")
	patch, err := continuationPatchDigest(ctx, store, p.BaseID, i.New)
	if err != nil || patch != i.Outgoing.DiffSHA256 {
		return errors.Join(err, errors.New("outgoing inspection changed"))
	}
	return nil
}
