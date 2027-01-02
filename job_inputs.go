package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

const executionSkillDir = "plugins/wranglr/skills/wranglr-execution"
const executionSkillName = "wranglr-execution"

const jobAgreement = 2

//go:embed plugins/wranglr/agents/*.toml plugins/wranglr/skills/wranglr-review/SKILL.md plugins/wranglr/skills/wranglr-execution/SKILL.md plugins/wranglr/skills/wranglr-execution/agents/openai.yaml
var jobPackage embed.FS

type jobBinding struct {
	JobID          string `json:"job_id"`
	Branch         string `json:"branch"`
	Commit         string `json:"commit"`
	Parent         string `json:"parent"`
	SpecPath       string `json:"spec_path"`
	SpecSHA256     string `json:"spec_sha256"`
	Start          string `json:"start,omitempty"`
	Assignment     string `json:"continuation_assignment,omitempty"`
	ReviewBaseline string `json:"review_baseline,omitempty"`
	ReviewTriage   string `json:"review_triage,omitempty"`
}

func (b jobBinding) reviewBaseline() string {
	if b.ReviewBaseline != "" {
		return b.ReviewBaseline
	}
	return b.Start
}

func (b jobBinding) hasReviewPredecessor() bool {
	return b.Start != "" && b.ReviewBaseline != "" && b.ReviewTriage != ""
}

func (b jobBinding) executionStart() string {
	if b.Start != "" {
		return b.Start
	}
	return b.Commit
}

func (p approvedPlan) binding() jobBinding {
	b := jobBinding{JobID: p.JobID, Branch: p.TopicBranch, Commit: p.CommitID, Parent: p.BaseID,
		SpecPath: p.SpecPath, SpecSHA256: p.Approval.Binding.SHA256}
	if p.isContinuation() {
		b.Start, b.Assignment = p.RepairProof.Start, p.Repair.Diagnostic
		b.ReviewBaseline, b.ReviewTriage = p.RepairProof.ReviewBaseline, p.RepairProof.ReviewTriage
	}
	return b
}

func admitJob(dir string) (approvedPlan, cookbook, error) {
	approved, err := readSealedJob(dir)
	if err != nil {
		return approved, cookbook{}, err
	}
	if approved.remainingSeconds() <= 0 {
		return approved, cookbook{}, errors.New("the approved job has no remaining active time")
	}
	if err := approved.checkSealedCheckout(); err != nil {
		return approved, cookbook{}, err
	}
	if err := approved.verifySealedDraftApproval(); err != nil {
		return approved, cookbook{}, err
	}
	book, err := approved.currentCookbook()
	return approved, book, err
}

// Decode the preparation before choosing its key rules. For the handoff,
// use that validated preparation, never the handoff's own repair flags.
func (p *preparedPlan) readPlanRecord(dir, name string, record any) error {
	data, err := readJobBytes(dir, name)
	if err != nil {
		return err
	}
	fold := func(key string) string {
		if p.isLocalReviewRepair() {
			return foldJSONFieldName(key)
		}
		return strings.ToLower(key)
	}
	if err := decodeJobJSONWithKeyFold(data, record, false, fold); err != nil {
		return fmt.Errorf("invalid %s: %w", name, err)
	}
	return nil
}

func readJobPreparation(dir string) (preparedPlan, error) {
	var prepared preparedPlan
	if err := prepared.readPlanRecord(dir, "prepared.json", &prepared); err != nil {
		return prepared, err
	}
	return prepared, prepared.validatePreparedPlan(dir)
}

func readSealedJob(dir string) (approvedPlan, error) {
	if filepath.Base(filepath.Dir(dir)) == successorRoot && filepath.Base(filepath.Dir(filepath.Dir(dir))) == filepath.Base(dir) {
		p, err := readSealedJob(filepath.Dir(filepath.Dir(dir)))
		if err != nil {
			return p, err
		}
		p.successor = true
		var claim finalRepairClaim
		if err := readJobJSON(dir, "claim.json", &claim); err != nil || p.Stages == nil || claim.Handoff != handoffDigest(p) {
			return p, errors.New("missing final repair binding")
		}
		return p, nil
	}
	prepared, err := readJobPreparation(dir)
	if err != nil {
		return approvedPlan{}, err
	}
	if err := requireAbsent(dir, pendingSeal); err != nil {
		return approvedPlan{}, fmt.Errorf("seal is incomplete: %w", err)
	}
	var approved approvedPlan
	if err := prepared.readPlanRecord(dir, handoffFile, &approved); err != nil {
		return approved, fmt.Errorf("an exact approved handoff is required: %w", err)
	}
	if !reflect.DeepEqual(approved.preparedPlan, prepared) {
		return approved, errors.New("approved handoff does not match preparation")
	}
	if approved.isContinuation() {
		if err := checkContinuationSealTemps(dir); err != nil {
			return approved, err
		}
	}
	if err := approved.checkApproval(approved.Approval); err != nil {
		return approved, err
	}
	if filepath.Base(approved.SpecPath) != approved.SpecFilename {
		return approved, errors.New("approved spec path does not match the prepared filename")
	}
	return approved, approved.verifySealBinding()
}

func (p approvedPlan) remainingSeconds() int64 {
	return *p.Limits.ActiveSeconds - *p.Approval.Consumption.ActiveSeconds
}

func (p approvedPlan) currentCookbook() (cookbook, error) {
	root, err := canonicalPath(p.Source)
	if err != nil || root != p.Source || within(p.Source, p.directory()) || within(p.directory(), p.Source) {
		return cookbook{}, errors.New("approved source must be a canonical Git root separate from the job")
	}
	source := planningGit{dir: root}
	top, err := source.output("rev-parse", "--show-toplevel")
	if err != nil || top != root+"\n" {
		return cookbook{}, errors.New("approved source Git root is unavailable")
	}
	if _, _, _, err := source.planningBranches(p.planningBrief); err != nil {
		return cookbook{}, err
	}
	project, err := projectAt(root)
	if err != nil {
		return cookbook{}, err
	}
	var current verification
	if err := readJobJSON(project.state, "verified.json", &current); err != nil {
		return cookbook{}, fmt.Errorf("approved setup is no longer verified; reverify and obtain a matching handoff: %w", err)
	}
	if !reflect.DeepEqual(current, p.Setup) {
		return cookbook{}, errors.New("verified source setup differs from the approved handoff; obtain a matching handoff")
	}
	if !filepath.IsAbs(current.SpecDir) || !within(root, current.SpecDir) {
		return cookbook{}, errors.New("verified spec directory is missing or outside the source")
	}
	// The verified config bytes still have to match. The source worktree's
	// current spec directory has no role in resolving a sealed job path.
	book, err := project.matchCookbook(current, current.SpecDir)
	if err != nil {
		return cookbook{}, fmt.Errorf("approved setup is no longer verified; reverify and obtain a matching handoff: %w", err)
	}
	if book.Config.Version != jobAgreement {
		return cookbook{}, errors.New("job run requires a verified version = 2 cookbook and a matching approved handoff")
	}
	if book.Config.ImplementationReviewResolution != (p.Setup.Proof.ResolutionCodex != "") {
		return cookbook{}, errors.New("frozen review resolution selection lacks matching setup evidence")
	}
	return book, book.prerequisites()
}

type fileDigest struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type jobSkill struct {
	Plugin   string       `json:"plugin"`
	Version  string       `json:"plugin_version"`
	Name     string       `json:"name"`
	Manifest string       `json:"manifest_sha256"`
	Files    []fileDigest `json:"files"`
}

type jobInputs struct {
	Book       cookbook
	Bundle     string
	BundleHash string
	SkillDir   string
	Skill      jobSkill
	Marker     string
}

func stageJobInputs(ctx context.Context, dir string, approved approvedPlan, book cookbook) (jobInputs, error) {
	frozen, err := snapshotCookbook(ctx, filepath.Join(dir, "cookbook"), book)
	if err != nil {
		return jobInputs{}, fmt.Errorf("snapshot verified cookbook: %w", err)
	}
	inputs := jobInputs{Book: frozen, Bundle: filepath.Join(dir, "approved.bundle"),
		SkillDir: filepath.Join(dir, "codex", "skills", executionSkillName)}
	inputs.Skill, inputs.Marker, err = stageJobSkill(dir, inputs.SkillDir, frozen.Config.ImplementationReviewResolution)
	if err != nil {
		return jobInputs{}, fmt.Errorf("stage packaged execution skill: %w", err)
	}
	if err := approved.createJobBundle(inputs.Bundle); err != nil {
		return jobInputs{}, fmt.Errorf("pack exact approved checkout: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return jobInputs{}, err
	}
	defer root.Close()
	bundle, err := identifyFile(root, filepath.Base(inputs.Bundle), nil)
	inputs.BundleHash = bundle.SHA256
	return inputs, err
}

func (i jobInputs) verify(dir string) error {
	root, err := os.OpenRoot(i.Book.Dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, file := range i.Book.Files {
		if err := file.verify(root); err != nil {
			return fmt.Errorf("staged cookbook: %w", err)
		}
	}
	return i.verifyPackage(dir)
}

func (i jobInputs) verifyPackage(dir string) error {
	return i.verifyPackageWith(dir, identifyFile)
}

func (i jobInputs) verifyPackageWith(dir string, identify inputIdentifier) error {
	if err := verifyStagedFiles(dir, []fileDigest{{filepath.Base(i.Bundle), i.BundleHash}, {"plugin.json", i.Skill.Manifest}}, identify); err != nil {
		return err
	}
	return i.verifySkillWith(dir, identify)
}

func (i jobInputs) verifySkill(dir string) error {
	return i.verifySkillWith(dir, identifyFile)
}

func (i jobInputs) verifySkillWith(dir string, identify inputIdentifier) error {
	relative, err := filepath.Rel(dir, i.SkillDir)
	if err != nil {
		return err
	}
	path, err := confinedPath(dir, relative)
	if err != nil || path != i.SkillDir {
		return errors.New("staged execution skill directory changed")
	}
	return verifyStagedFiles(path, i.Skill.Files, identify)
}

func verifyStagedFiles(dir string, files []fileDigest, identify inputIdentifier) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, file := range files {
		actual, err := identify(root, file.Path, nil)
		if err != nil {
			return err
		}
		if actual.SHA256 != file.SHA256 || actual.Target != filepath.Join(dir, file.Path) || actual.Mode != 0600 {
			return fmt.Errorf("staged input %q changed", file.Path)
		}
	}
	return nil
}

func snapshotCookbook(ctx context.Context, dir string, book cookbook) (cookbook, error) {
	if err := os.Mkdir(dir, 0700); err != nil {
		return cookbook{}, err
	}
	source, err := os.OpenRoot(book.Dir)
	if err != nil {
		return cookbook{}, err
	}
	defer source.Close()
	target, err := os.OpenRoot(dir)
	if err != nil {
		return cookbook{}, err
	}
	defer target.Close()

	frozen := book
	frozen.Dir, frozen.Files = dir, nil
	identify := inputIdentifier(identifyFile)
	if book.Config.Runner == composeRunner {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, operationTimeout)
		defer cancel()
		identify = boundedInputs(ctx)
	}
	for _, file := range book.Files {
		if err := file.verifyWith(source, identify); err != nil {
			return cookbook{}, err
		}
		var err error
		if book.Config.Runner == composeRunner {
			err = copyManagedFile(ctx, source, target, file)
		} else {
			err = copyRecipeFile(source, target, file)
		}
		if err != nil {
			return cookbook{}, err
		}
		staged, err := identify(target, file.Path, nil)
		if err != nil {
			return cookbook{}, err
		}
		if staged.SHA256 != file.SHA256 || staged.Mode != file.Mode {
			return cookbook{}, fmt.Errorf("%q bytes or mode changed during staging", file.Path)
		}
		frozen.Files = append(frozen.Files, staged)
	}
	return frozen, nil
}

func copyRecipeFile(source, target *os.Root, file fileIdentity) error {
	path, err := filepath.Rel(source.Name(), file.Target)
	if err != nil {
		return err
	}
	in, err := regularFile(source, path)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := target.MkdirAll(filepath.Dir(file.Path), 0700); err != nil {
		return err
	}
	out, err := target.OpenFile(file.Path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	return errors.Join(copyErr, out.Chmod(file.Mode), out.Sync(), out.Close())
}

// The supplemental instructions are pinned only for opted-in jobs. Retain
// the exact packaged bytes used by earlier jobs for every other selection.
func jobInstruction(name string, resolution bool) ([]byte, error) {
	data, err := jobPackage.ReadFile(name)
	if err != nil || resolution {
		return data, err
	}
	if strings.HasSuffix(name, ".toml") {
		if base, _, ok := bytes.Cut(data, []byte("\n# Review resolution\n")); ok {
			return append(base, []byte("\"\"\"\n")...), nil
		}
	} else if base, _, ok := bytes.Cut(data, []byte("\n## Review resolution\n")); ok {
		return base, nil
	}
	return data, nil
}

func stageJobSkill(dir, skillDir string, resolution bool) (jobSkill, string, error) {
	manifest := sourcePluginManifest
	var plugin struct{ Name, Version string }
	if err := json.Unmarshal(manifest, &plugin); err != nil || plugin.Name+"@wranglr-local" != pluginID || plugin.Version != pluginVersion {
		return jobSkill{}, "", errors.New("execution skill package has an incompatible plugin identity")
	}
	skill := jobSkill{Plugin: pluginID, Version: pluginVersion, Name: executionSkillName, Manifest: digestBytes(manifest)}
	if err := writeSyncedFile(filepath.Join(dir, "plugin.json"), manifest); err != nil {
		return skill, "", err
	}
	var marker string
	for _, path := range []string{"SKILL.md", "agents/openai.yaml"} {
		data, err := jobInstruction(executionSkillDir+"/"+path, resolution)
		if err != nil {
			return skill, "", err
		}
		target := filepath.Join(skillDir, path)
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return skill, "", err
		}
		if err := writeSyncedFile(target, data); err != nil {
			return skill, "", err
		}
		skill.Files = append(skill.Files, fileDigest{path, digestBytes(data)})
		if path == "SKILL.md" {
			marker = readinessMarker(data)
		}
	}
	if marker == "" {
		return skill, "", errors.New("execution skill lacks its readiness marker")
	}
	return skill, marker, nil
}

func (p approvedPlan) createJobBundle(path string) error {
	g := p.git()
	if _, err := g.output("bundle", "create", path, p.branchRef()); err != nil {
		return err
	}
	// Unbundle into an empty object store so the verification cannot borrow
	// any host checkout objects, refs or repository configuration.
	dir, cleanup, err := hostTempDir("verify-bundle-")
	if err != nil {
		return err
	}
	defer cleanup()
	verification := planningGit{dir: dir}
	format, err := g.output("rev-parse", "--show-object-format")
	if err != nil {
		return err
	}
	for _, args := range [][]string{
		{"init", "--quiet", "--bare", "--template=", "--object-format=" + strings.TrimSpace(format)},
		{"bundle", "verify", path},
	} {
		if _, err := verification.output(args...); err != nil {
			return err
		}
	}
	ref, err := verification.output("bundle", "unbundle", path)
	if err != nil {
		return err
	}
	if ref != p.binding().executionStart()+" "+p.branchRef()+"\n" {
		return errors.New("bundle does not import exactly the approved topic ref")
	}
	if _, err := verification.output("rev-list", "--objects", "--quiet", p.binding().executionStart()); err != nil {
		return fmt.Errorf("bundle is missing committed objects: %w", err)
	}
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	return errors.Join(file.Chmod(0600), file.Sync(), file.Close())
}

func readinessMarker(data []byte) string {
	for line := range strings.SplitSeq(string(data), "\n") {
		if suffix, ok := strings.CutPrefix(line, "Readiness marker: `"); ok {
			return strings.TrimSuffix(suffix, "`")
		}
	}
	return ""
}
