package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

const fixtureID = "11111111-2222-3333-4444-555555555555"
const autoReviewOverride = `approvals_reviewer="auto_review"`

func TestMain(m *testing.M) {
	preDraftAuthOwner = func(path string, stat syscall.Stat_t) uint32 {
		if owner := fixtureSetupAuthOwner(); owner != nil {
			return owner(path, stat)
		}
		return stat.Uid
	}
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "exec":
			if os.Getenv("WRANGLR_COMPOSE_NATIVE_FIXTURE") != "" {
				os.Exit(runManagedNativeFixture())
			}
		case composeRunner:
			if _, err := os.Stat("fixture-legacy-mount"); err == nil && len(os.Args) == 3 && os.Args[2] == "prepare" {
				legacyComposeMountFixture()
				os.Exit(0)
			}
			if data, err := os.ReadFile("fixture-scratch-failure"); err == nil {
				fault, dir, _ := strings.Cut(string(data), "\n")
				if dir == "" || dir != os.Getenv("TMPDIR") {
					panic("unexpected scratch selection")
				}
				switch fault {
				case "replace":
					fixtureOK(os.Rename(dir, dir+".held"))
					fixtureOK(os.WriteFile(dir, []byte("unrelated"), 0600))
				case "ancestor":
					parent := filepath.Dir(dir)
					fixtureOK(os.Rename(parent, parent+".held"))
					fixtureOK(os.Symlink(parent+".missing", parent))
				case "permissions":
					fixtureOK(os.Chmod(dir, 0755))
				default:
					panic("unexpected scratch fault")
				}
				fmt.Fprintln(os.Stderr, "private fixture")
			}
			if _, err := os.Stat(doctorComposeHelperSentinel); err == nil {
				if err := os.WriteFile(doctorComposeHelperSentinel, []byte("called"), 0600); err != nil {
					fmt.Fprintln(os.Stderr, err)
					os.Exit(1)
				}
			}
			c := cli{in: os.Stdin, out: os.Stdout, err: os.Stderr}
			args := os.Args[1:]
			if len(args) == 2 && args[1] == "turn" {
				request, done := fixtureValidationRepairAdmission(c.in)
				c.in = request
				authOwner, err := stagedComposeFixtureAuthOwner()
				if err != nil {
					fmt.Fprintln(os.Stderr, err)
					os.Exit(1)
				}
				recipe := composeRecipe{cli: c, authOwner: authOwner}
				code := c.composeRecipeStatus(recipe.managedCompose(args[1]))
				done()
				os.Exit(code)
			}
			os.Exit(c.run(args))
		case "fixture-compose-docker":
			if err := runManagedDockerFixture(os.Args[2:]); err != nil {
				var failure composeOfflineFailure
				if errors.As(err, &failure) {
					os.Exit(int(failure))
				}
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			os.Exit(0)
		case "app-server":
			if err := runComposeDiscoveryFixture(); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			os.Exit(0)
		case "fixture-codex":
			os.Exit(fakeCodex(os.Args[2:]))
		case "fixture-recipe":
			os.Exit(fakeRecipe(os.Args[2:], os.Stdin))
		case "fixture-job":
			os.Exit(fakeJobRecipe(os.Args[2:]))
		case "fixture-job-actor":
			os.Exit(fakeCheckpointActor(os.Args[2:]))
		case "fixture-cli":
			if path := os.Getenv("WRANGLR_TEST_ROUND_REMOTE"); path != "" {
				roundDispatchRemote = readFixtureRoundRemote(path)
			}
			os.Exit((cli{in: os.Stdin, out: os.Stdout, err: os.Stderr, setupAuthOwner: fixtureSetupAuthOwner()}).run(os.Args[2:]))
		}
	}
	os.Exit(m.Run())
}

func fakeCodex(args []string) int {
	path := os.Getenv("WRANGLR_TEST_LOG")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		panic(err)
	}
	defer file.Close()
	log := json.NewEncoder(file)
	log.Encode(args)
	if len(args) >= 3 && slices.Equal(args[:3], []string{"-c", autoReviewOverride, "--cd"}) {
		args = args[2:]
	}
	checkSetupLoginInvocation(filepath.Dir(path), args)
	if args[0] == "login" {
		return fakeSetupLogin(filepath.Dir(path), args)
	}
	switch args[0] {
	case "plugin":
		return fixturePluginCommand(args[1:])
	case "--version":
		if !slices.Equal(args, []string{"--version"}) {
			panic("unexpected native version arguments")
		}
		if os.Getenv("WRANGLR_OLD_CODEX") != "" {
			fmt.Println("codex-cli 0.171.9")
		} else {
			fmt.Println("codex-cli 0.172.0")
		}
	case "app-server":
		if !slices.Equal(args, []string{"app-server", "--listen", "stdio://"}) {
			panic("unexpected native skill discovery arguments")
		}
		decoder := json.NewDecoder(os.Stdin)
		for {
			var request struct {
				ID     int
				Method string
				Params struct {
					Cwds        []string
					ForceReload bool
				}
			}
			if err := decoder.Decode(&request); err == io.EOF {
				break
			} else if err != nil {
				panic(err)
			}
			log.Encode([]string{"rpc:" + request.Method})
			switch request.Method {
			case "initialize":
				home := os.Getenv("CODEX_HOME")
				if os.Getenv("WRANGLR_FIRST_INSTALL") == "wrong-home" {
					home += "/wrong"
				}
				fmt.Printf(`{"id":1,"result":{"codexHome":%q}}`+"\n", home)
			case "config/read":
				fixturePluginConfig()
			case "initialized":
			case "skills/list":
				root, _ := os.Getwd()
				if !slices.Equal(request.Params.Cwds, []string{root}) || !request.Params.ForceReload {
					panic("skills/list must reload for the canonical root")
				}
				skills := []map[string]any{}
				status := os.Getenv("WRANGLR_SKILL")
				switch status {
				case "unknown":
					return 1
				case "unsafe-reply":
					// A duplicate key puts native text in the JSON decoder error.
					fmt.Printf(`{"id":%d,"result":{"PRIVATE_NATIVE":1,"PRIVATE_NATIVE":2}}`+"\n", request.ID)
					continue
				case "wrong-project":
					root = filepath.Dir(root)
				case "malformed":
					fmt.Printf(`{"id":%d,"result":{}}`+"\n", request.ID)
					continue
				}
				version := fixtureInstalledVersion()
				if status == "old" {
					version = "0.0.0-m1.2"
				}
				base := filepath.Join(root, "installed")
				if request.ID == 3 {
					base = filepath.Join(os.Getenv("CODEX_HOME"), "plugins/cache/wranglr-local/wranglr")
					if market, installed := fixturePluginState(); !installed || os.Getenv("WRANGLR_FIRST_INSTALL") == "discovery-fail" {
						status = "missing"
					} else if status != "other-marketplace" && status != "old" {
						fixtureInstalledFiles(os.Getenv("CODEX_HOME"), market, version)
					}
				}
				for _, name := range []string{"wranglr-lead", "wranglr-setup"} {
					if status == "missing" || status == "missing-"+name {
						continue
					}
					plugin := "wranglr@wranglr-local"
					if status == "other-marketplace" {
						plugin = "wranglr@different-marketplace"
					}
					skills = append(skills, map[string]any{"name": "wranglr:" + name, "pluginId": plugin, "enabled": status != "disabled",
						"path": filepath.Join(base, version, "skills", name, "SKILL.md")})
				}
				switch status {
				case "unrelated":
					for _, name := range []string{"wranglr-helper", "other:wranglr-lead-extra"} {
						skills = append(skills, map[string]any{"name": name, "pluginId": "other@tools", "enabled": true, "path": filepath.Join(root, name, "SKILL.md")})
					}
				case "shadow", "setup-shadow":
					name := "other:wranglr-lead"
					if status == "setup-shadow" {
						name = "wranglr-setup"
					}
					skills = append(skills, map[string]any{"name": name, "pluginId": "other@tools", "enabled": true, "path": filepath.Join(root, "shadow", "SKILL.md")})
				case "disabled-roles":
					for _, name := range []string{"wranglr-execution", "wranglr-review"} {
						path := filepath.Join(base, version, "skills", name, "SKILL.md")
						fixtureOK(os.MkdirAll(filepath.Dir(path), 0700))
						fixtureOK(os.WriteFile(path, []byte(name), 0600))
						skills = append(skills, map[string]any{"name": "wranglr:" + name, "pluginId": pluginID, "enabled": false, "path": path})
					}
				case "disabled-lead":
					skills[0]["enabled"] = false
				case "disabled-setup", "duplicate-setup", "wrong-setup":
					skills[1]["enabled"] = false
					if status == "duplicate-setup" {
						skills = append(skills, skills[1])
					}
					if status == "wrong-setup" {
						skills[1]["path"] = skills[0]["path"]
					}
				case "duplicate":
					skills = append(skills, skills[0])
				case "mixed":
					market, _ := fixturePluginState()
					fixtureInstalledFiles(os.Getenv("CODEX_HOME"), market, "1.3.8")
					skills[1]["path"] = filepath.Join(base, "1.3.8", "skills", "wranglr-setup", "SKILL.md")
				}
				if status == "escape" {
					skills[0]["path"] = base + "/../" + filepath.Base(base) + "/" + version + "/skills/wranglr-lead/SKILL.md"
				}
				if request.ID == 3 {
					fixtureLatePluginChange(&skills)
				}
				fmt.Printf(`{"id":%d,"result":{"data":[{"cwd":%q,"skills":`, request.ID, root)
				data, _ := json.Marshal(skills)
				fmt.Printf("%s}]}}\n", data)
			default:
				panic("not a model-free skill check: " + request.Method)
			}
		}
	case "--cd":
		if os.Getenv("WRANGLR_FIRST_INSTALL") == "success" && os.Getenv("CODEX_HOME") != filepath.Join(filepath.Dir(path), "host-codex") {
			panic("Lead launched with wrong CODEX_HOME")
		}
		checkFixtureLaunchDir(args[1])
		if len(args) == 4 && strings.HasPrefix(args[3], "$wranglr:wranglr-setup\n") {
			if scenario := os.Getenv("WRANGLR_MANAGED_SETUP_TRANSCRIPT"); scenario != "" {
				return fakeManagedSetupConversation(args[3], scenario)
			}
		}
		if len(args) == 4 && strings.HasPrefix(args[3], "$wranglr:wranglr-setup\n") && os.Getenv("WRANGLR_SELECTION") != "" {
			_, context, _ := strings.Cut(args[3], "Private setup attempt: ")
			var attempt string
			if _, err := fmt.Sscanf(context, "%q", &attempt); err != nil {
				panic(err)
			}
			status := (cli{in: os.Stdin, out: os.Stdout, err: os.Stderr, setupAuthOwner: fixtureSetupAuthOwner()}).run([]string{"setup-proof", attempt, os.Getenv("WRANGLR_SELECTION"), "--owner-confirmed"})
			if status == 0 && os.Getenv("WRANGLR_EXPECT_PENDING_VERIFICATION") != "" {
				if _, err := os.Lstat(filepath.Join(filepath.Dir(attempt), "verified.json")); !errors.Is(err, os.ErrNotExist) {
					panic("managed proof wrote verification before the setup session exited")
				}
			}
			if status == 0 && os.Getenv("WRANGLR_CHANGE_AFTER_PROOF") != "" {
				os.WriteFile(os.Getenv("WRANGLR_CHANGE_AFTER_PROOF"), []byte("changed after proof"), 0600)
			}
			if status == 0 && os.Getenv("WRANGLR_REMOVE_EVIDENCE") != "" {
				matches, err := filepath.Glob(filepath.Join(attempt, "evidence", os.Getenv("WRANGLR_REMOVE_EVIDENCE")))
				if err != nil || len(matches) != 1 {
					panic("failed to locate proof artifact for removal")
				}
				fixtureOK(os.RemoveAll(matches[0]))
			}
			if status == 0 && os.Getenv("WRANGLR_BLOCK_SAVE") == "yes" {
				fixtureOK(os.Mkdir(filepath.Join(filepath.Dir(attempt), "verified.json"), 0700))
			}
			if status == 0 && os.Getenv("WRANGLR_BAD_HANDOFF") != "" {
				var handoff setupHandoff
				if err := readJSON(attempt, "handoff.json", &handoff); err != nil {
					panic(err)
				}
				handoff.Attempt.ID = "setup-some-other-attempt"
				if err := saveJSON(attempt, "handoff.json", handoff); err != nil {
					panic(err)
				}
			}
			if os.Getenv("WRANGLR_EXIT_TUI_SUCCESS") != "" {
				return 0
			}
			return status
		}
	case "fork":
		forkArgs := args[1:]
		if len(forkArgs) >= 2 && slices.Equal(forkArgs[:2], []string{"-c", autoReviewOverride}) {
			forkArgs = forkArgs[2:]
		}
		checkFixtureLaunchDir(forkArgs[1])
	default:
		panic("unexpected Codex args")
	}
	return 0
}

func checkFixtureLaunchDir(root string) {
	dir, err := os.Getwd()
	fixtureOK(err)
	if dir != root {
		panic(fmt.Sprintf("native launch cwd = %q, want %q", dir, root))
	}
}

func fakeRecipe(args []string, input io.Reader) int {
	if len(args) != 3 || args[2] != "literal ; $(not-executed) and spaces" {
		panic("recipe did not receive literal arguments")
	}
	base, mode := args[0], args[1]
	behavior, _ := os.ReadFile("environment")
	var in recipeRequest
	if err := json.NewDecoder(input).Decode(&in); err != nil || in.Version != 1 {
		panic("missing request")
	}
	log, err := os.OpenFile(filepath.Join(base, "recipe.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		panic(err)
	}
	dir, _ := os.Getwd()
	name := mode
	if mode == "turn" {
		name = in.Mode
	}
	json.NewEncoder(log).Encode([]string{name, dir})
	log.Close()
	save := func(name string, value any) {
		if err := saveJSON(in.ArtifactDir, name, value); err != nil {
			panic(err)
		}
	}
	remotePath := filepath.Join(in.EvidenceDir, "fixture-remote-path")
	remote, _ := os.ReadFile(remotePath)
	fixtureGit := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
		output, err := cmd.CombinedOutput()
		if err != nil {
			panic(fmt.Sprintf("fixture Git: %s: %v", output, err))
		}
		return strings.TrimSpace(string(output))
	}
	writeFile := func(path string, data []byte) {
		if err := os.WriteFile(path, data, 0600); err != nil {
			panic(err)
		}
	}
	transfer := func(from, to string) {
		data, err := os.ReadFile(from)
		if err != nil {
			panic(err)
		}
		writeFile(to, data)
	}
	switch mode {
	case "readiness":
		if in.ProjectRoot == "" || in.SourceCheckout != "" {
			panic("invalid readiness input")
		}
		marker := filepath.Join(filepath.Dir(in.ProjectRoot), "readiness.log")
		file, err := os.OpenFile(marker, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			panic(err)
		}
		fmt.Fprintln(file, "readiness")
		file.Close()
		if string(behavior) == "readiness-edit" && os.Remove(filepath.Join(filepath.Dir(in.ProjectRoot), "change-during-readiness")) == nil {
			writeFile("environment", []byte("changed during readiness"))
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(in.ProjectRoot), "unsafe-readiness")); err == nil {
			fmt.Fprintln(os.Stderr, "FAKE_SECRET\nforged checklist row")
			return 1
		}
		_, unavailable := os.Stat(filepath.Join(filepath.Dir(in.ProjectRoot), "unavailable"))
		if string(behavior) == "unready" || unavailable == nil {
			fmt.Println(`{"ready":false,"reason":"required service unavailable"}`)
		} else if string(behavior) == "oversized-readiness" {
			fmt.Println(`{"ready":true,"reason":"` + strings.Repeat("x", 20000) + `"}`)
		} else {
			config := fixtureValue(parseCookbookConfig(fixtureValue(os.ReadFile("wranglr.toml"))))
			if config.ImplementationReviewResolution && string(behavior) != "job:unsupported-resolution" {
				fmt.Printf(`{"ready":true,"review_resolution":{"boundary":%q,"codex_version":%q,"sandbox_policy":"read-only","approval_policy":"never","saved_original_child_supported":true}}`+"\n",
					config.Boundary, fixtureJobCodex)
			} else {
				fmt.Println(`{"ready":true}`)
			}
		}
	case "prepare":
		if in.SourceCheckout == "" || in.ProofID == "" {
			panic("invalid prepare input")
		}
		dir, err := os.MkdirTemp(filepath.Dir(in.SourceCheckout), "fixture-remote-")
		if err != nil || within(in.EvidenceDir, dir) || within(in.SourceCheckout, dir) {
			panic("fixture expects a different path for its simulated remote checkout")
		}
		writeFile(remotePath, []byte(dir))
		checkout := filepath.Join(dir, "checkout")
		fixtureGit("clone", "--quiet", "--no-hardlinks", "--no-checkout", "--", in.SourceCheckout, checkout)
		fixtureGit("-C", checkout, "checkout", "--quiet", "--detach", in.Revision)
		revision := fixtureGit("-C", checkout, "rev-parse", "HEAD")
		worktree := fixtureGit("-C", checkout, "status", "--porcelain")
		writeFile(filepath.Join(dir, "validation.log"), []byte("git status --porcelain: "+worktree+"\n"))
		if string(behavior) == "wrong-prepare-revision" {
			revision = strings.Repeat("0", len(revision))
		}
		if string(behavior) == "host-prepare-checkout" {
			checkout = in.SourceCheckout
		}
		save("prepared.json", map[string]any{"proof_id": in.ProofID, "revision": revision, "checkout": checkout,
			"independent_checkout": true, "private_codex_state": true})
		if string(behavior) == "edit-during-proof" {
			writeFile("cookbook.md", []byte("changed after prepare"))
		}
		if string(behavior) == "occupied-stop-dir" {
			if err := os.Mkdir(filepath.Join(in.EvidenceDir, "stop"), 0700); err != nil {
				panic(err)
			}
		}
		if string(behavior) == "changed-stop-input" {
			writeFile("environment", []byte("changed before cleanup"))
		}
	case "turn":
		if in.Mode == "resume" && in.SessionID != fixtureID {
			panic("resume did not use the exact start ID")
		}
		if string(behavior) == "cancel-during-turn" {
			writeFile(filepath.Join(base, "turn-in-progress"), nil)
			time.Sleep(10 * time.Second)
		}
		transfer(filepath.Join(in.ArtifactDir, "result.schema.json"), filepath.Join(string(remote), "result.schema.json"))
		fmt.Fprintln(os.Stderr, "distinct diagnostics")
		sessionID := fixtureID
		if in.Mode == "resume" && string(behavior) == "wrong-resume" {
			sessionID = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
		}
		fmt.Printf("{\"type\":\"thread.started\",\"thread_id\":%q}\n", sessionID)
		fmt.Println(`{"type":"turn.started"}`)
		fmt.Println(`{"type":"turn.completed"}`)
		switch string(behavior) {
		case "missing-result":
		case "malformed-result":
			os.WriteFile(filepath.Join(in.ArtifactDir, "result.json"), []byte("{"), 0600)
		default:
			remoteResult := filepath.Join(string(remote), in.Mode+".json")
			writeFile(remoteResult, []byte(`{"ok":true}`))
			transfer(remoteResult, filepath.Join(in.ArtifactDir, "result.json"))
		}
		if string(behavior) == "nonzero" {
			return 7
		}
	case "collect":
		checkout := filepath.Join(string(remote), "checkout")
		revision := fixtureGit("-C", checkout, "rev-parse", "HEAD")
		validationExit := 0
		if string(behavior) == "wrong-collect-revision" {
			revision = strings.Repeat("0", len(revision))
		}
		if string(behavior) == "failed-validation" {
			validationExit = 42
		}
		save("collected.json", map[string]any{"proof_id": in.ProofID, "revision": revision, "checkout": checkout,
			"validation_command": "git status --porcelain", "validation_exit": validationExit})
		for _, name := range []string{"start.json", "resume.json", "validation.log"} {
			if name == "validation.log" && string(behavior) == "missing-validation" {
				continue
			}
			transfer(filepath.Join(string(remote), name), filepath.Join(in.ArtifactDir, name))
		}
		if string(behavior) == "wrong-collect" {
			writeFile(filepath.Join(in.ArtifactDir, "start.json"), []byte(`{"ok":true,"unexpected":true}`))
		}
	case "stop":
		stopped := string(behavior) != "lost-remote" && len(remote) > 0 && os.RemoveAll(string(remote)) == nil
		save("stopped.json", map[string]any{"proof_id": in.ProofID, "quiescent": stopped, "proof_resources_removed": stopped})
	}
	return 0
}

type fixture struct {
	base, root, codexLog, tool string
	p                          project
}

func canonicalTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	return newFixtureWithOwner(t, t)
}

// A serial table can keep fixture resources on its parent while the selected
// case runs setup and reports its failures.
func newFixtureWithOwner(t, owner *testing.T) fixture {
	t.Helper()
	base, err := filepath.EvalSymlinks(owner.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "project with spaces")
	mkdir(t, root)
	owner.Chdir(root)
	for _, key := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY",
		"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_CONFIG", "GIT_CONFIG_PARAMETERS", "GIT_NAMESPACE",
		"GIT_PREFIX", "GIT_CEILING_DIRECTORIES", "GIT_DISCOVERY_ACROSS_FILESYSTEM", "GIT_TEMPLATE_DIR"} {
		if value, ok := os.LookupEnv(key); ok {
			owner.Cleanup(func() { os.Setenv(key, value) })
			os.Unsetenv(key)
		}
	}
	owner.Setenv("GIT_CONFIG_COUNT", "0")
	owner.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	owner.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	owner.Setenv("CODEX_HOME", filepath.Join(base, "fixture-codex"))
	mkdir(t, os.Getenv("CODEX_HOME"))
	owner.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "config"))
	owner.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	p, err := projectAt(root)
	if err != nil {
		t.Fatal(err)
	}
	git(t, root, "init", "-q", "--template=")
	git(t, root, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
		"commit", "-qm", "proof source", "--allow-empty")
	bin := filepath.Join(base, "bin")
	mkdir(t, bin)
	tool, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(base, "codex.log")
	write(t, filepath.Join(bin, "codex"), "#!/bin/sh\nexport WRANGLR_TEST_LOG="+shellArg(log)+"\nexec "+shellArg(tool)+" fixture-codex \"$@\"\n", 0700)
	owner.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	owner.Setenv("WRANGLR_TEST_LOG", log)
	return fixture{base, root, log, tool, p}
}

func shellArg(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }

func mkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
}

func write(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func git(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %q: %v: %s", args, err, output)
	}
	return string(output)
}

func (f fixture) writeCookbook(t *testing.T, dir, behavior, extra string) {
	t.Helper()
	mkdir(t, dir)
	write(t, filepath.Join(dir, "cookbook.md"), "test boundary", 0600)
	write(t, filepath.Join(dir, "environment"), behavior, 0600)
	config := "version = 1\nboundary = \"fixture remote\"\ninputs = [\"environment\"]\n" + extra
	for _, operation := range []string{"readiness", "prepare", "turn", "collect", "stop"} {
		config += fmt.Sprintf("%s = [\"recipe\", %q, \"literal ; $(not-executed) and spaces\"]\n", operation, operation)
	}
	write(t, filepath.Join(dir, "wranglr.toml"), config, 0600)
	write(t, filepath.Join(dir, "recipe"), "#!/bin/sh\nexec "+shellArg(f.tool)+" fixture-recipe "+shellArg(f.base)+" \"$@\"\n", 0700)
}

func invoke(input string, args ...string) (int, string) {
	var out bytes.Buffer
	status := (cli{in: strings.NewReader(input), out: &out, err: &out, setupAuthOwner: fixtureSetupAuthOwner()}).run(args)
	return status, out.String()
}

func expect(t *testing.T, status int, text string, args ...string) {
	t.Helper()
	got, out := invoke("", args...)
	if got != status || !strings.Contains(out, text) {
		t.Fatalf("wranglr %q: status %d output %q, want %d and %q", args, got, out, status, text)
	}
}

func contents(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestProjectDiscoveryAndPaths(t *testing.T) {
	f := newFixture(t)
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(f.root)))
	if f.p.personal != filepath.Join(f.base, "config", "wranglr", "projects", id) ||
		f.p.state != filepath.Join(f.base, "state", "wranglr", "verification", id) {
		t.Fatalf("configured XDG paths were ignored: %+v", f.p)
	}
	nested := filepath.Join(f.root, "nested")
	mkdir(t, nested)
	alias := filepath.Join(f.base, "alias")
	if err := os.Symlink(nested, alias); err != nil {
		t.Fatal(err)
	}
	if got, err := gitRoot(alias); got != f.root || err != nil {
		t.Fatalf("canonical alias returned %q, %v", got, err)
	}
	t.Run("ambient Git directory", func(t *testing.T) {
		t.Setenv("GIT_DIR", filepath.Join(f.base, "nonexistent-git"))
		if got, err := gitRoot(alias); got != f.root || err != nil {
			t.Fatalf("ambient GIT_DIR redirected discovery: %q, %v", got, err)
		}
	})
	other := filepath.Join(f.base, "other", filepath.Base(f.root))
	mkdir(t, filepath.Dir(other))
	clone := exec.Command("git", "clone", "-q", "--", f.root, other)
	clone.Dir = f.base
	clone.Env = append(clone.Environ(), "GIT_ALLOW_PROTOCOL=file")
	if output, err := clone.CombinedOutput(); err != nil {
		t.Fatalf("clone fixture: %v: %s", err, output)
	}
	p, err := projectAt(other)
	if err != nil || p.personal == f.p.personal || p.state == f.p.state {
		t.Fatalf("same-name clone shares binding: %+v %v", p, err)
	}
	t.Setenv("HOME", f.base)
	t.Setenv("XDG_CONFIG_HOME", "relative")
	t.Setenv("XDG_STATE_HOME", "")
	p, err = projectAt(f.root)
	if err != nil || !within(filepath.Join(f.base, ".config"), p.personal) || !within(filepath.Join(f.base, ".local/state"), p.state) {
		t.Fatalf("XDG fallbacks: %+v %v", p, err)
	}
	t.Setenv("XDG_CONFIG_HOME", f.base)
	t.Setenv("XDG_STATE_HOME", f.base)
	p, err = projectAt(f.root)
	if err != nil || p.personal == p.state {
		t.Fatalf("personal files and state overlap: %+v %v", p, err)
	}
	badState := filepath.Join(f.base, "bad-state")
	if err := os.Symlink(f.root, badState); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ name, state string }{
		{"direct state in checkout", f.root},
		{"symlinked state in checkout", badState},
	} {
		t.Run(test.name, func(t *testing.T) {
			unsetTemp(t)
			t.Setenv("XDG_STATE_HOME", test.state)
			for _, command := range []string{"setup", "doctor"} {
				expect(t, 1, "outside the consumer Git checkout", command)
				if _, err := os.Stat(filepath.Join(f.root, "wranglr")); !os.IsNotExist(err) {
					t.Fatalf("%s wrote state into the checkout: %v", command, err)
				}
			}
			t.Chdir(f.base)
			code, out := invoke(f.root+"\n", "setup")
			if code != 1 || !strings.Contains(out, "Enter the path to the project's Git checkout") ||
				!strings.Contains(out, "outside the consumer Git checkout") {
				t.Fatalf("setup outside the checkout: status %d output %q", code, out)
			}
			if _, err := os.Stat(filepath.Join(f.root, "wranglr")); !os.IsNotExist(err) {
				t.Fatalf("setup from outside wrote state into the checkout: %v", err)
			}
		})
	}
}

func TestSpecDirectory(t *testing.T) {
	f := newFixture(t)
	if err := os.Symlink(f.base, filepath.Join(f.root, "escape")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(f.root, "regular"), "file", 0600)
	for _, test := range []struct{ value, want string }{
		{"", "docs/specs"}, {"spec_dir = 'missing/safe'\n", "missing/safe"},
		{"spec_dir = '../outside'\n", ""}, {"spec_dir = '/absolute'\n", ""},
		{"spec_dir = 'escape/future/missing'\n", ""},
		{"spec_dir = 'regular'\n", ""},
	} {
		f.writeCookbook(t, f.p.personal, "", test.value)
		book, err := f.p.loadCookbook("personal")
		if test.want == "" {
			if err == nil {
				t.Fatalf("accepted escaping %s", test.value)
			}
		} else if err != nil || book.SpecDir != filepath.Join(f.root, test.want) {
			t.Fatalf("%s: %q %v", test.value, book.SpecDir, err)
		} else if _, err := os.Stat(book.SpecDir); !os.IsNotExist(err) {
			t.Fatalf("spec dir path was created during inspection: %v", err)
		}
	}
}

func fixtureCalls(t *testing.T, path string) [][]string {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var calls [][]string
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		var args []string
		if err := json.Unmarshal(scanner.Bytes(), &args); err != nil {
			t.Fatal(err)
		}
		calls = append(calls, args)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return calls
}

var modelFreeCalls = slices.Clone(pluginInspectCalls)

func (f fixture) checkCalls(t *testing.T, args []string, input string, status int, message string, native []string, dir string, operations ...string) ([][]string, string) {
	t.Helper()
	recipeLog := filepath.Join(f.base, "recipe.log")
	codexBefore, recipeBefore := len(fixtureCalls(t, f.codexLog)), len(fixtureCalls(t, recipeLog))
	if slices.Contains(native, "login") {
		// Reserve an inode for fakeSetupLogin to populate and move into place.
		pending := filepath.Join(f.base, pendingFixtureLogin)
		file := newPinnedLogin(t, pending)
		defer os.Remove(pending)
		fixtureOK(saveJSON(f.base, pendingFixtureLogin+".json", composeLoginIdentity(pending, file)))
	}
	code, out := invoke(input, args...)
	if code != status || !strings.Contains(out, message) {
		t.Fatalf("wranglr %q: status %d output %q, want %d and %q", args, code, out, status, message)
	}
	calls := fixtureCalls(t, f.codexLog)[codexBefore:]
	var actualNative []string
	for _, call := range calls {
		if len(call) >= 3 && slices.Equal(call[:3], []string{"-c", autoReviewOverride, "--cd"}) {
			actualNative = append(actualNative, "--cd")
		} else if call[0] == "login" && len(call) == 4 && call[3] == "status" {
			actualNative = append(actualNative, "login status")
		} else {
			actualNative = append(actualNative, call[0])
		}
	}
	if !slices.Equal(actualNative, native) {
		t.Fatalf("%q Codex calls: %#v, want %#v", args, calls, native)
	}
	actualRecipe := fixtureCalls(t, recipeLog)[recipeBefore:]
	if len(actualRecipe) != len(operations) {
		t.Fatalf("%q recipe calls: %#v, want %q in %q", args, actualRecipe, operations, dir)
	}
	for i, name := range operations {
		if !slices.Equal(actualRecipe[i], []string{name, dir}) {
			t.Fatalf("%q recipe calls: %#v, want %q in %q", args, actualRecipe, operations, dir)
		}
	}
	return calls, out
}

func checkPrompt(t *testing.T, args, prefix []string, start string, phrases ...string) {
	t.Helper()
	if len(args) != len(prefix)+1 || !slices.Equal(args[:len(prefix)], prefix) {
		t.Fatalf("incorrect native launch arguments: %q, want %q plus a prompt", args, prefix)
	}
	prompt := args[len(prefix)]
	if !strings.HasPrefix(prompt, start) {
		t.Fatalf("prompt = %q, want prefix %q", prompt, start)
	}
	for _, phrase := range phrases {
		if !strings.Contains(prompt, phrase) {
			t.Fatalf("prompt lacked %q: %q", phrase, prompt)
		}
	}
}

func TestSetupSelectionAndLaunch(t *testing.T) {
	f := newFixture(t)
	fixturePluginHome(t, f)
	t.Setenv("WRANGLR_CODEX_AUTO_REVIEW", "")
	fixtureOK(os.Unsetenv("WRANGLR_CODEX_AUTO_REVIEW"))
	repo := filepath.Join(f.root, ".wranglr")
	f.writeCookbook(t, repo, "", "")
	f.writeCookbook(t, f.p.personal, "", "spec_dir = 'planning/live specs'\n")
	setupArgs := []string{"setup"}
	doctorArgs := []string{"doctor"}
	forkArgs := []string{"fork", fixtureID}
	setupCalls := handoffCalls(modelFreeCalls, "--cd")
	forkCalls := handoffCalls(modelFreeCalls, "fork")
	launchPrefix := []string{"-c", autoReviewOverride, "--cd", f.root, "--"}
	proof := []string{"readiness", "prepare", "start", "resume", "collect", "stop"}
	f.checkCalls(t, nil, "", 1, setupRequired, nil, "")
	f.checkCalls(t, forkArgs, "", 1, setupRequired, nil, "")
	f.checkCalls(t, doctorArgs, "", 1, setupRequired, modelFreeCalls, "")
	t.Setenv("WRANGLR_SELECTION", "repository")
	calls, _ := f.checkCalls(t, setupArgs, "", 0, "Verified repository cookbook", setupCalls, repo, proof...)
	checkPrompt(t, calls[len(calls)-1], launchPrefix, "$wranglr:wranglr-setup\n", repo)

	write(t, filepath.Join(f.root, "tracked"), "staged", 0600)
	git(t, f.root, "add", "tracked")
	write(t, filepath.Join(f.root, "tracked"), "unstaged", 0600)
	write(t, filepath.Join(f.root, "untracked"), "original untracked bytes", 0600)
	gitState := func() []string {
		return []string{git(t, f.root, "status", "--porcelain=v1", "--untracked-files=all"),
			git(t, f.root, "diff", "--"), git(t, f.root, "diff", "--cached", "--"),
			git(t, f.root, "ls-files", "--stage"), git(t, f.root, "show-ref"), contents(t, filepath.Join(f.root, "untracked"))}
	}
	initial := gitState()
	t.Setenv("WRANGLR_SELECTION", "personal")
	t.Chdir(f.base)
	f.checkCalls(t, setupArgs, "", 1, "setup needs a target", nil, "")
	f.checkCalls(t, setupArgs, "/unknown/wranglr-project\n", 1, "setup needs a target", nil, "")
	calls, _ = f.checkCalls(t, setupArgs, f.root+"\n", 0, "Verified personal cookbook", setupCalls, f.p.personal, proof...)
	checkPrompt(t, calls[len(calls)-1], launchPrefix, "$wranglr:wranglr-setup\n", f.p.personal)
	t.Chdir(f.root)
	if !slices.Equal(initial, gitState()) {
		t.Fatal("personal setup changed consumer Git state")
	}

	f.checkCalls(t, doctorArgs, "", 0, "Recipe readiness: passed", modelFreeCalls, f.p.personal, "readiness")
	launchDir := filepath.Join(f.root, "subdirectory")
	mkdir(t, launchDir)
	t.Chdir(launchDir)
	calls, _ = f.checkCalls(t, nil, "", 0, "", leadCalls, f.p.personal, "readiness")
	leadLaunch := calls[len(calls)-1]
	checkPrompt(t, leadLaunch, launchPrefix,
		"$wranglr:wranglr-lead\n", f.root, f.p.personal, "planning/live specs")
	var forkPrompt string
	for _, id := range []string{fixtureID, "018ABCDF-0123-7ABC-8DEF-ABCDEF012345"} {
		calls, _ = f.checkCalls(t, []string{"fork", id}, "", 0, "", forkCalls, f.p.personal, "readiness")
		launch := calls[len(calls)-1]
		checkPrompt(t, launch, []string{"fork", "-c", autoReviewOverride, "--cd", f.root, "--", id},
			"$wranglr:wranglr-lead\n", f.root, f.p.personal, "planning/live specs",
			"Ignore inherited requests", "Confirm the side task and its repository", "only on request")
		if id == fixtureID {
			forkPrompt = launch[len(launch)-1]
		}
	}
	t.Run("opt-out restores original argv", func(t *testing.T) {
		t.Setenv("WRANGLR_CODEX_AUTO_REVIEW", "0")
		calls, _ := f.checkCalls(t, setupArgs, "", 0, "Verified personal cookbook", setupCalls, f.p.personal, proof...)
		checkPrompt(t, calls[len(calls)-1], []string{"--cd", f.root, "--"}, "$wranglr:wranglr-setup\n", f.p.personal)
		calls, _ = f.checkCalls(t, nil, "", 0, "", leadCalls, f.p.personal, "readiness")
		if got, want := calls[len(calls)-1], leadLaunch[2:]; !slices.Equal(got, want) {
			t.Fatalf("opt-out Lead argv = %q, want %q", got, want)
		}
		calls, _ = f.checkCalls(t, forkArgs, "", 0, "", forkCalls, f.p.personal, "readiness")
		want := []string{"fork", "--cd", f.root, "--", fixtureID, forkPrompt}
		if got := calls[len(calls)-1]; !slices.Equal(got, want) {
			t.Fatalf("opt-out fork argv = %q, want %q", got, want)
		}
	})
	t.Run("other values keep the override", func(t *testing.T) {
		for _, value := range []string{"", "false", " 0"} {
			t.Setenv("WRANGLR_CODEX_AUTO_REVIEW", value)
			calls, _ := f.checkCalls(t, nil, "", 0, "", leadCalls, f.p.personal, "readiness")
			if got := calls[len(calls)-1]; !slices.Equal(got, leadLaunch) {
				t.Fatalf("Lead argv with %q = %q, want %q", value, got, leadLaunch)
			}
		}
	})
	t.Chdir(f.root)
	for _, args := range [][]string{
		{"fork"}, {"fork", ""}, {"fork", "session-name"}, {"fork", "--last"},
		{"fork", "11111111222233334444555555555555"},
		{"fork", "11111111-2222-3333-4444-55555555555G"},
		{"fork", " " + fixtureID}, {"fork", fixtureID, "extra"},
	} {
		f.checkCalls(t, args, "", 2, "Usage: wranglr fork SESSION_ID\nSupply the UUID of the source Codex conversation.", nil, "")
	}

	recordPath := filepath.Join(f.p.state, "verified.json")
	before := contents(t, recordPath)
	t.Setenv("WRANGLR_SELECTION", "")
	f.checkCalls(t, setupArgs, "", 1, "cancelled or incomplete", setupCalls, "")
	if contents(t, recordPath) != before {
		t.Fatal("cancellation replaced selection")
	}
	for _, test := range []struct{ file, replacement, reason string }{
		{"environment", "changed", "verified inputs changed"},
		{"recipe", contents(t, filepath.Join(f.p.personal, "recipe")) + "# changed fixture bytes\n", "verified inputs changed"},
		{"recipe", "", "inspect selected cookbook"},
		{"wranglr.toml", "version = 3", "version = 1 or version = 2"},
	} {
		path := filepath.Join(f.p.personal, test.file)
		original := contents(t, path)
		mode := os.FileMode(0600)
		if test.file == "recipe" {
			mode = 0700
		}
		if test.replacement == "" {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		} else {
			write(t, path, test.replacement, mode)
		}
		f.checkCalls(t, nil, "", 1, test.reason, nil, "")
		f.checkCalls(t, forkArgs, "", 1, test.reason, nil, "")
		_, output := f.checkCalls(t, doctorArgs, "", 1, doctorRepair, modelFreeCalls, "")
		assertTranscriptOrder(t, output, doctorRepair, "PASS Git:", "FAIL Verified cookbook:", "Not checked Recipe prerequisites", "Not checked Recipe readiness")
		write(t, path, original, mode)
	}

	t.Setenv("WRANGLR_SELECTION", "personal")
	failedHandoff := func(problem, action string) {
		t.Helper()
		stdout, stderr, code := callManagedCLI("setup", "--interactive")
		if code != 1 || strings.Contains(stdout+stderr, "Verification saved.") || strings.Contains(stdout, "Verified personal") {
			t.Fatal(code, stdout, stderr)
		}
		assertTranscriptOrder(t, stderr, problem, action)
	}
	for _, artifact := range []string{"readiness.json", "stop-*/stopped.json"} {
		t.Setenv("WRANGLR_REMOVE_EVIDENCE", artifact)
		failedHandoff("setup handoff proof evidence", "Run wranglr setup to review and complete a fresh proof")
	}
	t.Setenv("WRANGLR_REMOVE_EVIDENCE", "")
	t.Setenv("WRANGLR_BAD_HANDOFF", "yes")
	failedHandoff("does not match this project and attempt", "Inspect the selected checkout")
	t.Setenv("WRANGLR_BAD_HANDOFF", "")
	t.Setenv("WRANGLR_CHANGE_AFTER_PROOF", filepath.Join(f.p.personal, "environment"))
	failedHandoff("against final files", "Inspect changed cookbook inputs")
	if contents(t, recordPath) != before {
		t.Fatal("invalid final handoff replaced record")
	}

	t.Setenv("WRANGLR_CHANGE_AFTER_PROOF", "")
	t.Run("managed verification is saved on launcher exit", func(t *testing.T) {
		if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
			t.Skip("managed proof fixture requires Linux amd64")
		}
		f, _ := managedPlanningFixture(t)
		t.Chdir(f.root)
		recordPath := filepath.Join(f.p.state, "verified.json")
		fixtureOK(os.Remove(recordPath))
		t.Setenv("WRANGLR_SELECTION", "personal")
		t.Setenv("WRANGLR_EXPECT_PENDING_VERIFICATION", "yes")
		status, output := invoke("", "setup")
		pending := strings.Index(output, managedSetupDone)
		saved := strings.Index(output, "Verification saved. Run wranglr doctor from the project checkout.")
		if status != 0 || pending < 0 || saved <= pending || strings.Contains(output, "Recipe readiness:") {
			t.Fatalf("managed launcher did not report pending proof then saved verification: %d %s", status, output)
		}
		var record verification
		fixtureOK(readJSON(f.p.state, "verified.json", &record))
		if record.Runner != composeRunner || !record.Proof.complete() {
			t.Fatalf("launcher saved an incomplete managed verification: %+v", record)
		}
	})

}

func TestInteractiveSetupSaveFailure(t *testing.T) {
	f := newFixture(t)
	f.writeCookbook(t, f.p.personal, "", "")
	t.Setenv("WRANGLR_SELECTION", "personal")
	t.Setenv("WRANGLR_BLOCK_SAVE", "yes")
	stdout, stderr, code := callManagedCLI("setup", "--interactive")
	if code != 1 || strings.Contains(stdout+stderr, "Verification saved.") || strings.Contains(stdout, "Verified personal") {
		t.Fatal(code, stdout, stderr)
	}
	assertTranscriptOrder(t, stdout, "Exit the setup session to save verification", "Checking the setup handoff")
	assertTranscriptOrder(t, stderr, "Could not save verification.", "Check space and write permissions", f.p.state)
}

func TestSetupMissingEvidenceOmitsAttemptLocator(t *testing.T) {
	f := newFixture(t)
	f.writeCookbook(t, f.p.personal, "", "")
	t.Setenv("WRANGLR_SELECTION", "personal")
	t.Setenv("WRANGLR_REMOVE_EVIDENCE", ".")
	stdout, stderr, code := callManagedCLI("setup", "--interactive")
	assertTranscriptOrder(t, stdout, "Exit the setup session to save verification", "Checking the setup handoff")
	attempt := filepath.Join(f.p.state, contents(t, filepath.Join(f.p.state, "setup.lock")))
	assertAbsent(t, attempt)
	assertAbsent(t, filepath.Join(f.p.state, "verified.json"))
	if code != 1 || strings.Contains(stdout, "Verified personal") || strings.Contains(stdout+stderr, "Verification saved.") ||
		strings.Contains(stdout+stderr, attempt) || strings.Contains(stderr, "retained attempt") || strings.Contains(stderr, "Private evidence:") {
		t.Fatal(code, stdout, stderr)
	}
	assertTranscriptOrder(t, stderr, "Cannot confirm setup handoff proof evidence", "Run wranglr setup to review and complete a fresh proof")
}

func TestDoctorMissingVerification(t *testing.T) {
	f := newFixture(t)
	f.writeCookbook(t, f.p.personal, "", "")
	stdout, stderr, code := callManagedCLI("doctor")
	const status = "FAIL Verified cookbook: " + setupRequired
	if code != 1 || !slices.Contains(strings.Split(stdout, "\n"), status) ||
		!slices.Contains(strings.Split(stderr, "\n"), setupRequired) ||
		strings.Contains(stderr, status) || !strings.Contains(stdout, "Not checked Recipe prerequisites") || !strings.Contains(stdout, "Not checked Recipe readiness") {
		t.Fatalf("doctor exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	output := stdout + stderr
	for _, unexpected := range []string{errVerificationMissing.Error(), "PASS Recipe prerequisites:", "PASS Recipe readiness:", "Ready to start:"} {
		if strings.Contains(output, unexpected) {
			t.Errorf("unexpected %q in doctor output %q", unexpected, output)
		}
	}
	if calls := fixtureCalls(t, filepath.Join(f.base, "recipe.log")); len(calls) != 0 {
		t.Errorf("unexpected recipe calls: %q", calls)
	}
}

func TestDoctorVerificationErrors(t *testing.T) {
	for _, test := range []struct {
		name        string
		prepare     func(*testing.T, fixture)
		diagnostics []string
	}{
		{
			name: "malformed verification",
			prepare: func(t *testing.T, f fixture) {
				mkdir(t, f.p.state)
				write(t, filepath.Join(f.p.state, "verified.json"), "{", 0600)
			},
			diagnostics: []string{"Verified cookbook: read verified selection", "invalid verified.json"},
		},
		{
			name: "unreadable verification",
			prepare: func(t *testing.T, f fixture) {
				mkdir(t, filepath.Join(f.p.state, "verified.json"))
			},
			diagnostics: []string{"Verified cookbook: read verified selection", "verified.json", "must be a regular file"},
		},
		{
			name: "missing verified cookbook input",
			prepare: func(t *testing.T, f fixture) {
				t.Setenv("WRANGLR_SELECTION", "personal")
				expect(t, 0, "Verified personal", "setup")
				if err := os.Remove(filepath.Join(f.p.personal, "cookbook.md")); err != nil {
					t.Fatal(err)
				}
			},
			diagnostics: []string{"Verified cookbook: inspect selected cookbook", "cookbook.md"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newFixture(t)
			f.writeCookbook(t, f.p.personal, "", "")
			test.prepare(t, f)
			stdout, stderr, code := callManagedCLI("doctor")
			const repair = doctorRepair
			if code != 1 || strings.TrimSpace(stderr) != repair || !strings.Contains(stdout, "FAIL Verified cookbook: "+repair) ||
				strings.Contains(stdout+stderr, "Cookbook: not set up") || strings.Contains(stdout+stderr, setupRequired) {
				t.Fatalf("doctor exit %d, stdout %q, stderr %q", code, stdout, stderr)
			}
			_, _, cause := f.p.verified()
			for _, diagnostic := range test.diagnostics {
				if cause == nil || !strings.Contains("Verified cookbook: "+cause.Error(), diagnostic) {
					t.Errorf("underlying verification error %v lacks %q", cause, diagnostic)
				}
			}
		})
	}
}

func TestDoctorVerifiedCookbook(t *testing.T) {
	f := newFixture(t)
	f.writeCookbook(t, f.p.personal, "", "")
	t.Setenv("WRANGLR_SELECTION", "personal")
	expect(t, 0, "Verified personal", "setup")
	stdout, stderr, code := callManagedCLI("doctor")
	lines := strings.Split(stdout, "\n")
	verified := "PASS Verified cookbook: personal"
	if code != 0 || stderr != "" || strings.Contains(stdout, "Cookbook: not set up") ||
		!slices.Contains(lines, verified) || !slices.Contains(lines, "PASS Recipe readiness: passed") || !strings.HasSuffix(stdout, "Ready to start: wranglr\n") || strings.Contains(stdout, "Managed launcher") {
		t.Fatalf("doctor exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestDoctorRechecksInputsAfterReadiness(t *testing.T) {
	f := newFixture(t)
	f.writeCookbook(t, f.p.personal, "readiness-edit", "")
	t.Setenv("WRANGLR_SELECTION", "personal")
	expect(t, 0, "Verified personal", "setup")
	write(t, filepath.Join(f.base, "change-during-readiness"), "", 0600)
	expect(t, 1, "Verified inputs changed", "doctor")
}

func TestSetupKeepsUnconfirmedCleanupEvidence(t *testing.T) {
	f := newFixture(t)
	f.writeCookbook(t, f.p.personal, "lost-remote", "")
	t.Setenv("WRANGLR_SELECTION", "personal")
	expect(t, 1, "proof cleanup is unconfirmed", "setup")
	if _, err := os.Stat(filepath.Join(f.p.state, "verified.json")); !os.IsNotExist(err) {
		t.Fatalf("unconfirmed cleanup saved verification: %v", err)
	}
	matches, err := filepath.Glob(filepath.Join(f.p.state, "setup-*", "evidence", "cleanup-pending"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("cleanup evidence lost: %v %v", matches, err)
	}
	marker := matches[0]
	evidence := filepath.Dir(marker)
	remote := contents(t, filepath.Join(evidence, "fixture-remote-path"))
	if _, err := os.Stat(remote); err != nil {
		t.Fatalf("simulated remote path missing: %v", err)
	}
	f.checkCalls(t, []string{"setup"}, "", 1,
		fmt.Sprintf("Private evidence: %q\nUse the proof ID in %q to check its resources in the selected execution environment.", evidence, marker),
		nil, "")
	if contents(t, marker) != filepath.Base(filepath.Dir(evidence))+"\n" {
		t.Fatal("blocked setup changed the cleanup marker")
	}
	// Simulate manual reconciliation of the fixture boundary before clearing
	// the marker. A later setup must leave the prior evidence in place.
	if err := os.RemoveAll(remote); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(remote); !os.IsNotExist(err) {
		t.Fatalf("fixture resources still present: %v", err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	f.writeCookbook(t, f.p.personal, "", "")
	expect(t, 0, "Verified personal", "setup")
	if contents(t, filepath.Join(evidence, "fixture-remote-path")) != remote {
		t.Fatal("retry removed retained cleanup evidence")
	}
}

func TestSetupRefusesPreviousActiveProofBeforeCleanupMarker(t *testing.T) {
	f := newFixture(t)
	attempt := filepath.Join(f.p.state, "setup-previous")
	mkdir(t, attempt)
	write(t, filepath.Join(f.p.state, "setup.lock"), filepath.Base(attempt), 0600)
	lock, err := os.OpenFile(filepath.Join(attempt, "proof.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	const blocker = "a previous setup proof is still active. Wait for it to finish cleanup before running setup again."
	_, stderr, code := callManagedCLI("setup")
	if code != 1 || strings.TrimSpace(stderr) != blocker {
		t.Fatal(code, stderr)
	}
	evidence := filepath.Join(attempt, "evidence")
	mkdir(t, evidence)
	f.checkCalls(t, []string{"setup"}, "", 1, fmt.Sprintf("%s\nPrivate evidence: %q", blocker, evidence), nil, "")
	entries, err := filepath.Glob(filepath.Join(f.p.state, "setup-*"))
	if err != nil || !slices.Equal(entries, []string{attempt}) {
		t.Fatalf("blocked setup created another attempt: %v %v", entries, err)
	}
}

func TestSetupKeepsFailedOperationEvidenceAfterConfirmedCleanup(t *testing.T) {
	f := newFixture(t)
	t.Setenv("WRANGLR_SELECTION", "personal")
	f.writeCookbook(t, f.p.personal, "", "")
	expect(t, 0, "Verified personal", "setup")
	record := filepath.Join(f.p.state, "verified.json")
	verified := contents(t, record)

	f.writeCookbook(t, f.p.personal, "nonzero", "")
	t.Setenv("WRANGLR_EXIT_TUI_SUCCESS", "yes")
	status, output := invoke("", "setup")
	if status != 1 {
		t.Fatalf("failed operation returned status %d: %s", status, output)
	}
	exits, err := filepath.Glob(filepath.Join(f.p.state, "setup-*", "evidence", "start", "exit.json"))
	if err != nil || len(exits) != 1 {
		t.Fatalf("failed turn diagnostics lost: %v %v", exits, err)
	}
	evidence := filepath.Dir(filepath.Dir(exits[0]))
	if !strings.Contains(output, fmt.Sprintf("\nPrivate evidence: %q\n", evidence)) {
		t.Fatalf("launcher did not return the retained path after session exit: %s", output)
	}
	if contents(t, exits[0]) != "{\"exit\":7}\n" ||
		!strings.Contains(contents(t, filepath.Join(evidence, "start", "stderr")), "distinct diagnostics") {
		t.Fatal("failed turn evidence did not preserve exit status and stderr")
	}
	remote := contents(t, filepath.Join(evidence, "fixture-remote-path"))
	if _, err := os.Stat(remote); !os.IsNotExist(err) {
		t.Fatalf("fixture resources left after confirmed cleanup: %v", err)
	}
	if contents(t, record) != verified {
		t.Fatal("failed proof replaced the previous verification record")
	}
	f.writeCookbook(t, f.p.personal, "", "")
	expect(t, 0, "Verified personal", "setup")
	if contents(t, exits[0]) != "{\"exit\":7}\n" {
		t.Fatal("retry removed the previous diagnostic evidence")
	}
}

func TestRecipeRunsTheVerifiedExecutableBytes(t *testing.T) {
	f := newFixture(t)
	f.writeCookbook(t, f.p.personal, "", "")
	book, err := f.p.loadCookbook("personal")
	if err != nil {
		t.Fatal(err)
	}
	operation := recipeOperation{"readiness", book.Config.Readiness}
	request, err := encodeRecipeRequest(recipeRequest{Version: 1, ProjectRoot: f.root})
	if err != nil {
		t.Fatal(err)
	}
	cmd, cleanup, err := book.recipeCommand(context.Background(), operation, request)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	write(t, filepath.Join(book.Dir, "recipe"), "#!/bin/sh\necho replacement\nexit 8\n", 0700)
	output, err := cmd.Output()
	if err != nil || string(output) != "{\"ready\":true}\n" {
		t.Fatalf("expected the verified executable to run: %q %v", output, err)
	}
}

func TestProofRefusesAbandonedAttempt(t *testing.T) {
	f := newFixture(t)
	attempt := filepath.Join(f.p.state, "setup-abandoned")
	mkdir(t, attempt)
	write(t, filepath.Join(f.p.state, "setup.lock"), filepath.Base(attempt), 0600)
	if err := saveJSON(attempt, "attempt.json", setupAttempt{ID: filepath.Base(attempt), Root: f.root}); err != nil {
		t.Fatal(err)
	}
	expect(t, 1, "no longer active", "setup-proof", attempt, "personal", "--owner-confirmed")
}

func TestMissingToolsDisabledSkillsAndReadiness(t *testing.T) {
	f := newFixture(t)
	fixturePluginHome(t, f)
	f.writeCookbook(t, f.p.personal, "", "")
	t.Setenv("WRANGLR_SELECTION", "personal")
	expect(t, 0, "Verified personal", "setup")
	for _, state := range []struct{ value, message string }{
		{"missing", "install or enable"}, {"other-marketplace", "install or enable"},
		{"disabled", "enable Codex skill"}, {"old", "install version"},
	} {
		t.Setenv("WRANGLR_SKILL", state.value)
		if state.value == "missing" {
			fixtureOK(os.RemoveAll(filepath.Join(os.Getenv("CODEX_HOME"), "plugins")))
		}
		calls := pluginDiscoveryCalls
		if state.value == "missing" {
			calls = pluginInspectCalls
		}
		f.checkCalls(t, nil, "", 1, state.message, calls, "")
		f.checkCalls(t, []string{"setup"}, "", 1, state.message, calls, "")
		f.checkCalls(t, []string{"doctor"}, "", 1, state.message, calls, f.p.personal, "readiness")
	}
	t.Setenv("WRANGLR_SKILL", "missing-wranglr-lead")
	f.checkCalls(t, nil, "", 1, "$wranglr:wranglr-lead", pluginListingCalls, "")
	f.checkCalls(t, []string{"doctor"}, "", 1, "$wranglr:wranglr-lead", pluginListingCalls, f.p.personal, "readiness")
	t.Setenv("WRANGLR_SKILL", "missing-wranglr-setup")
	f.checkCalls(t, []string{"setup"}, "", 1, "$wranglr:wranglr-setup", pluginListingCalls, "")
	f.checkCalls(t, []string{"doctor"}, "", 1, "$wranglr:wranglr-setup", pluginListingCalls, f.p.personal, "readiness")
	t.Setenv("WRANGLR_SKILL", "")
	t.Setenv("WRANGLR_OLD_CODEX", "yes")
	stdout, stderr, code := callManagedCLI("doctor")
	if code != 1 || !strings.HasPrefix(stderr, "Missing or unsupported Codex. upgrade codex") || strings.Contains(stdout+stderr, "Ready to start:") {
		t.Fatal(code, stdout, stderr)
	}
	assertTranscriptOrder(t, stdout, "PASS Git:", "FAIL Codex:", "upgrade codex", "PASS Git checkout:", "Not checked Setup and Lead skills:", "PASS Verified cookbook:", "PASS Recipe readiness:")
	t.Setenv("WRANGLR_OLD_CODEX", "")
	unavailable := filepath.Join(f.base, "unavailable")
	write(t, unavailable, "", 0600)
	for _, args := range [][]string{nil, {"fork", fixtureID}} {
		expect(t, 1, "required service unavailable", args...)
	}
	for _, args := range [][]string{{"doctor"}, {"doctor", "--verbose"}} {
		status, out := invoke("", args...)
		if status != 1 || !strings.HasPrefix(out, "Recipe readiness failed.") || strings.Contains(out, "required service unavailable") || strings.Contains(out, "Ready to start:") {
			t.Fatal(status, out)
		}
	}
	if err := os.Remove(unavailable); err != nil {
		t.Fatal(err)
	}
	f.writeCookbook(t, f.p.personal, "unready", "")
	expect(t, 1, "required service unavailable", "setup")
	f.writeCookbook(t, f.p.personal, "oversized-readiness", "")
	expect(t, 1, "readiness must return a JSON result", "setup")
	// A mutable runtime dependency is distinct from a changed cookbook byte.
	marker := filepath.Join(f.base, "readiness.log")
	if _, err := os.Stat(marker); err != nil {
		t.Fatal(err)
	}
	f.writeCookbook(t, f.p.personal, "", "prerequisites = ['wranglr-no-such-prereq']\n")
	expect(t, 1, "wranglr-no-such-prereq", "setup")
	tool := filepath.Join(f.base, "bin", "wranglr-no-such-prereq")
	write(t, tool, "#!/bin/sh\nexit 1\n", 0700)
	expect(t, 0, "Verified personal", "setup")
	if err := os.Remove(tool); err != nil {
		t.Fatal(err)
	}
	f.checkCalls(t, nil, "", 1, "wranglr-no-such-prereq", nil, "")
	f.checkCalls(t, []string{"fork", fixtureID}, "", 1, "wranglr-no-such-prereq", nil, "")
	_, blocked := f.checkCalls(t, []string{"doctor"}, "", 1, "wranglr-no-such-prereq", modelFreeCalls, "")
	assertTranscriptOrder(t, blocked, "Install", "PASS Git:", "FAIL Recipe prerequisites:", "Not checked Recipe readiness:")
	if strings.Contains(blocked, "Ready to start:") {
		t.Fatal(blocked)
	}
	empty := filepath.Join(f.base, "empty-path")
	mkdir(t, empty)
	t.Setenv("PATH", empty)
	stdout, stderr, code = callManagedCLI("doctor")
	if code != 1 || !strings.HasPrefix(stderr, "Missing or unsupported Git. install git") || strings.Contains(stdout+stderr, "Ready to start:") {
		t.Fatal(code, stdout, stderr)
	}
	assertTranscriptOrder(t, stdout, "FAIL Git:", "install git", "FAIL Codex:", "install codex", "Not checked Git checkout:", "Not checked Setup and Lead skills:", "Not checked Verified cookbook:", "Not checked Recipe prerequisites:", "Not checked Recipe readiness:")
}

func TestProofEvidenceAndFailures(t *testing.T) {
	f := newFixture(t)
	for _, test := range []struct{ behavior, failure string }{
		{"", ""}, {"occupied-stop-dir", ""}, {"nonzero", "exit status 7"}, {"missing-result", "final proof result"},
		{"malformed-result", "invalid result.json"}, {"wrong-resume", "exact root session ID"},
		{"wrong-collect", "collect start proof result"}, {"edit-during-proof", "changed before turn"},
		{"wrong-prepare-revision", "prepare did not confirm"}, {"host-prepare-checkout", "prepare did not confirm"},
		{"wrong-collect-revision", "collect did not confirm"}, {"failed-validation", "collect did not confirm"},
		{"missing-validation", "collect validation.log"},
		{"lost-remote", "unconfirmed in the actual execution environment"},
	} {
		t.Run(test.behavior, func(t *testing.T) {
			f.writeCookbook(t, f.p.personal, test.behavior, "")
			book, err := f.p.loadCookbook("personal")
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			proof, err := book.prove(context.Background(), f.root, "setup-test", dir, "")
			if test.failure == "" {
				if err != nil || !proof.complete() {
					t.Fatalf("%+v %v", proof, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), test.failure) || proof.complete() {
				t.Fatalf("proof %+v: %v, want %s", proof, err, test.failure)
			}
			skippedTurn := test.behavior == "edit-during-proof" || strings.Contains(test.failure, "prepare did not confirm")
			if !skippedTurn {
				stdout := contents(t, filepath.Join(dir, "start", "stdout"))
				stderr := contents(t, filepath.Join(dir, "start", "stderr"))
				if !strings.Contains(stdout, "thread.started") || strings.Contains(stdout, "diagnostics") ||
					!strings.Contains(stderr, "distinct diagnostics\n") || strings.Contains(stderr, "thread.started") {
					t.Fatalf("combined or missing streams %q %q", stdout, stderr)
				}
			}
			if test.behavior == "nonzero" {
				if got := contents(t, filepath.Join(dir, "start", "exit.json")); got != "{\"exit\":7}\n" {
					t.Fatalf("turn failure status was lost: %s", got)
				}
			}
			if got := contents(t, filepath.Join(dir, proof.StopEvidence, "exit.json")); got != "{\"exit\":0}\n" {
				t.Fatalf("stop was skipped or its process failed: %s", got)
			}
			if test.behavior == "edit-during-proof" && !proof.Quiescent {
				t.Fatal("unrelated edited cookbook bytes prevented cleanup")
			}
			if proof.Quiescent {
				remote := contents(t, filepath.Join(dir, "fixture-remote-path"))
				if _, err := os.Stat(remote); !os.IsNotExist(err) {
					t.Fatalf("confirmed stop left remote resources: %v", err)
				}
			}
		})
	}
}

func TestChangedStopInputPreventsReplacementCleanup(t *testing.T) {
	f := newFixture(t)
	f.writeCookbook(t, f.p.personal, "changed-stop-input", "stop_inputs = ['environment']\n")
	book, err := f.p.loadCookbook("personal")
	if err != nil {
		t.Fatal(err)
	}
	evidence := t.TempDir()
	proof, err := book.prove(context.Background(), f.root, "setup-stop-change", evidence, "")
	if err == nil || !strings.Contains(err.Error(), "changed before stop") || proof.Quiescent {
		t.Fatalf("changed cleanup inputs were accepted: %+v %v", proof, err)
	}
	for _, call := range fixtureCalls(t, filepath.Join(f.base, "recipe.log")) {
		if call[0] == "stop" {
			t.Fatal("executed cleanup after one of its declared inputs changed")
		}
	}
}

func TestInterruptedTurnStillStops(t *testing.T) {
	f := newFixture(t)
	f.writeCookbook(t, f.p.personal, "cancel-during-turn", "")
	book, err := f.p.loadCookbook("personal")
	if err != nil {
		t.Fatal(err)
	}
	evidence := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go func() {
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if _, err := os.Stat(filepath.Join(f.base, "turn-in-progress")); err == nil {
					cancel()
					return
				}
			}
		}
	}()
	proof, err := book.prove(ctx, f.root, "setup-interrupted", evidence, "")
	if !errors.Is(err, context.Canceled) || !proof.Quiescent || proof.complete() {
		t.Fatalf("interrupted proof %+v: %v", proof, err)
	}
	if _, err := os.Stat(filepath.Join(f.base, "turn-in-progress")); err != nil {
		t.Fatalf("turn was never started: %v", err)
	}
	remote := contents(t, filepath.Join(evidence, "fixture-remote-path"))
	if _, err := os.Stat(remote); !os.IsNotExist(err) {
		t.Fatalf("interrupted proof left remote resources: %v", err)
	}
}

func TestRequiredPluginVersionMatchesPackagedManifest(t *testing.T) {
	var manifest struct{ Version string }
	path := os.Getenv("WRANGLR_PACKAGED_MANIFEST")
	if path == "" {
		path = "plugins/wranglr/.codex-plugin/plugin.json"
	}
	contract := []byte(contents(t, filepath.Join(filepath.Dir(filepath.Dir(path)), compatibilityFile)))
	if value, err := pluginContract(contract); err != nil || value != cliContract || !bytes.Equal(contract, fixtureValue(shippedPlugin.ReadFile("plugins/wranglr/"+compatibilityFile))) {
		t.Fatal("packaged compatibility metadata differs from embedded contract")
	}
	data := []byte(contents(t, path))
	if err := json.Unmarshal(data, &manifest); err != nil || manifest.Version != pluginVersion {
		t.Errorf("required plugin version %q does not match package %q: %v", pluginVersion, manifest.Version, err)
	}
	if !bytes.Equal(sourcePluginManifest, data) {
		t.Errorf("embedded manifest bytes differ from packaged manifest (embedded %s, package %s)",
			digestBytes(sourcePluginManifest), digestBytes(data))
	}
	evidence := t.TempDir()
	skillDir := filepath.Join(evidence, "skill")
	skill, marker, err := stageJobSkill(evidence, skillDir, false)
	if err != nil {
		t.Fatalf("stageJobSkill: %v", err)
	}
	if skill.Plugin != "wranglr@wranglr-local" || skill.Version != manifest.Version || skill.Name != "wranglr-execution" || marker == "" {
		t.Fatalf("wrong staged execution skill identity or missing marker: %+v, marker %q", skill, marker)
	}
	staged := contents(t, filepath.Join(evidence, "plugin.json"))
	if staged != string(data) || skill.Manifest != digestBytes(data) {
		t.Fatal("staged manifest bytes or sealed digest differ from packaged manifest")
	}
	guest := t.TempDir()
	guestManifest := filepath.Join(guest, "plugin.json")
	write(t, guestManifest, staged, 0600)
	write(t, filepath.Join(guest, "skill.md"), contents(t, filepath.Join(skillDir, "SKILL.md")), 0600)
	write(t, filepath.Join(guest, "skill-ui.yaml"), contents(t, filepath.Join(skillDir, "agents", "openai.yaml")), 0600)
	if err := checkComposeSkill(guest, &skill); err != nil {
		t.Fatalf("guest rejected staged execution skill: %v", err)
	}
	t.Run("changed_bytes_with_matching_digest", func(t *testing.T) {
		changed := staged + "\n"
		write(t, guestManifest, changed, 0600)
		t.Cleanup(func() { write(t, guestManifest, staged, 0600) })
		sealed := skill
		sealed.Manifest = digestBytes([]byte(changed))
		if err := checkComposeSkill(guest, &sealed); err == nil || err.Error() != "transferred execution skill differs from the shipped package" {
			t.Fatalf("guest did not reject changed manifest bytes: %v", err)
		}
	})
	t.Run("correct_bytes_with_wrong_digest", func(t *testing.T) {
		sealed := skill
		sealed.Manifest = digestBytes(nil)
		if err := checkComposeSkill(guest, &sealed); err == nil || err.Error() != "transferred execution skill differs from its sealed digest" {
			t.Fatalf("guest did not reject wrong sealed manifest digest: %v", err)
		}
	})
}

func TestProofEventsRejectInvalidStreams(t *testing.T) {
	for _, raw := range []string{"", "not JSON", `{"type":"turn.completed"}`, `{"type":"turn.failed"}`} {
		if _, err := nativeEvents(strings.NewReader(raw), false); err == nil {
			t.Errorf("accepted invalid event stream %q", raw)
		}
	}
}

func TestSetupAndDoctorOutputModes(t *testing.T) {
	f := newFixture(t)
	f.writeCookbook(t, f.p.personal, "", "prerequisites = ['sh', 'git']\n")
	t.Setenv("WRANGLR_SELECTION", "personal")
	for _, args := range [][]string{{"setup", "--interactive", "--verbose"}, {"setup", "--verbose", "--interactive"}} {
		_, out := f.checkCalls(t, args, "", 0, "Verification saved", handoffCalls(modelFreeCalls, "--cd"), f.p.personal, "readiness", "prepare", "start", "resume", "collect", "stop")
		assertTranscriptOrder(t, out, "Locating", f.root, f.p.personal, "Opening the setup conversation", "Exit the setup session to save verification", "Checking the setup handoff", "Verified personal", "Verification saved", "wranglr doctor")
	}
	for _, args := range [][]string{{"doctor"}, {"doctor", "--verbose"}} {
		_, out := f.checkCalls(t, args, "", 0, "Ready to start: wranglr", modelFreeCalls, f.p.personal, "readiness")
		assertTranscriptOrder(t, out, "PASS Git:", "PASS Codex:", "PASS Git checkout:", "PASS Setup and Lead skills:", "PASS Verified cookbook: personal", "PASS Recipe prerequisites:", "\"sh\"", "\"git\"", "PASS Recipe readiness: passed", "Ready to start: wranglr")
		if strings.Contains(out, "\x1b") || strings.Contains(out, "Managed launcher") || strings.Contains(out, f.root) != (len(args) > 1) || strings.Contains(out, f.p.personal) != (len(args) > 1) {
			t.Fatal(out)
		}
	}
	for _, args := range [][]string{{"setup", "--verbose", "--verbose"}, {"setup", "--interactive", "--interactive"}, {"setup", "wrong"}, {"doctor", "--interactive"}, {"doctor", "--verbose", "extra"}} {
		expect(t, 2, "Usage:", args...)
	}
	// A child may emit arbitrary multiline output even on a successful version query.
	codex := filepath.Join(f.base, "bin", "codex")
	write(t, codex, "#!/bin/sh\nif [ \"$1\" = --version ]; then printf 'codex-cli 0.172.0\\nFAKE_SECRET\\n';exit 0;fi\n"+strings.TrimPrefix(contents(t, codex), "#!/bin/sh\n"), 0700)
	write(t, filepath.Join(f.base, "unsafe-readiness"), "", 0600)
	for _, args := range [][]string{{"doctor"}, {"doctor", "--verbose"}} {
		stdout, stderr, code := callManagedCLI(args...)
		if code != 1 || !strings.HasPrefix(stderr, "Recipe readiness failed.") || !strings.Contains(stdout, "FAIL Recipe readiness:") || strings.Contains(stdout+stderr, "FAKE_SECRET") || strings.Contains(stdout, "Ready to start:") {
			t.Fatal(code, stdout, stderr)
		}
	}
	t.Setenv("WRANGLR_SELECTION", "")
	code, out := invoke("", "setup", "--verbose")
	if code != 1 || strings.Contains(out, "FAKE_SECRET") || strings.Contains(out, "Verification saved.") || !strings.Contains(out, "0.172.0") {
		t.Fatal(code, out)
	}
}

func TestDoctorInitializationFailures(t *testing.T) {
	f := newFixture(t)
	t.Setenv("XDG_STATE_HOME", f.root)
	for _, override := range []bool{false, true} {
		unsetTemp(t)
		if override {
			t.Setenv("TMPDIR", f.base)
		}
		stdout, stderr, code := callManagedCLI("doctor")
		if code != 1 || strings.Contains(stdout+stderr, "Ready to start:") || strings.Contains(stdout+stderr, doctorRepair) ||
			!strings.Contains(stderr, "set XDG_STATE_HOME outside the consumer Git checkout") || strings.Count(stderr, "\n") != 1 {
			t.Fatal(code, stdout, stderr)
		}
		if override {
			assertTranscriptOrder(t, stdout, "PASS Git checkout:", "FAIL Project state:", "Not checked Verified cookbook:", "Not checked Recipe prerequisites:", "Not checked Recipe readiness:")
		} else {
			assertTranscriptOrder(t, stdout, "FAIL Host scratch:", "Not checked Git:", "Not checked Codex:", "Not checked Git checkout:", "Not checked Setup and Lead skills:", "Not checked Verified cookbook:", "Not checked Recipe prerequisites:", "Not checked Recipe readiness:")
			assertAbsent(t, f.codexLog)
		}
	}
}

func TestDoctorTerminalLabels(t *testing.T) {
	t.Setenv("LC_ALL", "en_US.UTF-8")
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("NO_COLOR", "")
	fixtureOK(os.Unsetenv("NO_COLOR"))
	if pass, fail := doctorLabels(true); pass != "\x1b[32m✓\x1b[0m" || fail != "\x1b[31m✗\x1b[0m" {
		t.Fatal(pass, fail)
	}
	plain := func(terminal bool) {
		t.Helper()
		if pass, fail := doctorLabels(terminal); pass != "PASS" || fail != "FAIL" {
			t.Fatal(pass, fail)
		}
	}
	plain(false)
	t.Setenv("LC_ALL", "C")
	plain(true)
	t.Setenv("LC_ALL", "C.UTF-8")
	t.Setenv("NO_COLOR", "1")
	plain(true)
}
