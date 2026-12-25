package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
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
	fixturePluginHome(t, f)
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
	for _, kind := range []string{"replace", "permissions", "ancestor"} {
		operation, cause := "stat", "not a directory"
		if kind != "replace" {
			unsetTemp(t)
			dir = filepath.Join(os.Getenv("XDG_STATE_HOME"), "wranglr", "tmp")
			operation, cause = "inspect", "permissions"
		}
		path := dir
		if kind == "ancestor" {
			operation, path, cause = "mkdir", filepath.Dir(dir), "file exists"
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
				if code == 0 || strings.Contains(out, "wranglr setup") {
					t.Fatal(code, out)
				}
				detail = out
			}
			if !strings.Contains(detail, operation) || !strings.Contains(detail, path) || !strings.Contains(detail, cause) || strings.Contains(detail, "private fixture") {
				t.Fatal(detail)
			}
			switch kind {
			case "replace":
				if contents(t, dir) != "unrelated" {
					t.Fatal("removed unrelated replacement")
				}
				fixtureOK(os.Remove(dir))
				fixtureOK(os.Rename(dir+".held", dir))
			case "ancestor":
				if !strings.Contains(detail, operation+" "+path+": "+cause) {
					t.Fatal(detail)
				}
				fixtureOK(os.Remove(path))
				fixtureOK(os.Rename(path+".held", path))
			case "permissions":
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

// Kill the owner during a partial copy, unacknowledged create, and active use.
func TestHostScratchGuestCancellation(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("Managed Compose requires Linux amd64")
	}
	if evidence := os.Getenv("WRANGLR_TEST_STAGE_EVIDENCE"); evidence != "" {
		e, close, err := lockComposeOwner(evidence, "setup-cancel", managedTestSettings("/fixture/auth"), false)
		fixtureOK(err)
		defer close()
		fixtureOK(e.bindDaemon(t.Context()))
		phase := os.Getenv("WRANGLR_TEST_STAGE_PHASE")
		if phase == "partial" {
			fixtureOK(e.stageGuestCopy(io.MultiReader(strings.NewReader("partial"), os.Stdin)))
		} else {
			write(t, filepath.Join(e.dir, "fixture-stage-"+phase), "", 0600)
			t.Fatal(e.run(t.Context(), "prepare", nil, io.Discard))
		}
		t.Fatal("expected cancellation")
	}
	for _, phase := range []string{"partial", "create", "active"} {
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
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			stdin := fixtureValue(cmd.StdinPipe())
			defer stdin.Close()
			cmd.Stderr, cmd.Stdout = os.Stderr, os.Stdout
			fixtureOK(cmd.Start())
			defer func() {
				if cmd.ProcessState == nil {
					_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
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
				if journal.Container.ExecutableSource != staged {
					return false
				}
				if _, err := os.Stat(filepath.Join(owner, "fixture-stage-"+phase+"-ready")); err != nil {
					return false
				}
				if phase == "create" {
					return journal.Container.Name != "" && journal.Container.ID == ""
				}
				var container composeDockerObject
				return readJSON(owner, "container.json", &container) == nil &&
					container.ID == journal.Container.ID && container.State.Status == "running" && container.State.Pid > 0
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
			fixtureOK(syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL))
			if cmd.Wait() == nil {
				t.Fatal("child survived")
			}
			if _, err := os.Stat(staged); err != nil {
				t.Fatal(err)
			}
			e, close, err := lockComposeOwner(evidence, "setup-cancel", managedTestSettings("/fixture/auth"), false)
			fixtureOK(err)
			defer close()
			switch phase {
			case "create":
				assertAbsent(t, filepath.Join(owner, "container.json"))
				for range 2 {
					err := e.stop(t.Context(), false)
					if err == nil || !strings.Contains(err.Error(), "unacknowledged container creation") || e.owner.Container.Name == "" {
						t.Fatalf("container fence cleared: %+v %v", e.owner.Container, err)
					}
				}
			case "active":
				deny := filepath.Join(owner, "fixture-deny-remove")
				write(t, deny, "", 0600)
				if err := e.stop(t.Context(), false); err == nil {
					t.Fatal("unexpected cleanup despite removal refusal")
				}
				if _, err := os.Stat(staged); err != nil {
					t.Fatal(err)
				}
				fixtureOK(os.Remove(deny))
				fixtureOK(e.stop(t.Context(), false))
			case "partial":
				fixtureOK(e.stop(t.Context(), false))
			}
			if _, err := os.Stat(staged); !errors.Is(err, os.ErrNotExist) || contents(t, unrelated) != "preserve" {
				t.Fatal(staged, err)
			}
		})
	}
}

func TestHostScratchFreeCLI(t *testing.T) {
	f, brief := readinessFixture(t, "2", "success")
	prepared := fixtureValue(preparePlan(brief))
	unsetTemp(t)
	scratch := filepath.Join(os.Getenv("XDG_STATE_HOME"), "wranglr", "tmp")
	fixtureOK(os.RemoveAll(scratch))
	for _, command := range []string{"job", "plan"} {
		expect(t, 0, "Usage: wranglr "+command, command, "--help")
	}
	assertAbsent(t, scratch)

	t.Setenv("TMPDIR", filepath.Join(f.base, "missing-scratch"))
	for _, command := range []string{"job", "plan"} {
		expect(t, 0, "Usage: wranglr "+command, command, "--help")
	}
	for _, command := range []string{"status", "run"} {
		var out, diagnostics bytes.Buffer
		code := (cli{out: &out, err: &diagnostics}).run([]string{"job", command, prepared.JobID})
		var result jobOutcome
		fixtureOK(json.Unmarshal(out.Bytes(), &result))
		if command == "status" && (code != 0 || result.Outcome != "unused") {
			t.Fatalf("scratch-free status failed: %d %+v %s", code, result, &diagnostics)
		}
		if command == "run" && (code != 1 || result.Outcome != "refused" || !strings.Contains(result.Reason, "missing-scratch")) {
			t.Fatalf("scratch failure lacked a job outcome: %d %+v %s", code, result, &diagnostics)
		}
	}
}

func TestHostScratchHelperCleanupAfterReplacement(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("Managed Compose requires Linux amd64")
	}
	f, _ := managedPlanningFixture(t)
	_, book, err := f.p.verified()
	fixtureOK(err)
	dir := filepath.Join(f.base, "selected-scratch")
	mkdir(t, dir)
	t.Setenv("TMPDIR", dir)
	docker := filepath.Join(f.base, "bin", "docker")
	write(t, docker, `#!/bin/sh
if test "$5" = version && test ! -e "$TMPDIR.held"; then
 mv "$TMPDIR" "$TMPDIR.held" &&
 mkdir "$TMPDIR" "$HOME" &&
 printf '%s' 'unrelated' >"$HOME/keep" || exit 93
fi
`+contents(t, docker), 0700)
	fixtureOK(book.ready(f.root))
	requireEmptyScratch(t, dir+".held")
	entries := fixtureValue(os.ReadDir(dir))
	if len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), "wranglr-compose-client-") ||
		contents(t, filepath.Join(dir, entries[0].Name(), "keep")) != "unrelated" {
		t.Fatalf("cleanup touched the replacement: %v", entries)
	}
}

type legacyComposeMountObservation struct {
	Executable, SHA256, Scratch, DefaultScratch string
	Model                                       json.RawMessage
}

func legacyComposeMountFixture() {
	// Older launchers used their own executable as the bind source.
	binary := fixtureValue(os.Executable())
	running := fixtureValue(runningComposeLauncher(binary))
	e := composeEngine{binary: binary}
	model := fixtureValue(e.composeFile("prepare", "legacy-fixture"))
	fixtureOK(json.NewEncoder(os.Stdout).Encode(legacyComposeMountObservation{
		Executable: binary, SHA256: running.SHA256, Scratch: os.Getenv("TMPDIR"),
		DefaultScratch: os.Getenv(defaultScratchEnv), Model: model,
	}))
}

func TestHostScratchLegacyFrozenLauncher(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("Managed Compose requires Linux amd64")
	}
	f, brief := managedPlanningFixture(t)
	unsetTemp(t)
	scratch := filepath.Join(os.Getenv("XDG_STATE_HOME"), "wranglr", "tmp")
	installed := filepath.Join(f.p.personal, composeEntry)
	legacy := append(fixtureValue(os.ReadFile(installed)), []byte("legacy mount fixture\n")...)
	write(t, installed, string(legacy), 0700)
	old := fixtureValue(f.p.loadCookbook("personal"))
	if err := old.verifyManagedExecutable(); !errors.Is(err, errStaleManagedLauncher) {
		t.Fatalf("expected a different installed executable: %v", err)
	}
	var record verification
	fixtureOK(readJSON(f.p.state, "verified.json", &record))
	record.Files = old.Files
	fixtureOK(saveJSON(f.p.state, "verified.json", record))

	a := approveImplementation(t, brief, 600, 0)
	approved, book, err := admitJob(a.directory())
	fixtureOK(err)
	evidence := filepath.Join(a.directory(), jobAttemptDir)
	mkdir(t, evidence)
	inputs := fixtureValue(stageJobInputs(t.Context(), evidence, approved, book))
	write(t, filepath.Join(inputs.Book.Dir, "fixture-legacy-mount"), "", 0600)
	request := jobRequest{Version: jobAgreement, EvidenceDir: evidence}
	operation := recipeOperation{"prepare", inputs.Book.Config.Prepare}
	dir, status, err := inputs.Book.jobOperation(t.Context(), operation, operationTimeout, request)
	if err != nil || !status.Started || status.Exit == nil || *status.Exit != 0 {
		t.Fatalf("legacy invocation: %+v %v", status, err)
	}
	var observed legacyComposeMountObservation
	fixtureOK(readJSON(dir, "stdout", &observed))
	model := string(observed.Model)
	if observed.SHA256 != digestBytes(legacy) || observed.Scratch != scratch || observed.DefaultScratch != scratch ||
		filepath.Dir(observed.Executable) != evidence || strings.Contains(model, scratch) ||
		!strings.Contains(model, observed.Executable) || !strings.Contains(model, composeTmpfsOptions) {
		t.Fatalf("unexpected legacy mount or executable: %+v %s", observed, model)
	}
	assertAbsent(t, observed.Executable)
	requireEmptyScratch(t, scratch)

	t.Setenv("TMPDIR", a.directory())
	dir, status, err = inputs.Book.invokeJobOperation(t.Context(), operation, operationTimeout, request, filepath.Join(evidence, "retry"))
	if !errors.Is(err, errScratch) || status.Started || !strings.Contains(err.Error(), "is inside selected directory") {
		t.Fatalf("legacy invocation exposed the selected scratch: %+v %v", status, err)
	}
}
