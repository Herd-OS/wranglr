package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"github.com/pelletier/go-toml/v2"
)

//go:embed compose_assets/cookbook.md
var composeCookbook string

const (
	composeRunner       = "compose-v2"
	composeEntry        = "wranglr-compose"
	composeSettingsFile = "compose.toml"
	composeTemplateFile = "compose.json"
	composeStage        = "compose-runner"
	composeScratch      = "compose-runner-scratch"
	composeBackup       = "compose-runner-backup"
	composeSwap         = "compose-runner-swap"
)

type composeSettings struct {
	Reviews        bool                  `toml:"implementation_reviews,omitempty"`
	SpecDir        *string               `toml:"spec_dir,omitempty"`
	EngineVersion  string                `toml:"engine_version"`
	ComposeVersion string                `toml:"compose_version"`
	Image          string                `toml:"image"`
	AuthFile       string                `toml:"auth_file"`
	SetupCheck     string                `toml:"setup_check"`
	Checks         []implementationCheck `toml:"checks"`
}

func parseComposeSettings(data []byte) (composeSettings, error) {
	var s composeSettings
	if err := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&s); err != nil {
		return s, errors.New("compose.toml requires image, auth_file, setup_check and literal checks")
	}
	if s.EngineVersion == "" || s.ComposeVersion == "" {
		return s, errors.New("pin the approved Docker Engine and Compose versions")
	}
	if !strings.HasPrefix(s.Image, "sha256:") || !proposalDigest.MatchString(strings.TrimPrefix(s.Image, "sha256:")) {
		return s, errors.New("select a reviewed local Linux amd64 image by its immutable Docker image ID")
	}
	if !filepath.IsAbs(s.AuthFile) || filepath.Clean(s.AuthFile) != s.AuthFile || strings.ContainsAny(s.AuthFile, "\n\r\x00") {
		return s, errors.New("auth_file must be the absolute path of the isolated native Codex login file")
	}
	if s.SpecDir != nil {
		if err := validateRelativePath("Git checkout", *s.SpecDir); err != nil {
			return s, err
		}
	}
	if err := validateImplementationChecks(s.Checks); err != nil {
		return s, err
	}
	if _, err := s.setupCheck(); err != nil {
		return s, err
	}
	return s, nil
}

func (s composeSettings) setupCheck() (implementationCheck, error) {
	for _, check := range s.Checks {
		if check.Name == s.SetupCheck {
			return check, nil
		}
	}
	return implementationCheck{}, errors.New("select a named literal project check for the setup proof")
}

func composeArgv(operation string) []string {
	return []string{"./" + composeEntry, composeRunner, operation}
}

func composeConfig(s composeSettings) cookbookConfig {
	enabled := true
	return cookbookConfig{
		Runner: composeRunner, Version: jobAgreement, Implementation: &enabled,
		ImplementationReviews: s.Reviews,
		SpecDir:               s.SpecDir,
		Boundary:              "Managed Compose (one local Linux amd64 job service)",
		Inputs:                []string{"cookbook.md", "wranglr.toml", composeEntry, composeSettingsFile, composeTemplateFile},
		StopInputs:            []string{"wranglr.toml", composeEntry, composeSettingsFile},
		Prerequisites:         []string{"docker"}, ImplementationChecks: s.Checks,
		Readiness: composeArgv("readiness"), Prepare: composeArgv("prepare"), Turn: composeArgv("turn"),
		Collect: composeArgv("collect"), Stop: composeArgv("stop"),
	}
}

func (c cookbookConfig) checkManagedShape() error {
	if c.Runner == "" {
		return nil
	}
	if c.Runner != composeRunner || !c.implementationEnabled() || c.checkpointEnabled() || c.ImplementationReviewResolution {
		return errors.New("unsupported managed runner configuration")
	}
	expected := composeConfig(composeSettings{})
	if !slices.Equal(c.Inputs, expected.Inputs) || !slices.Equal(c.StopInputs, expected.StopInputs) || !slices.Equal(c.Prerequisites, expected.Prerequisites) {
		return errors.New("managed Compose requires the complete shipped input and stop inventory")
	}
	for _, op := range c.commands() {
		if !slices.Equal(op.args, composeArgv(op.name)) {
			return errors.New("managed Compose requires the shipped versioned literal entry points")
		}
	}
	return nil
}

func (c cookbookConfig) checkManagedPlan(brief planningBrief) error {
	if brief.FinalChecks != nil {
		if c.Runner != composeRunner || !c.implementationEnabled() || !c.ImplementationReviews || c.ImplementationReviewResolution || brief.PublicationAuthorized || len(brief.RequiredChecks) == 0 || len(brief.FinalChecks) == 0 {
			return errors.New("unsupported staged validation plan")
		}
		if _, err := c.resolveImplementationChecks(slices.Concat(brief.RequiredChecks, []string(brief.FinalChecks))); err != nil {
			return err
		}
	}
	if c.Runner != composeRunner {
		if brief.Limits.ValidationRepairs == grantRepair {
			return errors.New("validation_repairs requires Managed Compose")
		}
		return nil
	}
	if brief.Limits.CorrectionsPerCategory == nil || *brief.Limits.CorrectionsPerCategory != 0 {
		return errors.New("managed Compose requires explicit limits.corrections_per_category = 0")
	}
	if brief.Repair != nil && !brief.Repair.ReviewedContinuation {
		return errors.New("managed Compose supports only the initial implementation turn")
	}
	if brief.Repair != nil && (c.Version != jobAgreement || !c.implementationEnabled() || !c.ImplementationReviews || c.ImplementationReviewResolution) {
		return errors.New("reviewed continuation requires Managed Compose implementation and focused reviews with zero runtime corrections")
	}
	_, err := c.resolveImplementationChecks(brief.RequiredChecks)
	return err
}

// Check the saved binding only; unused status does not reverify the live kit.
func (v verification) hasBoundManagedRunner() bool {
	if v.Runner != composeRunner || v.Selection != "personal" || v.Version != 1 ||
		!v.Proof.complete() || !filepath.IsAbs(v.Cookbook) {
		return false
	}
	found := false
	for _, file := range v.Files {
		if file.Path != composeEntry {
			continue
		}
		if found || file.Target != filepath.Join(v.Cookbook, composeEntry) ||
			!proposalDigest.MatchString(file.SHA256) || !file.Mode.IsRegular() || file.Mode.Perm()&0111 == 0 {
			return false
		}
		found = true
	}
	return found
}

func (c cli) setupCompose(args []string) error {
	const usage = "usage: setup-compose ATTEMPT stage SETTINGS | restage SETTINGS | install|upgrade --owner-confirmed PREVIEW_ID REVISION REVIEW_TOKEN"
	if len(args) < 2 {
		return errors.New(usage)
	}
	action := args[1]
	switch action {
	case "stage", "restage":
		if len(args) != 3 {
			return errors.New(usage)
		}
	case "install", "upgrade":
		if len(args) != 6 || args[2] != "--owner-confirmed" || !proposalDigest.MatchString(args[3]) || !revisionPattern.MatchString(args[4]) {
			return errors.New(usage)
		}
	default:
		return errors.New(usage)
	}
	root, err := gitRoot("")
	if err != nil {
		return err
	}
	project, err := projectAt(root)
	if err != nil {
		return err
	}
	dir := args[0]
	id := filepath.Base(dir)
	if filepath.Dir(dir) != project.state || !strings.HasPrefix(id, "setup-") || strings.ContainsAny(dir, "\r\n") {
		return errors.New("setup-compose requires the active personal setup attempt")
	}
	actual, err := canonicalPath(dir)
	if err != nil || actual != dir {
		return errors.New("setup-compose requires the active personal setup attempt")
	}
	attemptRoot, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer attemptRoot.Close()
	lock, _, err := openImplementationFile(attemptRoot, "proof.lock")
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("setup attempt has an active proof or materialization")
	}
	if err := project.checkActiveAttempt(id); err != nil {
		return err
	}
	if err := checkComposeMaterialization(dir); err != nil {
		return err
	}
	raw, err := readBoundedJobFile(dir, "attempt.json", true)
	var attempt setupAttempt
	if err != nil || json.Unmarshal(raw, &attempt) != nil || attempt.ID != id || attempt.Root != root {
		return errors.New("setup attempt binding differs from the active project")
	}
	destination, err := project.personalDir()
	if err != nil {
		return err
	}
	if destination != attempt.Personal {
		return errors.New("personal destination differs from the active setup prompt")
	}
	if action == "install" {
		if err := requireAbsent(filepath.Dir(destination), filepath.Base(destination)); err != nil {
			return fmt.Errorf("personal destination is occupied: %w", err)
		}
	}
	if err := checkComposeInstallIntent(dir); err != nil {
		if intent, readErr := readComposeSetupInstall(dir); readErr == nil {
			return intent.Review.failure(err)
		}
		return err
	}
	if attempt.ManagedAuth == "" {
		return errors.New("a new managed Compose preview requires a managed login bound to this setup attempt")
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	running, err := runningComposeLauncher(executable)
	if err != nil || running.SHA256 != attempt.LauncherSHA256 || running.Mode != attempt.LauncherMode {
		return errors.New("managed materialization requires the exact executable that opened this setup attempt")
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	launcher, binary, err := openComposeLauncher(ctx, executable, running)
	if err != nil {
		return err
	}
	defer launcher.Close()

	staged := filepath.Join(dir, composeStage)
	if err := project.checkComposeSetupScope(attempt); err != nil {
		return err
	}
	if action != "stage" {
		preview, err := openComposePreview(staged)
		if err != nil {
			return err
		}
		defer preview.Close()
		if action != "restage" {
			review, err := readReviewedCompose(dir, args[3], args[4], args[5])
			if err != nil {
				return err
			}
			if err := c.installReviewedCompose(ctx, project, dir, attempt, preview, review, action == "upgrade"); err != nil {
				return review.failure(err)
			}
			return nil
		}
		if _, err := identifyComposePreview(ctx, preview, binary, attempt.ManagedAuth); err != nil {
			return err
		}
	} else if err := requireAbsent(dir, composeStage); err != nil {
		return err
	}
	settings, err := readComposeSetupSettings(attemptRoot, args[2])
	if err != nil {
		return err
	}
	settings, err = composePreviewDefaults(settings, attempt.ManagedAuth)
	if err != nil {
		return err
	}
	review, files, err := c.stageReviewedCompose(ctx, project, dir, attempt, settings, launcher, binary, action == "restage", nil)
	if err != nil {
		return err
	}
	_, err = fmt.Fprint(c.out, composePreviewText(dir, review, files, binary, true))
	return err
}

func checkComposeMaterialization(dir string) error {
	for _, name := range []string{"evidence", "handoff.json", publicationMarker(composeInstallPrefix)} {
		if err := requireAbsent(dir, name); err != nil {
			return fmt.Errorf("managed materialization requires an attempt without proof or handoff: %w", err)
		}
	}
	for _, name := range []string{composeSwap, composeScratch, composeBackup} {
		if err := requireAbsent(dir, name); err != nil {
			return fmt.Errorf("interrupted managed preview; close setup and start fresh: %w", err)
		}
	}
	return nil
}

func checkComposeInstallIntent(dir string) error {
	if err := requireAbsent(dir, composeInstallIntent); err != nil {
		return fmt.Errorf("this attempt already started a managed install: %w", err)
	}
	return nil
}

func readReviewedCompose(dir, id, revision, token string) (composeSetupReview, error) {
	var review composeSetupReview
	if err := readJSON(dir, composeReviewRecord, &review); err != nil {
		return review, fmt.Errorf("read managed preview review: %w", err)
	}
	if review.ID != id {
		return review, errors.New("preview ID differs from the current managed preview; inspect it before approving installation")
	}
	if review.Revision != revision || review.Token != token {
		return review, errors.New("managed preview review changed; inspect the current preview and obtain fresh approval")
	}
	return review, nil
}

func (p project) checkComposeSetupScope(attempt setupAttempt) error {
	stateDirs, err := managedComposeStateDirs(p)
	if err != nil {
		return err
	}
	for _, state := range stateDirs {
		if within(state, attempt.Personal) {
			return errors.New("personal managed destination must be outside Wranglr state")
		}
	}
	return checkComposeAuthScope(attempt.ManagedAuth, p.root, append(stateDirs, attempt.Personal)...)
}

func managedComposeStateDirs(p project) ([]string, error) {
	state, err := xdgPath("XDG_STATE_HOME", ".local/state")
	if err != nil {
		return nil, err
	}
	state = filepath.Join(state, "wranglr")
	dirs := []string{p.state}
	for _, path := range []string{state, filepath.Join(state, "verification"), filepath.Join(state, "jobs")} {
		dir, err := canonicalPath(path)
		if err != nil {
			return nil, err
		}
		dirs = append(dirs, dir)
	}
	return dirs, nil
}

func checkComposeAuthScope(path, projectRoot string, directories ...string) error {
	actual, err := canonicalPath(path)
	if err != nil || actual != path {
		return errors.New("select a canonical isolated credential path")
	}
	for _, dir := range append(directories, projectRoot) {
		if within(dir, actual) {
			return errors.New("the isolated credential file must be outside the project, cookbook and Wranglr state")
		}
	}
	return checkHostCodexScope(path, projectRoot)
}

func (b cookbook) checkManagedAuth(auth, projectRoot string, authOwner composeAuthOwner) error {
	settings, err := b.boundComposeSettings()
	if err != nil {
		return err
	}
	if err := settings.checkAuthBinding(auth); err != nil {
		return err
	}
	return checkComposeAuthWithOwner(settings.AuthFile, projectRoot, authOwner)
}

func (s composeSettings) checkAuthBinding(auth string) error {
	if auth != "" && s.AuthFile != auth {
		return errors.New("auth_file differs from the managed login bound to this setup attempt")
	}
	return nil
}

func (b cookbook) boundComposeSettings() (composeSettings, error) {
	root, err := os.OpenRoot(b.Dir)
	if err != nil {
		return composeSettings{}, err
	}
	defer root.Close()
	raw, err := readFile(root, composeSettingsFile)
	if err != nil {
		return composeSettings{}, err
	}
	if err := checkBoundComposeSettings(raw, b.Files); err != nil {
		return composeSettings{}, err
	}
	return parseComposeSettings(raw)
}

func readBoundComposeSettings(root *os.Root, files []fileIdentity) ([]byte, error) {
	raw, err := readComposeSetupSettings(root, filepath.Join(root.Name(), composeSettingsFile))
	if err != nil {
		return nil, err
	}
	return raw, checkBoundComposeSettings(raw, files)
}

func checkBoundComposeSettings(raw []byte, files []fileIdentity) error {
	for _, file := range files {
		if file.Path == composeSettingsFile && file.SHA256 == digestBytes(raw) {
			return nil
		}
	}
	return errors.New("managed settings changed after verification")
}

func composeKitMetadata(raw []byte, auth string) (map[string][]byte, error) {
	settings, err := parseComposeSettings(raw)
	if err != nil {
		return nil, err
	}
	if err := settings.checkAuthBinding(auth); err != nil {
		return nil, err
	}
	config, err := toml.Marshal(composeConfig(settings))
	if err != nil {
		return nil, err
	}
	cookbook := composeCookbook
	if settings.Reviews {
		cookbook = strings.Replace(composeCookbook, "corrections and no focused reviews or checkpoints.",
			"corrections and three direct focused reviews after validation. Each review\n"+
				"gets an independent read-only view and a fresh private native process.\n"+
				"Review resolution and checkpoints are disabled.", 1)
	}
	return map[string][]byte{"cookbook.md": []byte(cookbook), "wranglr.toml": config,
		composeSettingsFile: raw, composeTemplateFile: []byte(composeTemplate)}, nil
}

func verifyComposeKitMetadata(root *os.Root, managedConfig []byte) (map[string][]byte, error) {
	raw, err := readFile(root, composeSettingsFile)
	if err != nil {
		return nil, err
	}
	expected, err := composeKitMetadata(raw, "")
	if err != nil {
		return nil, err
	}
	if managedConfig != nil && !bytes.Equal(managedConfig, expected["wranglr.toml"]) {
		return nil, errors.New("managed cookbook configuration differs from the exact declared settings")
	}
	for name, contents := range expected {
		actual, err := readFile(root, name)
		if err != nil || !bytes.Equal(actual, contents) {
			return nil, fmt.Errorf("managed kit metadata differs at %s", name)
		}
	}
	return expected, nil
}

// Resolve aliases on the way to the executable without following its leaf.
// The managed input checks must still reject a symlink in place of the file.
func canonicalComposeExecutable(path string) (string, error) {
	dir := filepath.Dir(path)
	if dir == string(filepath.Separator) {
		return path, nil
	}
	dir, err := canonicalPath(dir)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, filepath.Base(path)), nil
}

func openComposeExecutableRoot(path string) (*os.Root, error) {
	path, err := canonicalComposeExecutable(path)
	if err != nil {
		return nil, err
	}
	return os.OpenRoot(filepath.Dir(path))
}

func identifyComposeExecutable(ctx context.Context, root *os.Root, name string) (fileIdentity, error) {
	identity, err := identifyInputFile(ctx, root, name, nil)
	if err == nil && identity.Target != filepath.Join(root.Name(), name) {
		return fileIdentity{}, errors.New("managed executable must not be a symlink")
	}
	return identity, err
}

func openComposeLauncher(ctx context.Context, executable string, pin fileIdentity) (*os.Root, fileIdentity, error) {
	root, err := openComposeExecutableRoot(executable)
	if err != nil {
		return nil, fileIdentity{}, err
	}
	binary, err := identifyComposeExecutable(ctx, root, filepath.Base(executable))
	if err == nil && (binary.SHA256 != pin.SHA256 || binary.Mode != pin.Mode || binary.Mode.Perm()&0111 == 0) {
		err = errors.New("setup launcher path changed before materialization")
	}
	if err != nil {
		root.Close()
		return nil, fileIdentity{}, err
	}
	return root, binary, nil
}

func stageComposePreview(ctx context.Context, dir string, settings []byte, launcher *os.Root, binary fileIdentity, auth string) (_ []fileIdentity, _ composeDirectoryID, err error) {
	scratch := filepath.Join(dir, composeScratch)
	var identity composeDirectoryID
	if err := os.Mkdir(scratch, 0700); err != nil {
		return nil, identity, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(scratch))
		}
	}()
	if err := writeComposePreview(ctx, scratch, settings, launcher, binary, auth); err != nil {
		return nil, identity, err
	}
	preview, err := openComposePreview(scratch)
	if err != nil {
		return nil, identity, err
	}
	defer preview.Close()
	info, err := preview.Stat(".")
	if err != nil {
		return nil, identity, err
	}
	identity = composeDirID(info)
	files, err := identifyComposePreview(ctx, preview, binary, auth)
	return files, identity, err
}

func readComposeSetupSettings(attempt *os.Root, path string) ([]byte, error) {
	absolute, err := filepath.Abs(path)
	if err != nil || filepath.Dir(absolute) != attempt.Name() {
		return nil, errors.New("settings must be a private direct file in the active setup attempt")
	}
	name := filepath.Base(absolute)
	info, err := attempt.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !directComposeFile(info) || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("settings must use a canonical path to a private regular file without aliases")
	}
	file, err := openCheckedEvidenceFile(attempt, name, info)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !directComposeFile(opened) || opened.Mode().Perm()&0077 != 0 {
		return nil, errors.New("private preview settings changed before reading")
	}
	data, err := io.ReadAll(io.LimitReader(file, smallFileLimit+1))
	if len(data) > smallFileLimit {
		return nil, errors.New("managed settings exceed 1 MiB")
	}
	return data, err
}

func composePreviewDefaults(data []byte, auth string) ([]byte, error) {
	var fields map[string]any
	if err := toml.Unmarshal(data, &fields); err != nil {
		return nil, errors.New("invalid managed Compose settings TOML")
	}
	// Match the struct decoder's case-insensitive field lookup.
	reviewsSet, authSet := false, false
	for key := range fields {
		switch strings.ToLower(key) {
		case "implementation_reviews":
			reviewsSet = true
		case "auth_file":
			if authSet {
				return nil, errors.New("managed preview settings must declare auth_file only once")
			}
			authSet = true
		}
	}
	if !authSet && auth != "" {
		binding, err := toml.Marshal(map[string]string{"auth_file": auth})
		if err != nil {
			return nil, err
		}
		data = append(binding, data...)
	}
	if !reviewsSet {
		data = append([]byte("implementation_reviews = true\n"), data...)
	}
	return data, nil
}

func writeComposePreview(ctx context.Context, dir string, data []byte, launcher *os.Root, binary fileIdentity, auth string) error {
	expected, err := composeKitMetadata(data, auth)
	if err != nil {
		return err
	}
	for name, contents := range expected {
		if err := writeSyncedFile(filepath.Join(dir, name), contents); err != nil {
			return err
		}
	}
	target, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer target.Close()
	binary.Path = composeEntry
	if err := copyManagedFile(ctx, launcher, target, binary); err != nil {
		return err
	}
	return syncDirectory(dir)
}

func publishComposePreview(dir string, replace bool) error {
	staged := filepath.Join(dir, composeStage)
	scratch := filepath.Join(dir, composeScratch)
	if !replace {
		if err := requireAbsent(dir, composeStage); err != nil {
			return err
		}
		if err := os.Rename(scratch, staged); err != nil {
			return err
		}
		return syncDirectory(dir)
	}
	backup := filepath.Join(dir, composeBackup)
	marker := filepath.Join(dir, composeSwap)
	if err := requireAbsent(dir, composeBackup); err != nil {
		return err
	}
	if err := writeSyncedFile(marker, nil); err != nil {
		return err
	}
	if err := syncDirectory(dir); err != nil {
		return err
	}
	if err := os.Rename(staged, backup); err != nil {
		return err
	}
	if err := os.Rename(scratch, staged); err != nil {
		return err
	}
	if err := syncDirectory(dir); err != nil {
		return err
	}
	if err := os.RemoveAll(backup); err != nil {
		return err
	}
	if err := syncDirectory(dir); err != nil {
		return err
	}
	return os.Remove(marker)
}

func openComposePreview(path string) (*os.Root, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode().Perm() != 0700 {
		return nil, errors.New("managed preview must be a private directory, without aliases")
	}
	return os.OpenRoot(path)
}

func directComposeFile(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && info.Mode().IsRegular() && stat.Nlink == 1
}

func checkComposeInventory(source *os.Root) error {
	dir, err := source.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(6)
	if err != nil || len(entries) != 5 {
		return errors.New("staged managed kit must contain the five expected files")
	}
	for _, entry := range entries {
		info, err := source.Lstat(entry.Name())
		if err != nil {
			return err
		}
		if !directComposeFile(info) {
			return fmt.Errorf("staged file %q must be regular and unaliased", entry.Name())
		}
	}
	return nil
}

func identifyComposePreview(ctx context.Context, source *os.Root, binary fileIdentity, auth string) ([]fileIdentity, error) {
	if err := checkComposeInventory(source); err != nil {
		return nil, err
	}
	raw, err := readFile(source, composeSettingsFile)
	if err != nil {
		return nil, err
	}
	expected, err := composeKitMetadata(raw, auth)
	if err != nil {
		return nil, err
	}
	stagedBinary, err := identifyComposeExecutable(ctx, source, composeEntry)
	if err != nil || stagedBinary.SHA256 != binary.SHA256 || stagedBinary.Mode != binary.Mode {
		return nil, errors.New("staged managed binary differs from the executable driving setup")
	}
	files := []fileIdentity{stagedBinary}
	for name, data := range expected {
		file, err := identifyInputFile(ctx, source, name, data)
		if err != nil {
			return nil, fmt.Errorf("managed kit metadata differs at %s: %w", name, err)
		}
		if file.Mode != 0600 || file.Target != filepath.Join(source.Name(), name) {
			return nil, fmt.Errorf("staged file %q must be a direct regular 0600 file", name)
		}
		files = append(files, file)
	}
	slices.SortFunc(files, func(a, b fileIdentity) int { return strings.Compare(a.Path, b.Path) })
	return files, nil
}

func composePreviewID(files []fileIdentity) string {
	digest := sha256.New()
	for _, file := range files {
		fmt.Fprintf(digest, "%s\x00%o\x00%s\n", file.Path, file.Mode, file.SHA256)
	}
	return fmt.Sprintf("%x", digest.Sum(nil))
}

func installComposeKit(ctx context.Context, source *os.Root, files []fileIdentity, destination string) error {
	parentPath := filepath.Dir(destination)
	actual, err := canonicalPath(parentPath)
	if err != nil || actual != parentPath {
		return errors.New("personal destination parent changed before installation")
	}
	if err := os.MkdirAll(parentPath, 0700); err != nil {
		return err
	}
	parent, err := os.OpenRoot(parentPath)
	if err != nil {
		return err
	}
	defer parent.Close()
	return installComposeKitAt(ctx, source, files, destination, parent)
}

func installComposeKitAt(ctx context.Context, source *os.Root, files []fileIdentity, destination string, parent *os.Root) error {
	parentPath, name := filepath.Dir(destination), filepath.Base(destination)
	held, err := parent.Stat(".")
	if err != nil {
		return err
	}
	if !composeDirectoryMatches(parentPath, held) {
		return errors.New("personal destination parent changed before installation")
	}
	// A held canonical parent confines reservation and copy to the reviewed location.
	if err := parent.Mkdir(name, 0700); err != nil {
		return err
	}
	reserved, err := parent.Lstat(name)
	if err != nil || !reserved.IsDir() {
		return errors.New("personal destination changed during reservation")
	}
	target, err := parent.OpenRoot(name)
	if err != nil {
		return err
	}
	defer target.Close()
	opened, err := target.Stat(".")
	if err != nil || !os.SameFile(reserved, opened) {
		return errors.New("personal destination changed during reservation")
	}
	for _, file := range files {
		if err := copyManagedFile(ctx, source, target, file); err != nil {
			return fmt.Errorf("installation interrupted at %q; inspect that new directory before retrying: %w", destination, err)
		}
	}
	if err := errors.Join(syncComposeDirectory(target), syncComposeDirectory(parent)); err != nil {
		return err
	}
	if !composeDirectoryMatches(destination, opened) {
		return errors.New("personal destination changed during installation")
	}
	return nil
}

func composeDirectoryMatches(path string, held os.FileInfo) bool {
	actual, err := canonicalPath(path)
	if err != nil || actual != path {
		return false
	}
	current, err := os.Lstat(path)
	return err == nil && os.SameFile(held, current)
}

func syncComposeDirectory(root *os.Root) error {
	file, err := root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(file.Sync(), file.Close())
}

func copyManagedFile(ctx context.Context, source, target *os.Root, identity fileIdentity) error {
	out, err := target.OpenFile(identity.Path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	err = streamManagedFile(ctx, source, identity, out)
	return errors.Join(err, out.Chmod(identity.Mode), out.Sync(), out.Close())
}

func streamManagedFile(ctx context.Context, source *os.Root, identity fileIdentity, out io.Writer) error {
	path, err := filepath.Rel(source.Name(), identity.Target)
	if err != nil {
		return err
	}
	in, size, err := openImplementationFile(source, path)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil || info.Mode() != identity.Mode {
		return errors.New("managed input mode changed during copy")
	}
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, hash), io.LimitReader(contextReader{ctx, in}, size+1))
	if err != nil {
		return err
	}
	if n != size || fmt.Sprintf("%x", hash.Sum(nil)) != identity.SHA256 {
		return fmt.Errorf("managed input %q changed during copy", identity.Path)
	}
	return ctx.Err()
}

var errStaleManagedLauncher = errors.New("the verified Managed Compose kit uses a different launcher. Run `wranglr setup` for the managed upgrade or use the matching old release")

func (b cookbook) verifyManagedExecutable() error {
	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("identify the running managed launcher: %w", err)
	}
	running, err := runningComposeLauncher(executable)
	if err != nil {
		return fmt.Errorf("read the running managed launcher identity: %w", err)
	}
	return b.matchManagedLauncher(running)
}

func (b cookbook) matchManagedLauncher(running fileIdentity) error {
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	root, err := openComposePreview(b.Dir)
	if err != nil {
		return fmt.Errorf("inspect the verified managed launcher at %q: %w", b.Dir, err)
	}
	defer root.Close()
	entry, err := identifyComposeExecutable(ctx, root, composeEntry)
	if err != nil {
		return fmt.Errorf("read the verified managed launcher identity: %w", err)
	}
	info, err := root.Stat(".")
	if err != nil || !composeDirectoryMatches(b.Dir, info) || !slices.Contains(b.Files, entry) {
		return errors.New("verified managed launcher changed during inspection; inspect the kit and run `wranglr setup --interactive` for repair")
	}
	return compareManagedLaunchers(entry, running)
}

func compareManagedLaunchers(installed, running fileIdentity) error {
	if installed.SHA256 != running.SHA256 || installed.Mode != running.Mode {
		return errStaleManagedLauncher
	}
	return nil
}

func runningComposeLauncher(executable string) (fileIdentity, error) {
	if runtime.GOOS == "linux" {
		executable = "/proc/self/exe"
	}
	f, err := os.Open(executable)
	if err != nil {
		return fileIdentity{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 || info.Size() > implementationByteLimit {
		return fileIdentity{}, errors.New("setup launcher is not a bounded regular executable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(contextReader{ctx, f}, info.Size()+1))
	if err != nil || n != info.Size() {
		return fileIdentity{}, errors.Join(err, io.ErrUnexpectedEOF)
	}
	return fileIdentity{SHA256: fmt.Sprintf("%x", h.Sum(nil)), Mode: info.Mode()}, nil
}
