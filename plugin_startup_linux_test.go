package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestPluginStartupConsent(t *testing.T) {
	f := newFixture(t)
	fixturePluginHome(t, f)
	f.writeCookbook(t, f.p.personal, "", "")
	t.Setenv("WRANGLR_SELECTION", "personal")
	expect(t, 0, "Verified personal", "setup")
	unsetTemp(t)
	scratch := filepath.Join(os.Getenv("XDG_STATE_HOME"), "wranglr", "tmp")
	if err := os.Remove(scratch); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	home := os.Getenv("CODEX_HOME")
	for _, dir := range []string{"plugins", "source"} {
		fixtureOK(os.RemoveAll(filepath.Join(home, dir)))
	}
	mkdir(t, filepath.Join(home, "child"))
	mkdir(t, filepath.Join(f.root, "sub"))
	t.Chdir(filepath.Join(f.root, "sub"))
	fixtureOK(os.Symlink(home+"/child", "link"))
	t.Setenv("CODEX_HOME", "link/..")
	t.Setenv("WRANGLR_FIRST_INSTALL", "success")
	downloads := fixtureRelease(t, pluginFixture(t, nil), nil)
	unchanged := func() {
		t.Helper()
		if _, err := os.Lstat(scratch); !os.IsNotExist(err) {
			t.Fatalf("scratch before consent: %v", err)
		}
		if *downloads != 0 || len(fixtureValue(os.ReadDir(home))) != 1 {
			t.Fatal("plugin state changed before consent")
		}
		for _, call := range fixtureCalls(t, f.codexLog) {
			if slices.Contains(call, "add") {
				t.Fatalf("unexpected native add %q", call)
			}
		}
	}
	f.checkCalls(t, nil, "yes\n", 1, "wranglr plugin install", pluginInspectCalls, "")
	unchanged()
	t.Setenv("WRANGLR_SKILL", "other-marketplace")
	t.Setenv("WRANGLR_FIRST_INSTALL", "")
	f.checkCalls(t, nil, "", 1, "ambiguous", pluginDiscoveryCalls, "")
	unchanged()
	t.Setenv("WRANGLR_SKILL", "")
	t.Setenv("WRANGLR_FIRST_INSTALL", "success")
	exercisePluginConsent(t, scratch, home, downloads, unchanged)
}

func TestPluginMissingHome(t *testing.T) {
	f := newFixture(t)
	fixturePluginHome(t, f)
	f.writeCookbook(t, f.p.personal, "", "")
	t.Setenv("WRANGLR_SELECTION", "personal")
	expect(t, 0, "Verified personal", "setup")
	unsetTemp(t)
	scratch := filepath.Join(os.Getenv("XDG_STATE_HOME"), "wranglr", "tmp")
	if err := os.Remove(scratch); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	parent := filepath.Join(f.base, "empty")
	mkdir(t, parent)
	t.Setenv("HOME", parent)
	downloads := fixtureRelease(t, pluginFixture(t, nil), nil)
	before := len(fixtureCalls(t, f.codexLog))
	for _, selection := range []string{"default", "explicit"} {
		t.Run(selection, func(t *testing.T) {
			home := parent + "/.codex"
			if selection == "default" {
				t.Setenv("CODEX_HOME", "")
				fixtureOK(os.Unsetenv("CODEX_HOME"))
			} else {
				home = parent + "/missing"
				t.Setenv("CODEX_HOME", home)
			}
			check := func(code int, out string) {
				t.Helper()
				if code != 1 || !strings.Contains(out, "Run Codex once to initialize") || !strings.Contains(out, "retry wranglr plugin install") || strings.Contains(out, "[y/N]") {
					t.Fatal(code, out)
				}
				for _, path := range []string{home, scratch} {
					if _, err := os.Lstat(path); !os.IsNotExist(err) {
						t.Fatalf("unexpected %s: %v", path, err)
					}
				}
				if len(fixtureValue(os.ReadDir(parent))) != 0 {
					t.Fatal("unexpected writes beside missing home")
				}
				if *downloads != 0 || len(fixtureCalls(t, f.codexLog)) != before {
					t.Fatal("native call or download with missing home")
				}
			}
			check(invoke("", "plugin", "install"))
			check(invoke("yes\n"))
			master, terminal := pluginTerminal(t, false)
			_, err := fmt.Fprintln(master, "yes")
			fixtureOK(err)
			var output bytes.Buffer
			code := (cli{in: terminal, out: &output, err: &output}).run(nil)
			check(code, output.String())
		})
	}
}

func pluginTerminal(t *testing.T, required bool) (*os.File, *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		if required {
			t.Fatalf("no pseudo-terminal: %v", err)
		}
		t.Skipf("no pseudo-terminal: %v", err)
	}
	t.Cleanup(func() { master.Close() })
	fixtureOK(unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0))
	id := fixtureValue(unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN))
	terminal := fixtureValue(os.OpenFile(fmt.Sprintf("/dev/pts/%d", id), os.O_RDWR|unix.O_NOCTTY, 0))
	t.Cleanup(func() { terminal.Close() })
	return master, terminal
}

func exercisePluginConsent(t *testing.T, scratch, home string, downloads *int, unchanged func()) {
	t.Helper()
	master, terminal := pluginTerminal(t, false)
	for _, answer := range []string{"no", "yes"} {
		var output bytes.Buffer
		_, err := fmt.Fprintln(master, answer)
		fixtureOK(err)
		code := (cli{in: terminal, out: &output, err: &output}).run(nil)
		if !strings.Contains(output.String(), "[y/N]") {
			t.Fatal(output.String())
		}
		if answer == "no" {
			unchanged()
			if code != 1 {
				t.Fatal("decline changed state", output.String())
			}
		} else if code != 0 || !fixtureValue(os.Stat(scratch)).IsDir() || *downloads != 2 || !strings.HasPrefix(contents(t, home+"/installed"), home+"/") {
			t.Fatal("affirmative startup", output.String())
		}
	}
}
