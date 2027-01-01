package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func pluginFixture(t *testing.T, change func(*tar.Header, []byte) []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	fixtureOK(fs.WalkDir(shippedPlugin, "plugins", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := shippedPlugin.ReadFile(path)
		if err != nil {
			return err
		}
		h := tar.Header{Name: strings.TrimPrefix(path, "plugins/"), Mode: 0600}
		if change != nil {
			data = change(&h, data)
		}
		h.Size = int64(len(data))
		if err := tw.WriteHeader(&h); err != nil {
			return err
		}
		_, err = tw.Write(data)
		return err
	}))
	fixtureOK(tw.Close())
	fixtureOK(gz.Close())
	return buf.Bytes()
}

// Build the actual command with only its HTTPS transport replaced. The
// installed package, checksums and native Codex discovery all use real paths.
func TestPluginInstallSmoke(t *testing.T) {
	if os.Getenv("WRANGLR_PLUGIN_SMOKE") != "1" {
		t.Skip("run by check-cli")
	}
	codex, err := exec.LookPath("codex")
	fixtureOK(err)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	fixtureOK(err)
	for _, d := range []string{"codex", "project", "tmp"} {
		mkdir(t, filepath.Join(dir, d))
	}
	tag := "v" + pluginVersion
	name := "wranglr-plugin_" + tag + ".tar.gz"
	data := pluginFixture(t, nil)
	write(t, filepath.Join(dir, "SHA256SUMS"), fmt.Sprintf("%x  %s\n", sha256.Sum256(data), name), 0600)
	path := filepath.Join(dir, "transport.go")
	fetchLog := filepath.Join(dir, "release-request")
	write(t, path, fmt.Sprintf(`package main
 import "os"
 func fetchPluginAsset(tag,name string,limit int64)([]byte,error){
 if err:=os.WriteFile(%q,[]byte(name),0600);err!=nil{panic(err)}
 if tag!=%q||(name!=%q&&name!="SHA256SUMS"){panic("wrong release request")}
 return os.ReadFile(%q+"/"+name)
 }`, fetchLog, tag, name, dir), 0600)
	overlay, err := json.Marshal(map[string]any{"Replace": map[string]string{"plugin_fetch.go": path}})
	fixtureOK(err)
	overlayPath := filepath.Join(dir, "overlay.json")
	write(t, overlayPath, string(overlay), 0600)
	binary := filepath.Join(dir, "wranglr")
	build := exec.Command("go", "build", "-overlay", overlayPath, "-ldflags", "-X 'main.cliVersion=wranglr "+pluginVersion+"'", "-o", binary, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	t.Setenv("TMPDIR", filepath.Join(dir, "tmp"))
	t.Setenv("PATH", filepath.Dir(codex)+":"+os.Getenv("PATH"))
	t.Chdir(filepath.Join(dir, "project"))
	for _, selection := range []string{"explicit", "default"} {
		t.Run(selection, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("CODEX_HOME", filepath.Join(dir, "codex"))
			env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "TMPDIR=" + os.Getenv("TMPDIR")}
			if selection == "default" {
				fixtureOK(os.Unsetenv("CODEX_HOME"))
				mkdir(t, filepath.Join(home, ".codex"))
			} else {
				env = append(env, "CODEX_HOME="+os.Getenv("CODEX_HOME"))
			}
			write(t, filepath.Join(dir, name), string(data), 0600)
			for i := range 2 {
				cmd := exec.Command(binary, "plugin", "install")
				cmd.Env = env
				if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), pluginID) {
					t.Fatalf("install %d: %v %s", i, err, out)
				}
				if i == 0 {
					fixtureOK(os.Remove(filepath.Join(dir, name)))
				}
			}
			cwd, err := os.Getwd()
			fixtureOK(err)
			client := fixtureValue(resolvePluginClient(cwd))
			defer client.anchor.Close()
			if err := client.requireInstalled(leadSkill); err != nil {
				t.Fatal(err)
			}
			installed := filepath.Join(client.home, "plugins/cache/wranglr-local/wranglr", pluginVersion, compatibilityFile)
			original := contents(t, installed)
			if original != string(fixtureValue(shippedPlugin.ReadFile("plugins/wranglr/"+compatibilityFile))) {
				t.Fatal("Codex did not copy packaged compatibility file")
			}
			write(t, installed, "{}", 0600)
			check := exec.Command(binary, "plugin", "install")
			check.Env = env
			if out, err := check.CombinedOutput(); err == nil || !strings.Contains(string(out), "invalid compatibility metadata") {
				t.Fatalf("CLI did not verify installed contract: %v %s", err, out)
			}
			write(t, installed, original, 0600)
			if selection == "explicit" {
				t.Run("disabled-setup", func(t *testing.T) {
					fixtureOK(os.Remove(fetchLog))
					checkDisabledSetupStartup(t, binary, codex, fetchLog)
				})
			}
		})
	}
}

func checkDisabledSetupStartup(t *testing.T, binary, codex, fetchLog string) {
	t.Helper()
	home := os.Getenv("CODEX_HOME")
	// The fixture simulates the Setup conversation and cookbook proof to
	// verify a disposable project before disabling the installed skill.
	f := newFixture(t)
	f.writeCookbook(t, f.p.personal, "", "")
	t.Setenv("WRANGLR_SELECTION", "personal")
	t.Setenv("WRANGLR_CODEX_AUTO_REVIEW", "0")
	expect(t, 0, "Verified personal", "setup")

	t.Setenv("CODEX_HOME", home)
	config := filepath.Join(home, "config.toml")
	cache := filepath.Join(home, "plugins/cache/wranglr-local/wranglr", pluginVersion, "skills")
	setupPath := filepath.Join(cache, "wranglr-setup", "SKILL.md")
	disabledConfig := contents(t, config) + fmt.Sprintf("\n[[skills.config]]\npath = %q\nenabled = false\n", setupPath)
	write(t, config, disabledConfig, 0600)

	// Discovery and listing use real Codex. The wrapper records unexpected
	// calls and labels the simulated final session.
	const finalSession = "TEST ONLY: simulated final Codex session"
	blocked := filepath.Join(f.base, "unexpected-codex-call")
	write(t, filepath.Join(f.base, "bin", "codex"), fmt.Sprintf(`#!/bin/sh
case "$*" in
  'app-server --listen stdio://')
    if [ -n "$WRANGLR_TEST_PLUGIN_DISCOVERY" ]; then
      exec /bin/sh "$WRANGLR_TEST_PLUGIN_DISCOVERY"
    fi;;
esac
case "$*" in
  '--version'|'app-server --listen stdio://'|'plugin marketplace list --json'|'plugin list --marketplace wranglr-local --json')
    exec env -i PATH="$PATH" HOME="$HOME" TMPDIR="$TMPDIR" CODEX_HOME="$CODEX_HOME" %s "$@";;
esac
if [ "$1" = --cd ] && [ "$CODEX_HOME" = %s ] && [ "$PWD" = %s ]; then
  printf '%%s\n' %s
  exec %s fixture-codex "$@"
fi
printf '%%s\n' "$*" >> %s
exit 1
`, shellArg(codex), shellArg(home), shellArg(f.root), shellArg(finalSession), shellArg(f.tool), shellArg(blocked)), 0700)
	t.Setenv("WRANGLR_TEST_PLUGIN_DISCOVERY", "")

	client := fixtureValue(resolvePluginClient(f.root))
	defer client.anchor.Close()
	var evidence pluginEvidence
	fixtureOK(client.discovery(&evidence, true))
	for _, want := range []nativeSkill{
		{Name: setupSkill, Path: setupPath, Plugin: pluginID, Enabled: false},
		{Name: leadSkill, Path: filepath.Join(cache, "wranglr-lead", "SKILL.md"), Plugin: pluginID, Enabled: true},
	} {
		if !slices.ContainsFunc(evidence.skills, func(got pluginSkill) bool {
			return got.Name == want.Name && got.Path == want.Path && got.Plugin == want.Plugin &&
				got.Enabled != nil && *got.Enabled == want.Enabled
		}) {
			t.Fatalf("native discovery lacked %+v: %+v", want, evidence.skills)
		}
	}

	stagingEntries := func(t *testing.T) []string {
		t.Helper()
		var entries []string
		for _, entry := range fixtureValue(os.ReadDir(home)) {
			if strings.HasPrefix(entry.Name(), "wranglr-v") {
				entries = append(entries, entry.Name())
			}
		}
		return entries
	}
	staged := stagingEntries(t)
	if len(staged) == 0 {
		t.Fatal("missing staging entries from the real first install")
	}

	for _, scenario := range []string{"real-discovery", "test-only-omitted", "test-only-null"} {
		t.Run(scenario, func(t *testing.T) {
			refuse := scenario != "real-discovery"
			if refuse {
				setup := map[string]any{"name": setupSkill, "path": setupPath, "pluginId": pluginID}
				if scenario == "test-only-null" {
					setup["enabled"] = nil
				}
				lead := map[string]any{"name": leadSkill, "path": filepath.Join(cache, "wranglr-lead", "SKILL.md"), "pluginId": pluginID, "enabled": true}
				path := filepath.Join(t.TempDir(), "discovery.sh")
				writePluginDiscoveryFixture(t, path, home, f.root, evidence.config, []map[string]any{setup, lead})
				t.Setenv("WRANGLR_TEST_PLUGIN_DISCOVERY", path)
			}
			for _, entry := range []struct {
				name string
				args []string
			}{
				{"explicit-install", []string{"plugin", "install"}},
				{"bare-startup", nil},
			} {
				t.Run(entry.name, func(t *testing.T) {
					before := len(fixtureCalls(t, f.codexLog))
					ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
					defer cancel()
					cmd := boundedCommand(ctx, f.root, binary, entry.args...)
					bare := len(entry.args) == 0
					if bare {
						master, terminal := pluginTerminal(t, true)
						if _, err := unix.IoctlGetWinsize(int(terminal.Fd()), unix.TIOCGWINSZ); err != nil {
							t.Fatalf("bare startup stdin is not a terminal: %v", err)
						}
						_, err := fmt.Fprintln(master, "no")
						fixtureOK(err)
						cmd.Stdin = terminal
					}
					out, err := cmd.CombinedOutput()
					output := string(out)
					if strings.Contains(output, "[y/N]") {
						t.Errorf("unexpected install prompt: %s", output)
					}
					if refuse {
						exit, ok := err.(*exec.ExitError)
						if !ok || exit.ExitCode() != 1 || !strings.Contains(output, "enable Codex skill $"+setupSkill) {
							t.Errorf("expected Setup enablement refusal: %v %s", err, output)
						}
					} else if err != nil || !bare && !strings.Contains(output, pluginID+" version "+pluginVersion+" is enabled") {
						t.Errorf("expected success: %v %s", err, output)
					}
					wantSessions := 0
					if bare && !refuse {
						wantSessions = 1
					}
					calls := fixtureCalls(t, f.codexLog)[before:]
					if len(calls) != wantSessions || strings.Count(output, finalSession) != wantSessions {
						t.Errorf("expected %d labeled final sessions, got %q: %s", wantSessions, calls, output)
					} else if wantSessions == 1 {
						checkPrompt(t, calls[0], []string{"--cd", f.root, "--"}, "$"+leadSkill+"\n", f.root, f.p.personal)
					}
					assertAbsent(t, fetchLog)
					assertAbsent(t, blocked)
					if contents(t, config) != disabledConfig {
						t.Error("CLI changed the selected Codex configuration")
					}
					if got := stagingEntries(t); !slices.Equal(got, staged) {
						t.Errorf("staging entries changed: got %q, want %q", got, staged)
					}
				})
			}
		})
	}
}

// Only the omitted/null cases use these test-only app-server replies.
func writePluginDiscoveryFixture(t *testing.T, path, home, cwd string, config pluginConfig, skills []map[string]any) {
	t.Helper()
	reply := func(id int, result any) string {
		data, err := json.Marshal(map[string]any{"id": id, "result": result})
		fixtureOK(err)
		return shellArg(string(data))
	}
	write(t, path, fmt.Sprintf(`
while IFS= read -r request; do
  case "$request" in
    *'"method":"initialize"'*) printf '%%s\n' %s;;
    *'"method":"initialized"'*) ;;
    *'"method":"config/read"'*) printf '%%s\n' %s;;
    *'"method":"skills/list"'*) printf '%%s\n' %s;;
    *) exit 1;;
  esac
done
`, reply(1, map[string]any{"codexHome": home}), reply(2, map[string]any{"config": config}),
		reply(3, map[string]any{"data": []any{map[string]any{"cwd": cwd, "skills": skills}}})), 0600)
}
