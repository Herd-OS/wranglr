package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"strings"
	"time"
)

const publicationFile = "publication.json"

type publicationJournal struct {
	Live            []liveDraftCheckpoint `json:"live_bases,omitempty"`
	LiveTip         string                `json:"live_tip_sha256,omitempty"`
	Effects         []publicationEffect   `json:"effects"`
	Prepared        *preparedCleanup      `json:"prepared_cleanup,omitempty"`
	Reconciliations []cleanupObservation  `json:"cleanup_observations,omitempty"`
}

type publicationEffect struct {
	Final       string                  `json:"final_receipt_sha256,omitempty"`
	Intent      publicationIntent       `json:"intent"`
	Disposition *publicationDisposition `json:"disposition,omitempty"`
}

type publicationIntent struct {
	BindCleanupRead   bool                    `json:"bind_cleanup_read,omitempty"`
	Finalization      *draftFinalization      `json:"finalization,omitempty"`
	Kind              string                  `json:"kind"`
	JobID             string                  `json:"job_id"`
	HandoffSHA256     string                  `json:"handoff_sha256"`
	Decision          string                  `json:"decision"`
	DraftReviewSHA256 draftReviewHash         `json:"draft_review_sha256,omitempty"`
	Destination       draftIntent             `json:"destination"`
	Base              string                  `json:"base"`
	SpecCommit        string                  `json:"spec_commit"`
	SpecPath          string                  `json:"spec_path"`
	SpecEntry         string                  `json:"spec_entry"`
	SpecSHA256        string                  `json:"spec_sha256"`
	StoreIdentity     string                  `json:"store_identity"`
	Old               string                  `json:"old_topic"`
	New               string                  `json:"new_topic"`
	Before            publicationObservation  `json:"before"`
	Create            *draftCreation          `json:"create,omitempty"`
	Outgoing          *draftInspection        `json:"outgoing_inspection,omitempty"`
	Continuation      *continuationPushIntent `json:"continuation,omitempty"`
}

type publicationObservation struct {
	Proof          *publicationBaseProof   `json:"base_proof,omitempty"`
	Refs           continuationObservation `json:"refs"`
	MatchingPRs    *int                    `json:"matching_prs,omitempty"`
	Title          string                  `json:"title,omitempty"`
	BodySHA256     string                  `json:"body_sha256,omitempty"`
	AppendixSHA256 string                  `json:"appendix_sha256,omitempty"`
	Creator        string                  `json:"creator,omitempty"`
	Created        time.Time               `json:"created,omitempty"`
}

type draftCreation struct {
	Title      string    `json:"title"`
	BodySHA256 string    `json:"body_sha256"`
	Creator    string    `json:"creator"`
	Started    time.Time `json:"started"`
}

type publicationDisposition struct {
	AdmittedCleanupBase string                 `json:"admitted_cleanup_base,omitempty"`
	CleanupReadSHA256   string                 `json:"cleanup_read_sha256,omitempty"`
	IntentSHA256        string                 `json:"intent_sha256"`
	After               publicationObservation `json:"after"`
	Outcome             string                 `json:"outcome"`
	Reason              string                 `json:"reason,omitempty"`
}

func modernDraftGrant(dir string, p approvedPlan, effects ...draftEffect) error {
	// The checked seal records the exact decision reference and the digest
	// for choosing scoped draft delivery. An intent alone or a legacy boolean
	// cannot authorize a continuation. The journal only attests to effects.
	if p.PublicationAuthorized || p.DraftIntent == nil || p.Repair != nil ||
		p.Approval.DraftReviewSHA256 == "" {
		return errors.New("a modern sealed draft decision and destination are required")
	}
	if err := errors.Join(p.checkDraftPreparation(dir), p.checkApproval(p.Approval),
		p.DraftIntent.validate(p.planningBrief)); err != nil {
		return err
	}
	spec, _, err := readPlanningFile(dir, filepath.Base(p.proposalPath(p.Approval.Binding.SHA256)))
	if err != nil || digestBytes(spec) != p.Approval.Binding.SHA256 {
		return errors.Join(err, errors.New("original approved draft review is missing or changed"))
	}
	if p.requiresDraftReviewPin() {
		if err := p.checkFreshDraftReview(p.Approval, true); err != nil {
			return err
		}
	}
	return p.verifyDraftDecisionEvidence(dir, effects...)
}

func originalPublicationIntent(p approvedPlan, collection continuationCollection, entry string) publicationIntent {
	return publicationIntent{
		JobID: p.JobID, HandoffSHA256: handoffDigest(p), Decision: p.Approval.Decision,
		DraftReviewSHA256: p.Approval.DraftReviewSHA256, Destination: *p.DraftIntent,
		Base: p.BaseID, SpecCommit: p.CommitID, SpecPath: p.SpecPath, SpecEntry: entry,
		SpecSHA256: p.Approval.Binding.SHA256, StoreIdentity: collection.StoreIdentity,
	}
}

func readOriginalDraft(dir string, p approvedPlan, candidate string) (publicationJournal, continuationDraft, string, error) {
	var journal publicationJournal
	if err := modernDraftGrant(dir, p, draftInitialPush, draftCreate, draftFastForward); err != nil {
		return journal, continuationDraft{}, "", err
	}
	data, err := readBoundedJobFile(dir, publicationFile, true)
	if err != nil {
		return journal, continuationDraft{}, "", fmt.Errorf("read ordinary publication record: %w", err)
	}
	if err := decodeJobJSONWithKeys(data, &journal, true); err != nil {
		return journal, continuationDraft{}, "", err
	}
	// This path starts from the draft initially opened at the unchanged
	// original candidate. A later write or outstanding intent is a blocker.
	if len(journal.Effects) != 2 || journal.Prepared != nil || len(journal.Reconciliations) != 0 || len(journal.Live) != 0 || journal.LiveTip != "" || journal.Effects[0].Intent.Finalization != nil || journal.Effects[1].Intent.Finalization != nil {
		return journal, continuationDraft{}, "", errors.New("continuation requires only the confirmed original push and draft creation")
	}
	return journal.confirmedPair(p, candidate, digestBytes(data))
}

func (journal publicationJournal) confirmedPair(p approvedPlan, candidate, digest string) (publicationJournal, continuationDraft, string, error) {
	return journal.confirmedPairAt(p, *p.DraftIntent, candidate, digest)
}

func (journal publicationJournal) confirmedPairAt(p approvedPlan, destination draftIntent, candidate, digest string) (publicationJournal, continuationDraft, string, error) {
	return journal.matchOpening(p, destination, p.Approval.Decision, candidate, digest)
}

// The observer can check an older publication reference separately from
// the seal. Publication callers always use the sealed decision above.
func (journal publicationJournal) matchOpening(p approvedPlan, destination draftIntent, decision, candidate, digest string) (publicationJournal, continuationDraft, string, error) {
	if err := journal.checkFinalHistory(p); err != nil {
		return journal, continuationDraft{}, "", err
	}
	push, create := journal.Effects[0], journal.Effects[1]
	for _, effect := range journal.Effects[:2] {
		intent := effect.Intent
		if intent.JobID != p.JobID || intent.HandoffSHA256 != handoffDigest(p) ||
			intent.Decision != decision || intent.DraftReviewSHA256 != p.Approval.DraftReviewSHA256 ||
			intent.Destination != destination || intent.Base != p.BaseID || intent.SpecCommit != p.CommitID ||
			intent.SpecPath != p.SpecPath || intent.SpecSHA256 != p.Approval.Binding.SHA256 ||
			!proposalDigest.MatchString(intent.StoreIdentity) || intent.New != candidate || intent.Continuation != nil {
			return journal, continuationDraft{}, "", errors.New("original publication effect differs from the exact sealed draft decision")
		}
		if err := effect.verify(); err != nil {
			return journal, continuationDraft{}, "", err
		}
	}
	if push.Intent.Kind != "push" || push.Intent.Old != "" || create.Intent.Kind != "create" ||
		create.Intent.Old != candidate || push.Intent.StoreIdentity != create.Intent.StoreIdentity ||
		push.Intent.SpecEntry != create.Intent.SpecEntry || *push.Intent.Outgoing != *create.Intent.Outgoing ||
		!sameUnopenedRefs(push.Disposition.After.Refs, create.Intent.Before.Refs) ||
		create.Intent.checkBaseProof(create.Intent.Before, push.Disposition.After.Refs.GitBase, "create-before") != nil {
		return journal, continuationDraft{}, "", errors.New("ref push and draft creation do not form one confirmed original delivery")
	}
	return journal, create.Disposition.After.Refs.Draft, digest, nil
}

func (j publicationJournal) checkDelivery(ctx context.Context, collection continuationCollection, entry string) error {
	first := j.Effects[0].Intent
	if first.SpecEntry != entry || first.StoreIdentity != collection.StoreIdentity {
		return errors.New("publication journal does not match the verified original collection and approved spec entry")
	}
	digest, err := continuationPatchDigest(ctx, collection.Result.DeliveryGitDir, first.Base, collection.Result.Candidate)
	if err != nil || digest != first.Outgoing.DiffSHA256 {
		return errors.Join(err, errors.New("recorded original outgoing history digest differs from the verified delivery"))
	}
	return nil
}

func (o publicationObservation) checkUnopened(d draftIntent, repo int64, base, topic string) error {
	r := o.Refs
	if repo <= 0 || r.Draft != (continuationDraft{RepositoryID: repo}) || r.Repository != d.Repository ||
		r.BaseRef != d.BaseRef || r.TopicRef != d.TopicRef || !strings.HasPrefix(r.DefaultRef, "refs/heads/") ||
		r.DefaultRef == "refs/heads/" || r.DefaultRef == d.TopicRef || d.BaseRef == d.TopicRef ||
		!exactPublicationOID(base, r.GitBase) || r.GitTopic != topic || r.BaseRepositoryID != 0 || r.TopicRepositoryID != 0 ||
		r.Base != "" || r.Topic != "" || r.State != "" || r.IsDraft ||
		o.MatchingPRs == nil || *o.MatchingPRs != 0 {
		return errors.New("expected the exact repository and Git refs with no matching pull request")
	}
	return nil
}

func (i publicationIntent) checkBefore() error {
	if i.BindCleanupRead && i.Kind != "cleanup" {
		return errors.New("unexpected cleanup observation binding")
	}
	if i.Continuation == nil {
		previous := i.Base
		if i.Kind != "push" && i.Before.Proof != nil {
			previous = i.Before.Proof.Previous
		}
		if err := i.checkBaseProof(i.Before, previous, i.Kind+"-before"); err != nil {
			return err
		}
	}
	if i.Kind == "cleanup" {
		if i.Finalization == nil || i.Old != i.Finalization.Candidate || !revisionPattern.MatchString(i.New) || i.New == i.Old || i.Create == nil || i.Continuation != nil {
			return errors.New("invalid cleanup push intent")
		}
		return i.checkCleanupObservation(i.Before, i.Old)
	}
	if !revisionPattern.MatchString(i.New) || i.New == i.Old || i.Kind == "create" {
		if i.Kind != "create" || i.Create == nil || i.Old != i.New || !revisionPattern.MatchString(i.New) ||
			!nonblank(i.Create.Title) || !proposalDigest.MatchString(i.Create.BodySHA256) ||
			!nonblank(i.Create.Creator) || i.Create.Started.IsZero() || i.Before.AppendixSHA256 != i.SpecSHA256 {
			return errors.New("effect intent lacks its exact revision or draft creation metadata")
		}
	}
	repo := i.Before.Refs.Draft.RepositoryID
	if i.Continuation == nil && (i.Outgoing == nil || i.Outgoing.Candidate != i.New ||
		!proposalDigest.MatchString(i.Outgoing.DiffSHA256) || !i.Outgoing.ScopeVerified ||
		!i.Outgoing.ExposureVerified || !nonblank(i.Outgoing.InspectionDecision)) {
		return errors.New("original publication effect lacks the exact outgoing inspection")
	}
	switch {
	case i.Kind == "push" && i.Create == nil && i.Old == "" && i.Continuation == nil,
		i.Kind == "create" && i.Continuation == nil:
		return i.Before.checkUnopened(i.Destination, repo, i.Base, i.Old)
	case i.Kind == "push" && i.Create == nil && i.Continuation != nil:
		return i.Before.Refs.check(i.Before.Refs.Draft, i.Destination, i.Base, i.Old)
	default:
		return errors.New("unexpected publication operation")
	}
}

func (i publicationIntent) checkAfter(o publicationObservation) error {
	if i.Continuation == nil {
		if err := i.checkBaseProof(o, i.Before.Refs.GitBase, i.Kind+"-after"); err != nil {
			return err
		}
	}
	return i.checkEffectState(o)
}

func (i publicationIntent) checkEffectState(o publicationObservation) error {
	if (i.Finalization != nil || i.Continuation == nil && (i.Before.Proof != nil || o.Proof != nil)) && o.Refs.DefaultRef != i.Before.Refs.DefaultRef {
		return errors.New("default branch changed during publication")
	}
	if i.Kind == "cleanup" {
		return i.checkCleanupObservation(o, i.New)
	}
	repo := i.Before.Refs.Draft.RepositoryID
	switch {
	case i.Kind == "push" && i.Old == "":
		return o.checkUnopened(i.Destination, repo, i.Base, i.New)
	case i.Kind == "create":
		creation := i.Create
		if o.Refs.Draft.RepositoryID != repo || o.MatchingPRs == nil || *o.MatchingPRs != 1 ||
			o.Title != creation.Title || o.BodySHA256 != creation.BodySHA256 || o.AppendixSHA256 != i.SpecSHA256 ||
			o.Creator != creation.Creator || o.Created.Before(creation.Started) ||
			o.Created.After(creation.Started.Add(operationTimeout)) {
			return errors.New("observed draft differs from the intended title, body, appendix or creation metadata")
		}
		return o.Refs.check(o.Refs.Draft, i.Destination, o.Refs.GitBase, i.New)
	default:
		if i.Continuation != nil && i.Continuation.RoundTip != "" && o.AppendixSHA256 != i.SpecSHA256 {
			return errors.New("final draft head does not have the approved appendix")
		}
		return o.Refs.check(i.Before.Refs.Draft, i.Destination, i.Base, i.New)
	}
}

func checkPublicationDefault(ctx context.Context, store planningGit, ref string) error {
	if !strings.HasPrefix(ref, "refs/heads/") || boundedImplementationGit(ctx, store.dir, io.Discard, "check-ref-format", ref) != nil {
		return errors.New("invalid publication default branch ref")
	}
	return nil
}

func (d publicationDisposition) cleanupReadDigest() string {
	d.CleanupReadSHA256 = ""
	return continuationDigest(d)
}

func (e publicationEffect) verify() error {
	d := e.Disposition
	if d == nil || d.AdmittedCleanupBase != "" || d.CleanupReadSHA256 != "" || d.Outcome != "confirmed" || d.Reason != "" || d.IntentSHA256 != continuationDigest(e.Intent) {
		return errors.New("original effect intent and confirmed disposition are missing or contradictory")
	}
	if err := e.Intent.checkBefore(); err != nil {
		return err
	}
	return e.Intent.checkAfter(d.After)
}

func (j *publicationJournal) perform(dir string, intent publicationIntent, expectedPass string, effect func() (publicationObservation, error)) (publicationDisposition, error) {
	var result publicationDisposition
	if err := intent.checkBefore(); err != nil {
		return result, err
	}
	for _, previous := range j.Effects {
		if err := previous.verify(); err != nil {
			return result, err
		}
	}
	p, err := readSealedJob(dir)
	if err != nil {
		return result, err
	}
	if handoffDigest(p) != intent.HandoffSHA256 {
		return result, errors.New("publication handoff changed")
	}
	check, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	if p.Stages != nil {
		if err := j.reopenSelection(check, p, intent); err != nil {
			return result, err
		}
	}
	pass, err := publicationPass(check, p, intent, true)
	if err != nil {
		return result, err
	}
	if pass != expectedPass {
		return result, errors.New("final receipt changed after selection")
	}
	j.Effects = append(j.Effects, publicationEffect{Intent: intent, Final: pass})
	if err := replaceJSON(dir, publicationFile, ".publication-", j, true); err != nil {
		return result, fmt.Errorf("publication intent is uncertain: %w", err)
	}
	after, effectErr := effect()
	result = publicationDisposition{IntentSHA256: continuationDigest(intent), After: after, Outcome: "confirmed"}
	if err := errors.Join(effectErr, intent.checkAfter(after)); err != nil {
		result.Outcome, result.Reason = "unresolved", err.Error()
	}
	if intent.BindCleanupRead && result.Outcome == "unresolved" {
		if after.Proof != nil {
			result.AdmittedCleanupBase = after.Proof.Observed
		}
		result.CleanupReadSHA256 = result.cleanupReadDigest()
	}
	j.Effects[len(j.Effects)-1].Disposition = &result
	if err := replaceJSON(dir, publicationFile, ".publication-", j, true); err != nil {
		return result, fmt.Errorf("publication disposition is uncertain: %w", err)
	}
	if result.Outcome == "unresolved" {
		return result, fmt.Errorf("publication effect is fenced: %s", result.Reason)
	}
	return result, nil
}

const publicationBlockerFile = "publication-blocker.json"

func savePublicationBlocker(dir string, before continuationObservation, problem error) error {
	return replaceJSON(dir, publicationBlockerFile, ".publication-", struct {
		Observation continuationObservation `json:"observation"`
		Reason      string                  `json:"reason"`
	}{before, problem.Error()}, true)
}

type draftPayloadInspection struct {
	TitleSHA256 string `json:"title_sha256"`
	BodySHA256  string `json:"body_sha256"`
}

type draftPublicationInput struct {
	Payload   *draftPayloadInspection `json:"payload_inspection,omitempty"`
	Candidate string                  `json:"candidate"`
	Title     string                  `json:"title"`
	Body      string                  `json:"body"`
	Creator   string                  `json:"creator"`
	Outgoing  draftInspection         `json:"outgoing_inspection"`
	Findings  []draftFinding          `json:"open_findings"`
}

type draftInspection struct {
	Candidate          string `json:"candidate"`
	DiffSHA256         string `json:"diff_sha256"`
	ScopeVerified      bool   `json:"scope_verified"`
	ExposureVerified   bool   `json:"exposure_verified"`
	InspectionDecision string `json:"inspection_decision"`
}

type draftFinding struct {
	Pass         string `json:"pass"`
	Index        int    `json:"finding"`
	ReportSHA256 string `json:"report_sha256"`
	Summary      string `json:"summary"`
}

func (i draftPublicationInput) inspectedBody(ctx context.Context, p approvedPlan, out jobOutcome, store string) (string, error) {
	return i.inspectedBodyAt(ctx, p, out, store, p.CommitID)
}

func (i draftPublicationInput) inspectedBodyAt(ctx context.Context, p approvedPlan, out jobOutcome, store, locator string) (string, error) {
	inspection := i.Outgoing
	if inspection.Candidate != out.Candidate || !inspection.ScopeVerified || !inspection.ExposureVerified ||
		!nonblank(inspection.InspectionDecision) {
		return "", errors.New("draft publication requires Lead inspection of the exact outgoing scope and exposure")
	}
	patch, err := continuationPatchDigest(ctx, store, p.BaseID, out.Candidate)
	if err != nil || patch != inspection.DiffSHA256 {
		return "", errors.Join(err, errors.New("draft publication requires the exact inspected outgoing history"))
	}
	if strings.Contains(i.Body, draftFindingsHeading) || strings.Contains(i.Body, "[Approved spec](") {
		return "", errors.New("send draft summary separately from the verified appendix and findings")
	}
	body := strings.TrimSpace(i.Body) + "\n\n" + approvedDraftLink(*p.DraftIntent, locator, p.SpecPath)
	var findings []string
	for _, report := range out.Reviews {
		for index := range report.Report.Findings {
			n := len(findings)
			if n >= len(i.Findings) {
				return "", errors.New("draft is missing an exact open finding")
			}
			finding := i.Findings[n]
			if finding.Pass != report.Pass || finding.Index != index || finding.ReportSHA256 != report.EvidenceSHA256 ||
				!nonblank(finding.Summary) || strings.ContainsAny(finding.Summary, "\r\n") {
				return "", errors.New("draft findings must match the exact verified candidate reviews and safe Lead summaries")
			}
			findings = append(findings, "- "+strings.TrimSpace(finding.Summary))
		}
	}
	if len(i.Findings) != len(findings) {
		return "", errors.New("draft includes findings outside the exact verified reviews")
	}
	if len(findings) != 0 {
		body += "\n\n" + draftFindingsHeading + "\n\nReviewed revision " + out.Candidate + ".\n\n" +
			strings.Join(findings, "\n")
	}
	return body, nil
}

const draftFindingsHeading = "## Unresolved review findings"

func approvedDraftLink(destination draftIntent, commit, path string) string {
	parts := strings.Split(path, "/")
	for n, part := range parts {
		parts[n] = url.PathEscape(part)
	}
	return "[Approved spec](https://" + destination.Repository + "/blob/" + commit + "/" +
		strings.Join(parts, "/") + ")"
}

type initialDraftRemote interface {
	baseReader
	continuationRemote
	observeInitial(context.Context, publicationIntent) (publicationObservation, error)
	create(context.Context, publicationIntent, string) (publicationPull, error)
	observeCreated(context.Context, publicationIntent, continuationDraft) (publicationObservation, error)
}

func openManagedDraft(ctx context.Context, id string, input draftPublicationInput, remote initialDraftRemote) (publicationDisposition, error) {
	var result publicationDisposition
	dir, release, err := lockJob(id)
	if err != nil {
		return result, err
	}
	defer release()
	if err := errors.Join(checkContinuationTemps(dir), requireAbsent(dir, publicationFile),
		requireAbsent(dir, managedDraftStopSummaryFile), checkRoundEventPins(dir, nil)); err != nil {
		return result, err
	}
	p, err := readSealedJob(dir)
	if err != nil {
		return result, err
	}
	if err := modernDraftGrant(dir, p, draftInitialPush, draftCreate); err != nil {
		return result, err
	}
	if !nonblank(input.Title) || !nonblank(input.Body) || !nonblank(input.Creator) {
		return result, errors.New("initial draft requires inspected title, body and expected creator")
	}
	pending, err := preDraftPending(dir, p)
	if err != nil {
		return result, err
	}
	var out jobOutcome
	var collection continuationCollection
	if pending {
		if err := modernDraftGrant(dir, p, draftInitialPush, draftCreate, draftFastForward); err != nil {
			return result, err
		}
		out, collection, err = replayPrivateRepair(ctx, dir, p, false)
		if err != nil {
			return result, err
		}
		if out.Candidate != input.Candidate || input.Payload == nil || len(input.Findings) != 0 {
			return result, errors.New("accepted repair requires the exact inspected payload without public findings")
		}
	} else {
		if execution := selectedExecution(dir); execution != dir {
			p, err = readSealedJob(execution)
			if err != nil {
				return result, err
			}
		}
		out, err = verifiedContinuationTerminal(ctx, p.executionDir(), p, input.Candidate)
		if err != nil {
			return result, err
		}
		collection, _, err = verifyCollectionReceipt(p.executionDir(), p, out, true)
		if err != nil {
			return result, err
		}
		if p.hasPreDraftGrant() && out.Outcome == ownerFindingsOutcome && collection.Nonblocking == nil {
			return result, errors.New("pre-draft grant cannot publish unresolved findings")
		}
	}
	store := planningGit{dir: collection.Result.DeliveryGitDir, bare: true}
	entry, err := verifyContinuationDelivery(ctx, store, p, input.Candidate)
	if err != nil {
		return result, err
	}
	render := out
	if collection.Nonblocking != nil {
		if err := collection.replayNonblocking(ctx, p.executionDir(), p, out); err != nil {
			return result, err
		}
		if len(input.Findings) != 0 || input.Payload == nil {
			return result, errors.New("nonblocking draft requires inspected public text and no public findings")
		}
		// Only the renderer's local copy omits the privately classified reports.
		render.Reviews = nil
	} else if !pending && input.Payload != nil {
		return result, errors.New("unexpected nonblocking draft inspection")
	}
	locator := p.CommitID
	if pending {
		locator = out.Candidate
		actual, err := composeSpecEntry(ctx, store.dir, p.binding(), locator)
		if err != nil || actual != entry {
			return result, errors.Join(err, errors.New("repaired appendix differs from the approved entry"))
		}
	}
	body, err := input.inspectedBodyAt(ctx, p, render, store.dir, locator)
	if err != nil {
		return result, err
	}
	if input.Payload != nil && (input.Payload.TitleSHA256 != digestBytes([]byte(input.Title)) || input.Payload.BodySHA256 != digestBytes([]byte(body))) {
		return result, errors.New("draft title or rendered body differs from the inspected public payload")
	}
	var pass string
	if !pending && p.Stages != nil {
		if pass, err = deliveryFinal(ctx, p, out, collection); err != nil {
			return result, err
		}
		fresh, stop := metadataContext(checkerParent(ctx))
		defer stop()
		ctx = fresh
	}
	journal := publicationJournal{}
	intent := originalPublicationIntent(p, collection, entry)
	intent.Kind, intent.New, intent.Outgoing = "push", input.Candidate, &input.Outgoing
	if pending {
		repair, err := readOneOffContinuation(dir)
		if err != nil || continuationDigest(repair) != collection.RepairSHA256 {
			return result, errors.Join(err, errors.New("private repair changed before publication"))
		}
		if p.Stages != nil {
			if repair.Local == nil || repair.Local.Final == nil {
				return result, errors.New("missing private pass")
			}
			pass = repair.Local.Final.Pass
		}
		intent.Finalization = &draftFinalization{Original: repair.Decision.Candidate, Version: 1, Candidate: out.Candidate, Locator: locator, Receipt: continuationDigest(collection), Repair: collection.RepairSHA256, Request: continuationDigest(input), Payload: *input.Payload}
		if err := replaceJSON(dir, repairedRequestFile, ".publication-", input, true); err != nil {
			return result, err
		}
	}
	// Reject an unexpected repository, topic or PR before acquiring objects.
	readInitial := func(topic string) publicationReadStage {
		return func() (publicationObservation, error) {
			o, err := remote.observeInitial(ctx, intent)
			if err != nil {
				return o, err
			}
			if err := checkPublicationDefault(ctx, store, o.Refs.DefaultRef); err != nil {
				return o, err
			}
			repo := o.Refs.Draft.RepositoryID
			if intent.Before.Refs.Draft.RepositoryID != 0 {
				repo = intent.Before.Refs.Draft.RepositoryID
				if o.Refs.DefaultRef != intent.Before.Refs.DefaultRef {
					return o, errors.New("default branch changed during publication")
				}
			}
			return o, o.checkUnopened(intent.Destination, repo, intent.Base, topic)
		}
	}
	intent.Before, err = intent.observeBase(ctx, store, remote, p.BaseID, "push-before", "", readInitial(""))
	if err != nil {
		return result, err
	}
	pushed, err := journal.perform(dir, intent, pass, func() (publicationObservation, error) {
		pushErr := remote.push(ctx, intent.Destination, store, "", intent.New)
		after, observeErr := intent.observeBase(ctx, store, remote, intent.Before.Refs.GitBase, "push-after", "", readInitial(intent.New))
		return after, errors.Join(pushErr, observeErr)
	})
	if err != nil {
		return pushed, err
	}
	intent.Kind, intent.Old = "create", intent.New
	intent.Create = &draftCreation{input.Title, digestBytes([]byte(body)), input.Creator, time.Now().UTC().Truncate(time.Second)}
	intent.Before, err = intent.observeBase(ctx, store, remote, pushed.After.Refs.GitBase, "create-before", "", readInitial(intent.New))
	if err != nil {
		return result, err
	}
	if !sameUnopenedRefs(intent.Before.Refs, pushed.After.Refs) {
		return result, errors.New("repository and topic changed after the initial push")
	}
	return journal.perform(dir, intent, pass, func() (publicationObservation, error) {
		created, createErr := remote.create(ctx, intent, body)
		id := created.identity(intent.Before.Refs.Draft.RepositoryID)
		if err := created.checkCreation(intent, id); err != nil {
			return publicationObservation{}, errors.Join(createErr, err)
		}
		after, err := intent.observeBase(ctx, store, remote, intent.Before.Refs.GitBase, "create-after", created.Base.SHA, func() (publicationObservation, error) {
			o, err := remote.observeCreated(ctx, intent, id)
			if o.Refs.Draft != id || !o.Created.Equal(created.Created) {
				return o, errors.Join(err, errors.New("draft creation identity changed"))
			}
			if o.Refs.DefaultRef != intent.Before.Refs.DefaultRef {
				return o, errors.Join(err, errors.New("default branch changed during publication"))
			}
			return o, errors.Join(err, intent.checkEffectState(o))
		})
		return after, errors.Join(createErr, err)
	})
}

type publicationPullSide struct {
	Ref  string `json:"ref"`
	SHA  string `json:"sha"`
	Repo struct {
		ID       int64  `json:"id"`
		FullName string `json:"full_name"`
	} `json:"repo"`
}

type publicationPull struct {
	Number  int64               `json:"number"`
	NodeID  string              `json:"node_id"`
	URL     string              `json:"html_url"`
	Title   string              `json:"title"`
	Body    *string             `json:"body"`
	Created time.Time           `json:"created_at"`
	State   string              `json:"state"`
	Draft   bool                `json:"draft"`
	Base    publicationPullSide `json:"base"`
	Head    publicationPullSide `json:"head"`
	User    struct {
		Login string `json:"login"`
	} `json:"user"`
}

func (p publicationPull) identity(repositoryID int64) continuationDraft {
	return continuationDraft{repositoryID, p.Number, p.NodeID, p.URL}
}

func matchingPublicationPulls(ctx context.Context, destination draftIntent) ([]publicationPull, error) {
	host, repo, _ := strings.Cut(destination.Repository, "/")
	owner, _, _ := strings.Cut(repo, "/")
	query := url.Values{"state": {"all"}, "per_page": {"100"}, "head": {owner + ":" + strings.TrimPrefix(destination.TopicRef, "refs/heads/")}}
	var matches []publicationPull
	err := continuationAPI(ctx, host, "repos/"+repo+"/pulls?"+query.Encode(), &matches)
	if err != nil || matches == nil || len(matches) >= 100 {
		return nil, errors.Join(err, errors.New("could not enumerate all matching draft identities"))
	}
	return matches, nil
}

func verifyPublishedAppendix(ctx context.Context, i publicationIntent) (string, error) {
	digest, err := observePublishedAppendixAt(ctx, i, i.locator(), continuationAPI, i.Finalization != nil)
	if err != nil {
		return "", err
	}
	return digest, nil
}

type publicationAppendixContent struct {
	text    string
	present bool
}

func (c *publicationAppendixContent) UnmarshalJSON(data []byte) error {
	// Preserve the existing string decoder's treatment of null, while
	// distinguishing an absent value from a decoded empty file.
	if err := json.Unmarshal(data, &c.text); err != nil {
		return err
	}
	c.present = !bytes.Equal(data, []byte("null"))
	return nil
}

func observePublishedAppendix(ctx context.Context, i publicationIntent, read publicationRead, requireContent bool) (string, error) {
	return observePublishedAppendixAt(ctx, i, i.SpecCommit, read, requireContent)
}

func observePublishedAppendixAt(ctx context.Context, i publicationIntent, locator string, read publicationRead, requireContent bool) (string, error) {
	host, repo, _ := strings.Cut(i.Destination.Repository, "/")
	var blob struct {
		SHA      string                     `json:"sha"`
		Type     string                     `json:"type"`
		Encoding string                     `json:"encoding"`
		Content  publicationAppendixContent `json:"content"`
	}
	parts := strings.Split(i.SpecPath, "/")
	for n, part := range parts {
		parts[n] = url.PathEscape(part)
	}
	err := read(ctx, host, "repos/"+repo+"/contents/"+strings.Join(parts, "/")+"?ref="+locator, &blob)
	if err == nil && requireContent && !blob.Content.present {
		return "", errors.New("published appendix response is missing its content")
	}
	data, decodeErr := base64.StdEncoding.DecodeString(blob.Content.text)
	entry := strings.Fields(i.SpecEntry)
	digest := digestBytes(data)
	if err != nil || decodeErr != nil || len(entry) < 3 || blob.SHA != entry[2] ||
		blob.Type != "file" || blob.Encoding != "base64" || digest != i.SpecSHA256 {
		if err != nil || decodeErr != nil || blob.Encoding != "base64" || !blob.Content.present {
			digest = ""
		}
		return digest, errors.Join(err, decodeErr, errors.New("published immutable appendix differs from the approved spec"))
	}
	return digest, nil
}

func (hostContinuationRemote) observeInitial(ctx context.Context, i publicationIntent) (publicationObservation, error) {
	dest := i.Destination
	host, repo, _ := strings.Cut(dest.Repository, "/")
	var repository struct {
		ID            int64  `json:"id"`
		FullName      string `json:"full_name"`
		DefaultBranch string `json:"default_branch"`
	}
	var out publicationObservation
	if err := continuationAPI(ctx, host, "repos/"+repo, &repository); err != nil {
		return out, err
	}
	if repository.FullName != repo {
		return out, errors.New("publication repository does not match the sealed destination")
	}
	out.Refs = continuationObservation{
		Draft: continuationDraft{RepositoryID: repository.ID}, Repository: dest.Repository,
		BaseRef: dest.BaseRef, TopicRef: dest.TopicRef, DefaultRef: "refs/heads/" + repository.DefaultBranch,
	}
	matches, err := matchingPublicationPulls(ctx, dest)
	if err != nil {
		return out, err
	}
	out.MatchingPRs = new(len(matches))
	if err := observeContinuationGit(ctx, dest, &out.Refs); err != nil {
		return out, err
	}
	if i.Kind == "create" {
		out.AppendixSHA256, err = verifyPublishedAppendix(ctx, i)
	}
	return out, err
}

func (p publicationPull) checkCreation(i publicationIntent, id continuationDraft) error {
	d := i.Destination
	_, repo, _ := strings.Cut(d.Repository, "/")
	if id.Number <= 0 || !nonblank(id.NodeID) || id.URL != fmt.Sprintf("https://%s/pull/%d", d.Repository, id.Number) ||
		p.identity(id.RepositoryID) != id || p.Base.Repo.ID != id.RepositoryID || p.Head.Repo.ID != id.RepositoryID ||
		p.Base.Repo.FullName != repo || p.Head.Repo.FullName != repo || "refs/heads/"+p.Base.Ref != d.BaseRef ||
		"refs/heads/"+p.Head.Ref != d.TopicRef || p.Head.SHA != i.New || !exactPublicationOID(i.Base, p.Base.SHA) ||
		p.State != "open" || !p.Draft || p.Title != i.Create.Title || p.Body == nil || digestBytes([]byte(*p.Body)) != i.Create.BodySHA256 ||
		p.User.Login != i.Create.Creator || p.Created.Before(i.Create.Started) || p.Created.After(i.Create.Started.Add(operationTimeout)) {
		return errors.New("creation response differs from the approved draft")
	}
	return nil
}

func (hostContinuationRemote) create(ctx context.Context, i publicationIntent, body string) (publicationPull, error) {
	d := i.Destination
	host, repo, _ := strings.Cut(d.Repository, "/")
	request := struct {
		Title string `json:"title"`
		Body  string `json:"body"`
		Base  string `json:"base"`
		Head  string `json:"head"`
		Draft bool   `json:"draft"`
	}{i.Create.Title, body, strings.TrimPrefix(d.BaseRef, "refs/heads/"), strings.TrimPrefix(d.TopicRef, "refs/heads/"), true}
	var created publicationPull
	createErr := postContinuationAPI(ctx, host, "repos/"+repo+"/pulls", request, &created)
	return created, createErr
}

func (hostContinuationRemote) observeCreated(ctx context.Context, i publicationIntent, identity continuationDraft) (publicationObservation, error) {
	var out publicationObservation
	d := i.Destination
	matches, err := matchingPublicationPulls(ctx, d)
	if err != nil || len(matches) != 1 {
		return out, errors.Join(err, errors.New("did not observe one created draft"))
	}
	repoID := i.Before.Refs.Draft.RepositoryID
	if err := matches[0].checkCreation(i, identity); err != nil {
		return out, err
	}
	var detail publicationPull
	out.Refs, detail, err = observePublicationDraft(ctx, d, identity)
	if detail.identity(repoID) != identity || out.Refs.Draft != identity || matches[0].Base.SHA != detail.Base.SHA || !matches[0].Created.Equal(detail.Created) {
		return out, errors.Join(err, errors.New("final draft details differ from the created and listed draft identity"))
	}
	var bodyBytes []byte
	if detail.Body != nil {
		bodyBytes = []byte(*detail.Body)
	}
	if i.Finalization != nil && !strings.HasSuffix(string(bodyBytes), "\n\n"+approvedDraftLink(d, i.locator(), i.SpecPath)) {
		return out, errors.Join(err, errors.New("draft lacks the repaired appendix permalink"))
	}
	out.MatchingPRs, out.Title, out.BodySHA256 = new(len(matches)), detail.Title, digestBytes(bodyBytes)
	out.Creator, out.Created = detail.User.Login, detail.Created
	appendix, appendixErr := verifyPublishedAppendix(ctx, i)
	out.AppendixSHA256 = appendix
	return out, errors.Join(err, appendixErr)
}
