package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/pelletier/go-toml/v2"
)

type project struct {
	root, personal, state string
}

func projectAt(root string) (project, error) {
	config, err := xdgPath("XDG_CONFIG_HOME", ".config")
	if err != nil {
		return project{}, err
	}
	state, err := xdgPath("XDG_STATE_HOME", ".local/state")
	if err != nil {
		return project{}, err
	}
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(root)))
	state, err = canonicalPath(filepath.Join(state, "wranglr", "verification", id))
	if err != nil {
		return project{}, fmt.Errorf("resolve Wranglr state: %w", err)
	}
	if within(root, state) {
		return project{}, errors.New("set XDG_STATE_HOME outside the consumer Git checkout")
	}
	return project{
		root:     root,
		personal: filepath.Join(config, "wranglr", "projects", id),
		state:    state,
	}, nil
}

func xdgPath(key, fallback string) (string, error) {
	if path := os.Getenv(key); filepath.IsAbs(path) {
		return filepath.Clean(path), nil
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return "", fmt.Errorf("set %s to an absolute path or configure an absolute home directory", key)
	}
	return filepath.Join(home, fallback), nil
}

func (p project) cookbookDir(selection string) (string, error) {
	switch selection {
	case "personal":
		return p.personalDir()
	case "repository":
		return directChild(p.root, ".wranglr")
	default:
		return "", errors.New("select personal or repository setup explicitly")
	}
}

func (p project) personalDir() (string, error) {
	base, err := canonicalPath(filepath.Dir(p.personal))
	if err != nil {
		return "", err
	}
	directory, err := directChild(base, filepath.Base(p.personal))
	if err != nil {
		return "", err
	}
	if within(p.root, directory) || within(directory, p.root) {
		return "", errors.New("select a personal configuration directory outside the consumer Git root")
	}
	return directory, nil
}

func directChild(parent, name string) (string, error) {
	path := filepath.Join(parent, name)
	info, err := os.Lstat(path)
	if err == nil && !info.IsDir() {
		return "", fmt.Errorf("cookbook path %q must be a directory and cannot be a symlink", path)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return path, nil
}

func canonicalPath(path string) (string, error) {
	separator := string(filepath.Separator)
	return confinedPath(separator, strings.TrimPrefix(path, separator))
}

func within(root, path string) bool {
	relative, err := filepath.Rel(root, path)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

// Inspect each existing ancestor so even a path with a missing leaf cannot
// escape through symlinks. A missing ancestor has no further links to resolve.
func confinedPath(root, relative string) (string, error) {
	if err := validateRelativePath(root, relative); err != nil {
		return "", err
	}
	current := root
	parts := strings.Split(filepath.Clean(relative), string(filepath.Separator))
	for i, part := range parts {
		current = filepath.Join(current, part)
		_, err := os.Lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			return filepath.Join(append([]string{current}, parts[i+1:]...)...), nil
		}
		if err != nil {
			return "", err
		}
		current, err = filepath.EvalSymlinks(current)
		if err != nil || !within(root, current) {
			return "", fmt.Errorf("path %q has an unresolved symlink or escapes %q", relative, root)
		}
	}
	return current, nil
}

func validateRelativePath(root, relative string) error {
	if relative == "" || !filepath.IsLocal(relative) {
		return fmt.Errorf("path %q must be relative to %q", relative, root)
	}
	for part := range strings.SplitSeq(relative, string(filepath.Separator)) {
		if part == ".." {
			return fmt.Errorf("path %q contains a parent traversal", relative)
		}
	}
	return nil
}

type cookbookConfig struct {
	Runner                         string                `toml:"runner,omitempty"`
	ImplementationReviewResolution bool                  `toml:"implementation_review_resolution"`
	ImplementationReviews          bool                  `toml:"implementation_reviews"`
	Implementation                 *bool                 `toml:"implementation"`
	ImplementationChecks           []implementationCheck `toml:"implementation_checks"`
	CheckpointResume               *bool                 `toml:"checkpoint_resume"`
	Version                        int                   `toml:"version"`
	Boundary                       string                `toml:"boundary"`
	SpecDir                        *string               `toml:"spec_dir"`
	Inputs                         []string              `toml:"inputs"`
	StopInputs                     []string              `toml:"stop_inputs"`
	Prerequisites                  []string              `toml:"prerequisites"`
	Readiness                      []string              `toml:"readiness"`
	Prepare                        []string              `toml:"prepare"`
	Turn                           []string              `toml:"turn"`
	Collect                        []string              `toml:"collect"`
	Stop                           []string              `toml:"stop"`
}

const defaultSpecDir = "docs/specs"

type fileIdentity struct {
	Path, Target, SHA256 string
	Mode                 os.FileMode
}

type cookbook struct {
	Dir, SpecDir string
	Files        []fileIdentity
	Config       cookbookConfig
}

func (p project) loadCookbook(selection string) (cookbook, error) {
	return p.loadCookbookWithSpecDir(selection, "")
}

func (p project) loadCookbookWithSpecDir(selection, pinnedSpecDir string) (cookbook, error) {
	dir, err := p.cookbookDir(selection)
	if err != nil {
		return cookbook{}, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return cookbook{}, err
	}
	defer root.Close()
	config, err := readFile(root, "wranglr.toml")
	if err != nil {
		return cookbook{}, err
	}
	var book cookbook
	book.Dir = dir
	book.Config, err = parseCookbookConfig(config)
	if err != nil {
		return cookbook{}, err
	}
	identify := inputIdentifier(identifyFile)
	if book.Config.Runner == composeRunner {
		if selection != "personal" {
			return cookbook{}, errors.New("the managed Compose runner is a personal selection")
		}
		if _, err := verifyComposeKitMetadata(root, config); err != nil {
			return cookbook{}, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
		defer cancel()
		identify = boundedInputs(ctx)
	}
	book.SpecDir = pinnedSpecDir
	if book.SpecDir == "" {
		book.SpecDir, err = p.resolveCookbookSpecDir(book.Config)
		if err != nil {
			return cookbook{}, err
		}
	}
	inputs, err := book.Config.fileInputs(dir, false)
	if err != nil {
		return cookbook{}, err
	}
	for _, input := range inputs {
		var expected []byte
		if input.path == "wranglr.toml" {
			expected = config
		}
		identity, err := identify(root, input.path, expected)
		if err != nil {
			return cookbook{}, err
		}
		if input.executable && identity.Mode.Perm()&0111 == 0 {
			return cookbook{}, fmt.Errorf("cookbook entry point %q must be executable", input.path)
		}
		book.Files = append(book.Files, identity)
	}
	return book, nil
}

func parseCookbookConfig(data []byte) (cookbookConfig, error) {
	var config cookbookConfig
	if err := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&config); err != nil {
		return config, fmt.Errorf("parse wranglr.toml: %w", err)
	}
	if config.Version != 1 && config.Version != 2 {
		return config, errors.New("wranglr.toml must specify version = 1 or version = 2")
	}
	if config.Version == 1 && config.CheckpointResume != nil {
		return config, errors.New("checkpoint_resume requires cookbook version = 2")
	}
	if config.Version != 2 && config.Implementation != nil || config.ImplementationChecks != nil && !config.implementationEnabled() {
		return config, errors.New("implementation checks require a version 2 cookbook with implementation enabled")
	}
	if config.ImplementationReviews && !config.implementationEnabled() {
		return config, errors.New("implementation_reviews requires a version 2 cookbook with implementation enabled")
	}
	if config.ImplementationReviewResolution && (!config.implementationEnabled() || !config.ImplementationReviews) {
		return config, errors.New("implementation_review_resolution requires a version 2 cookbook with implementation and implementation_reviews enabled")
	}
	if err := validateImplementationChecks(config.ImplementationChecks); err != nil {
		return config, err
	}
	if strings.TrimSpace(config.Boundary) == "" {
		return config, errors.New("wranglr.toml must identify the owner-reviewed execution boundary")
	}
	return config, config.checkManagedShape()
}

func (config cookbookConfig) checkpointEnabled() bool {
	return config.CheckpointResume != nil && *config.CheckpointResume
}

func (p project) resolveCookbookSpecDir(config cookbookConfig) (string, error) {
	specDir := defaultSpecDir
	if config.SpecDir != nil {
		specDir = *config.SpecDir
	}
	dir, err := confinedPath(p.root, specDir)
	if err != nil {
		return "", fmt.Errorf("spec_dir: %w", err)
	}
	if info, err := os.Stat(dir); err == nil && !info.IsDir() {
		return "", fmt.Errorf("spec_dir %q must be a directory", specDir)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("spec_dir: %w", err)
	}
	return dir, nil
}

type recipeOperation struct {
	name string
	args []string
}

func (config cookbookConfig) commands() []recipeOperation {
	return []recipeOperation{
		{"readiness", config.Readiness}, {"prepare", config.Prepare}, {"turn", config.Turn},
		{"collect", config.Collect}, {"stop", config.Stop},
	}
}

type cookbookInput struct {
	path       string
	executable bool
}

func (config cookbookConfig) fileInputs(dir string, stopOnly bool) ([]cookbookInput, error) {
	paths := append([]string{}, config.StopInputs...)
	commands := config.commands()
	if stopOnly {
		commands = []recipeOperation{{"stop", config.Stop}}
	} else {
		paths = append(append([]string{"cookbook.md", "wranglr.toml"}, config.Inputs...), paths...)
	}
	executables := make(map[string]bool)
	for _, command := range commands {
		if len(command.args) == 0 {
			return nil, fmt.Errorf("wranglr.toml requires the %s executable and argument list", command.name)
		}
		paths = append(paths, command.args[0])
		executables[filepath.Clean(command.args[0])] = true
	}
	var inputs []cookbookInput
	seen := make(map[string]bool)
	for _, path := range paths {
		if err := validateRelativePath(dir, path); err != nil {
			return nil, err
		}
		clean := filepath.Clean(path)
		if !seen[clean] {
			inputs = append(inputs, cookbookInput{clean, executables[clean]})
			seen[clean] = true
		}
	}
	return inputs, nil
}

const smallFileLimit = 1 << 20

func readFile(root *os.Root, path string) ([]byte, error) {
	file, err := regularFile(root, path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, smallFileLimit+1))
	if len(data) > smallFileLimit {
		return nil, fmt.Errorf("%s exceeds 1 MiB", path)
	}
	return data, err
}

func regularFile(root *os.Root, path string) (*os.File, error) {
	info, err := root.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%q must be a regular file", path)
	}
	// A FIFO substituted between stat and open must not block the read.
	// Keep following in-root aliases for existing custom cookbook inputs.
	file, err := root.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		file.Close()
		return nil, fmt.Errorf("regular file %q changed during opening", path)
	}
	return file, nil
}

type inputIdentifier func(*os.Root, string, []byte) (fileIdentity, error)

func identifyFile(root *os.Root, path string, expected []byte) (fileIdentity, error) {
	return identifyInputFile(nil, root, path, expected)
}

func boundedInputs(ctx context.Context) inputIdentifier {
	return func(root *os.Root, path string, expected []byte) (fileIdentity, error) {
		return identifyInputFile(ctx, root, path, expected)
	}
}

func identifyInputFile(ctx context.Context, root *os.Root, path string, expected []byte) (fileIdentity, error) {
	target, err := confinedPath(root.Name(), path)
	if err != nil {
		return fileIdentity{}, err
	}
	targetPath, err := filepath.Rel(root.Name(), target)
	if err != nil {
		return fileIdentity{}, err
	}
	var file *os.File
	var size int64
	if ctx == nil {
		file, err = regularFile(root, targetPath)
	} else {
		file, size, err = openImplementationFile(root, targetPath)
	}
	if err != nil {
		return fileIdentity{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return fileIdentity{}, err
	}
	hash := sha256.New()
	var input io.Reader = file
	if ctx != nil {
		input = io.LimitReader(contextReader{ctx, file}, size+1)
	}
	n, err := io.Copy(hash, input)
	if err != nil {
		return fileIdentity{}, err
	}
	if ctx != nil && n != size {
		return fileIdentity{}, fmt.Errorf("input %q changed size during inspection", path)
	}
	digest := hash.Sum(nil)
	if expected != nil {
		want := sha256.Sum256(expected)
		if !bytes.Equal(digest, want[:]) {
			return fileIdentity{}, fmt.Errorf("%q changed during inspection", path)
		}
	}
	return fileIdentity{Path: path, Target: target, SHA256: fmt.Sprintf("%x", digest), Mode: info.Mode()}, nil
}

func (file fileIdentity) verify(root *os.Root) error {
	return file.verifyWith(root, identifyFile)
}

func (file fileIdentity) verifyWith(root *os.Root, identify inputIdentifier) error {
	actual, err := identify(root, file.Path, nil)
	if err != nil {
		return err
	}
	if actual != file {
		return fmt.Errorf("cookbook input %q changed", file.Path)
	}
	return nil
}

func readJSON(dir, name string, value any) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	data, err := readFile(root, name)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, value); err != nil {
		return fmt.Errorf("invalid %s: %w", name, err)
	}
	return nil
}

func saveJSON(dir, name string, value any) error {
	return replaceJSON(dir, name, ".wranglr-", value, false)
}

func replaceJSON(dir, name, prefix string, value any, durable bool) error {
	if err := replaceJSONFile(dir, name, prefix, value, durable); err != nil {
		return err
	}
	if durable {
		return syncDirectory(dir)
	}
	return nil
}

// replaceJSONFile syncs the file when requested. The caller owns the directory sync.
func replaceJSONFile(dir, name, prefix string, value any, durable bool) error {
	file, err := os.CreateTemp(dir, prefix)
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	writeErr := json.NewEncoder(file).Encode(value)
	info, statErr := file.Stat()
	if err := errors.Join(writeErr, statErr); err != nil {
		file.Close()
		return err
	}
	if info.Size() > smallFileLimit {
		file.Close()
		return fmt.Errorf("%s exceeds 1 MiB", name)
	}
	var syncErr error
	if durable {
		syncErr = file.Sync()
	}
	if err := errors.Join(syncErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(dir, name))
}
