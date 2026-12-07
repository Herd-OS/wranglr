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
	Seconds        int64          `json:"reservation_seconds"`
	Identity       reviewIdentity `json:"identity"`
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

type reviewDispatch struct {
	SaveContext bool `json:"save_context,omitempty"`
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

func readReviewResult(ctx context.Context, dir, store string, req jobRequest, checks []implementationCheck) (reviewResult, string, error) {
	var report reviewResult
	data, err := readJobBytes(dir, "result.json")
	if err != nil {
		return report, "", err
	}
	if err := decodeJobJSONWithKeys(data, &report, true); err != nil {
		return report, "", err
	}
	if report.Pass != req.Review.Pass || report.Candidate != req.Review.Candidate || !nonblank(report.Scope) ||
		report.Findings == nil || report.Gaps == nil ||
		!slices.Contains([]string{"complete", "incomplete"}, report.Coverage) || (report.Coverage == "complete") != (len(report.Gaps) == 0) {
		return report, "", errors.New("invalid review scope, coverage or candidate")
	}
	for _, gap := range report.Gaps {
		if !nonblank(gap.Scope) || !nonblank(gap.Reason) {
			return report, "", errors.New("empty review gap")
		}
	}
	knownPaths := make(map[[2]string]bool)
	for _, finding := range report.Findings {
		if !nonblank(finding.Observation) || !nonblank(finding.Impact) || !nonblank(finding.Suggestion) {
			return report, "", errors.New("empty review finding")
		}
		if err := finding.Location.check(ctx, store, req, checks, knownPaths); err != nil {
			return report, "", err
		}
	}
	return report, digestBytes(data), nil
}

func (location reviewLocation) check(ctx context.Context, store string, req jobRequest, checks []implementationCheck, knownPaths map[[2]string]bool) error {
	if location.Revision == nil || location.Position == nil || !nonblank(location.Reference) {
		return errors.New("missing review location fields")
	}
	revision, position := *location.Revision, *location.Position
	switch location.Kind {
	case "requirement":
		if revision == req.Commit && location.Reference == req.SpecPath && nonblank(position) {
			return nil
		}
	case "check":
		if revision == req.Review.Candidate && position == "" && slices.ContainsFunc(checks, func(c implementationCheck) bool {
			return c.Name == location.Reference
		}) {
			return nil
		}
	case "source":
		name := location.Reference
		if (revision == req.Review.Candidate || revision == req.Parent) && nonblank(position) &&
			name != "." && !path.IsAbs(name) && !strings.HasPrefix(name, "../") && name != ".." &&
			path.Clean(name) == name && !strings.ContainsRune(name, 0) {
			key := [2]string{revision, name}
			if !knownPaths[key] {
				kind, err := implementationGitOutput(ctx, store, "cat-file", "-t", revision+":"+name)
				knownPaths[key] = err == nil && kind == "blob\n"
			}
			if knownPaths[key] {
				return nil
			}
		}
	}
	return fmt.Errorf("invalid review location %q for %q", location.Kind, location.Reference)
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
