package main

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	nativeTimeout = 15 * time.Second
	pluginID      = "wranglr@wranglr-local"
	setupSkill    = "wranglr:wranglr-setup"
	leadSkill     = "wranglr:wranglr-lead"
)

//go:embed plugins/wranglr/.codex-plugin/plugin.json
var sourcePluginManifest []byte

var pluginVersion = requiredPluginVersion(cliVersion)

func requiredPluginVersion(version string) string {
	if version != "wranglr 0.0.0-dev" {
		return strings.TrimPrefix(version, "wranglr ")
	}
	var manifest struct{ Version string }
	if err := json.Unmarshal(sourcePluginManifest, &manifest); err != nil || manifest.Version == "" {
		panic("invalid embedded plugin version")
	}
	return manifest.Version
}

var versionPattern = regexp.MustCompile(`^([0-9]+)\.([0-9]+)(?:\.([0-9]+))?`)

func checkTool(name, prefix string, minimum [3]int) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), nativeTimeout)
	defer cancel()
	out, err := boundedCommand(ctx, "", name, "--version").Output()
	if err != nil {
		return "", fmt.Errorf("install %s %d.%d.%d or newer and make it available on PATH: %w", name, minimum[0], minimum[1], minimum[2], err)
	}
	version := strings.TrimSpace(string(out))
	return version, requireToolVersion(name, prefix, version, minimum)
}

func requireToolVersion(name, prefix, version string, minimum [3]int) error {
	match := versionPattern.FindStringSubmatch(strings.TrimPrefix(version, prefix))
	var actual [3]int
	if !strings.HasPrefix(version, prefix) || match == nil {
		return fmt.Errorf("cannot determine %s version from %q", name, version)
	}
	for i, part := range match[1:] {
		if part != "" {
			value, err := strconv.Atoi(part)
			if err != nil {
				return fmt.Errorf("invalid %s version %q", name, version)
			}
			actual[i] = value
		}
	}
	for i, required := range minimum {
		if actual[i] > required {
			break
		}
		if actual[i] < required {
			return fmt.Errorf("upgrade %s to %d.%d.%d or newer (found %s)", name, minimum[0], minimum[1], minimum[2], version)
		}
	}
	return nil
}

func checkGit() (string, error) {
	return checkTool("git", "git version ", [3]int{2, 0, 0})
}

var minimumCodex = [3]int{0, 172, 0}

func checkCodex() (string, error) {
	return checkTool("codex", "codex-cli ", minimumCodex)
}

func boundedCommand(ctx context.Context, dir, executable string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Dir = dir
	cmd.WaitDelay = time.Second
	return cmd
}

func gitOutput(dir string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), nativeTimeout)
	defer cancel()
	cmd := boundedCommand(ctx, dir, "git", args...)
	// Explicit repository discovery should not use Git state inherited from a hook.
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_NAMESPACE",
			"GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_PREFIX",
			"GIT_CEILING_DIRECTORIES", "GIT_DISCOVERY_ACROSS_FILESYSTEM":
			continue
		}
		cmd.Env = append(cmd.Env, entry)
	}
	return cmd.Output()
}

func gitRoot(dir string) (string, error) {
	out, err := gitOutput(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return "", fmt.Errorf("find Git root: %s", strings.TrimSpace(string(exit.Stderr)))
		}
		return "", fmt.Errorf("find Git root: %w", err)
	}
	root, err := filepath.EvalSymlinks(strings.TrimSuffix(string(out), "\n"))
	if err != nil {
		return "", fmt.Errorf("canonicalize Git root: %w", err)
	}
	return filepath.Abs(root)
}

func readNativeEvents(dir string, strict bool) (string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	file, err := regularFile(root, "stdout")
	if err != nil {
		return "", err
	}
	defer file.Close()
	return nativeEvents(file, strict)
}

type nativeEvent struct {
	Type     string `json:"type"`
	ThreadID string `json:"thread_id"`
}

func parseNativeEvent(data []byte, strict bool) (nativeEvent, error) {
	var event nativeEvent
	if !strict {
		err := json.Unmarshal(data, &event)
		return event, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return event, err
	}
	if err := uniqueJSONKeys(json.NewDecoder(bytes.NewReader(data))); err != nil {
		return event, err
	}
	if err := json.Unmarshal(fields["type"], &event.Type); err != nil {
		return event, err
	}
	if id, present := fields["thread_id"]; present {
		if err := json.Unmarshal(id, &event.ThreadID); err != nil {
			return event, err
		}
	}
	return event, nil
}

func nativeEvents(input io.Reader, strict bool) (string, error) {
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 4096), 8<<20)
	var session string
	var eventErr error
	started, complete := false, false
	for scanner.Scan() {
		event, err := parseNativeEvent(scanner.Bytes(), strict)
		var problem string
		if err != nil || event.Type == "" {
			problem = "invalid native Codex JSONL event"
		} else {
			switch event.Type {
			case "thread.started":
				if session != "" || !sessionPattern.MatchString(event.ThreadID) {
					problem = "invalid or duplicate root session ID"
				} else {
					session = event.ThreadID
				}
			case "turn.started":
				if session == "" || started {
					problem = "expected one Codex turn in the recorded session"
				}
				started = true
			case "turn.completed":
				if !started || complete {
					problem = "expected one completed Codex turn"
				}
				complete = true
			case "turn.failed":
				problem = "Codex turn failed"
			}
		}
		if problem != "" && eventErr == nil {
			eventErr = errors.New(problem)
		}
	}
	if eventErr == nil && !complete {
		eventErr = errors.New("missing completed Codex turn")
	}
	return session, errors.Join(eventErr, scanner.Err())
}

type nativeSkill struct {
	Name    string
	Path    string
	Plugin  string `json:"pluginId"`
	Enabled bool
}

func checkSkills(root string, required ...string) error {
	// skills/list uses Codex's effective project configuration and installed
	// plugin cache. No thread, turn, install, or configuration write is requested.
	ctx, cancel := context.WithTimeout(context.Background(), nativeTimeout)
	defer cancel()
	cmd := boundedCommand(ctx, root, "codex", "app-server", "--listen", "stdio://")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("open Codex skill discovery output: %w", err)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		stdout.Close()
		return fmt.Errorf("open Codex skill discovery input: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start Codex skill discovery: %w", err)
	}
	defer func() {
		stdin.Close()
		cancel()
		_ = cmd.Wait()
	}()
	encoder := json.NewEncoder(stdin)
	if err := encoder.Encode(map[string]any{"id": 1, "method": "initialize", "params": map[string]any{
		"clientInfo": map[string]string{"name": "wranglr", "version": pluginVersion},
	}}); err != nil {
		return fmt.Errorf("initialize Codex skill discovery: %w", err)
	}
	var skills []nativeSkill
	reader := bufio.NewScanner(stdout)
	reader.Buffer(make([]byte, 4096), 8<<20)
	for reader.Scan() {
		var response struct {
			ID     int
			Error  *struct{ Message string }
			Result struct {
				Data []struct {
					Cwd    string
					Skills []nativeSkill
				}
			}
		}
		if err := json.Unmarshal(reader.Bytes(), &response); err != nil {
			return fmt.Errorf("read Codex skill discovery: %w", err)
		}
		if response.Error != nil && (response.ID == 1 || response.ID == 2) {
			return fmt.Errorf("Codex skill discovery: %s", response.Error.Message)
		}
		if response.ID == 1 {
			if err := encoder.Encode(map[string]string{"method": "initialized"}); err != nil {
				return fmt.Errorf("acknowledge Codex skill discovery initialization: %w", err)
			}
			if err := encoder.Encode(map[string]any{"id": 2, "method": "skills/list", "params": map[string]any{
				"cwds": []string{root}, "forceReload": true,
			}}); err != nil {
				return fmt.Errorf("request Codex skills list: %w", err)
			}
		}
		if response.ID == 2 {
			if response.Result.Data == nil {
				return errors.New("Codex skill discovery returned no skills/list data")
			}
			foundProject := false
			for _, entry := range response.Result.Data {
				if entry.Cwd == root && entry.Skills != nil {
					foundProject = true
					skills = append(skills, entry.Skills...)
				}
			}
			if !foundProject {
				return errors.New("Codex skill discovery did not return a skills list for the requested project")
			}
			for _, name := range required {
				if err := requireSkill(skills, name); err != nil {
					return requiredSkillError{err}
				}
			}
			return nil
		}
	}
	return fmt.Errorf("Codex did not return its local skills list: %w", errors.Join(io.ErrUnexpectedEOF, reader.Err(), ctx.Err()))
}

// Only locally constructed skill guidance is safe for the public checklist.
type requiredSkillError struct{ error }

func requireSkill(skills []nativeSkill, name string) error {
	for _, skill := range skills {
		if skill.Name != name || skill.Plugin != pluginID {
			continue
		}
		if !skill.Enabled {
			return fmt.Errorf("enable Codex skill $%s from %s version %s (see the Wranglr README for install and enable steps)", name, pluginID, pluginVersion)
		}
		// Codex 0.172 publishes the installed skill path under
		// cache/<marketplace>/<plugin>/<version>/skills/<skill>/SKILL.md.
		versionDir := filepath.Dir(filepath.Dir(filepath.Dir(skill.Path)))
		if filepath.Base(versionDir) != pluginVersion {
			return fmt.Errorf("install version %s of %s for $%s (see the Wranglr README)", pluginVersion, pluginID, name)
		}
		return nil
	}
	return fmt.Errorf("install or enable %s version %s to make $%s available (see the Wranglr README)", pluginID, pluginVersion, name)
}

func (c cli) interactive(root string, args ...string) error {
	if _, err := hostScratch(); err != nil {
		return err
	}
	if os.Getenv("WRANGLR_CODEX_AUTO_REVIEW") != "0" {
		offset := 0
		if args[0] == "fork" {
			offset = 1
		}
		args = slices.Insert(args, offset, "-c", `approvals_reviewer="auto_review"`)
	}
	cmd := exec.Command("codex", args...)
	cmd.Dir = root
	cmd.Stdin, cmd.Stdout, cmd.Stderr = c.in, c.out, c.err
	if c.pluginHome.anchor != nil {
		if err := c.pluginHome.bind(cmd); err != nil {
			return c.pluginHome.recovery(pluginStep("Lead handoff", err))
		}
	}
	if err := cmd.Run(); err != nil {
		if c.pluginHome.anchor != nil {
			return c.pluginHome.recovery(pluginStep("Lead handoff", fmt.Errorf("Codex session ended: %w", err)))
		}
		return fmt.Errorf("Codex session ended: %w", err)
	}
	return nil
}

func nativeRPC(encoder *json.Encoder, out io.Reader) func(int, string, any, any) error {
	reader := bufio.NewScanner(out)
	reader.Buffer(make([]byte, 4096), 8<<20)
	return func(id int, method string, params any, target any) error {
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
			if err := uniqueJSONKeys(json.NewDecoder(bytes.NewReader(reader.Bytes()))); err != nil {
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
}
