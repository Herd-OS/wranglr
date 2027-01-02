package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
)

const draftPreparationFile = "draft-prepared.json"
const draftReviewFile = "draft-reviewed.json"
const sealedDraftPreparationPrefix = "sealed:"

type reviewedDraft struct {
	Binding proposalBinding `json:"binding"`
	Digest  string          `json:"draft_review_sha256"`
}

func (p preparedPlan) checkFreshDraftReview(approval planningApproval, requirePin bool) error {
	if approval.DraftReviewSHA256 == "" {
		return nil // The local-only choice conveys no draft authority.
	}
	var review reviewedDraft
	err := readJobJSON(p.directory(), draftReviewFile, &review)
	if errors.Is(err, os.ErrNotExist) && !requirePin {
		return nil // Some approvals predate the review pin.
	}
	if err != nil || review != (reviewedDraft{approval.Binding, string(approval.DraftReviewSHA256)}) {
		return errors.New("draft_review_sha256 must match the exact recorded draft review")
	}
	return nil
}

// A retained pin or decision still applies if the handoff claims an older
// approval. A local selection may leave a review pin without a decision.
func (p approvedPlan) verifySealedDraftApproval() error {
	if p.DraftIntent == nil {
		return nil
	}
	dir := p.directory()
	if p.requiresDraftReviewPin() {
		return modernDraftGrant(dir, p, draftInitialPush, draftCreate, draftFastForward)
	}
	if err := p.checkFreshDraftReview(p.Approval, false); err != nil {
		return err
	}
	if p.Approval.DraftOwnerResponse != "" || requireAbsent(dir, draftDecisionFile) != nil {
		return modernDraftGrant(dir, p, draftInitialPush, draftCreate, draftFastForward)
	}
	return nil
}

type draftIntent struct {
	Repository   string `json:"repository"`
	PushEndpoint string `json:"push_endpoint"`
	Transport    string `json:"transport"`
	BaseRef      string `json:"base_ref"`
	TopicRef     string `json:"topic_ref"`
}

type draftReviewHash string

func (h *draftReviewHash) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil || !proposalDigest.MatchString(value) {
		return errors.New("draft_review_sha256 must be a lowercase hexadecimal SHA-256 digest")
	}
	*h = draftReviewHash(value)
	return nil
}

var draftRepository = regexp.MustCompile(`^([A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)*)/([A-Za-z0-9-]+/[A-Za-z0-9_.-]+)$`)

func (d draftIntent) validate(brief planningBrief) error {
	parts := draftRepository.FindStringSubmatch(d.Repository)
	if parts == nil || strings.HasSuffix(d.Repository, "/.") || strings.HasSuffix(d.Repository, "/..") {
		return errors.New("draft_intent repository must identify GitHub as HOST/OWNER/REPO")
	}
	host, path := parts[1], parts[2]
	// Match literal endpoint forms without URL rewriting or normalization.
	endpoint := strings.TrimSuffix(d.PushEndpoint, ".git")
	switch {
	case d.Transport == "https" && endpoint == "https://"+d.Repository:
	case d.Transport == "ssh" && (endpoint == "git@"+host+":"+path || endpoint == "ssh://git@"+d.Repository):
	default:
		return errors.New("draft_intent push endpoint must directly name the repository using the specified nonsecret HTTPS or SSH transport")
	}
	if d.TopicRef != "refs/heads/"+brief.TopicBranch || !strings.HasPrefix(d.BaseRef, "refs/heads/") ||
		d.BaseRef == "refs/heads/" || d.BaseRef == d.TopicRef {
		return errors.New("draft_intent requires distinct full destination base and prepared topic refs")
	}
	return nil
}

func (p preparedPlan) checkDraftPreparation(dir string) error {
	_, err := p.draftPreparationSealed(dir)
	return err
}

func (p preparedPlan) draftPreparationSealed(dir string) (bool, error) {
	if p.DraftIntent == nil {
		return false, requireAbsent(dir, draftPreparationFile)
	}
	var digest string
	if err := readJSON(dir, draftPreparationFile, &digest); err != nil {
		return false, fmt.Errorf("verify original draft preparation: %w", err)
	}
	want := preparedDigest(p)
	if digest == want {
		return false, nil
	}
	if p.Version == 1 && digest == sealedDraftPreparationPrefix+want {
		return true, nil
	}
	return false, errors.New("draft preparation changed; prepare a fresh job for review")
}

// draftBaseRef inverts the named remote's local fetch mappings. A tracking
// ref can have a different name from the branch that populates it.
func (g planningGit) draftBaseRef(localRef, remote, branch string) (string, error) {
	if remote == "" {
		return localRef, nil
	}
	raw, err := g.output("config", "--null", "--get-all", "remote."+remote+".fetch")
	if gitExited(err, 1) {
		return "refs/heads/" + branch, nil
	}
	if err != nil {
		return "", err
	}
	var resolved string
	refspecs := strings.Split(strings.TrimSuffix(raw, "\x00"), "\x00")
	for _, spec := range refspecs {
		source, dest, found := strings.Cut(strings.TrimPrefix(spec, "+"), ":")
		capture, matches := matchRefspec(dest, localRef)
		if !found || !matches {
			continue
		}
		candidate := strings.Replace(source, "*", capture, 1)
		if !strings.HasPrefix(candidate, "refs/heads/") || (resolved != "" && resolved != candidate) {
			return "", errors.New("draft_intent tracking base does not resolve to one remote heads ref")
		}
		resolved = candidate
	}
	for _, spec := range refspecs {
		if pattern, negative := strings.CutPrefix(spec, "^"); negative {
			if _, matches := matchRefspec(pattern, resolved); matches {
				return "", errors.New("draft_intent tracking base is excluded by the remote fetch mapping")
			}
		}
	}
	if _, err := g.output("check-ref-format", resolved); err != nil {
		return "", errors.New("draft_intent tracking base does not resolve to one valid remote heads ref")
	}
	return resolved, nil
}

func matchRefspec(pattern, ref string) (string, bool) {
	prefix, suffix, wildcard := strings.Cut(pattern, "*")
	if !wildcard {
		return "", pattern == ref
	}
	remainder, ok := strings.CutPrefix(ref, prefix)
	if !ok {
		return "", false
	}
	return strings.CutSuffix(remainder, suffix)
}

func (p preparedPlan) legacyDraftReviewDigest(binding proposalBinding) string {
	data, _ := json.Marshal(struct {
		PreparedSHA256 string          `json:"prepared_sha256"`
		Binding        proposalBinding `json:"binding"`
	}{preparedDigest(p), binding})
	return digestBytes(data)
}

func (p preparedPlan) draftReviewDigest(binding proposalBinding) string {
	return continuationDigest(struct {
		PreparedSHA256 string          `json:"prepared_sha256"`
		Binding        proposalBinding `json:"binding"`
		Effects        []draftEffect   `json:"effects"`
	}{preparedDigest(p), binding, []draftEffect{draftInitialPush, draftCreate, draftFastForward, draftStopSummary}})
}

const automaticRepairLimit = 3

type draftRoundPolicy struct {
	Version           int                 `json:"version"`
	Attempts          int                 `json:"total_attempts"`
	PrivateRepair     bool                `json:"private_in_scope_repair"`
	FinalFastForwards int                 `json:"same_draft_fast_forwards"`
	StopBodyUpdates   int                 `json:"stop_body_updates"`
	ValidationRepairs validationAllowance `json:"validation_repairs,omitempty"`
}

func (p preparedPlan) roundPolicy() draftRoundPolicy {
	return draftRoundPolicy{2, automaticRepairLimit, true, 1, 1, p.Limits.ValidationRepairs}
}

// Keep the original post-draft policy hash reproducible for older seals.
func (p preparedPlan) legacyRoundsDigest(binding proposalBinding) string {
	return continuationDigest(struct {
		DraftReview string           `json:"draft_review_sha256"`
		Policy      draftRoundPolicy `json:"policy"`
	}{p.draftReviewDigest(binding), p.roundPolicy()})
}

// A fresh rounds-only review requires the retained pin and owner response.
func (p preparedPlan) fallbackDraftReviewDigest(binding proposalBinding) string {
	return continuationDigest(struct {
		Rounds string `json:"rounds_only_draft_review_sha256"`
	}{p.legacyRoundsDigest(binding)})
}

func (p preparedPlan) reviewedDraftFallback(a planningApproval) bool {
	return string(a.DraftReviewSHA256) == p.fallbackDraftReviewDigest(a.Binding)
}

type preDraftPolicy struct {
	Slots         int    `json:"slots"`
	Eligibility   string `json:"eligibility"`
	Scope         string `json:"scope"`
	ActiveSeconds int64  `json:"cumulative_active_seconds"`
}

func (p preparedPlan) cappedPreDraftPolicy() preDraftPolicy {
	return preDraftPolicy{
		Slots: 1, ActiveSeconds: *p.Limits.ActiveSeconds,
		Eligibility: "First personal Linux amd64 Managed Compose v2 candidate with passing ordered checks, " +
			"three complete independent reviews, no resolution or generic corrections, confirmed removal and no publication",
		Scope: "One private writer for all verified in-scope blockers (1-3), then rerun all checks and focused reviews. " +
			"Require Lead acceptance before initial push and draft. No further writer or publication of blockers.",
	}
}

const allBlockerRepairScope = "One private writer for all verified in-scope blockers regardless of count, within existing assignment, time and evidence limits, then rerun all checks and focused reviews. " +
	"Require Lead acceptance before initial push and draft. No further writer or publication of blockers."

func (p preparedPlan) preDraftPolicy() preDraftPolicy {
	validation := "passing results for the exact ordered project checks from the verified runner"
	if len(p.RequiredChecks) == 0 {
		validation = "an authenticated no_checks_required collection for the explicit empty project plan"
	}
	return preDraftPolicy{
		Slots: 1, ActiveSeconds: *p.Limits.ActiveSeconds,
		Eligibility: "First personal Linux amd64 Managed Compose v2 candidate with " + validation +
			", three complete independent reviews, no resolution or generic corrections, confirmed removal and no publication",
		Scope: allBlockerRepairScope,
	}
}

func (p preparedPlan) legacyPreDraftPolicy() preDraftPolicy {
	policy := p.cappedPreDraftPolicy()
	policy.Scope = allBlockerRepairScope
	return policy
}

func (p preparedPlan) roundsDraftReviewDigest(binding proposalBinding) string {
	return p.preDraftReviewDigest(binding, p.preDraftPolicy())
}

func (p preparedPlan) preDraftReviewDigest(binding proposalBinding, policy preDraftPolicy) string {
	return continuationDigest(struct {
		Original string         `json:"original_draft_review_sha256"`
		Repair   preDraftPolicy `json:"pre_draft_repair"`
	}{p.legacyRoundsDigest(binding), policy})
}

// Reconstruct only the policy bound by the original review. A newer CLI
// must never widen a retained seal.
func (p preparedPlan) reviewedPreDraftPolicy(a planningApproval) *preDraftPolicy {
	if a.DraftReviewSHA256 == "" {
		return nil
	}
	for _, policy := range []preDraftPolicy{p.preDraftPolicy(), p.legacyPreDraftPolicy(), p.cappedPreDraftPolicy()} {
		if string(a.DraftReviewSHA256) == p.preDraftReviewDigest(a.Binding, policy) {
			return &policy
		}
	}
	return nil
}

func (p approvedPlan) hasPreDraftGrant() bool {
	return p.reviewedPreDraftPolicy(p.Approval) != nil
}

func (p preparedPlan) supportsDraftRounds(config cookbookConfig) bool {
	return p.Setup.hasBoundManagedRunner() && p.Limits.CorrectionsPerCategory != nil && *p.Limits.CorrectionsPerCategory == 0 &&
		config.Version == jobAgreement && config.Runner == composeRunner &&
		config.implementationEnabled() && config.ImplementationReviews && !config.ImplementationReviewResolution
}

func (p preparedPlan) canReviewDraftRounds() bool {
	if p.Setup.Runner != composeRunner {
		return false
	}
	project, err := projectAt(p.Source)
	if err != nil {
		return false
	}
	book, err := project.match(p.Setup)
	return err == nil && p.supportsDraftRounds(book.Config)
}

func (p approvedPlan) hasDraftRounds() bool {
	return p.requiresDraftReviewPin() || string(p.Approval.DraftReviewSHA256) == p.legacyRoundsDigest(p.Approval.Binding)
}

func (p approvedPlan) requiresDraftReviewPin() bool {
	return p.hasPreDraftGrant() || p.reviewedDraftFallback(p.Approval)
}

func (p approvedPlan) verifyRoundGrant(dir string) error {
	if !p.hasDraftRounds() || !p.Setup.hasBoundManagedRunner() || *p.Limits.CorrectionsPerCategory != 0 {
		return errors.New("automatic rounds require the original sealed three-attempt Managed Compose draft policy")
	}
	return modernDraftGrant(dir, p, draftInitialPush, draftCreate, draftFastForward, draftStopSummary)
}

// draftAuthority is for seals already validated by checkApproval. A nil
// intent with authority identifies a legacy seal requiring its original grant.
func (p approvedPlan) draftAuthority() (*draftIntent, bool) {
	if p.Approval.DraftReviewSHA256 != "" {
		return p.DraftIntent, true
	}
	return nil, p.PublicationAuthorized
}

const draftDecisionFile = "draft-decision.json"
const draftDecisionTemp = ".draft-decision-"

type draftEffect string

const (
	draftInitialPush draftEffect = "initial_topic_push"
	draftCreate      draftEffect = "draft_create"
	draftFastForward draftEffect = "ordinary_in_scope_topic_fast_forward"
	draftStopSummary draftEffect = "managed_draft_stop_summary_body_only"
)

type draftDecisionEvidence struct {
	HandoffSHA256  string            `json:"handoff_sha256"`
	Decision       string            `json:"decision"`
	ReviewedSHA256 draftReviewHash   `json:"reviewed_sha256"`
	Binding        proposalBinding   `json:"binding"`
	Destination    draftIntent       `json:"destination"`
	Response       string            `json:"response"`
	Effects        []draftEffect     `json:"effects"`
	PreDraft       *preDraftPolicy   `json:"pre_draft_repair,omitempty"`
	RoundPolicy    *draftRoundPolicy `json:"automatic_repair_policy,omitempty"`
}

func exactDraftSelection(response, repository string) bool {
	if response == "Start implementation and open a draft PR" || response == "Open a draft PR" {
		return true
	}
	// Preserve whitespace handling for previously accepted selections.
	switch strings.TrimSpace(response) {
	case "1", "Run the job and open a draft PR", "Run the job and open a draft PR (in " + repository + ")":
		return true
	default:
		return false
	}
}

func (p approvedPlan) draftDecisionEvidence() draftDecisionEvidence {
	effects := []draftEffect{draftInitialPush, draftCreate, draftFastForward}
	if p.hasDraftRounds() || string(p.Approval.DraftReviewSHA256) == p.draftReviewDigest(p.Approval.Binding) {
		effects = append(effects, draftStopSummary)
	}
	var policy *draftRoundPolicy
	if p.hasDraftRounds() {
		policy = new(p.roundPolicy())
	}
	pre := p.reviewedPreDraftPolicy(p.Approval)
	return draftDecisionEvidence{
		HandoffSHA256: handoffDigest(p), Decision: p.Approval.Decision,
		ReviewedSHA256: p.Approval.DraftReviewSHA256, Binding: p.Approval.Binding,
		Destination: *p.DraftIntent, Response: p.Approval.DraftOwnerResponse,
		Effects: effects, RoundPolicy: policy, PreDraft: pre,
	}
}

func (p approvedPlan) verifyDraftDecisionEvidence(dir string, effects ...draftEffect) error {
	if p.DraftIntent == nil || !exactDraftSelection(p.Approval.DraftOwnerResponse, p.DraftIntent.Repository) {
		return errors.New("the modern sealed draft lacks an exact unrestricted owner decision")
	}
	data, err := readBoundedJobFile(dir, draftDecisionFile, true)
	if err != nil {
		return fmt.Errorf("read sealed draft decision evidence: %w", err)
	}
	var evidence draftDecisionEvidence
	if err := decodeJobJSONWithKeys(data, &evidence, true); err != nil {
		return err
	}
	want := p.draftDecisionEvidence()
	if !slices.Equal(want.Effects, evidence.Effects) &&
		(p.hasDraftRounds() || !slices.Equal([]draftEffect{draftInitialPush, draftCreate, draftFastForward}, evidence.Effects)) {
		return errors.New("sealed draft decision has unexpected publication effects")
	}
	for _, effect := range effects {
		if !slices.Contains(evidence.Effects, effect) {
			return errors.New("requested effect is outside the exact owner draft decision")
		}
	}
	want.Effects, evidence.Effects = nil, nil
	if continuationDigest(want) != continuationDigest(evidence) {
		return errors.New("sealed draft decision evidence differs from the exact original owner decision")
	}
	return nil
}
