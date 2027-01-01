package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"strings"
)

const repairedRequestFile = "repaired-draft-request.json"
const legacyDraftHold = "delivery unfinished: existing draft lacks the verified finalization binding"
const legacyDraftAction = "Decide how to handle this existing draft outside Wranglr’s finalization workflow using the retained delivery record."
const reconcileCleanup = "Reconcile the recorded cleanup push by observation only. Do not push again."
const reconcileDraft = "Reconcile the conflicting evidence against the retained delivery record before continuing."

// The enclosing intent binds the grant, destination, store, entry and outgoing diff.
// Keep the sealed spec distinct from the permanent public locator.
type draftFinalization struct {
	Version   int                    `json:"version"`
	Original  string                 `json:"original_candidate"`
	Candidate string                 `json:"candidate"`
	Locator   string                 `json:"appendix_parent"`
	Receipt   string                 `json:"collection_sha256"`
	Repair    string                 `json:"repair_sha256"`
	Request   string                 `json:"request_sha256"`
	Payload   draftPayloadInspection `json:"payload_inspection"`
}

func (i publicationIntent) locator() string {
	if i.Finalization != nil {
		return i.Finalization.Locator
	}
	return i.SpecCommit
}

type preparedCleanup struct {
	Binding string `json:"binding_sha256"`
	Parent  string `json:"parent"`
	Final   string `json:"final_head"`
}

type finalizationResult struct {
	live       publicationObservation
	Stage      string                  `json:"stage"`
	Reason     string                  `json:"reason,omitempty"`
	NextAction string                  `json:"next_action"`
	Draft      continuationDraft       `json:"draft"`
	Base       string                  `json:"base"`
	Spec       string                  `json:"spec_commit"`
	Original   string                  `json:"original_candidate"`
	Candidate  string                  `json:"candidate"`
	Appendix   string                  `json:"appendix"`
	Digest     string                  `json:"spec_sha256"`
	Final      string                  `json:"final_head"`
	Absent     bool                    `json:"spec_absent"`
	Effect     *publicationDisposition `json:"cleanup_push,omitempty"`
}

type verifiedDraftHistory struct {
	digest, original, candidate, entry string
}

// No caller before creation can substitute a publication journal for absence.
func (h *verifiedDraftHistory) checkPublication(dir string, p approvedPlan, original string) error {
	if h == nil {
		return requireAbsent(dir, publicationFile)
	}
	data, err := readBoundedJobFile(dir, publicationFile, true)
	if err != nil || h.digest != digestBytes(data) || original != h.original || dir != p.directory() {
		return errors.Join(err, errors.New("authenticated draft history changed during replay"))
	}
	return nil
}

func (j publicationJournal) cleanupBinding(final string) string {
	return continuationDigest([]string{continuationDigest(j.Effects[:2]), final})
}

func (j publicationJournal) cleanupIntent() publicationIntent {
	i := j.Effects[1].Intent
	i.Kind, i.Old, i.New = "cleanup", i.New, j.Prepared.Final
	i.Before = j.Effects[1].Disposition.After
	i.Before.Proof = nil
	i.Before.MatchingPRs = nil // The pinned numbered PR is read directly after creation.
	return i
}

func (i publicationIntent) checkCleanupObservation(o publicationObservation, head string) error {
	if err := o.Refs.check(i.Before.Refs.Draft, i.Destination, o.Refs.GitBase, head); err != nil {
		return err
	}
	if !exactPublicationOID(i.Base, o.Refs.GitBase) || o.MatchingPRs != nil {
		return errors.New("draft metadata, default branch, body or historical appendix changed")
	}
	return i.checkCleanupMetadata(o)
}

func (i publicationIntent) checkCleanupMetadata(o publicationObservation) error {
	if o.Refs.DefaultRef != i.Before.Refs.DefaultRef || o.Title != i.Create.Title || o.BodySHA256 != i.Create.BodySHA256 || o.AppendixSHA256 != i.SpecSHA256 || o.Creator != i.Before.Creator || !o.Created.Equal(i.Before.Created) {
		return errors.New("draft metadata, default branch, body or historical appendix changed")
	}
	return nil
}

type finalizationRemote interface {
	baseReader
	push(context.Context, draftIntent, planningGit, string, string) error
	observeBoundDraft(context.Context, publicationIntent) (publicationObservation, error)
}

func (hostContinuationRemote) observeBoundDraft(ctx context.Context, i publicationIntent) (publicationObservation, error) {
	refs, pr, err := observePublicationDraft(ctx, i.Destination, i.Before.Refs.Draft)
	o := publicationObservation{Refs: refs, Title: pr.Title, Creator: pr.User.Login, Created: pr.Created}
	if err != nil {
		return o, err
	}
	if pr.Body == nil || !strings.HasSuffix(*pr.Body, "\n\n"+approvedDraftLink(i.Destination, i.locator(), i.SpecPath)) {
		return o, errors.New("draft lacks the immutable repaired appendix link")
	}
	o.BodySHA256 = digestBytes([]byte(*pr.Body))
	o.AppendixSHA256, err = verifyPublishedAppendix(ctx, i)
	return o, err
}

func (j publicationJournal) verifyCleanupRecord() error {
	if len(j.Live) == 0 && j.LiveTip != "" || len(j.Live) > 0 && j.Live[len(j.Live)-1].Binding != j.LiveTip {
		return errors.New("incomplete live base history")
	}
	if (len(j.Live) != 0 || len(j.Reconciliations) != 0) && len(j.Effects) != 3 {
		return errors.New("cleanup observations lack a push intent")
	}
	if j.Prepared == nil {
		if len(j.Effects) != 2 {
			return errors.New("cleanup push lacks its prepared commit")
		}
		return nil
	}
	f := j.Prepared
	if f.Binding != j.cleanupBinding(f.Final) || f.Parent != j.Effects[0].Intent.New || !revisionPattern.MatchString(f.Final) || f.Final == f.Parent {
		return errors.New("prepared cleanup differs from the confirmed delivery")
	}
	if len(j.Effects) == 2 {
		return nil
	}
	e := j.Effects[2]
	want := j.cleanupIntent()
	if err := want.checkBaseProof(e.Intent.Before, want.Before.Refs.GitBase, "cleanup-before"); err != nil {
		return err
	}
	want.Before.Refs.Base, want.Before.Refs.GitBase = e.Intent.Before.Refs.Base, e.Intent.Before.Refs.GitBase
	want.Before.Proof = e.Intent.Before.Proof
	want.BindCleanupRead = e.Intent.BindCleanupRead
	if continuationDigest(e.Intent) != continuationDigest(want) {
		return errors.New("cleanup intent differs from the prepared delivery")
	}
	if err := e.Intent.checkBefore(); err != nil {
		return err
	}
	if d := e.Disposition; d != nil {
		if d.Outcome == "confirmed" {
			if len(j.Reconciliations) != 0 {
				return errors.New("confirmed push cannot have reconciliation evidence")
			}
			return errors.Join(e.verify(), j.verifyLive(d))
		}
		if e.Intent.BindCleanupRead {
			admitted := ""
			if d.After.Proof != nil {
				admitted = d.After.Proof.Observed
			}
			if d.AdmittedCleanupBase != admitted || d.CleanupReadSHA256 != d.cleanupReadDigest() {
				return errors.New("invalid unresolved cleanup observation binding")
			}
		} else if d.AdmittedCleanupBase != "" || d.CleanupReadSHA256 != "" || d.After.Proof != nil || e.Intent.Before.Proof != nil {
			return errors.New("unbound forward cleanup observation")
		}
		if d.After.Proof != nil {
			if err := e.Intent.checkAfter(d.After); err != nil {
				return err
			}
		}
		if d.Outcome != "unresolved" || d.IntentSHA256 != continuationDigest(e.Intent) || !nonblank(d.Reason) {
			return errors.New("invalid original cleanup disposition")
		}
	}
	for n, o := range j.Reconciliations {
		if o.ReadError != "" && o.Result.After.Proof != nil {
			return errors.New("failed cleanup read contains an admitted base")
		}
		want := j.cleanupObservation(n, o.Result.After, o.ReadError)
		if !reflect.DeepEqual(o, want) || n+1 < len(j.Reconciliations) && o.Result.Outcome == "confirmed" {
			return errors.New("invalid cleanup observation order, binding or result")
		}
	}
	if len(j.Live) != 0 {
		if len(j.Reconciliations) == 0 {
			return errors.New("live draft precedes confirmation")
		}
		return j.verifyLive(&j.Reconciliations[len(j.Reconciliations)-1].Result)
	}
	return nil
}

// A transport failure fences the push even if its independent read succeeded.
// Only that fully verified observation may tighten the next read's lower bound.
func (j publicationJournal) cleanupPredecessor() string {
	e := j.Effects[2]
	if d := e.Disposition; d != nil && d.AdmittedCleanupBase != "" {
		return d.AdmittedCleanupBase
	}
	return e.Intent.Before.Refs.GitBase
}

type liveDraftCheckpoint struct {
	Observation publicationObservation `json:"observation"`
	Binding     string                 `json:"binding_sha256"`
}

func liveBinding(previous string, o publicationObservation) string {
	return continuationDigest([]any{previous, o})
}

func (j publicationJournal) verifyLive(d *publicationDisposition) error {
	if d == nil || d.Outcome != "confirmed" {
		return errors.New("live observation lacks confirmed cleanup")
	}
	i := j.Effects[2].Intent
	previous, binding := d.After.Refs.GitBase, continuationDigest(d)
	for _, entry := range j.Live {
		o := entry.Observation
		if entry.Binding != liveBinding(binding, o) || o.Refs.GitBase == previous {
			return errors.New("invalid live draft checkpoint")
		}
		if err := errors.Join(i.checkCleanupObservation(o, i.New), i.checkBaseProof(o, previous, "live")); err != nil {
			return err
		}
		previous, binding = o.Refs.GitBase, entry.Binding
	}
	return nil
}

// The first link includes the original disposition (including its absence).
// A read failure can accompany apparently matching, but incomplete, metadata.
type cleanupObservation struct {
	Sequence  int                    `json:"sequence"`
	Previous  string                 `json:"previous_sha256"`
	ReadError string                 `json:"read_error,omitempty"`
	Result    publicationDisposition `json:"result"`
	Digest    string                 `json:"observation_sha256"`
}

func (j publicationJournal) cleanupObservation(n int, after publicationObservation, readError string) cleanupObservation {
	e := j.Effects[2]
	previous := continuationDigest(e)
	if n > 0 {
		previous = j.Reconciliations[n-1].Digest
	}
	d := publicationDisposition{IntentSHA256: continuationDigest(e.Intent), After: after, Outcome: "confirmed"}
	if readError != "" {
		d.Outcome, d.Reason = "unresolved", readError
	} else {
		var err error
		if !e.Intent.BindCleanupRead && after.Proof == nil && j.cleanupPredecessor() == e.Intent.Base {
			// Historical reads pinned the tested base and recorded their exact
			// failure reason. A failed read never changes that predecessor.
			if e.Intent.Finalization != nil && after.Refs.DefaultRef != e.Intent.Before.Refs.DefaultRef {
				err = errors.New("default branch changed during publication")
			} else if err = after.Refs.check(e.Intent.Before.Refs.Draft, e.Intent.Destination, e.Intent.Base, e.Intent.New); err == nil {
				err = e.Intent.checkCleanupMetadata(after)
			}
		} else {
			err = errors.Join(e.Intent.checkEffectState(after), e.Intent.checkBaseProof(after, j.cleanupPredecessor(), "cleanup-after"))
		}
		if err != nil {
			d.Outcome, d.Reason = "unresolved", err.Error()
		}
	}
	o := cleanupObservation{Sequence: n + 1, Previous: previous, ReadError: readError, Result: d}
	o.Digest = continuationDigest(o)
	return o
}

// Recheck the selected repair after observation, both for a new push and
// before a recovery observation can settle an outstanding staged intent.
func (j publicationJournal) replayCleanup(ctx context.Context, p approvedPlan, receipt continuationCollection) error {
	dir := p.directory()
	saved, fresh, err := loadFinalizationHistory(ctx, dir, p, &finalizationResult{}, false)
	if err != nil || continuationDigest(saved) != continuationDigest(j) {
		return errors.Join(err, errors.New("prepared delivery changed before cleanup push"))
	}
	_, replay, err := verifyPrivateRepair(ctx, dir, p, false, fresh)
	if err != nil || replay != receipt {
		return errors.Join(err, errors.New("accepted repair changed before cleanup push"))
	}
	return nil
}

func verifyCleanupPass(ctx context.Context, p approvedPlan, intent publicationIntent, expected string) error {
	pass, err := publicationPass(ctx, p, intent, true)
	if err != nil || pass != expected {
		return errors.Join(err, errors.New("cleanup head or final pass changed during observation"))
	}
	return nil
}

func (i publicationIntent) observeCleanup(ctx context.Context, g planningGit, remote finalizationRemote, previous, stage, head string) (publicationObservation, error) {
	return i.observeBase(ctx, g, remote, previous, stage, "", func() (publicationObservation, error) {
		o, err := remote.observeBoundDraft(ctx, i)
		return o, errors.Join(err, checkPublicationDefault(ctx, g, o.Refs.DefaultRef), i.checkCleanupObservation(o, head))
	})
}

func (j publicationJournal) reconcile(ctx context.Context, p approvedPlan, receipt continuationCollection, remote finalizationRemote, result *finalizationResult) error {
	dir := p.directory()
	e := j.Effects[2]
	result.Effect = e.Disposition
	n := len(j.Reconciliations)
	if n > 0 {
		result.Effect = &j.Reconciliations[n-1].Result
	}
	confirmed := result.Effect != nil && result.Effect.Outcome == "confirmed"
	previous, stage, binding := j.cleanupPredecessor(), "cleanup-after", ""
	if confirmed {
		previous, stage, binding = result.Effect.After.Refs.GitBase, "live", continuationDigest(result.Effect)
		if len(j.Live) > 0 {
			last := j.Live[len(j.Live)-1]
			previous, binding = last.Observation.Refs.GitBase, last.Binding
		}
	}
	g := planningGit{dir: receipt.Result.DeliveryGitDir, bare: true}
	after, err := e.Intent.observeCleanup(ctx, g, remote, previous, stage, e.Intent.New)
	if err := g.requireFinal(p, e.Intent.Old, e.Intent.New, e.Intent.SpecEntry); err != nil {
		return err
	}
	if p.Stages != nil {
		if replayErr := j.replayCleanup(ctx, p, receipt); replayErr != nil {
			return replayErr
		}
		if err := verifyCleanupPass(ctx, p, e.Intent, e.Final); err != nil {
			return err
		}
	}
	if confirmed {
		if err != nil {
			return err
		}
		if err := e.Intent.checkBaseProof(after, previous, stage); err != nil {
			return err
		}
		if previous != after.Refs.GitBase {
			j.LiveTip = liveBinding(binding, after)
			j.Live = append(j.Live, liveDraftCheckpoint{after, j.LiveTip})
			if err := replaceJSON(dir, publicationFile, ".publication-", j, true); err != nil {
				return err
			}
		}
		result.live = after
		return syncDirectory(dir)
	}
	var failure string
	if err != nil {
		failure = fmt.Sprintf("cleanup observation failed: %v", err)
	}
	o := j.cleanupObservation(n, after, failure)
	j.Reconciliations = append(j.Reconciliations, o)
	if err := replaceJSON(dir, publicationFile, ".publication-", j, true); err != nil {
		return fmt.Errorf("cleanup reconciliation save is uncertain: %w", err)
	}
	result.Effect = &o.Result
	if o.Result.Outcome != "confirmed" {
		return errors.New(o.Result.Reason)
	}
	return nil
}

var errLegacyDraft = errors.New(legacyDraftHold)

func loadFinalizationHistory(ctx context.Context, dir string, p approvedPlan, r *finalizationResult, confirmedOnly bool) (publicationJournal, *verifiedDraftHistory, error) {
	j, history, err := readFinalizationHistory(ctx, dir, p, r, confirmedOnly)
	// Only finalization may record a blocker, and only for a repaired delivery.
	if errors.Is(err, errLegacyDraft) && !confirmedOnly &&
		requireAbsent(dir, preDraftCollectionPin) != nil && requireAbsent(dir, publicationBlockerFile) == nil {
		err = errors.Join(err, savePublicationBlocker(dir, j.Effects[1].Disposition.After.Refs, err))
	}
	return j, history, err
}

func readFinalizationHistory(ctx context.Context, dir string, p approvedPlan, r *finalizationResult, confirmedOnly bool) (publicationJournal, *verifiedDraftHistory, error) {
	var j publicationJournal
	raw, err := readBoundedJobFile(dir, publicationFile, true)
	if err != nil {
		return j, nil, err
	}
	if err := decodeJobJSONWithKeys(raw, &j, true); err != nil {
		return j, nil, err
	}
	if len(j.Effects) < 2 || len(j.Effects) > 3 {
		return j, nil, errors.New("recover the initial publication before finalization")
	}
	push, create := j.Effects[0].Intent, j.Effects[1].Intent
	_, draft, _, err := j.confirmedPair(p, push.New, digestBytes(raw))
	if err != nil {
		return j, nil, err
	}
	r.Draft, r.Candidate = draft, push.New
	b := push.Finalization
	if b == nil && create.Finalization == nil {
		if confirmedOnly {
			return j, nil, errLegacyDraft
		}
		r.NextAction = legacyDraftAction
		return j, nil, errLegacyDraft
	}
	if b == nil || create.Finalization == nil || *b != *create.Finalization || b.Version != 1 || b.Locator != push.New || b.Candidate != push.New ||
		!revisionPattern.MatchString(b.Original) || b.Original == b.Candidate || !proposalDigest.MatchString(b.Repair) ||
		b.Payload.TitleSHA256 != digestBytes([]byte(create.Create.Title)) || b.Payload.BodySHA256 != create.Create.BodySHA256 {
		return j, nil, errors.New("initial effects disagree on the repaired draft binding")
	}
	if err := j.verifyCleanupRecord(); err != nil {
		return j, nil, err
	}
	if confirmedOnly {
		if len(j.Effects) != 3 {
			return j, nil, errors.New("cleanup push not recorded")
		}
		d := j.Effects[2].Disposition
		if n := len(j.Reconciliations); n > 0 {
			d = &j.Reconciliations[n-1].Result
		}
		if d == nil || d.Outcome != "confirmed" {
			return j, nil, errors.New("cleanup push not confirmed")
		}
	}
	store := filepath.Join(dir, "delivery.git")
	var receipt continuationCollection
	data, err := readBoundedJobFile(store, continuationCollectionFile, true)
	if err != nil {
		return j, nil, err
	}
	if err := decodeJobJSONWithKeys(data, &receipt, true); err != nil {
		return j, nil, err
	}
	identity, err := continuationStoreIdentity(store, store)
	if err != nil || receipt.Mode != "pre-draft" || receipt.Nonblocking != nil || receipt.Result.DeliveryGitDir != store || receipt.Result.Candidate != b.Candidate || receipt.RepairSHA256 != b.Repair || receipt.StoreIdentity != identity || push.StoreIdentity != identity || continuationDigest(receipt) != b.Receipt {
		return j, nil, errors.Join(err, errors.New("draft binding differs from the installed repaired collection"))
	}
	if err := verifyLocalPin(dir, preDraftCollectionPin, b.Receipt, true); err != nil {
		return j, nil, err
	}
	g := planningGit{dir: store, bare: true}
	if err := g.checkPrivateObjectStore(composeObjectFormat(b.Candidate)); err != nil {
		return j, nil, err
	}
	for _, revision := range []string{p.CommitID, b.Locator} {
		entry, err := composeSpecEntry(ctx, store, p.binding(), revision)
		if err != nil || entry != push.SpecEntry {
			return j, nil, errors.Join(err, errors.New("initial effects differ from the sealed or repaired spec entry"))
		}
	}
	var request draftPublicationInput
	data, err = readBoundedJobFile(dir, repairedRequestFile, true)
	if err != nil {
		return j, nil, err
	}
	if err := decodeJobJSONWithKeys(data, &request, true); err != nil {
		return j, nil, err
	}
	if request.Payload == nil || *request.Payload != b.Payload || request.Candidate != b.Candidate || request.Outgoing != *push.Outgoing || len(request.Findings) != 0 || request.Title != create.Create.Title || request.Creator != create.Create.Creator || continuationDigest(request) != b.Request {
		return j, nil, errors.New("retained inspected request differs from the initial effects")
	}
	var accepted jobOutcome
	accepted.Candidate = b.Candidate
	body, err := request.inspectedBodyAt(ctx, p, accepted, store, b.Locator)
	if err != nil || digestBytes([]byte(body)) != b.Payload.BodySHA256 {
		return j, nil, errors.Join(err, errors.New("retained request does not render the confirmed repaired appendix"))
	}
	r.Original, r.Appendix = b.Original, approvedDraftLink(push.Destination, b.Locator, p.SpecPath)
	return j, &verifiedDraftHistory{digest: digestBytes(raw), original: b.Original, candidate: b.Candidate, entry: push.SpecEntry}, nil
}

func finalizeManagedDraft(ctx context.Context, id string, remote finalizationRemote) (finalizationResult, error) {
	return finalizeDraft(ctx, id, remote, false)
}

func finalizeDraft(ctx context.Context, id string, remote finalizationRemote, confirmedOnly bool) (result finalizationResult, problem error) {
	result.Stage, result.NextAction = "authority", reconcileDraft
	defer func() {
		if problem != nil {
			result.Reason = problem.Error()
		}
	}()
	dir, release, err := lockJob(id)
	if err != nil {
		return result, err
	}
	defer release()
	p, err := readSealedJob(dir)
	if err != nil {
		return result, err
	}
	if !p.hasPreDraftGrant() {
		return result, errors.New("finalization requires the original pre-draft grant")
	}
	if err := errors.Join(modernDraftGrant(dir, p, draftInitialPush, draftCreate, draftFastForward), checkContinuationTemps(dir), checkLocalDraftTemps(dir)); err != nil {
		return result, err
	}
	result.Base, result.Spec, result.Digest = p.BaseID, p.CommitID, p.Approval.Binding.SHA256
	result.Stage = "publication_history"
	j, history, err := loadFinalizationHistory(ctx, dir, p, &result, confirmedOnly)
	if err != nil {
		return result, err
	}
	result.Stage = "repair_evidence"
	accepted, receipt, err := verifyPrivateRepair(ctx, dir, p, false, history)
	if err != nil {
		return result, err
	}
	if continuationDigest(receipt) != j.Effects[0].Intent.Finalization.Receipt {
		return result, errors.New("replayed repair differs from the published collection")
	}
	g := planningGit{dir: receipt.Result.DeliveryGitDir, bare: true}
	c := history.candidate
	result.Stage = "local_delivery"
	entry, err := composeSpecEntry(ctx, g.dir, p.binding(), c)
	if err != nil {
		return result, err
	}
	if err := j.checkDelivery(ctx, receipt, entry); err != nil {
		return result, err
	}
	live, err := g.directDeliveryHead(p)
	if err != nil {
		return result, err
	}
	if j.Prepared != nil {
		result.Final = j.Prepared.Final
		if err := g.verifyCleanup(p, c, result.Final, entry); err != nil {
			return result, err
		}
	}
	if live != c && live != result.Final || len(j.Effects) == 3 && live != result.Final {
		return result, errors.New("local topic moved outside the recorded cleanup stage")
	}
	if live != c {
		if err := boundedImplementationGit(ctx, g.dir, io.Discard, "fsck", "--strict", "--full", "--no-reflogs", "--no-dangling", live); err != nil {
			return result, err
		}
	}
	if live == c {
		if _, err := verifyContinuationDelivery(ctx, g, p, c); err != nil {
			return result, err
		}
	}
	// The creation observation pins the draft and metadata, even when reconciling
	// an interrupted push. Only the exact desired observation can confirm it.
	probe := j.Effects[1].Intent
	probe.Before = j.Effects[1].Disposition.After
	if len(j.Effects) == 2 {
		// This early identity check cannot admit a base. The forward proof
		// requires the prepared deletion and any mandatory checks at F.
		result.Stage = "draft_preconditions"
		o, readErr := remote.observeBoundDraft(ctx, probe)
		if err := errors.Join(readErr, probe.checkCleanupObservation(o, c)); err != nil {
			return result, err
		}
	}
	if j.Prepared == nil {
		if p.Stages != nil {
			if err := history.checkPublication(dir, p, history.original); err != nil {
				return result, err
			}
		}
		result.Stage = "prepare_cleanup"
		result.Final, err = g.createCleanup(p, c)
		if err != nil {
			return result, err
		}
		if err := g.verifyCleanup(p, c, result.Final, entry); err != nil {
			return result, err
		}
	}
	if len(j.Effects) == 3 {
		result.Stage, result.NextAction = "reconcile_cleanup", reconcileCleanup
		if err := j.reconcile(ctx, p, receipt, remote, &result); err != nil {
			return result, err
		}
	} else {
		if j.Prepared == nil {
			if err := syncEvidence(g.dir); err != nil {
				return result, err
			}
			j.Prepared = &preparedCleanup{j.cleanupBinding(result.Final), c, result.Final}
			if err := replaceJSON(dir, publicationFile, ".publication-", j, true); err != nil {
				return result, err
			}
		}
		result.Stage = "advance_topic"
		if live == c {
			plan := p.preparedPlan
			plan.Checkout, plan.BaseID = g.dir, c
			if err := plan.advanceTopic(result.Final); err != nil {
				return result, err
			}
		}
		if err := g.requireFinal(p, c, result.Final, entry); err != nil {
			return result, err
		}
		var cleanupPass string
		if p.Stages != nil {
			// Literal checks can read both the appendix and Git history. With no
			// declared input exclusions the cleanup requires an exact-head run.
			r, err := readOneOffContinuation(dir)
			if err != nil {
				return result, err
			}
			child, err := readSealedJob(filepath.Join(filepath.Dir(dir), r.Job))
			if err != nil {
				return result, err
			}
			parent, pass, err := readFinal(ctx, child, false)
			if err != nil || parent.Revision != c || r.Local == nil || r.Local.Final == nil || r.Local.Final.Pass != continuationDigest(pass) {
				return result, errors.Join(err, errors.New("missing published parent pass"))
			}
			if cleanupPass, err = ensureFinal(ctx, p, g.dir, result.Final, continuationDigest(accepted), j.cleanupBinding(result.Final), parent.Seconds-pass.Seconds, true, true); err != nil {
				return result, err
			}
			fresh, stop := metadataContext(checkerParent(ctx))
			defer stop()
			ctx = fresh
		}
		result.Stage, result.NextAction = "cleanup_preconditions", reconcileDraft
		intent := j.cleanupIntent()
		before, err := intent.observeCleanup(ctx, g, remote, probe.Before.Refs.GitBase, "cleanup-before", c)
		if err != nil {
			return result, err
		}
		if err := g.requireFinal(p, c, result.Final, entry); err != nil {
			return result, err
		}
		if err := j.replayCleanup(ctx, p, receipt); err != nil {
			return result, err
		}
		if err := g.requireFinal(p, c, result.Final, entry); err != nil {
			return result, err
		}
		intent.Before = before
		intent.BindCleanupRead = true
		result.Stage = "cleanup_push"
		result.NextAction = reconcileCleanup
		disposition, err := j.perform(dir, intent, cleanupPass, func() (publicationObservation, error) {
			if err := g.requireFinal(p, c, result.Final, entry); err != nil {
				return publicationObservation{}, err
			}
			pushErr := remote.push(ctx, intent.Destination, g, c, result.Final)
			after, observeErr := intent.observeCleanup(ctx, g, remote, before.Refs.GitBase, "cleanup-after", result.Final)
			if p.Stages != nil && observeErr == nil {
				observeErr = verifyCleanupPass(ctx, p, intent, cleanupPass)
				if observeErr != nil {
					after.Proof = nil
				}
			}
			return after, errors.Join(pushErr, observeErr)
		})
		result.Effect = &disposition
		if err != nil {
			return result, err
		}
	}
	if err := g.requireFinal(p, c, result.Final, entry); err != nil {
		return result, err
	}
	result.Base = result.Effect.After.Refs.GitBase
	if result.live.Refs.GitBase == "" {
		result.live = result.Effect.After
	}
	result.Absent = true
	result.Stage = "ci_pending"
	result.NextAction = "Verify every named and required PR check at the final head, then recheck the same draft and appendix before handoff."
	return result, nil
}

func (g planningGit) directDeliveryHead(p approvedPlan) (string, error) {
	refs, err := g.output("for-each-ref", "--format=%(objectname) %(refname) %(symref)")
	head, headErr := g.output("symbolic-ref", "--no-recurse", "HEAD")
	oid, _, _ := strings.Cut(refs, " ")
	if err != nil || headErr != nil || head != p.branchRef()+"\n" || !revisionPattern.MatchString(oid) || refs != oid+" "+p.branchRef()+" \n" {
		return "", errors.New("delivery requires one direct topic and its symbolic HEAD")
	}
	return oid, nil
}

const cleanupMessage = "Remove the approved proposal from the final tree\n"

func (g planningGit) createCleanup(p approvedPlan, parent string) (string, error) {
	indexed, remove, err := g.temporaryIndex()
	if err != nil {
		return "", err
	}
	defer remove()
	indexed.bare = true
	if _, err := indexed.output("read-tree", parent); err != nil {
		return "", err
	}
	if _, err := indexed.input("0 "+strings.Repeat("0", len(parent))+"\t"+p.SpecPath+"\x00", nil, "update-index", "-z", "--index-info"); err != nil {
		return "", err
	}
	tree, err := indexed.output("write-tree")
	if err != nil {
		return "", err
	}
	oid, err := g.input(cleanupMessage, p.GitIdentity.environment(), "commit-tree", strings.TrimSpace(tree), "-p", parent)
	return strings.TrimSpace(oid), err
}

func (g planningGit) requireFinal(p approvedPlan, parent, final, entry string) error {
	head, err := g.directDeliveryHead(p)
	if err != nil || head != final {
		return errors.Join(err, errors.New("local topic is not at the prepared final head"))
	}
	return g.verifyCleanup(p, parent, final, entry)
}

func (g planningGit) verifyCleanup(p approvedPlan, parent, final, entry string) error {
	if !revisionPattern.MatchString(final) || final == parent {
		return errors.New("invalid final head")
	}
	ids := p.GitIdentity.identities()
	record, err := g.output("log", "-1", "--format=format:%H %P%n%an <%ae>%n%cn <%ce>%n%B", final)
	if err != nil || record != final+" "+parent+"\n"+ids[0]+"\n"+ids[1]+"\n"+cleanupMessage {
		return errors.New("cleanup requires the sole appendix parent and recorded Git identities")
	}
	if _, err := g.output("merge-base", "--is-ancestor", parent, final); err != nil {
		return err
	}
	parentEntry, err := g.output("ls-tree", "-z", parent, "--", p.SpecPath)
	header, name, ok := strings.Cut(entry, "\t")
	fields := strings.Fields(header)
	if err != nil || parentEntry != entry || !ok || name != p.SpecPath+"\x00" || len(fields) != 3 || fields[1] != "blob" || fields[0] != "100644" && fields[0] != "100755" {
		return errors.New("invalid approved entry")
	}
	want := fmt.Sprintf(":%s 000000 %s %s D\x00%s\x00", fields[0], fields[2], strings.Repeat("0", len(parent)), p.SpecPath)
	diff, err := g.output("diff-tree", "--raw", "--no-abbrev", "--no-renames", "--no-commit-id", "-r", "-z", parent, final)
	absent, absentErr := g.output("ls-tree", "-z", final, "--", p.SpecPath)
	if err != nil || absentErr != nil || diff != want || absent != "" {
		return errors.New("cleanup must delete only the literal approved spec")
	}
	return nil
}
