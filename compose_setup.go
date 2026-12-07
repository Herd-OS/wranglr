package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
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
		return s, errors.New("auth_file must be the absolute path of the separately approved isolated native Codex login file")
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
	if c.Runner != composeRunner {
		return nil
	}
	if brief.Limits.CorrectionsPerCategory == nil || *brief.Limits.CorrectionsPerCategory != 0 {
		return errors.New("managed Compose requires explicit limits.corrections_per_category = 0")
	}
	if brief.Repair != nil {
		return errors.New("managed Compose supports only the initial implementation turn")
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
	if len(args) != 3 {
		return errors.New("usage: setup-compose ATTEMPT stage CONFIG or setup-compose ATTEMPT install --owner-confirmed")
	}
	root, err := gitRoot("")
	if err != nil {
		return err
	}
	project, err := projectAt(root)
	if err != nil {
		return err
	}
	dir := filepath.Clean(args[0])
	id := filepath.Base(dir)
	if filepath.Dir(dir) != project.state || !strings.HasPrefix(id, "setup-") {
		return errors.New("setup-compose requires the active personal setup attempt")
	}
	lock, err := os.Open(filepath.Join(dir, "proof.lock"))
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
	var attempt setupAttempt
	if err := readJSON(dir, "attempt.json", &attempt); err != nil || attempt.ID != id || attempt.Root != root {
		return errors.New("setup attempt binding differs from the active project")
	}
	destination, err := project.personalDir()
	if err != nil {
		return err
	}
	if err := requireAbsent(filepath.Dir(destination), filepath.Base(destination)); err != nil {
		return fmt.Errorf("personal destination is occupied; keep the existing files or use the existing cookbook selection: %w", err)
	}
	staged := filepath.Join(dir, composeStage)
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	digest, err := composeExecutableDigest(executable)
	if err != nil || digest != attempt.LauncherSHA256 {
		return errors.New("managed materialization requires the exact executable that opened this setup attempt")
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	switch {
	case args[1] == "stage":
		if err := stageComposeKitWithPin(ctx, staged, executable, args[2], digest); err != nil {
			return err
		}
		if err := checkComposeAuthScope(staged, root, project.state, destination); err != nil {
			return err
		}
		fmt.Fprintf(c.out, "Staged managed Compose at %s for review. Personal destination: %s\n", staged, destination)
	case args[1] == "install" && args[2] == "--owner-confirmed":
		if err := checkComposeAuthScope(staged, root, project.state, destination); err != nil {
			return err
		}
		if err := installComposeKit(ctx, staged, executable, destination); err != nil {
			return err
		}
		fmt.Fprintf(c.out, "Installed managed Compose at %s. Use the separate setup proof after owner authorization.\n", destination)
	default:
		return errors.New("explicitly stage or owner-confirm the managed Compose installation")
	}
	return nil
}

func checkComposeAuthScope(staged string, directories ...string) error {
	root, err := os.OpenRoot(staged)
	if err != nil {
		return err
	}
	defer root.Close()
	raw, err := readFile(root, composeSettingsFile)
	if err != nil {
		return err
	}
	settings, err := parseComposeSettings(raw)
	if err != nil {
		return err
	}
	actual, err := canonicalPath(settings.AuthFile)
	if err != nil || actual != settings.AuthFile {
		return errors.New("select a canonical isolated credential path")
	}
	for _, dir := range directories {
		if within(dir, actual) {
			return errors.New("the isolated credential file must be outside the project, cookbook and Wranglr job state")
		}
	}
	return nil
}

func composeKitMetadata(raw []byte) (map[string][]byte, error) {
	settings, err := parseComposeSettings(raw)
	if err != nil {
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
	expected, err := composeKitMetadata(raw)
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

func stageComposeKit(ctx context.Context, dir, executable, settingsPath string) (err error) {
	return stageComposeKitWithPin(ctx, dir, executable, settingsPath, "")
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

func stageComposeKitWithPin(ctx context.Context, dir, executable, settingsPath, pin string) (err error) {
	settingsPath, err = filepath.Abs(settingsPath)
	if err != nil {
		return err
	}
	parent, err := os.OpenRoot(filepath.Dir(settingsPath))
	if err != nil {
		return err
	}
	defer parent.Close()
	data, err := readFile(parent, filepath.Base(settingsPath))
	if err != nil {
		return err
	}
	expected, err := composeKitMetadata(data)
	if err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	for name, contents := range expected {
		if err := writeSyncedFile(filepath.Join(dir, name), contents); err != nil {
			return err
		}
	}
	source, err := openComposeExecutableRoot(executable)
	if err != nil {
		return err
	}
	defer source.Close()
	target, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer target.Close()
	identity, err := identifyComposeExecutable(ctx, source, filepath.Base(executable))
	if err != nil {
		return err
	}
	if pin != "" && pin != identity.SHA256 {
		return errors.New("setup launcher path changed before staging")
	}
	identity.Path = composeEntry
	if err := copyManagedFile(ctx, source, target, identity); err != nil {
		return err
	}
	return syncDirectory(dir)
}

func installComposeKit(ctx context.Context, staged, executable, destination string) error {
	source, err := os.OpenRoot(staged)
	if err != nil {
		return err
	}
	defer source.Close()
	expected, err := verifyComposeKitMetadata(source, nil)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(staged)
	if err != nil || len(entries) != len(expected)+1 {
		return errors.New("staged managed kit must contain the five expected files")
	}
	self, err := openComposeExecutableRoot(executable)
	if err != nil {
		return err
	}
	defer self.Close()
	binary, err := identifyComposeExecutable(ctx, self, filepath.Base(executable))
	if err != nil {
		return err
	}
	stagedBinary, err := identifyComposeExecutable(ctx, source, composeEntry)
	if err != nil || stagedBinary.SHA256 != binary.SHA256 || stagedBinary.Mode != binary.Mode {
		return errors.New("staged managed binary differs from the executable driving setup")
	}
	files := []fileIdentity{stagedBinary}
	for name, data := range expected {
		file, err := identifyInputFile(ctx, source, name, data)
		if err != nil {
			return err
		}
		files = append(files, file)
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0700); err != nil {
		return err
	}
	// Reserving the exact canonical destination fails closed on concurrent owner files.
	if err := os.Mkdir(destination, 0700); err != nil {
		return err
	}
	target, err := os.OpenRoot(destination)
	if err != nil {
		return err
	}
	defer target.Close()
	for _, file := range files {
		if err := copyManagedFile(ctx, source, target, file); err != nil {
			return fmt.Errorf("installation interrupted at %q; inspect that new directory before retrying: %w", destination, err)
		}
	}
	return errors.Join(syncDirectory(destination), syncDirectory(filepath.Dir(destination)))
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

func (b cookbook) verifyManagedExecutable() error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	root, err := openComposeExecutableRoot(executable)
	if err != nil {
		return err
	}
	defer root.Close()
	running, err := identifyComposeExecutable(ctx, root, filepath.Base(executable))
	if err != nil {
		return err
	}
	for _, file := range b.Files {
		if file.Path == composeEntry && file.Target == filepath.Join(b.Dir, composeEntry) &&
			file.SHA256 == running.SHA256 && file.Mode == running.Mode {
			return nil
		}
	}
	return errors.New("managed Compose proof needs the exact running release copied by setup; keep the previous selection or stage with the matching release")
}

func composeExecutableDigest(executable string) (string, error) {
	if runtime.GOOS == "linux" {
		executable = "/proc/self/exe"
	}
	f, err := os.Open(executable)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > implementationByteLimit {
		return "", errors.New("setup launcher is not a bounded regular executable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(contextReader{ctx, f}, info.Size()+1))
	if err != nil || n != info.Size() {
		return "", errors.Join(err, io.ErrUnexpectedEOF)
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}
