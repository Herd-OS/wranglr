package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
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
	for _, mode := range []string{"other-repo", "missing-ref"} {
		t.Setenv("WRANGLR_LIST_FAULT", mode)
		expect(t, 1, "expected official Wranglr Git marketplace", "plugin", "install")
	}
	t.Setenv("WRANGLR_LIST_FAULT", "identity")
	expect(t, 1, "ambiguous native plugin identity", "plugin", "install")
	t.Setenv("WRANGLR_LIST_FAULT", "")
	t.Setenv("WRANGLR_GIT_REF", "main")
	expect(t, 1, "expected official Wranglr Git marketplace", "plugin", "install")
	t.Setenv("WRANGLR_GIT_REF", "plugin-stable")
	for _, mode := range []string{"duplicate", "escape", "disabled", "other-marketplace"} {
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
	for _, field := range []string{`"wranglr"`, `"./skills/"`} {
		write(t, manifest, strings.Replace(original, field, `"other"`, 1), 0600)
		expect(t, 1, "invalid Wranglr plugin manifest identity", "plugin", "install")
	}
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

func TestPluginGitRefChangesDuringListing(t *testing.T) {
	// Both refs independently match the installed release and snapshot.
	checkPluginListingChange(t, "plugin-stable", "WRANGLR_GIT_REF=plugin-v"+pluginVersion, "effective Wranglr Git ref changed during discovery")
}

func TestPluginEffectiveStateChangesDuringListing(t *testing.T) {
	t.Run("local config", func(t *testing.T) {
		checkPluginListingChange(t, "", "WRANGLR_LIST_FAULT=config", "conflicting effective wranglr-local configuration")
	})
	t.Run("Git Lead", func(t *testing.T) {
		checkPluginListingChange(t, "plugin-stable", "WRANGLR_SKILL=disabled-lead", "enable Codex skill $"+leadSkill+" from "+pluginID+". Inspect effective configuration")
	})
}

func checkPluginListingChange(t *testing.T, ref, change, want string) {
	t.Helper()
	for _, entry := range []string{"install", "handoff"} {
		t.Run(entry, func(t *testing.T) {
			f := newFixture(t)
			t.Setenv("WRANGLR_GIT_REF", ref)
			t.Setenv("WRANGLR_SELECTION", "personal")
			f.writeCookbook(t, f.p.personal, "", "")
			expect(t, 0, "Verified personal", "setup")
			downloads := fixtureRelease(t, nil, nil)
			// The handoff has its own inspection after readiness. Arm only
			// that listing, leaving both earlier discoveries unchanged.
			target := "+"
			if entry == "handoff" {
				target = "++"
			}
			pluginInterleave(t, f.base+"/bin/codex", `
if test "$*" = 'plugin list --marketplace wranglr-local --json'; then
  printf + >> "$CODEX_HOME/listings"
fi
if test -f "$CODEX_HOME/listings" && test "$(cat "$CODEX_HOME/listings")" = '`+target+`'; then
  export `+change+`
fi`)
			message := "inspect Wranglr plugin: " + want + ". Intended Codex home:"
			var calls [][]string
			if entry == "handoff" {
				calls, _ = f.checkCalls(t, nil, "", 1, message, slices.Concat(pluginInspectCalls, pluginInspectCalls[1:]), f.p.personal, "readiness")
			} else {
				calls, _ = f.checkCalls(t, []string{"plugin", "install"}, "", 1, message, pluginInspectCalls, "")
			}
			for _, call := range calls {
				if slices.Contains(call, "add") || slices.Contains(call, "remove") {
					t.Fatal(call)
				}
			}
			if *downloads != 0 || contents(t, filepath.Join(os.Getenv("CODEX_HOME"), "listings")) != target {
				t.Fatal("unexpected download or scoped listing count")
			}
		})
	}
}

func TestPluginHostSkillScope(t *testing.T) {
	f := newFixture(t)
	t.Setenv("WRANGLR_SELECTION", "personal")
	f.writeCookbook(t, f.p.personal, "", "")
	for _, mode := range []string{"unrelated", "disabled-roles"} {
		t.Setenv("WRANGLR_SKILL", mode)
		expect(t, 0, "Verified personal", "setup")
		expect(t, 0, "Recipe readiness: passed", "doctor")
		expect(t, 0, "", "fork", fixtureID)
		if mode == "unrelated" {
			expect(t, 0, "is enabled", "plugin", "install")
			expect(t, 0, "")
		} else {
			expect(t, 1, "enable Codex skill $wranglr:wranglr-execution", "plugin", "install")
			expect(t, 1, "enable Codex skill $wranglr:wranglr-execution")
		}
	}
	t.Setenv("WRANGLR_SKILL", "disabled-lead")
	expect(t, 0, "Verified personal", "setup")
	expect(t, 1, "enable Codex skill $"+leadSkill, "doctor")
	t.Setenv("WRANGLR_SKILL", "disabled-setup")
	expect(t, 0, "is enabled", "plugin", "install")
	expect(t, 0, "")
	expect(t, 0, "", "fork", fixtureID)
	expect(t, 1, "enable Codex skill $"+setupSkill, "setup")
	t.Setenv("WRANGLR_SKILL", "setup-shadow")
	expect(t, 1, "competing skill shadows "+setupSkill, "setup")
	for _, tc := range []struct{ mode, want string }{
		{"duplicate-setup", "ambiguous Wranglr discovery; install or enable only the intended Lead"},
		{"wrong-setup", "unexpected Wranglr skill path"},
		{"shadow", "ambiguous Wranglr discovery; competing skill shadows " + leadSkill},
		{"mixed", "unexpected Wranglr skill path"},
	} {
		t.Setenv("WRANGLR_SKILL", tc.mode)
		p := fixtureValue(resolvePluginClient(f.root))
		_, err := p.inspect("", true)
		p.anchor.Close()
		if err == nil || err.Error() != tc.want {
			t.Fatalf("%s: got %v, want %s", tc.mode, err, tc.want)
		}
	}
}

func TestPluginMarketplaceIndexKeys(t *testing.T) {
	newFixture(t)
	t.Setenv("WRANGLR_GIT_REF", "plugin-stable")
	market, _ := fixturePluginState()
	fixtureInstalledFiles(os.Getenv("CODEX_HOME"), market, pluginVersion)
	path := filepath.Join(market, marketManifest)
	const valid = `{"name":"wranglr-local","plugins":[{"name":"wranglr","source":{"source":"local","path":"./wranglr"},"category":"Tools"}],"interface":{"displayName":"Tools"}}`
	write(t, path, valid, 0600)
	expect(t, 0, "is enabled", "plugin", "install")
	for _, key := range []string{`"name":"wranglr-local"`, `"plugins"`, `"name":"wranglr"`, `"source":{`, `"source":"local"`, `"path"`} {
		alias := strings.ToUpper(key[:2]) + key[2:]
		for _, replacement := range []string{alias, `"missing` + key[1:]} {
			write(t, path, strings.Replace(valid, key, replacement, 1), 0600)
			expect(t, 1, "invalid wranglr-local marketplace index", "plugin", "install")
		}
	}
	for _, extra := range []string{`"name":"wranglr",`, `"Name":"other",`, `"Source":{},`, `"ſource":{},`} {
		write(t, path, strings.Replace(valid, `"category"`, extra+`"category"`, 1), 0600)
		expect(t, 1, "invalid wranglr-local marketplace index", "plugin", "install")
	}
}

func TestPluginSetupAndDoctorDiagnostics(t *testing.T) {
	f := newFixture(t)
	f.writeCookbook(t, f.p.personal, "", "")
	for _, args := range [][]string{{"doctor"}, {"doctor", "--verbose"}, {"setup"}, {"setup", "--verbose"}} {
		t.Setenv("WRANGLR_SKILL", "")
		t.Setenv("WRANGLR_GIT_REF", "plugin-v2.0.0")
		f.checkCalls(t, args, "", 1, "release pin", pluginListingCalls, "")

		t.Setenv("WRANGLR_GIT_REF", "plugin-stable")
		for _, fault := range []string{"path", "version"} {
			t.Setenv("WRANGLR_LIST_FAULT", fault)
			f.checkCalls(t, args, "", 1, "native installed path or version disagrees", pluginListingCalls, "")
		}
		t.Setenv("WRANGLR_LIST_FAULT", "")
		t.Setenv("WRANGLR_SKILL", "unsafe-reply")
		_, out := f.checkCalls(t, args, "", 1, "Codex skill discovery failed", pluginDiscoveryCalls, "")
		if strings.Contains(out, "PRIVATE_NATIVE") || strings.Contains(out, "Ready to start:") {
			t.Fatal(out)
		}
	}
	t.Setenv("WRANGLR_SKILL", "")
	// Fail only the first discovery after the successful setup preflight.
	pluginInterleave(t, f.base+"/bin/codex", `
if test "$1" = app-server; then
  printf + >> "$CODEX_HOME/discoveries"
  if test "$(cat "$CODEX_HOME/discoveries")" = +++; then
    export WRANGLR_SKILL=unsafe-reply
  fi
fi`)
	_, out := f.checkCalls(t, []string{"setup", "--verbose"}, "", 1, "Codex skill discovery failed",
		slices.Concat(pluginInspectCalls, pluginDiscoveryCalls[1:]), "")
	if strings.Contains(out, "PRIVATE_NATIVE") || strings.Contains(out, "Verification saved.") {
		t.Fatal(out)
	}

	t.Setenv("CODEX_HOME", filepath.Join(f.base, "missing-home"))
	for _, args := range [][]string{{"doctor"}, {"setup"}} {
		_, out := f.checkCalls(t, args, "", 1, homeProblem, nil, "")
		if strings.Contains(out, "install codex") || strings.Contains(out, "upgrade codex") {
			t.Fatal(out)
		}
	}
}
