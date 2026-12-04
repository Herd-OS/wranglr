package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

func TestComposeDiscoveryChecksStagedLaunchInputs(t *testing.T) {
	for _, test := range []struct {
		name  string
		alter func(*testing.T, composeDiscovery)
		want  string
	}{
		{"clean", func(*testing.T, composeDiscovery) {}, ""},
		{"project role", func(t *testing.T, p composeDiscovery) {
			if err := p.proveConflictRefusal(t.Context()); err != nil {
				t.Fatal(err)
			}
		}, "conflicting Codex role source"},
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

func TestComposeDiscoveryVerifiesNativeReplies(t *testing.T) {
	for _, test := range []struct {
		name, want string
		change     func(*composeNativeConfig, *[]nativeSkill)
	}{
		{"pinned", "", func(*composeNativeConfig, *[]nativeSkill) {}},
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
				"enabled": null,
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

func TestComposeDiscoveryRejectsUnpinnedExecutable(t *testing.T) {
	executable := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(executable, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	err := (cli{out: &output}).composeDiscovery(executable)
	if err == nil || !strings.Contains(err.Error(), "runtime identity mismatch") || output.Len() != 0 {
		t.Fatalf("unpinned executable produced %q, error %v", output.String(), err)
	}
}

func TestComposeDiscoveryConflictPrecedesProcessStart(t *testing.T) {
	p := testComposeDiscovery(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := p.proveConflictRefusal(ctx); err != nil {
		t.Fatal(err)
	}
	if err := p.discover(ctx); !errors.Is(err, errComposeRoleConflict) {
		t.Fatalf("expected local conflict before process start, got %v", err)
	}
}
