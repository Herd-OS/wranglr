package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPluginContractSyntax(t *testing.T) {
	for _, value := range []string{"wranglr-cli-skills-v1", "wranglr-cli-skills-v999999999"} {
		if got, err := pluginContract(fmt.Appendf(nil, `{"contract":%q}`, value)); err != nil || got != value {
			t.Fatal(got, err)
		}
	}
	for _, raw := range []string{"{", "null", "{}", "[]", `{"contract":null}`, `{"contract":123}`,
		`{"contract":"wranglr-cli-skills-v1","contract":"wranglr-cli-skills-v1"}`,
		`{"contract":"wranglr-cli-skills-v1","other":""}`, `{"Contract":"wranglr-cli-skills-v1"}`,
		`{"contract":"wranglr-cli-skills-v0"}`, `{"contract":"wranglr-cli-skills-v01"}`,
		`{"contract":"wranglr-cli-skills-v1000000000"}`, `{"contract":"wranglr-cli-skills-v١"}`,
		`{"contract":"Wranglr-cli-skills-v1"}`, "\xff", strings.Repeat(" ", manifestLimit) + `{"contract":"wranglr-cli-skills-v1"}`} {
		if _, err := pluginContract([]byte(raw)); err == nil {
			t.Errorf("accepted invalid metadata %.80q", raw)
		}
	}
}

// Codex 0.172.0 and 0.174.0 report the Git source and .tmp snapshot
// through marketplace list, and the ref separately in config/read. The
// installed row's inner source remains local to that snapshot.
func TestPluginCompatibilityMatrix(t *testing.T) {
	for _, ref := range []string{"", "plugin-stable", "refs/heads/plugin-stable", "refs/tags/plugin-v" + pluginVersion} {
		t.Run("ref="+ref, func(t *testing.T) {
			f := newFixture(t)
			t.Setenv("WRANGLR_GIT_REF", ref)
			t.Setenv("WRANGLR_SELECTION", "personal")
			f.writeCookbook(t, f.p.personal, "", "")
			expect(t, 0, "Verified personal", "setup")
			downloads := fixtureRelease(t, nil, nil)
			pluginInterleave(t, f.base+"/bin/codex", `case "$*" in "plugin list --json"|*" upgrade "*|*" add "*) exit 73;; esac`)
			for _, v := range []string{pluginVersion, "0.0.8", "2.0.0"} {
				t.Setenv("WRANGLR_CACHE_VERSION", v)
				market, _ := fixturePluginState()
				home := os.Getenv("CODEX_HOME")
				fixtureInstalledFiles(home, market, v)
				contract := filepath.Join(home, "plugins/cache/wranglr-local/wranglr", v, compatibilityFile)
				original := contents(t, contract)
				if strings.Contains(ref, "tags/") && v != pluginVersion {
					expect(t, 1, "release pin", "plugin", "install")
					continue
				}
				f.checkCalls(t, []string{"plugin", "install"}, "", 0, "version "+v+" is enabled", pluginInspectCalls, "")
				f.checkCalls(t, nil, "", 0, "", leadCalls, f.p.personal, "readiness")
				expect(t, 0, "Recipe readiness: passed", "doctor")
				expect(t, 0, "", "fork", fixtureID)
				if v != pluginVersion {
					t.Setenv("WRANGLR_LIST_FAULT", "catalog")
					expect(t, 0, "version "+v+" is enabled", "plugin", "install")
					t.Setenv("WRANGLR_LIST_FAULT", "")
				}
				for _, tc := range []struct{ raw, want string }{
					{`{"contract":"wranglr-cli-skills-v999999998"}`, "incompatible " + cliVersion + " (" + cliContract + ") and installed plugin " + v},
					{"", "contract-capable binary and plugin together"}, {"{}", "invalid compatibility metadata"},
				} {
					if tc.raw == "" {
						fixtureOK(os.Remove(contract))
					} else {
						write(t, contract, tc.raw, 0600)
					}
					for _, args := range [][]string{{"plugin", "install"}, nil, {"doctor"}, {"setup"}, {"fork", fixtureID}} {
						expect(t, 1, tc.want, args...)
					}
					write(t, contract, original, 0600)
				}
			}
			if *downloads != 0 {
				t.Fatal("unexpected release request")
			}
		})
	}
}

func TestPluginGitRegistrationAndDrift(t *testing.T) {
	for _, src := range []string{"https://github.com/Herd-OS/wranglr", "https://github.com/Herd-OS/wranglr.git", "Herd-OS/wranglr"} {
		if !officialSource(src) {
			t.Fatal(src)
		}
	}
	for _, src := range []string{"Other/wranglr", "Herd-OS/wranglr/extra", "https://github.com/Herd-OS/wranglr#main", "https://github.com/Herd-OS/wranglr?a", "https://user@github.com/Herd-OS/wranglr", "http://github.com/Herd-OS/wranglr", "https://example.org/Herd-OS/wranglr"} {
		if officialSource(src) {
			t.Fatal(src)
		}
	}
	for _, ref := range []string{"", "main", "refs/tags/plugin-stable", "refs/heads/plugin-v1.0.0", "plugin-v01.1.0", "plugin-v1.0.00", "plugin-stable/sub"} {
		if canonicalPluginRef(ref) != "" {
			t.Fatal(ref)
		}
	}
	f := newFixture(t)
	t.Setenv("WRANGLR_GIT_REF", "plugin-stable")
	t.Setenv("WRANGLR_SELECTION", "personal")
	f.writeCookbook(t, f.p.personal, "", "")
	expect(t, 0, "Verified personal", "setup")
	downloads := fixtureRelease(t, nil, nil)
	for _, mode := range []string{"duplicate", "disabled", "source", "path", "version", "inner", "config"} {
		t.Setenv("WRANGLR_LIST_FAULT", mode)
		expect(t, 1, "Inspect effective configuration", "plugin", "install")
	}
	t.Setenv("WRANGLR_LIST_FAULT", "")
	for _, mode := range []string{"duplicate", "mixed", "escape", "disabled", "other-marketplace"} {
		t.Setenv("WRANGLR_SKILL", mode)
		expect(t, 1, "Inspect effective configuration", "plugin", "install")
	}
	t.Setenv("WRANGLR_SKILL", "")
	home := os.Getenv("CODEX_HOME")
	root := filepath.Join(home, "plugins/cache/wranglr-local/wranglr", pluginVersion)
	path := filepath.Join(root, compatibilityFile)
	fixtureOK(os.Rename(path, path+".copy"))
	fixtureOK(os.Symlink(path+".copy", path))
	expect(t, 1, "invalid compatibility metadata", "plugin", "install")
	fixtureOK(os.Remove(path))
	fixtureOK(os.Rename(path+".copy", path))
	market, _ := fixturePluginState()
	index := filepath.Join(market, marketManifest)
	indexData := contents(t, index)
	write(t, index, strings.Replace(indexData, "./wranglr", "../wranglr", 1), 0600)
	expect(t, 1, "marketplace index", "plugin", "install")
	write(t, index, indexData, 0600)
	snapshot := filepath.Join(market, pluginManifest)
	snap := contents(t, snapshot)
	write(t, snapshot, strings.Replace(snap, pluginVersion, "1.2.7", 1), 0600)
	t.Setenv("WRANGLR_GIT_REF", "plugin-v"+pluginVersion)
	expect(t, 1, "release pin", "plugin", "install")
	t.Setenv("WRANGLR_GIT_REF", "plugin-stable")
	write(t, snapshot, snap, 0600)
	manifest := filepath.Join(root, ".codex-plugin/plugin.json")
	original := contents(t, manifest)
	write(t, manifest, strings.Replace(original, pluginVersion, "2.3.4", 1), 0600)
	expect(t, 1, "cache version", "plugin", "install")
	write(t, manifest, original, 0600)
	fixtureOK(os.Rename(root, root+".copy"))
	fixtureOK(os.Symlink(root+".copy", root))
	expect(t, 1, "verify installed skill", "plugin", "install")
	fixtureOK(os.Remove(root))
	fixtureOK(os.Rename(root+".copy", root))
	pluginInterleave(t, f.p.personal+"/recipe", `if test "$1" = readiness; then cp `+shellArg(path)+` `+shellArg(path+".new")+` && mv `+shellArg(path+".new")+` `+shellArg(path)+`; fi`)
	expect(t, 0, "Verified personal", "setup")
	f.checkCalls(t, nil, "", 1, "plugin path replaced", pluginInspectCalls, f.p.personal, "readiness")
	fixtureOK(os.RemoveAll(filepath.Join(home, "plugins")))
	t.Setenv("WRANGLR_AVAILABLE", "1")
	expect(t, 1, "codex plugin add wranglr@wranglr-local", "plugin", "install")
	expect(t, 1, "codex plugin add wranglr@wranglr-local")
	t.Setenv("WRANGLR_GIT_REF", "main")
	expect(t, 1, "plugin-stable", "plugin", "install")
	if *downloads != 0 {
		t.Fatal("download despite Git registration")
	}
}
