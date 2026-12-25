package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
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
			if err := checkSkills(cwd, leadSkill); err != nil {
				t.Fatal(err)
			}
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

	config := filepath.Join(home, "config.toml")
	cache := filepath.Join(home, "plugins/cache/wranglr-local/wranglr", pluginVersion, "skills")
	setupPath := filepath.Join(cache, "wranglr-setup", "SKILL.md")
	disabledConfig := contents(t, config) + fmt.Sprintf("\n[[skills.config]]\npath = %q\nenabled = false\n", setupPath)
	write(t, config, disabledConfig, 0600)

	// Discovery and listing use real Codex. The wrapper records unexpected
	// calls and uses the fake launch observer only for the final handoff.
	blocked := filepath.Join(f.base, "unexpected-codex-call")
	write(t, filepath.Join(f.base, "bin", "codex"), fmt.Sprintf(`#!/bin/sh
case "$*" in
  '--version'|'app-server --listen stdio://'|'plugin marketplace list --json'|'plugin list --json')
    exec env -i PATH="$PATH" HOME="$HOME" TMPDIR="$TMPDIR" CODEX_HOME="$CODEX_HOME" %s "$@";;
esac
if [ "$1" = --cd ] && [ "$CODEX_HOME" = %s ]; then
  exec %s fixture-codex "$@"
fi
printf '%%s\n' "$*" >> %s
exit 1
`, shellArg(codex), shellArg(home), shellArg(f.tool), shellArg(blocked)), 0700)

	client := fixtureValue(resolvePluginClient(f.root))
	defer client.anchor.Close()
	var evidence pluginEvidence
	fixtureOK(client.discovery(&evidence, true))
	for _, want := range []nativeSkill{
		{Name: setupSkill, Path: setupPath, Plugin: pluginID, Enabled: false},
		{Name: leadSkill, Path: filepath.Join(cache, "wranglr-lead", "SKILL.md"), Plugin: pluginID, Enabled: true},
	} {
		if !slices.Contains(evidence.skills, want) {
			t.Fatalf("native discovery lacked %+v: %+v", want, evidence.skills)
		}
	}

	before := len(fixtureCalls(t, f.codexLog))
	for _, args := range [][]string{{"plugin", "install"}, nil} {
		out, err := exec.Command(binary, args...).CombinedOutput()
		if err != nil || strings.Contains(string(out), "[y/N]") ||
			len(args) != 0 && !strings.Contains(string(out), pluginID+" version "+pluginVersion+" is enabled") {
			t.Errorf("wranglr %q: %v %s", args, err, out)
		}
	}
	calls := fixtureCalls(t, f.codexLog)[before:]
	if len(calls) != 1 {
		t.Errorf("expected one final Codex handoff, got %q", calls)
	} else {
		checkPrompt(t, calls[0], []string{"--cd", f.root, "--"}, "$"+leadSkill+"\n", f.root, f.p.personal)
	}
	assertAbsent(t, fetchLog)
	assertAbsent(t, blocked)
	if contents(t, config) != disabledConfig {
		t.Fatal("CLI changed the selected Codex configuration")
	}
}
