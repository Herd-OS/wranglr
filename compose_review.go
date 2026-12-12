package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/pelletier/go-toml/v2"
)

const (
	composeReviewView        = "/review"
	composeReviewPrepare     = "review-prepare"
	composeReviewProbe       = "review-probe"
	composeReviewTurn        = "review-turn"
	composeReviewClear       = "review-clear"
	composeDirectReviewRoute = "managed_compose_direct"
	composeReviewPolicy      = "docker-read-only"
)

var composeReviewDisabledFeatures = []string{
	"apps", "auth_elicitation", "browser_use", "browser_use_external", "browser_use_full_cdp_access",
	"computer_use", "hooks", "image_generation", "multi_agent", "multi_agent_v2", "plugins", "remote_plugin",
}

type composeDirectReviewEvidence struct {
	InstructionSHA256 string `json:"instructions_sha256"`
	Launches          int    `json:"launches"`
}

type composePreparedReview struct {
	SpecEntry, GitConfig string
	Authority            reviewGit
}

func composeReviewViewAction(action string) bool {
	return action == composeReviewTurn || action == composeReviewProbe
}

func (r jobExecution) managedDirectReview() bool {
	return r.Setup.Runner == composeRunner && r.Implementation != nil &&
		r.Implementation.ReviewsEnabled && !r.Implementation.ResolutionEnabled
}

func composeReviewBrief(binding jobBinding, pass, candidate string) string {
	return fmt.Sprintf(`Perform the %q review of candidate %s against sealed base %s and approved commit %s on topic %q.
The repository and its Git metadata are in ./checkout. The committed spec is %q within that checkout.
The curated check manifest and original streams are in ./checks.
Use the supplied report schema and inspect the exact candidate and applicable scope. Do not rerun checks, execute candidate code, or modify evidence.`,
		pass, candidate, binding.Parent, binding.Commit, binding.Branch, binding.SpecPath)
}

func composeReviewInstructions(d *reviewDispatch) (string, error) {
	if d == nil || !slices.Contains(reviewPasses[:], d.Pass) {
		return "", errors.New("unknown managed review pass")
	}
	name := reviewAsset(d.Pass)
	raw, err := jobInstruction("plugins/wranglr/agents/"+name, false)
	if err != nil || d.Role != (fileDigest{"agents/" + name, digestBytes(raw)}) {
		return "", errors.New("review instruction source differs from the shipped pass")
	}
	var role struct {
		Name         string
		Instructions string `toml:"developer_instructions"`
	}
	if err := toml.Unmarshal(raw, &role); err != nil || role.Name != "wranglr_review_"+d.Pass || !nonblank(role.Instructions) {
		return "", errors.New("invalid trusted review instructions")
	}
	return role.Instructions, nil
}

func validComposeDirectReview(req jobRequest, receipt reviewReceipt) bool {
	instructions, err := composeReviewInstructions(req.Review)
	return err == nil && req.Mode == "review" && req.Attempt == 1 && !req.Review.SaveContext && req.Resolution == nil &&
		receipt.Route == composeDirectReviewRoute && receipt.Direct != nil &&
		*receipt.Direct == (composeDirectReviewEvidence{digestBytes([]byte(instructions)), 1}) &&
		receipt.Context.Policy == composeReviewPolicy && receipt.Context.Workdir == composeReviewView &&
		receipt.Context.Checkout != receipt.Pre.Authority.Checkout && receipt.AuthRemoved &&
		receipt.InvokedRole == "" && receipt.Assignments == 0 && receipt.Saved == nil && receipt.Followup == nil &&
		receipt.ResolvedRole == (fileDigest{}) && receipt.ResolvedSkill == (fileDigest{})
}

func validComposeReviewRequest(req jobRequest) bool {
	d := req.Review
	if d == nil || req.Version != jobAgreement || req.Mode != "review" || req.Attempt != 1 ||
		req.SessionID != "" || req.Context != nil || req.Integrity != "" || req.Implementation != nil ||
		req.Resolution != nil || req.ReviewFence || d.SaveContext || req.Seconds <= 0 || req.Seconds > maxImplementationSeconds ||
		req.Codex != composeDiscoveryVersion || !filepath.IsAbs(req.Checkout) || filepath.Clean(req.Checkout) != req.Checkout ||
		d.Candidate == req.Commit || !revisionPattern.MatchString(d.Candidate) || len(d.Candidate) != len(req.Commit) ||
		(d.SpecMode != "100644" && d.SpecMode != "100755") ||
		req.Prompt != composeReviewBrief(req.jobBinding, d.Pass, d.Candidate) ||
		d.BriefSHA256 != digestBytes([]byte(req.Prompt)) || d.SchemaSHA256 != digestBytes([]byte(reviewResultSchema)) {
		return false
	}
	for _, hash := range []string{d.CollectionSHA256, d.ManifestSHA256, d.ApprovedBundle.SHA256, d.CandidateBundle.SHA256} {
		if !proposalDigest.MatchString(hash) {
			return false
		}
	}
	_, err := composeReviewInstructions(d)
	return err == nil
}

func (c composeRecipe) managedComposeReview(ctx context.Context, op string, settings composeSettings, req jobRequest) error {
	if !settings.Reviews || op != "turn" || !validComposeReviewRequest(req) {
		return errors.New("managed Compose reviews require an opted-in initial direct assignment")
	}
	e, close, err := c.lockOwner(req.EvidenceDir, req.JobID, settings)
	if err != nil {
		return err
	}
	defer close()
	if err := e.bindDaemon(ctx); err != nil {
		return err
	}
	if err := e.readiness(ctx); err != nil {
		return err
	}
	if err := e.claimReview(req.Review.Pass); err != nil {
		return err
	}
	return c.exchangeComposeReview(ctx, &e, req)
}

func (e *composeEngine) claimReview(pass string) error {
	index := slices.Index(reviewPasses[:], pass)
	if index < 0 || !e.owner.Claims["collect"] || index > 0 && !e.owner.Claims[reviewOperation(reviewPasses[index-1])+"-complete"] {
		return errors.New("managed review lacks validated collection or the preceding completed slot")
	}
	return e.claim(reviewOperation(pass))
}

func (c cli) exchangeComposeReview(ctx context.Context, e *composeEngine, req jobRequest) error {
	d := req.Review
	for _, path := range []string{d.CheckDir, d.ApprovedBundle.Path, d.CandidateBundle.Path, req.Schema} {
		if err := checkComposeArtifactDir(req.EvidenceDir, path); err != nil {
			return err
		}
	}
	manifest, err := readComposeReviewManifest(ctx, d.CheckDir, *d)
	if err != nil {
		return c.refuseComposeReview(req, "isolation", "curated check evidence could not be verified")
	}
	if err := checkComposeReviewSchema(req.Schema, d.SchemaSHA256); err != nil {
		return c.refuseComposeReview(req, "isolation", "sealed review schema changed")
	}
	stage, err := os.MkdirTemp(e.dir, "review-receipt-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	files := map[string]composeTransferFile{
		"approved.bundle":  composeLocalFile(d.ApprovedBundle.Path),
		"candidate.bundle": composeLocalFile(d.CandidateBundle.Path),
		reviewManifestFile: composeLocalFile(filepath.Join(d.CheckDir, reviewManifestFile)),
		"schema.json":      composeLocalFile(req.Schema),
	}
	if err := visitReviewStreams(manifest, func(name string, _ implementationStream) error {
		files[name] = composeLocalFile(filepath.Join(d.CheckDir, name))
		return nil
	}); err != nil {
		return err
	}
	identity := *d
	identity.ApprovedBundle.Path, identity.CandidateBundle.Path = "", ""
	identity.RoleFile, identity.SkillFile, identity.CheckDir = "", "", ""
	env := composeGuestRequest{Version: jobAgreement, BudgetMS: req.Seconds * 1000,
		Position: len(manifest.Checks), Job: jobRequest{Version: req.Version, jobBinding: req.jobBinding,
			Mode: req.Mode, Attempt: req.Attempt, Seconds: req.Seconds, Codex: req.Codex, Checkout: req.Checkout,
			Prompt: req.Prompt, Review: &identity}}
	prepareErr := e.exchange(ctx, composeReviewPrepare, env, files, stage, map[string]int64{"review-prepared.json": smallFileLimit})
	if prepareErr == nil {
		env.Review = new(composePreparedReview)
		prepareErr = readJSON(stage, "review-prepared.json", env.Review)
	}
	if prepareErr == nil {
		prepareErr = e.exchange(ctx, composeReviewProbe, env, nil, stage, map[string]int64{"review-probe.json": smallFileLimit})
		if prepareErr == nil {
			prepareErr = e.verifyReviewProbe(stage, env)
		}
	}
	var turnErr error
	if prepareErr == nil {
		turnErr = c.composeTurnExchange(ctx, e, env, nil, stage)
	}
	if err := e.clearComposeReview(env, stage); err != nil {
		// Keep any original streams already emitted, but deny a receipt whose view/container removal is unconfirmed.
		return errors.Join(prepareErr, turnErr, err)
	}
	if prepareErr != nil {
		if errors.Is(prepareErr, errComposeBoundary) {
			return c.refuseComposeReview(req, "isolation", "offline review preparation or mount qualification failed")
		}
		return prepareErr
	}
	for _, name := range []string{"review.json", "result.json", "blocked.json"} {
		source := filepath.Join(stage, name)
		if _, err := os.Lstat(source); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if err := publishComposeOutput(ctx, source, filepath.Join(req.ArtifactDir, name)); err != nil {
			return err
		}
	}
	if turnErr != nil {
		return turnErr
	}
	return e.claim(reviewOperation(d.Pass) + "-complete")
}

func (e composeEngine) verifyReviewProbe(stage string, env composeGuestRequest) error {
	var proof reviewObservation
	if err := readJSON(stage, "review-probe.json", &proof); err != nil {
		return err
	}
	req := env.Job
	if proof.Boundary != e.owner.Name || proof.Authority != env.Review.Authority ||
		!nonblank(proof.View.Checkout) || proof.View.Checkout == proof.Authority.Checkout ||
		proof.View != composeReviewGit(req, proof.View.Checkout, composeReviewView) ||
		!proof.ReadOnlyTree || !proof.ReadOnlyGit || !proof.ReadOnlyChecks || !proof.WriterFenced ||
		!proof.Quiescent || proof.ManifestSHA256 != req.Review.ManifestSHA256 {
		return errors.New("offline mount observations differ from the exact prepared review")
	}
	return nil
}

func (e *composeEngine) clearComposeReview(env composeGuestRequest, stage string) error {
	ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
	defer cancel()
	if err := e.remove(ctx, "container", &e.owner.Container, true); err != nil {
		return err
	}
	if err := e.exchange(ctx, composeReviewClear, env, nil, stage, nil); err != nil {
		return err
	}
	return e.verifyNoProjectResources(ctx, "container")
}

func (c cli) refuseComposeReview(req jobRequest, kind, reason string) error {
	if err := saveComposeReviewRefusal(req.ArtifactDir, req, kind, reason); err != nil {
		return err
	}
	return composeRecipeExit(1)
}

func saveComposeReviewRefusal(dir string, req jobRequest, kind, reason string) error {
	return saveJSON(dir, "blocked.json", map[string]any{"job_id": req.JobID, "attempt": req.Attempt, "mode": req.Mode,
		"kind": kind, "reason": reason, "no_work_started": true, "review_pass": req.Review.Pass})
}

func checkComposeReviewSchema(path, digest string) error {
	data, err := readJobBytes(filepath.Dir(path), filepath.Base(path))
	if err != nil || string(data) != reviewResultSchema || digestBytes(data) != digest {
		return errors.New("sealed managed review schema changed")
	}
	return nil
}

func readComposeReviewManifest(ctx context.Context, dir string, d reviewDispatch) (reviewManifest, error) {
	var m reviewManifest
	raw, err := readJobBytes(dir, reviewManifestFile)
	if err != nil || digestBytes(raw) != d.ManifestSHA256 {
		return m, errors.New("managed review manifest digest changed")
	}
	if err := decodeJobJSONWithKeys(raw, &m, true); err != nil || m.Candidate != d.Candidate ||
		m.CollectionSHA256 != d.CollectionSHA256 || m.Checks == nil || m.Unrun == nil || len(m.Unrun) != 0 {
		return m, errors.New("managed review manifest is missing or bound to a different collection")
	}
	return m, verifyReviewManifestDirectory(ctx, dir, m)
}

func composeReviewNativeFiles(dir, checkout, instructions string) (map[string][]byte, error) {
	config := composeNativeConfigFor(dir, false)
	config["developer_instructions"], config["project_doc_max_bytes"], config["web_search"] = instructions, 0, "disabled"
	config["projects"] = map[string]any{checkout: map[string]any{"trust_level": "untrusted"}}
	config["check_for_update_on_startup"] = false
	for _, name := range composeReviewDisabledFeatures {
		config["features"].(map[string]any)[name] = false
	}
	// Permit Git inspection of the exact owned view without inheriting host Git config.
	config["shell_environment_policy"].(map[string]any)["set"].(map[string]string)["GIT_OPTIONAL_LOCKS"] = "0"
	data, err := toml.Marshal(config)
	return map[string][]byte{"codex/config.toml": data}, err
}
