package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func unsetTemp(t *testing.T) {
	t.Helper()
	t.Setenv("TMPDIR", "")
	fixtureOK(os.Unsetenv("TMPDIR"))
}

func requireEmptyScratch(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("scratch %q: %v %v", dir, entries, err)
	}
}

func TestHostScratchLaunch(t *testing.T) {
	f := newFixture(t)
	unsetTemp(t)
	t.Setenv("WRANGLR_SELECTION", "repository")
	repo := filepath.Join(f.root, ".wranglr")
	f.writeCookbook(t, repo, "", "")
	dir := filepath.Join(os.Getenv("XDG_STATE_HOME"), "wranglr", "tmp")
	for _, file := range []string{filepath.Join(f.base, "bin", "codex"), filepath.Join(repo, "recipe")} {
		write(t, file, "#!/bin/sh\ntest \"$TMPDIR\" = "+shellArg(dir)+" || exit 91\n"+contents(t, file), 0700)
	}
	expect(t, 0, "Verified repository", "setup")
	expect(t, 0, "Recipe readiness: passed", "doctor")
	expect(t, 0, "")
	expect(t, 0, "", "fork", fixtureID)
	requireEmptyScratch(t, dir)
	fixtureOK(os.Chmod(dir, 0755))
	for _, args := range [][]string{{"setup"}, {"doctor"}, {}} {
		code, out := invoke("", args...)
		if code == 0 || !strings.Contains(out, dir) || !strings.Contains(out, "permission") || strings.Contains(out, setupRequired) {
			t.Fatal(args, code, out)
		}
	}
	if fixtureValue(os.Stat(dir)).Mode().Perm() != 0755 {
		t.Fatal("unsafe directory changed")
	}
	requireEmptyScratch(t, dir)
	t.Setenv("HOME", f.base)
	t.Setenv("XDG_STATE_HOME", "relative")
	if got := fixtureValue(hostScratch()); got != filepath.Join(f.base, ".local/state/wranglr/tmp") {
		t.Fatal(got)
	}
}

func TestHostScratchReuse(t *testing.T) {
	for _, replace := range []bool{false, true} {
		t.Run(map[bool]string{true: "symlink", false: "permissions"}[replace], func(t *testing.T) {
			f := newFixture(t)
			unsetTemp(t)
			restore := fixtureValue(exportScratch())
			defer restore()
			dir := os.Getenv("TMPDIR")
			if replace {
				fixtureOK(os.Remove(dir))
				fixtureOK(os.Symlink(f.base, dir))
			} else {
				fixtureOK(os.Chmod(dir, 0755))
			}
			if _, err := hostTempFile("later-"); !errors.Is(err, errScratch) {
				t.Fatal(err)
			}
			child := exec.Command(f.tool, "fixture-cli", "doctor")
			child.Dir = f.base
			if out, err := child.CombinedOutput(); err == nil || !bytes.Contains(out, []byte(dir)) || !bytes.Contains(out, []byte("host scratch")) {
				t.Fatal(string(out), err)
			}
		})
	}
}

func TestHostScratchOverride(t *testing.T) {
	f := newFixture(t)
	dir := filepath.Join(f.base, "actual")
	mkdir(t, filepath.Join(dir, "child"))
	fixtureOK(os.Chmod(dir, 0755))
	fixtureOK(os.Symlink(filepath.Join(dir, "child"), "link"))
	f.writeCookbook(t, f.p.personal, "", "")
	entry := filepath.Join(f.p.personal, "recipe")
	write(t, entry, "#!/bin/sh\ntest \"$TMPDIR\" = "+shellArg(dir)+" || exit 92\n"+contents(t, entry), 0700)
	book := fixtureValue(f.p.loadCookbook("personal"))
	for _, prefix := range []string{"", f.root + "/"} {
		t.Setenv("TMPDIR", prefix+"link/..")
		fixtureOK(book.ready(f.root))
		t.Setenv("TMPDIR", prefix+"missing/..")
		if err := book.ready(f.root); !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), "missing/..") {
			t.Fatal(err)
		}
	}
	fixtureOK(os.Remove(filepath.Join(dir, "child")))
	requireEmptyScratch(t, dir)
	if fixtureValue(os.Stat(dir)).Mode().Perm() != 0755 {
		t.Fatal("override mode changed")
	}
	t.Setenv("TMPDIR", dir)
	write(t, entry, "#!/missing/recipe/interpreter\n", 0700)
	book = fixtureValue(f.p.loadCookbook("personal"))
	if err := book.ready(f.root); !errors.Is(err, os.ErrNotExist) || !errors.Is(err, errScratch) || !strings.Contains(err.Error(), dir+"/wranglr-recipe-") {
		t.Fatal(err)
	}
	requireEmptyScratch(t, dir)
	root := fixtureValue(os.OpenRoot(book.Dir))
	defer root.Close()
	for _, identity := range book.Files {
		if identity.Path == "recipe" {
			identity.SHA256 = strings.Repeat("0", 64)
			for _, managed := range []bool{false, true} {
				if _, _, err := pinExecutable(t.Context(), root, identity, managed); err == nil || errors.Is(err, errScratch) {
					t.Fatal(err)
				}
				requireEmptyScratch(t, dir)
			}
			return
		}
	}
	t.Fatal("recipe absent")
}

func TestHostScratchGitHelpers(t *testing.T) {
	f, brief := readinessFixture(t, "2", "success")
	dir := filepath.Join(f.base, "selected")
	mkdir(t, dir)
	t.Setenv("TMPDIR", dir)
	gitPath := fixtureValue(exec.LookPath("git"))
	log := filepath.Join(f.base, "scratch-used")
	write(t, filepath.Join(f.base, "bin", "git"), `#!/bin/sh
for path in "$TMPDIR"/base-*.pack "$TMPDIR"/verify-bundle-*; do
 if test -e "$path"; then echo "$path" >>`+shellArg(log)+`; fi
done
exec `+shellArg(gitPath)+` "$@"
`, 0700)
	a := approveReadiness(t, brief, 8)
	fixtureOK(a.createJobBundle(filepath.Join(f.base, "test.bundle")))
	for _, pattern := range []string{"base-", "verify-bundle-"} {
		if !strings.Contains(contents(t, log), dir+"/"+pattern) {
			t.Fatal(pattern)
		}
	}
	requireEmptyScratch(t, dir)
}

func TestHostScratchManaged(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("Managed Compose requires Linux amd64")
	}
	f, _ := managedPlanningFixture(t)
	t.Chdir(f.root)
	_, book, err := f.p.verified()
	fixtureOK(err)
	dir := filepath.Join(f.base, "override")
	mkdir(t, dir)
	fixtureOK(os.Chmod(dir, 0755))
	t.Setenv("TMPDIR", "../override")
	docker := filepath.Join(f.base, "bin", "docker")
	log := filepath.Join(f.base, "observed-client")
	write(t, docker, "#!/bin/sh\nprintf '%s %s\\n' \"$TMPDIR\" \"$HOME\" >>"+shellArg(log)+"\n"+contents(t, docker), 0700)
	expect(t, 0, "Recipe readiness: passed", "doctor")
	raw := fixtureValue(os.ReadFile(filepath.Join(book.Dir, composeSettingsFile)))
	restore := fixtureValue(exportScratch())
	fixtureOK(checkReviewedComposeBoundary(t.Context(), f.base, raw, ""))
	restore()
	for _, prefix := range []string{"wranglr-compose-client-", "compose-boundary-"} {
		if !strings.Contains(contents(t, log), dir+" "+dir+"/"+prefix) {
			t.Fatal(contents(t, log))
		}
	}
	requireEmptyScratch(t, dir)
	fault := filepath.Join(book.Dir, "fixture-scratch-failure")
	for _, kind := range []string{"replace", "permissions"} {
		operation, cause := "stat", "not a directory"
		if kind == "permissions" {
			unsetTemp(t)
			dir = filepath.Join(os.Getenv("XDG_STATE_HOME"), "wranglr", "tmp")
			operation, cause = "inspect", "permissions"
		}
		write(t, fault, kind+"\n"+dir, 0600)
		for _, private := range []bool{false, true} {
			var detail string
			if private {
				var approved approvedPlan
				approved.Source = f.root
				err := book.checkApprovedReadiness(t.Context(), approved)
				if err == nil {
					t.Fatal("accepted unsafe directory")
				}
				detail = err.Error()
			} else {
				code, out := invoke("", "doctor")
				if code == 0 || strings.Contains(out, setupRequired) {
					t.Fatal(code, out)
				}
				detail = out
			}
			if !strings.Contains(detail, operation) || !strings.Contains(detail, dir) || !strings.Contains(detail, cause) || strings.Contains(detail, "private fixture") {
				t.Fatal(detail)
			}
			if kind == "replace" {
				if contents(t, dir) != "unrelated" {
					t.Fatal("removed unrelated replacement")
				}
				fixtureOK(os.Remove(dir))
				fixtureOK(os.Rename(dir+".held", dir))
			} else {
				fixtureOK(os.Chmod(dir, 0700))
			}
			requireEmptyScratch(t, dir)
		}
	}
	fixtureOK(os.Remove(fault))
	expect(t, 0, "Recipe readiness: passed", "doctor")
}

func TestHostScratchGuestIsolation(t *testing.T) {
	p := testComposeDiscovery(t)
	base := canonicalTempDir(t)
	t.Setenv("XDG_STATE_HOME", base)
	for _, explicit := range []bool{false, true} {
		unsetTemp(t)
		if explicit {
			dir := filepath.Join(base, "explicit")
			mkdir(t, dir)
			t.Setenv("TMPDIR", dir)
		}
		restore := fixtureValue(exportScratch())
		dir := os.Getenv("TMPDIR")
		env := p.command(t.Context(), "codex").Env
		e := composeEngine{binary: filepath.Join(base, "owner", "guest")}
		model := string(fixtureValue(e.composeFile("turn", "fixture")))
		if strings.Contains(model, dir) || !strings.Contains(model, "/tmp") || !slices.Contains(env, "TMPDIR="+filepath.Join(p.dir, "tmp")) || strings.Contains(strings.Join(env, " "), dir) {
			t.Fatal(model, env)
		}
		restore()
	}
}

// The child holds the owner lock until killed. In the first case copying
// blocks on stdin after a partial write. In the second the Docker fixture
// has acknowledged a running container but lost its attach response.
func TestHostScratchGuestCancellation(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("Managed Compose requires Linux amd64")
	}
	if evidence := os.Getenv("WRANGLR_TEST_STAGE_EVIDENCE"); evidence != "" {
		e, close, err := lockComposeOwner(evidence, "setup-cancel", managedTestSettings("/fixture/auth"), false)
		fixtureOK(err)
		defer close()
		fixtureOK(e.bindDaemon(t.Context()))
		if os.Getenv("WRANGLR_TEST_STAGE_PHASE") == "partial" {
			fixtureOK(e.stageGuestCopy(io.MultiReader(strings.NewReader("partial"), os.Stdin)))
		} else {
			write(t, filepath.Join(e.dir, "fixture-lost-start"), "", 0600)
			if err := e.run(t.Context(), "prepare", nil, io.Discard); err == nil {
				t.Fatal("expected lost start")
			}
			write(t, filepath.Join(e.dir, "running"), "", 0600)
			_, _ = io.Copy(io.Discard, os.Stdin)
		}
		t.Fatal("expected cancellation")
	}
	for _, phase := range []string{"partial", "active"} {
		t.Run(phase, func(t *testing.T) {
			base := canonicalTempDir(t)
			evidence := filepath.Join(base, "setup-cancel", "evidence")
			mkdir(t, evidence)
			bin := filepath.Join(base, "bin")
			mkdir(t, bin)
			installManagedDockerStub(t, bin)
			t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
			owner := filepath.Join(filepath.Dir(evidence), "compose-owner")
			scratch := filepath.Join(base, "host-scratch")
			mkdir(t, scratch)
			t.Setenv("TMPDIR", scratch)
			cmd := exec.Command(fixtureValue(os.Executable()), "-test.run=^TestHostScratchGuestCancellation$")
			cmd.Env = append(os.Environ(), "WRANGLR_TEST_STAGE_EVIDENCE="+evidence, "WRANGLR_TEST_STAGE_PHASE="+phase)
			stdin := fixtureValue(cmd.StdinPipe())
			defer stdin.Close()
			cmd.Stderr, cmd.Stdout = os.Stderr, os.Stdout
			fixtureOK(cmd.Start())
			defer func() {
				if cmd.ProcessState == nil {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
				}
			}()
			var staged string
			waitFor(t, func() bool {
				var journal composeOwner
				if readJSON(owner, composeJournal, &journal) != nil || journal.GuestCopy == "" {
					return false
				}
				staged = filepath.Join(owner, journal.GuestCopy)
				if phase == "partial" {
					info, err := os.Stat(staged)
					return err == nil && info.Size() == 7
				}
				_, err := os.Stat(filepath.Join(owner, "running"))
				return err == nil && journal.Container.ExecutableSource == staged
			})
			if phase == "active" {
				model := contents(t, filepath.Join(owner, "model.json"))
				if strings.Contains(model, scratch) || !strings.Contains(model, staged) {
					t.Fatal(model)
				}
				if !bytes.Equal(fixtureValue(os.ReadFile(staged)), fixtureValue(os.ReadFile(fixtureValue(os.Executable())))) {
					t.Fatal("guest executable differs from running bytes")
				}
			}
			unrelated := filepath.Join(owner, "guest-AAAAAAAAAAAAAAAAAAAAAAAAAA")
			write(t, unrelated, "preserve", 0600)
			fixtureOK(cmd.Process.Kill())
			if cmd.Wait() == nil {
				t.Fatal("child survived")
			}
			if _, err := os.Stat(staged); err != nil {
				t.Fatal(err)
			}
			e, close, err := lockComposeOwner(evidence, "setup-cancel", managedTestSettings("/fixture/auth"), false)
			fixtureOK(err)
			defer close()
			fixtureOK(e.stop(t.Context(), false))
			if _, err := os.Stat(staged); !errors.Is(err, os.ErrNotExist) || contents(t, unrelated) != "preserve" {
				t.Fatal(staged, err)
			}
		})
	}
}
