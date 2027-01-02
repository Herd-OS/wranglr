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
	"slices"
	"strings"
)

// The cookbook is the observer and process supervisor inside its approved
// boundary. The native last message identifies only a proposal or blocker.
const implementationResultSchema = `{
  "type":"object",
  "properties":{
    "candidate":{"type":["string","null"]},
    "blocker":{"anyOf":[{"type":"null"},{"type":"object","properties":{
      "kind":{"type":"string","enum":["scope","original_writer_unavailable","implementation"]},
      "reason":{"type":"string"}
    },"required":["kind","reason"],"additionalProperties":false}]}
  },
  "required":["candidate","blocker"],
  "additionalProperties":false
}`

const implementerFile = "codex/agents/wranglr-implementer.toml"
const implementerSource = "plugins/wranglr/agents/wranglr-implementer.toml"

type implementationCheck struct {
	Name         string   `json:"name" toml:"name"`
	Argv         []string `json:"argv" toml:"argv"`
	FailureExits []int    `json:"failure_exits" toml:"failure_exits"`
}

func (config cookbookConfig) implementationEnabled() bool {
	return config.Version == jobAgreement && config.Implementation != nil && *config.Implementation
}

func validateImplementationChecks(checks []implementationCheck) error {
	names := make(map[string]bool)
	for _, check := range checks {
		if strings.TrimSpace(check.Name) == "" || names[check.Name] || len(check.Argv) == 0 ||
			strings.TrimSpace(check.Argv[0]) == "" || check.FailureExits == nil {
			return fmt.Errorf("implementation check %q needs a unique name, literal argv, and explicit failure_exits", check.Name)
		}
		for _, arg := range check.Argv {
			if strings.ContainsRune(arg, 0) {
				return fmt.Errorf("implementation check %q contains a NUL argument", check.Name)
			}
		}
		exits := make(map[int]bool)
		for _, code := range check.FailureExits {
			if code < 1 || code > 255 || exits[code] {
				return fmt.Errorf("implementation check %q has an invalid or duplicate failure exit", check.Name)
			}
			exits[code] = true
		}
		names[check.Name] = true
	}
	return nil
}

func (config cookbookConfig) resolveImplementationChecks(names []string) ([]implementationCheck, error) {
	if !config.implementationEnabled() {
		return nil, errors.New("implementation requires a verified version 2 cookbook with implementation enabled")
	}
	byName := make(map[string]implementationCheck, len(config.ImplementationChecks))
	for _, check := range config.ImplementationChecks {
		byName[check.Name] = check
	}
	ordered := make([]implementationCheck, 0, len(names))
	for _, name := range names {
		check, ok := byName[name]
		if !ok {
			return nil, fmt.Errorf("required implementation check %q has no distinct exact cookbook mapping", name)
		}
		ordered = append(ordered, check)
		delete(byName, name)
	}
	return ordered, nil
}

type implementationDispatch struct {
	FinalRepair  *finalRepairClaim      `json:"final_repair,omitempty"`
	StagesSHA256 string                 `json:"validation_stages_sha256,omitempty"`
	Grant        string                 `json:"validation_grant_sha256,omitempty"`
	Failure      *validationFailure     `json:"validation_failure,omitempty"`
	Context      *implementationContext `json:"context,omitempty"`
	Role         fileDigest             `json:"role"`
	RoleFile     string                 `json:"role_file,omitempty"`
	Identity     *planningIdentity      `json:"git_identity,omitempty"`
	Checks       *[]implementationCheck `json:"checks,omitempty"`
	Head         string                 `json:"head,omitempty"`
	CheckSeconds *int64                 `json:"check_seconds,omitempty"`
}

type implementationContext struct {
	jobContext
	LogDir        string     `json:"check_log_directory"`
	SkillResolved bool       `json:"skill_resolution_verified"`
	Isolated      bool       `json:"isolation_verified"`
	Role          fileDigest `json:"discovered_role"`
}

func (c implementationContext) check(approved approvedPlan, role fileDigest) error {
	if !c.validIdentities() || c.Policy != "danger-full-access" || !c.Isolated || !c.SkillResolved || c.Role != role ||
		c.Workdir == approved.Checkout || c.Workdir == approved.Source || !filepath.IsAbs(c.Workdir) ||
		!filepath.IsAbs(c.LogDir) || filepath.Clean(c.LogDir) != c.LogDir || within(c.Workdir, c.LogDir) || within(c.LogDir, c.Workdir) {
		return errors.New("sandbox did not confirm the approved isolated policy and effective implementer role")
	}
	return nil
}

type implementationPrepared struct {
	jobPrepared
	Mode    string                `json:"mode"`
	Attempt int                   `json:"attempt"`
	Context implementationContext `json:"context"`
}

type implementationTurn struct {
	ValidationProof string           `json:"validation_proof_sha256,omitempty"`
	Followup        *resolutionProof `json:"followup,omitempty"`
	implementationPrepared
	Head         string          `json:"head"`
	Root         string          `json:"native_root_id"`
	Integrity    string          `json:"context_integrity,omitempty"`
	NativeStatus string          `json:"native_status"`
	NativeExit   json.RawMessage `json:"native_exit"`
	ElapsedMS    *int64          `json:"elapsed_milliseconds"`
}

type implementationBlocker struct {
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
}

type implementationResult struct {
	Candidate *string                `json:"candidate"`
	Blocker   *implementationBlocker `json:"blocker"`
}

type implementationCheckReceipt struct {
	TerminalDispatch string               `json:"terminal_dispatch_sha256,omitempty"`
	Name             string               `json:"name"`
	Argv             []string             `json:"argv"`
	Revision         string               `json:"revision"`
	Status           string               `json:"status"`
	Exit             json.RawMessage      `json:"exit"`
	Stdout           implementationStream `json:"stdout"`
	Stderr           implementationStream `json:"stderr"`
	InputsVerified   bool                 `json:"tracked_inputs_verified"`
}

type implementationStream struct {
	Bytes  *int64 `json:"bytes"`
	SHA256 string `json:"sha256"`
}

type implementationCollection struct {
	ValidationProof  string `json:"validation_proof_sha256,omitempty"`
	rawReceipt       []byte
	ResolutionSHA256 string `json:"review_resolution_sha256,omitempty"`
	jobObservation
	Mode            string                       `json:"mode"`
	Attempt         int                          `json:"attempt"`
	Context         implementationContext        `json:"context"`
	Root            string                       `json:"native_root_id"`
	Candidate       string                       `json:"candidate"`
	BundleSHA256    string                       `json:"bundle_sha256"`
	Fenced          bool                         `json:"attempt_fenced"`
	WriterQuiescent bool                         `json:"writer_quiescent_before_checks"`
	Quiescent       bool                         `json:"quiescent"`
	ElapsedMS       *int64                       `json:"check_elapsed_milliseconds"`
	Checks          []implementationCheckReceipt `json:"checks"`
	Unrun           []string                     `json:"unrun"`
}

type implementationRetained struct {
	CheckoutLocator   *retainedCheckout      `json:"retained_checkout,omitempty"`
	Resolution        *resolutionObservation `json:"review_resolution,omitempty"`
	JobID             string                 `json:"job_id"`
	Mode              string                 `json:"mode"`
	Attempt           int                    `json:"attempt"`
	ClosedThrough     int                    `json:"closed_through"`
	Quiescent         bool                   `json:"quiescent"`
	Removed           *bool                  `json:"job_resources_removed"`
	ServicesGone      bool                   `json:"owned_services_stopped"`
	AuthGone          bool                   `json:"copied_auth_removed"`
	ReviewsRemoved    bool                   `json:"review_resources_removed,omitempty"`
	PermanentlyFenced *bool                  `json:"permanently_fenced"`
	Codex             string                 `json:"codex_version,omitempty"`
	Skill             *jobSkill              `json:"skill,omitempty"`
	SandboxWork       *bool                  `json:"sandbox_only_work"`
	Observation       *jobObservation        `json:"git,omitempty"`
	Context           *implementationContext `json:"context,omitempty"`
	Root              string                 `json:"native_root_id,omitempty"`
	Candidate         string                 `json:"candidate,omitempty"`
	Integrity         string                 `json:"context_integrity,omitempty"`
}

type implementationDestroyed struct {
	jobStopped
	ReviewsRemoved bool   `json:"review_resources_removed,omitempty"`
	Mode           string `json:"mode"`
	Fenced         bool   `json:"permanently_fenced"`
}

func readImplementationJSON(dir, name string, result any) error {
	data, err := readJobBytes(dir, name)
	if err != nil {
		return err
	}
	if err := decodeJobJSONWithKeys(data, result, true); err != nil {
		return fmt.Errorf("invalid %s: %w", name, err)
	}
	return nil
}

func implementationExit(data json.RawMessage) (*int, error) {
	var code *int
	if len(data) == 0 {
		return nil, errors.New("missing explicit process exit")
	}
	if err := json.Unmarshal(data, &code); err != nil {
		return nil, err
	}
	if code != nil && (*code < 0 || *code > 255) {
		return nil, errors.New("normal process exit outside the supported range")
	}
	return code, nil
}

func (r implementationCheckReceipt) normalExit() (*int, error) {
	return implementationExit(r.Exit)
}

func implementationLog(position int, stream string) string {
	return fmt.Sprintf("check-%04d.%s", position+1, stream)
}

func checkImplementationPlan(config cookbookConfig, names []string, expected []implementationCheck) error {
	checks, err := config.resolveImplementationChecks(names)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(checks, expected) {
		return errors.New("frozen validation plan differs from the sealed requirements and cookbook")
	}
	return nil
}

func stageImplementationRole(dir string, resolution bool) (fileDigest, error) {
	data, err := jobInstruction(implementerSource, resolution)
	if err != nil {
		return fileDigest{}, err
	}
	if err := writeSyncedFile(filepath.Join(dir, "implementation-role.toml"), data); err != nil {
		return fileDigest{}, err
	}
	return fileDigest{implementerFile, digestBytes(data)}, nil
}

func verifyImplementationRole(dir string, role fileDigest, resolution bool, identify inputIdentifier) error {
	return verifyStagedImplementationRole(dir, role, resolution, false, identify)
}

func verifyStagedImplementationRole(dir string, role fileDigest, resolution, allowPrior bool, identify inputIdentifier) error {
	data, err := jobInstruction(implementerSource, resolution)
	if err != nil {
		return err
	}
	prior := "096934917a381746b5e4d5643b4cb8b98e4aee4f734d23d244552986507f1a21"
	if resolution {
		prior = "5d1d66c25989dbf1035b89839b9aa355eed031094e284cc052b0fbb392a3f9cf"
	}
	if role.Path != implementerFile || (role.SHA256 != digestBytes(data) && (!allowPrior || role.SHA256 != prior)) {
		return errors.New("unsupported frozen native implementer role")
	}
	return verifyStagedFiles(dir, []fileDigest{{"implementation-role.toml", role.SHA256}}, identify)
}

func checkImplementationResult(dir string, head string) (implementationResult, error) {
	var result implementationResult
	var fields map[string]json.RawMessage
	if err := readImplementationJSON(dir, "result.json", &fields); err != nil {
		return result, err
	}
	if len(fields) != 2 || fields["candidate"] == nil || fields["blocker"] == nil {
		return result, errors.New("native implementation result must contain candidate and blocker keys")
	}
	if err := errors.Join(decodeJobJSON(fields["candidate"], &result.Candidate), decodeJobJSON(fields["blocker"], &result.Blocker)); err != nil {
		return result, err
	}
	if (result.Candidate == nil) == (result.Blocker == nil) {
		return result, errors.New("native implementation result must contain exactly one non-null value")
	}
	if result.Candidate != nil && (!revisionPattern.MatchString(*result.Candidate) ||
		len(*result.Candidate) != len(head) || *result.Candidate == head) {
		return result, errors.New("native result has no new full candidate OID")
	}
	if result.Blocker != nil && (!slices.Contains([]string{"scope", "original_writer_unavailable", "implementation"}, result.Blocker.Kind) ||
		strings.TrimSpace(result.Blocker.Reason) == "" || len(result.Blocker.Reason) > 1000) {
		return result, errors.New("invalid native implementation blocker")
	}
	return result, nil
}

// The wrapper's output directory may be incomplete following a lost
// transport. Sync only the fixed inventory and keep host work bounded even
// when the cookbook violates its transfer limits.
func syncImplementationArtifacts(dir, operation string, req jobRequest) error {
	return syncImplementationInventory(dir, operation, req, false)
}

func syncImplementationInventory(dir, operation string, req jobRequest, saved bool) error {
	allowed := map[string]int64{
		"invocation.json": smallFileLimit,
		"stdout":          implementationByteLimit,
		"stderr":          implementationByteLimit,
	}
	if saved {
		allowed["exit.json"] = smallFileLimit
	}
	switch operation {
	case "prepare":
		allowed["prepared.json"], allowed["blocked.json"] = smallFileLimit, smallFileLimit
	case "turn":
		allowed["result.schema.json"], allowed["result.json"] = smallFileLimit, smallFileLimit
		allowed["blocked.json"] = smallFileLimit
		if req.Review != nil {
			allowed["review.json"] = smallFileLimit
			if req.Review.Terminal != nil {
				allowed[terminalReviewerIdentityFile] = smallFileLimit
			}
			if req.Review.Protocol.Version == managedReviewVersion {
				allowed[managedReviewCleanupFile] = smallFileLimit
			}
		} else {
			allowed["turn.json"] = smallFileLimit
		}
	case "collect":
		allowed["collected.json"] = smallFileLimit
		if req.Mode != finalMode {
			allowed["blocked.json"] = smallFileLimit
			allowed["candidate.bundle"] = implementationByteLimit
			if saved {
				allowed["candidate.diff"] = implementationByteLimit
			}
		}
		for i := range *req.Implementation.Checks {
			allowed[implementationLog(i, "stdout")] = implementationByteLimit
			allowed[implementationLog(i, "stderr")] = implementationByteLimit
		}
	case "stop":
		allowed["stopped.json"] = smallFileLimit
	default:
		return fmt.Errorf("unrecognized implementation operation %q", operation)
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	folder, err := root.Open(".")
	if err != nil {
		return err
	}
	entries, err := folder.ReadDir(len(allowed) + 1)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	if err = errors.Join(folder.Close(), err); err != nil {
		return err
	}
	if len(entries) > len(allowed) {
		return errors.New("unexpected implementation artifacts")
	}
	var total int64
	var toSync []os.FileInfo
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		limit, ok := allowed[entry.Name()]
		total += info.Size()
		if !ok || !info.Mode().IsRegular() || info.Size() > limit || total > 2<<30 {
			return fmt.Errorf("unexpected or oversized implementation artifact %q", entry.Name())
		}
		if !saved {
			toSync = append(toSync, info)
		}
	}
	for _, info := range toSync {
		if err := ctx.Err(); err != nil {
			return err
		}
		file, err := openCheckedEvidenceFile(root, info.Name(), info)
		if err != nil {
			return err
		}
		if err := errors.Join(file.Sync(), file.Close()); err != nil {
			return err
		}
	}
	return ctx.Err()
}
