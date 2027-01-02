package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"text/template"
	"time"

	"github.com/pelletier/go-toml/v2"
)

const composeFixtureAuth = `{"auth_mode":"chatgpt","OPENAI_API_KEY":null,"tokens":{"id_token":"synthetic-id","access_token":"synthetic-access","refresh_token":"synthetic-refresh"}}`

// Each argv entry ends in NUL, which cannot occur in an argument.
// The final field is Git's HEAD line from the check checkout.
const simulatedImageCheck = `test -x scripts/check-cli-offline
test -z "${CODEX_HOME-}${OPENAI_API_KEY-}"
printf '%s\000' "$0" "$@"
git rev-parse HEAD`

const doctorComposeHelperSentinel = "fixture-doctor-helper-call"

func TestDoctorManagedComposeHelperIdentity(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("Managed Compose readiness requires Linux amd64")
	}
	for _, scenario := range []string{"exact match", "different bytes", "different mode"} {
		t.Run(scenario, func(t *testing.T) {
			f, _ := managedPlanningFixture(t)
			t.Chdir(f.root)
			record, book, err := f.p.verified()
			if err != nil {
				t.Fatal(err)
			}
			helper := filepath.Join(book.Dir, composeEntry)
			helperCall := filepath.Join(book.Dir, doctorComposeHelperSentinel)
			docker := filepath.Join(f.base, "bin", "docker")
			dockerCall := filepath.Join(f.base, "fixture-doctor-docker-call")
			write(t, helperCall, "", 0600)
			write(t, docker, "#!/bin/sh\nprintf called >"+shellArg(dockerCall)+"\n"+
				strings.TrimPrefix(contents(t, docker), "#!/bin/sh\n"), 0700)

			switch scenario {
			case "different bytes":
				// Overwriting the entry preserves its existing mode.
				write(t, helper, "#!/bin/sh\nprintf called >"+shellArg(helperCall)+"\nexit 1\n", 0700)
			case "different mode":
				info, err := os.Stat(helper)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(helper, info.Mode().Perm()^0040); err != nil {
					t.Fatal(err)
				}
			}
			if scenario != "exact match" {
				book, err = f.p.loadCookbook(record.Selection)
				if err != nil {
					t.Fatal(err)
				}
				record.Files = book.Files
				if err := saveJSON(f.p.state, "verified.json", record); err != nil {
					t.Fatal(err)
				}
			}

			stdout, stderr, code := callManagedCLI("doctor")
			if scenario == "exact match" {
				if code != 0 || !strings.Contains(stdout, "PASS Managed launcher: matches") || !strings.Contains(stdout, "PASS Recipe readiness: passed") || !strings.HasSuffix(stdout, "Ready to start: wranglr\n") {
					t.Fatalf("doctor exit %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
				}
				if contents(t, helperCall) != "called" || contents(t, dockerCall) != "called" {
					t.Fatal("readiness did not reach the helper and fake Docker")
				}
				// A managed failure keeps the same decision and calls in both modes.
				write(t, docker, "#!/bin/sh\nprintf 'synthetic-access\\nPRIVATE_DETAIL\\n' >&2\nprintf 'called\\n' >>"+shellArg(dockerCall)+"\nexit 1\n", 0700)
				for _, args := range [][]string{{"doctor"}, {"doctor", "--verbose"}} {
					write(t, dockerCall, "", 0600)
					write(t, helperCall, "", 0600)
					stdout, stderr, code := callManagedCLI(args...)
					if code != 1 || !strings.HasPrefix(stderr, "Recipe readiness failed.") || strings.Contains(stdout, "Ready to start:") ||
						strings.Contains(stdout+stderr, "PRIVATE_DETAIL") || strings.Contains(stdout+stderr, "synthetic-access") ||
						contents(t, helperCall) != "called" || contents(t, dockerCall) != "called\n" {
						t.Fatal(code, stdout, stderr)
					}
					verbose := len(args) == 2
					for _, file := range book.Files {
						if file.Path == composeEntry || file.Path == composeSettingsFile {
							if strings.Contains(stdout, file.Path+" SHA-256 "+file.SHA256) != verbose {
								t.Fatal(stdout)
							}
						}
					}
					assertTranscriptOrder(t, stdout, "PASS Managed launcher:", "PASS Recipe prerequisites:", "docker", "FAIL Recipe readiness:")
					for _, detail := range []string{f.root, book.Dir, "0.172.0", "Failed stage: readiness. Cause: recipe exited with status 1."} {
						if strings.Contains(stdout, detail) != verbose {
							t.Fatal(detail, stdout)
						}
					}
				}
				return
			}
			if code != 1 || !strings.Contains(stdout, "PASS Verified cookbook: personal") || !strings.Contains(stdout, "FAIL Managed launcher:") || !strings.Contains(stdout, "Not checked Recipe readiness:") ||
				strings.Contains(stdout+stderr, "Recipe readiness: passed") ||
				!strings.Contains(stderr, "frozen wranglr-compose matches the running executable") ||
				!strings.Contains(stderr, errStaleManagedLauncher.Error()) {
				t.Fatalf("doctor exit %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
			}
			if contents(t, helperCall) != "" {
				t.Fatal("doctor invoked the rejected helper")
			}
			if _, err := os.Stat(dockerCall); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("expected no Docker call, sentinel stat: %v", err)
			}
		})
	}
}

func managedTestSettings(path string) composeSettings {
	return composeSettings{
		Image: "sha256:" + strings.Repeat("a", 64), AuthFile: path, EngineVersion: "29.0.0", ComposeVersion: "2.40.1",
		SetupCheck: "verify", Checks: []implementationCheck{{Name: "verify", Argv: []string{"/bin/sh", "-c",
			`test -z "${OPENAI_API_KEY-}${CODEX_API_KEY-}${CODEX_HOME-}" || exit 19; test ! -e application.txt && exit 0; case "$(cat application.txt)" in final) exit 0;; intermediate) exit 1;; *) exit 17;; esac`,
		}, FailureExits: []int{1}}, {Name: "literal", Argv: []string{"/bin/sh", "-c", `printf %s "$1"`, "check", "literal ; $argument with spaces"}, FailureExits: []int{}}},
	}
}

func TestManagedComposeReadinessImageVolumes(t *testing.T) {
	for _, tc := range []struct {
		name, config string
		reject       bool
	}{
		{"absent", `{}`, false},
		{"null", `{"Volumes":null}`, false},
		{"empty", `{"Volumes":{}}`, false},
		{"declared", `{"Volumes":{"/data":{}}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			installManagedDockerStub(t, dir)
			write(t, filepath.Join(dir, "image-config.json"), tc.config, 0600)
			e := composeEngine{dir: dir, docker: filepath.Join(dir, "docker"), settings: managedTestSettings("")}
			err := e.readiness(t.Context())
			if tc.reject {
				if err == nil || !strings.Contains(err.Error(), "without implicit image volumes") {
					t.Fatalf("expected image-volume refusal, got %v", err)
				}
			} else if err != nil {
				t.Fatalf("expected a volume-free image to pass, got %v", err)
			}
		})
	}
}

func stageManagedTestKit(ctx context.Context, dir, executable, settings string, pin fileIdentity) error {
	if pin == (fileIdentity{}) {
		var err error
		pin, err = runningComposeLauncher(executable)
		if err != nil {
			return err
		}
	}
	source, binary, err := openComposeLauncher(ctx, executable, pin)
	if err != nil {
		return err
	}
	defer source.Close()
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	raw, err := os.ReadFile(settings)
	if err != nil {
		return err
	}
	raw, err = composePreviewDefaults(raw, "")
	if err != nil {
		return err
	}
	return writeComposePreview(ctx, dir, raw, source, binary, "")
}

func installManagedTestKit(ctx context.Context, stage, executable, destination string, pin fileIdentity) error {
	if pin == (fileIdentity{}) {
		var err error
		pin, err = runningComposeLauncher(executable)
		if err != nil {
			return err
		}
	}
	source, binary, err := openComposeLauncher(ctx, executable, pin)
	if err != nil {
		return err
	}
	defer source.Close()
	preview, err := openComposePreview(stage)
	if err != nil {
		return err
	}
	defer preview.Close()
	files, err := identifyComposePreview(ctx, preview, binary, "")
	if err != nil {
		return err
	}
	return installComposeKit(ctx, preview, files, destination)
}

func TestManagedComposeStagesAndFreezesExactKit(t *testing.T) {
	dir := canonicalTempDir(t)
	stage := filepath.Join(dir, "stage")
	installed := filepath.Join(dir, "personal", "selected")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	settings := managedTestSettings(filepath.Join(dir, "separate-native-login.json"))
	config := filepath.Join(dir, "input.toml")
	data, err := toml.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := stageManagedTestKit(t.Context(), stage, executable, config, fileIdentity{}); err != nil {
		t.Fatal(err)
	}
	if got := contents(t, filepath.Join(stage, composeSettingsFile)); got != "implementation_reviews = true\n"+string(data) {
		t.Fatalf("staged settings did not materialize top-level default: %s", got)
	}
	if contents(t, config) != string(data) {
		t.Fatal("staging edited its settings input")
	}
	if err := installManagedTestKit(t.Context(), stage, executable, installed, fileIdentity{}); err != nil {
		t.Fatal(err)
	}
	if err := installManagedTestKit(t.Context(), stage, executable, installed, fileIdentity{}); !errors.Is(err, os.ErrExist) {
		t.Fatalf("occupied location: %v", err)
	}
	p := project{root: filepath.Join(dir, "consumer"), personal: installed}
	if err := os.Mkdir(p.root, 0700); err != nil {
		t.Fatal(err)
	}
	book, err := p.loadCookbook("personal")
	if err != nil {
		t.Fatal(err)
	}
	if !book.Config.ImplementationReviews || book.Config.ImplementationReviewResolution || book.Config.checkpointEnabled() ||
		!strings.Contains(contents(t, filepath.Join(installed, "cookbook.md")), "three direct focused reviews") {
		t.Fatal("the staged default did not enable only direct reviews")
	}
	if err := book.verifyManagedExecutable(); err != nil {
		t.Fatal(err)
	}
	frozen, err := snapshotCookbook(t.Context(), filepath.Join(dir, "frozen"), book)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"cookbook.md", "wranglr.toml", composeSettingsFile, composeTemplateFile, composeEntry} {
		if _, err := os.Stat(filepath.Join(frozen.Dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(installed, composeSettingsFile), []byte("refresh"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd, clean, err := frozen.recipeCommand(t.Context(), recipeOperation{"inventory", composeArgv("inventory")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clean()
	out, err := cmd.CombinedOutput()
	if err != nil || !bytes.Contains(out, []byte(composeRunner)) {
		t.Fatalf("frozen inventory: %s %v", out, err)
	}
	if err := os.Remove(filepath.Join(frozen.Dir, composeTemplateFile)); err != nil {
		t.Fatal(err)
	}
	cmd, clean, err = frozen.recipeCommand(t.Context(), recipeOperation{"stop", frozen.Config.Stop}, nil)
	if err != nil || cmd == nil {
		t.Fatalf("stop must be independent of the non-stop model: %v", err)
	}
	clean()

	t.Run("explicit false and legacy omission", func(t *testing.T) {
		falseRaw := append([]byte("\"Implementation_Reviews\" = false\n"), data...)
		write(t, config, string(falseRaw), 0600)
		explicit := filepath.Join(dir, "explicit-false")
		fixtureOK(stageManagedTestKit(t.Context(), explicit, executable, config, fileIdentity{}))
		if got := contents(t, filepath.Join(explicit, composeSettingsFile)); got != string(falseRaw) {
			t.Fatalf("explicit false was changed: %s", got)
		}
		assertReviewsOff := func(path string) cookbook {
			t.Helper()
			p.personal = path
			book, err := p.loadCookbook("personal")
			fixtureOK(err)
			if book.Config.ImplementationReviews || book.Config.ImplementationReviewResolution ||
				book.Config.checkpointEnabled() || contents(t, filepath.Join(path, "cookbook.md")) != composeCookbook {
				t.Fatal("reviews, resolution or checkpoints changed")
			}
			return book
		}
		assertReviewsOff(explicit)

		// Recreate a stored kit from the historical raw settings and metadata.
		legacy, err := composeKitMetadata(data, "")
		fixtureOK(err)
		for name, raw := range legacy {
			write(t, filepath.Join(explicit, name), string(raw), 0600)
		}
		loaded := assertReviewsOff(explicit)
		frozenDir := filepath.Join(dir, "legacy-frozen")
		legacyBook, err := snapshotCookbook(t.Context(), frozenDir, loaded)
		fixtureOK(err)
		if legacyBook.Config.ImplementationReviews || legacyBook.Config.ImplementationReviewResolution {
			t.Fatal("freezing enabled reviews or resolution on legacy settings")
		}
		for name, raw := range legacy {
			if contents(t, filepath.Join(frozenDir, name)) != string(raw) {
				t.Fatalf("legacy %s changed during freezing", name)
			}
		}
	})

}

func holdManagedSetupAttempt(t *testing.T, f fixture) (string, setupAttempt) {
	t.Helper()
	dir := filepath.Join(f.p.state, "setup-managed")
	mkdir(t, dir)
	write(t, filepath.Join(dir, "proof.lock"), "", 0600)
	binary, err := runningComposeLauncher(f.tool)
	fixtureOK(err)
	destination, err := f.p.personalDir()
	fixtureOK(err)
	record := setupAttempt{ID: filepath.Base(dir), Root: f.root, LauncherSHA256: binary.SHA256, LauncherMode: binary.Mode, Personal: destination}
	fixtureOK(saveJSON(dir, "attempt.json", record))
	path := filepath.Join(f.p.state, "setup.lock")
	write(t, path, record.ID, 0600)
	lock, err := os.Open(path)
	fixtureOK(err)
	t.Cleanup(func() { lock.Close() })
	fixtureOK(syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB))
	return dir, record
}

func TestManagedComposePreviewCLI(t *testing.T) {
	if runtime.GOOS == "linux" && runtime.GOARCH == "amd64" {
		t.Run("occupied", testManagedComposeOccupiedPreview)
	}
	f := newFixture(t)
	stateHome := filepath.Join(f.base, "state with spaces")
	configHome := filepath.Join(f.base, "config with spaces\nPreview ID: false")
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("XDG_CONFIG_HOME", configHome)
	var err error
	f.p, err = projectAt(f.root)
	fixtureOK(err)
	dir, record := holdManagedSetupAttempt(t, f)
	auth := filepath.Join(f.base, "unprovisioned", "auth.json")
	preview := filepath.Join(dir, composeStage)
	settings := filepath.Join(dir, "settings.toml")
	raw, err := toml.Marshal(managedTestSettings(auth))
	fixtureOK(err)
	write(t, settings, string(raw), 0600)
	dockerCalled := filepath.Join(f.base, "docker-called")
	write(t, filepath.Join(f.base, "bin", "docker"), "#!/bin/sh\ntouch "+shellArg(dockerCalled)+"\nexit 1\n", 0700)
	revision := strings.TrimSpace(git(t, f.root, "rev-parse", "HEAD"))
	token := "before-stage"
	command := func(args ...string) (int, string) {
		if len(args) == 3 && args[0] == "install" {
			args = append(args, revision, token)
		}
		return invoke("", append([]string{"setup-compose", dir}, args...)...)
	}
	reject := func(reason string, args ...string) {
		t.Helper()
		code, out := command(args...)
		if code != 1 || !strings.Contains(out, reason) {
			t.Fatalf("%v: expected %q, got status %d and %s", args, reason, code, out)
		}
		for _, line := range strings.Split(out, "\n") {
			if strings.HasPrefix(line, "Preview ID: ") || strings.HasPrefix(line, "Staged managed Compose at") {
				t.Fatalf("failed %v reported a published preview: %s", args, out)
			}
			if filepath.Dir(line) == preview {
				t.Fatalf("failed %v listed a published preview path: %s", args, out)
			}
		}
		assertAbsent(t, record.Personal)
	}
	stage := func(action string) string {
		t.Helper()
		code, out := command(action, settings)
		lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
		id, ok := strings.CutPrefix(lines[len(lines)-1], "Preview ID: ")
		if code != 0 || !ok || !proposalDigest.MatchString(id) || !strings.Contains(out, fmt.Sprintf("Personal destination: %q", record.Personal)) {
			t.Fatalf("%s: %d %s", action, code, out)
		}
		want := []string{"compose.json", "compose.toml", "cookbook.md", "wranglr-compose", "wranglr.toml"}
		for i, name := range want {
			want[i] = filepath.Join(preview, name)
		}
		if len(lines) != 12 || !slices.Equal(lines[1:6], want) ||
			lines[6] != "Fresh install." || lines[7] != "Launcher SHA-256: "+record.LauncherSHA256 ||
			lines[8] != fmt.Sprintf("Launcher mode: %04o", record.LauncherMode) || lines[9] != "Git revision: "+revision {
			t.Fatalf("%s did not list the five exact published paths and standalone ID: %q", action, out)
		}
		nextToken, ok := strings.CutPrefix(lines[10], "Review token: ")
		if !ok || nextToken == "" || nextToken == token {
			t.Fatalf("stage did not produce a fresh review token: %q", out)
		}
		token = nextToken
		var encoded strings.Builder
		for _, name := range []string{"compose.json", "compose.toml", "cookbook.md", "wranglr-compose", "wranglr.toml"} {
			path := filepath.Join(preview, name)
			info, err := os.Stat(path)
			fixtureOK(err)
			fmt.Fprintf(&encoded, "%s\x00%o\x00%s\n", name, info.Mode(), digestBytes([]byte(contents(t, path))))
		}
		if want := digestBytes([]byte(encoded.String())); id != want {
			t.Fatalf("preview ID = %s, want %s for the five staged files", id, want)
		}
		for _, name := range []string{composeSwap, composeScratch, composeBackup} {
			assertAbsent(t, filepath.Join(dir, name))
		}
		assertAbsent(t, record.Personal)
		return id
	}
	reject("managed login bound to this setup attempt", "stage", settings)
	record.ManagedAuth = auth
	fixtureOK(saveJSON(dir, "attempt.json", record))
	reject("no such file", "restage", settings)
	reject("no such file", "install", "--owner-confirmed", strings.Repeat("a", 64))
	reject("isolated native login file is missing", "stage", settings)
	mkdir(t, filepath.Dir(auth))
	f.provisionComposeLogin(t, auth)
	reject("private direct file", "stage", auth)
	authLink := filepath.Join(dir, "auth-hardlink.toml")
	fixtureOK(os.Link(auth, authLink))
	reject("without aliases", "stage", authLink)
	fixtureOK(os.Remove(authLink))
	settingsAlias := filepath.Join(dir, "settings-alias.toml")
	fixtureOK(os.Symlink(settings, settingsAlias))
	reject("settings must use a canonical path", "stage", settingsAlias)
	fixtureOK(os.Remove(settingsAlias))
	var omitted map[string]any
	fixtureOK(toml.Unmarshal(raw, &omitted))
	delete(omitted, "auth_file")
	input, err := toml.Marshal(omitted)
	fixtureOK(err)
	write(t, settings, string(input), 0600)
	first := stage("stage")
	bound, err := parseComposeSettings([]byte(contents(t, filepath.Join(preview, composeSettingsFile))))
	fixtureOK(err)
	if bound.AuthFile != auth {
		t.Fatalf("omitted auth_file resolved to %q, want %q", bound.AuthFile, auth)
	}
	reject("already exists", "stage", settings)
	write(t, settings, "implementation_reviews = false\n"+string(raw), 0600)
	current := stage("restage")
	if current == first {
		t.Fatal("changed settings reused the old preview ID")
	}
	reject("preview ID differs", "install", "--owner-confirmed", first)
	oldToken := token
	if stage("restage") != current {
		t.Fatal("identical replacement changed the preview ID")
	}
	reject("managed preview review changed", "install", "--owner-confirmed", current, revision, oldToken)
	reject("PREVIEW_ID", "install", "--owner-confirmed")

	// Invalid settings and mismatched pins must leave the current preview usable.
	for _, candidate := range []struct{ input, reason string }{
		{"unknown_settings_key = true\n" + string(raw), "compose.toml requires"},
		{fmt.Sprintf("AUTH_FILE = %q\n%s", auth, strings.Replace(string(raw), auth, filepath.Join(f.base, "wrong auth.json"), 1)), "declare auth_file only once"},
		{strings.Replace(string(raw), auth, filepath.Join(f.base, "wrong auth.json"), 1), "auth_file differs from the managed login"},
	} {
		write(t, settings, candidate.input, 0600)
		reject(candidate.reason, "restage", settings)
		for _, name := range []string{composeSwap, composeScratch, composeBackup} {
			assertAbsent(t, filepath.Join(dir, name))
		}
		if got := contents(t, filepath.Join(preview, composeSettingsFile)); got != "implementation_reviews = false\n"+string(raw) {
			t.Fatalf("failed candidate changed the prior settings: %s", got)
		}
	}
	for _, path := range []string{filepath.Join(f.root, "auth.json"), filepath.Join(stateHome, "wranglr", "jobs", "auth.json")} {
		outOfScope := record
		outOfScope.ManagedAuth = path
		fixtureOK(saveJSON(dir, "attempt.json", outOfScope))
		write(t, settings, strings.Replace(string(raw), auth, path, 1), 0600)
		reject("outside the project", "restage", settings)
		if got := contents(t, filepath.Join(preview, composeSettingsFile)); got != "implementation_reviews = false\n"+string(raw) {
			t.Fatalf("out-of-scope binding changed the prior settings: %s", got)
		}
	}
	fixtureOK(saveJSON(dir, "attempt.json", record))

	for _, name := range []string{"evidence", "handoff.json", composeSwap, composeScratch, composeBackup} {
		path := filepath.Join(dir, name)
		switch name {
		case composeSwap:
			write(t, path, "", 0600)
		case composeScratch, composeBackup:
			mkdir(t, path)
		default:
			// Even dangling proof and handoff symlinks count as occupied.
			fixtureOK(os.Symlink("missing", path))
		}
		reject(name, "stage", settings)
		reject(name, "restage", settings)
		reject(name, "install", "--owner-confirmed", current)
		fixtureOK(os.Remove(path))
	}
	proofLock, err := os.Open(filepath.Join(dir, "proof.lock"))
	fixtureOK(err)
	defer proofLock.Close()
	fixtureOK(syscall.Flock(int(proofLock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB))
	reject("active proof or materialization", "install", "--owner-confirmed", current)
	fixtureOK(syscall.Flock(int(proofLock.Fd()), syscall.LOCK_UN))

	t.Setenv("XDG_CONFIG_HOME", filepath.Join(f.base, "other-config"))
	reject("differs from the active setup prompt", "install", "--owner-confirmed", current)
	t.Setenv("XDG_CONFIG_HOME", configHome)
	// Even an explicitly recorded canonical destination cannot write into
	// job data through an XDG config alias.
	jobState := filepath.Join(stateHome, "wranglr", "jobs")
	mkdir(t, jobState)
	config := filepath.Join(f.base, "alias-config")
	configWranglr := filepath.Join(config, "wranglr")
	mkdir(t, configWranglr)
	fixtureOK(os.Symlink(jobState, filepath.Join(configWranglr, "projects")))
	t.Setenv("XDG_CONFIG_HOME", config)
	aliased := record
	aliased.Personal = filepath.Join(jobState, filepath.Base(record.Personal))
	fixtureOK(saveJSON(dir, "attempt.json", aliased))
	reject("destination must be outside Wranglr state", "install", "--owner-confirmed", current)
	assertAbsent(t, aliased.Personal)
	t.Setenv("XDG_CONFIG_HOME", configHome)
	fixtureOK(saveJSON(dir, "attempt.json", record))

	bad := record
	bad.LauncherSHA256 = strings.Repeat("0", 64)
	fixtureOK(saveJSON(dir, "attempt.json", bad))
	reject("exact executable", "install", "--owner-confirmed", current)
	bad = record
	bad.LauncherMode ^= 0040
	fixtureOK(saveJSON(dir, "attempt.json", bad))
	reject("exact executable", "restage", settings)
	reject("exact executable", "install", "--owner-confirmed", current)
	fixtureOK(saveJSON(dir, "attempt.json", record))

	bad = record
	bad.ManagedAuth = filepath.Join(f.base, "different bound auth.json")
	fixtureOK(saveJSON(dir, "attempt.json", bad))
	reject("auth_file differs from the managed login", "install", "--owner-confirmed", current)
	fixtureOK(saveJSON(dir, "attempt.json", record))

	fixtureOK(os.Remove(auth))
	fixtureOK(os.Symlink(filepath.Join(f.root, "not-an-auth-file"), auth))
	reject("canonical isolated credential path", "install", "--owner-confirmed", current)
	fixtureOK(os.Remove(auth))
	f.provisionComposeLogin(t, auth)

	moved := filepath.Join(dir, "moved-preview")
	fixtureOK(os.Rename(preview, moved))
	fixtureOK(os.Symlink(moved, preview))
	reject("preview must be a private directory", "install", "--owner-confirmed", current)
	fixtureOK(os.Remove(preview))
	fixtureOK(os.Rename(moved, preview))

	book := filepath.Join(preview, "cookbook.md")
	original := contents(t, book)
	write(t, book, "tampered", 0600)
	reject("metadata differs", "install", "--owner-confirmed", current)
	reject("metadata differs", "restage", settings)
	write(t, book, original, 0600)
	fixtureOK(os.Chmod(book, 0644))
	reject("0600", "install", "--owner-confirmed", current)
	fixtureOK(os.Chmod(book, 0600))
	extra := filepath.Join(preview, "extra")
	fixtureOK(os.Link(book, filepath.Join(dir, "cookbook-alias")))
	reject("regular and unaliased", "install", "--owner-confirmed", current)
	fixtureOK(os.Remove(filepath.Join(dir, "cookbook-alias")))
	write(t, extra, "extra", 0600)
	reject("five expected files", "install", "--owner-confirmed", current)
	fixtureOK(os.Remove(extra))
	fixtureOK(os.Remove(book))
	outside := filepath.Join(dir, "outside.md")
	write(t, outside, original, 0600)
	fixtureOK(os.Symlink(outside, book))
	reject("regular and unaliased", "install", "--owner-confirmed", current)
	fixtureOK(os.Remove(book))
	write(t, book, original, 0600)

	mkdir(t, record.Personal)
	keep := filepath.Join(record.Personal, "owner-file")
	write(t, keep, "keep", 0600)
	if code, out := command("install", "--owner-confirmed", current); code != 1 || !strings.Contains(out, "occupied") || contents(t, keep) != "keep" {
		t.Fatalf("occupied install: %d %s", code, out)
	}
	fixtureOK(os.Remove(keep))
	fixtureOK(os.Remove(record.Personal))
	assertAbsent(t, dockerCalled)
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		return
	}
	installManagedDockerStub(t, filepath.Join(f.base, "bin"))
	if code, out := command("install", "--owner-confirmed", current); code != 0 || !strings.Contains(out, "Installed managed Compose") {
		t.Fatalf("current preview install: %d %s", code, out)
	}
	entries, err := os.ReadDir(record.Personal)
	fixtureOK(err)
	if len(entries) != 5 {
		t.Fatalf("installed %d files", len(entries))
	}
	for _, entry := range entries {
		from, to := filepath.Join(preview, entry.Name()), filepath.Join(record.Personal, entry.Name())
		fromInfo, err := os.Stat(from)
		fixtureOK(err)
		toInfo, err := entry.Info()
		fixtureOK(err)
		if fromInfo.Mode() != toInfo.Mode() || contents(t, from) != contents(t, to) {
			t.Fatalf("installation changed %s", entry.Name())
		}
	}
	for _, path := range []string{dockerCalled, filepath.Join(dir, "evidence"),
		filepath.Join(dir, "handoff.json"), filepath.Join(f.p.state, "verified.json")} {
		assertAbsent(t, path)
	}
}

func TestManagedComposeInputCopyFailsClosed(t *testing.T) {
	dir := canonicalTempDir(t)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	path := filepath.Join(dir, "release")
	if err := os.WriteFile(path, []byte("release"), 0700); err != nil {
		t.Fatal(err)
	}
	identity, err := identifyInputFile(t.Context(), root, "release", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("swap"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := streamManagedFile(t.Context(), root, identity, io.Discard); err == nil {
		t.Fatal("changed managed input was admitted")
	}
	if err := os.Truncate(path, implementationByteLimit+1); err != nil {
		t.Fatal(err)
	}
	if err := streamManagedFile(t.Context(), root, identity, io.Discard); err == nil {
		t.Fatal("oversized managed input was admitted")
	}
}

func TestManagedComposeExecutableAncestorAlias(t *testing.T) {
	dir := canonicalTempDir(t)
	bin := filepath.Join(dir, "bin")
	mkdir(t, bin)
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(bin, alias); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(bin, "release")
	executable := filepath.Join(alias, "release")
	release := []byte("approved release")
	write(t, path, string(release), 0700)
	settings, err := toml.Marshal(managedTestSettings(filepath.Join(dir, "unprovisioned.json")))
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "settings.toml")
	write(t, config, string(settings), 0600)
	stage := filepath.Join(dir, "stage")
	pin := fileIdentity{SHA256: digestBytes(release), Mode: 0700}
	if err := stageManagedTestKit(t.Context(), stage, executable, config, pin); err != nil {
		t.Fatal(err)
	}
	if err := installManagedTestKit(t.Context(), stage, executable, filepath.Join(dir, "installed"), pin); err != nil {
		t.Fatal(err)
	}
	assertRefused := func(label, reason string) {
		t.Helper()
		destination := filepath.Join(dir, label+"-install")
		if err := stageManagedTestKit(t.Context(), filepath.Join(dir, label+"-stage"), executable, config, pin); err == nil || !strings.Contains(err.Error(), reason) {
			t.Fatalf("%s staging: %v", label, err)
		}
		if err := installManagedTestKit(t.Context(), stage, executable, destination, pin); err == nil {
			t.Fatalf("%s executable was installed", label)
		}
		assertAbsent(t, destination)
	}
	fixtureOK(os.Chmod(path, 0755))
	assertRefused("mode", "changed before materialization")
	fixtureOK(os.Chmod(path, 0700))
	write(t, path, "replaced release", 0700)
	assertRefused("replaced", "changed before materialization")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(bin, "same-bytes"), string(release), 0700)
	if err := os.Symlink("same-bytes", path); err != nil {
		t.Fatal(err)
	}
	assertRefused("symlink", "managed executable must not be a symlink")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "outside"), string(release), 0700)
	if err := os.Symlink("../outside", path); err != nil {
		t.Fatal(err)
	}
	assertRefused("escape", "escapes")
}

func TestManagedComposePlanAndDispatchLimits(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("host runtime fixture exercises Linux amd64 only")
	}
	_, brief := managedPlanningFixture(t)
	if _, err := preparePlan(brief); err == nil || !strings.Contains(err.Error(), "corrections_per_category = 0") {
		t.Fatalf("default allowance: %v", err)
	}
	positive := int64(1)
	brief.Limits.CorrectionsPerCategory = &positive
	if _, err := preparePlan(brief); err == nil || !strings.Contains(err.Error(), "corrections_per_category = 0") {
		t.Fatalf("positive allowance: %v", err)
	}
	zero := int64(0)
	brief.Limits.CorrectionsPerCategory = &zero
	plan, err := preparePlan(brief)
	if err != nil {
		t.Fatal(err)
	}
	plan.Limits.CorrectionsPerCategory = &positive
	if _, err := plan.seal(planningApproval{}); err == nil || !strings.Contains(err.Error(), "corrections_per_category = 0") {
		t.Fatalf("seal accepted positive allowance: %v", err)
	}
	approval := approveImplementation(t, brief, 600, 0)
	approval.Limits.CorrectionsPerCategory = &positive
	p, err := projectAt(brief.Source)
	if err != nil {
		t.Fatal(err)
	}
	_, book, err := p.verified()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := startImplementation(t.Context(), approval.directory(), jobOutcome{}, approval, book, "fixture"); err == nil || !strings.Contains(err.Error(), "corrections_per_category = 0") {
		t.Fatalf("dispatch accepted positive allowance: %v", err)
	}
}

func TestManagedComposePlanningRevisionHandoff(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("host runtime fixture exercises Linux amd64 only")
	}
	f, brief := managedPlanningFixture(t)
	zero, limit := int64(0), int64(3600)
	brief.Limits = planningLimits{&zero, &limit, ""}
	var plan preparedPlan
	planSuccess(t, brief, &plan, "prepare")
	preparation := filepath.Join(plan.directory(), "prepared.json")
	preparedBytes := contents(t, preparation)
	verificationPath := filepath.Join(f.p.state, "verified.json")
	verifiedBytes := contents(t, verificationPath)
	writeDraft(t, plan, "# First draft\n")
	stale := reviewDraft(t, plan)
	const revised = "# Revised draft\r\n\nExact bytes.\r\n"
	writeDraft(t, plan, revised)
	approval := reviewDraft(t, plan)
	one, active := int64(1), int64(80)
	approval.Consumption = planningConsumption{&one, &active}
	stale.Consumption = approval.Consumption
	planFails(t, stale, "working spec differs", "seal", plan.JobID)
	negative, three := int64(-1), int64(3)
	for _, tc := range []struct {
		count *int64
		want  string
	}{{nil, "known nonnegative"}, {&negative, "known nonnegative"}, {&three, "exceeds the agreed limits"}} {
		bad := approval
		bad.Consumption.Corrections = tc.count
		planFails(t, bad, tc.want, "seal", plan.JobID)
	}
	assertAbsent(t, filepath.Join(plan.directory(), handoffFile))
	assertAbsent(t, filepath.Join(plan.directory(), pendingSeal))

	persisted, err := readJobPreparation(plan.directory())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*preparedPlan)
		ok     bool
	}{
		{"personal only", func(p *preparedPlan) { p.Setup.Runner = "" }, false},
		{"other runner", func(p *preparedPlan) { p.Setup.Runner = "other" }, false},
		{"runner without personal selection", func(p *preparedPlan) { p.Setup.Selection = "" }, false},
		{"incomplete proof", func(p *preparedPlan) { p.Setup.Proof = proofSummary{} }, false},
		{"missing runtime limit", func(p *preparedPlan) { p.Limits.CorrectionsPerCategory = nil }, false},
		{"linked repair", func(p *preparedPlan) { p.Repair = &repairInput{} }, false},
		{"ordinary positive limit", func(p *preparedPlan) { p.Setup.Runner = ""; p.Limits.CorrectionsPerCategory = &one }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := persisted
			tc.change(&plan)
			if err := plan.checkApproval(approval); (err == nil) != tc.ok {
				t.Fatalf("checkApproval: %v, want success=%t", err, tc.ok)
			}
		})
	}

	var sealed approvedPlan
	planSuccess(t, approval, &sealed, "seal", plan.JobID)
	loaded, err := readSealedJob(plan.directory())
	if err != nil || !reflect.DeepEqual(loaded, sealed) || !reflect.DeepEqual(loaded.preparedPlan, plan) ||
		!reflect.DeepEqual(loaded.Approval, approval) || !reflect.DeepEqual(loaded.Limits, planningLimits{&zero, &limit, grantRepair}) ||
		contents(t, preparation) != preparedBytes || contents(t, verificationPath) != verifiedBytes {
		t.Fatalf("reload changed the exact handoff, preparation or setup: %v", err)
	}
	if parent := git(t, plan.Checkout, "rev-list", "--parents", "-n", "1", "HEAD"); parent != sealed.CommitID+" "+brief.BaseID+"\n" {
		t.Fatalf("wrong sealed parent or tip: %q", parent)
	}
	if diff := git(t, plan.Checkout, "diff-tree", "--no-commit-id", "-r", "--name-status", "HEAD"); diff != "A\t"+plan.SpecPath+"\n" {
		t.Fatalf("wrong sealed diff: %q", diff)
	}
	if blob := git(t, plan.Checkout, "cat-file", "blob", sealed.CommitID+":"+plan.SpecPath); blob != revised ||
		loaded.Approval.Binding.SHA256 != digestBytes([]byte(revised)) || stale.Binding.SHA256 == approval.Binding.SHA256 {
		t.Fatalf("wrong approved bytes or digest: %q, %+v", blob, loaded.Approval.Binding)
	}
	if admitted, book, err := admitJob(plan.directory()); err != nil || !reflect.DeepEqual(admitted, loaded) || book.Config.Runner != composeRunner {
		t.Fatalf("unchanged verified setup did not admit: %s %v", book.Config.Runner, err)
	}
	assertUnused := func() {
		t.Helper()
		stdout, stderr, code := callManagedCLI("job", "status", plan.JobID)
		var out jobOutcome
		if err := json.Unmarshal([]byte(stdout), &out); err != nil || code != 0 || out.Outcome != "unused" ||
			!reflect.DeepEqual(out.Consumption, &approval.Consumption) || out.RemainingSeconds == nil || *out.RemainingSeconds != 3520 {
			t.Fatalf("wrong unused accounting: %d %s %s %v", code, stdout, stderr, err)
		}
	}
	assertUnused()
	drift := loaded.Setup
	drift.Proof.ID = "setup-different-proof"
	writeJobRecord(t, f.p.state, "verified.json", drift)
	if _, _, err := admitJob(plan.directory()); err == nil || !strings.Contains(err.Error(), "verified source setup differs") {
		t.Fatalf("mismatched verification admitted: %v", err)
	}
	assertUnused()
	write(t, verificationPath, verifiedBytes, 0600)

	overCap := loaded
	overCap.Approval.Consumption.Corrections = &three
	writeJobRecord(t, plan.directory(), handoffFile, overCap)
	if _, err := readSealedJob(plan.directory()); err == nil || !strings.Contains(err.Error(), "exceeds the agreed limits") {
		t.Fatalf("sealed read accepted an over-cap planning count: %v", err)
	}
	unbound := loaded
	unbound.Setup.Files = nil
	writeJobRecord(t, plan.directory(), "prepared.json", unbound.preparedPlan)
	writeJobRecord(t, plan.directory(), handoffFile, unbound)
	if _, err := readSealedJob(plan.directory()); err == nil || !strings.Contains(err.Error(), "exceeds the agreed limits") {
		t.Fatalf("sealed read granted the Managed allowance without a bound runner: %v", err)
	}

	var capped preparedPlan
	planSuccess(t, brief, &capped, "prepare")
	writeDraft(t, capped, "# At the cap\n")
	atCap := reviewDraft(t, capped)
	two, above := int64(2), limit+1
	atCap.Consumption = planningConsumption{&two, &above}
	planFails(t, atCap, "exceeds the agreed limits", "seal", capped.JobID)
	assertAbsent(t, filepath.Join(capped.directory(), handoffFile))
	atCap.Consumption.ActiveSeconds = &limit
	planSuccess(t, atCap, &sealed, "seal", capped.JobID)
	if _, _, err := admitJob(capped.directory()); err == nil || !strings.Contains(err.Error(), "no remaining active time") {
		t.Fatalf("approval at the active-time cap admitted: %v", err)
	}
}

func managedPlanningFixture(t *testing.T) (fixture, planningBrief) {
	t.Helper()
	return managedPlanningFixtureWithReviews(t, false, []string{"verify", "literal"})
}

func managedPlanningFixtureWithReviews(t *testing.T, reviews bool, checks []string) (fixture, planningBrief) {
	t.Helper()
	return managedPlanningFixtureWithOwner(t, t, reviews, checks)
}

func managedPlanningFixtureWithOwner(t, owner *testing.T, reviews bool, checks []string) (fixture, planningBrief) {
	t.Helper()
	f, brief := sandboxFixtureWithOwner(t, owner, "2", "success", implementationFixtureConfig)
	brief.RequiredChecks = checks
	p, err := projectAt(f.root)
	if err != nil {
		t.Fatal(err)
	}
	var verified verification
	if err := readJSON(p.state, "verified.json", &verified); err != nil {
		t.Fatal(err)
	}
	settings := managedTestSettings(filepath.Join(f.base, "isolated-native-login.json"))
	if slices.Equal(checks, readmeCheckNames) {
		settings.Checks = readmeRunnerChecks
		settings.SetupCheck = "readme-title"
	} else if slices.Equal(checks, stagedFixtureChecks) {
		settings.Checks = slices.Concat(repairCheckPlan[:3], []implementationCheck{{Name: "check-cli-focused", Argv: []string{"./scripts/check-cli-offline", "--focused"}, FailureExits: []int{1}}}, repairCheckPlan[3:])
		settings.SetupCheck = "offline-go"
	} else if slices.Equal(checks, repairCheckNames) {
		settings.Checks = repairCheckPlan
		settings.SetupCheck = "offline-go"
	}
	f.provisionComposeLogin(owner, settings.AuthFile)
	raw, err := toml.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(f.base, "compose-input.toml")
	if err := os.WriteFile(input, fmt.Appendf(nil, "implementation_reviews = %t\n%s", reviews, raw), 0600); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	location, err := p.personalDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(location), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(location, filepath.Join(f.base, "previous-cookbook")); err != nil {
		t.Fatal(err)
	}
	if err := stageManagedTestKit(t.Context(), location, exe, input, fileIdentity{}); err != nil {
		t.Fatal(err)
	}
	book, err := p.loadCookbook("personal")
	if err != nil {
		t.Fatal(err)
	}
	verified.Selection, verified.Runner, verified.Cookbook, verified.Boundary, verified.Files, verified.Prerequisites =
		"personal", composeRunner, book.Dir, book.Config.Boundary, book.Files, book.Config.Prerequisites
	verified.SpecDir = book.SpecDir
	if err := saveJSON(p.state, "verified.json", verified); err != nil {
		t.Fatal(err)
	}
	installManagedDockerStub(t, filepath.Join(f.base, "bin"))
	return f, brief
}

// Managed evidence binds absolute paths. Keep the original trees outside
// those paths and give each serial subtest independent files at the sealed
// locations. The parent owns the environment, cwd (f.base), tools and pinned
// login. Only snapshot quiescent fixtures after their subprocesses have exited.
func (f fixture) seedManagedCases(t, owner *testing.T) func(*testing.T) {
	t.Helper()
	trees := []string{f.root, filepath.Join(f.base, "state"), filepath.Join(f.base, "config")}
	seed := owner.TempDir()
	// Preserve private modes, symlinks and Git object permissions regardless
	// of the caller's umask. Never hard-link back to the seed.
	args := []string{"-a"}
	for _, path := range trees {
		saved := filepath.Join(seed, filepath.Base(path))
		if err := os.Rename(path, saved); err != nil {
			t.Fatal(err)
		}
		args = append(args, saved)
	}
	args = append(args, f.base)
	return func(t *testing.T) {
		t.Helper()
		for _, path := range trees {
			assertAbsent(t, path)
			t.Cleanup(func() {
				if err := os.RemoveAll(path); err != nil {
					t.Error(err)
				}
			})
		}
		if out, err := exec.CommandContext(t.Context(), "cp", args...).CombinedOutput(); err != nil {
			t.Fatalf("copy managed fixture: %v: %s", err, out)
		}
	}
}

const composeFixtureBaseEnv = "WRANGLR_TEST_COMPOSE_BASE"
const composeFixtureLoginFile = "compose-fixture-login.json"

type composeFixtureLogin struct {
	Path          string
	Device, Inode uint64
}

// Keep the inode allocated even if the test unlinks and recreates the path.
// The pin lives in the test process, including across fixture subprocess exits.
func newPinnedLogin(t *testing.T, path string) *os.File {
	t.Helper()
	file := fixtureValue(os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600))
	t.Cleanup(func() { fixtureOK(file.Close()) })
	return file
}

func composeLoginIdentity(path string, file *os.File) composeFixtureLogin {
	stat := fixtureValue(file.Stat()).Sys().(*syscall.Stat_t)
	return composeFixtureLogin{Path: path, Device: uint64(stat.Dev), Inode: uint64(stat.Ino)}
}

func (f fixture) provisionComposeLogin(t *testing.T, path string) {
	t.Helper()
	t.Setenv(composeFixtureBaseEnv, f.base)
	file := newPinnedLogin(t, path)
	fixtureValue(file.WriteString(composeFixtureAuth))
	fixtureOK(saveJSON(f.base, composeFixtureLoginFile, composeLoginIdentity(path, file)))
}

// Fake sign-in may publish a new identity between the probe and inspection.
// Only the fixture that wrote the record can supply a synthetic observation.
func fixtureSetupAuthOwner() composeAuthOwner {
	base := os.Getenv(composeFixtureBaseEnv)
	if base == "" {
		return nil
	}
	return func(path string, stat syscall.Stat_t) uint32 {
		owner := fixtureValue(readComposeFixtureAuthOwner(base))
		if owner == nil {
			return stat.Uid
		}
		return owner(path, stat)
	}
}

func (login composeFixtureLogin) owner(path string, stat syscall.Stat_t) uint32 {
	if path == login.Path && uint64(stat.Dev) == login.Device && uint64(stat.Ino) == login.Inode {
		// Host and guest are distinct users in Docker. The fake guest
		// shares its outer test process's UID with the synthetic source.
		return 65532
	}
	return stat.Uid
}

func readComposeFixtureAuthOwner(dir string) (composeAuthOwner, error) {
	var login composeFixtureLogin
	if err := readJSON(dir, composeFixtureLoginFile, &login); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	return login.owner, nil
}

func stagedComposeFixtureAuthOwner() (composeAuthOwner, error) {
	docker, err := exec.LookPath("docker")
	if err != nil {
		return nil, nil
	}
	// managedPlanningFixtureWithReviews places the shim in the fixture's bin
	// directory and its synthetic source and owner record one level above it.
	return readComposeFixtureAuthOwner(filepath.Dir(filepath.Dir(docker)))
}

func installManagedDockerStub(t *testing.T, bin string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	shim := "#!/bin/sh\nexport " + composeFixtureBaseEnv + "=" + shellArg(filepath.Dir(bin)) + "\nexec " + shellArg(exe) + " fixture-compose-docker \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(shim), 0700); err != nil {
		t.Fatal(err)
	}
}

func TestManagedComposeNetworkCreateStartFailure(t *testing.T) {
	dir := canonicalTempDir(t)
	e := composeEngine{dir: dir, docker: filepath.Join(dir, "private-missing-docker")}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		ctx    context.Context
		cause  error
		status string
	}{
		{t.Context(), os.ErrNotExist, "process could not start"},
		{ctx, context.Canceled, "process canceled"},
	} {
		_, err := e.dockerOutput(tc.ctx, "network", "create")
		if !errors.Is(err, tc.cause) || err.Error() != "Docker network create failed: "+tc.status+", Docker stderr omitted" {
			t.Fatalf("unexpected start failure: %v", err)
		}
	}
}

func TestManagedComposeNetworkCreateOutput(t *testing.T) {
	const known = "Error response from daemon: all predefined address pools have been fully subnetted\n"
	const hostile = "/private/fixture-path token=fixture-secret\x1b[31m\r\n"
	const omitted = "Docker stderr omitted"
	const truncated = "Docker stderr truncated and omitted"
	large := strings.Repeat(hostile, 8*limitedOutputBytes/len(hostile)+1)
	for _, tc := range []struct {
		name, stderr, stdout, finish, want string
	}{
		{"daemon", known, "", "exit 1", "exit status 1, Docker reported address pool exhaustion"},
		{"unknown", known + hostile, "", "exit 27", "exit status 27, " + omitted},
		{"signal", hostile, "", "kill -KILL $$", "process terminated by signal, " + omitted},
		{"at limit", hostile + strings.Repeat("x", limitedOutputBytes-len(hostile)), "", "exit 1", "exit status 1, " + omitted},
		{"oversize", known + large, "", "exit 1", "exit status 1, " + truncated},
		{"stdout overflow", hostile, strings.Repeat("x", limitedOutputBytes+1), "exit 0", "exit status 0, stdout exceeded output limit, " + omitted},
		{"success", "", "  network-id\n", "exit 0", ""},
		{"success with stderr", hostile, "  network-id\n", "exit 0", ""},
		{"success with overflow", large, "  network-id\n", "exit 0", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := canonicalTempDir(t)
			installManagedDockerStub(t, dir)
			e := composeEngine{
				dir: dir, docker: filepath.Join(dir, "docker"), owner: composeOwner{Name: "fixture"},
				settings:  managedTestSettings(filepath.Join(dir, "login.json")),
				authOwner: func(string, syscall.Stat_t) uint32 { return 0 },
			}
			write(t, e.settings.AuthFile, composeFixtureAuth, 0600)
			write(t, filepath.Join(dir, "create-out"), tc.stdout, 0600)
			write(t, filepath.Join(dir, "create-err"), tc.stderr, 0600)
			shim := `#!/bin/sh
echo "$5 $6" >> "$HOME/calls"
if [ "$5 $6" = "network create" ]; then
    cat "$HOME/create-out"
    cat "$HOME/create-err" >&2
    ` + tc.finish + `
fi
`
			write(t, e.docker, shim+strings.TrimPrefix(contents(t, e.docker), "#!/bin/sh\n"), 0700)
			if tc.want == "" {
				got, err := e.dockerOutput(t.Context(), "network", "create", "--label", composeOwnerLabel+"=fixture", "--driver", "bridge", "fixture-network")
				if err != nil || got != "network-id" {
					t.Fatalf("network create returned %q, %v", got, err)
				}
				return
			}
			err := e.run(t.Context(), "turn", nil, io.Discard)
			var stderr bytes.Buffer
			c := cli{err: &stderr}
			if c.composeRecipeStatus(err) != 1 || stderr.String() != "Docker network create failed: "+tc.want+"\n" {
				t.Fatalf("unexpected recipe stderr: %q", stderr.String())
			}
			if tc.finish != "exit 0" {
				var exit *exec.ExitError
				if !errors.As(err, &exit) {
					t.Fatalf("lost exit cause: %v", err)
				}
			}
			if calls := contents(t, filepath.Join(dir, "calls")); !strings.HasSuffix(calls, "network ls\nnetwork create\n") {
				t.Fatalf("unexpected Docker calls: %s", calls)
			}
		})
	}
}

func TestManagedComposeWriterGitIdentity(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("host runtime fixture exercises Linux amd64 only")
	}
	run := func(fault, key string) {
		t.Run(fault+"/"+key, func(t *testing.T) {
			_, brief := managedPlanningFixture(t)
			a := approveImplementation(t, brief, 600, 0)
			write(t, filepath.Join(a.directory(), "fixture-writer-identity-fault"), fault+" "+key, 0600)
			out, stderr, code := callManagedCLI("job", "run", a.JobID, "--implement")
			const reason = "approved writer Git identity could not be verified"
			var result jobOutcome
			if err := json.Unmarshal([]byte(out), &result); err != nil || code == 0 ||
				result.Outcome != "blocked" || result.FailedStep != "turn" || result.Candidate != "" ||
				!strings.HasPrefix(result.Reason, "isolation: "+reason) || strings.Contains(out+stderr, "fixture-private-identity") {
				t.Fatalf("unexpected identity refusal: %d %s %s %v", code, out, stderr, err)
			}
			owner := filepath.Join(a.directory(), "compose-owner")
			trace := contents(t, filepath.Join(owner, "docker-trace"))
			if !strings.Contains(trace, "launch turn\npreflight turn\n") {
				t.Fatalf("turn did not reach preflight: %s", trace)
			}
			if strings.HasPrefix(fault, "effective-") && !strings.Contains(trace, "identity probe "+key+" "+fault+"\n") {
				t.Fatalf("turn did not reach the injected Git var result: %s", trace)
			}
			for _, step := range []string{"copy auth", "native turn", "launch collect", "launch check"} {
				if strings.Contains(trace, step) {
					t.Fatalf("identity refusal reached %s: %s", step, trace)
				}
			}
			attempt := filepath.Join(result.EvidenceDir, "implementation-1")
			turn := filepath.Join(attempt, "turn")
			var refusal struct {
				Kind          string `json:"kind"`
				Reason        string `json:"reason"`
				NoWorkStarted bool   `json:"no_work_started"`
			}
			if err := readJSON(turn, "blocked.json", &refusal); err != nil ||
				refusal.Kind != "isolation" || refusal.Reason != reason || !refusal.NoWorkStarted {
				t.Fatalf("unexpected pre-launch refusal receipt: %+v %v", refusal, err)
			}
			if diagnostic := contents(t, filepath.Join(turn, "stderr")); diagnostic != "" {
				t.Fatalf("identity probe exposed a diagnostic: %q", diagnostic)
			}
			assertAbsent(t, filepath.Join(attempt, "collect"))
		})
	}
	for _, key := range []string{"author.name", "author.email", "committer.name", "committer.email"} {
		run("missing", key)
		run("mismatched", key)
	}
	for _, variable := range []string{"GIT_AUTHOR_IDENT", "GIT_COMMITTER_IDENT"} {
		run("effective-mismatched", variable)
		run("effective-unresolvable", variable)
	}

	testStagedWriterRole(t)
}

func TestManagedComposeRealHostPipeline(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("host runtime fixture exercises Linux amd64 only")
	}
	for _, tc := range []struct{ name, value, expected string }{{"passing", "final", "ready"}, {"failure", "intermediate", "validation_failed"}, {"infrastructure", "other", "blocked"}} {
		t.Run(tc.name, func(t *testing.T) {
			f, brief := managedPlanningFixture(t)
			realCredentials := tc.name == "passing" && os.Geteuid() == 0
			if realCredentials {
				// Only this disposable fixture exposes traversal to the worker
				// and checker. Keep their source and private evidence inaccessible.
				for _, dir := range []string{filepath.Dir(f.base), f.base} {
					if err := os.Chmod(dir, 0711); err != nil {
						t.Fatal(err)
					}
				}
			}
			var corrections int64
			if tc.name == "failure" {
				brief.Limits.ValidationRepairs = "0"
				corrections = 1
			}
			a := approveImplementationWithPlanningCount(t, brief, 600, 0, corrections)
			write(t, filepath.Join(a.directory(), "fixture-candidate"), tc.value, 0600)
			if tc.name == "passing" {
				write(t, filepath.Join(a.directory(), "fixture-writer-shell"), "", 0444)
			}
			if realCredentials {
				for dir := a.directory(); dir != f.base; dir = filepath.Dir(dir) {
					if !strings.HasPrefix(dir, f.base+string(os.PathSeparator)) {
						t.Fatalf("fixture job directory is outside scratch: %s", dir)
					}
					if err := os.Chmod(dir, 0711); err != nil {
						t.Fatal(err)
					}
				}
				native := filepath.Join(a.directory(), "fixture-native")
				executable, err := os.ReadFile(f.tool)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(native, executable, 0555); err != nil {
					t.Fatal(err)
				}
				if err := errors.Join(os.Chmod(native, 0555), os.Chmod(filepath.Join(a.directory(), "fixture-candidate"), 0644)); err != nil {
					t.Fatal(err)
				}
			}
			scratch, origin := filepath.Join(f.base, "explicit-host-scratch"), "explicit"
			if tc.name == "passing" {
				unsetTemp(t)
				scratch, origin = filepath.Join(os.Getenv("XDG_STATE_HOME"), "wranglr", "tmp"), "default"
			} else {
				mkdir(t, scratch)
				t.Setenv("TMPDIR", scratch)
			}
			write(t, filepath.Join(a.directory(), "fixture-check-host-scratch"), scratch+"\n"+origin, 0600)
			stdout, stderr, code := callManagedCLI("job", "run", a.JobID, "--implement")
			var result jobOutcome
			if err := json.Unmarshal([]byte(stdout), &result); err != nil || result.Outcome != tc.expected {
				t.Fatalf("job: expected %s, got code=%d stdout=%s stderr=%s (%v)", tc.expected, code, stdout, stderr, err)
			}
			if result.CleanupPending {
				t.Fatalf("unexpected host checkout or cleanup: %+v", result)
			}
			if !revisionPattern.MatchString(result.Candidate) {
				t.Fatalf("candidate was not returned: %s", stdout)
			}
			if tc.name == "failure" {
				if code != 1 || result.Validation != "check_failed" || result.EvidenceDir == "" ||
					result.ValidationCorrections == nil || *result.ValidationCorrections != 0 ||
					result.Consumption == nil || result.Consumption.Corrections == nil || *result.Consumption.Corrections != 1 {
					t.Fatalf("validation failure lost planning count or gained a runtime retry: %d %s %s", code, stdout, stderr)
				}
				collection, err := readCollectionReceipt(filepath.Join(result.EvidenceDir, "implementation-1", "collect"))
				if err != nil || collection.Candidate != result.Candidate || len(collection.Checks) != 1 {
					t.Fatalf("missing failed candidate check evidence: %+v %v", collection.Checks, err)
				}
				check := collection.Checks[0]
				if exit, err := check.normalExit(); err != nil || exit == nil || *exit != 1 || check.Status != "exit" ||
					check.Name != "verify" || check.Revision != result.Candidate || !check.InputsVerified {
					t.Fatalf("wrong check failure evidence: %+v %v", check, err)
				}
			}
			ownerDir := filepath.Join(a.directory(), "compose-owner")
			var owner composeOwner
			if err := readJSON(ownerDir, composeJournal, &owner); err != nil {
				t.Fatal(err)
			}
			if !owner.Permanent || owner.Container.Name != "" || owner.Network.Name != "" || owner.Volume.Name != "" {
				t.Fatalf("owned resources not removed: %+v", owner)
			}
			trace, err := os.ReadFile(filepath.Join(ownerDir, "docker-trace"))
			if err != nil {
				t.Fatal(err)
			}
			count := 1
			if tc.expected == "ready" {
				count = 2
				collect := filepath.Join(result.EvidenceDir, "implementation-1", "collect")
				receipt, err := readCollectionReceipt(collect)
				if err != nil || receipt.Candidate != result.Candidate || len(receipt.Checks) != 2 {
					t.Fatalf("wrong candidate collection: %+v %v", receipt, err)
				}
				for i, name := range []string{"verify", "literal"} {
					check := receipt.Checks[i]
					if exit, err := check.normalExit(); err != nil || exit == nil || *exit != 0 ||
						check.Status != "exit" || check.Name != name || check.Revision != result.Candidate || !check.InputsVerified {
						t.Fatalf("wrong ordered check evidence: %+v %v", check, err)
					}
					if realCredentials && !strings.Contains(contents(t, filepath.Join(collect, implementationLog(i, "stderr"))), "checker uid=65533 gid=65533\n") {
						t.Fatal("check did not report its actual UID/GID")
					}
				}
				if realCredentials && !strings.Contains(contents(t, filepath.Join(result.EvidenceDir, "implementation-1", "turn", "stderr")), "writer uid=65534 gid=65534\n") {
					t.Fatal("writer did not report its actual UID/GID")
				}
				if log := contents(t, filepath.Join(collect, "check-0002.stdout")); log != "literal ; $argument with spaces" {
					t.Fatalf("literal argv evidence: %q", log)
				}
			}
			if strings.Count(string(trace), "launch turn\n") != 1 || strings.Count(string(trace), "launch check\n") != count {
				t.Fatalf("unexpected native or check launches:\n%s", trace)
			}
			if err := os.Remove(filepath.Join(a.directory(), "execution", "implementation-1", "turn", "turn.json")); err != nil {
				t.Fatal(err)
			}
			if _, stderr, code = callManagedCLI("job", "stop", a.JobID); code != 0 {
				t.Fatalf("repeated explicit stop: %d %s", code, stderr)
			}
		})
	}
}

func TestManagedComposeLegacyProofAndOrdinaryReadiness(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("host runtime fixture exercises Linux amd64 only")
	}
	f, brief := managedPlanningFixture(t)
	p, err := projectAt(brief.Source)
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(f.root)
	dir, attempt := holdManagedSetupAttempt(t, f)
	auth := filepath.Join(f.base, "isolated-native-login.json")
	verifiedPath := filepath.Join(p.state, "verified.json")
	verified := contents(t, verifiedPath)
	fixtureOK(os.Remove(auth))
	dockerCalled := filepath.Join(f.base, "unexpected-docker-call")
	bin := filepath.Join(f.base, "bin")
	write(t, filepath.Join(bin, "docker"), "#!/bin/sh\ntouch "+shellArg(dockerCalled)+"\nexit 1\n", 0700)
	args := []string{"setup-proof", dir, "personal", "--owner-confirmed"}
	bound := attempt
	bound.ManagedAuth = auth
	fixtureOK(saveJSON(dir, "attempt.json", bound))
	settings := filepath.Join(f.p.personal, composeSettingsFile)
	installed := contents(t, settings)
	other := filepath.Join(f.base, "substituted-auth.json")
	write(t, other, composeFixtureAuth, 0600)
	write(t, settings, strings.Replace(installed, auth, other, 1), 0600)
	expect(t, 1, "auth_file differs from the managed login", args...)
	write(t, settings, installed, 0600)
	fixtureOK(saveJSON(dir, "attempt.json", attempt))

	expect(t, 1, "isolated native login file is missing", args...)
	f.provisionComposeLogin(t, auth)
	fixtureOK(os.Chmod(auth, 0644))
	expect(t, 1, "isolated native login file is unsafe", args...)
	for _, path := range []string{dockerCalled, filepath.Join(dir, "evidence"), filepath.Join(dir, "handoff.json")} {
		assertAbsent(t, path)
	}
	fixtureOK(os.Chmod(auth, 0600))
	installManagedDockerStub(t, bin)
	expect(t, 0, "Setup proof and cleanup confirmed. Type /exit now to save verification, then run wranglr doctor to check setup or wranglr to start.", args...)
	var handoff setupHandoff
	fixtureOK(readJSON(dir, "handoff.json", &handoff))
	if !handoff.Verified.Proof.complete() || contents(t, verifiedPath) != verified {
		t.Fatal("successful managed proof did not leave verification pending in its handoff")
	}
	data, err := os.ReadFile(filepath.Join(dir, "compose-owner", "docker-trace"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "launch prepare\nlaunch proof-validate\nlaunch read-only-probe\nlaunch read-only-turn\npreflight turn\nnative turn\nlaunch read-only-turn\npreflight turn\nnative turn\nlaunch proof-collect\n") {
		t.Fatalf("wrong proof step order: %s", data)
	}
	fixtureOK(os.Remove(auth))
	expect(t, 0, "Recipe readiness: passed", "doctor")
	f.provisionComposeLogin(t, auth)
	a := approveImplementationWithPlanningCount(t, brief, 600, 0, 1)
	stdout, stderr, code := callManagedCLI("job", "run", a.JobID)
	var result jobOutcome
	if err := json.Unmarshal([]byte(stdout), &result); err != nil || code != 0 || result.Outcome != "ready" || result.CleanupPending {
		t.Fatalf("v2 readiness: %d %s %s %v", code, stdout, stderr, err)
	}
	record := readExecution(t, a)
	if record.Version != 1 || record.ElapsedActiveSeconds == nil || *record.ElapsedActiveSeconds <= 0 {
		t.Fatalf("missing readiness timing: %+v", record)
	}
	total := *a.Approval.Consumption.ActiveSeconds + *record.ElapsedActiveSeconds
	remaining := *a.Limits.ActiveSeconds - total
	trace := filepath.Join(a.directory(), "compose-owner", "docker-trace")
	before := contents(t, trace)
	for _, command := range []string{"status", "stop", "stop", "run"} {
		stdout, stderr, code := callManagedCLI("job", command, a.JobID)
		wantOutcome, wantCode, wantPrior := "ready", 0, ""
		if command == "run" {
			wantOutcome, wantCode, wantPrior = "already_attempted", 1, "ready"
		}
		var out jobOutcome
		if err := json.Unmarshal([]byte(stdout), &out); err != nil || code != wantCode || out.Outcome != wantOutcome ||
			out.PriorOutcome != wantPrior || out.CleanupPending || out.BoundaryState != "removed" ||
			out.Consumption == nil || !reflect.DeepEqual(*out.Consumption, planningConsumption{a.Approval.Consumption.Corrections, &total}) ||
			out.RemainingSeconds == nil || *out.RemainingSeconds != remaining || out.ReservedSeconds != 0 {
			t.Fatalf("job %s lost readiness outcome or accounting: %d %s %s %v", command, code, stdout, stderr, err)
		}
	}
	if contents(t, trace) != before {
		t.Fatal("status, stop or repeated run launched another recipe")
	}

	zero, two, three := int64(0), int64(2), int64(3)
	for _, tc := range []struct {
		name    string
		version int
		runner  string
		count   int64
		ok      bool
	}{
		{"managed at cap", 1, composeRunner, two, true},
		{"managed over cap", 1, composeRunner, three, false},
		{"ordinary zero", 1, "", zero, true},
		{"ordinary over zero", 1, "", 1, false},
		{"checkpoint zero", 2, composeRunner, zero, true},
		{"checkpoint over zero", 2, composeRunner, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := record
			r.Version, r.Setup.Runner, r.CarriedConsumption.Corrections = tc.version, tc.runner, &tc.count
			if r.Version == 2 {
				r.Checkpoint = &checkpointExecution{}
			}
			if got := r.validConsumption(); got != tc.ok {
				t.Fatalf("validConsumption=%t, want %t", got, tc.ok)
			}
		})
	}
	record.Setup.Files = nil
	if record.validConsumption() {
		t.Fatal("readiness accounting granted the Managed allowance without a bound runner")
	}
}

func TestManagedComposeCheckExitObservation(t *testing.T) {
	for _, tc := range []struct {
		script, status string
		code           int
		timeout        time.Duration
	}{
		{"exit 124", "exit", 124, time.Second},
		{"kill -TERM $$", "signal", -1, time.Second},
		{"while :; do :; done", "timeout", -1, 20 * time.Millisecond},
	} {
		t.Run(tc.status, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), tc.timeout)
			defer cancel()
			cmd := exec.CommandContext(ctx, "/bin/sh", "-c", tc.script)
			cmd.SysProcAttr = composeFixtureProcessGroup()
			dir := t.TempDir()
			res, err := captureComposeProcess(ctx, cmd, dir, "stdout", "stderr", func() error { return nil })
			if err != nil || res.Status != tc.status || tc.code >= 0 && (res.Exit == nil || *res.Exit != tc.code) ||
				tc.code < 0 && res.Exit != nil {
				t.Fatalf("observation: %+v %v", res, err)
			}
			for _, name := range []string{"stdout", "stderr"} {
				info, err := os.Stat(filepath.Join(dir, name))
				if err != nil || info.Size() != 0 {
					t.Fatalf("expected empty original %s: %v", name, err)
				}
			}
		})
	}
}

func callManagedCLI(args ...string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	code := (cli{in: strings.NewReader(""), out: &stdout, err: &stderr}).run(args)
	return stdout.String(), stderr.String(), code
}

func composeFixtureProcessGroup() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setpgid: true} }

type composeDockerFixture struct {
	home string
}

type composeDockerObject struct {
	composeResource
	Action string
}

func runManagedDockerFixture(args []string) error {
	home := os.Getenv("HOME")
	if len(args) < 6 || args[0] != "--config" || args[1] != filepath.Join(home, "docker-client") ||
		args[2] != "--host" || args[3] != composeSocket || os.Getenv("DOCKER_HOST") != "" || os.Getenv("OPENAI_API_KEY") != "" {
		return fmt.Errorf("ambient Docker configuration leaked or invalid command: %v", args)
	}
	f := composeDockerFixture{home}
	args = args[4:]
	switch args[0] {
	case "info":
		if f.reviewFault() == "terminal-wrong-daemon" {
			fmt.Println("fixture-other-daemon")
			return nil
		}
		fmt.Println("fixture-daemon")
	case "version":
		if f.reviewFault() == "terminal-readiness" {
			return errors.New("fixture interrupted before terminal resource dispatch")
		}
		fmt.Println("29.0.0")
	case "image":
		if len(args) != 5 || args[1] != "inspect" || args[2] != "--format" {
			return fmt.Errorf("unexpected fixture image inspection %v", args)
		}
		if err := f.reviewIntentFault(); err != nil {
			return err
		}
		config := map[string]any{}
		if err := readJSON(home, "image-config.json", &config); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		format, err := template.New("inspect").Option("missingkey=error").Funcs(template.FuncMap{
			"json": func(value any) (string, error) {
				data, err := json.Marshal(value)
				return string(data), err
			},
		}).Parse(args[3])
		if err != nil {
			return err
		}
		return format.Execute(os.Stdout, map[string]any{"Id": args[4], "Os": "linux", "Architecture": "amd64", "Config": config})
	case "network", "volume", "container":
		return f.resource(args[0], args[1:])
	case "compose":
		if args[1] == "version" {
			fmt.Println("2.40.1")
			return nil
		}
		return f.createContainer(args)
	default:
		return fmt.Errorf("unexpected fixture Docker command %v", args)
	}
	return nil
}

func (f composeDockerFixture) resource(kind string, args []string) error {
	path := kind + ".json"
	var obj composeDockerObject
	read := readJSON(f.home, path, &obj)
	last := args[len(args)-1]
	if kind == "container" && (args[0] == "stop" || args[0] == "rm") {
		path := filepath.Join(f.home, "fixture-retention-container-operations")
		trace, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
		if err == nil {
			_, err := fmt.Fprintf(trace, "%s %s\n", args[0], last)
			if err := errors.Join(err, trace.Close()); err != nil {
				return err
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	switch args[0] {
	case "ls":
		if read == nil {
			if filter := slices.Index(args, "--filter"); filter >= 0 {
				key, value, _ := strings.Cut(strings.TrimPrefix(args[filter+1], "label="), "=")
				labels := obj.Labels
				if kind == "container" {
					labels = obj.Config.Labels
				}
				if labels[key] != value {
					return nil
				}
			}
			if slices.Contains(args, "{{.ID}}") {
				fmt.Println(obj.ID)
			} else {
				fmt.Println(strings.TrimPrefix(obj.Name, "/"))
			}
		}
		if errors.Is(read, os.ErrNotExist) {
			return nil
		}
		return read
	case "create":
		obj.Name = last
		obj.ID = digestBytes([]byte(last))
		obj.Driver = "local"
		if kind == "network" {
			obj.Driver = "bridge"
			obj.Containers = make(map[string]json.RawMessage)
		}
		obj.Labels = map[string]string{composeOwnerLabel: strings.TrimPrefix(args[2], composeOwnerLabel+"=")}
		if kind == "volume" {
			obj.Mountpoint = filepath.Join(f.home, "fake-volume")
			if err := os.Mkdir(obj.Mountpoint, 0700); err != nil {
				return err
			}
		}
		if err := saveJSON(f.home, path, obj); err != nil {
			return err
		}
		fmt.Println(obj.ID)
		if _, err := os.Stat(filepath.Join(f.home, "fixture-lost-"+kind)); err == nil {
			return errors.New("fixture lost create acknowledgement")
		}
	case "inspect":
		if read != nil || (last != obj.Name && last != obj.ID && last != strings.TrimPrefix(obj.Name, "/")) {
			return errors.New("exact resource absent")
		}
		if kind == "container" {
			if fault, err := os.ReadFile(filepath.Join(f.home, "fixture-task-limit")); err == nil {
				raw := fixtureValue(json.Marshal(obj))
				var data map[string]json.RawMessage
				fixtureOK(json.Unmarshal(raw, &data))
				var host map[string]json.RawMessage
				fixtureOK(json.Unmarshal(data["HostConfig"], &host))
				if string(fault) == "missing" {
					delete(host, "PidsLimit")
				} else {
					host["PidsLimit"] = fault
				}
				data["HostConfig"] = fixtureValue(json.Marshal(host))
				return json.NewEncoder(os.Stdout).Encode(data)
			}
			switch f.reviewFault() {
			case "retention-container-inspect-fails":
				return errors.New("fixture cannot inspect listed container")
			case "retention-container-inspect-malformed":
				_, err := fmt.Fprintln(os.Stdout, "{")
				return err
			}
		}
		return json.NewEncoder(os.Stdout).Encode(obj)
	case "start":
		if read != nil || obj.ID != last {
			return errors.New("unknown container")
		}
		obj.State.Status, obj.State.Pid = "running", 123
		if err := saveJSON(f.home, path, obj); err != nil {
			return err
		}
		if _, err := os.Stat(filepath.Join(f.home, "fixture-lost-start")); err == nil {
			return errors.New("fixture lost start response")
		}
		if err := f.launch(obj); err != nil {
			var failure composeOfflineFailure
			if errors.As(err, &failure) {
				obj.State.Status, obj.State.Pid, obj.State.ExitCode = "exited", 0, int(failure)
				return errors.Join(err, saveJSON(f.home, path, obj))
			}
			trace, _ := os.OpenFile(filepath.Join(f.home, "docker-trace"), os.O_APPEND|os.O_WRONLY, 0600)
			if trace != nil {
				_, _ = fmt.Fprintln(trace, err)
				_ = trace.Close()
			}
			return err
		}
		if obj.Action == composeReviewClear {
			if err := f.reviewCaptureFault(); err != nil {
				return err
			}
		}
		if fault := f.reviewFault(); obj.Action == composeReviewTurn && (fault == "terminal-attach-loss" || fault == "terminal-partial-attach") {
			trace, err := os.ReadFile(filepath.Join(f.home, "docker-trace"))
			if err != nil {
				return err
			}
			if bytes.Contains(trace, []byte("review fixture correctness ")) {
				if fault == "terminal-partial-attach" {
					obj.State.Status, obj.State.Pid, obj.State.ExitCode = "exited", 0, 0
					if err := saveJSON(f.home, path, obj); err != nil {
						return err
					}
					log, err := os.OpenFile(filepath.Join(f.home, "docker-trace"), os.O_APPEND|os.O_WRONLY, 0600)
					if err != nil {
						return err
					}
					_, err = fmt.Fprintln(log, "fixture persisted guest exited with status 0 before attach failure")
					return errors.Join(err, log.Close(), errors.New("fixture lost attach after sending review entries without a footer"))
				}
				return errors.New("fixture lost attach acknowledgement after sending the complete review archive")
			}
		}
		if obj.Action == composeReviewTurn && f.reviewFault() == "transport-loss" {
			return errors.New("fixture lost review acknowledgement after native execution")
		}
		if composeModelTurn(obj.Action) {
			if _, err := os.Stat(filepath.Join(filepath.Dir(f.home), "fixture-lost-after-turn")); err == nil {
				if _, err := os.Stat(filepath.Join(filepath.Dir(f.home), "fixture-retention-dirty")); err == nil {
					// Model transport loss that leaves the container's tmpfs alive
					// after the guest has refreshed the private copy.
					home := filepath.Join(f.home, "fake-tmpfs", "codex")
					fixtureOK(os.MkdirAll(home, 0700))
					fixtureOK(os.WriteFile(filepath.Join(home, composeNativeAuthName), []byte("synthetic rotated login"), 0600))
					fixtureOK(os.WriteFile(filepath.Join(home, "refresh-sidecar"), []byte("synthetic refresh sidecar"), 0600))
				}
				return errors.New("fixture lost acknowledgement after native execution")
			}
		}
		obj.State.Status, obj.State.Pid = "exited", 0
		return saveJSON(f.home, path, obj)
	case "stop":
		if read != nil || obj.ID != last {
			return errors.New("unknown container")
		}
		obj.State.Status, obj.State.Pid = "exited", 0
		return saveJSON(f.home, path, obj)
	case "rm":
		if kind == "volume" && f.reviewFault() == "terminal-lost-removal" {
			return errors.New("fixture refuses terminal volume removal")
		}
		if read != nil || (kind == "volume" && obj.Name != last || kind != "volume" && obj.ID != last) {
			return errors.New("wrong resource removal target")
		}
		if _, err := os.Stat(filepath.Join(f.home, "fixture-deny-remove")); err == nil {
			return errors.New("fixture cleanup refused")
		}
		if kind == "network" && (len(args) != 2 || len(obj.Containers) != 0) {
			return errors.New("fixture bridge removal requires a non-forced request and no attached endpoints")
		}
		if kind == "container" && obj.Action == composeReviewTurn && f.reviewFault() == "retention-review-reap" {
			return errors.New("fixture interrupted before review container removal")
		}
		if kind == "container" && f.reviewFault() == "retention-container-remove-refused" {
			return errors.New("fixture refused to remove the verified writer")
		}
		if kind == "volume" {
			if err := os.RemoveAll(filepath.Join(f.home, "fake-volume")); err != nil {
				return err
			}
		}
		if kind == "container" {
			if err := os.RemoveAll(filepath.Join(f.home, "fake-tmpfs")); err != nil {
				return err
			}
		}
		if err := os.Remove(filepath.Join(f.home, path)); err != nil {
			return err
		}
		if kind == "container" {
			switch f.reviewFault() {
			case "volume-disappears-after-container-removal":
				return errors.Join(os.Remove(filepath.Join(f.home, "volume.json")), os.RemoveAll(filepath.Join(f.home, "fake-volume")))
			case "volume-mountpoint-changed-after-container-removal":
				var volume composeDockerObject
				if err := readJSON(f.home, "volume.json", &volume); err != nil {
					return err
				}
				volume.Mountpoint += "-suspect"
				return saveJSON(f.home, "volume.json", volume)
			}
		}
	default:
		return fmt.Errorf("unexpected fixture resource command %s %v", kind, args)
	}
	return nil
}

func (f composeDockerFixture) createContainer(args []string) error {
	if _, err := os.Stat(filepath.Join(f.home, "fixture-stage-create")); err == nil {
		if err := os.WriteFile(filepath.Join(f.home, "fixture-stage-create-ready"), nil, 0600); err != nil {
			return err
		}
		time.Sleep(time.Minute)
		return errors.New("fixture create was not cancelled")
	}
	file := filepath.Join(f.home, "model.json")
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var model struct {
		Services map[string]struct {
			Image             string
			Container         string `json:"container_name"`
			PidsLimit         int64  `json:"pids_limit"`
			Network           string `json:"network_mode"`
			Command, Networks []string
			Tmpfs             []string
			Labels            map[string]string
			Volumes           []struct {
				Type, Source, Target string
				RO                   bool `json:"read_only"`
				Volume               struct{ Subpath string }
			}
		}
		Volumes, Networks map[string]struct{ Name string }
	}
	if err := json.Unmarshal(data, &model); err != nil {
		return err
	}
	s := model.Services["job"]
	var obj composeDockerObject
	obj.Name, obj.ID, obj.Image = "/"+s.Container, digestBytes([]byte(s.Container)), s.Image
	obj.Config.Labels = s.Labels
	obj.Config.Labels["com.docker.compose.project"] = args[2]
	obj.Config.Labels["com.docker.compose.service"] = "job"
	obj.Config.User, obj.Config.OpenStdin = "0:0", true
	obj.HostConfig.PidsLimit = s.PidsLimit
	want := int64(512)
	if s.Command[2] == "check" || s.Command[2] == "proof-validate" {
		want = 1024
	}
	if s.PidsLimit != want {
		return fmt.Errorf("unexpected task limit %d for %s", s.PidsLimit, s.Command[2])
	}
	obj.HostConfig.ReadonlyRootfs = true
	obj.HostConfig.Tmpfs = map[string]string{}
	for _, mount := range s.Tmpfs {
		path, options, _ := strings.Cut(mount, ":")
		obj.HostConfig.Tmpfs[path] = options
	}
	obj.HostConfig.NetworkMode = s.Network
	if len(s.Networks) > 0 {
		obj.HostConfig.NetworkMode = model.Networks[s.Networks[0]].Name
	}
	obj.Path, obj.Args = composeGuestBinary, s.Command
	obj.Action = s.Command[2]
	obj.State.Status = "created"
	var volume composeDockerObject
	if err := readJSON(f.home, "volume.json", &volume); err != nil {
		return err
	}
	for _, m := range s.Volumes {
		item := struct {
			Type, Name, Source, Destination string
			RW                              bool
		}{Type: m.Type, Source: m.Source, Destination: m.Target, RW: !m.RO}
		mount := composeVolumeMount{Type: m.Type, Source: m.Source, Target: m.Target, ReadOnly: m.RO}
		if m.Type == "volume" {
			item.Name = model.Volumes[m.Source].Name
			item.Source = volume.Mountpoint
			mount.Source = item.Name
			mount.VolumeOptions.Subpath = m.Volume.Subpath
			if obj.Action == composeReviewProbe && f.reviewFault() == "mount-alias" {
				item.RW = true
			}
		}
		obj.HostConfig.Mounts = append(obj.HostConfig.Mounts, mount)
		obj.Mounts = append(obj.Mounts, item)
	}
	if err := saveJSON(f.home, "container.json", obj); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(f.home, "fixture-lost-container")); err == nil {
		return errors.New("fixture lost create acknowledgement")
	}
	return nil
}

func (f composeDockerFixture) writerIdentityFault(dir, fault, key string) error {
	checkout := filepath.Join(dir, "checkout")
	args := []string{"config", "--local", "--unset-all", key}
	if fault == "mismatched" {
		args = []string{"config", "--local", key, "fixture-private-identity"}
	}
	if _, err := composeGitOutput(context.Background(), checkout, args...); err != nil {
		return err
	}
	// Reach the behavioral gate with otherwise matching prepared metadata.
	private := filepath.Join(dir, ".runner")
	var state composeGuestState
	if err := readJSON(private, "state.json", &state); err != nil {
		return err
	}
	if fault == "missing" {
		id := state.Identity
		name, email := id.AuthorName, id.AuthorEmail
		if strings.HasPrefix(key, "committer.") {
			name, email = id.CommitterName, id.CommitterEmail
		}
		for k, v := range map[string]string{"user.name": name, "user.email": email} {
			if _, err := composeGitOutput(context.Background(), checkout, "config", "--local", k, v); err != nil {
				return err
			}
		}
	}
	config, err := os.ReadFile(filepath.Join(checkout, ".git", "config"))
	if err != nil {
		return err
	}
	state.GitConfig = digestBytes(config)
	return replaceJSON(private, "state.json", ".fixture-", state, false)
}

func (f composeDockerFixture) launch(obj composeDockerObject) error {
	if _, err := os.Stat(filepath.Join(f.home, "fixture-stage-active")); err == nil {
		for _, mount := range obj.Mounts {
			if mount.Destination != composeGuestBinary {
				continue
			}
			file, err := os.Open(mount.Source)
			if err != nil {
				return err
			}
			defer file.Close()
			var magic [4]byte
			if _, err := io.ReadFull(file, magic[:]); err != nil || string(magic[:]) != "\x7fELF" {
				return errors.New("fixture could not use the mounted binary")
			}
			if err := os.WriteFile(filepath.Join(f.home, "fixture-stage-active-ready"), nil, 0600); err != nil {
				return err
			}
			_, err = io.Copy(io.Discard, os.Stdin)
			return errors.Join(err, errors.New("fixture guest was not cancelled"))
		}
		return errors.New("fixture guest executable was not mounted")
	}
	action := obj.Action
	var source string
	for _, mount := range obj.Mounts {
		if mount.Destination == composeGuestAuth {
			source = mount.Source
		}
	}
	if (source != "") != composeModelTurn(action) {
		return errors.New("fixture expected an isolated login bind on the native turn only")
	}
	if source == "" && composeOfflineOperation(action) {
		source = filepath.Join(f.home, "absent-offline-login")
	}
	var authOwner composeAuthOwner
	if composeModelTurn(action) {
		var err error
		base := os.Getenv(composeFixtureBaseEnv)
		if base == "" {
			// Custom fault shims use the source at the fixture root.
			base = filepath.Dir(source)
		}
		authOwner, err = readComposeFixtureAuthOwner(base)
		if err != nil {
			return err
		}
	}
	trace, err := os.OpenFile(filepath.Join(f.home, "docker-trace"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintln(trace, "launch", action)
	_ = trace.Close()
	dir := filepath.Join(f.home, "fake-volume")
	if action == "proof-validate" {
		if _, err := os.Stat(filepath.Join(filepath.Dir(f.home), "fixture-missing-prepared-state")); err == nil {
			if err := os.Remove(filepath.Join(dir, ".runner", "state.json")); err != nil {
				return err
			}
		}
	}
	if composeModelTurn(action) {
		if _, err := os.Stat(filepath.Join(filepath.Dir(f.home), "fixture-replace-login")); err == nil {
			var state composeGuestState
			if err := readJSON(filepath.Join(dir, ".runner"), "state.json", &state); err != nil {
				return err
			}
			if state.Session != "" {
				if err := os.WriteFile(source, []byte(composeFixtureAuth+"\n"), 0600); err != nil {
					return err
				}
			}
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	fixtureNative := filepath.Join(filepath.Dir(f.home), "fixture-native")
	_, nativeErr := os.Stat(fixtureNative)
	realCredentials := nativeErr == nil
	if realCredentials {
		exe = fixtureNative
		for _, path := range []string{f.home, dir} {
			if err := os.Chmod(path, 0711); err != nil {
				return err
			}
		}
	}
	var identityFault, identityTarget string
	if action == "turn" {
		raw, err := os.ReadFile(filepath.Join(filepath.Dir(f.home), "fixture-writer-identity-fault"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		identityFault, identityTarget, _ = strings.Cut(string(raw), " ")
		if identityFault == "missing" || identityFault == "mismatched" {
			if err := f.writerIdentityFault(dir, identityFault, identityTarget); err != nil {
				return err
			}
		}
	}
	g := composeGuestRun{dir: dir, action: action, codex: exe, nativeDir: filepath.Join(f.home, "fake-tmpfs"),
		reviewViewDir: filepath.Join(dir, filepath.Base(composeReviewView)),
		reviewMount: func(ctx context.Context, p composeDiscovery, req jobRequest) error {
			if f.reviewFault() == "terminal-preparation-refusal" {
				return errComposeReadOnlyMount
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(f.home), "fixture-review-mount-refusal")); err == nil {
				return errComposeReadOnlyMount
			}
			return verifyComposeTree(ctx, filepath.Join(p.checkout, "checkout"), req.Review.Candidate)
		},
		authSource: source,
		authOwner:  authOwner,
		chown:      func(string, int) error { return nil }, protect: func(p composeDiscovery) error {
			for path := range p.files {
				if err := os.Chmod(filepath.Join(p.dir, path), 0640); err != nil {
					return err
				}
			}
			return nil
		},
		preflight: func(ctx context.Context, p composeDiscovery) error {
			if err := p.checkFiles(ctx); err != nil {
				return err
			}
			if err := requireAbsent(p.home, composeNativeAuthName); err != nil {
				return errors.New("native preflight had access to a staged login copy")
			}
			if action == "prepare" {
				if _, err := os.Stat(filepath.Join(filepath.Dir(f.home), "fixture-missing-model-tools")); err == nil {
					return errors.Join(errComposeModelTools, errors.New("private fixture diagnostic"))
				}
			}
			if composeModelTurn(action) {
				trace, err := os.OpenFile(filepath.Join(f.home, "docker-trace"), os.O_APPEND|os.O_WRONLY, 0600)
				if err != nil {
					return err
				}
				_, err = fmt.Fprintln(trace, "preflight turn")
				if err := errors.Join(err, trace.Close()); err != nil {
					return err
				}
				if _, err := os.Stat(filepath.Join(filepath.Dir(f.home), "fixture-refuse-turn-preflight")); err == nil {
					return errors.New("native discovery was intentionally refused")
				}
			}
			return nil
		},
		readOnly: func(ctx context.Context, p composeDiscovery, head string) error {
			if !composeReadOnlyAction(action) {
				return errors.New("mount probe must use the managed read-only view")
			}
			if err := requireAbsent(p.home, composeNativeAuthName); err != nil {
				return errors.New("mount probe ran after copying login")
			}
			if action == composeReadOnlyTurn {
				if _, err := os.Stat(filepath.Join(filepath.Dir(f.home), "fixture-refuse-read-only-turn")); err == nil {
					return errComposeReadOnlyMount
				}
			}
			return verifyComposeTree(ctx, p.checkout, head)
		},
		reap: func() error { return nil },
	}
	if realCredentials {
		g.chown, g.protect = composeChownTree, protectComposeNative
	} else {
		g.identityProbe = func(cmd *exec.Cmd) error {
			if slices.Equal(cmd.Args[1:], []string{"var", identityTarget}) {
				trace, err := os.OpenFile(filepath.Join(f.home, "docker-trace"), os.O_APPEND|os.O_WRONLY, 0600)
				if err != nil {
					return err
				}
				_, err = fmt.Fprintln(trace, "identity probe", identityTarget, identityFault)
				if err := errors.Join(err, trace.Close()); err != nil {
					return err
				}
				switch identityFault {
				case "effective-mismatched":
					_, err := fmt.Fprintln(cmd.Stdout, "fixture-private-identity <fixture@example.test> 123 +0000")
					return err
				case "effective-unresolvable":
					return errors.New("fixture-private-identity cannot be resolved")
				}
			}
			// Portable coverage can use the current user. The privileged
			// positive fixture exercises the original credential transition.
			cmd.SysProcAttr.Credential = nil
			return cmd.Run()
		}
	}
	chown := g.chown
	g.chown = func(path string, uid int) error {
		if action == "turn" && filepath.Base(path) == composeNativeAuthName {
			trace, err := os.OpenFile(filepath.Join(f.home, "docker-trace"), os.O_APPEND|os.O_WRONLY, 0600)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(trace, "copy auth")
			if err := errors.Join(err, trace.Close()); err != nil {
				return err
			}
		}
		return chown(path, uid)
	}
	if action == composeReviewTurn && f.reviewFault() == "terminal-report-read" {
		g.readTerminalReport = func(dir, name string) ([]byte, error) {
			var report reviewResult
			if err := readImplementationJSON(dir, name, &report); err != nil {
				return nil, err
			}
			if report.Pass == "correctness" && len(report.Findings) == 1 {
				return nil, syscall.EIO
			}
			return readJobBytes(dir, name)
		}
	}
	if fault := f.reviewFault(); action == composeReviewTurn && (fault == "terminal-report-save" || fault == "terminal-nonzero-report-save" || fault == "terminal-empty-attach") {
		g.renameTerminalReport = func(source, destination string) error {
			var report reviewResult
			if err := readImplementationJSON(filepath.Dir(source), filepath.Base(source), &report); err != nil {
				return err
			}
			if report.Pass == "correctness" && len(report.Findings) == 1 && report.Findings[0].Location.Reference == "debug.txt" {
				if fault == "terminal-empty-attach" {
					// A directory at the marker name makes the guest's atomic
					// boundary-marker save fail before it can write an archive.
					if err := os.Mkdir(filepath.Join(filepath.Dir(destination), composeBoundaryErrorFile), 0700); err != nil {
						return err
					}
				}
				return errors.New("fixture refused report rename")
			}
			return os.Rename(source, destination)
		}
	}
	g.process = func(ctx context.Context, cmd *exec.Cmd, dir, out, diagnostic string) (composeNativeStatus, error) {
		if !realCredentials {
			cmd.SysProcAttr.Credential = nil
		} else if action == "check" {
			// Report real checker credentials from inside the child, then
			// preserve the original argument vector for the fixture check.
			cmd.Args = append([]string{"/bin/sh", "-c",
				`printf 'checker uid=%s gid=%s\n' "$(id -u)" "$(id -g)" >&2; exec "$@"`, "credential-observer", cmd.Path}, cmd.Args[1:]...)
			cmd.Path = "/bin/sh"
		}
		if action == "check" {
			if err := traceChecker(ctx, f.home, cmd); err != nil {
				return composeNativeStatus{}, err
			}
		}
		if action == "check" && (cmd.Path == "/usr/local/bin/wranglr-plugin-check" || cmd.Path == "/usr/local/bin/wranglr-go-check") {
			// Simulate the image programs in the independent check checkout.
			// Record the literal input and the revision each program actually saw.
			cmd.Path = "/bin/sh"
			cmd.Args = append([]string{"/bin/sh", "-ec", simulatedImageCheck}, cmd.Args...)
		}
		if action == "proof-validate" || action == "check" {
			if !slices.Contains(cmd.Env, "TMPDIR=/tmp") || slices.ContainsFunc(cmd.Env, func(entry string) bool { return strings.HasPrefix(entry, defaultScratchEnv+"=") }) {
				return composeNativeStatus{}, errors.New("offline check inherited host scratch")
			}
			if raw, err := os.ReadFile(filepath.Join(filepath.Dir(f.home), "fixture-check-host-scratch")); err == nil {
				path, origin, _ := strings.Cut(string(raw), "\n")
				if os.Getenv("TMPDIR") != path || (os.Getenv(defaultScratchEnv) == path) != (origin == "default") {
					return composeNativeStatus{}, errors.New("offline fixture did not exercise the expected host scratch origin")
				}
				if slices.ContainsFunc(cmd.Env, func(entry string) bool { return strings.Contains(entry, path) }) {
					return composeNativeStatus{}, errors.New("offline check inherited the selected host scratch path")
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				return composeNativeStatus{}, err
			}
		}
		if action == "proof-validate" {
			if _, err := os.Stat(filepath.Join(filepath.Dir(f.home), "fixture-proof-metrics")); err == nil {
				cmd.Args[2] = "echo EAGAIN >&2; " + cmd.Args[2]
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(f.home), "fixture-check-supervision")); err == nil {
				return composeNativeStatus{}, errors.New("private fixture diagnostic")
			}
		}
		if action == composeReviewTurn {
			cmd.Env = append(cmd.Env, "WRANGLR_COMPOSE_NATIVE_FIXTURE="+f.home, "WRANGLR_COMPOSE_ACTION="+action)
			return f.captureReview(ctx, cmd, dir, out, diagnostic)
		}
		if composeModelTurn(action) {
			trace, err := os.OpenFile(filepath.Join(f.home, "docker-trace"), os.O_APPEND|os.O_WRONLY, 0600)
			if err != nil {
				return composeNativeStatus{}, err
			}
			_, err = fmt.Fprintln(trace, "native turn")
			if err := errors.Join(err, trace.Close()); err != nil {
				return composeNativeStatus{}, err
			}
			var state composeGuestState
			if err := readJSON(g.private(), "state.json", &state); err != nil {
				return composeNativeStatus{}, err
			}
			cmd.Env = append(cmd.Env, "WRANGLR_COMPOSE_NATIVE_FIXTURE="+f.home, "WRANGLR_COMPOSE_SPEC="+state.Prepared.SpecPath, "WRANGLR_COMPOSE_ACTION="+action)
		}
		if action == "check" && cmd.Args[0] == "./scripts/check-cli-offline" {
			scenario, _ := os.ReadFile(filepath.Join(filepath.Dir(f.home), "fixture-validation"))
			switch string(scenario) {
			case "direct-eagain":
				cmd.Err = syscall.EAGAIN
				return superviseComposeProcess(ctx, cmd, dir, out, diagnostic, func() error { return nil }, func() composeTaskSample {
					return composeTaskSample{"1024", "900", "0", "0"}
				})
			case "vet-capacity":
				return superviseComposeProcess(ctx, cmd, dir, out, diagnostic, func() error { return nil }, func() composeTaskSample { return sampleComposeTasks("", false) })
			case "timeout":
				ctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
				defer cancel()
				timed := exec.CommandContext(ctx, cmd.Path, cmd.Args[1:]...)
				timed.Dir, timed.Env, timed.SysProcAttr = cmd.Dir, cmd.Env, cmd.SysProcAttr
				return captureComposeProcess(ctx, timed, dir, out, diagnostic, func() error { return nil })
			}
		}
		status, err := captureComposeProcess(ctx, cmd, dir, out, diagnostic, func() error { return nil })
		if err == nil && action == composeReadOnlyTurn {
			if _, fault := os.Stat(filepath.Join(filepath.Dir(f.home), "fixture-mutate-read-only-turn")); fault == nil {
				err = os.WriteFile(filepath.Join(g.checkout(), "application.txt"), []byte("unexpected write"), 0600)
			}
		}
		return status, err
	}
	var output io.Writer = os.Stdout
	if action == "check" {
		if scenario, _ := os.ReadFile(filepath.Join(filepath.Dir(f.home), "fixture-validation")); string(scenario) == "missing" {
			output = io.Discard
		}
	}
	if action == "prepare" {
		if _, err := os.Stat(filepath.Join(filepath.Dir(f.home), "fixture-drop-prepare-archive")); err == nil {
			output = io.Discard
		}
	}
	var truncated bytes.Buffer
	truncate := action == composeReviewTurn && f.reviewFault() == "truncated-transfer"
	if action == composeReviewTurn && f.reviewFault() == "terminal-partial-attach" {
		trace, err := os.ReadFile(filepath.Join(f.home, "docker-trace"))
		if err != nil {
			return err
		}
		truncate = bytes.Contains(trace, []byte("review fixture complexity "))
	}
	if truncate {
		output = &truncated
	}
	switch fault := f.reviewFault(); {
	case action == "check" && (fault == "terminal-save-check" || fault == "terminal-stale-check" || fault == "terminal-wrong-position" || fault == "terminal-wrong-intent" || fault == "terminal-failed-transfer" || fault == "terminal-wrong-check-metadata"):
		err = f.terminalCheckTransfer(g, output)
	default:
		err = (cli{in: os.Stdin, out: output, err: os.Stderr}).runComposeGuest(g)
	}
	if truncate && err == nil {
		if truncated.Len() < 1024 {
			return errors.New("fixture did not capture a complete review transfer")
		}
		_, err = os.Stdout.Write(truncated.Bytes()[:truncated.Len()-1024])
	}
	if err == nil && composeOfflineOperation(action) {
		// A complete tar frame must leave the client's input pipe open and
		// idle so Docker does not close attached output before guest exit.
		fd := int(os.Stdin.Fd())
		if err := syscall.SetNonblock(fd, true); err != nil {
			return err
		}
		var next [1]byte
		if _, err := syscall.Read(fd, next[:]); !errors.Is(err, syscall.EAGAIN) {
			return errors.New("fixture observed stdin EOF or trailing data before the guest exited")
		}
	}
	return errors.Join(err, requireAbsent(f.home, "fake-tmpfs"), requireAbsent(dir, "codex"))
}

func TestManagedComposeRejectsUnverifiedCandidates(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("host runtime fixture exercises Linux amd64 only")
	}
	for _, fault := range []string{"wrong-oid", "ignored", "dirty", "spec-mode"} {
		t.Run(fault, func(t *testing.T) {
			_, brief := managedPlanningFixture(t)
			a := approveImplementation(t, brief, 600, 0)
			write(t, filepath.Join(a.directory(), "fixture-candidate"), "final", 0600)
			write(t, filepath.Join(a.directory(), "fixture-fault"), fault, 0600)
			stdout, stderr, _ := callManagedCLI("job", "run", a.JobID, "--implement")
			var result jobOutcome
			if err := json.Unmarshal([]byte(stdout), &result); err != nil || result.Outcome != "ambiguous" || result.Candidate != "" ||
				result.BoundaryState != "quiescent_retained" {
				t.Fatalf("bad candidate disposition: %s %s %v", stdout, stderr, err)
			}
			dir := filepath.Join(a.directory(), "compose-owner")
			trace, err := os.ReadFile(filepath.Join(dir, "docker-trace"))
			if err != nil || strings.Contains(string(trace), "launch check") {
				t.Fatalf("checks launched for rejected candidate: %s %v", trace, err)
			}
			var owner composeOwner
			if err := readJSON(dir, composeJournal, &owner); err != nil {
				t.Fatal(err)
			}
			if owner.Volume.Name == "" || owner.Container.Name != "" || owner.Network.Name != "" || !owner.Permanent {
				t.Fatalf("potential unreturned work was not protected: %+v", owner)
			}
		})
	}
}

func TestManagedComposeReconcilesTransportAndFencesDelayedWork(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("host runtime fixture exercises Linux amd64 only")
	}
	for _, fault := range []string{"fixture-lost-container", "fixture-lost-start"} {
		t.Run(fault, func(t *testing.T) {
			base := canonicalTempDir(t)
			bin := filepath.Join(base, "bin")
			mkdir(t, bin)
			installManagedDockerStub(t, bin)
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			dir := filepath.Join(base, "setup-transport", "evidence")
			mkdir(t, dir)
			settings := managedTestSettings(filepath.Join(base, "auth"))
			e, close, err := lockComposeOwner(dir, "setup-transport", settings, false)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := lockComposeOwner(dir, "setup-transport", settings, false); err == nil {
				t.Fatal("duplicate owner lock accepted")
			}
			if err := e.bindDaemon(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := e.claim("prepare"); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(e.dir, fault), "fault", 0600)
			if err := e.run(t.Context(), "prepare", nil, io.Discard); err == nil {
				t.Fatal("lost transport reported success")
			}
			if fault == "fixture-lost-start" {
				var resource composeDockerObject
				if err := readJSON(e.dir, "container.json", &resource); err != nil {
					t.Fatal(err)
				}
				resource.Name = "/renamed-live-container"
				if err := saveJSON(e.dir, "container.json", resource); err != nil {
					t.Fatal(err)
				}
			}
			if err := e.claim("prepare"); err == nil {
				t.Fatal("delayed duplicate launch accepted")
			}
			close()
			e, close, err = lockComposeOwner(dir, "setup-transport", settings, false)
			if err != nil {
				t.Fatal(err)
			}
			defer close()
			write(t, filepath.Join(e.dir, "fixture-deny-remove"), "fault", 0600)
			if err := e.stop(t.Context(), true); err == nil {
				t.Fatal("unconfirmed removal acknowledged")
			}
			if !e.owner.Permanent || e.owner.Container.Name == "" || e.owner.Volume.Name == "" {
				t.Fatal("lost ownership after unconfirmed cleanup")
			}
			if err := e.claim("turn"); err == nil {
				t.Fatal("delayed turn bypassed permanent fence")
			}
			if err := os.Remove(filepath.Join(e.dir, "fixture-deny-remove")); err != nil {
				t.Fatal(err)
			}
			if err := e.stop(t.Context(), true); err != nil || e.owner.Volume.Name == "" {
				t.Fatalf("retain after loss: %+v %v", e.owner, err)
			}
			for range 2 {
				if err := e.stop(t.Context(), false); err != nil || e.owner.Volume.Name != "" {
					t.Fatalf("destroy after loss: %+v %v", e.owner, err)
				}
			}
		})
	}
}

func runManagedNativeFixture() int {
	args := os.Args[1:]
	if os.Getenv("WRANGLR_COMPOSE_ACTION") == composeReviewTurn {
		return runManagedReviewFixture(args)
	}
	if len(args) < 8 || !slices.Equal(args[:4], []string{"exec", "--strict-config", "--json", "--output-schema"}) ||
		args[5] != "--output-last-message" || args[len(args)-1] != "-" {
		panic(fmt.Sprintf("unexpected native launch argv %v", args))
	}
	if os.Getenv("CODEX_API_KEY") != "" || os.Getenv("OPENAI_API_KEY") != "" || os.Getenv("SSH_AUTH_SOCK") != "" {
		panic("native launch leaked ambient credentials into its environment")
	}
	dir := fixtureValue(os.Getwd())
	home := os.Getenv("WRANGLR_COMPOSE_NATIVE_FIXTURE")
	codexHome := os.Getenv("CODEX_HOME")
	if codexHome != filepath.Join(home, "fake-tmpfs", "codex") {
		panic("wrong native state or checkout")
	}
	authPath := filepath.Join(codexHome, composeNativeAuthName)
	if string(fixtureValue(os.ReadFile(authPath))) != composeFixtureAuth || fixtureValue(os.Stat(authPath)).Mode().Perm() != 0600 {
		panic("native launch lacks its private synthetic login copy")
	}
	prompt := string(fixtureValue(io.ReadAll(os.Stdin)))
	schema := string(fixtureValue(os.ReadFile(args[4])))
	resultFile := args[6]
	// Refreshed login and its sidecar must be removed on all terminal paths.
	if fault, err := os.ReadFile(filepath.Join(filepath.Dir(home), "fixture-proof-failure")); err == nil {
		intent := filepath.Join(filepath.Dir(home), composeInstallIntent)
		switch string(fault) {
		case "missing intent":
			fixtureOK(os.Remove(intent))
		case "unreadable intent":
			fixtureOK(os.WriteFile(intent, []byte("PRIVATE_INSTALL_DETAIL"), 0600))
			fixtureOK(os.WriteFile(filepath.Join(home, "fixture-deny-remove"), nil, 0600))
		}
		fmt.Fprintln(os.Stderr, "PRIVATE_PROOF_DETAIL\nsynthetic-access")
		return 1
	}
	_, refreshProof := os.Stat(filepath.Join(filepath.Dir(home), "fixture-refresh-auth"))
	if schema != `{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}` || refreshProof == nil {
		replacement := filepath.Join(codexHome, "refresh-sidecar")
		fixtureOK(os.WriteFile(replacement, []byte("synthetic rotated login"), 0600))
		fixtureOK(os.Rename(replacement, authPath))
		fixtureOK(os.WriteFile(replacement, []byte("synthetic refresh sidecar"), 0600))
	}
	rootID := fixtureID
	var result any
	switch schema {
	case `{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}`:
		if os.Getenv("WRANGLR_COMPOSE_ACTION") != composeReadOnlyTurn ||
			(!slices.Equal(args[7:], []string{"-"}) && !slices.Equal(args[7:], []string{"resume", fixtureID, "-"})) {
			panic("v1 proof resumed the wrong native root")
		}
		sessions := filepath.Join(codexHome, "sessions", "2026", "12", "04")
		rollout := filepath.Join(sessions, "rollout-2026-12-04T12-00-00-"+fixtureID+".jsonl")
		payload := fmt.Sprintf("{\"type\":\"session_meta\",\"payload\":{\"id\":%q,\"cwd\":%q}}\n{\"type\":\"response_item\",\"payload\":{\"fixture\":true}}\n", fixtureID, dir)
		if len(args[7:]) == 1 {
			fixtureOK(os.MkdirAll(sessions, 0700))
			fixtureOK(os.WriteFile(rollout, []byte(payload), 0600))
			fixtureOK(os.WriteFile(filepath.Join(sessions, "rollout-2026-12-04T12-00-00-aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa.jsonl"), nil, 0600))
		} else if entries := fixtureValue(os.ReadDir(sessions)); len(entries) != 1 || string(fixtureValue(os.ReadFile(rollout))) != payload {
			panic("exact native proof rollout bytes were not restored alone")
		}
		result = map[string]bool{"ok": true}
	case jobResultSchema:
		if os.Getenv("WRANGLR_COMPOSE_ACTION") != composeReadOnlyTurn || !slices.Equal(args[7:], []string{"-"}) || !strings.HasPrefix(prompt, "$wranglr-execution") {
			panic("ordinary readiness did not use explicit read-only skill invocation")
		}
		spec := os.Getenv("WRANGLR_COMPOSE_SPEC")
		raw := fixtureValue(os.ReadFile(filepath.Join(dir, spec)))
		skill, _ := jobInstruction(executionSkillDir+"/SKILL.md", false)
		result = jobResult{true, digestBytes(raw), readinessMarker(skill)}
	case implementationResultSchema:
		if _, err := os.Stat(filepath.Join(filepath.Dir(home), "fixture-focused")); err == nil {
			repair := strings.Contains(prompt, "fresh Managed Compose validation repair")
			if repair {
				rootID = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
			}
			result = focusedFixtureWriter(dir, prompt, repair)
			break
		}
		if strings.Contains(prompt, "fresh Managed Compose validation repair") {
			rootID = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
			if strings.Contains(prompt, "Final check") {
				if !strings.Contains(prompt, "Untrusted stderr") || !strings.Contains(prompt, "Diagnose before editing") || !strings.Contains(prompt, "Final check \"verify\" exited 1") {
					panic("missing final repair assignment")
				}
				git := func(args ...string) string { return fixtureValue(composeGitOutput(context.Background(), dir, args...)) }
				if !strings.Contains(prompt, strings.TrimSpace(git("rev-parse", "HEAD"))) {
					panic("changed repair head")
				}
				original := filepath.Dir(filepath.Dir(filepath.Dir(home)))
				if _, err := os.Stat(filepath.Join(original, "fixture-ineffective")); err == nil {
					fixtureOK(os.WriteFile(filepath.Join(dir, "regression_test.go"), []byte("package main\n"), 0600))
					git("add", "regression_test.go")
				} else {
					fixtureOK(os.WriteFile(filepath.Join(dir, "application.txt"), []byte("final"), 0600))
					git("add", "application.txt")
				}
				git("commit", "-qm", "correct application")
				result = implementationResult{Candidate: new(strings.TrimSpace(git("rev-parse", "HEAD")))}
			} else {
				result = fixtureValidationWriter(dir, filepath.Dir(home), prompt, true)
			}
			break
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(home), "fixture-validation")); err == nil {
			result = fixtureValidationWriter(dir, filepath.Dir(home), prompt, false)
			break
		}
		if !slices.Equal(args[7:], []string{"-"}) || !strings.HasPrefix(prompt, "$wranglr-execution") {
			panic("implementation prompt is not the fixed host prompt")
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(home), "fixture-writer-shell")); err == nil {
			fmt.Fprintf(os.Stderr, "writer uid=%d gid=%d\n", os.Getuid(), os.Getgid())
			// Commit using the writer shell policy without the launcher's
			// injected identity. The host subsequently validates the commit.
			cfg := fixtureValue(os.ReadFile(filepath.Join(codexHome, "config.toml")))
			var policy struct {
				Shell struct {
					Inherit string
					Set     map[string]string
				} `toml:"shell_environment_policy"`
			}
			fixtureOK(toml.Unmarshal(cfg, &policy))
			if policy.Shell.Inherit != "none" {
				panic("writer shell inherits the launch environment")
			}
			ctx := context.Background()
			run := func(args ...string) string {
				cmd := boundedCommand(ctx, dir, "/usr/bin/git", args...)
				cmd.Env = make([]string, 0, len(policy.Shell.Set))
				for key, value := range policy.Shell.Set {
					cmd.Env = append(cmd.Env, key+"="+value)
				}
				return string(fixtureValue(cmd.Output()))
			}
			author := os.Getenv("GIT_AUTHOR_NAME") + " <" + os.Getenv("GIT_AUTHOR_EMAIL") + ">"
			committer := os.Getenv("GIT_COMMITTER_NAME") + " <" + os.Getenv("GIT_COMMITTER_EMAIL") + ">"
			if author == committer || !strings.HasPrefix(run("var", "GIT_AUTHOR_IDENT"), author+" ") ||
				!strings.HasPrefix(run("var", "GIT_COMMITTER_IDENT"), committer+" ") {
				panic("writer shell failed to resolve its distinct approved identities")
			}
			value := fixtureValue(os.ReadFile(filepath.Join(filepath.Dir(home), "fixture-candidate")))
			fixtureOK(os.WriteFile(filepath.Join(dir, "application.txt"), value, 0600))
			run("add", "--", "application.txt")
			run("commit", "-qm", "fixture candidate")
			head := strings.TrimSpace(run("rev-parse", "--verify", "HEAD"))
			result = implementationResult{Candidate: &head}
			break
		}
		value := fixtureValue(os.ReadFile(filepath.Join(filepath.Dir(home), "fixture-candidate")))
		reviewFault := (composeDockerFixture{home: home}).reviewFault()
		path := "application.txt"
		if strings.HasPrefix(reviewFault, "rounds-readme-") {
			path = "README.md"
		}
		fixtureOK(os.WriteFile(filepath.Join(dir, path), value, 0600))
		git := func(args ...string) string {
			return fixtureValue(composeGitOutput(context.Background(), dir, args...))
		}
		if string(value) == "docs-only" {
			fixtureOK(os.Rename(filepath.Join(dir, "application.txt"), filepath.Join(dir, "guide.md")))
			git("add", "--", "guide.md")
		} else {
			git("add", "--", path)
		}
		if reviewFault == "automatic-draft-findings" {
			fixtureOK(os.WriteFile(filepath.Join(dir, "fixture-behavior.sh"),
				[]byte("case \"$1\" in final|alternate) echo accepted;; *) echo rejected;; esac\n"), 0600))
			git("add", "--", "fixture-behavior.sh")
		}
		if strings.Contains(prompt, "Assign only the reviewed continuation") {
			jobDir := filepath.Dir(home)
			if reviewFault == "rounds-private-final" {
				p := fixtureValue(readSealedJob(jobDir))
				fixtureOK(p.verifyRecordedContinuationClaim())
			}
			want := string(fixtureValue(os.ReadFile(filepath.Join(jobDir, "fixture-expected-start"))))
			if git("rev-parse", "--verify", "HEAD") != want+"\n" {
				panic("fresh continuation writer did not start at the original reviewed candidate")
			}
			assignment, err := os.ReadFile(filepath.Join(jobDir, "fixture-expected-assignment"))
			if err == nil {
				if !strings.Contains(prompt, fmt.Sprintf("%q", string(assignment))) {
					panic("continuation execution prompt lost the Lead's writer-visible assignment")
				}
			} else if !os.IsNotExist(err) {
				fixtureOK(err)
			}

			assertion := "alternate input asserted\n"
			switch reviewFault {
			case "continuation-nonprogress":
				assertion = "# alternate input is still untested\n"
			case "continuation-nonblocking":
				assertion = "test \"$(sh fixture-behavior.sh alternate)\" = accepted\n"
			}
			if !strings.HasPrefix(reviewFault, "rounds-") {
				fixtureOK(os.WriteFile(filepath.Join(dir, "alternate-test.txt"), []byte(assertion), 0600))
				git("add", "--", "alternate-test.txt")
			}
		}
		if strings.HasPrefix(reviewFault, "rounds-") {
			fixtureRoundWriter(reviewFault, dir, git)
		}
		if reviewFault == "recover-report" {
			fixtureOK(os.WriteFile(filepath.Join(dir, "stream-test.txt"), []byte("capture each stream independently\ncopy(stdout)\ncopy(stdout)\n"), 0600))
			git("add", "--", "stream-test.txt")
		}
		if reviewFault == "rounds-unchanged-tree" {
			git("commit", "--allow-empty", "-qm", "fixture candidate")
		} else {
			git("commit", "-qm", "fixture candidate")
		}
		head := strings.TrimSpace(git("rev-parse", "--verify", "HEAD"))
		fault, _ := os.ReadFile(filepath.Join(filepath.Dir(home), "fixture-fault"))
		switch string(fault) {
		case "wrong-oid":
			head = strings.Repeat("b", len(head))
		case "ignored":
			fixtureOK(os.WriteFile(filepath.Join(dir, "new.ignored"), nil, 0600))
		case "dirty":
			fixtureOK(os.WriteFile(filepath.Join(dir, "application.txt"), []byte("uncommitted"), 0600))
		case "spec-mode":
			spec := os.Getenv("WRANGLR_COMPOSE_SPEC")
			fixtureOK(os.Chmod(filepath.Join(dir, spec), 0755))
			git("add", "--", spec)
			git("commit", "-qm", "change spec mode")
			head = strings.TrimSpace(git("rev-parse", "--verify", "HEAD"))
		case "malformed":
			fixtureOK(os.WriteFile(resultFile, []byte(`{"partial":"observed"}`), 0600))
			fmt.Println("invalid JSONL")
			fmt.Fprintln(os.Stderr, "original diagnostic")
			return 0
		case "native-failed":
			fixtureOK(os.WriteFile(resultFile, []byte(`{"partial":"observed"}`), 0600))
			fmt.Println("native command exit")
			fmt.Fprintln(os.Stderr, "original diagnostic")
			return 8
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(home), "fixture-retention-dirty")); err == nil {
			fixtureOK(os.WriteFile(filepath.Join(dir, "application.txt"), []byte("staged\x00bytes\n"), 0600))
			git("add", "--", "application.txt")
			fixtureOK(os.WriteFile(filepath.Join(dir, "application.txt"), []byte("unstaged\x00bytes\n"), 0600))
			fixtureOK(os.WriteFile(filepath.Join(dir, "retained-untracked"), []byte("untracked\x00bytes"), 0600))
			fixtureOK(os.WriteFile(filepath.Join(dir, "retained.ignored"), []byte("ignored\x00bytes"), 0600))
			fixtureOK(saveJSON(home, "fixture-retention-snapshot.json", snapshotRetentionCheckout(dir)))
			var volume composeDockerObject
			fixtureOK(readJSON(home, "volume.json", &volume))
			fixtureOK(saveJSON(home, "fixture-retention-volume.json", volume))
		}
		result = implementationResult{Candidate: &head}
	default:
		panic("launcher did not transfer the exact result schema")
	}
	fixtureOK(os.WriteFile(resultFile, fixtureValue(json.Marshal(result)), 0600))
	fmt.Printf("{\"type\":\"thread.started\",\"thread_id\":%q}\n{\"type\":\"turn.started\"}\n{\"type\":\"turn.completed\"}\n", rootID)
	return 0
}

func TestManagedComposeKeepsOriginalNativeEvidenceOnFailure(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("Linux amd64 host fixture")
	}
	for _, fault := range []string{"malformed", "native-failed"} {
		t.Run(fault, func(t *testing.T) {
			_, brief := managedPlanningFixture(t)
			a := approveImplementation(t, brief, 600, 0)
			write(t, filepath.Join(a.directory(), "fixture-candidate"), "final", 0600)
			write(t, filepath.Join(a.directory(), "fixture-fault"), fault, 0600)
			stdout, stderr, code := callManagedCLI("job", "run", a.JobID, "--implement")
			if code == 0 {
				t.Fatalf("failed native turn accepted: %s %s", stdout, stderr)
			}
			dir := filepath.Join(a.directory(), "execution", "implementation-1", "turn")
			if strings.TrimSpace(contents(t, filepath.Join(dir, "stderr"))) != "original diagnostic" ||
				contents(t, filepath.Join(dir, "result.json")) != `{"partial":"observed"}` {
				t.Fatal("native diagnostics or partial last message was discarded")
			}
			if fault == "malformed" && contents(t, filepath.Join(dir, "stdout")) != "invalid JSONL\n" {
				t.Fatal("malformed original stream was discarded")
			}
			if fault == "malformed" {
				var turn implementationTurn
				if err := readImplementationJSON(dir, "turn.json", &turn); err != nil || string(turn.NativeExit) != "0" ||
					turn.ElapsedMS == nil || *turn.ElapsedMS <= 0 || turn.Root != "" {
					t.Fatalf("missing observed timing on malformed events: %+v %v", turn, err)
				}
			}
			assertAbsent(t, filepath.Join(dir, "blocked.json"))
		})
	}
}

func TestManagedComposePinnedConfigDiscovery(t *testing.T) {
	runtime := os.Getenv("WRANGLR_OFFLINE_PINNED_CODEX")
	if runtime == "" {
		t.Skip("optional local pinned native discovery executable")
	}
	for _, implementation := range []bool{false, true} {
		dir := canonicalTempDir(t)
		p := composeDiscovery{dir: dir, checkout: filepath.Join(dir, "checkout"), home: filepath.Join(dir, "codex"), codex: runtime}
		for _, name := range []string{"checkout", "home", "tmp"} {
			mkdir(t, filepath.Join(dir, name))
		}
		git(t, p.checkout, "init", "-q", "--template=")
		var err error
		p.files, err = composeNativeFiles(p.dir, implementation)
		if err != nil {
			t.Fatal(err)
		}
		if err := p.stageFiles(); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		err = p.discover(ctx)
		cancel()
		if err != nil {
			t.Fatalf("implementation=%t: %v", implementation, err)
		}
	}
}

func TestManagedComposeRefusesCheckThatChangesTrackedInput(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("Linux amd64 host fixture")
	}
	_, brief := managedPlanningFixture(t)
	p, err := projectAt(brief.Source)
	if err != nil {
		t.Fatal(err)
	}
	verified, book, err := p.verified()
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(book.Dir)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := readFile(root, composeSettingsFile)
	root.Close()
	if err != nil {
		t.Fatal(err)
	}
	settings, err := parseComposeSettings(raw)
	if err != nil {
		t.Fatal(err)
	}
	settings.Checks[0].Argv = []string{"/bin/sh", "-c", "printf changed >application.txt; printf original-check-output"}
	raw, err = toml.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	metadata, err := composeKitMetadata(raw, "")
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range metadata {
		write(t, filepath.Join(book.Dir, name), string(data), 0600)
	}
	book, err = p.loadCookbook("personal")
	if err != nil {
		t.Fatal(err)
	}
	verified.Files = book.Files
	if err := saveJSON(p.state, "verified.json", verified); err != nil {
		t.Fatal(err)
	}
	brief.RequiredChecks = []string{"verify"}
	a := approveImplementation(t, brief, 578, 0)
	write(t, filepath.Join(a.directory(), "fixture-candidate"), "final", 0600)
	stdout, stderr, code := callManagedCLI("job", "run", a.JobID, "--implement")
	if code == 0 || !strings.Contains(stdout, "quiescent_retained") {
		t.Fatalf("tracked mutation accepted: %s %s", stdout, stderr)
	}
	dir := filepath.Join(a.directory(), "execution", "implementation-1", "collect")
	if contents(t, filepath.Join(dir, "check-0001.stdout")) != "original-check-output" {
		t.Fatal("postflight failure lost original check output")
	}
}

func TestManagedComposeTracksBytesIndependentlyOfIndexStatCache(t *testing.T) {
	dir := canonicalTempDir(t)
	git(t, dir, "init", "-q", "--template=")
	path := filepath.Join(dir, "tracked")
	write(t, path, "old", 0600)
	commitPlanningFixture(t, dir, "initial", "tracked")
	head := strings.TrimSpace(git(t, dir, "rev-parse", "HEAD"))
	if err := verifyComposeTree(t.Context(), dir, head); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	write(t, path, "new", 0600)
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := verifyComposeTree(t.Context(), dir, head); err == nil || !strings.Contains(err.Error(), "committed blob") {
		t.Fatalf("same-size substitution with restored timestamps was accepted: %v", err)
	}
}

func TestManagedComposeEvidenceBudgetCountsHostMetadata(t *testing.T) {
	dir := t.TempDir()
	for name, value := range map[string]string{"candidate.bundle": "123456", "invocation.json": "123", "stdout": "1", "stderr": "", "collected.json": "old"} {
		write(t, filepath.Join(dir, name), value, 0600)
	}
	left, err := composeEvidenceBudget(dir, 24, 5)
	if err != nil || left != 4 {
		t.Fatalf("expected four bytes available after host files and reservations, got %d %v", left, err)
	}
	if _, err := composeEvidenceBudget(dir, 19, 5); err == nil {
		t.Fatal("over-budget inventory passed")
	}
}

func TestManagedComposeCleanupDoesNotRewriteAnObservedExit(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "exit 0")
	cmd.SysProcAttr = composeFixtureProcessGroup()
	result, err := captureComposeProcess(ctx, cmd, t.TempDir(), "stdout", "stderr", func() error {
		<-ctx.Done()
		return nil
	})
	if err != nil || result.Status != "exit" || result.Exit == nil || *result.Exit != 0 {
		t.Fatalf("reaping rewrote the observed normal exit: %+v %v", result, err)
	}
}

func TestManagedComposeSetupLoginChangeBlocksExactResume(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("host runtime fixture exercises Linux amd64 only")
	}
	for _, fault := range []string{"fixture-refresh-auth", "fixture-replace-login"} {
		t.Run(fault, func(t *testing.T) {
			f, brief := managedPlanningFixture(t)
			p, err := projectAt(brief.Source)
			if err != nil {
				t.Fatal(err)
			}
			_, book, err := p.verified()
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(t.TempDir(), "setup-refresh")
			evidence := filepath.Join(dir, "evidence")
			if err := os.MkdirAll(evidence, 0700); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(dir, fault), "synthetic login change", 0600)
			proof, err := book.prove(t.Context(), f.root, "setup-refresh", evidence, "")
			if err == nil || !proof.Quiescent || proof.ResumedID != "" {
				t.Fatalf("ambiguous login enabled continuation or was not cleaned up: %+v %v", proof, err)
			}
			owner := filepath.Join(dir, "compose-owner")
			trace := contents(t, filepath.Join(owner, "docker-trace"))
			if strings.Count(trace, "native turn") != 1 || strings.Contains(trace, "launch proof-collect") {
				t.Fatalf("unexpected operation after login refresh: %s", trace)
			}
			if !errors.Is(err, errComposeAuthRefresh) {
				t.Fatalf("missing reviewable refresh blocker: %v", err)
			}
			assertAbsent(t, filepath.Join(owner, "fake-tmpfs"))
			assertAbsent(t, filepath.Join(owner, "fake-volume"))
			expected := composeFixtureAuth
			if fault == "fixture-replace-login" {
				expected += "\n"
			}
			if contents(t, filepath.Join(f.base, "isolated-native-login.json")) != expected {
				t.Fatal("native refresh changed the approved source")
			}
		})
	}
}

type composeAuthTestInfo struct {
	os.FileInfo
	stat syscall.Stat_t
}

func (info composeAuthTestInfo) Sys() any { return &info.stat }

func TestComposeAuthWorkerOwnership(t *testing.T) {
	source := filepath.Join(t.TempDir(), "login")
	write(t, source, composeFixtureAuth, 0600)
	info, err := os.Lstat(source)
	if err != nil {
		t.Fatal(err)
	}
	observation := composeAuthTestInfo{FileInfo: info, stat: *info.Sys().(*syscall.Stat_t)}
	observation.stat.Uid = 65532
	if !validComposeAuthFile(observation) {
		t.Fatal("otherwise valid metadata with a permitted owner was rejected")
	}
	for _, tc := range []struct {
		name string
		uid  uint32
	}{
		{"native_worker", 65534},
		{"check_worker", 65533},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observation.stat.Uid = tc.uid
			if validComposeAuthFile(observation) {
				t.Fatalf("reserved worker UID %d was accepted as login owner", tc.uid)
			}
		})
	}
}

func TestManagedComposeCopiesOnlyApprovedNativeLogin(t *testing.T) {
	dir := t.TempDir()
	source, home := filepath.Join(dir, "source"), filepath.Join(dir, "codex")
	mkdir(t, home)
	file := newPinnedLogin(t, source)
	fixtureValue(file.WriteString(composeFixtureAuth))
	owner := composeLoginIdentity(source, file).owner
	noChown := func(string, int) error { return nil }
	digest, err := copyComposeAuth(source, home, noChown, owner)
	if err != nil || fmt.Sprintf("%x", digest) != digestBytes([]byte(composeFixtureAuth)) {
		t.Fatal("approved synthetic login was not copied", err)
	}
	installed := filepath.Join(home, composeNativeAuthName)
	fixtureOK(os.Remove(installed))
	for name, data := range map[string]string{
		"API key":        `{"OPENAI_API_KEY":"synthetic-key"}`,
		"mixed":          strings.Replace(composeFixtureAuth, `"OPENAI_API_KEY":null`, `"OPENAI_API_KEY":"synthetic-key"`, 1),
		"wrong mode":     strings.Replace(composeFixtureAuth, `"chatgpt"`, `"chatgptAuthTokens"`, 1),
		"trailing bytes": composeFixtureAuth + "{}",
	} {
		t.Run(name, func(t *testing.T) {
			write(t, source, data, 0600)
			if _, err := copyComposeAuth(source, home, noChown, owner); err == nil {
				t.Fatal("unsupported login admitted")
			}
			assertAbsent(t, installed)
		})
	}
	write(t, source, composeFixtureAuth, 0600)
	link := filepath.Join(dir, "linked-login")
	fixtureOK(os.Symlink(source, link))
	if _, err := copyComposeAuth(link, home, noChown, owner); err == nil {
		t.Fatal("linked login admitted")
	}
	assertAbsent(t, installed)
}

func TestManagedComposeRefusesTurnPreflightBeforeCopyAndLaunch(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("host runtime fixture exercises Linux amd64 only")
	}
	_, brief := managedPlanningFixture(t)
	a := approveImplementation(t, brief, 600, 0)
	write(t, filepath.Join(a.directory(), "fixture-refuse-turn-preflight"), "fault", 0600)
	out, stderr, code := callManagedCLI("job", "run", a.JobID, "--implement")
	if code == 0 || !strings.Contains(out, "pinned runtime, explicit role, native skill") {
		t.Fatalf("turn bypassed preflight: %s %s", out, stderr)
	}
	owner := filepath.Join(a.directory(), "compose-owner")
	trace := contents(t, filepath.Join(owner, "docker-trace"))
	if !strings.Contains(trace, "launch turn\npreflight turn\n") || strings.Contains(trace, "native turn") {
		t.Fatalf("unexpected native execution: %s", trace)
	}
	assertAbsent(t, filepath.Join(owner, "fake-tmpfs"))
}

func TestManagedComposeLostTurnRetainsCheckoutWithoutNativeHome(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("host runtime fixture exercises Linux amd64 only")
	}
	f, brief := managedPlanningFixture(t)
	a := approveImplementation(t, brief, 600, 0)
	write(t, filepath.Join(a.directory(), "fixture-candidate"), "final", 0600)
	write(t, filepath.Join(a.directory(), "fixture-lost-after-turn"), "fault", 0600)
	out, stderr, code := callManagedCLI("job", "run", a.JobID, "--implement")
	if code == 0 || !strings.Contains(out, "quiescent_retained") {
		t.Fatalf("lost native candidate was accepted or discarded: %s %s", out, stderr)
	}
	owner := filepath.Join(a.directory(), "compose-owner")
	volume := filepath.Join(owner, "fake-volume")
	assertAbsent(t, filepath.Join(owner, "container.json"))
	assertAbsent(t, filepath.Join(owner, "fake-tmpfs"))
	assertAbsent(t, filepath.Join(volume, "codex"))
	if contents(t, filepath.Join(volume, "checkout", "application.txt")) != "final" ||
		contents(t, filepath.Join(f.base, "isolated-native-login.json")) != composeFixtureAuth {
		t.Fatal("transport loss discarded the candidate or changed the source")
	}
	trace := contents(t, filepath.Join(owner, "docker-trace"))
	if !strings.Contains(trace, "native turn") || strings.Contains(trace, "launch check") {
		t.Fatalf("lost turn failed to exercise actual native copy or launched a check: %s", trace)
	}
}

func TestManagedComposeSetupRolloutRejectsAmbiguity(t *testing.T) {
	for _, fault := range []string{"missing", "different root", "different checkout", "competing"} {
		t.Run(fault, func(t *testing.T) {
			dir := t.TempDir()
			g := composeGuestRun{dir: dir}
			p := composeDiscovery{home: filepath.Join(dir, "native"), checkout: g.checkout()}
			sessions := filepath.Join(p.home, "sessions", "2026", "12", "04")
			if err := os.MkdirAll(sessions, 0700); err != nil {
				t.Fatal(err)
			}
			mkdir(t, g.private())
			id, cwd := fixtureID, p.checkout
			switch fault {
			case "different root":
				id = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
			case "different checkout":
				cwd = filepath.Join(dir, "other")
			case "competing":
				write(t, filepath.Join(sessions, "rollout-2026-12-04T12-00-01-"+id+".jsonl"), "second rollout\n", 0600)
			}
			if fault != "missing" {
				data := fmt.Sprintf("{\"type\":\"session_meta\",\"payload\":{\"id\":%q,\"cwd\":%q}}\n", id, cwd)
				write(t, filepath.Join(sessions, "rollout-2026-12-04T12-00-00-"+fixtureID+".jsonl"), data, 0600)
			}
			if _, err := g.saveComposeRollout(t.Context(), p, fixtureID); err == nil {
				t.Fatal("missing, substituted, or competing rollout was accepted")
			}
			assertAbsent(t, filepath.Join(g.private(), "setup-rollout.jsonl"))
		})
	}
}

func TestManagedComposeCredentialFreePrepareAndStop(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("host runtime fixture exercises Linux amd64 only")
	}
	f, brief := managedPlanningFixture(t)
	source := filepath.Join(f.base, "isolated-native-login.json")
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	p, err := projectAt(brief.Source)
	if err != nil {
		t.Fatal(err)
	}
	_, book, err := p.verified()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "setup-qualify")
	evidence := filepath.Join(dir, "evidence")
	if err := os.MkdirAll(evidence, 0700); err != nil {
		t.Fatal(err)
	}
	request := recipeRequest{Version: 1, ProofID: "setup-qualify", EvidenceDir: evidence,
		SourceCheckout: f.root, Revision: strings.TrimSpace(git(t, f.root, "rev-parse", "HEAD"))}
	write(t, filepath.Join(dir, "fixture-proof-metrics"), "", 0600)
	prepare, prepareErr := book.operation(t.Context(), recipeOperation{"prepare", book.Config.Prepare}, operationTimeout, request)
	owner := filepath.Join(dir, "compose-owner")
	log, logErr := os.ReadFile(filepath.Join(owner, "fake-volume", ".runner", "validation.log"))
	stop, stopErr := book.stopProof(request)
	if err := errors.Join(prepareErr, stopErr); err != nil {
		t.Fatal(err)
	}
	if _, err := checkPrepared(prepare, f.root, proofSummary{ID: request.ProofID, Revision: request.Revision}); err != nil {
		t.Fatal(err)
	}
	if err := checkStopped(stop, request.ProofID); err != nil {
		t.Fatal(err)
	}
	if logErr != nil || string(log) != "EAGAIN\n" || !composeTaskEvidence(contents(t, filepath.Join(owner, "attempt-0-check-0001.tasks"))).complete() {
		t.Fatalf("proof log and separate metrics: %q %v", log, logErr)
	}
	if trace := contents(t, filepath.Join(owner, "docker-trace")); trace != "launch prepare\nlaunch proof-validate\nlaunch read-only-probe\n" {
		t.Fatalf("qualification launched an unexpected operation: %s", trace)
	}
	assertAbsent(t, source)
	assertAbsent(t, filepath.Join(owner, "fake-volume"))
}

func TestManagedComposeCredentialFreePrepareFailures(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("host runtime fixture exercises Linux amd64 only")
	}
	for _, tc := range []struct {
		fault, reason string
		checkStarted  bool
	}{
		{"fixture-drop-prepare-archive", "no complete offline evidence archive", false},
		{"fixture-missing-prepared-state", composeGuestPreparedState.reason(), true},
		{"fixture-check-supervision", composeGuestCheckProcess.reason(), true},
		{"fixture-missing-model-tools", errComposeModelTools.Error(), false},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			f, brief := managedPlanningFixture(t)
			source := filepath.Join(f.base, "isolated-native-login.json")
			if err := os.Remove(source); err != nil {
				t.Fatal(err)
			}
			p, err := projectAt(brief.Source)
			if err != nil {
				t.Fatal(err)
			}
			_, book, err := p.verified()
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(t.TempDir(), "setup-qualify")
			evidence := filepath.Join(dir, "evidence")
			if err := os.MkdirAll(evidence, 0700); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(dir, tc.fault), "", 0600)
			request := recipeRequest{Version: 1, ProofID: "setup-qualify", EvidenceDir: evidence,
				SourceCheckout: f.root, Revision: strings.TrimSpace(git(t, f.root, "rev-parse", "HEAD"))}
			prepare, prepareErr := book.operation(t.Context(), recipeOperation{"prepare", book.Config.Prepare}, operationTimeout, request)
			stop, stopErr := book.stopProof(request)
			if prepareErr == nil || stopErr != nil {
				t.Fatalf("unexpected prepare or stop status: %v, %v", prepareErr, stopErr)
			}
			diagnostic := contents(t, filepath.Join(prepare, "stderr"))
			if !strings.Contains(diagnostic, tc.reason) || strings.Contains(diagnostic, "private fixture diagnostic") {
				t.Fatalf("unexpected operation diagnostic: %q", diagnostic)
			}
			if err := checkStopped(stop, request.ProofID); err != nil {
				t.Fatal(err)
			}
			owner := filepath.Join(dir, "compose-owner")
			trace := contents(t, filepath.Join(owner, "docker-trace"))
			if strings.Contains(trace, "launch proof-validate") != tc.checkStarted || (strings.Contains(trace, "launch turn") || strings.Contains(trace, "launch read-only-turn")) {
				t.Fatalf("unexpected guest operations: %s", trace)
			}
			assertAbsent(t, filepath.Join(owner, "fake-volume"))
		})
	}
}

func TestManagedComposeAttachCancellationClosesInput(t *testing.T) {
	input, err := os.CreateTemp(t.TempDir(), "request-")
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	if err := input.Truncate(smallFileLimit); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	cmd := boundedCommand(ctx, t.TempDir(), "/bin/sleep", "10")
	done := make(chan error, 1)
	go func() { done <- runComposeAttach(cmd, input, io.Discard) }()
	select {
	case err := <-done:
		if err == nil || !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			t.Fatalf("expected a canceled attach with blocked input, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("canceled attach did not release its input copy")
	}
}

func TestManagedComposeReadOnlyMountRefusesWritableAliases(t *testing.T) {
	e := composeEngine{binary: "/fixture/runner", owner: composeOwner{Volume: composeClaim{Name: "owned"}}}
	const inspected = `{
		"Path":"/usr/local/bin/wranglr-compose",
		"Args":["compose-v2","guest","read-only-probe"],
		"Config":{"User":"0:0","OpenStdin":true},
		"HostConfig":{"PidsLimit":512,"NetworkMode":"none","ReadonlyRootfs":true,
			"Tmpfs":{"/tmp":"rw,exec,nosuid,nodev,mode=1777"},
			"Mounts":[
				{"Type":"volume","Source":"owned","Target":"/job/checkout","ReadOnly":true,"VolumeOptions":{"Subpath":"checkout"}},
				{"Type":"volume","Source":"owned","Target":"/job/.runner","VolumeOptions":{"Subpath":".runner"}}
			]},
		"Mounts":[
			{"Type":"volume","Name":"owned","Destination":"/job/checkout"},
			{"Type":"volume","Name":"owned","Destination":"/job/.runner","RW":true},
			{"Type":"bind","Source":"/fixture/runner","Destination":"/usr/local/bin/wranglr-compose"}
		]
	}`
	for _, tc := range []struct {
		name   string
		change func(*composeResource)
	}{
		{"exact", nil},
		{"writable checkout", func(r *composeResource) { r.Mounts[0].RW = true }},
		{"wrong checkout scope", func(r *composeResource) { r.HostConfig.Mounts[0].VolumeOptions.Subpath = "" }},
		{"writable supervisor alias", func(r *composeResource) { r.HostConfig.Mounts[1].VolumeOptions.Subpath = "checkout" }},
		{"writable volume alias", func(r *composeResource) {
			alias := r.Mounts[1]
			alias.Destination = "/job"
			r.Mounts = append(r.Mounts, alias)
		}},
		{"network on qualification", func(r *composeResource) { r.HostConfig.NetworkMode = "bridge" }},
		{"login on qualification", func(r *composeResource) {
			auth := r.Mounts[2]
			auth.Destination = composeGuestAuth
			r.Mounts = append(r.Mounts, auth)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var r composeResource
			if err := json.Unmarshal([]byte(inspected), &r); err != nil {
				t.Fatal(err)
			}
			if tc.change != nil {
				tc.change(&r)
			}
			if err := e.verifyContainer(r, composeReadOnlyProbe); (err != nil) != (tc.change != nil) {
				t.Fatalf("unexpected mount verdict: %v", err)
			}
		})
	}
}

func TestManagedComposeMountProbeRejectsWritablePath(t *testing.T) {
	dir := t.TempDir()
	if err := requireComposeMountReadOnly(dir); !errors.Is(err, errComposeReadOnlyMount) {
		t.Fatalf("writable mount was accepted: %v", err)
	}
	assertAbsent(t, filepath.Join(dir, "wranglr-read-only-probe"))
}

func TestManagedComposeStagesMountCheckFromSupervisorOnlyBinary(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "runner")
	write(t, source, "frozen executable fixture", 0700)
	helper, err := stageComposeReadOnlyHelper(t.Context(), dir, source)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(helper)
	if err != nil || info.Mode().Perm() != 0555 || contents(t, helper) != contents(t, source) {
		t.Fatalf("mount check did not stage the exact bytes for the native UID: %v", err)
	}
	info, err = os.Stat(source)
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("supervisor-only source mode changed: %v", err)
	}
}

func TestManagedComposeReadOnlyTurnRequiresPreAndPostflight(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("host runtime fixture exercises Linux amd64 only")
	}
	for _, tc := range []struct {
		fault      string
		nativeRuns int
	}{
		{"fixture-refuse-read-only-turn", 0},
		{"fixture-mutate-read-only-turn", 1},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			f, brief := managedPlanningFixture(t)
			p, err := projectAt(brief.Source)
			if err != nil {
				t.Fatal(err)
			}
			_, book, err := p.verified()
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(t.TempDir(), "setup-readonly")
			evidence := filepath.Join(dir, "evidence")
			if err := os.MkdirAll(evidence, 0700); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(dir, tc.fault), "", 0600)
			proof, err := book.prove(t.Context(), f.root, "setup-readonly", evidence, "")
			if err == nil || !proof.Prepared || !proof.Quiescent || proof.SessionID != "" {
				t.Fatalf("unexpected disposition of rejected setup proof: %+v %v", proof, err)
			}
			owner := filepath.Join(dir, "compose-owner")
			trace := contents(t, filepath.Join(owner, "docker-trace"))
			if strings.Count(trace, "launch read-only-turn") != 1 || strings.Count(trace, "native turn") != tc.nativeRuns ||
				strings.Contains(trace, "launch proof-collect") {
				t.Fatalf("unexpected execution after read-only boundary failure: %s", trace)
			}
			assertAbsent(t, filepath.Join(owner, "fake-volume"))
			assertAbsent(t, filepath.Join(owner, "fake-tmpfs"))
		})
	}
}

func TestManagedComposeTaskLimits(t *testing.T) {
	for _, tc := range []struct {
		action string
		want   int64
	}{
		{"check", 1024}, {"proof-validate", 1024},
		{"prepare", 512}, {"collect", 512}, {"proof-collect", 512},
		{"turn", 512}, {composeReadOnlyTurn, 512}, {composeReadOnlyProbe, 512},
		{composeReviewPrepare, 512}, {composeReviewTurn, 512}, {composeReviewProbe, 512}, {composeReviewClear, 512},
	} {
		t.Run(tc.action, func(t *testing.T) {
			dir := t.TempDir()
			e := composeEngine{binary: "/fixture/runner", settings: managedTestSettings("/fixture/auth"),
				owner: composeOwner{Name: "fixture", Volume: composeClaim{Name: "owned"}, Network: composeClaim{Name: "network"}}}
			data := fixtureValue(e.composeFile(tc.action, "container"))
			write(t, filepath.Join(dir, "model.json"), string(data), 0600)
			fixtureOK(saveJSON(dir, "volume.json", composeDockerObject{}))
			fixtureOK((composeDockerFixture{dir}).createContainer([]string{"compose", "--project-name", "fixture"}))
			var obj composeDockerObject
			fixtureOK(readJSON(dir, "container.json", &obj))
			if obj.HostConfig.PidsLimit != tc.want || obj.Action != tc.action {
				t.Fatalf("rendered %s with limit %d", obj.Action, obj.HostConfig.PidsLimit)
			}
			fixtureOK(e.verifyContainer(obj.composeResource, tc.action))
			obj.HostConfig.PidsLimit = 512
			if tc.want == 512 {
				obj.HostConfig.PidsLimit = 1024
			}
			if e.verifyContainer(obj.composeResource, tc.action) == nil {
				t.Fatal("accepted swapped task limit")
			}
		})
	}
}

func TestManagedComposeCollectWithoutChecks(t *testing.T) {
	requireOwnerFixtureHost(t)
	f, brief := managedPlanningFixtureWithReviews(t, false, []string{})
	a := approveImplementationWithPlanningCount(t, brief, 600, 0, 0)
	write(t, filepath.Join(a.directory(), "fixture-candidate"), "final", 0600)
	out := requireJobState(t, f, a.JobID, "run", 0, "ready", "removed", "--implement")
	trace := contents(t, filepath.Join(a.directory(), "compose-owner", "docker-trace"))
	if out.Validation != "no_checks_required" || strings.Count(trace, "launch collect\n") != 1 || strings.Contains(trace, "launch check\n") {
		t.Fatalf("unexpected collection %s: %s", out.Validation, trace)
	}
}

func TestManagedComposeRefusesTaskLimitBeforeStart(t *testing.T) {
	requireOwnerFixtureHost(t)
	base := canonicalTempDir(t)
	bin := filepath.Join(base, "bin")
	mkdir(t, bin)
	installManagedDockerStub(t, bin)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, fault := range []string{"missing", "0", "-1", "512", "2048"} {
		t.Run(fault, func(t *testing.T) {
			dir := filepath.Join(base, fault, "setup-limit", "evidence")
			mkdir(t, dir)
			e, close, err := lockComposeOwner(dir, "setup-limit", managedTestSettings(filepath.Join(base, "auth")), false)
			if err != nil {
				t.Fatal(err)
			}
			defer close()
			fixtureOK(e.bindDaemon(t.Context()))
			fixtureOK(e.claim("check"))
			write(t, filepath.Join(e.dir, "fixture-task-limit"), fault, 0600)
			if err := e.run(t.Context(), "check", nil, io.Discard); err == nil || !strings.Contains(err.Error(), "task limit") {
				t.Fatalf("launch error %v", err)
			}
			var obj composeDockerObject
			fixtureOK(readJSON(e.dir, "container.json", &obj))
			if obj.State.Status != "created" || obj.ID != e.owner.Container.ID {
				t.Fatal("container started or lost ownership")
			}
			assertAbsent(t, filepath.Join(e.dir, "docker-trace"))
			fixtureOK(e.stop(t.Context(), false))
			for _, file := range []string{"container.json", "volume.json", "fake-volume", "network.json"} {
				assertAbsent(t, filepath.Join(e.dir, file))
			}
		})
	}
}

const vetCapacityReport = "go: error obtaining buildID for go tool vet: fork/exec /go/vet: resource temporarily unavailable\n"

// Run the actual full adapter with a Go driver that fails after starting.
const vetCapacityFixture = `#!/bin/sh
gofmt() { :; }
go() {
  [ "$*" = "vet ./..." ] || exit 77
  echo 'go: error obtaining buildID for go tool vet: fork/exec /go/vet: resource temporarily unavailable' >&2
  return 1
}
set -- --parallel "$HOME"
`

func TestManagedComposeTaskEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, events, local, peak, source string
		launch                            bool
	}{
		{"local", "max 6", "max 4", "1024", "local", false},
		{"aggregate only", "max 6", "max 3", "1024", "unknown", false},
		{"no local metric", "max 6", "", "1024", "unknown", false},
		{"inconsistent peak", "max 6", "max 4", "500", "unknown", false},
		{"unavailable", "", "", "", "unknown", false},
		{"direct launch", "max 6", "max 4", "1024", "local", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, root := t.TempDir(), t.TempDir()
			write(t, filepath.Join(root, "pids.max"), "1024\n", 0600)
			write(t, filepath.Join(root, "pids.events"), "max 5\n", 0600)
			write(t, filepath.Join(root, "pids.events.local"), "max 3\n", 0600)
			samples := 0
			sample := func() composeTaskSample {
				samples++
				if samples == 2 {
					if tc.peak == "" {
						return sampleComposeTasks("", false)
					}
					write(t, filepath.Join(root, "pids.peak"), tc.peak, 0600)
					write(t, filepath.Join(root, "pids.events"), tc.events, 0600)
					write(t, filepath.Join(root, "pids.events.local"), tc.local, 0600)
				}
				return sampleComposeTasks(root, true)
			}
			cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", "echo 'fork/exec tool: resource temporarily unavailable' >&2; exit 2")
			cmd.SysProcAttr = composeFixtureProcessGroup()
			if tc.launch {
				cmd.Err = syscall.EAGAIN
			}
			var metrics composeTaskEvidence
			ctx := context.WithValue(t.Context(), composeDiagnosticKey{}, &metrics)
			status, err := superviseComposeProcess(ctx, cmd, dir, "stdout", "stderr", func() error { return nil }, sample)
			if err != nil || samples != 2 {
				t.Fatalf("samples=%d err=%v", samples, err)
			}
			if tc.launch {
				if status.Status != "launch" || status.Exit != nil {
					t.Fatalf("changed launch: %+v", status)
				}
			} else if status.Status != "exit" || status.Exit == nil || *status.Exit != 2 {
				t.Fatalf("changed exit: %+v", status)
			}
			want := "fork/exec tool: resource temporarily unavailable\n"
			if tc.launch {
				want = ""
			}
			log := string(metrics)
			if contents(t, filepath.Join(dir, "stderr")) != want || !metrics.complete() || !strings.Contains(log, "source="+tc.source) ||
				(tc.source == "local" && !strings.Contains(log, "pids.max=1024 pids.peak=1024 pids.events.max=6 delta=1 pids.events.local.max=4 local_delta=1")) {
				t.Fatalf("wrong evidence: %s", log)
			}
		})
	}
}

func TestManagedComposeVetExit(t *testing.T) {
	const source = "main.go:12:3: unreachable code\n"
	for _, tc := range []struct {
		name, diagnostic string
		exit             int
	}{
		{"project", source, 1},
		{"mixed", source + "fork/exec vet: resource temporarily unavailable\n", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			driver := `gofmt() { :; }
go() {
  echo 'vet stdout'
  printf '%s' "$REPORT" >&2
  return 1
}
set -- --parallel "$HOME"
`
			cmd := boundedCommand(t.Context(), dir, "/bin/sh", "-c", driver+contents(t, "scripts/check-cli-full"))
			cmd.Env = []string{"HOME=" + dir, "PATH=/usr/bin:/bin", "REPORT=" + tc.diagnostic}
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != tc.exit || stderr.String() != tc.diagnostic ||
				!bytes.HasSuffix(out, []byte("vet stdout\n")) {
				t.Fatalf("vet exit %v, stdout %q, stderr %q", err, out, stderr.String())
			}
		})
	}
}

func TestManagedComposeVetCapacityDeadline(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	var metrics composeTaskEvidence
	ctx = context.WithValue(ctx, composeDiagnosticKey{}, &metrics)
	// Replace only the fake driver's return. The adapter and supervisor still
	// have to forward stderr and kill the whole group at the deadline.
	driver := strings.Replace(vetCapacityFixture, "return 1", "exec /bin/sleep 30", 1)
	cmd := boundedCommand(ctx, dir, "/bin/sh", "-c", driver+contents(t, "scripts/check-cli-full"))
	cmd.Env = []string{"HOME=" + dir, "PATH=/usr/bin:/bin"}
	cmd.SysProcAttr = composeFixtureProcessGroup()
	sample := func() composeTaskSample { return sampleComposeTasks("", false) }
	status, err := superviseComposeProcess(ctx, cmd, dir, "stdout", "stderr", func() error { return nil }, sample)
	if err != nil || status.Status != "timeout" || status.Exit != nil {
		t.Fatalf("vet deadline: %+v %v", status, err)
	}
	log := contents(t, filepath.Join(dir, "stderr"))
	if log != vetCapacityReport || metrics != composeTaskEvidence(sample().diagnostic(sample())) {
		t.Fatalf("lost vet deadline evidence: %q, metrics %q", log, metrics)
	}
}

func TestManagedComposeTaskEvidenceBudget(t *testing.T) {
	requireOwnerFixtureHost(t)
	ctx := t.Context()
	base := canonicalTempDir(t)
	bin, repo, evidence := filepath.Join(base, "bin"), filepath.Join(base, "repo"), filepath.Join(base, "tasks", "evidence")
	mkdir(t, bin)
	mkdir(t, repo)
	mkdir(t, evidence)
	installManagedDockerStub(t, bin)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	git(t, repo, "init", "-q", "-b", "topic")
	write(t, filepath.Join(repo, "file"), "candidate", 0600)
	commitPlanningFixture(t, repo, "candidate", ".")
	head := strings.TrimSpace(git(t, repo, "rev-parse", "HEAD"))
	bundle := filepath.Join(base, "candidate.bundle")
	git(t, repo, "bundle", "create", bundle, "refs/heads/topic")
	e, release, err := lockComposeOwner(evidence, "tasks", managedTestSettings(filepath.Join(base, "absent")), false)
	fixtureOK(err)
	defer release()
	fixtureOK(e.bindDaemon(ctx))
	fixtureOK(e.claim(finalMode))
	wire := composeGuestRequest{Version: jobAgreement, Job: jobRequest{Version: jobAgreement, Mode: finalMode,
		jobBinding: jobBinding{Branch: "topic", Commit: head}, Implementation: &implementationDispatch{Head: head}}}
	fixtureOK(e.exchange(ctx, "prepare", wire, map[string]composeTransferFile{"approved.bundle": composeLocalFile(bundle)}, t.TempDir(), map[string]int64{"prepared.json": smallFileLimit}))

	// Each check crosses a decimal width if metrics leak into stderr.
	// Together their original bytes exactly exhaust runCheck's host budget.
	const stdout = "passed\n"
	stderr := "EAGAIN" + strings.Repeat("x", 993)
	const checks = 3
	left := int64(checks * (len(stdout) + len(stderr)))
	root := fixtureValue(os.OpenRoot(evidence))
	defer root.Close()
	for i := range checks {
		wire.Position, wire.BudgetMS = i, 5000
		wire.Check = implementationCheck{Name: fmt.Sprintf("pass-%d", i), Argv: []string{"/bin/sh", "-c", `printf 'passed\n'; printf '%s' "$1" >&2`, "check", stderr}, FailureExits: []int{}}
		path := filepath.Join(e.dir, "attempt-0-"+implementationLog(i, "tasks"))
		if i == 2 {
			// Exclusive retention must tolerate an occupied destination.
			mkdir(t, path)
		}
		r, _, err := e.runCheck(ctx, wire, t.TempDir(), evidence, &left)
		fixtureOK(err)
		if r.Revision != head || !r.InputsVerified || fixtureValue(verifyImplementationCheck(ctx, root, i, wire.Check, r)) != "passed" ||
			contents(t, filepath.Join(evidence, implementationLog(i, "stdout"))) != stdout ||
			contents(t, filepath.Join(evidence, implementationLog(i, "stderr"))) != stderr {
			t.Fatalf("changed originals at check %d: %+v", i, r)
		}
		if i < 2 && !composeTaskEvidence(contents(t, path)).complete() {
			t.Fatalf("missing private metrics at check %d", i)
		}
	}
	if left != 0 || len(fixtureValue(os.ReadDir(evidence))) != 2*checks {
		t.Fatal("metrics charged to original evidence")
	}
	fixtureOK(e.stop(ctx, false))
	for _, file := range []string{"container.json", "volume.json", "fake-volume", "network.json"} {
		assertAbsent(t, filepath.Join(e.dir, file))
	}
}

func TestManagedComposeOptionalTaskItem(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	sample := sampleComposeTasks("", false)
	line := sample.diagnostic(sample)
	// A short payload in a complete archive is optional. Archive framing,
	// action restrictions, and per-entry limits still apply.
	write(t, filepath.Join(dir, "original"), "EAGAIN", 0600)
	write(t, filepath.Join(dir, "short"), strings.TrimSuffix(line, "\n"), 0600)
	files := map[string]composeTransferFile{
		"stderr":        composeLocalFile(filepath.Join(dir, "original")),
		composeTaskFile: composeLocalFile(filepath.Join(dir, "short")),
	}
	var archive bytes.Buffer
	fixtureOK(writeComposeArchive(ctx, &archive, files, ""))
	allowed := map[string]int64{"stderr": implementationByteLimit}
	var metrics composeTaskEvidence
	out := t.TempDir()
	fixtureOK(readComposeArchive(ctx, bytes.NewReader(archive.Bytes()), out, allowed, &metrics))
	metrics.retain(dir, 1, 0)
	assertAbsent(t, filepath.Join(dir, "attempt-1-check-0001.tasks"))
	if contents(t, filepath.Join(out, "stderr")) != "EAGAIN" || len(fixtureValue(os.ReadDir(out))) != 1 {
		t.Fatal("truncated metrics changed required evidence")
	}
	if readComposeArchive(ctx, bytes.NewReader(archive.Bytes()), t.TempDir(), allowed, nil) == nil {
		t.Fatal("accepted metrics outside a check")
	}
	archive.Reset()
	write(t, filepath.Join(dir, "short"), strings.Repeat("x", composeTaskEvidenceLimit+1), 0600)
	fixtureOK(writeComposeArchive(ctx, &archive, files, ""))
	if readComposeArchive(ctx, &archive, t.TempDir(), allowed, &metrics) == nil {
		t.Fatal("accepted oversized metrics")
	}
}
