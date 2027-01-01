package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

const managedSetupDone = "Type /exit now to save verification, then run wranglr doctor to check setup or wranglr to start."

func fakeManagedSetupConversation(prompt, scenario string) int {
	_, binding, ok := strings.Cut(prompt, "Private setup attempt: ")
	if !ok || !strings.Contains(prompt, "ask once whether to Install and verify or Stop.") {
		panic("managed setup launcher did not supply the one-decision prompt and attempt")
	}
	var dir string
	_, err := fmt.Sscanf(binding, "%q", &dir)
	fixtureOK(err)
	var attempt setupAttempt
	fixtureOK(readJSON(dir, "attempt.json", &attempt))
	c := cli{in: os.Stdin, out: os.Stdout, err: os.Stderr, setupAuthOwner: fixtureSetupAuthOwner()}
	settings := os.Getenv("WRANGLR_MANAGED_SETUP_SETTINGS")
	input, err := os.ReadFile(settings)
	fixtureOK(err)
	path := filepath.Join(dir, "settings.toml")
	fixtureOK(os.WriteFile(path, input, 0600))
	if scenario == "missing image" {
		if c.report(checkReviewedComposeBoundary(context.Background(), dir, input, attempt.ManagedAuth)) != 1 {
			panic("discovery accepted the missing image")
		}
		return 0
	}
	verifiedPath := filepath.Join(filepath.Dir(dir), "verified.json")
	verifiedBefore, verificationErr := os.ReadFile(verifiedPath)
	if verificationErr != nil && !errors.Is(verificationErr, os.ErrNotExist) {
		panic(verificationErr)
	}
	code := c.run([]string{"setup-compose", dir, "stage", path})
	if code != 0 {
		return code
	}
	if scenario == "repository proof interrupted" {
		// Discover the repository cookbook after staging. Its presence at
		// startup would skip the fresh managed login choice.
		fixtureOK(os.Rename(filepath.Join(filepath.Dir(settings), "repository-fixture"), filepath.Join(attempt.Root, ".wranglr")))
		code := c.run([]string{"setup-proof", dir, "repository", "--owner-confirmed"})
		if code != 0 {
			panic("repository proof did not reach handoff")
		}
		return 1
	}
	var review composeSetupReview
	fixtureOK(readJSON(dir, composeReviewRecord, &review))
	fmt.Println("Install and verify or Stop?")
	response, err := bufio.NewReader(os.Stdin).ReadString('\n')
	fixtureOK(err)
	fmt.Print("Owner: ", response)
	if response == "Stop\n" {
		return 0
	}
	if response != "yes\n" {
		panic("expected a single owner decision")
	}
	if scenario == "native denial" {
		fmt.Println("Native permission denied before install.")
		return 0
	}
	if scenario == "interrupted install" {
		preview, err := openComposePreview(filepath.Join(dir, composeStage))
		fixtureOK(err)
		defer preview.Close()
		binary := fileIdentity{SHA256: attempt.LauncherSHA256, Mode: attempt.LauncherMode}
		files, err := identifyComposePreview(context.Background(), preview, binary, attempt.ManagedAuth)
		fixtureOK(err)
		fixtureOK(preview.Remove(composeSettingsFile))
		err = review.install(context.Background(), dir, preview, files)
		if err == nil || !strings.Contains(err.Error(), "installation interrupted") {
			panic(fmt.Sprintf("expected an interrupted install after the backup: %v", err))
		}
		// An interrupted helper may disappear without a final status line.
		return 1
	}
	action := "install"
	if review.Backup != "" {
		action = "upgrade"
	}
	if code := c.run([]string{"setup-compose", dir, action, "--owner-confirmed", review.ID, review.Revision, review.Token}); code != 0 {
		return code
	}
	switch scenario {
	case "missing install state":
		fixtureOK(os.Remove(filepath.Join(dir, composeInstallIntent)))
		return 1
	case "unreadable install state":
		fixtureOK(os.WriteFile(filepath.Join(dir, composeInstallIntent), []byte("PRIVATE_INSTALL_DETAIL"), 0600))
		return 1
	}
	code = c.run([]string{"setup-proof", dir, "personal", "--owner-confirmed", review.ID, review.Revision})
	if code == 0 {
		current, err := os.ReadFile(verifiedPath)
		if !bytes.Equal(verifiedBefore, current) || (verificationErr == nil) != (err == nil) {
			panic("verification changed before the owner exited")
		}
		trace, err := os.ReadFile(filepath.Join(dir, "compose-owner", "docker-trace"))
		fixtureOK(err)
		fmt.Print(string(trace))
		var handoff setupHandoff
		fixtureOK(readJSON(dir, "handoff.json", &handoff))
		if handoff.Verified.Proof.Revision != review.Revision || !handoff.Verified.Proof.complete() {
			panic("proof did not bind the approved revision through cleanup")
		}
		fmt.Println("Owner: /exit")
	}
	return code
}

func TestSetupStagedManagedReviewAllowsRepositoryProof(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("managed Compose boundary fixture requires Linux amd64")
	}
	f, auth := setupLoginFixture(t)
	f.expectSetupLoginBinding(t, auth)
	mkdir(t, filepath.Dir(auth))
	f.provisionComposeLogin(t, auth)
	f.writeCookbook(t, filepath.Join(f.base, "repository-fixture"), "", "")
	settings := filepath.Join(f.base, "managed-input.toml")
	write(t, settings, marshalManagedSettings(t, managedTestSettings(auth), true), 0600)
	t.Setenv("WRANGLR_MANAGED_SETUP_SETTINGS", settings)
	t.Setenv("WRANGLR_MANAGED_SETUP_TRANSCRIPT", "repository proof interrupted")
	code, out := invoke("1\n", "setup")
	assertTranscriptOrder(t, out, "Staged managed Compose", "Exit the setup session to save verification", "Setup ended without saving verification")
	attempt := filepath.Join(f.p.state, contents(t, filepath.Join(f.p.state, "setup.lock")))
	var review composeSetupReview
	fixtureOK(readJSON(attempt, composeReviewRecord, &review))
	stage, err := os.Lstat(filepath.Join(attempt, composeStage))
	fixtureOK(err)
	var handoff setupHandoff
	fixtureOK(readJSON(attempt, "handoff.json", &handoff))
	fixtureOK(verifyEvidence(attempt, f.root, handoff.Verified.Proof))
	if code != 1 || review.Destination != f.p.personal || review.Stage != composeDirID(stage) ||
		handoff.Verified.Selection != "repository" || !strings.Contains(out, fmt.Sprintf("Private evidence: %q", filepath.Join(attempt, "evidence"))) ||
		strings.Contains(out, "Managed install state is uncertain") || strings.Contains(out, "Upgrade not verified") {
		t.Fatal(code, out)
	}
	assertAbsent(t, f.p.personal)
	assertAbsent(t, filepath.Join(attempt, composeInstallIntent))
	assertAbsent(t, filepath.Join(f.p.state, "verified.json"))

	var earlier setupAttempt
	fixtureOK(readJSON(attempt, "attempt.json", &earlier))
	binary := fileIdentity{SHA256: earlier.LauncherSHA256, Mode: earlier.LauncherMode}
	fixtureOK(installManagedTestKit(t.Context(), filepath.Join(attempt, composeStage), f.tool, f.p.personal, binary))
	f.expectSetupLoginBinding(t, "")
	t.Setenv("WRANGLR_MANAGED_SETUP_TRANSCRIPT", "")
	t.Setenv("WRANGLR_SELECTION", "repository")
	code, out = invoke("", "setup", "--interactive")
	if code != 0 || !strings.Contains(out, "Verified repository cookbook.") || !strings.Contains(out, "Verification saved.") {
		t.Fatal(code, out)
	}
	fixtureOK(verifyEvidence(attempt, f.root, handoff.Verified.Proof))
	fixtureOK(f.p.checkPreviousSetup())
}

func TestRetainedManagedReviewUsesExactInstallIdentity(t *testing.T) {
	for _, test := range []struct {
		name      string
		uncertain bool
	}{
		{"unrelated destination", false},
		{"matching unattributed copy at destination", false},
		{"unrelated backup", false},
		{"old directory at exact backup", true},
		{"old directory at exact backup with unreadable attempt", true},
		{"install publication marker", true},
		{"malformed review", true},
		{"absent review", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			base := canonicalTempDir(t)
			dir := filepath.Join(base, "setup-retained")
			stage := filepath.Join(dir, composeStage)
			dest := filepath.Join(base, "personal")
			mkdir(t, dir)
			attempt := setupAttempt{ID: filepath.Base(dir), Root: base, Personal: dest}
			review := composeSetupReview{Destination: dest}
			switch test.name {
			case "unrelated destination", "matching unattributed copy at destination":
				executable, err := os.Executable()
				fixtureOK(err)
				pin, err := runningComposeLauncher(executable)
				fixtureOK(err)
				attempt.LauncherSHA256, attempt.LauncherMode = pin.SHA256, pin.Mode
				attempt.ManagedAuth = filepath.Join(base, "separate-native-login.json")
				settings := filepath.Join(base, "input.toml")
				write(t, settings, marshalManagedSettings(t, managedTestSettings(attempt.ManagedAuth), true), 0600)
				fixtureOK(stageManagedTestKit(t.Context(), stage, executable, settings, pin))
				preview, err := openComposePreview(stage)
				fixtureOK(err)
				defer preview.Close()
				stageInfo, err := preview.Stat(".")
				fixtureOK(err)
				files, err := identifyComposePreview(t.Context(), preview, pin, attempt.ManagedAuth)
				fixtureOK(err)
				review.ID, review.Stage = composePreviewID(files), composeDirID(stageInfo)
				if test.name == "matching unattributed copy at destination" {
					fixtureOK(installManagedTestKit(t.Context(), stage, executable, dest, pin))
					installed, err := os.Lstat(dest)
					fixtureOK(err)
					if os.SameFile(stageInfo, installed) {
						t.Fatal("fresh install must use a new directory")
					}
				} else {
					mkdir(t, dest)
				}
			case "unrelated backup", "old directory at exact backup", "old directory at exact backup with unreadable attempt":
				mkdir(t, dest)
				old, err := os.Lstat(dest)
				fixtureOK(err)
				review.OldDirectory = composeDirID(old)
				review.Backup = dest + ".backup-" + attempt.ID
				if test.uncertain {
					fixtureOK(os.Rename(dest, review.Backup))
				} else {
					mkdir(t, review.Backup)
				}
			case "install publication marker":
				write(t, filepath.Join(dir, publicationMarker(composeInstallPrefix)), "", 0600)
			}
			if test.name == "old directory at exact backup with unreadable attempt" {
				mkdir(t, filepath.Join(dir, "attempt.json"))
			} else {
				fixtureOK(saveJSON(dir, "attempt.json", attempt))
			}
			switch test.name {
			case "malformed review":
				write(t, filepath.Join(dir, composeReviewRecord), "{", 0600)
			case "absent review":
			default:
				fixtureOK(saveJSON(dir, composeReviewRecord, review))
			}
			err := checkRetainedAttempt(dir)
			if (err != nil) != test.uncertain || err != nil && !strings.Contains(err.Error(), "Could not check retained managed setup state") {
				t.Fatal(err)
			}
		})
	}
}

func TestManagedSetupApprovalTranscripts(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("managed Compose boundary fixture requires Linux amd64")
	}
	for _, tc := range []struct {
		name, answer, outcome string
		upgrade               bool
	}{
		{"fresh", "yes", "Verification saved", false},
		{"upgrade", "yes", "Verification saved", true},
		{"stop", "Stop", "no verification saved", true},
		{"native denial", "yes", "Native permission denied", true},
		{"ambiguous check", "", "select a named literal project check", true},
		{"missing image", "", "preload the approved Linux amd64 image", true},
		{"boundary drift", "yes", "preload the approved Linux amd64 image", true},
		{"cleanup failure", "yes", "proof cleanup is unconfirmed", true},
		{"interrupted install", "yes", "Stop and inspect these paths", true},
		{"missing install state", "yes", "Managed install state is uncertain", true},
		{"unreadable install state", "yes", "Managed install state is uncertain", true},
		{"readiness drift", "yes", "setup proof failed", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var f fixture
			var auth, choices, before string
			var oldDirectory os.FileInfo
			verified := verification{}
			if tc.upgrade {
				f, _ = managedPlanningFixture(t)
				t.Chdir(f.root)
				auth = filepath.Join(f.base, "isolated-native-login.json")
				before = contents(t, filepath.Join(f.p.state, "verified.json"))
				fixtureOK(readJSON(f.p.state, "verified.json", &verified))
				var err error
				oldDirectory, err = os.Stat(f.p.personal)
				fixtureOK(err)
			} else {
				f, auth = setupLoginFixture(t)
				f.expectSetupLoginBinding(t, auth)
				mkdir(t, filepath.Dir(auth))
				f.provisionComposeLogin(t, auth)
				choices = "1\n"
			}
			settings := managedTestSettings(auth)
			if tc.name == "ambiguous check" {
				settings.SetupCheck = "unspecified"
			}
			file := filepath.Join(f.base, "managed-input.toml")
			write(t, file, marshalManagedSettings(t, settings, true), 0600)
			t.Setenv("WRANGLR_MANAGED_SETUP_SETTINGS", file)
			t.Setenv("WRANGLR_MANAGED_SETUP_TRANSCRIPT", tc.name)

			bin := filepath.Join(f.base, "bin")
			dockerLog := filepath.Join(f.base, "docker-log")
			switch tc.name {
			case "missing image", "boundary drift":
				write(t, filepath.Join(bin, "docker"), "#!/bin/sh\nprintf '%s\\n' \"$5\" >> "+shellArg(dockerLog)+"\n"+
					"case \"$5\" in version) echo 29.0.0;; compose) echo 2.40.1;; *) exit 1;; esac\n", 0700)
			case "cleanup failure":
				write(t, filepath.Join(bin, "docker"), "#!/bin/sh\ncase \"$HOME\" in */compose-owner) touch \"$HOME/fixture-deny-remove\";; esac\n"+
					"exec "+shellArg(f.tool)+" fixture-compose-docker \"$@\"\n", 0700)
			case "readiness drift":
				approved := strings.TrimSpace(git(t, f.root, "rev-parse", "HEAD"))
				git(t, f.root, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
					"commit", "-qm", "drift during readiness", "--allow-empty")
				drift := strings.TrimSpace(git(t, f.root, "rev-parse", "HEAD"))
				git(t, f.root, "update-ref", "HEAD", approved)
				write(t, filepath.Join(bin, "docker"), "#!/bin/sh\ncase \"$HOME\" in */wranglr-compose-client-*) "+
					"/usr/bin/git -C "+shellArg(f.root)+" update-ref HEAD "+shellArg(drift)+" || exit 98;; esac\n"+
					"exec "+shellArg(f.tool)+" fixture-compose-docker \"$@\"\n", 0700)
			case "stop", "native denial", "ambiguous check":
				write(t, filepath.Join(bin, "docker"), "#!/bin/sh\ntouch "+shellArg(dockerLog)+"\nexit 98\n", 0700)
				t.Cleanup(func() { assertAbsent(t, dockerLog) })
			default:
				installManagedDockerStub(t, bin)
			}

			input := choices + tc.answer + "\n"
			var stderr bytes.Buffer
			var status int
			var out string
			if tc.outcome == "Managed install state is uncertain" {
				var stdout bytes.Buffer
				status = (cli{in: strings.NewReader(input), out: &stdout, err: &stderr, setupAuthOwner: fixtureSetupAuthOwner()}).run([]string{"setup"})
				out = stdout.String() + stderr.String()
			} else {
				status, out = invoke(input, "setup")
			}
			if !strings.Contains(out, tc.outcome) || (status == 0) != (tc.outcome == "Verification saved") {
				t.Fatalf("setup status %d, expected %q\n%s", status, tc.outcome, out)
			}
			if strings.Contains(out, composeFixtureAuth) {
				t.Fatal("setup disclosed credential bytes")
			}
			wantPrompts := 1
			if tc.answer == "" {
				wantPrompts = 0
			}
			if strings.Count(out, "Install and verify or Stop?\n") != wantPrompts {
				t.Fatalf("unexpected decision count:\n%s", out)
			}
			backups, err := filepath.Glob(f.p.personal + ".backup-setup-*")
			fixtureOK(err)
			if tc.outcome == "Managed install state is uncertain" {
				attempts, err := filepath.Glob(filepath.Join(f.p.state, "setup-*"))
				fixtureOK(err)
				if len(attempts) != 1 || len(backups) != 1 || strings.Contains(out, "PRIVATE_INSTALL_DETAIL") ||
					strings.Contains(out, "Verification saved") || contents(t, filepath.Join(f.p.state, "verified.json")) != before {
					t.Fatal(attempts, backups, out)
				}
				if !strings.HasPrefix(stderr.String(), "Managed install state is uncertain. Reconcile the destination") {
					t.Fatal(stderr.String())
				}
				assertTranscriptOrder(t, stderr.String(), attempts[0], "Confirm execution has stopped", "before retrying", f.p.personal)
				expect(t, 1, "Could not check retained managed setup state", "setup")
				return
			}
			if tc.outcome == "Verification saved" || tc.name == "cleanup failure" ||
				tc.name == "interrupted install" || tc.name == "readiness drift" {
				if tc.upgrade {
					if len(backups) != 1 {
						t.Fatalf("expected exactly one backup: %q", backups)
					}
					info, err := os.Stat(backups[0])
					fixtureOK(err)
					if !os.SameFile(oldDirectory, info) {
						t.Fatal("upgrade did not move the intact old directory")
					}
					assertManagedBackup(t, backups[0], verified.Files)
				} else if len(backups) != 0 {
					t.Fatalf("fresh setup produced backups: %q", backups)
				}
				if tc.name == "interrupted install" {
					assertTranscriptOrder(t, out, "Owner: yes", fmt.Sprintf("Destination %q: directory present.", f.p.personal),
						fmt.Sprintf("Backup %q: directory present.", backups[0]), "Stop and inspect")
					expect(t, 1, "previous managed install was interrupted", "setup")
					if contents(t, filepath.Join(f.p.state, "verified.json")) != before {
						t.Fatal("interrupted setup changed verification")
					}
					return
				}
				if tc.name == "readiness drift" {
					failures, err := filepath.Glob(filepath.Join(f.p.state, "setup-*", "evidence", "prepare", "stderr"))
					fixtureOK(err)
					if len(failures) != 1 || !strings.Contains(contents(t, failures[0]), "setup proof source HEAD changed") ||
						contents(t, filepath.Join(f.p.state, "verified.json")) != before {
						t.Fatalf("proof did not hold its approved revision after readiness: %q", failures)
					}
					return
				}
				if tc.name == "cleanup failure" {
					assertTranscriptOrder(t, out, "Owner: yes", "Preserved the old kit", "setup proof failed", "proof cleanup is unconfirmed")
					matches, err := filepath.Glob(filepath.Join(f.p.state, "setup-*", "evidence", "cleanup-pending"))
					fixtureOK(err)
					if len(matches) != 1 || contents(t, filepath.Join(f.p.state, "verified.json")) != before {
						t.Fatal("failed cleanup lost evidence or changed verification")
					}
					expect(t, 1, "proof cleanup is unconfirmed", "setup")
					return
				}
				assertTranscriptOrder(t, out, "Preview ID:", "Install and verify or Stop?", "Owner: yes", "Installed managed Compose",
					managedSetupDone, "Owner: /exit", "Verification saved")
				assertTranscriptOrder(t, out, "launch prepare", "launch proof-validate", "launch read-only-probe",
					"launch read-only-turn", "native turn", "launch read-only-turn", "native turn", "launch proof-collect")
				if strings.Count(out, "Owner: yes") != 1 || strings.Count(out, managedSetupDone) != 1 {
					t.Fatalf("unexpected proof instructions:\n%s", out)
				}
			} else {
				if len(backups) != 0 || strings.Contains(out, "Installed managed Compose") || strings.Contains(out, managedSetupDone) {
					t.Fatalf("blocked or stopped setup had effects:\n%s", out)
				}
				if contents(t, filepath.Join(f.p.state, "verified.json")) != before {
					t.Fatal("blocked or stopped setup changed verification")
				}
				assertManagedBackup(t, f.p.personal, verified.Files)
				info, err := os.Stat(f.p.personal)
				fixtureOK(err)
				if !os.SameFile(oldDirectory, info) {
					t.Fatal("blocked or stopped setup replaced the old directory")
				}
			}
			if (tc.name == "missing image" || tc.name == "boundary drift") && contents(t, dockerLog) != "version\ncompose\nimage\n" {
				t.Fatal("discovery exceeded the read-only boundary")
			}
		})
	}
}

func marshalManagedSettings(t *testing.T, settings composeSettings, reviews bool) string {
	t.Helper()
	settings.Reviews = reviews
	raw, err := toml.Marshal(settings)
	fixtureOK(err)
	if !reviews {
		raw = append([]byte("implementation_reviews = false\n"), raw...)
	}
	return string(raw)
}

func assertTranscriptOrder(t *testing.T, transcript string, fragments ...string) {
	t.Helper()
	for _, fragment := range fragments {
		_, rest, found := strings.Cut(transcript, fragment)
		if !found {
			t.Fatalf("missing ordered transcript fragment %q in %q", fragment, transcript)
		}
		transcript = rest
	}
}

func assertManagedBackup(t *testing.T, path string, files []fileIdentity) {
	t.Helper()
	entries, err := os.ReadDir(path)
	fixtureOK(err)
	if len(entries) != len(files) {
		t.Fatalf("%q contains %d files, want %d", path, len(entries), len(files))
	}
	for _, file := range files {
		name := filepath.Join(path, file.Path)
		info, err := os.Lstat(name)
		fixtureOK(err)
		if info.Mode() != file.Mode || digestBytes([]byte(contents(t, name))) != file.SHA256 {
			t.Fatalf("%q differs from the old verified input", name)
		}
	}
}

func testManagedComposeOccupiedPreview(t *testing.T) {
	f, _ := managedPlanningFixture(t)
	t.Chdir(f.root)
	dir, attempt := holdManagedSetupAttempt(t, f)
	attempt.ManagedAuth = filepath.Join(f.base, "isolated-native-login.json")
	fixtureOK(saveJSON(dir, "attempt.json", attempt))
	settings := managedTestSettings(attempt.ManagedAuth)
	settingsPath := filepath.Join(dir, "settings.toml")
	write(t, settingsPath, marshalManagedSettings(t, settings, true), 0600)
	var old verification
	fixtureOK(readJSON(f.p.state, "verified.json", &old))
	backup := attempt.Personal + ".backup-" + attempt.ID
	tool := filepath.Join(f.base, "bin", "docker")
	dockerCalled := filepath.Join(f.base, "docker-called")
	write(t, tool, "#!/bin/sh\ntouch "+shellArg(dockerCalled)+"\nexit 98\n", 0700)
	compose := func(action string, args ...string) []string {
		return append([]string{"setup-compose", dir, action}, args...)
	}
	review := func(action string) composeSetupReview {
		t.Helper()
		status, out := invoke("", compose(action, settingsPath)...)
		if status != 0 || !strings.Contains(out, fmt.Sprintf("Upgrade. Preserve the old kit at %q.", backup)) ||
			!strings.Contains(out, "compose.toml: 0600 ") {
			t.Fatalf("%s status %d: %s", action, status, out)
		}
		var review composeSetupReview
		fixtureOK(readJSON(dir, composeReviewRecord, &review))
		assertAbsent(t, backup)
		assertManagedBackup(t, attempt.Personal, old.Files)
		return review
	}
	original := review("stage")
	file := filepath.Join(attempt.Personal, "compose.toml")
	data := contents(t, file)
	write(t, file, "# local edit\n"+data, 0600)
	expect(t, 1, "use explicit repair or review", compose("restage", settingsPath)...)
	write(t, file, data, 0600)
	extra := filepath.Join(attempt.Personal, "untracked")
	write(t, extra, "owner file", 0600)
	expect(t, 1, "five expected files", compose("restage", settingsPath)...)
	fixtureOK(os.Remove(extra))
	moved := attempt.Personal + ".moved"
	fixtureOK(os.Rename(attempt.Personal, moved))
	fixtureOK(os.Symlink(moved, attempt.Personal))
	expect(t, 1, "cannot be a symlink", compose("restage", settingsPath)...)
	fixtureOK(os.Remove(attempt.Personal))
	fixtureOK(os.Rename(moved, attempt.Personal))
	verified := filepath.Join(f.p.state, "verified.json")
	fixtureOK(os.Rename(verified, verified+".saved"))
	expect(t, 1, "use explicit repair or review", compose("restage", settingsPath)...)
	fixtureOK(os.Rename(verified+".saved", verified))
	other := attempt
	other.ManagedAuth = filepath.Join(f.base, "different-auth.json")
	fixtureOK(saveJSON(dir, "attempt.json", other))
	expect(t, 1, "differs from the managed login", compose("restage", settingsPath)...)
	fixtureOK(saveJSON(dir, "attempt.json", attempt))

	current := review("restage")
	if original.ID != current.ID || original.Token == current.Token {
		t.Fatal("identical restage should keep the ID and invalidate the older approval")
	}
	approve := func(action string, review composeSetupReview) []string {
		return compose(action, "--owner-confirmed", review.ID, review.Revision, review.Token)
	}
	expect(t, 1, "occupied", approve("install", current)...)
	expect(t, 1, "review changed", approve("upgrade", original)...)
	git(t, f.root, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
		"commit", "-qm", "different source", "--allow-empty")
	expect(t, 1, "Git revision changed", approve("upgrade", current)...)
	git(t, f.root, "update-ref", "HEAD", current.Revision)
	assertAbsent(t, dockerCalled)
	installManagedDockerStub(t, filepath.Join(f.base, "bin"))

	// Identical bytes and modes at a different directory identity still drift.
	fixtureOK(os.Rename(attempt.Personal, moved))
	mkdir(t, attempt.Personal)
	for _, file := range old.Files {
		write(t, filepath.Join(attempt.Personal, file.Path), contents(t, filepath.Join(moved, file.Path)), file.Mode)
	}
	expect(t, 1, "old managed directory", approve("upgrade", current)...)
	fixtureOK(os.RemoveAll(attempt.Personal))
	fixtureOK(os.Rename(moved, attempt.Personal))

	mkdir(t, backup)
	parent, err := os.OpenRoot(filepath.Dir(attempt.Personal))
	fixtureOK(err)
	defer parent.Close()
	beforeCollision, err := os.Stat(backup)
	fixtureOK(err)
	if err := current.moveOldKit(t.Context(), parent); !errors.Is(err, os.ErrExist) {
		t.Fatalf("exclusive rename must reject even an empty backup: %v", err)
	}
	afterCollision, err := os.Stat(backup)
	fixtureOK(err)
	if !os.SameFile(beforeCollision, afterCollision) {
		t.Fatal("exclusive rename replaced an existing empty directory")
	}
	sentinel := filepath.Join(backup, "keep")
	write(t, sentinel, "keep", 0600)
	expect(t, 1, "reviewed backup is occupied", approve("upgrade", current)...)
	expect(t, 1, "must be vacant", compose("restage", settingsPath)...)
	if contents(t, sentinel) != "keep" {
		t.Fatal("backup collision clobbered the existing path")
	}
	assertManagedBackup(t, attempt.Personal, old.Files)
	fixtureOK(os.RemoveAll(backup))
	expect(t, 0, "Preserved the old kit", approve("upgrade", current)...)
	assertManagedBackup(t, backup, old.Files)

	// Refuse all wrong pins and a different valid managed kit before readiness.
	write(t, tool, "#!/bin/sh\ntouch "+shellArg(dockerCalled)+"\nexit 98\n", 0700)
	proof := []string{"setup-proof", dir, "personal", "--owner-confirmed"}
	expect(t, 1, "differs from the approved install", proof...)
	wrong := strings.Repeat("a", len(current.Revision))
	expect(t, 1, "differs from the approved install", append(slices.Clone(proof), current.ID, wrong)...)
	expect(t, 1, "differs from the approved install", append(slices.Clone(proof), strings.Repeat("0", 64), current.Revision)...)
	pinnedProof := append(proof, current.ID, current.Revision)
	git(t, f.root, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "proof drift", "--allow-empty")
	expect(t, 1, "Git revision changed", pinnedProof...)
	git(t, f.root, "update-ref", "HEAD", current.Revision)
	fixtureOK(os.Rename(attempt.Personal, moved))
	fixtureOK(stageManagedTestKit(t.Context(), attempt.Personal, f.tool, filepath.Join(f.base, "compose-input.toml"), fileIdentity{}))
	expect(t, 1, "installed managed digest differs", pinnedProof...)
	for _, path := range []string{dockerCalled, filepath.Join(dir, "evidence"), filepath.Join(dir, "handoff.json")} {
		assertAbsent(t, path)
	}
	assertManagedBackup(t, backup, old.Files)
}
