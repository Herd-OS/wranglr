package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

var reviewPasses = [...]string{"complexity", "correctness", "tests"}

const reviewSkill = "plugins/wranglr/skills/wranglr-review/SKILL.md"
const reviewManifestFile = "manifest.json"

const reviewResultSchema = `{
  "type":"object",
  "properties":{
    "pass":{"type":"string","enum":["complexity","correctness","tests"]},
    "candidate":{"type":"string"},
    "coverage":{"type":"string","enum":["complete","incomplete"]},
    "scope_covered":{"type":"string"},
    "gaps":{"type":"array","items":{"type":"object","properties":{"scope":{"type":"string"},"reason":{"type":"string"}},"required":["scope","reason"],"additionalProperties":false}},
    "findings":{"type":"array","items":{
      "type":"object",
      "properties":{
        "location":{"type":"object","properties":{
          "kind":{"type":"string","enum":["source","requirement","check"]},
          "revision":{"type":"string"},"reference":{"type":"string"},"position":{"type":"string"}
        },"required":["kind","revision","reference","position"],"additionalProperties":false},
        "observation":{"type":"string"},"impact":{"type":"string"},"suggestion":{"type":"string"}
      },"required":["location","observation","impact","suggestion"],"additionalProperties":false
    }}
  },"required":["pass","candidate","coverage","scope_covered","gaps","findings"],"additionalProperties":false
}`

type reviewSlot struct {
	reviewRecord
	Attempts []managedReviewAttempt `json:"attempts,omitempty"`
}

type reviewRecord struct {
	Seconds        int64          `json:"reservation_seconds,omitempty"`
	Identity       reviewIdentity `json:"identity,omitzero"`
	Elapsed        *int64         `json:"elapsed_seconds,omitempty"`
	EvidenceSHA256 string         `json:"evidence_sha256,omitempty"`
	RefusalSHA256  string         `json:"refusal_sha256,omitempty"`
}

type reviewIdentity struct {
	Pass             string     `json:"pass"`
	Candidate        string     `json:"candidate"`
	SpecMode         string     `json:"spec_mode"`
	CollectionSHA256 string     `json:"collection_sha256"`
	ManifestSHA256   string     `json:"manifest_sha256"`
	Role             fileDigest `json:"role"`
	Skill            fileDigest `json:"skill"`
	BriefSHA256      string     `json:"brief_sha256"`
	SchemaSHA256     string     `json:"schema_sha256"`
}

const managedReviewVersion = 1

type reviewProtocol struct {
	Version           int             `json:"version"`
	Ordinal           int             `json:"ordinal"`
	PredecessorSHA256 string          `json:"predecessor_evidence_sha256,omitempty"`
	Feedback          reviewRejection `json:"feedback,omitzero"`
}

type managedReviewAttempt struct {
	reviewRecord
	Protocol reviewProtocol `json:"protocol"`
	Verdict  reviewVerdict  `json:"verdict,omitzero"`
}

type reviewVerdict struct {
	RawSHA256 string          `json:"raw_sha256,omitempty"`
	Rejection reviewRejection `json:"rejection,omitzero"`
	Outcome   string          `json:"failure_outcome,omitempty"`
}

func (v reviewVerdict) accepted() bool {
	return v.RawSHA256 != "" && v.Rejection == (reviewRejection{})
}

type reviewDispatch struct {
	Terminal    *terminalReviewSource `json:"terminal_source,omitempty"`
	Protocol    reviewProtocol        `json:"managed_review,omitzero"`
	CheckNames  []string              `json:"approved_check_names,omitempty"`
	SaveContext bool                  `json:"save_context,omitempty"`
	reviewIdentity
	RoleFile        string     `json:"role_file"`
	SkillFile       string     `json:"skill_file"`
	CheckDir        string     `json:"check_directory"`
	ApprovedBundle  fileDigest `json:"approved_bundle"`
	CandidateBundle fileDigest `json:"candidate_bundle"`
}

type reviewManifest struct {
	Candidate        string                       `json:"candidate"`
	CollectionSHA256 string                       `json:"collection_sha256"`
	Checks           []implementationCheckReceipt `json:"checks"`
	Unrun            []string                     `json:"unrun"`
}

type reviewReceipt struct {
	Protocol    reviewProtocol               `json:"managed_review,omitzero"`
	Direct      *composeDirectReviewEvidence `json:"direct_launch,omitempty"`
	AuthRemoved bool                         `json:"copied_auth_removed,omitempty"`
	Saved       *savedReviewer               `json:"saved_context,omitempty"`
	Followup    *resolutionProof             `json:"followup,omitempty"`
	jobBinding
	reviewIdentity
	Attempt        int               `json:"attempt"`
	Mode           string            `json:"mode"`
	Codex          string            `json:"codex_version"`
	Root           string            `json:"native_root_id"`
	ElapsedMS      *int64            `json:"elapsed_milliseconds"`
	NativeExit     json.RawMessage   `json:"native_exit"`
	NativeStatus   string            `json:"native_status"`
	ReportSHA256   string            `json:"report_sha256"`
	Pre            reviewObservation `json:"pre"`
	Post           reviewObservation `json:"post"`
	Context        jobContext        `json:"context"`
	ApprovalPolicy string            `json:"approval_policy"`
	FreshHome      bool              `json:"fresh_home_verified"`
	IsolatedInputs bool              `json:"allowlisted_inputs_verified"`
	ResolvedRole   fileDigest        `json:"discovered_role,omitzero"`
	ResolvedSkill  fileDigest        `json:"discovered_skill,omitzero"`
	InvokedRole    string            `json:"invoked_role,omitempty"`
	Assignments    int               `json:"assignments,omitempty"`
	Route          string            `json:"route"`
}

type reviewObservation struct {
	Baseline       string    `json:"verified_baseline,omitempty"`
	PacketSHA256   string    `json:"read_only_packet_sha256,omitempty"`
	Boundary       string    `json:"boundary_instance"`
	Authority      reviewGit `json:"authoritative_git"`
	View           reviewGit `json:"view_git"`
	WriterFenced   bool      `json:"writer_fenced"`
	Quiescent      bool      `json:"quiescent"`
	ReadOnlyTree   bool      `json:"read_only_tree"`
	ReadOnlyGit    bool      `json:"read_only_git"`
	ReadOnlyChecks bool      `json:"read_only_checks"`
	ManifestSHA256 string    `json:"manifest_sha256"`
}

type reviewGit struct {
	Checkout         string `json:"checkout_identity"`
	Workdir          string `json:"working_directory"`
	Ref              string `json:"direct_ref"`
	Candidate        string `json:"candidate"`
	Commit           string `json:"commit"`
	Parent           string `json:"parent"`
	SpecSHA256       string `json:"spec_sha256"`
	SpecMode         string `json:"spec_mode"`
	VerifiedHistory  bool   `json:"verified_history"`
	CleanIndex       bool   `json:"clean_index"`
	CleanWorktree    bool   `json:"clean_complete_worktree"`
	SelfContainedGit bool   `json:"self_contained_git"`
}

type reviewResult struct {
	Pass      string          `json:"pass"`
	Candidate string          `json:"candidate"`
	Coverage  string          `json:"coverage"`
	Scope     string          `json:"scope_covered"`
	Gaps      []reviewGap     `json:"gaps"`
	Findings  []reviewFinding `json:"findings"`
}

type reviewGap struct {
	Scope  string `json:"scope"`
	Reason string `json:"reason"`
}

type reviewFinding struct {
	Location    reviewLocation `json:"location"`
	Observation string         `json:"observation"`
	Impact      string         `json:"impact"`
	Suggestion  string         `json:"suggestion"`
}

type reviewLocation struct {
	Kind      string  `json:"kind"`
	Revision  *string `json:"revision"`
	Reference string  `json:"reference"`
	Position  *string `json:"position"`
}

func nonblank(s string) bool { return strings.TrimSpace(s) != "" }

// The version 1 classes and their validation order form the retry protocol.
type reviewClass string

const (
	reviewSyntax           reviewClass = "invalid_json_syntax"
	reviewShape            reviewClass = "invalid_report_shape"
	reviewPassField        reviewClass = "invalid_pass"
	reviewCandidateField   reviewClass = "invalid_candidate"
	reviewScope            reviewClass = "invalid_scope"
	reviewCoverage         reviewClass = "invalid_coverage"
	reviewGapScope         reviewClass = "invalid_gap_scope"
	reviewGapReason        reviewClass = "invalid_gap_reason"
	reviewObservationField reviewClass = "invalid_observation"
	reviewImpact           reviewClass = "invalid_impact"
	reviewSuggestion       reviewClass = "invalid_suggestion"
	reviewKind             reviewClass = "invalid_location_kind"
	reviewRevision         reviewClass = "invalid_location_revision"
	reviewPosition         reviewClass = "invalid_location_position"
	reviewRequirement      reviewClass = "invalid_requirement_reference"
	reviewCheck            reviewClass = "invalid_check_reference"
	reviewSource           reviewClass = "invalid_source_reference"
)

type reviewRejection struct {
	Class reviewClass `json:"class"`
	Index int         `json:"index"`
	Field string      `json:"field"`
}

func (class reviewClass) diagnostic(index int) reviewRejection {
	var field string
	switch class {
	case reviewSyntax, reviewShape:
		field = "$"
	case reviewPassField:
		field = "pass"
	case reviewCandidateField:
		field = "candidate"
	case reviewScope:
		field = "scope_covered"
	case reviewCoverage:
		field = "coverage"
	case reviewGapScope:
		field = "gaps[%d].scope"
	case reviewGapReason:
		field = "gaps[%d].reason"
	case reviewObservationField:
		field = "findings[%d].observation"
	case reviewImpact:
		field = "findings[%d].impact"
	case reviewSuggestion:
		field = "findings[%d].suggestion"
	case reviewKind:
		field = "findings[%d].location.kind"
	case reviewRevision:
		field = "findings[%d].location.revision"
	case reviewPosition:
		field = "findings[%d].location.position"
	case reviewRequirement, reviewCheck, reviewSource:
		field = "findings[%d].location.reference"
	}
	if strings.Contains(field, "%d") {
		if index < 0 || index >= smallFileLimit {
			return reviewRejection{}
		}
		field = fmt.Sprintf(field, index)
	} else if index != -1 || field == "" {
		return reviewRejection{}
	}
	return reviewRejection{class, index, field}
}

func (r reviewRejection) valid() bool {
	return r != (reviewRejection{}) && r == r.Class.diagnostic(r.Index)
}

func (r reviewRejection) Error() string {
	return fmt.Sprintf("%s at %s", r.Class, r.Field)
}

func validateReviewResult(ctx context.Context, data []byte, store string, req jobRequest, checks []implementationCheck) (reviewResult, error) {
	var report reviewResult
	managed := req.Review.Protocol.Version != 0
	if managed && (!utf8.Valid(data) || !json.Valid(data)) {
		return report, reviewSyntax.diagnostic(-1)
	}
	if err := decodeJobJSONWithKeys(data, &report, true); err != nil {
		if managed {
			return report, reviewShape.diagnostic(-1)
		}
		return report, err
	}
	if report.Gaps == nil || report.Findings == nil {
		if managed {
			return report, reviewShape.diagnostic(-1)
		}
		return report, errors.New("invalid review scope, coverage or candidate")
	}
	switch {
	case report.Pass != req.Review.Pass:
		return report, reviewPassField.diagnostic(-1)
	case report.Candidate != req.Review.Candidate:
		return report, reviewCandidateField.diagnostic(-1)
	case !nonblank(report.Scope):
		return report, reviewScope.diagnostic(-1)
	case !slices.Contains([]string{"complete", "incomplete"}, report.Coverage) ||
		(report.Coverage == "complete") != (len(report.Gaps) == 0):
		return report, reviewCoverage.diagnostic(-1)
	}
	for i, gap := range report.Gaps {
		switch {
		case !nonblank(gap.Scope):
			return report, reviewGapScope.diagnostic(i)
		case !nonblank(gap.Reason):
			return report, reviewGapReason.diagnostic(i)
		}
	}
	knownPaths := make(map[[2]string]bool)
	for i, finding := range report.Findings {
		switch {
		case !nonblank(finding.Observation):
			return report, reviewObservationField.diagnostic(i)
		case !nonblank(finding.Impact):
			return report, reviewImpact.diagnostic(i)
		case !nonblank(finding.Suggestion):
			return report, reviewSuggestion.diagnostic(i)
		}
		if err := finding.Location.check(ctx, store, req, checks, knownPaths, i); err != nil {
			return report, err
		}
	}
	return report, nil
}

func (location reviewLocation) check(ctx context.Context, store string, req jobRequest, checks []implementationCheck, knownPaths map[[2]string]bool, index int) error {
	var revisions []string
	switch location.Kind {
	case "requirement":
		revisions = []string{req.Commit}
	case "check":
		revisions = []string{req.Review.Candidate}
	case "source":
		baseline := req.Parent
		if req.Start != "" {
			baseline = req.reviewBaseline()
		}
		revisions = []string{req.Review.Candidate, baseline}
		if req.hasReviewPredecessor() {
			revisions = append(revisions, req.Start)
		}
	default:
		return reviewKind.diagnostic(index)
	}
	if location.Revision == nil || !slices.Contains(revisions, *location.Revision) {
		return reviewRevision.diagnostic(index)
	}
	if location.Position == nil || location.Kind == "check" && *location.Position != "" ||
		location.Kind != "check" && !nonblank(*location.Position) {
		return reviewPosition.diagnostic(index)
	}
	name := location.Reference
	switch location.Kind {
	case "requirement":
		if name != req.SpecPath {
			return reviewRequirement.diagnostic(index)
		}
	case "check":
		if !slices.ContainsFunc(checks, func(c implementationCheck) bool { return c.Name == name }) {
			return reviewCheck.diagnostic(index)
		}
	case "source":
		if !nonblank(name) || name == "." || path.IsAbs(name) || strings.HasPrefix(name, "../") ||
			name == ".." || path.Clean(name) != name || strings.ContainsRune(name, 0) {
			return reviewSource.diagnostic(index)
		}
		key := [2]string{*location.Revision, name}
		if !knownPaths[key] {
			exists, err := reviewSourceBlob(ctx, store, key[0], key[1], req.Review.Protocol.Version)
			if err != nil {
				return err
			}
			if !exists {
				return reviewSource.diagnostic(index)
			}
			knownPaths[key] = true
		}
	}
	return nil
}

func reviewSourceBlob(ctx context.Context, store, revision, name string, version int) (bool, error) {
	if version == 0 {
		kind, err := implementationGitOutput(ctx, store, "cat-file", "-t", revision+":"+name)
		return err == nil && kind == "blob\n", nil
	}
	entry, err := implementationGitOutput(ctx, store, "ls-tree", "-z", "--full-tree", revision, "--", name)
	if err != nil || entry == "" {
		return false, err
	}
	metadata, entryPath, ok := strings.Cut(entry, "\t")
	fields := strings.Fields(metadata)
	if !ok || entryPath != name+"\x00" || len(fields) != 3 {
		return false, errors.New("unexpected Git source inspection output")
	}
	if fields[1] != "blob" {
		return false, nil
	}
	kind, err := implementationGitOutput(ctx, store, "cat-file", "-t", fields[2])
	if err == nil && kind != "blob\n" {
		err = errors.New("Git source blob differs from its tree entry")
	}
	return err == nil, err
}

func reviewAsset(pass string) string { return "wranglr-review-" + pass + ".toml" }

func stageReviewAssets(evidence string, resolution bool) error {
	dir := filepath.Join(evidence, "review-assets")
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	assets := []string{reviewSkill}
	for _, pass := range reviewPasses {
		assets = append(assets, "plugins/wranglr/agents/"+reviewAsset(pass))
	}
	for _, name := range assets {
		data, err := jobInstruction(name, resolution)
		if err != nil {
			return err
		}
		if err := writeSyncedFile(filepath.Join(dir, path.Base(name)), data); err != nil {
			return err
		}
	}
	return errors.Join(syncDirectory(dir), verifyReviewAssets(evidence, resolution))
}

func verifyReviewAssets(evidence string, resolution bool) error {
	for _, pass := range reviewPasses {
		if _, _, err := reviewAssets(evidence, pass, resolution, identifyFile); err != nil {
			return err
		}
	}
	return nil
}

func reviewAssets(evidence, pass string, resolution bool, identify inputIdentifier) (role, skill fileDigest, err error) {
	roleName := reviewAsset(pass)
	roleData, err := jobInstruction("plugins/wranglr/agents/"+roleName, resolution)
	if err != nil {
		return role, skill, err
	}
	skillData, err := jobInstruction(reviewSkill, resolution)
	if err != nil {
		return role, skill, err
	}
	role = fileDigest{"agents/" + roleName, digestBytes(roleData)}
	skill = fileDigest{"skills/wranglr-review/SKILL.md", digestBytes(skillData)}
	dir, err := jobEvidenceDirectory(evidence, "review-assets")
	if err != nil {
		return role, skill, err
	}
	return role, skill, verifyStagedFiles(dir, []fileDigest{{roleName, role.SHA256}, {"SKILL.md", skill.SHA256}}, identify)
}
