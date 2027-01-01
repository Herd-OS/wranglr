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

// Only local guidance with validated identifiers may appear in setup and
// Doctor. Native failures can contain arbitrary text, including instructions.
type skillGuidance string

func (g skillGuidance) Error() string { return string(g) }

func skillStage(stage skillGuidance, err error) error {
	return fmt.Errorf("%w: %w", stage, err)
}

func (p pluginClient) skillProblem(err error) error {
	if errors.Is(err, errPluginHomeChanged) || p.checkHome() != nil {
		return errors.New(homeProblem)
	}
	if guidance, ok := errors.AsType[skillGuidance](err); ok {
		return guidance
	}
	if failure, ok := errors.AsType[*pluginFailure](err); ok {
		switch failure.step {
		case "Codex app-server discovery":
			return errors.New("Codex skill discovery failed. Check the local Codex configuration and Wranglr plugin.")
		case "codex plugin marketplace list", "codex plugin list":
			return errors.New("Cannot read Codex marketplace or plugin listings. Inspect the selected home and effective configuration.")
		}
	}
	return errors.New("Cannot verify the Wranglr installation. Inspect the selected Codex home, marketplace source and effective configuration.")
}

func (p *pluginClient) requireInstalled(required ...string) error {
	current, err := p.inspect("", !slices.Contains(required, setupSkill), required...)
	if err == nil && !current {
		err = skillGuidance(fmt.Sprintf("install or enable %s to make $%s available", pluginID, required[0]))
	}
	if err != nil {
		if slices.Contains(required, setupSkill) {
			return p.skillProblem(err)
		}
		return p.recovery(pluginStep("inspect Wranglr plugin", err))
	}
	return nil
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
	setup := slices.Contains(c.pluginHome.required, setupSkill)
	handoffFailure := func(step string, err error) error {
		if setup {
			return c.pluginHome.skillProblem(skillStage("Cannot verify Wranglr plugin handoff", err))
		}
		return c.pluginHome.recovery(pluginStep(step, err))
	}
	cmd := exec.Command("codex", args...)
	cmd.Dir = root
	cmd.Stdin, cmd.Stdout, cmd.Stderr = c.in, c.out, c.err
	if c.pluginHome.anchor != nil {
		if err := c.pluginHome.bind(cmd); err != nil {
			return handoffFailure("Lead handoff", err)
		}
		if err := c.pluginHome.files.verify(); err != nil {
			return handoffFailure("plugin handoff", err)
		}
		// A setup login or project readiness check can outlive discovery.
		// Require fresh native evidence and recheck the original files as well.
		previous := c.pluginHome.files
		if err := c.pluginHome.requireInstalled(c.pluginHome.required...); err != nil {
			return err
		}
		if err := previous.verify(); err != nil {
			return handoffFailure("plugin handoff", err)
		}
		if err := c.pluginHome.checkHome(); err != nil {
			return handoffFailure("plugin handoff", err)
		}
	}
	if err := cmd.Run(); err != nil {
		if setup {
			return errors.New("The Codex setup session did not finish successfully.")
		}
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
