package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
)

const (
	managedDraftStopSummaryFile = "managed-draft-stop-summary.json"
	managedDraftStopSummaryName = "Managed Draft Stop Summary"
	managedDraftStopHeading     = "## " + managedDraftStopSummaryName
	managedDraftStopReason      = "fresh_review_finding"
	managedDraftStopMessage     = "Automatic repair stopped at the review gate. The published head is unchanged."
)

type managedDraftStopInput struct {
	OriginalJob string                `json:"original_job"`
	RepairJob   string                `json:"repair_job"`
	Reservation string                `json:"reservation"`
	Claim       string                `json:"claim_sha256"`
	Candidate   string                `json:"candidate"`
	Reason      string                `json:"reason"`
	Draft       draftPublicationInput `json:"original_draft_request"`
}

type managedDraftStopBinding struct {
	Original    publicationIntent       `json:"original_creation"`
	Publication string                  `json:"publication_sha256"`
	Authority   string                  `json:"authority_sha256"`
	Reservation string                  `json:"reservation_sha256"`
	Closure     continuationClosure     `json:"closure"`
	Reason      string                  `json:"reason"`
	Refs        continuationObservation `json:"refs"`
	OwnedSHA256 string                  `json:"owned_sha256"`
}

type managedDraftStopIntent struct {
	Binding       managedDraftStopBinding `json:"binding"`
	Before        publicationObservation  `json:"before"`
	DesiredSHA256 string                  `json:"desired_body_sha256"`
}

type managedDraftStopRecord struct {
	Intent      managedDraftStopIntent  `json:"intent"`
	Disposition *publicationDisposition `json:"disposition,omitempty"`
}

type managedDraftStopRemote interface {
	observeStopSummary(context.Context, publicationIntent, continuationDraft) (publicationObservation, string, error)
	patchStopSummary(context.Context, draftIntent, continuationDraft, string) error
}

func (hostContinuationRemote) observeStopSummary(ctx context.Context, intent publicationIntent, draft continuationDraft) (publicationObservation, string, error) {
	refs, detail, err := observePublicationDraft(ctx, intent.Destination, draft)
	o := publicationObservation{
		Refs: refs, BodySHA256: digestBytes([]byte(detail.Body)), Title: detail.Title,
		Creator: detail.User.Login, Created: detail.Created,
	}
	if err != nil {
		return o, detail.Body, err
	}
	o.AppendixSHA256, err = verifyPublishedAppendix(ctx, intent)
	return o, detail.Body, err
}

type managedDraftStopPatch struct {
	Body string `json:"body"`
}

func (hostContinuationRemote) patchStopSummary(ctx context.Context, destination draftIntent, draft continuationDraft, body string) error {
	return patchManagedDraftStopSummary(ctx, destination, draft, body, githubPublicationAPI)
}

func patchManagedDraftStopSummary(ctx context.Context, destination draftIntent, draft continuationDraft, body string,
	request func(context.Context, string, string, string, any, any) error) error {
	host, repo, _ := strings.Cut(destination.Repository, "/")
	var result publicationPull
	return request(ctx, host, http.MethodPatch, fmt.Sprintf("repos/%s/pulls/%d", repo, draft.Number),
		managedDraftStopPatch{Body: body}, &result)
}

func verifyManagedDraftStop(ctx context.Context, dir, repairDir string, input managedDraftStopInput) (managedDraftStopBinding, string, string, error) {
	var binding managedDraftStopBinding
	p, err := readSealedJob(dir)
	if err != nil {
		return binding, "", "", err
	}
	if err := modernDraftGrant(dir, p, draftStopSummary); err != nil {
		return binding, "", "", err
	}
	journal, draft, pubSHA, err := readOriginalDraft(dir, p, input.Draft.Candidate)
	if err != nil {
		return binding, "", "", err
	}
	var r continuationReservation
	if err := readJobJSON(dir, continuationFile, &r); err != nil {
		return binding, "", "", err
	}
	if input.Reason != managedDraftStopReason || !r.Decision.AutomaticReviewRepair ||
		r.Version != 1 || !proposalDigest.MatchString(input.Reservation) || r.ID != input.Reservation ||
		!proposalDigest.MatchString(input.Claim) || r.Claim != input.Claim ||
		r.OriginalHandoff != handoffDigest(p) || r.PublicationSHA256 != pubSHA || r.Closed == nil ||
		r.Decision.OriginalJob != p.JobID || r.Decision.Candidate != input.Draft.Candidate ||
		r.Job != input.RepairJob || r.Base != p.BaseID || r.SpecCommit != p.CommitID ||
		r.SpecPath != p.SpecPath || r.SpecSHA256 != p.Approval.Binding.SHA256 {
		return binding, "", "", errors.New("requires the exact claimed automatic review repair and original publication journal")
	}
	if err := r.Observed.check(draft, *p.DraftIntent, p.BaseID, r.Decision.Candidate); err != nil {
		return binding, "", "", err
	}
	out, err := verifiedContinuationTerminal(ctx, dir, p, r.Decision.Candidate)
	if err != nil || out.Outcome != ownerFindingsOutcome || out.Validation != "passed" ||
		continuationDigest(out) != r.TerminalSHA256 {
		return binding, "", "", errors.Join(err, errors.New("original published checks, reviews or cleanup changed"))
	}
	if err := r.Decision.verifyFinding(ctx, dir, p, out); err != nil {
		return binding, "", "", err
	}
	collected, collectionSHA, err := verifyContinuationCollection(dir, p, out)
	if err != nil || collectionSHA != r.CollectionSHA256 {
		return binding, "", "", errors.Join(err, errors.New("original for-draft collection changed"))
	}
	store := planningGit{dir: collected.Result.DeliveryGitDir, bare: true}
	entry, err := verifyContinuationDelivery(ctx, store, p, out.Candidate)
	if err != nil || entry != r.SpecEntry {
		return binding, "", "", errors.Join(err, errors.New("original delivered spec or history changed"))
	}
	if err := journal.checkDelivery(ctx, collected, entry); err != nil {
		return binding, "", "", err
	}
	created := journal.Effects[1].Intent
	if input.Draft.Outgoing != *created.Outgoing || input.Draft.Title != created.Create.Title ||
		input.Draft.Creator != created.Create.Creator {
		return binding, "", "", errors.New("original inspected request does not match the recorded creation")
	}
	body, err := input.Draft.inspectedBody(ctx, p, out, store.dir)
	if err != nil || digestBytes([]byte(body)) != created.Create.BodySHA256 {
		return binding, "", "", errors.Join(err, errors.New("original inspected body does not match the confirmed creation"))
	}
	binding = managedDraftStopBinding{
		Original: created, Publication: pubSHA, Authority: continuationDigest(p.draftDecisionEvidence()),
		Reservation: r.digest(), Closure: *r.Closed, Reason: input.Reason, Refs: r.Observed,
	}
	// The exact created body's generated range runs from its heading to EOF.
	_, findingsSection, ok := strings.Cut(body, "\n\n"+draftFindingsHeading+"\n\n")
	_, bullets, hasBullets := strings.Cut(findingsSection, "\n\n")
	if !ok || !hasBullets || bullets == "" {
		return binding, "", "", errors.New("original creation lacks the generated findings section")
	}
	owned := draftFindingsHeading + "\n\n" + findingsSection
	binding.OwnedSHA256 = digestBytes([]byte(owned))
	return binding, owned, bullets, verifyManagedDraftStopClosure(ctx, repairDir, p, r, input)
}

func verifyManagedDraftStopClosure(ctx context.Context, dir string, original approvedPlan, r continuationReservation, input managedDraftStopInput) error {
	if err := checkContinuationTemps(dir); err != nil {
		return err
	}
	p, err := readSealedJob(dir)
	if err != nil {
		return err
	}
	if !p.isContinuation() || p.Repair.OriginalJob != original.JobID || p.Repair.Reservation != r.ID ||
		p.RepairProof.IntentSHA256 != r.digest() || preparedDigest(p.preparedPlan) != r.Prepared ||
		handoffDigest(p) != r.Claim || p.BaseID != original.BaseID || p.CommitID != original.CommitID ||
		p.RepairProof.Start != r.Decision.Candidate || p.SpecPath != original.SpecPath ||
		p.Approval.Binding.SHA256 != original.Approval.Binding.SHA256 || p.Approval.Decision != original.Approval.Decision ||
		input.Candidate == r.Decision.Candidate {
		return errors.New("linked job differs from the exact original approval and claimed repair")
	}
	out, err := verifiedContinuationTerminal(ctx, dir, p, input.Candidate)
	if err != nil || out.Outcome != ownerFindingsOutcome || out.Validation != "passed" {
		return errors.Join(err, errors.New("requires passing repair checks and complete reviews with a fresh finding"))
	}
	closure, err := continuationClosureForOutcome(p, out)
	if err != nil || closure.TerminalSHA256 != continuationDigest(out) || !reflect.DeepEqual(*r.Closed, closure) {
		return errors.Join(err, errors.New("linked terminal closure or reconciled consumption changed"))
	}
	return nil
}

func managedDraftSummaryRange(head, bullets string) string {
	return fmt.Sprintf("%s\n\n%s\n\nVerification of the current published head %s: required checks passed. The complexity, correctness, and test reviews completed with open findings.\n\n**Open findings at the current published head**\n\n%s",
		managedDraftStopHeading, managedDraftStopMessage, head, bullets)
}

func draftBodyLineStart(body string, start int) bool {
	return start == 0 || body[start-1] == '\n'
}

func trimDraftLineEnding(text string) (string, bool) {
	if rest, ok := strings.CutPrefix(text, "\r\n"); ok {
		return rest, true
	}
	return strings.CutPrefix(text, "\n")
}

func countDraftHeading(body, heading string) int {
	title := strings.TrimPrefix(heading, "## ")
	count := 0
	var previous string
	for raw := range strings.SplitSeq(body, "\n") {
		line := strings.TrimSpace(raw)
		marker := len(line) - len(strings.TrimLeft(line, "#"))
		if marker > 0 && marker <= 6 && len(line) > marker &&
			(line[marker] == ' ' || line[marker] == '\t') &&
			strings.EqualFold(strings.TrimSpace(strings.TrimRight(line[marker:], "#")), title) {
			count++
		}
		if line != "" && (strings.Trim(line, "-") == "" || strings.Trim(line, "=") == "") &&
			strings.EqualFold(previous, title) {
			count++
		}
		previous = line
	}
	return count
}

func ownedDraftRange(body, heading, alternate, owned, link string) (int, error) {
	start, appendix := strings.Index(body, owned), strings.Index(body, link)
	if countDraftHeading(body, heading) != 1 || countDraftHeading(body, alternate) != 0 ||
		start < 0 || strings.Count(body, owned) != 1 || !draftBodyLineStart(body, start) ||
		appendix < 0 || strings.Count(body, link) != 1 || !draftBodyLineStart(body, appendix) ||
		(appendix >= start && appendix < start+len(owned)) {
		return 0, errors.New("missing, duplicate or edited managed section or approved spec link")
	}
	if suffix := body[appendix+len(link):]; suffix != "" {
		if _, ok := trimDraftLineEnding(suffix); !ok {
			return 0, errors.New("approved spec link must be on its own line")
		}
	}
	if suffix := body[start+len(owned):]; suffix != "" {
		rest, first := trimDraftLineEnding(suffix)
		_, second := trimDraftLineEnding(rest)
		if !first || !second {
			return 0, errors.New("managed section must end at EOF or a blank-line separator")
		}
	}
	return start, nil
}

func (b managedDraftStopBinding) checkObservation(o publicationObservation, body string) error {
	d := b.Original.Destination
	if err := o.Refs.check(b.Refs.Draft, d, b.Original.Base, b.Original.New); err != nil {
		return err
	}
	if o.Refs != b.Refs || o.AppendixSHA256 != b.Original.SpecSHA256 ||
		o.BodySHA256 != digestBytes([]byte(body)) {
		return errors.New("draft refs, body or approved appendix differ from the verified delivery")
	}
	return nil
}

func refreshManagedDraftStopSummary(ctx context.Context, input managedDraftStopInput, remote managedDraftStopRemote) (publicationDisposition, error) {
	result, err := performManagedDraftStopSummary(ctx, input, remote)
	if err != nil {
		err = fmt.Errorf("%s: %w", managedDraftStopSummaryName, err)
	}
	return result, err
}

func performManagedDraftStopSummary(ctx context.Context, input managedDraftStopInput, remote managedDraftStopRemote) (publicationDisposition, error) {
	var result publicationDisposition
	dir, unlock, err := lockJob(input.OriginalJob)
	if err != nil {
		return result, err
	}
	defer unlock()
	if err := errors.Join(checkContinuationTemps(dir), requireAbsent(dir, repairRecordFile)); err != nil {
		return result, err
	}
	repairDir, release, err := lockJob(input.RepairJob)
	if err != nil {
		return result, err
	}
	defer release()
	binding, original, bullets, err := verifyManagedDraftStop(ctx, dir, repairDir, input)
	if err != nil {
		return result, err
	}
	replacement := managedDraftSummaryRange(binding.Original.New, bullets)
	// The appendix locator is the exact line generated by inspectedBody.
	link := approvedDraftLink(binding.Original.Destination, binding.Original.SpecCommit, binding.Original.SpecPath)
	var recorded managedDraftStopRecord
	alreadyAttempted := requireAbsent(dir, managedDraftStopSummaryFile) != nil
	if alreadyAttempted {
		data, err := readBoundedJobFile(dir, managedDraftStopSummaryFile, true)
		if err != nil {
			return result, err
		}
		if err := decodeJobJSONWithKeys(data, &recorded, true); err != nil {
			return result, err
		}
		d := recorded.Disposition
		if !reflect.DeepEqual(recorded.Intent.Binding, binding) || d == nil || d.Outcome != "confirmed" ||
			d.Reason != "" || d.IntentSHA256 != continuationDigest(recorded.Intent) ||
			d.After.BodySHA256 != recorded.Intent.DesiredSHA256 || d.After.Refs != binding.Refs ||
			d.After.AppendixSHA256 != binding.Original.SpecSHA256 {
			return result, errors.New("an outstanding or conflicting summary intent requires publication reconciliation")
		}
	}
	observe := func() (publicationObservation, string, error) {
		o, body, err := remote.observeStopSummary(ctx, binding.Original, binding.Refs.Draft)
		return o, body, errors.Join(err, binding.checkObservation(o, body))
	}
	before, body, err := observe()
	if err != nil {
		return result, err
	}
	if alreadyAttempted {
		if _, err := ownedDraftRange(body, managedDraftStopHeading, draftFindingsHeading, replacement, link); err != nil {
			return result, err
		}
		result = *recorded.Disposition
		result.Outcome, result.After = "no_op", before
		return result, nil
	}
	start, err := ownedDraftRange(body, draftFindingsHeading, managedDraftStopHeading, original, link)
	if err != nil {
		return result, err
	}
	desired := body[:start] + replacement + body[start+len(original):]
	recorded.Intent = managedDraftStopIntent{binding, before, digestBytes([]byte(desired))}
	save := func() error {
		return replaceJSON(dir, managedDraftStopSummaryFile, ".publication-", recorded, true)
	}
	if err := save(); err != nil {
		return result, fmt.Errorf("summary intent is uncertain: %w", err)
	}
	after, latest, effectErr := observe()
	if effectErr == nil && (!reflect.DeepEqual(before, after) || latest != body) {
		effectErr = errors.New("draft changed before the edit")
	}
	if effectErr == nil {
		editErr := remote.patchStopSummary(ctx, binding.Original.Destination, binding.Refs.Draft, desired)
		after, latest, effectErr = observe()
		effectErr = errors.Join(editErr, effectErr)
		if latest != desired {
			effectErr = errors.Join(effectErr, errors.New("did not observe the exact desired draft body"))
		}
	}
	result = publicationDisposition{IntentSHA256: continuationDigest(recorded.Intent), After: after, Outcome: "confirmed"}
	if effectErr != nil {
		result.Outcome, result.Reason = "unresolved", effectErr.Error()
	}
	recorded.Disposition = &result
	if err := save(); err != nil {
		return result, fmt.Errorf("summary disposition is uncertain: %w", err)
	}
	if effectErr != nil {
		return result, fmt.Errorf("summary effect is fenced: %w", effectErr)
	}
	return result, nil
}
