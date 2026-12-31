package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	managedDraftStopSummaryFile = "managed-draft-stop-summary.json"
	managedDraftStopSummaryName = "Managed Draft Stop Summary"
	managedDraftStopHeading     = "## " + managedDraftStopSummaryName
	managedDraftStopReason      = "fresh_review_finding"
	managedDraftStopMessage     = "Automatic repair stopped at the review gate. The published head is unchanged."
)

type managedDraftStopInput struct {
	RoundTip    string                `json:"round_tip_sha256,omitempty"`
	OriginalJob string                `json:"original_job"`
	RepairJob   string                `json:"repair_job"`
	Reservation string                `json:"reservation"`
	Claim       string                `json:"claim_sha256"`
	Candidate   string                `json:"candidate"`
	Reason      string                `json:"reason"`
	Draft       draftPublicationInput `json:"original_draft_request"`
}

type managedDraftStopBinding struct {
	Inspection  string                  `json:"staged_inspection_sha256,omitempty"`
	RoundTip    string                  `json:"round_tip_sha256,omitempty"`
	EmptyChecks bool                    `json:"sealed_empty_checks,omitempty"`
	Original    publicationIntent       `json:"original_creation"`
	Publication string                  `json:"publication_sha256"`
	Authority   string                  `json:"authority_sha256"`
	Reservation string                  `json:"reservation_sha256"`
	Closure     continuationClosure     `json:"closure"`
	Reason      string                  `json:"reason"`
	Refs        continuationObservation `json:"refs"`
	OwnedSHA256 string                  `json:"owned_sha256"`

	created time.Time // Recovered from the journal bound by Publication.
}

type managedDraftStopIntent struct {
	Binding       managedDraftStopBinding `json:"binding"`
	Before        publicationObservation  `json:"before"`
	DesiredSHA256 string                  `json:"desired_body_sha256"`
}

type managedDraftStopRecord struct {
	Intent            managedDraftStopIntent  `json:"intent"`
	Disposition       *publicationDisposition `json:"disposition,omitempty"`
	FailedObservation *publicationObservation `json:"failed_observation,omitempty"`
}

func readStopSummaryAPI(ctx context.Context, host, path string, result any) error {
	var raw json.RawMessage
	if err := continuationAPI(ctx, host, path, &raw); err != nil {
		return err
	}
	if err := checkStopSummaryJSONText(raw); err != nil {
		return err
	}
	if err := validateJSONKeys(json.NewDecoder(bytes.NewReader(raw)), false, foldJSONFieldName); err != nil {
		return err
	}
	return json.Unmarshal(raw, result)
}

// RawMessage has validated the JSON syntax and retained the original bytes.
// Check string escapes before decoding can replace invalid text with U+FFFD.
func checkStopSummaryJSONText(data []byte) error {
	if !utf8.Valid(data) {
		return errors.New("invalid UTF-8 in draft summary observation")
	}
	unpaired := errors.New("unpaired UTF-16 surrogate in draft summary observation")
	expectLow := false
	for {
		escape := bytes.IndexByte(data, '\\')
		if escape < 0 {
			break
		}
		if expectLow && (escape != 0 || data[escape+1] != 'u') {
			return unpaired
		}
		kind := data[escape+1]
		data = data[escape+2:]
		if kind != 'u' {
			continue
		}
		unit, err := strconv.ParseUint(string(data[:4]), 16, 16)
		if err != nil {
			return err
		}
		data = data[4:]
		low := 0xdc00 <= unit && unit <= 0xdfff
		if expectLow != low {
			return unpaired
		}
		expectLow = 0xd800 <= unit && unit <= 0xdbff
	}
	if expectLow {
		return unpaired
	}
	return nil
}

func observeStopSummary(ctx context.Context, intent publicationIntent, draft continuationDraft) (publicationObservation, string, error) {
	refs, detail, err := readPublicationDraft(ctx, intent.Destination, draft, readStopSummaryAPI, true)
	o := publicationObservation{Refs: refs, Title: detail.Title, Creator: detail.User.Login, Created: detail.Created}
	var body string
	if detail.Body != nil {
		body = *detail.Body
		o.BodySHA256 = digestBytes([]byte(body))
	}
	if err != nil {
		return o, body, fmt.Errorf("observe draft identity and refs: %w", err)
	}
	if detail.Body == nil {
		return o, body, errors.New("draft response is missing its body")
	}
	o.AppendixSHA256, err = observePublishedAppendix(ctx, intent, readStopSummaryAPI, true)
	if err != nil {
		return o, body, fmt.Errorf("observe approved appendix: %w", err)
	}
	return o, body, nil
}

type managedDraftStopPatch struct {
	Body string `json:"body"`
}

func patchStopSummary(ctx context.Context, destination draftIntent, draft continuationDraft, body string) error {
	host, repo, _ := strings.Cut(destination.Repository, "/")
	var result publicationPull
	return githubPublicationAPI(ctx, host, http.MethodPatch, fmt.Sprintf("repos/%s/pulls/%d", repo, draft.Number),
		managedDraftStopPatch{Body: body}, &result)
}

func verifyManagedDraftStop(ctx context.Context, dir, repairDir string, input managedDraftStopInput) (managedDraftStopBinding, string, string, error) {
	var binding managedDraftStopBinding
	p, err := readSealedJob(dir)
	if err != nil {
		return binding, "", "", err
	}
	if input.RoundTip != "" {
		return verifyRoundStop(ctx, dir, repairDir, p, input)
	}
	if err := modernDraftGrant(dir, p, draftStopSummary); err != nil {
		return binding, "", "", err
	}
	journal, draft, pubSHA, err := readOriginalDraft(dir, p, input.Draft.Candidate)
	if err != nil {
		return binding, "", "", err
	}
	r, err := readLegacyContinuation(dir)
	if err != nil {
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
	p, err = selectedPlan(p)
	if err != nil {
		return binding, "", "", err
	}
	out, err := verifiedContinuationTerminal(ctx, p.executionDir(), p, r.Decision.Candidate)
	if err != nil || out.Outcome != ownerFindingsOutcome || out.Validation != "passed" ||
		continuationDigest(out) != r.TerminalSHA256 {
		return binding, "", "", errors.Join(err, errors.New("original published checks, reviews or cleanup changed"))
	}
	if err := r.Decision.verifyFinding(ctx, dir, p, out); err != nil {
		return binding, "", "", err
	}
	collected, collectionSHA, err := verifyContinuationCollection(p.executionDir(), p, out)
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
	binding = managedDraftStopBinding{
		Original: journal.Effects[1].Intent, Publication: pubSHA, Authority: continuationDigest(p.draftDecisionEvidence()),
		Reservation: r.digest(), Closure: *r.Closed, Reason: input.Reason, Refs: r.Observed,
		created: journal.Effects[1].Disposition.After.Created,
	}
	if err := verifyManagedDraftStopClosure(ctx, repairDir, p, r, input); err != nil {
		return binding, "", "", err
	}
	return bindManagedDraftStopBody(ctx, p, out, store.dir, input, binding)
}

func bindManagedDraftStopBody(ctx context.Context, p approvedPlan, out jobOutcome, store string,
	input managedDraftStopInput, binding managedDraftStopBinding) (managedDraftStopBinding, string, string, error) {
	created := binding.Original
	if input.Draft.Outgoing != *created.Outgoing || input.Draft.Title != created.Create.Title ||
		input.Draft.Creator != created.Create.Creator {
		return binding, "", "", errors.New("original inspected request does not match the recorded creation")
	}
	body, err := input.Draft.inspectedBody(ctx, p, out, store)
	if err != nil || digestBytes([]byte(body)) != created.Create.BodySHA256 {
		return binding, "", "", errors.Join(err, errors.New("original inspected body does not match the confirmed creation"))
	}
	// The exact created body's generated range runs from its heading to EOF.
	_, findingsSection, ok := strings.Cut(body, "\n\n"+draftFindingsHeading+"\n\n")
	_, bullets, hasBullets := strings.Cut(findingsSection, "\n\n")
	if !ok || !hasBullets || bullets == "" {
		return binding, "", "", errors.New("original creation lacks the generated findings section")
	}
	owned := draftFindingsHeading + "\n\n" + findingsSection
	binding.OwnedSHA256 = digestBytes([]byte(owned))
	return binding, owned, bullets, nil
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

func (b managedDraftStopBinding) summaryRange(bullets string) string {
	message := managedDraftStopMessage
	if b.RoundTip != "" {
		var reason string
		switch b.Reason {
		case "active_limit":
			reason = "the active-time limit was reached"
		case "attempt_limit":
			reason = "the attempt limit was reached"
		case "ineligible_terminal":
			reason = "it could not complete"
		case "nonprogress", "unchanged_tree", "earlier_tree", "recurrence":
			reason = "it did not make enough progress"
		default:
			reason = "it could not safely continue"
		}
		message = "Automatic repair stopped because " + reason + ". The published head is unchanged."
	}
	checks := "required checks passed"
	if b.EmptyChecks {
		checks = "the approval specified no required checks"
	}
	return fmt.Sprintf("%s\n\n%s\n\nVerification of the current published head %s: %s. The complexity, correctness, and test reviews completed with open findings.\n\n**Open findings at the current published head**\n\n%s",
		managedDraftStopHeading, message, b.Original.New, checks, bullets)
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

func draftATXTitle(line string) (string, bool) {
	marker := len(line) - len(strings.TrimLeft(line, "#"))
	if marker == 0 || marker > 6 || (marker < len(line) && line[marker] != ' ' && line[marker] != '\t') {
		return "", false
	}
	title := strings.TrimSpace(line[marker:])
	if unclosed := strings.TrimRight(title, "#"); unclosed == "" || strings.HasSuffix(unclosed, " ") || strings.HasSuffix(unclosed, "\t") {
		title = strings.TrimSpace(unclosed)
	}
	return title, true
}

var draftThematicBreak = regexp.MustCompile(`^(?:-(?:[ \t]*-){2,}|\*(?:[ \t]*\*){2,}|_(?:[ \t]*_){2,})[ \t]*$`)

var draftListMarker = regexp.MustCompile(`^(?:[-+*]|[0-9]{1,9}[.)])(?:[ \t]|$)`)

// Check both owned locations and possible competing headings in one pass,
// skipping literal code. Unsupported raw markup can conceal competing headings.
func checkDraftBlocks(body string, section, link int, heading, alternate string) error {
	title := strings.TrimPrefix(heading, "## ")
	other := strings.TrimPrefix(alternate, "## ")
	managedTitle := func(text string) bool {
		text = strings.Join(strings.Fields(text), " ")
		return strings.EqualFold(text, title) || strings.EqualFold(text, other)
	}
	ambiguous := errors.New("managed section and approved spec link must be standalone Markdown in a supported body")
	duplicate := errors.New("duplicate or edited managed section heading")
	checkHeading := func(name string) error {
		if managedTitle(name) {
			return duplicate
		}
		if strings.ContainsAny(name, "*_~`[]\\&") {
			return ambiguous // Inline markup may render another managed heading.
		}
		return nil
	}
	blockStart, list, indented, plain := true, false, false, false
	var fence string
	var paragraph []string
	var quotedParagraph bool
	offset, listIndent := 0, 0
	for raw := range strings.SplitSeq(body, "\n") {
		at := offset
		offset += len(raw) + 1
		// A column-zero ATX heading can interrupt a paragraph. The
		// link can follow a known block boundary or plain prose.
		if (at == section || at == link) && fence != "" ||
			at == link && !(blockStart || indented || plain) {
			return ambiguous
		}
		line := strings.TrimSuffix(raw, "\r")
		if strings.ContainsRune(line, '\r') {
			return ambiguous
		}
		trimmed := strings.TrimLeft(line, " \t")
		indent := line[:len(line)-len(trimmed)]
		codeIndent := len(indent) >= 4 || strings.ContainsRune(indent, '\t')
		if fence != "" {
			if !codeIndent && strings.HasPrefix(trimmed, fence) &&
				strings.Trim(strings.TrimLeft(trimmed, fence[:1]), " \t") == "" {
				fence, blockStart = "", true
			}
			continue
		}
		if trimmed == "" {
			blockStart, plain, paragraph = true, false, nil
			continue
		}
		// Only a simple root ordered item with a known wider content indent
		// establishes that four-space code is outside the list.
		outdented := listIndent > len(indent) && !strings.ContainsRune(indent, '\t')
		if codeIndent && (indented || (blockStart && (!list || outdented))) {
			blockStart, indented, plain, paragraph = false, true, false, nil
			list, listIndent = false, 0
			continue
		}
		blockStart, indented = blockStart || indented, false
		if blockStart && indent == "" {
			list = false
		}
		listIndent = 0
		if !codeIndent {
			if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
				marker := trimmed[:1]
				run := len(trimmed) - len(strings.TrimLeft(trimmed, marker))
				if marker != "`" || !strings.Contains(trimmed[run:], "`") {
					if list && indent != "" {
						return ambiguous // Could open inside a list.
					}
					fence, list, blockStart, plain, paragraph = trimmed[:run], false, false, false, nil
					continue
				}
			}
		}
		if comment, ok := strings.CutPrefix(trimmed, "<!--"); ok && !codeIndent && (blockStart || indent == "" || (plain && !list)) {
			if _, tail, closed := strings.Cut(comment, "-->"); closed && strings.TrimSpace(tail) == "" {
				if indent == "" {
					list = false
				}
				blockStart, plain, paragraph, quotedParagraph = true, false, nil, false
				continue
			}
		}
		if !safeDraftBlockLine(trimmed, blockStart && !codeIndent) {
			return ambiguous
		}
		if name, atx := draftATXTitle(trimmed); atx && !codeIndent {
			if at != section {
				if err := checkHeading(name); err != nil {
					return err
				}
			}
			blockStart, plain, paragraph = true, false, nil
			continue
		}
		unquoted := strings.TrimLeft(trimmed, "> \t")
		underline := strings.TrimRight(unquoted, " \t")
		quoted := unquoted != trimmed
		hadParagraph := len(paragraph) != 0
		if quoted != quotedParagraph {
			paragraph = nil
		}
		quotedParagraph = quoted
		thematic := !codeIndent && draftThematicBreak.MatchString(trimmed)
		if underline != "" && (strings.Trim(underline, "-") == "" || strings.Trim(underline, "=") == "") {
			// Quoted paragraphs may have lazy continuations. Here an
			// indented underline is also outside proven literal code.
			if (quoted && hadParagraph) || (list && indent != "" && (!thematic || len(indent) >= 2)) {
				return ambiguous
			}
			if !codeIndent && len(paragraph) != 0 {
				if err := checkHeading(strings.Join(paragraph, " ")); err != nil {
					return err
				}
				blockStart, plain, paragraph = true, false, nil
				continue
			}
		}
		if thematic {
			if len(indent) < 2 {
				list = false
			}
			blockStart, plain, paragraph = true, false, nil
			continue
		}
		item := draftListMarker.FindString(unquoted)
		listItem := item != "" && unquoted == trimmed
		if blockStart && !list && indent == "" && listItem && len(item) > 4 &&
			item[0] >= '0' && item[0] <= '9' && strings.HasSuffix(item, " ") &&
			len(trimmed) > len(item) && trimmed[len(item)] != ' ' && trimmed[len(item)] != '\t' {
			listIndent = len(item)
		}
		container := listItem || strings.HasPrefix(trimmed, ">") || (list && indent != "")
		if marker := strings.IndexByte(trimmed, '#'); container && marker >= 0 {
			if name, atx := draftATXTitle(trimmed[marker:]); atx {
				if err := checkHeading(name); err != nil {
					return err
				}
			}
		}
		plain = (blockStart || plain) && !container && !strings.ContainsAny(trimmed, "`[]\\$<")
		list = list || listItem
		// Check possible setext headings in quoted or listed text as well.
		if item != "" {
			paragraph = nil
		}
		paragraph = append(paragraph, strings.TrimSpace(unquoted[len(item):]))
		blockStart = false
	}
	return nil
}

func safeDraftBlockLine(line string, paragraphStart bool) bool {
	lastMarker := max(strings.LastIndexByte(line, '<'), strings.LastIndex(line, "$$"))
	for lastMarker >= 0 {
		length := len(line)
		// Support literal inline syntax on a line that starts a paragraph.
		// Across lines, backticks may belong to an earlier code span.
		marker := strings.IndexByte(line, '`')
		if !paragraphStart || marker < 0 || strings.ContainsAny(line[:marker], "<\\") ||
			strings.Contains(line[:marker], "$$") {
			return false
		}
		tail := strings.TrimLeft(line[marker:], "`")
		width := len(line) - marker - len(tail)
		for {
			next := strings.IndexByte(tail, '`')
			if next < 0 {
				return false
			}
			line = strings.TrimLeft(tail[next:], "`")
			if len(tail)-next-len(line) == width {
				break
			}
			tail = line
		}
		lastMarker -= length - len(line)
	}
	return true
}

func ownedDraftRange(body, heading, alternate, owned, link string) (int, error) {
	start, appendix := strings.Index(body, owned), strings.Index(body, link)
	if start < 0 || strings.Count(body, owned) != 1 || !draftBodyLineStart(body, start) ||
		appendix < 0 || strings.Count(body, link) != 1 || !draftBodyLineStart(body, appendix) ||
		(appendix >= start && appendix < start+len(owned)) {
		return 0, errors.New("missing, duplicate or edited managed section or approved spec link")
	}
	if suffix := body[appendix+len(link):]; suffix != "" {
		if _, newline := trimDraftLineEnding(suffix); !newline {
			return 0, errors.New("approved spec link must be on its own line")
		}
	}
	if suffix := body[start+len(owned):]; suffix != "" {
		rest, newline := trimDraftLineEnding(suffix)
		first, _, _ := strings.Cut(rest, "\n")
		if !newline || strings.Trim(first, " \t\r") != "" {
			return 0, errors.New("managed section must end at EOF or a blank-line separator")
		}
		// Blank lines alone can leave a Markdown list or its last item open.
		for raw := range strings.SplitSeq(rest, "\n") {
			line := strings.TrimSuffix(raw, "\r")
			if strings.Trim(line, " \t") == "" {
				continue
			}
			// A thematic break with at most one leading space is
			// outside the generated bullets' two-space content margin.
			if draftThematicBreak.MatchString(strings.TrimPrefix(line, " ")) {
				break
			}
			if line != strings.TrimLeft(line, " \t") || draftListMarker.MatchString(line) {
				return 0, errors.New("following content may continue the managed findings list")
			}
			break
		}
	}
	if err := checkDraftBlocks(body, start, appendix, heading, alternate); err != nil {
		return 0, err
	}
	return start, nil
}

func (b managedDraftStopBinding) checkObservation(o publicationObservation) error {
	if err := o.Refs.check(b.Refs.Draft, b.Original.Destination, b.Original.Base, b.Original.New); err != nil {
		return err
	}
	if o.Refs != b.Refs || o.AppendixSHA256 != b.Original.SpecSHA256 || !proposalDigest.MatchString(o.BodySHA256) {
		return errors.New("draft refs, body or approved appendix differ from the verified delivery")
	}
	if !nonblank(o.Title) || o.Creator != b.Original.Create.Creator || o.Created.IsZero() || !o.Created.Equal(b.created) {
		return errors.New("draft response is missing or contradicts required PR metadata")
	}
	return nil
}

func refreshManagedDraftStopSummary(ctx context.Context, input managedDraftStopInput) (publicationDisposition, error) {
	result, err := performManagedDraftStopSummary(ctx, input)
	if err != nil {
		err = fmt.Errorf("%s: %w", managedDraftStopSummaryName, err)
	}
	return result, err
}

func performManagedDraftStopSummary(ctx context.Context, input managedDraftStopInput) (publicationDisposition, error) {
	var result publicationDisposition
	if input.OriginalJob == input.RepairJob {
		return result, errors.New("stop summary requires a distinct linked job")
	}
	repairDir, release, err := lockJob(input.RepairJob)
	if err != nil {
		return result, err
	}
	defer release()
	dir, unlock, err := lockJob(input.OriginalJob)
	if err != nil {
		return result, err
	}
	defer unlock()
	if err := errors.Join(checkContinuationTemps(dir), requireAbsent(dir, repairRecordFile)); err != nil {
		return result, err
	}
	binding, original, bullets, err := verifyManagedDraftStop(ctx, dir, repairDir, input)
	if err != nil {
		return result, err
	}
	replacement := binding.summaryRange(bullets)
	// The appendix locator is the exact line generated by inspectedBody.
	link := approvedDraftLink(binding.Original.Destination, binding.Original.SpecCommit, binding.Original.SpecPath)
	readRecord := func(dst *managedDraftStopRecord) error {
		data, err := readBoundedJobFile(dir, managedDraftStopSummaryFile, true)
		if err != nil {
			return err
		}
		return decodeJobJSONWithKeys(data, dst, true)
	}
	var recorded managedDraftStopRecord
	alreadyAttempted := requireAbsent(dir, managedDraftStopSummaryFile) != nil
	if alreadyAttempted {
		if err := readRecord(&recorded); err != nil {
			return result, err
		}
		d := recorded.Disposition
		if continuationDigest(recorded.Intent.Binding) != continuationDigest(binding) || d == nil || d.Outcome != "confirmed" ||
			d.Reason != "" || recorded.FailedObservation != nil || d.IntentSHA256 != continuationDigest(recorded.Intent) ||
			binding.checkObservation(recorded.Intent.Before) != nil || binding.checkObservation(d.After) != nil ||
			d.After.Title != recorded.Intent.Before.Title || d.After.BodySHA256 != recorded.Intent.DesiredSHA256 {
			return result, errors.New("an outstanding or conflicting summary intent requires publication reconciliation")
		}
	}
	observe := func() (publicationObservation, string, error) {
		o, body, err := observeStopSummary(ctx, binding.Original, binding.Refs.Draft)
		if err == nil {
			err = binding.checkObservation(o)
		}
		return o, body, err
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
	// Both job locks are still held. Replay the selected staged stop after
	// each observation that could otherwise authorize an intent or edit.
	replay := func(pending bool) error {
		if binding.Inspection == "" {
			return nil
		}
		fresh, owned, items, err := verifyManagedDraftStop(ctx, dir, repairDir, input)
		if err != nil {
			return err
		}
		if continuationDigest(fresh) != continuationDigest(binding) || owned != original || fresh.summaryRange(items) != replacement {
			return errors.New("staged stop selection or summary payload changed")
		}
		if !pending {
			return requireAbsent(dir, managedDraftStopSummaryFile)
		}
		var saved managedDraftStopRecord
		if err := readRecord(&saved); err != nil || continuationDigest(saved) != continuationDigest(recorded) {
			return errors.New("pending stop summary intent changed")
		}
		return nil
	}
	if err := replay(false); err != nil {
		return result, err
	}
	save := func() error {
		return replaceJSON(dir, managedDraftStopSummaryFile, ".publication-", recorded, true)
	}
	if err := save(); err != nil {
		return result, fmt.Errorf("summary intent is uncertain: %w", err)
	}
	after := before
	recheck := func(stage, expectedBody string) error {
		observation, latest, err := observe()
		if err == nil && observation.Title != before.Title {
			err = errors.New("draft title changed")
		}
		if err == nil && latest != expectedBody {
			err = errors.New("did not observe the exact expected draft body")
		}
		if err != nil {
			recorded.FailedObservation = &observation
			return fmt.Errorf("%s observation failed: %w", stage, err)
		}
		after = observation
		return nil
	}
	effectErr := recheck("pre-edit", body)
	if effectErr == nil {
		if err := replay(true); err != nil {
			return result, err
		}
		editErr := patchStopSummary(ctx, binding.Original.Destination, binding.Refs.Draft, desired)
		if editErr != nil {
			editErr = fmt.Errorf("body PATCH failed: %w", editErr)
		}
		effectErr = errors.Join(editErr, recheck("post-edit", desired))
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
