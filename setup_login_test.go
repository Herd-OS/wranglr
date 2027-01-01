package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/pelletier/go-toml/v2"
)

const pendingFixtureLogin = "pending-fixture-login"
const fakeSetupCredential = "fake managed ChatGPT credential"
const fakeSetupArg0Dir = "tmp/arg0-linux/codex-arg0Ab09"
const fakeCodexPathAliasWarning = `WARNING: proceeding, even though we could not create PATH aliases: Refusing to create helper binaries under temporary dir "/tmp" (codex_home: "/tmp/wranglr-disposable/wranglr-isolated-codex")`
const freshSandboxChoice = "How should Wranglr run your coding jobs?\n" +
	"1. Set up a Docker sandbox (recommended)\n" +
	"2. Use my own sandbox\n" +
	"Choose [1]: "
const sandboxSignInExplanation = "Sign in with your usual ChatGPT account to let Codex run inside the sandbox. " +
	"This login is separate from your regular Codex login. When you finish, setup will continue here."

var setupAuthEnvKeys = []string{"OPENAI_API_KEY", "CODEX_API_KEY", "CODEX_ACCESS_TOKEN", "CODEX_HOME_OVERRIDE", "OPENAI_BASE_URL", "GITHUB_TOKEN", "CODEX_SQLITE_HOME", "CHATGPT_AUTH_TOKEN"}
var fakeSetupAliases = []string{"apply_patch", "applypatch", "codex-linux-sandbox"}

func checkSetupLoginInvocation(base string, args []string) {
	wantPin, err := os.ReadFile(filepath.Join(base, "setup-login-binding"))
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	fixtureOK(err)
	dir, err := os.Getwd()
	fixtureOK(err)
	wantHome, wantDir := filepath.Join(base, "inherited codex"), filepath.Join(base, "project with spaces")
	if args[0] == "login" {
		wantHome = filepath.Dir(string(wantPin))
		wantDir = wantHome
	}
	if os.Getenv("HOME") != filepath.Join(base, "host home") ||
		os.Getenv("CODEX_HOME") != wantHome || args[0] != "--version" && dir != wantDir {
		panic("unexpected HOME, CODEX_HOME or working directory during " + args[0])
	}
	for _, key := range setupAuthEnvKeys {
		value, present := os.LookupEnv(key)
		if args[0] == "login" && present || args[0] != "login" && value != "sentinel "+key {
			panic("incorrect isolation of " + key + " during " + args[0])
		}
	}
	if args[0] == "--cd" {
		_, context, _ := strings.Cut(args[3], "Private setup attempt: ")
		var directory string
		_, err := fmt.Sscanf(context, "%q", &directory)
		fixtureOK(err)
		var attempt setupAttempt
		fixtureOK(readJSON(directory, "attempt.json", &attempt))
		if attempt.ManagedAuth != string(wantPin) {
			panic(fmt.Sprintf("attempt binding = %q, want %q", attempt.ManagedAuth, wantPin))
		}
		if attempt.ManagedAuth != "" && !strings.Contains(args[3], fmt.Sprintf("Managed proof credential path: %q.", attempt.ManagedAuth)) {
			panic("TUI prompt is missing the exact attempt binding")
		}
		if strings.Contains(args[3], fakeSetupCredential) {
			panic("setup TUI received credential bytes")
		}
	}
}

func fakeSetupLogin(base string, args []string) int {
	if len(args) < 3 || !slices.Equal(args[:3], []string{"login", "-c", `cli_auth_credentials_store="file"`}) {
		panic("unexpected native login arguments")
	}
	dir, err := os.Getwd()
	fixtureOK(err)
	auth := filepath.Join(dir, "auth.json")
	mode, err := os.ReadFile(filepath.Join(base, "setup-login-mode"))
	fixtureOK(err)
	locks, err := filepath.Glob(filepath.Join(base, "state", "wranglr", "verification", "*", "setup.lock"))
	if err != nil || len(locks) != 1 {
		panic("the project lock was not created before native login")
	}
	for _, path := range []string{locks[0], dir} {
		lock, err := os.Open(path)
		fixtureOK(err)
		if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); !errors.Is(err, syscall.EWOULDBLOCK) {
			panic(fmt.Sprintf("native login ran without setup holding the lock at %q: %v", path, err))
		}
		fixtureOK(lock.Close())
	}
	active, err := os.ReadFile(locks[0])
	fixtureOK(err)
	if len(active) != 0 {
		panic("setup published an attempt before native login completed")
	}
	attempts, err := filepath.Glob(filepath.Join(filepath.Dir(locks[0]), "setup-*"))
	fixtureOK(err)
	for _, attempt := range attempts {
		if filepath.Base(attempt) != "setup-retained" {
			panic("setup created an attempt before native login completed")
		}
	}
	if len(args) == 4 && args[3] == "status" {
		value, err := os.ReadFile(auth)
		fixtureOK(err)
		switch string(value) {
		case fakeSetupCredential, composeFixtureAuth:
			fmt.Fprintln(os.Stderr, "Logged in using ChatGPT")
			return 0
		case "explicitly logged out":
			fmt.Fprintln(os.Stderr, "Not logged in")
			return 1
		case "mixed status":
			fmt.Fprintln(os.Stderr, "Error loading configuration\nNot logged in")
			return 1
		default:
			fmt.Fprintln(os.Stderr, "Logged in using workload identity")
			return 0
		}
	}
	if len(args) != 3 {
		panic("unsupported fake native login command")
	}
	fmt.Fprintln(os.Stderr, "Fake native login stream")
	issue := func(payload string) {
		pending := filepath.Join(base, pendingFixtureLogin)
		file := fixtureValue(os.OpenFile(pending, os.O_WRONLY, 0))
		defer file.Close()
		var reserved composeFixtureLogin
		fixtureOK(readJSON(base, pendingFixtureLogin+".json", &reserved))
		if composeLoginIdentity(pending, file) != reserved {
			panic("fake login staging file was replaced")
		}
		fixtureValue(file.WriteString(payload))
		fixtureOK(os.Rename(pending, auth))
		fixtureOK(saveJSON(base, composeFixtureLoginFile, composeLoginIdentity(auth, file)))
	}
	switch string(mode) {
	case "missing":
		return 0
	case "unsafe":
		issue(fakeSetupCredential)
		fixtureOK(os.Chmod(auth, 0644))
	case "fail":
		return 7
	case "interrupt":
		interrupts := make(chan os.Signal, 1)
		signal.Notify(interrupts, os.Interrupt)
		fixtureOK(os.WriteFile(filepath.Join(base, "login-started"), nil, 0600))
		<-interrupts
		fixtureOK(os.WriteFile(filepath.Join(base, "login-interrupted"), nil, 0600))
		return 8
	case "unrecognized":
		issue("unexpected credentials")
	case "success-with-aliases":
		scratch := filepath.Join(dir, fakeSetupArg0Dir)
		fixtureOK(os.MkdirAll(scratch, 0700))
		fixtureOK(os.WriteFile(filepath.Join(scratch, ".lock"), nil, 0600))
		tool, err := os.Executable()
		fixtureOK(err)
		for _, alias := range fakeSetupAliases {
			fixtureOK(os.Symlink(tool, filepath.Join(scratch, alias)))
		}
		fallthrough
	case "success":
		issue(fakeSetupCredential)
	default:
		panic("unknown fake login mode")
	}
	return 0
}

func setupLoginFixture(t *testing.T) (fixture, string) {
	t.Helper()
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("managed login is only offered on Linux amd64")
	}
	f := newFixture(t)
	t.Setenv(composeFixtureBaseEnv, f.base)
	home := filepath.Join(f.base, "host home")
	data := filepath.Join(f.base, "data with spaces")
	inherited := filepath.Join(f.base, "inherited codex")
	for _, dir := range []string{filepath.Join(home, ".codex"), inherited} {
		mkdir(t, dir)
		for _, file := range []string{"auth.json", "config.toml"} {
			write(t, filepath.Join(dir, file), "host sentinel "+file, 0600)
			t.Cleanup(func() {
				if got := contents(t, filepath.Join(dir, file)); got != "host sentinel "+file {
					t.Errorf("setup changed host %s: %q", file, got)
				}
			})
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", inherited)
	t.Setenv("XDG_DATA_HOME", data)
	t.Setenv("WRANGLR_SELECTION", "")
	for _, key := range setupAuthEnvKeys {
		t.Setenv(key, "sentinel "+key)
	}
	f.expectSetupLoginBinding(t, "")
	write(t, filepath.Join(f.base, "setup-login-mode"), "success", 0600)
	dockerCalled := filepath.Join(f.base, "docker-called")
	write(t, filepath.Join(f.base, "bin", "docker"), "#!/bin/sh\ntouch "+shellArg(dockerCalled)+"\nexit 1\n", 0700)
	t.Cleanup(func() { assertAbsent(t, dockerCalled) })
	return f, filepath.Join(data, "wranglr-isolated-codex", "auth.json")
}

func (f fixture) expectSetupLoginBinding(t *testing.T, auth string) {
	t.Helper()
	write(t, filepath.Join(f.base, "setup-login-binding"), auth, 0600)
}

func nativeSetupCalls(loginCommands ...string) []string {
	return handoffCalls(append(slices.Clone(modelFreeCalls), loginCommands...), "--cd")
}

func TestManagedLoginStatusOutput(t *testing.T) {
	for _, tc := range []struct {
		name, stdout, stderr string
		exit                 int
		loggedIn, loggedOut  bool
	}{
		{name: "cleanup warning", stderr: "WARNING: failed to clean up stale arg0 temp dirs: Permission denied (os error 13)\nLogged in using ChatGPT\n", loggedIn: true},
		{name: "alias creation warning", stderr: fakeCodexPathAliasWarning + "\nLogged in using ChatGPT\n", loggedIn: true},
		{name: "alias creation warning when signed out", stderr: fakeCodexPathAliasWarning + "\nNot logged in\n", exit: 1, loggedOut: true},
		{name: "warning only", stderr: fakeCodexPathAliasWarning + "\n", exit: 1},
		{name: "unknown status", stderr: "Login unavailable\n", exit: 1},
		{name: "status inside a warning", stderr: fakeCodexPathAliasWarning + " Not logged in\n", exit: 1},
		{name: "unknown warning", stderr: "WARNING: configuration could not be loaded\nNot logged in\n", exit: 1},
		{name: "configuration error", stderr: "Error loading configuration\nNot logged in\n", exit: 1},
		{name: "duplicate", stderr: "Not logged in\nNot logged in\n", exit: 1},
		{name: "conflict across streams", stdout: "Logged in using ChatGPT\n", stderr: "Not logged in\n", exit: 1},
		{name: "partial lines across streams", stdout: "Not ", stderr: "logged in\n", exit: 1},
		{name: "other auth method", stderr: "Logged in using workload identity\n"},
		{name: "other auth method with valid status", stderr: "Logged in using ChatGPT\nLogged in using access token\n"},
		{name: "wrong exit for signed-in status", stderr: "Logged in using ChatGPT\n", exit: 1},
		{name: "wrong exit for signed-out status", stderr: "Not logged in\n"},
		{name: "different failure exit", stderr: "Not logged in\n", exit: 2},
		{name: "truncated after status", stderr: "Logged in using ChatGPT\n" + fakeCodexPathAliasWarning + strings.Repeat("x", 20<<10)},
		{name: "combined output over limit", stdout: fakeCodexPathAliasWarning + strings.Repeat("x", 10<<10), stderr: "Logged in using ChatGPT\n" + fakeCodexPathAliasWarning + strings.Repeat("x", 10<<10)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := canonicalTempDir(t)
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			write(t, filepath.Join(dir, "codex"),
				fmt.Sprintf("#!/bin/sh\nprintf '%%s' %s\nprintf '%%s' %s >&2\nexit %d\n", shellArg(tc.stdout), shellArg(tc.stderr), tc.exit), 0700)
			loggedIn, err := managedLoginStatus(t.Context(), dir)
			wantErr := !tc.loggedIn && !tc.loggedOut
			if loggedIn != tc.loggedIn || (err != nil) != wantErr ||
				err != nil && !strings.Contains(err.Error(), "unexpected managed login status") {
				t.Fatalf("logged in = %t, err = %v, want logged in = %t, want error = %t", loggedIn, err, tc.loggedIn, wantErr)
			}
		})
	}
}

func TestSetupManagedLoginFreshAndReuse(t *testing.T) {
	f, auth := setupLoginFixture(t)
	t.Setenv("WRANGLR_CODEX_AUTO_REVIEW", "")
	f.expectSetupLoginBinding(t, auth)
	mode := filepath.Join(f.base, "setup-login-mode")
	write(t, mode, "success-with-aliases", 0600)
	// A blank Enter selects Docker after discovery on the same stream.
	t.Chdir(f.base)
	const warning = "Docker sandbox setup: If a sandbox login isn't already available, Codex will\n" +
		"ask you to sign in again. Use your usual ChatGPT account. This separate login\n" +
		"is for sandbox jobs; your regular Codex login stays unchanged.\n\n"
	calls, first := f.checkCalls(t, []string{"setup"}, f.root+"\n\n", 1,
		warning+freshSandboxChoice, nativeSetupCalls("login", "login status"), "")
	assertTranscriptOrder(t, first, warning+freshSandboxChoice, auth, sandboxSignInExplanation+"\nFake native login stream", "Opening the setup conversation")
	checkPrompt(t, calls[len(calls)-1], []string{"-c", autoReviewOverride, "--cd", f.root, "--"}, "$wranglr:wranglr-setup\n", auth)
	t.Chdir(f.root)
	if got := contents(t, auth); got != fakeSetupCredential {
		t.Fatalf("managed login did not persist after the TUI exited: %q", got)
	}
	for file, mode := range map[string]os.FileMode{filepath.Dir(auth): 0700, auth: 0600} {
		info, err := os.Lstat(file)
		fixtureOK(err)
		if info.Mode().Perm() != mode {
			t.Fatalf("%s mode = %o, want %o", file, info.Mode().Perm(), mode)
		}
	}
	t.Setenv("WRANGLR_CODEX_AUTO_REVIEW", "0")
	calls, out := f.checkCalls(t, []string{"setup"}, "1\n", 1, "cancelled or incomplete", nativeSetupCalls("login status"), "")
	checkPrompt(t, calls[len(calls)-1], []string{"--cd", f.root, "--"}, "$wranglr:wranglr-setup\n", auth)
	if strings.Contains(out, "Sign in with your usual ChatGPT account") {
		t.Fatalf("reusing a valid login showed the sign-in explanation: %q", out)
	}
	if got := contents(t, auth); got != fakeSetupCredential {
		t.Fatal("reusing a valid login changed the fixture credential")
	}
	scratch := filepath.Join(filepath.Dir(auth), fakeSetupArg0Dir)
	for _, alias := range fakeSetupAliases {
		target, err := os.Readlink(filepath.Join(scratch, alias))
		if err != nil || target != f.tool {
			t.Fatalf("alias %s after reuse: target %q, err %v, want %q", alias, target, err, f.tool)
		}
	}

	write(t, mode, "success", 0600)
	write(t, auth, "explicitly logged out", 0600)
	f.checkCalls(t, []string{"setup"}, "1\n", 1, "Fake native login stream", nativeSetupCalls("login status", "login", "login status"), "")
}

func TestFixtureLoginRejectsStaleIdentity(t *testing.T) {
	f, auth := setupLoginFixture(t)
	f.expectSetupLoginBinding(t, auth)
	f.checkCalls(t, []string{"setup"}, "1\n", 1, "cancelled or incomplete", nativeSetupCalls("login", "login status"), "")
	owner := fixtureSetupAuthOwner()
	// Exercise the fallback even when the developer UID is itself allowed.
	stat := *fixtureValue(os.Lstat(auth)).Sys().(*syscall.Stat_t)
	stat.Uid = composeCheckUID
	if owner(auth, stat) != 65532 || owner(auth+".other", stat) != stat.Uid {
		t.Fatal("fixture ownership was not confined to the sign-in path")
	}
	stat.Dev++
	if owner(auth, stat) != stat.Uid {
		t.Fatal("fixture ownership survived a device change")
	}
	fixtureOK(os.Remove(auth))
	write(t, auth, fakeSetupCredential, 0600)
	replacement := *fixtureValue(os.Lstat(auth)).Sys().(*syscall.Stat_t)
	replacement.Uid = composeCheckUID
	if owner(auth, replacement) != replacement.Uid {
		t.Fatal("stale fixture ownership applied to a recreated credential")
	}
}

func TestSetupSkipsManagedLoginForCustomAndAmbiguousState(t *testing.T) {
	f, auth := setupLoginFixture(t)
	for _, input := range []string{"2\n", "", " \t"} {
		f.checkCalls(t, []string{"setup"}, input, 1, freshSandboxChoice, nativeSetupCalls(), "")
		assertAbsent(t, filepath.Dir(auth))
	}
	f.writeCookbook(t, f.p.personal, "", "")
	t.Setenv("WRANGLR_SELECTION", "personal")
	f.checkCalls(t, []string{"setup"}, "unexpected startup question\n", 0, "Verified personal cookbook", nativeSetupCalls(), f.p.personal,
		"readiness", "prepare", "start", "resume", "collect", "stop")
	t.Setenv("WRANGLR_SELECTION", "")
	f.checkCalls(t, []string{"setup"}, "unexpected startup question\n", 1, "cancelled or incomplete", nativeSetupCalls(), "")
	fixtureOK(os.Rename(f.p.personal, filepath.Join(f.base, "previous personal cookbook")))
	write(t, filepath.Join(f.p.state, "verified.json"), "ambiguous record", 0600)
	f.checkCalls(t, []string{"setup"}, "unexpected startup question\n", 1, "cancelled or incomplete", nativeSetupCalls(), "")
	assertAbsent(t, filepath.Dir(auth))
}

func installSetupLoginTestPin(t *testing.T, f fixture, auth string) string {
	t.Helper()
	f.expectSetupLoginBinding(t, auth)
	raw, err := toml.Marshal(managedTestSettings(auth))
	fixtureOK(err)
	settings := filepath.Join(f.base, "settings.toml")
	write(t, settings, string(raw), 0600)
	mkdir(t, filepath.Dir(f.p.personal))
	fixtureOK(stageManagedTestKit(t.Context(), f.p.personal, f.tool, settings, fileIdentity{}))
	book, err := f.p.loadCookbook("personal")
	fixtureOK(err)
	record := verification{
		Version: 1, Root: f.root, Selection: "personal", Cookbook: book.Dir, SpecDir: book.SpecDir,
		Runner: book.Config.Runner, Boundary: book.Config.Boundary, Files: book.Files, Prerequisites: book.Config.Prerequisites,
		Proof: proofSummary{
			ID: "setup-fixture", Revision: strings.Repeat("a", 40), SessionID: fixtureID, ResumedID: fixtureID,
			StopEvidence: "stop-1", OwnerConfirmed: true, ReadinessPassed: true,
			Prepared: true, Validated: true, Collected: true, Quiescent: true,
		},
	}
	mkdir(t, f.p.state)
	fixtureOK(saveJSON(f.p.state, "verified.json", record))
	return filepath.Join(f.p.state, "verified.json")
}

func TestSetupManagedLoginKeepsInstalledPins(t *testing.T) {
	t.Run("external pin", func(t *testing.T) {
		f, auth := setupLoginFixture(t)
		external := filepath.Join(f.base, "external home", "auth.json")
		record := installSetupLoginTestPin(t, f, external)
		before := contents(t, record)
		f.checkCalls(t, []string{"setup"}, "unexpected startup question\n", 1, "cancelled or incomplete", nativeSetupCalls(), "")
		f.checkCalls(t, []string{"setup", "--interactive"}, "unexpected startup question\n", 1, "owner-managed isolated login", nativeSetupCalls(), "")
		assertAbsent(t, filepath.Dir(external))
		assertAbsent(t, filepath.Dir(auth))
		if contents(t, record) != before || !strings.Contains(contents(t, filepath.Join(f.p.personal, "compose.toml")), external) {
			t.Fatal("the installed external pin changed")
		}
	})
	t.Run("missing default pin", func(t *testing.T) {
		f, _ := setupLoginFixture(t)
		t.Setenv("XDG_DATA_HOME", "")
		auth := filepath.Join(os.Getenv("HOME"), ".local", "share", "wranglr-isolated-codex", "auth.json")
		record := installSetupLoginTestPin(t, f, auth)
		before := contents(t, record)
		f.checkCalls(t, []string{"setup"}, "\n", 1, "Managed login is missing", nativeSetupCalls(), "")
		f.checkCalls(t, []string{"setup", "--interactive"}, "\n", 1, "Managed login is missing", nativeSetupCalls(), "")
		assertAbsent(t, auth)
		_, transcript := f.checkCalls(t, []string{"setup", "--interactive"}, "1\n", 1, "Fake native login stream", nativeSetupCalls("login", "login status"), "")
		assertTranscriptOrder(t, transcript, auth, "separate from regular Codex", "Fake native login stream", "Opening the setup conversation")
		if contents(t, auth) != fakeSetupCredential || contents(t, record) != before {
			t.Fatal("default sign-in did not restore the pinned login and preserve verification")
		}
	})
}

func TestSetupManagedLoginFailuresStopBeforeTUI(t *testing.T) {
	f, auth := setupLoginFixture(t)
	record := installSetupLoginTestPin(t, f, auth)
	before := contents(t, record)
	kit := filepath.Join(f.p.personal, "compose.toml")
	pin := contents(t, kit)
	evidence := filepath.Join(f.p.state, "setup-retained", "evidence")
	mkdir(t, evidence)
	write(t, filepath.Join(evidence, "sentinel"), "retained proof", 0600)
	assertPreserved := func() {
		t.Helper()
		for _, path := range []string{filepath.Join(f.p.state, "setup.lock"), filepath.Dir(auth)} {
			lock, err := os.Open(path)
			fixtureOK(err)
			fixtureOK(syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB))
			fixtureOK(lock.Close())
		}
		entries, err := filepath.Glob(filepath.Join(f.p.state, "setup-*"))
		fixtureOK(err)
		if !slices.Equal(entries, []string{filepath.Dir(evidence)}) || contents(t, record) != before ||
			contents(t, kit) != pin || contents(t, filepath.Join(evidence, "sentinel")) != "retained proof" {
			t.Fatalf("startup failure changed the setup state or its retained evidence: %v", entries)
		}
	}

	mode := filepath.Join(f.base, "setup-login-mode")
	write(t, mode, "fail", 0600)
	f.checkCalls(t, []string{"setup", "--interactive"}, "1\n", 1, "exit status 7", append(slices.Clone(modelFreeCalls), "login"), "")
	assertPreserved()
	f.checkCalls(t, []string{"setup"}, "1\n", 1, "exit status 7", append(slices.Clone(modelFreeCalls), "login"), "")
	assertPreserved()

	write(t, mode, "missing", 0600)
	f.checkCalls(t, []string{"setup"}, "1\n", 1, "did not produce the managed credential file", append(slices.Clone(modelFreeCalls), "login"), "")
	assertPreserved()
	write(t, mode, "unsafe", 0600)
	f.checkCalls(t, []string{"setup"}, "1\n", 1, "private, regular 0600 credential file", append(slices.Clone(modelFreeCalls), "login"), "")
	assertPreserved()
	fixtureOK(os.Remove(auth))

	write(t, mode, "unrecognized", 0600)
	f.checkCalls(t, []string{"setup"}, "1\n", 1, "unexpected managed login status",
		append(slices.Clone(modelFreeCalls), "login", "login status"), "")
	assertPreserved()
	write(t, auth, "mixed status", 0600)
	f.checkCalls(t, []string{"setup"}, "1\n", 1, "unexpected managed login status", append(slices.Clone(modelFreeCalls), "login status"), "")
	if contents(t, auth) != "mixed status" {
		t.Fatal("unexpected native status authorized a login overwrite")
	}
	assertPreserved()
	fixtureOK(os.Remove(auth))

	write(t, mode, "interrupt", 0600)
	beforeInterrupt := len(fixtureCalls(t, f.codexLog))
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, f.tool, "fixture-cli", "setup")
	cmd.Stdin = strings.NewReader("1\n")
	cmd.WaitDelay = time.Second
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var output strings.Builder
	cmd.Stdout, cmd.Stderr = &output, &output
	fixtureOK(cmd.Start())
	defer func() {
		if cmd.ProcessState == nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			_ = cmd.Wait()
		}
	}()
	for {
		_, err := os.Stat(filepath.Join(f.base, "login-started"))
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
			t.Fatal("fake native login did not start")
		case <-time.After(10 * time.Millisecond):
		}
	}
	fixtureOK(cmd.Process.Signal(os.Interrupt))
	err := cmd.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(output.String(), "context canceled") {
		t.Fatalf("interrupted launcher did not stop cleanly: %v %s", err, output.String())
	}
	if _, err := os.Stat(filepath.Join(f.base, "login-interrupted")); err != nil {
		t.Fatalf("startup did not wait for the native login to handle the interrupt: %v", err)
	}
	assertPreserved()
	observed := fixtureCalls(t, f.codexLog)[beforeInterrupt:]
	var commands []string
	for _, call := range observed {
		commands = append(commands, call[0])
	}
	if !slices.Equal(commands, append(slices.Clone(modelFreeCalls), "login")) {
		t.Fatalf("unexpected subprocesses during interrupted setup: %v", observed)
	}
	write(t, f.codexLog, "", 0600)
	write(t, mode, "success", 0600)
	f.checkCalls(t, []string{"setup"}, "1\n", 1, "Fake native login stream", nativeSetupCalls("login", "login status"), "")
}

func TestSetupManagedLoginRejectsUnsafePaths(t *testing.T) {
	symlink := func(rel string) func(*testing.T, fixture, string) {
		return func(t *testing.T, _ fixture, auth string) {
			path := filepath.Join(filepath.Dir(auth), rel)
			mkdir(t, filepath.Dir(path))
			fixtureOK(os.Symlink(t.TempDir(), path))
		}
	}
	for _, tc := range []struct {
		name, message string
		change        func(*testing.T, fixture, string)
	}{
		{"inside checkout", "outside the project", func(t *testing.T, f fixture, _ string) {
			t.Setenv("XDG_DATA_HOME", f.root)
		}},
		{"host alias", "isolated from the host Codex home", func(t *testing.T, f fixture, auth string) {
			mkdir(t, filepath.Dir(filepath.Dir(auth)))
			fixtureOK(os.Symlink(filepath.Join(f.base, "inherited codex"), filepath.Dir(auth)))
		}},
		{"home alias", "use directories without aliases", func(t *testing.T, f fixture, auth string) {
			mkdir(t, filepath.Dir(filepath.Dir(auth)))
			other := filepath.Join(f.base, "other login home")
			mkdir(t, other)
			fixtureOK(os.Symlink(other, filepath.Dir(auth)))
		}},
		{"untrusted parent", "untrusted write access", func(t *testing.T, _ fixture, auth string) {
			data := filepath.Dir(filepath.Dir(auth))
			mkdir(t, data)
			fixtureOK(os.Chmod(data, 0777))
		}},
		{"hard-linked credential", "unsafe existing file", func(t *testing.T, f fixture, auth string) {
			mkdir(t, filepath.Dir(auth))
			fixtureOK(os.Link(filepath.Join(f.base, "inherited codex", "auth.json"), auth))
		}},
		{"symlinked credential", "unsafe existing file", func(t *testing.T, f fixture, auth string) {
			mkdir(t, filepath.Dir(auth))
			fixtureOK(os.Symlink(filepath.Join(f.base, "inherited codex", "auth.json"), auth))
		}},
		{"symlinked config", "without local Codex configuration", symlink("config.toml")},
		{"symlinked scratch ancestor", "unsafe existing file", symlink("tmp/arg0-linux")},
		{"symlinked scratch lock", "unsafe existing file", symlink(fakeSetupArg0Dir + "/.lock")},
		{"alias too deep", "unsafe existing file", symlink(fakeSetupArg0Dir + "/nested/apply_patch")},
		{"alias too shallow", "unsafe existing file", symlink("tmp/arg0-linux/apply_patch")},
		{"alias outside tmp", "unsafe existing file", symlink("tmp-other/arg0-linux/codex-arg0Ab09/apply_patch")},
		{"alias outside arg0-linux", "unsafe existing file", symlink("tmp/arg0-linux-other/codex-arg0Ab09/apply_patch")},
		{"alias with wrong directory prefix", "unsafe existing file", symlink("tmp/arg0-linux/otherAb09/apply_patch")},
		{"alias with empty suffix", "unsafe existing file", symlink("tmp/arg0-linux/codex-arg0/apply_patch")},
		{"alias with punctuation in suffix", "unsafe existing file", symlink("tmp/arg0-linux/codex-arg0Ab-09/apply_patch")},
		{"alias with non-ASCII suffix", "unsafe existing file", symlink("tmp/arg0-linux/codex-arg0é/apply_patch")},
		{"untrusted regular file at helper alias path", "unsafe existing file", func(t *testing.T, _ fixture, auth string) {
			scratch := filepath.Join(filepath.Dir(auth), fakeSetupArg0Dir)
			mkdir(t, scratch)
			path := filepath.Join(scratch, "apply_patch")
			write(t, path, "untrusted file", 0600)
			fixtureOK(os.Chmod(path, 0666))
		}},
		{"hard-linked helper alias", "unsafe existing file", func(t *testing.T, f fixture, auth string) {
			scratch := filepath.Join(filepath.Dir(auth), fakeSetupArg0Dir)
			mkdir(t, scratch)
			alias := filepath.Join(scratch, "apply_patch")
			fixtureOK(os.Symlink(f.tool, alias))
			fixtureOK(os.Link(alias, filepath.Join(f.base, "other link")))
		}},
		{"unknown alias after valid alias", "unsafe existing file", func(t *testing.T, f fixture, auth string) {
			scratch := filepath.Join(filepath.Dir(auth), fakeSetupArg0Dir)
			mkdir(t, scratch)
			fixtureOK(os.Symlink(f.tool, filepath.Join(scratch, "apply_patch")))
			fixtureOK(os.Symlink(f.tool, filepath.Join(scratch, "unknown")))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, auth := setupLoginFixture(t)
			tc.change(t, f, auth)
			f.checkCalls(t, []string{"setup"}, "1\n", 1, tc.message, modelFreeCalls, "")
			attempts, err := filepath.Glob(filepath.Join(f.p.state, "setup-*"))
			fixtureOK(err)
			if len(attempts) != 0 {
				t.Fatalf("unsafe login created a setup attempt: %v", attempts)
			}
		})
	}
}

func TestInspectManagedLoginWithStaleHelperAlias(t *testing.T) {
	home := filepath.Join(canonicalTempDir(t), "managed-home")
	scratch := filepath.Join(home, fakeSetupArg0Dir)
	mkdir(t, scratch)
	fixtureOK(os.Symlink(filepath.Join(home, "missing-executable"), filepath.Join(scratch, "apply_patch")))
	held, err := os.Lstat(home)
	fixtureOK(err)
	present, err := inspectManagedLogin(home, held, nil)
	if present || err != nil {
		t.Fatalf("inspecting login with a stale helper alias and no credential: present %t, err %v", present, err)
	}
}

func TestManagedLoginRejectsInheritedHomeThroughSymlinkParent(t *testing.T) {
	f, auth := setupLoginFixture(t)
	mkdir(t, filepath.Join(filepath.Dir(auth), "child"))
	fixtureOK(os.Symlink(filepath.Join(filepath.Dir(auth), "child"), filepath.Join(f.root, "alias")))
	t.Setenv("CODEX_HOME", "alias/..")
	if err := checkHostCodexScope(filepath.Dir(auth), f.root); err == nil || !strings.Contains(err.Error(), "isolated from the host") {
		t.Fatalf("managed home matched the effective host path, got %v", err)
	}
}
