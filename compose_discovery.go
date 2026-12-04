package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/pelletier/go-toml/v2"
)

const composeDiscoveryVersion = "codex-cli 0.174.0"
const composeDiscoveryRuntime = "3ad531ae35b6619a9a6545d8d337aefb6efe9a63c7595da813a2c1e837944c1f"
const composeSelector = "wranglr_implementer"
const composeSkillPath = "codex/skills/" + executionSkillName + "/SKILL.md"

var errComposeRoleConflict = errors.New("conflicting Codex role source")

type composeDiscovery struct {
	dir, checkout, home, codex string
	files                      map[string][]byte
	nativeUID                  int
}

func (c cli) composeDiscovery(codex string) (err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if !filepath.IsAbs(codex) {
		return errors.New("discovery requires the absolute path of the pinned Codex executable")
	}
	temporary, err := os.MkdirTemp("", "wranglr-discovery-")
	if err != nil {
		return err
	}
	defer func() {
		cleanup := os.RemoveAll(temporary)
		if cleanup == nil {
			cleanup = requireAbsent(filepath.Dir(temporary), filepath.Base(temporary))
		}
		err = errors.Join(err, cleanup)
		if err == nil {
			_, err = fmt.Fprintln(c.out, "Private discovery state removed.")
		}
	}()
	dir, err := canonicalPath(temporary)
	if err != nil {
		return err
	}
	probe, err := stageComposeDiscovery(dir, codex)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(filepath.Dir(codex))
	if err != nil {
		return err
	}
	defer root.Close()
	runtime, err := identifyInputFile(ctx, root, filepath.Base(codex), nil)
	if err != nil || runtime.Target != codex || runtime.SHA256 != composeDiscoveryRuntime || runtime.Mode.Perm()&0111 == 0 {
		return fmt.Errorf("discovery requires the pinned Linux amd64 Codex executable (%s): %w", composeDiscoveryVersion, errors.Join(errors.New("runtime identity mismatch"), err))
	}
	version, err := probe.command(ctx, codex, "--version").Output()
	if err != nil || strings.TrimSpace(string(version)) != composeDiscoveryVersion {
		return fmt.Errorf("unexpected Codex runtime version: %w", errors.Join(errors.New("version mismatch"), err))
	}
	if err := probe.command(ctx, "/usr/bin/git", "init", "-q", "--template=").Run(); err != nil {
		return fmt.Errorf("initialize empty discovery checkout: %w", err)
	}
	gitVersion, err := probe.command(ctx, "/usr/bin/git", "--version").Output()
	if err != nil || !strings.HasPrefix(string(gitVersion), "git version ") {
		return fmt.Errorf("observe discovery Git version: %w", errors.Join(errors.New("version mismatch"), err))
	}
	if err := probe.discover(ctx); err != nil {
		return err
	}
	if err := probe.proveConflictRefusal(ctx); err != nil {
		return err
	}
	return json.NewEncoder(c.out).Encode(map[string]string{
		"codex_version": composeDiscoveryVersion,
		"codex_sha256":  composeDiscoveryRuntime,
		"git_version":   strings.TrimSpace(string(gitVersion)),
		"checkout":      probe.checkout,
		"selector":      composeSelector,
		"role_path":     filepath.Join(dir, implementerFile),
		"role_sha256":   digestBytes(probe.files[implementerFile]),
		"config_path":   filepath.Join(probe.home, "config.toml"),
		"config_sha256": digestBytes(probe.files["codex/config.toml"]),
		"role_evidence": "verified launch configuration",
		"skill_path":    filepath.Join(dir, composeSkillPath),
		"skill_sha256":  digestBytes(probe.files[composeSkillPath]),
		"conflict":      "project role source refused before Codex discovery",
	})
}

func stageComposeDiscovery(dir, codex string) (composeDiscovery, error) {
	p := composeDiscovery{dir: dir, checkout: filepath.Join(dir, "checkout"), home: filepath.Join(dir, "codex"), codex: codex}
	for _, path := range []string{p.checkout, filepath.Join(dir, "home"), filepath.Join(dir, "tmp")} {
		if err := os.Mkdir(path, 0700); err != nil {
			return p, err
		}
	}
	files, err := composeNativeFiles(dir, true, false)
	if err != nil {
		return p, err
	}
	p.files = files
	return p, p.stageFiles()
}

func composeNativeFiles(dir string, implementation, managed bool) (map[string][]byte, error) {
	files := map[string][]byte{}
	sources := map[string]string{
		composeSkillPath: executionSkillDir + "/SKILL.md",
		filepath.Join(filepath.Dir(composeSkillPath), "agents/openai.yaml"): executionSkillDir + "/agents/openai.yaml",
	}
	config := map[string]any{"sandbox_mode": "read-only", "approval_policy": "never"}
	if implementation {
		sources[implementerFile] = implementerSource
		config["sandbox_mode"] = "danger-full-access"
		config["agents"] = map[string]any{"max_threads": 1, "max_depth": 1, composeSelector: map[string]string{
			"description": "Sole Wranglr writer", "config_file": filepath.Join(dir, implementerFile),
		}}
	}
	if managed {
		config["openai_base_url"] = composeProxyBase
		config["allow_login_shell"] = false
		config["analytics"] = map[string]bool{"enabled": false}
		if implementation {
			config["agents"].(map[string]any)["enabled"] = true
			config["features"] = map[string]any{"multi_agent_v2": map[string]any{"enabled": true, "max_concurrent_threads_per_session": 2}}
		} else {
			config["agents"] = map[string]any{"enabled": false}
			config["features"] = map[string]any{"multi_agent_v2": false}
		}
		config["shell_environment_policy"] = map[string]any{"inherit": "none", "set": map[string]string{
			"PATH": "/usr/local/bin:/usr/bin:/bin", "HOME": filepath.Join(dir, "home"),
			"GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": "/dev/null", "GIT_ATTR_NOSYSTEM": "1",
			"GIT_TERMINAL_PROMPT": "0", "GIT_ALLOW_PROTOCOL": "", "GIT_NO_LAZY_FETCH": "1",
		}}
		config["cli_auth_credentials_store"] = "file"
	}
	data, err := toml.Marshal(config)
	if err != nil {
		return nil, err
	}
	files["codex/config.toml"] = data
	for path, source := range sources {
		raw, err := jobInstruction(source, false)
		if err != nil {
			return nil, err
		}
		files[path] = raw
	}
	return files, nil
}

func (p composeDiscovery) stageFiles() error {
	for name, data := range p.files {
		path := filepath.Join(p.dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			return err
		}
	}
	return nil
}

func (p composeDiscovery) command(ctx context.Context, executable string, args ...string) *exec.Cmd {
	cmd := boundedCommand(ctx, p.checkout, executable, args...)
	cmd.Env = []string{
		"PATH=/usr/bin:/bin",
		"HOME=" + filepath.Join(p.dir, "home"),
		"CODEX_HOME=" + p.home,
		"XDG_CONFIG_HOME=" + filepath.Join(p.dir, "home", ".config"),
		"TMPDIR=" + filepath.Join(p.dir, "tmp"),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
	}
	if p.nativeUID != 0 {
		cmd.Env = append(cmd.Env, "XDG_RUNTIME_DIR="+filepath.Join(p.dir, "tmp", "runtime"))
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Credential: &syscall.Credential{
			Uid: uint32(p.nativeUID), Gid: uint32(p.nativeUID),
		}}
	}
	return cmd
}

func (p composeDiscovery) checkFiles(ctx context.Context) error {
	for dir := p.checkout; ; dir = filepath.Dir(dir) {
		for _, name := range []string{".codex", ".agents"} {
			path := filepath.Join(dir, name)
			if err := requireEmptyDirectory(path); err != nil {
				return &os.PathError{Op: "inspect Codex project configuration", Path: path, Err: err}
			}
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	for _, path := range []string{"/etc/codex", filepath.Join(p.dir, "home", ".codex"), filepath.Join(p.dir, "home", ".agents"), filepath.Join(p.home, "plugins")} {
		if err := requireAbsent(filepath.Dir(path), filepath.Base(path)); err != nil {
			return fmt.Errorf("%w: %s: %v", errComposeRoleConflict, path, err)
		}
	}
	agents := filepath.Join(p.home, "agents")
	if p.files[implementerFile] == nil {
		if err := requireEmptyDirectory(agents); err != nil {
			return err
		}
	} else {
		entries, err := os.ReadDir(agents)
		if err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(implementerFile) {
			return fmt.Errorf("%w: expected exactly the pinned role at %s", errComposeRoleConflict, agents)
		}
	}
	root, err := os.OpenRoot(p.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for path, data := range p.files {
		file, err := identifyInputFile(ctx, root, path, data)
		if err != nil {
			return err
		}
		expectedMode := os.FileMode(0600)
		if p.nativeUID != 0 {
			expectedMode = 0640
		}
		if file.Target != filepath.Join(p.dir, path) || file.Mode != expectedMode {
			return fmt.Errorf("unexpected staged path or mode for %s", path)
		}
	}
	return nil
}

func requireEmptyDirectory(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errComposeRoleConflict
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	if len(entries) != 0 {
		return errComposeRoleConflict
	}
	return nil
}

func (p composeDiscovery) proveConflictRefusal(ctx context.Context) error {
	projectConfig := filepath.Join(p.checkout, ".codex")
	dir := filepath.Join(projectConfig, "agents")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	// Supply a valid competing role with the same native selector.
	if err := os.WriteFile(filepath.Join(dir, filepath.Base(implementerFile)), p.files[implementerFile], 0600); err != nil {
		return err
	}
	var conflict *os.PathError
	if err := p.discover(ctx); !errors.Is(err, errComposeRoleConflict) || !errors.As(err, &conflict) || conflict.Path != projectConfig {
		return fmt.Errorf("competing project role was not refused by preflight: %v", err)
	}
	return nil
}

// discover only serves the credential-free gate. The launcher must use the
// same verified cwd, environment and config before this can attest a turn.
func (p composeDiscovery) discover(ctx context.Context) error {
	if err := p.checkFiles(ctx); err != nil {
		return err
	}
	cmd := p.command(ctx, p.codex, "app-server", "--strict-config", "--listen", "stdio://")
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	defer out.Close()
	if err := cmd.Start(); err != nil {
		return err
	}
	stopClosing := context.AfterFunc(ctx, func() {
		_ = in.Close()
		_ = out.Close()
	})
	defer stopClosing()
	// EOF requests normal shutdown. The command context bounds the process
	// even if it stops responding to RPCs or ignores EOF.
	result := p.readDiscovery(in, out)
	_ = in.Close()
	// Drain stdout after the last result so shutdown notifications cannot
	// fill the pipe while Wait is pending.
	_, drainErr := io.Copy(io.Discard, out)
	waitErr := cmd.Wait()
	if err := errors.Join(result, drainErr, waitErr, ctx.Err()); err != nil {
		return fmt.Errorf("Codex discovery failed: %w", err)
	}
	return p.checkFiles(ctx)
}

func (p composeDiscovery) readDiscovery(in io.Writer, out io.Reader) error {
	reader := bufio.NewScanner(out)
	reader.Buffer(make([]byte, 4096), 8<<20)
	encoder := json.NewEncoder(in)
	call := func(id int, method string, params any, target any) error {
		if err := encoder.Encode(map[string]any{"id": id, "method": method, "params": params}); err != nil {
			return err
		}
		for reader.Scan() {
			var message struct {
				ID     int
				Error  json.RawMessage
				Result json.RawMessage
			}
			if err := json.Unmarshal(reader.Bytes(), &message); err != nil {
				return err
			}
			if message.ID != id {
				continue
			}
			if len(message.Error) != 0 || len(message.Result) == 0 {
				return fmt.Errorf("%s did not return a result", method)
			}
			return json.Unmarshal(message.Result, target)
		}
		return fmt.Errorf("%s response missing: %w", method, errors.Join(io.ErrUnexpectedEOF, reader.Err()))
	}
	var startup struct{ CodexHome string }
	if err := call(1, "initialize", map[string]any{"clientInfo": map[string]string{"name": "wranglr-discovery", "version": "1"}}, &startup); err != nil {
		return err
	}
	if startup.CodexHome != p.home {
		return errors.New("Codex initialized outside the private home")
	}
	if err := encoder.Encode(map[string]string{"method": "initialized"}); err != nil {
		return err
	}
	var config composeNativeConfig
	if err := call(2, "config/read", map[string]any{"cwd": p.checkout, "includeLayers": true}, &config); err != nil {
		return err
	}
	if err := p.checkNativeConfig(config); err != nil {
		return err
	}
	var skills struct {
		Data []struct {
			Cwd    string
			Skills []nativeSkill
			Errors []json.RawMessage
		}
	}
	if err := call(3, "skills/list", map[string]any{"cwds": []string{p.checkout}, "forceReload": true}, &skills); err != nil {
		return err
	}
	if len(skills.Data) != 1 || skills.Data[0].Cwd != p.checkout || len(skills.Data[0].Errors) != 0 {
		return errors.New("expected one error-free native skill listing for the exact checkout")
	}
	expected := filepath.Join(p.dir, composeSkillPath)
	count := 0
	for _, skill := range skills.Data[0].Skills {
		if skill.Name == executionSkillName || strings.HasSuffix(skill.Name, ":"+executionSkillName) || skill.Path == expected {
			if skill.Name != executionSkillName || skill.Path != expected || !skill.Enabled || skill.Plugin != "" {
				return errors.New("native execution skill has a conflicting identity or path")
			}
			count++
		}
	}
	if count != 1 {
		return errors.New("expected exactly one enabled native execution skill at the pinned path")
	}
	return nil
}

type composeNativeConfig struct {
	Config struct {
		Agents   map[string]any
		Sandbox  string `json:"sandbox_mode"`
		Approval string `json:"approval_policy"`
	}
	Layers []struct {
		Name           struct{ Type, File, Profile string }
		Config         json.RawMessage
		DisabledReason *string
	}
}

func (p composeDiscovery) checkNativeConfig(result composeNativeConfig) error {
	var expected map[string]any
	if err := toml.Unmarshal(p.files["codex/config.toml"], &expected); err != nil {
		return err
	}
	wantLayer, err := json.Marshal(expected)
	if err != nil {
		return err
	}
	var userLayers int
	for _, layer := range result.Layers {
		switch {
		case layer.Name.Type == "user" && layer.Name.File == filepath.Join(p.home, "config.toml") && layer.Name.Profile == "" && layer.DisabledReason == nil:
			var config any
			if err := json.Unmarshal(layer.Config, &config); err != nil {
				return err
			}
			got, err := json.Marshal(config)
			if err != nil || !bytes.Equal(got, wantLayer) {
				return errors.New("native user config differs from the staged launch configuration")
			}
			userLayers++
		case layer.Name.Type == "system" && layer.Name.File == "/etc/codex/config.toml" && string(layer.Config) == "{}" && layer.DisabledReason == nil:
			// Codex reports an empty system layer even when the file is absent.
		default:
			return errors.New("unexpected native configuration layer")
		}
	}
	if userLayers != 1 || result.Config.Sandbox != expected["sandbox_mode"] || result.Config.Approval != expected["approval_policy"] {
		return errors.New("native launch policy differs from the staged configuration")
	}
	stagedAgents, _ := expected["agents"].(map[string]any)
	if p.files[implementerFile] == nil {
		if result.Config.Agents["enabled"] != false {
			return errors.New("read-only native phase must have delegation disabled")
		}
		return nil
	}
	stagedRole, _ := stagedAgents[composeSelector].(map[string]any)
	wantAgents := map[string]any{
		"enabled":                            stagedAgents["enabled"],
		"max_concurrent_threads_per_session": stagedAgents["max_threads"],
		"max_depth":                          stagedAgents["max_depth"],
		"default_subagent_model":             nil,
		"default_subagent_reasoning_effort":  nil,
		"job_max_runtime_seconds":            nil,
		"interrupt_message":                  nil,
		composeSelector: map[string]any{
			"description":         stagedRole["description"],
			"config_file":         filepath.Join(p.dir, implementerFile),
			"nickname_candidates": nil,
		},
	}
	want, err := json.Marshal(wantAgents)
	if err != nil {
		return err
	}
	got, err := json.Marshal(result.Config.Agents)
	if err != nil || !bytes.Equal(got, want) {
		return errors.New("effective native role selector or limits differ from the staged launch configuration")
	}
	return nil
}
