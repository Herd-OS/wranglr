package main

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"unicode/utf8"
)

var pluginDiscoveryCalls = []string{"--version", "app-server", "rpc:initialize", "rpc:initialized", "rpc:config/read", "rpc:skills/list"}
var pluginListingCalls = append(slices.Clone(pluginDiscoveryCalls), "plugin", "plugin")
var pluginInspectCalls = slices.Concat(pluginListingCalls, pluginDiscoveryCalls[1:])

func handoffCalls(before []string, command string) []string {
	return append(slices.Concat(before, pluginInspectCalls[1:]), command)
}

var leadCalls = handoffCalls(pluginInspectCalls, "--cd")

func fixturePluginHome(t *testing.T, f fixture) {
	t.Helper()
	home := filepath.Join(f.base, "host-codex")
	mkdir(t, home)
	t.Setenv("CODEX_HOME", home)
}

func fixtureSource(market string) pluginSource {
	if os.Getenv("WRANGLR_GIT_REF") != "" {
		if os.Getenv("WRANGLR_LIST_FAULT") == "other-repo" {
			return pluginSource{SourceType: "git", Source: "Other/wranglr"}
		}
		return pluginSource{SourceType: "git", Source: "Herd-OS/wranglr"}
	}
	return pluginSource{SourceType: "local", Source: market}
}

func fixtureInstalledVersion() string {
	if v := os.Getenv("WRANGLR_CACHE_VERSION"); v != "" {
		return v
	}
	return pluginVersion
}

func fixtureInstalledFiles(home, market, version string) {
	cache := filepath.Join(home, "plugins/cache/wranglr-local/wranglr", version)
	if _, err := os.Lstat(filepath.Join(cache, ".codex-plugin", "plugin.json")); !os.IsNotExist(err) {
		return
	}
	put := func(path string, data []byte) {
		fixtureOK(os.MkdirAll(filepath.Dir(path), 0700))
		fixtureOK(os.WriteFile(path, data, 0600))
	}
	if os.Getenv("WRANGLR_FIRST_INSTALL") == "" {
		put(filepath.Join(market, marketManifest), fixtureValue(shippedPlugin.ReadFile("plugins/"+marketManifest)))
		put(filepath.Join(market, pluginManifest), sourcePluginManifest)
	}
	put(filepath.Join(cache, ".codex-plugin/plugin.json"), bytes.Replace(sourcePluginManifest, []byte(pluginVersion), []byte(version), 1))
	put(filepath.Join(cache, compatibilityFile), fixtureValue(shippedPlugin.ReadFile("plugins/wranglr/"+compatibilityFile)))
	for _, name := range []string{"wranglr-setup", "wranglr-lead"} {
		put(filepath.Join(cache, "skills", name, "SKILL.md"), []byte(name))
	}
}

func fixturePluginState() (string, bool) {
	home := os.Getenv("CODEX_HOME")
	if os.Getenv("WRANGLR_GIT_REF") != "" {
		return filepath.Join(home, ".tmp/marketplaces", localMarket), os.Getenv("WRANGLR_AVAILABLE") == ""
	}
	if os.Getenv("WRANGLR_SKILL") == "missing" {
		return "", false
	}
	if os.Getenv("WRANGLR_FIRST_INSTALL") == "" {
		return filepath.Join(home, "source"), true
	}
	market, _ := os.ReadFile(filepath.Join(home, "registration"))
	_, err := os.Stat(filepath.Join(home, "installed"))
	if err == nil && os.Getenv("WRANGLR_FIRST_INSTALL") == "post-registration" {
		return filepath.Join(home, "replacement"), true
	}
	return string(market), err == nil
}

func fixturePluginConfig() {
	market, installed := fixturePluginState()
	plugins, markets := map[string]any{}, map[string]any{}
	if market != "" {
		src := fixtureSource(market)
		cfg := map[string]string{"source": src.Source, "source_type": src.SourceType}
		if ref := os.Getenv("WRANGLR_GIT_REF"); ref != "" && os.Getenv("WRANGLR_LIST_FAULT") != "missing-ref" {
			cfg["ref"] = ref
		}
		if os.Getenv("WRANGLR_LIST_FAULT") == "config" {
			cfg["source"] = "Other/wranglr"
		}
		markets[localMarket] = cfg
	}
	mode := os.Getenv("WRANGLR_FIRST_INSTALL")
	if late, _ := os.ReadFile(filepath.Join(os.Getenv("CODEX_HOME"), "late")); string(late) == "disabled" || string(late) == "explicit" {
		mode = string(late)
	}
	if installed || mode == "disabled" || mode == "explicit" || mode == "competing" && market != "" {
		plugins[pluginID] = map[string]bool{"enabled": mode != "disabled"}
	}
	if os.Getenv("WRANGLR_CONFLICTING_PLUGIN") != "" {
		plugins["wranglr@other"] = map[string]bool{"enabled": true}
	}
	fixtureOK(json.NewEncoder(os.Stdout).Encode(map[string]any{"id": 2, "result": map[string]any{"config": map[string]any{"plugins": plugins, "marketplaces": markets}}}))
}

func fixturePluginCommand(args []string) int {
	home := os.Getenv("CODEX_HOME")
	market, installed := fixturePluginState()
	mode := os.Getenv("WRANGLR_FIRST_INSTALL")
	cache := filepath.Join(home, "plugins/cache/wranglr-local/wranglr", pluginVersion)
	switch {
	case slices.Equal(args, []string{"marketplace", "list", "--json"}):
		if late, _ := os.ReadFile(home + "/late"); string(late) == "registration" {
			market = home + "/external"
		}
		rows := []any{}
		if market != "" {
			entry := map[string]any{"name": localMarket, "root": market, "marketplaceSource": fixtureSource(market)}
			rows = append(rows, entry)
			if mode == "duplicate" {
				rows = append(rows, entry)
			}
		}
		fixtureOK(json.NewEncoder(os.Stdout).Encode(map[string]any{"marketplaces": rows}))
	case slices.Equal(args, []string{"list", "--marketplace", localMarket, "--json"}):
		if boundary := os.Getenv("WRANGLR_LATE_BOUNDARY"); boundary != "" && (market == "") == (boundary == "marketplace") {
			// Count only scoped listings after extraction at the selected write.
			for _, entry := range fixtureValue(os.ReadDir(home)) {
				if entry.IsDir() && strings.HasPrefix(entry.Name(), "wranglr-v"+pluginVersion+"-") {
					path := home + "/staged-listings"
					seen, _ := os.ReadFile(path)
					fixtureOK(os.WriteFile(path, append(seen, '+'), 0600))
				}
			}
		}
		if os.Getenv("WRANGLR_SCOPED_LIST_FAIL") != "" {
			fmt.Println("{}")
			return 0
		}
		rows, available := []any{}, []any{}
		row := map[string]any{"name": "wranglr", "pluginId": pluginID, "marketplaceName": localMarket,
			"version": fixtureInstalledVersion(), "installed": installed, "enabled": installed,
			"source": map[string]string{"source": "local", "path": market + "/wranglr"}, "marketplaceSource": fixtureSource(market)}
		if installed {
			rows = append(rows, row)
			switch os.Getenv("WRANGLR_LIST_FAULT") {
			case "identity":
				row["pluginId"] = "wranglr@other"
			case "duplicate":
				rows = append(rows, row)
			case "disabled":
				row["enabled"] = false
			case "path":
				row["installedPath"] = cache + "/elsewhere"
			case "version":
				row["installedVersion"] = "0.0.9"
			case "catalog":
				row["version"] = pluginVersion
			case "source":
				row["marketplaceSource"] = pluginSource{SourceType: "git", Source: "Other/wranglr"}
			case "inner":
				row["source"] = map[string]string{"source": "local", "path": market + "/other"}
			}
		} else if os.Getenv("WRANGLR_AVAILABLE") != "" {
			available = append(available, row)
		}
		fixtureOK(json.NewEncoder(os.Stdout).Encode(map[string]any{"installed": rows, "available": available}))
	case len(args) == 4 && slices.Equal(args[:3], []string{"marketplace", "add", "--json"}):
		if market != "" || mode == "market-fail" {
			return 1
		}
		market = args[3]
		fixtureOK(os.WriteFile(filepath.Join(home, "registration"), []byte(market), 0600))
		if mode == "tamper" {
			fixtureOK(os.WriteFile(filepath.Join(market, pluginManifest), []byte("{}"), 0600))
		}
		fmt.Printf(`{"marketplaceName":"wranglr-local","installedRoot":%q,"alreadyAdded":false}`+"\n", market)
	case slices.Equal(args, []string{"add", "--json", pluginID}):
		if market == "" || installed || mode == "plugin-fail" {
			return 1
		}
		fixtureOK(os.WriteFile(filepath.Join(home, "installed"), []byte(market), 0600))
		if mode == "post-registration" {
			fixtureOK(os.CopyFS(filepath.Join(home, "replacement"), os.DirFS(market)))
		}
		if mode == "post-contract" {
			fixtureInstalledFiles(home, market, pluginVersion)
			fixtureOK(os.WriteFile(filepath.Join(cache, compatibilityFile), []byte("{}"), 0600))
		}
		fmt.Printf(`{"pluginId":%q,"name":"wranglr","marketplaceName":"wranglr-local","version":%q,"installedPath":%q}`+"\n", pluginID, pluginVersion, cache)
	default:
		panic("unexpected plugin operation " + strings.Join(args, " "))
	}
	return 0
}

type pluginTransport func(*http.Request) (*http.Response, error)

func (fn pluginTransport) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func fixtureRelease(t *testing.T, archive []byte, after func()) *int {
	t.Helper()
	old, version := http.DefaultTransport, cliVersion
	t.Cleanup(func() { http.DefaultTransport, cliVersion = old, version })
	cliVersion = "wranglr " + pluginVersion
	downloads := 0
	tag := "v" + pluginVersion
	name := "wranglr-plugin_" + tag + ".tar.gz"
	prefix := "https://github.com/Herd-OS/wranglr/releases/download/" + tag + "/"
	http.DefaultTransport = pluginTransport(func(r *http.Request) (*http.Response, error) {
		downloads++
		var data []byte
		switch r.URL.String() {
		case prefix + "SHA256SUMS":
			data = fmt.Appendf(nil, "%x  %s\n", sha256.Sum256(archive), name)
		case prefix + name:
			data = archive
			if after != nil {
				after()
			}
		default:
			return nil, fmt.Errorf("unexpected download %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data))}, nil
	})
	return &downloads
}

func TestPluginInstallStates(t *testing.T) {
	archive := pluginFixture(t, nil)
	for _, tc := range []struct {
		mode, message     string
		downloads, writes int
	}{
		{"success", "is enabled", 2, 2},
		{"disabled", "explicitly disabled", 0, 0},
		{"explicit", "partial", 0, 0},
		{"partial", "partial", 0, 0},
		{"cache", "partial", 0, 0},
		{"duplicate", "ambiguous", 0, 0},
		{"wrong-home", "unexpected home", 0, 0},
		{"locked", "lock Codex home", 0, 0},
		{"invalid", "verify Wranglr package", 2, 0},
		{"raced", "before marketplace add", 2, 0},
		{"tamper", "before plugin add", 2, 1},
		{"competing", "before plugin add", 2, 1},
		{"market-fail", "marketplace add", 2, 1},
		{"plugin-fail", "plugin add", 2, 2},
		{"discovery-fail", "verify installed Lead", 2, 2},
		{"wrong-release", "exact requested release", 2, 2},
		{"post-source", "installed plugin source disagrees", 2, 2},
		{"post-registration", "unexpected marketplace registration change", 2, 2},
		{"post-disabled", "Wranglr is disabled", 2, 2},
		{"post-path", "native installed path or version disagrees", 2, 2},
		{"post-contract", "invalid compatibility metadata", 2, 2},
		{"post-setup", "enable Codex skill $" + setupSkill, 2, 2},
		{"post-listing", "verify installed Lead: enable Codex skill $" + leadSkill + " from " + pluginID + ". Inspect effective configuration (retained source ", 2, 2},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			f := newFixture(t)
			fixturePluginHome(t, f)
			home := os.Getenv("CODEX_HOME")
			t.Setenv("WRANGLR_FIRST_INSTALL", tc.mode)
			sentinel := filepath.Join(home, "unrelated")
			write(t, sentinel, "keep", 0600)
			registration := filepath.Join(home, "registration")
			data := archive
			switch tc.mode {
			case "post-source", "post-disabled", "post-path":
				t.Setenv("WRANGLR_LIST_FAULT", strings.TrimPrefix(tc.mode, "post-"))
			case "post-listing":
				pluginInterleave(t, f.base+"/bin/codex", `
if test -f "$CODEX_HOME/installed" && test "$*" = 'plugin list --marketplace wranglr-local --json'; then
  touch "$CODEX_HOME/disable-lead"
fi
if test -f "$CODEX_HOME/disable-lead"; then export WRANGLR_SKILL=disabled-lead; fi`)
			case "post-setup":
				t.Setenv("WRANGLR_SKILL", "disabled-setup")
			case "wrong-release":
				t.Setenv("WRANGLR_CACHE_VERSION", "1.3.5")
			case "duplicate", "partial":
				write(t, registration, home+"/existing", 0600)
			case "cache":
				mkdir(t, filepath.Join(home, "plugins/cache/wranglr-local/wranglr"))
			case "invalid":
				data = []byte("invalid gzip")
			case "locked":
				lock := fixtureValue(os.Open(home))
				defer lock.Close()
				fixtureOK(syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB))
			}
			downloads := fixtureRelease(t, data, func() {
				if tc.mode == "raced" {
					write(t, registration, home+"/external", 0600)
				}
			})
			want := 1
			if tc.mode == "success" {
				want = 0
			}
			expect(t, want, tc.message, "plugin", "install")
			if tc.mode == "success" {
				expect(t, 0, tc.message, "plugin", "install")
				t.Setenv("WRANGLR_SKILL", "old")
				expect(t, 1, "manual upgrade", "plugin", "install")
				t.Setenv("WRANGLR_SKILL", "disabled")
				expect(t, 1, "enable Codex skill", "plugin", "install")
				t.Setenv("WRANGLR_SKILL", "other-marketplace")
				expect(t, 1, "ambiguous", "plugin", "install")
			}
			writes := 0
			for _, call := range fixtureCalls(t, f.codexLog) {
				if slices.Contains(call, "remove") {
					t.Fatalf("unexpected removal %q", call)
				}
				if slices.Contains(call, "add") {
					writes++
				}
			}
			if *downloads != tc.downloads || writes != tc.writes || contents(t, sentinel) != "keep" {
				t.Fatalf("downloads=%d writes=%d", *downloads, writes)
			}
			if tc.mode == "raced" {
				for _, entry := range fixtureValue(os.ReadDir(home)) {
					if entry.IsDir() {
						t.Fatalf("unexpected staging directory %s", entry.Name())
					}
				}
				if contents(t, registration) != home+"/external" {
					t.Fatal("competing registration lost")
				}
			}
			if writes > 0 && tc.mode != "market-fail" {
				if _, err := os.Stat(filepath.Join(contents(t, registration), marketManifest)); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestPluginHomeBinding(t *testing.T) {
	f := newFixture(t)
	fixturePluginHome(t, f)
	home := os.Getenv("CODEX_HOME")
	mkdir(t, home+"/child")
	mkdir(t, f.root+"/sub")
	fixtureOK(os.Symlink(home+"/child", f.root+"/sub/link"))
	t.Chdir(f.root + "/sub")
	for _, raw := range []string{"link/..", f.root + "/sub/link/..", "../../host-codex"} {
		t.Setenv("CODEX_HOME", raw)
		p := fixtureValue(resolvePluginClient(f.root))
		defer p.anchor.Close()
		if p.home != home || !p.explicit {
			t.Fatal(p)
		}
		if err := (cli{}).ensurePlugin(&p, true); err != nil {
			t.Fatal(err)
		}
		if os.Getenv("CODEX_HOME") != raw {
			t.Fatal("changed parent CODEX_HOME")
		}
	}
	for _, raw := range []string{"", "missing/..", " ", "/"} {
		t.Setenv("CODEX_HOME", raw)
		if _, err := resolvePluginClient(f.root); err == nil {
			t.Errorf("accepted ambiguous %q", raw)
		}
	}
	t.Setenv("HOME", f.base)
	fixtureOK(os.Unsetenv("CODEX_HOME"))
	mkdir(t, f.base+"/.codex")
	p := fixtureValue(resolvePluginClient(f.root))
	defer p.anchor.Close()
	if p.explicit || p.home != f.base+"/.codex" {
		t.Fatal(p)
	}
}

func TestPluginArchiveContract(t *testing.T) {
	home := fixtureValue(os.OpenRoot(canonicalTempDir(t)))
	defer home.Close()
	valid := pluginFixture(t, nil)
	name := "wranglr-plugin_v" + pluginVersion + ".tar.gz"
	row := fmt.Sprintf("%x  %s\n", sha256.Sum256(valid), name)
	for _, sum := range []string{"", row + row, row + "bad  " + name, strings.Replace(row, "  ", " *", 1), strings.Repeat("0", 64) + "  " + name} {
		if checkPluginSum([]byte(sum), name, valid) == nil {
			t.Fatal("bad checksum accepted")
		}
	}
	for _, mode := range []string{"path", "symlink", "unknown", "version", "duplicate", "oversized", "market", "skill", "contract", "malformed-contract"} {
		t.Run(mode, func(t *testing.T) {
			data := pluginFixture(t, func(h *tar.Header, b []byte) []byte {
				if h.Name == "wranglr/"+compatibilityFile {
					switch mode {
					case "contract":
						return []byte(`{"contract":"wranglr-cli-skills-v999999998"}`)
					case "malformed-contract":
						return []byte("{}")
					}
				}
				if h.Name == marketManifest && mode == "market" {
					return bytes.Replace(b, []byte("./wranglr"), []byte("../other"), 1)
				}
				if strings.HasSuffix(h.Name, "/SKILL.md") && mode == "skill" {
					return []byte("modified")
				}
				if h.Name == pluginManifest {
					switch mode {
					case "path":
						h.Name = "../escape"
					case "symlink":
						h.Typeflag = tar.TypeSymlink
						h.Linkname = "outside"
						return nil
					case "unknown":
						return bytes.Replace(b, []byte("{"), []byte(`{"hooks":{},`), 1)
					case "duplicate":
						return bytes.Replace(b, []byte("{"), []byte(`{"name":"wranglr",`), 1)
					case "version":
						return bytes.Replace(b, []byte(pluginVersion), []byte("2.0.0"), 1)
					case "oversized":
						return append(b, bytes.Repeat([]byte(" "), manifestLimit)...)
					}
				}
				return b
			})
			if _, err := extractPlugin(home, bytes.NewReader(data)); err == nil {
				t.Fatal("accepted invalid archive")
			}
		})
	}
	stage := fixtureValue(extractPlugin(home, bytes.NewReader(valid)))
	fixtureOK(stage.verify())
	fixtureOK(os.Rename(stage.path, stage.path+".real"))
	fixtureOK(os.Symlink(stage.path+".real", stage.path))
	if stage.verify() == nil {
		t.Fatal("accepted substituted path")
	}
}

// Insert an interleaving into a fixture executable before its normal dispatch.
func pluginInterleave(t *testing.T, path, action string) {
	t.Helper()
	write(t, path, "#!/bin/sh\nset -e\n"+action+"\n"+contents(t, path), 0700)
}

func TestPluginInspectionUsesLocalMarketplace(t *testing.T) {
	f := newFixture(t)
	fixturePluginHome(t, f)
	f.writeCookbook(t, f.p.personal, "", "")
	t.Setenv("WRANGLR_SELECTION", "personal")
	expect(t, 0, "Verified personal", "setup")
	fixtureRelease(t, nil, func() { t.Fatal("unexpected release download") })
	pluginInterleave(t, f.base+"/bin/codex", `if test "$*" = 'plugin list --json'; then
  echo 'remote plugin list is unavailable' >&2
  exit 1
fi`)
	f.checkCalls(t, nil, "", 0, "", leadCalls, f.p.personal, "readiness")
	f.checkCalls(t, []string{"plugin", "install"}, "", 0, "is enabled", pluginInspectCalls, "")

	t.Setenv("WRANGLR_CONFLICTING_PLUGIN", "1")
	f.checkCalls(t, nil, "", 1, "conflicting Wranglr plugin", pluginListingCalls, "")
	t.Setenv("WRANGLR_CONFLICTING_PLUGIN", "")
	t.Setenv("WRANGLR_SCOPED_LIST_FAIL", "1")
	f.checkCalls(t, nil, "", 1, "incomplete native plugin listing", pluginListingCalls, "")
	f.checkCalls(t, []string{"plugin", "install"}, "", 1, "incomplete native plugin listing", pluginListingCalls, "")

	p, err := resolvePluginClient(f.root)
	fixtureOK(err)
	defer p.anchor.Close()
	message := p.recovery(pluginStep("codex plugin list", context.DeadlineExceeded)).Error()
	if !strings.Contains(message, "Codex did not respond in time") || strings.Contains(message, "manual install") {
		t.Fatal(message)
	}
}

func TestPluginAddInterleaving(t *testing.T) {
	for _, boundary := range []string{"marketplace", "plugin"} {
		for _, change := range []string{"disabled", "registration"} {
			t.Run(boundary+"/"+change, func(t *testing.T) {
				f := newFixture(t)
				fixturePluginHome(t, f)
				home := os.Getenv("CODEX_HOME")
				t.Setenv("WRANGLR_FIRST_INSTALL", "success")
				registration := home + "/registration"
				action := `printf disabled >"$CODEX_HOME/disabled"`
				if change == "registration" {
					action = `printf '%s' "$CODEX_HOME/external" >"$CODEX_HOME/registration"`
				}
				condition := `! test -f "$CODEX_HOME/registration"`
				if boundary == "plugin" {
					condition = `test -f "$CODEX_HOME/registration"`
				}
				// The listing follows config/read and marketplace list. Inject
				// once, after staging, while the earlier snapshots still agree.
				pluginInterleave(t, f.base+"/bin/codex", `
if test "$*" = 'plugin list --marketplace wranglr-local --json' && test -d "$CODEX_HOME"/wranglr-v*-* && `+condition+`; then
  `+action+`
fi
if test -f "$CODEX_HOME/disabled"; then export WRANGLR_FIRST_INSTALL=disabled; fi`)
				fixtureRelease(t, pluginFixture(t, nil), nil)
				expect(t, 1, "before "+boundary+" add", "plugin", "install")
				var adds []string
				for _, call := range fixtureCalls(t, f.codexLog) {
					if slices.Contains(call, "add") {
						adds = append(adds, call[1])
					}
				}
				if boundary == "marketplace" && len(adds) != 0 || boundary == "plugin" && !slices.Equal(adds, []string{"marketplace"}) {
					t.Fatal(adds)
				}
				if change == "registration" {
					if contents(t, registration) != home+"/external" {
						t.Fatal("external registration lost")
					}
				} else {
					if contents(t, home+"/disabled") != "disabled" {
						t.Fatal("external disablement lost")
					}
					if boundary == "plugin" {
						fixtureValue(os.Stat(filepath.Join(contents(t, registration), marketManifest)))
					} else if _, err := os.Lstat(registration); !os.IsNotExist(err) {
						t.Fatal("unexpected registration", err)
					}
				}
			})
		}
	}
}

func TestPluginDefaultHome(t *testing.T) {
	for _, entry := range []string{"install", "bare"} {
		for _, change := range []string{"stable", "retarget", "replace", "recreate"} {
			t.Run(entry+"/"+change, func(t *testing.T) {
				f := newFixture(t)
				fixturePluginHome(t, f)
				home := os.Getenv("CODEX_HOME")
				t.Setenv("HOME", f.base)
				fixtureOK(os.Symlink(home, f.base+"/.codex"))
				fixtureOK(os.Unsetenv("CODEX_HOME"))
				other := f.base + "/other"
				mkdir(t, other)
				action := ""
				switch change {
				case "retarget":
					action = `rm "$HOME/.codex" && ln -s "$HOME/other" "$HOME/.codex"`
				case "recreate":
					// On Linux, prove the installer still holds the old inode, even
					// on filesystems that would not immediately reuse its number.
					action = `if test -d /proc/$PPID/fd; then
  held=no
  for fd in /proc/$PPID/fd/*; do
    if test "$fd" -ef "$HOME/host-codex"; then held=yes; break; fi
  done
  test "$held" = yes || exit 98
fi
rm -rf "$HOME/host-codex/plugins" "$HOME/host-codex/source"
rmdir "$HOME/host-codex" && mkdir "$HOME/host-codex"`
				case "replace":
					action = `mv "$HOME/host-codex" "$HOME/held" && mkdir "$HOME/host-codex"`
				}
				if entry == "bare" {
					f.writeCookbook(t, f.p.personal, "", "")
					if action != "" {
						// Readiness runs after discovery and before the Lead handoff.
						pluginInterleave(t, f.p.personal+"/recipe", `if test "$1" = readiness && test -f "$HOME/armed"; then `+action+`; fi`)
					}
					t.Setenv("WRANGLR_SELECTION", "personal")
					expect(t, 0, "Verified personal", "setup")
					write(t, f.base+"/armed", "", 0600)
				} else if action != "" {
					// Replace the selected directory before opening the install lock.
					pluginInterleave(t, f.base+"/bin/codex", `if test "$*" = 'plugin list --marketplace wranglr-local --json'; then `+action+`; fi`)
				}
				// Require every child, including version and launch, to see the
				// selected physical directory even with CODEX_HOME unset.
				pluginInterleave(t, f.base+"/bin/codex", `test "$CODEX_HOME" = "$HOME/host-codex" || exit 97`)
				downloads := fixtureRelease(t, pluginFixture(t, nil), nil)
				if entry == "bare" {
					if change == "stable" {
						f.checkCalls(t, nil, "", 0, "", leadCalls, f.p.personal, "readiness")
					} else {
						_, out := f.checkCalls(t, nil, "", 1, "Codex home changed", pluginInspectCalls, f.p.personal, "readiness")
						checkDriftGuidance(t, out, f.base+"/.codex", "Lead handoff")
						if strings.Contains(out, home) || strings.Contains(out, other) {
							t.Fatal(out)
						}
					}
				} else {
					t.Setenv("WRANGLR_FIRST_INSTALL", "success")
					if change == "stable" {
						expect(t, 0, "is enabled", "plugin", "install")
						f.checkCalls(t, []string{"plugin", "install"}, "", 0, "is enabled", pluginInspectCalls, "")
						if *downloads != 2 || !strings.HasPrefix(contents(t, home+"/installed"), home+"/") {
							t.Fatal("unexpected install in default home")
						}
					} else {
						_, out := f.checkCalls(t, []string{"plugin", "install"}, "", 1, "Codex home changed", pluginListingCalls, "")
						checkDriftGuidance(t, out, f.base+"/.codex", "inspect Wranglr plugin")
						if *downloads != 0 {
							t.Fatal("download after home changed")
						}
						for _, call := range fixtureCalls(t, f.codexLog) {
							if slices.Contains(call, "add") {
								t.Fatal(call)
							}
						}
					}
				}
				if _, ok := os.LookupEnv("CODEX_HOME"); ok {
					t.Fatal("changed parent environment")
				}
				if len(fixtureValue(os.ReadDir(other))) != 0 || (change == "replace" || change == "recreate") && len(fixtureValue(os.ReadDir(home))) != 0 {
					t.Fatal("wrote to replacement home")
				}
			})
		}
	}
}

func TestPluginHomeChangedDuringFetch(t *testing.T) {
	f := newFixture(t)
	fixturePluginHome(t, f)
	home := os.Getenv("CODEX_HOME")
	t.Setenv("WRANGLR_FIRST_INSTALL", "success")
	fixtureRelease(t, pluginFixture(t, nil), func() {
		fixtureOK(os.Rename(home, home+".locked"))
		mkdir(t, home)
	})
	f.checkCalls(t, []string{"plugin", "install"}, "", 1, "Codex home changed", pluginInspectCalls, "")
	for _, dir := range []string{home, home + ".locked"} {
		if len(fixtureValue(os.ReadDir(dir))) != 0 {
			t.Fatalf("staged after replacing %s", dir)
		}
	}
}

func TestPluginDanglingDefault(t *testing.T) {
	f := newFixture(t)
	t.Setenv("HOME", f.base)
	t.Setenv("CODEX_HOME", "")
	fixtureOK(os.Unsetenv("CODEX_HOME"))
	fixtureOK(os.Symlink("missing", f.base+"/.codex"))
	if _, err := resolvePluginClient(f.root); err == nil || strings.Contains(err.Error(), "initialize") {
		t.Fatal("treated dangling default as a usable or absent home", err)
	}
}

func TestPluginHomeReplacedAfterDiscovery(t *testing.T) {
	for _, entry := range []string{"install", "bare"} {
		t.Run(entry, func(t *testing.T) {
			f := newFixture(t)
			fixturePluginHome(t, f)
			home := os.Getenv("CODEX_HOME")
			args := []string{"plugin", "install"}
			if entry == "bare" {
				f.writeCookbook(t, f.p.personal, "", "")
				t.Setenv("WRANGLR_SELECTION", "personal")
				expect(t, 0, "Verified personal", "setup")
				args = nil
			} else {
				t.Setenv("WRANGLR_FIRST_INSTALL", "success")
			}
			selection := f.base + "/selected"
			fixtureOK(os.Symlink(home, selection))
			t.Setenv("CODEX_HOME", selection)
			t.Setenv("WRANGLR_LATE_CHANGE", "replace-home")
			downloads := fixtureRelease(t, pluginFixture(t, nil), nil)
			_, out := f.checkCalls(t, args, "", 1, "Codex home changed", pluginDiscoveryCalls, "")
			fixtureValue(os.Stat(home + ".held"))
			checkDriftGuidance(t, out, selection, "codex plugin marketplace list")
			if strings.Contains(out, home) || *downloads != 0 || len(fixtureValue(os.ReadDir(home))) != 0 {
				t.Fatal("used replacement home", out)
			}
		})
	}
}

// Change config or registration during the penultimate skills/list, or
// expose a competing Lead only in the final response before the write.
func fixtureLatePluginChange(skills *[]map[string]any) {
	change := os.Getenv("WRANGLR_LATE_CHANGE")
	if change == "" {
		return
	}
	home := os.Getenv("CODEX_HOME")
	if change == "replace-home" {
		fixtureOK(os.Rename(home, home+".held"))
		fixtureOK(os.Mkdir(home, 0700))
		return
	}
	seen, _ := os.ReadFile(home + "/staged-listings")
	if change == "shadow" {
		if string(seen) != "+++" {
			return
		}
		*skills = append(*skills, map[string]any{"name": "other:wranglr-lead", "pluginId": "other@tools", "enabled": true, "path": home + "/other/SKILL.md"})
	} else if string(seen) != "++" {
		return
	}
	fixtureOK(os.WriteFile(home+"/late", []byte(change), 0600))
}

func TestPluginLateAddInterleaving(t *testing.T) {
	for _, boundary := range []string{"marketplace", "plugin"} {
		for _, change := range []string{"disabled", "explicit", "registration", "shadow"} {
			t.Run(boundary+"/"+change, func(t *testing.T) {
				f := newFixture(t)
				fixturePluginHome(t, f)
				home := os.Getenv("CODEX_HOME")
				t.Setenv("WRANGLR_FIRST_INSTALL", "success")
				t.Setenv("WRANGLR_LATE_BOUNDARY", boundary)
				t.Setenv("WRANGLR_LATE_CHANGE", change)
				fixtureRelease(t, pluginFixture(t, nil), nil)
				want := "before " + boundary + " add: "
				switch change {
				case "shadow":
					want += "ambiguous Wranglr discovery; competing skill shadows " + leadSkill
				case "disabled":
					want += "Wranglr explicitly disabled; set enabled = true only if intended"
				case "explicit":
					want += "partial Wranglr state: inspect " + pluginID + " and $" + leadSkill + " before manual recovery"
				case "registration":
					want += "Wranglr registration or installation changed"
				}
				expect(t, 1, want+" (retained source ", "plugin", "install")
				if contents(t, home+"/staged-listings") != "+++" {
					t.Fatal("did not reach the last staged listing")
				}
				if _, err := os.Lstat(home + "/installed"); !os.IsNotExist(err) {
					t.Fatal("unexpected installation", err)
				}
				if contents(t, home+"/late") != change {
					t.Fatal("lost external change")
				}
				var adds []string
				calls := fixtureCalls(t, f.codexLog)
				if change == "shadow" {
					var tail []string
					for _, call := range calls[len(calls)-len(pluginDiscoveryCalls):] {
						tail = append(tail, call[0])
					}
					if !slices.Equal(tail, append([]string{"plugin"}, pluginDiscoveryCalls[1:]...)) {
						t.Fatal("expected final listing and full discovery", tail)
					}
				}
				for _, call := range calls {
					if slices.Contains(call, "add") {
						adds = append(adds, call[1])
					}
				}
				if boundary == "marketplace" {
					if _, err := os.Lstat(home + "/registration"); !os.IsNotExist(err) || len(adds) != 0 {
						t.Fatal(adds, err)
					}
				} else {
					if !slices.Equal(adds, []string{"marketplace"}) {
						t.Fatal(adds)
					}
					fixtureValue(os.Stat(filepath.Join(contents(t, home+"/registration"), marketManifest)))
				}
			})
		}
	}
}

type pluginReadFunc func([]byte) (int, error)

func (read pluginReadFunc) Read(b []byte) (int, error) { return read(b) }

func TestPluginHomeReplacedDuringExtraction(t *testing.T) {
	f := newFixture(t)
	fixturePluginHome(t, f)
	selection := f.base + "/selected"
	fixtureOK(os.Symlink(os.Getenv("CODEX_HOME"), selection))
	t.Setenv("CODEX_HOME", selection)
	p := fixtureValue(resolvePluginClient(f.root))
	defer p.anchor.Close()
	archive := bytes.NewReader(pluginFixture(t, nil))
	swapped := false
	err := p.stageAndAdd(pluginReadFunc(func(b []byte) (int, error) {
		if !swapped {
			fixtureOK(os.Rename(p.home, p.home+".held"))
			mkdir(t, p.home)
			swapped = true
		}
		return archive.Read(b)
	}))
	if err == nil {
		t.Fatal("accepted changed home")
	}
	message := p.recovery(err).Error()
	checkDriftGuidance(t, message, selection, "before marketplace add")
	if strings.Contains(message, p.home) {
		t.Fatal(message)
	}
	if len(fixtureValue(os.ReadDir(p.home))) != 0 || len(fixtureCalls(t, f.codexLog)) != 0 {
		t.Fatal("used replacement home")
	}
	stages := fixtureValue(os.ReadDir(p.home + ".held"))
	if len(stages) != 1 {
		t.Fatal("expected one isolated stage", stages)
	}
	fixtureValue(os.Stat(filepath.Join(p.home+".held", stages[0].Name(), marketManifest)))
}

func checkDriftGuidance(t *testing.T, out, selection, step string) {
	t.Helper()
	for _, want := range []string{step, "Codex home changed", "Original Codex home selection: " + selection + ". Verify the original Codex home before manual recovery."} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
	if strings.Count(out, selection) != 1 || strings.Contains(out, "CODEX_HOME=") || strings.Contains(out, "Inspect 'codex") || strings.Contains(out, "retained source") {
		t.Fatalf("directed recovery to unverified home: %q", out)
	}
}

func TestPluginHomeDisplay(t *testing.T) {
	f := newFixture(t)
	home := f.base + "/$dollar `tick` 'single' \"double\"\n\tend"
	display := f.base + "/$dollar `tick` 'single' \"double\"\\n\\tend"
	t.Setenv("CODEX_HOME", home)
	check := func(step string) string {
		t.Helper()
		status, out := invoke("", "plugin", "install")
		if status != 1 || !strings.Contains(out, step) || !strings.Contains(out, display) ||
			strings.ContainsAny(strings.TrimSuffix(out, "\n"), "\n\t") || strings.Contains(out, "CODEX_HOME=") || strings.Contains(out, "--json "+f.base) {
			t.Fatalf("%s: status %d output %q", step, status, out)
		}
		return out
	}
	missing := check("Run Codex once to initialize")
	if strings.Count(missing, f.base) != 1 || !strings.Contains(missing, "Codex home "+display+" does not exist.") {
		t.Fatalf("unexpected missing-home guidance in %q", missing)
	}
	mkdir(t, home)
	t.Setenv("WRANGLR_FIRST_INSTALL", "market-fail")
	fixtureRelease(t, pluginFixture(t, nil), nil)
	out := check("codex plugin marketplace add")
	if strings.Count(out, f.base) != 2 || !strings.Contains(out, "Intended Codex home: "+display+".") ||
		!strings.Contains(out, "retained source "+display+"/wranglr-v") {
		t.Fatalf("missing display-only source in %q", out)
	}
	t.Setenv("WRANGLR_LATE_CHANGE", "replace-home")
	checkDriftGuidance(t, check("Codex home changed"), display, "codex plugin marketplace list")
}

func TestPluginVersionFailureWithHomeDrift(t *testing.T) {
	f := newFixture(t)
	fixturePluginHome(t, f)
	home := os.Getenv("CODEX_HOME")
	selection := f.base + "/original"
	fixtureOK(os.Symlink(home, selection))
	t.Setenv("CODEX_HOME", selection)
	pluginInterleave(t, f.base+"/bin/codex", `if test "$1" = --version; then
		mv "$CODEX_HOME" "$CODEX_HOME.held"
		mkdir "$CODEX_HOME"
		exit 42
	fi`)
	status, out := invoke("", "plugin", "install")
	checkDriftGuidance(t, out, selection, "check Codex version")
	want := "check Codex version: Codex home changed or could not be verified. Original Codex home selection: " + selection + ". Verify the original Codex home before manual recovery.\n"
	if status != 1 || out != want || len(fixtureValue(os.ReadDir(home))) != 0 {
		t.Fatalf("unexpected version failure after replacement: status %d output %q", status, out)
	}
}

func TestPluginDistinctHomeSpellings(t *testing.T) {
	f := newFixture(t)
	pluginInterleave(t, f.base+"/bin/codex", `if test "$1" = --version; then exit 42; fi`)
	for _, tc := range []struct{ name, raw, display string }{
		{"literal backslash", `a\nb`, `a\\nb`},
		{"newline", "a\nb", `a\nb`},
		{"escape", "a\x1bb", `a\x1bb`},
		{"literal byte escape", `a\xffb`, `a\\xffb`},
		{"invalid ff", "a\xffb", `a\xffb`},
		{"invalid fe", "a\xfeb", `a\xfeb`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prefix := f.base + "/$HOME $(echo ok) `tick` 'single' \"double\" "
			home, display := prefix+tc.raw, prefix+tc.display
			if err := os.Mkdir(home, 0700); err != nil {
				if !utf8.ValidString(tc.raw) && (errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.EILSEQ)) {
					t.Skip("filesystem requires valid UTF-8")
				}
				t.Fatal(err)
			}
			t.Setenv("CODEX_HOME", home)
			status, out := invoke("", "plugin", "install")
			if status != 1 || !strings.Contains(out, "check Codex version:") || !strings.Contains(out, "exit status 42. Intended Codex home: "+display+". Inspect ") ||
				strings.Count(out, f.base) != 1 || strings.Contains(out, "CODEX_HOME=") || strings.ContainsAny(strings.TrimSuffix(out, "\n"), "\n\r\x1b") {
				t.Fatalf("unexpected version failure: status %d output %q", status, out)
			}
		})
	}
}
