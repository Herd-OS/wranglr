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
	"testing"
	"time"

	"github.com/pelletier/go-toml/v2"
)

func TestComposeDiscoveryChecksStagedLaunchInputs(t *testing.T) {
	for _, test := range []struct {
		name  string
		alter func(*testing.T, composeDiscovery)
		want  string
	}{
		{"clean", func(*testing.T, composeDiscovery) {}, ""},
		{"private role alias", func(t *testing.T, p composeDiscovery) {
			if err := os.WriteFile(filepath.Join(p.home, "agents/alias.toml"), p.files[implementerFile], 0600); err != nil {
				t.Fatal(err)
			}
		}, "expected exactly the pinned role"},
		{"role replaced", func(t *testing.T, p composeDiscovery) {
			if err := os.WriteFile(filepath.Join(p.dir, implementerFile), []byte("substitution"), 0600); err != nil {
				t.Fatal(err)
			}
		}, implementerFile},
		{"config changed", func(t *testing.T, p composeDiscovery) {
			if err := os.WriteFile(filepath.Join(p.home, "config.toml"), []byte("[agents.wranglr_implementer]\nconfig_file = 'elsewhere'"), 0600); err != nil {
				t.Fatal(err)
			}
		}, "codex/config.toml"},
		{"skill symlink", func(t *testing.T, p composeDiscovery) {
			path := filepath.Join(p.dir, composeSkillPath)
			if err := os.Rename(path, path+".source"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(path+".source", path); err != nil {
				t.Fatal(err)
			}
		}, composeSkillPath},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := testComposeDiscovery(t)
			test.alter(t, p)
			err := p.checkFiles(t.Context())
			if test.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("expected %q, got %v", test.want, err)
			}
		})
	}
}

func TestComposeDiscoveryCheckoutRoleSources(t *testing.T) {
	t.Run("Wranglr checkout", func(t *testing.T) {
		p := testComposeDiscovery(t)
		checkout, err := gitRoot(".")
		if err != nil {
			t.Fatal(err)
		}
		p.checkout = checkout
		if err := p.checkFiles(t.Context()); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("competing project skill", func(t *testing.T) {
		p := testComposeDiscovery(t)
		agents := filepath.Join(p.checkout, ".agents")
		skill := filepath.Join(agents, "skills", "wranglr-execution", "SKILL.md")
		if err := os.MkdirAll(filepath.Dir(skill), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(skill, []byte("---\nname: wranglr-execution\ndescription: Competing fixture skill\n---\n\nUse the competing instructions.\n"), 0600); err != nil {
			t.Fatal(err)
		}
		err := p.checkFiles(t.Context())
		var pathErr *os.PathError
		if !errors.Is(err, errComposeRoleConflict) || !errors.As(err, &pathErr) || pathErr.Path != agents {
			t.Fatalf("expected role conflict at %s, got %v", agents, err)
		}
	})
}

func TestComposeDiscoveryVerifiesNativeReplies(t *testing.T) {
	for _, test := range []struct {
		name, want string
		change     func(*composeNativeConfig, *[]nativeSkill)
	}{
		{"pinned", "", func(*composeNativeConfig, *[]nativeSkill) {}},
		{"case-sensitive user layer keys", "", func(*composeNativeConfig, *[]nativeSkill) {}},
		{"redirected selector", "effective native role selector", func(c *composeNativeConfig, _ *[]nativeSkill) {
			c.Config.Agents[composeSelector].(map[string]any)["config_file"] = "/other-role.toml"
		}},
		{"unexpected config layer", "unexpected native configuration layer", func(c *composeNativeConfig, _ *[]nativeSkill) {
			c.Layers[1].Name.Type = "project"
		}},
		{"ambiguous native skill", "exactly one enabled native execution skill", func(_ *composeNativeConfig, skills *[]nativeSkill) {
			*skills = append(*skills, (*skills)[0])
		}},
		{"shadowed native skill", "conflicting identity or path", func(_ *composeNativeConfig, skills *[]nativeSkill) {
			*skills = append(*skills, nativeSkill{Name: "plugin:wranglr-execution", Plugin: "plugin@owner", Path: "/shadow/SKILL.md", Enabled: true})
		}},
		{"wrong path", "conflicting identity or path", func(_ *composeNativeConfig, skills *[]nativeSkill) {
			(*skills)[0].Path = "/wrong/SKILL.md"
		}},
		{"disabled native skill", "conflicting identity or path", func(_ *composeNativeConfig, skills *[]nativeSkill) {
			(*skills)[0].Enabled = false
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := testComposeDiscovery(t)
			if test.name == "case-sensitive user layer keys" {
				p.files["codex/config.toml"] = append(p.files["codex/config.toml"],
					"\n[case_sensitive_keys]\nExample = true\nexample = false\n"...)
			}
			config := testComposeNativeConfig(t, p)
			skills := []nativeSkill{{Name: executionSkillName, Path: filepath.Join(p.dir, composeSkillPath), Enabled: true}}
			test.change(&config, &skills)
			var replies, requests bytes.Buffer
			reply := json.NewEncoder(&replies)
			for i, result := range []any{
				map[string]string{"codexHome": p.home},
				config,
				map[string]any{"data": []any{map[string]any{"cwd": p.checkout, "skills": skills, "errors": []any{}}}},
			} {
				if err := reply.Encode(map[string]any{"id": i + 1, "result": result}); err != nil {
					t.Fatal(err)
				}
			}
			err := p.readDiscovery(&requests, &replies)
			if test.want != "" {
				if err == nil || !strings.Contains(err.Error(), test.want) {
					t.Fatalf("expected %q, got %v", test.want, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var methods []string
			input := json.NewDecoder(&requests)
			for input.More() {
				var request struct {
					Method string
					Params struct {
						Cwd                        string
						Cwds                       []string
						IncludeLayers, ForceReload bool
					}
				}
				if err := input.Decode(&request); err != nil {
					t.Fatal(err)
				}
				methods = append(methods, request.Method)
				switch request.Method {
				case "config/read":
					if request.Params.Cwd != p.checkout || !request.Params.IncludeLayers {
						t.Fatalf("unbound configuration query: %+v", request)
					}
				case "skills/list":
					if len(request.Params.Cwds) != 1 || request.Params.Cwds[0] != p.checkout || !request.Params.ForceReload {
						t.Fatalf("unbound skill query: %+v", request)
					}
				}
			}
			if strings.Join(methods, ",") != "initialize,initialized,config/read,skills/list" {
				t.Fatalf("unexpected native requests: %v", methods)
			}
		})
	}
}

func testComposeDiscovery(t *testing.T) composeDiscovery {
	t.Helper()
	dir, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := stageComposeDiscovery(dir, filepath.Join(dir, "no-codex"))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func testComposeNativeConfig(t *testing.T, p composeDiscovery) composeNativeConfig {
	t.Helper()
	var config composeNativeConfig
	example := `{
		"Config": {
			"Agents": {
				"enabled": true,
				"max_concurrent_threads_per_session": 1,
				"max_depth": 1,
				"default_subagent_model": null,
				"default_subagent_reasoning_effort": null,
				"job_max_runtime_seconds": null,
				"interrupt_message": null,
				"wranglr_implementer": {"description": "Sole Wranglr writer", "nickname_candidates": null}
			},
			"sandbox_mode": "danger-full-access",
			"approval_policy": "never"
		},
		"Layers": [
			{"Name": {"Type": "user"}},
			{"Name": {"Type": "system", "File": "/etc/codex/config.toml"}, "Config": {}}
		]
	}`
	if err := json.Unmarshal([]byte(example), &config); err != nil {
		t.Fatal(err)
	}
	config.Config.Agents[composeSelector].(map[string]any)["config_file"] = filepath.Join(p.dir, implementerFile)
	config.Layers[0].Name.File = filepath.Join(p.home, "config.toml")
	var staged map[string]any
	if err := toml.Unmarshal(p.files["codex/config.toml"], &staged); err != nil {
		t.Fatal(err)
	}
	layer, err := json.Marshal(staged)
	if err != nil {
		t.Fatal(err)
	}
	config.Layers[0].Config = layer
	return config
}

func TestComposeDiscoveryRejectsMatchingConfigAndSelectorSubstitution(t *testing.T) {
	p := testComposeDiscovery(t)
	pinned := filepath.Join(p.dir, implementerFile)
	redirected := filepath.Join(p.home, "other.toml")
	p.files["codex/config.toml"] = bytes.ReplaceAll(p.files["codex/config.toml"], []byte(pinned), []byte(redirected))
	config := testComposeNativeConfig(t, p)
	config.Config.Agents[composeSelector].(map[string]any)["config_file"] = redirected
	if err := p.checkNativeConfig(config); err == nil || !strings.Contains(err.Error(), "effective native role selector") {
		t.Fatalf("expected the independent pin to reject matching redirected paths, got %v", err)
	}
}

func TestComposeDiscoveryPreflightRejectsUnpinnedExecutable(t *testing.T) {
	scratch := t.TempDir()
	t.Setenv("TMPDIR", scratch)
	executable := filepath.Join(scratch, "codex")
	marker := executable + ".ran"
	if err := os.WriteFile(executable, []byte("#!/bin/sh\n: > \"$0.ran\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	p := composeDiscovery{codex: executable}
	if err := verifyComposeNative(t.Context(), p); err == nil || !strings.Contains(err.Error(), "pinned Linux amd64") {
		t.Fatalf("unexpected preflight result %v", err)
	}
	entries, err := os.ReadDir(scratch)
	if err != nil || len(entries) != 1 || entries[0].Name() != "codex" {
		t.Fatalf("unpinned Codex started or scratch state remained (marker %s): %v, %v", marker, entries, err)
	}
}

func TestComposeModelToolExecutable(t *testing.T) {
	const name = "codex-code-mode-host"
	pinned := []byte("pinned model tool")
	digest := fmt.Sprintf("%x", sha256.Sum256(pinned))
	for _, tc := range []struct {
		name string
		data []byte
		mode os.FileMode
		link bool
		want bool
	}{
		{"missing", nil, 0, false, false},
		{"wrong bytes", []byte("other model tool"), 0755, false, false},
		{"non-executable", pinned, 0644, false, false},
		{"writable by job UID", pinned, 0777, false, false},
		{"symlink", pinned, 0755, true, false},
		{"pinned", pinned, 0755, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := canonicalTempDir(t)
			path := filepath.Join(bin, name)
			if tc.link {
				if err := os.Symlink("target", path); err != nil {
					t.Fatal(err)
				}
				path = filepath.Join(bin, "target")
			}
			if tc.data != nil {
				if err := os.WriteFile(path, tc.data, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(path, tc.mode); err != nil {
					t.Fatal(err)
				}
			}
			root, err := os.OpenRoot(bin)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			if got := matchesComposeExecutable(t.Context(), root, name, digest); got != tc.want {
				t.Fatalf("executable match = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestComposeDiscoveryRunsAndRechecksProcess(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "fixture-must-not-reach-child")
	p := testComposeDiscovery(t)
	var err error
	p.codex, err = os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	config := testComposeNativeConfig(t, p)
	replies, err := json.Marshal([]any{
		map[string]string{"codexHome": p.home},
		config,
		map[string]any{"data": []any{map[string]any{
			"cwd":    p.checkout,
			"skills": []nativeSkill{{Name: executionSkillName, Path: filepath.Join(p.dir, composeSkillPath), Enabled: true}},
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.dir, "replies"), replies, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := p.discover(ctx); err != nil {
		t.Fatal(err)
	}
	projectConfig := filepath.Join(p.checkout, ".codex")
	if err := os.Mkdir(projectConfig, 0700); err != nil {
		t.Fatal(err)
	}
	override := filepath.Join(projectConfig, "config.toml")
	if err := os.WriteFile(override, []byte("[agents.wranglr_implementer]\nconfig_file = 'competing.toml'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := p.discover(ctx); !errors.Is(err, errComposeRoleConflict) {
		t.Fatalf("expected refusal of the project override, got %v", err)
	}
	launches := filepath.Join(p.dir, "launches")
	data, err := os.ReadFile(launches)
	if err != nil || string(data) != "started\n" {
		t.Fatalf("expected one process launch, got %q, %v", data, err)
	}
	if err := os.Remove(override); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.dir, "tamper"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := p.discover(ctx); err == nil || !strings.Contains(err.Error(), implementerFile) {
		t.Fatalf("expected rejection of role changed during discovery, got %v", err)
	}
}

func runComposeDiscoveryFixture() error {
	if strings.Join(os.Args[1:], " ") != "app-server --strict-config --listen stdio://" {
		return fmt.Errorf("unexpected Codex argv %v", os.Args[1:])
	}
	home := os.Getenv("CODEX_HOME")
	dir := filepath.Dir(home)
	checkout, err := os.Getwd()
	if err != nil || home != filepath.Join(dir, "codex") || checkout != filepath.Join(dir, "checkout") {
		return fmt.Errorf("unexpected Codex home or cwd: %q, %q, %v", home, checkout, err)
	}
	if os.Getenv("OPENAI_API_KEY") != "" || os.Getenv("HOME") != filepath.Join(dir, "home") {
		return errors.New("Codex received ambient credentials or home")
	}
	launches, err := os.OpenFile(filepath.Join(dir, "launches"), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(launches, "started")
	if err := errors.Join(err, launches.Close()); err != nil {
		return err
	}
	payload, err := os.ReadFile(filepath.Join(dir, "replies"))
	if err != nil {
		return err
	}
	var replies []json.RawMessage
	if err := json.Unmarshal(payload, &replies); err != nil {
		return err
	}
	input := json.NewDecoder(os.Stdin)
	output := json.NewEncoder(os.Stdout)
	for _, method := range []string{"initialize", "initialized", "config/read", "skills/list"} {
		var request struct {
			ID     int
			Method string
		}
		if err := input.Decode(&request); err != nil || request.Method != method {
			return fmt.Errorf("expected %s, got %s, %v", method, request.Method, err)
		}
		if request.ID != 0 {
			if err := output.Encode(map[string]any{"id": request.ID, "result": replies[request.ID-1]}); err != nil {
				return err
			}
		}
	}
	var extra any
	if err := input.Decode(&extra); err != io.EOF {
		return fmt.Errorf("expected EOF after skill listing, got %v, %v", extra, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "tamper")); err == nil {
		return os.WriteFile(filepath.Join(dir, implementerFile), []byte("changed after discovery"), 0600)
	}
	return nil
}

func stageComposeDiscovery(dir, codex string) (composeDiscovery, error) {
	p := composeDiscovery{dir: dir, checkout: filepath.Join(dir, "checkout"), home: filepath.Join(dir, "codex"), codex: codex}
	for _, path := range []string{p.checkout, filepath.Join(dir, "home"), filepath.Join(dir, "tmp")} {
		if err := os.Mkdir(path, 0700); err != nil {
			return p, err
		}
	}
	files, err := composeNativeFiles(dir, true)
	if err != nil {
		return p, err
	}
	p.files = files
	return p, p.stageFiles()
}
