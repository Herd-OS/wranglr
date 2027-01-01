package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/pelletier/go-toml/v2"
)

// Seed the first verification by running proof with a different, runnable
// launcher. The appended fixture marker changes its identity without changing
// the kit between verification and the upgrade attempt.
func verifiedOldManagedKit(t *testing.T, explicitFalse bool) (fixture, string, string, verification) {
	t.Helper()
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("managed upgrade fixture requires Linux amd64")
	}
	f := newFixture(t)
	t.Setenv("XDG_STATE_HOME", filepath.Join(f.base, "owner's local state"))
	var projectErr error
	f.p, projectErr = projectAt(f.root)
	fixtureOK(projectErr)
	t.Setenv("WRANGLR_CODEX_AUTO_REVIEW", "1")
	t.Setenv("CODEX_HOME", filepath.Join(f.base, "host-codex"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(f.base, "data"))
	old := filepath.Join(f.base, "old-wranglr")
	write(t, old, contents(t, f.tool)+"older launcher fixture\n", 0700)
	oldRoot, err := openComposeExecutableRoot(old)
	fixtureOK(err)
	defer oldRoot.Close()
	binary, err := identifyComposeExecutable(t.Context(), oldRoot, filepath.Base(old))
	fixtureOK(err)
	auth := filepath.Join(f.base, "isolated proof login.json")
	f.provisionComposeLogin(t, auth)
	settings := managedTestSettings(auth)
	specDir := "project specs"
	settings.SpecDir = &specDir
	mkdir(t, filepath.Join(f.root, "approved specs"))
	mkdir(t, filepath.Join(f.root, "alternate specs"))
	fixtureOK(os.Symlink("approved specs", filepath.Join(f.root, specDir)))
	data, err := toml.Marshal(settings)
	fixtureOK(err)
	raw := "# preserve comments and spacing\n" + string(data)
	if explicitFalse {
		raw = "implementation_reviews  =  false # keep explicit false\n" + raw
	}
	mkdir(t, f.p.personal)
	fixtureOK(writeComposePreview(t.Context(), f.p.personal, []byte(raw), oldRoot, binary, auth))
	installManagedDockerStub(t, filepath.Join(f.base, "bin"))
	t.Setenv("WRANGLR_SELECTION", "personal")
	codex := filepath.Join(f.base, "bin", "codex")
	shim := contents(t, codex)
	write(t, codex, strings.Replace(shim, shellArg(f.tool), shellArg(old), 1), 0700)
	cmd := exec.Command(old, "fixture-cli", "setup", "--interactive")
	if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "Verification saved") {
		t.Fatalf("seed old kit: %v\n%s", err, out)
	}
	write(t, codex, shim, 0700)
	t.Setenv("WRANGLR_SELECTION", "")
	fixtureOK(os.Remove(f.codexLog))
	record, _, err := f.p.verified()
	fixtureOK(err)
	return f, auth, raw, record
}

// Observe the synchronous prompt, before the launcher reads any answer.
type upgradeTranscript struct {
	buffer       bytes.Buffer
	onPrompt     func() error
	beforeChoice func(string)
	onPreview    func()
	onInstalled  func()
	onFinalSave  func()
	shortInline  bool
}

func (w *upgradeTranscript) Write(data []byte) (int, error) {
	const prompt = "Choose 1 or 2:"
	part := string(data)
	prior := w.buffer.String()
	if w.onPreview != nil && strings.Contains(part, "Preparing the managed upgrade preview") {
		w.onPreview()
	}
	if w.beforeChoice != nil && strings.Contains(part, prompt) {
		w.beforeChoice(prior + part)
	}
	if strings.Contains(part, prompt) || !strings.Contains(prior, prompt) && strings.Contains(prior+part, prompt) {
		if err := w.onPrompt(); err != nil {
			return 0, err
		}
	}
	if w.shortInline && strings.Contains(part, "Literal checks:") {
		return w.buffer.Write(data[:strings.Index(part, "Literal checks:")])
	}
	if w.onInstalled != nil && strings.Contains(string(data), "Installed managed Compose") {
		w.onInstalled()
	}
	if w.onFinalSave != nil && strings.Contains(part, "Proof and cleanup confirmed. Rechecking inputs and saving verification.") {
		w.onFinalSave()
	}
	return w.buffer.Write(data)
}

func (w *upgradeTranscript) String() string {
	return w.buffer.String()
}

// Capture only bytes already accepted by the output stream on the first
// input read, independently of the writer's prompt callback.
type observedUpgradeInput struct {
	input  *strings.Reader
	output *upgradeTranscript
	first  string
	reads  int
}

func (r *observedUpgradeInput) Read(p []byte) (int, error) {
	if r.reads == 0 {
		r.first = r.output.String()
	}
	r.reads++
	return r.input.Read(p)
}

const expectedLoginRecovery = "Run wranglr setup --interactive to repair and verify the sandbox setup. Sign in if prompted."

func TestManagedUpgradeDecisionsAndFailures(t *testing.T) {
	for _, test := range []struct {
		name, answer, result string
		code                 int
		installed            bool
	}{
		{"preserve omitted reviews", "1\n", "Verification saved", 0, true},
		{"preserve false reviews", "Install and verify\n", "Verification saved", 0, true},
		{"inline review", "Stop\n", "Managed upgrade stopped", 0, false},
		{"refresh", "yes\n", expectedLoginRecovery, 1, true},
		{"verbose success", "1\n", "Verification saved", 0, true},
		{"unknown proof", "1\n", "setup proof failed during native start", 1, true},
		{"verbose unknown proof", "1\n", "setup proof failed during native start", 1, true},
		{"unreadable intent", "1\n", "Managed install state is uncertain", 1, true},
		{"missing intent", "1\n", "Managed install state is uncertain", 1, true},
		{"short inline", "1\n", "display managed upgrade for approval", 1, false},
		{"unsafe path", "1\n", "cannot safely display staged paths", 1, false},
		{"preview drift", "yes\n", "managed kit metadata differs", 1, false},
		{"stop", "Stop\n", "Managed upgrade stopped", 0, false},
		{"EOF", "1", "Managed upgrade stopped", 0, false},
		{"no default", "\n", "requires an explicit", 1, false},
		{"preview output failure", "1\n", "display managed upgrade for approval", 1, false},
		{"pin drift", "yes\n", "version differs from compose.toml", 1, false},
		{"revision drift", "yes\n", "Git revision changed", 1, false},
		{"destination drift", "yes\n", "directory, inventory, bytes or modes changed", 1, false},
		{"backup collision", "yes\n", "reviewed backup is occupied", 1, false},
		{"interrupted intent", "yes\n", "this attempt already started a managed install", 1, false},
		{"interrupted intent during readiness", "yes\n", "this attempt already started a managed install", 1, false},
		{"spec directory drift", "yes\n", "resolved spec directory changed after", 1, true},
		{"proof readiness failure", "yes\n", "setup proof failed", 1, true},
		{"cleanup failure", "yes\n", "proof cleanup is unconfirmed", 1, true},
		{"final revision recheck failure", "yes\n", "Git revision changed", 1, true},
		{"evidence lost before final save", "yes\n", "Cannot confirm setup handoff proof evidence", 1, true},
		{"prepare evidence lost before final save", "yes\n", "Cannot confirm setup handoff proof evidence", 1, true},
		{"missing login", "yes\n", "isolated native login file is missing", 1, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			f, auth, raw, old := verifiedOldManagedKit(t, test.name == "preserve false reviews")
			if test.name == "unsafe path" {
				original := os.Getenv("XDG_STATE_HOME")
				t.Setenv("XDG_STATE_HOME", original+"\tunsafe")
				fixtureOK(os.Rename(original, os.Getenv("XDG_STATE_HOME")))
				f.p = fixtureValue(projectAt(f.root))
			}
			inline := test.name == "inline review" || test.name == "short inline"
			recordPath := filepath.Join(f.p.state, "verified.json")
			before := contents(t, recordPath)
			oldDir, err := os.Stat(f.p.personal)
			fixtureOK(err)
			trace := filepath.Join(f.base, "docker-calls")
			docker := filepath.Join(f.base, "bin", "docker")
			shim := contents(t, docker)
			writeDocker := func(hook string) {
				write(t, docker, "#!/bin/sh\nprintf '%s %s\\n' \"$5\" \"$6\" >>"+shellArg(trace)+"\n"+
					hook+strings.TrimPrefix(shim, "#!/bin/sh\n"), 0700)
			}
			dockerHook := ""
			switch test.name {
			case "missing login":
				fixtureOK(os.Remove(auth))
			case "pin drift":
				dockerHook = `if [ "$5" = version ]; then echo 28.0.0; exit 0; fi` + "\n"
			case "proof readiness failure":
				dockerHook = `case "$HOME:$5" in */wranglr-compose-client-*:version) exit 2;; esac` + "\n"
			case "cleanup failure":
				dockerHook = `case "$HOME" in */compose-owner) touch "$HOME/fixture-deny-remove";; esac` + "\n"
			case "final revision recheck failure":
				original := old.Proof.Revision
				git(t, f.root, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "new revision", "--allow-empty")
				drift := strings.TrimSpace(git(t, f.root, "rev-parse", "HEAD"))
				git(t, f.root, "update-ref", "HEAD", original)
				dockerHook = `if [ "$5:$6" = network:rm ]; then /usr/bin/git -C ` + shellArg(f.root) + " update-ref HEAD " + drift + " || exit 98; fi\n"
			}
			writeDocker(dockerHook)

			var review composeSetupReview
			var attempt string
			prompts := 0
			var detail string
			out := &upgradeTranscript{onPrompt: func() error {
				prompts++
				assertAbsent(t, trace)
				assertAbsent(t, f.codexLog)
				if contents(t, recordPath) != before {
					t.Fatal("verification changed before consent")
				}
				assertManagedBackup(t, f.p.personal, old.Files)
				attempts, err := filepath.Glob(filepath.Join(f.p.state, "setup-*"))
				fixtureOK(err)
				if len(attempts) != 1 {
					t.Fatalf("expected one private attempt, got %q", attempts)
				}
				attempt = attempts[0]
				fixtureOK(readJSON(attempt, composeReviewRecord, &review))
				if !inline {
					info, err := os.Lstat(filepath.Join(attempt, "review.txt"))
					fixtureOK(err)
					if info.Mode() != 0600 || !ownedByUser(info) {
						t.Fatal("unsafe review file")
					}
				}
				if contents(t, filepath.Join(attempt, composeStage, composeSettingsFile)) != raw {
					t.Fatal("preview changed the raw settings")
				}
				staged, err := openComposePreview(filepath.Join(attempt, composeStage))
				fixtureOK(err)
				defer staged.Close()
				launcher, err := runningComposeLauncher(f.tool)
				fixtureOK(err)
				files, err := identifyComposePreview(t.Context(), staged, launcher, auth)
				fixtureOK(err)
				if composePreviewID(files) != review.ID {
					t.Fatal("review ID differs from staged files")
				}
				for i, file := range files {
					prior := review.OldFiles[i]
					tuple := fmt.Sprintf("%s: %04o %s -> %04o %s", file.Path, prior.Mode, prior.SHA256, file.Mode, file.SHA256)
					if file.Path != prior.Path || !slices.Contains(old.Files, prior) || !strings.Contains(detail, tuple) {
						t.Fatalf("missing staged identity for %s", file.Path)
					}
				}
				for _, check := range managedTestSettings(auth).Checks {
					if !strings.Contains(detail, fmt.Sprintf("%q: argv %q, failure exits %v", check.Name, check.Argv, check.FailureExits)) {
						t.Fatalf("missing literal check %s", check.Name)
					}
				}
				assertAbsent(t, review.Backup)
				switch test.name {
				case "unknown proof", "verbose unknown proof", "missing intent", "unreadable intent":
					write(t, filepath.Join(attempt, "fixture-proof-failure"), test.name, 0600)
				case "refresh":
					write(t, filepath.Join(attempt, "fixture-refresh-auth"), "synthetic login change", 0600)
				case "preview drift":
					write(t, filepath.Join(attempt, composeStage, "cookbook.md"), "tampered", 0600)
				case "revision drift":
					git(t, f.root, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "after preview", "--allow-empty")
				case "destination drift":
					// Replace the directory while keeping the exact verified files.
					displaced := f.p.personal + ".displaced"
					fixtureOK(os.Rename(f.p.personal, displaced))
					mkdir(t, f.p.personal)
					for _, file := range old.Files {
						write(t, file.Target, contents(t, filepath.Join(displaced, file.Path)), file.Mode.Perm())
					}
				case "backup collision":
					write(t, review.Backup, "occupant", 0600)
				case "interrupted intent":
					fixtureOK(publishJobJSON(attempt, composeInstallIntent, composeInstallPrefix, composeSetupInstall{Review: review}))
				case "interrupted intent during readiness":
					const fixtureIntent = "fixture-install-intent"
					fixtureOK(saveJSON(attempt, fixtureIntent, composeSetupInstall{Review: review}))
					writeDocker(`if [ "$5" = image ]; then mv ` + shellArg(filepath.Join(attempt, fixtureIntent)) +
						" " + shellArg(filepath.Join(attempt, composeInstallIntent)) + " || exit 98; fi\n")
				case "preview output failure":
					return syscall.ENOSPC
				}
				return nil
			}}
			out.shortInline = test.name == "short inline"
			out.onPreview = func() {
				if inline {
					dirs, err := filepath.Glob(filepath.Join(f.p.state, "setup-*"))
					fixtureOK(err)
					if len(dirs) != 1 {
						t.Fatal(dirs)
					}
					mkdir(t, filepath.Join(dirs[0], "review.txt"))
				}
			}
			out.beforeChoice = func(prompt string) {
				if inline {
					detail = prompt
					return
				}
				for line := range strings.SplitSeq(prompt, "\n") {
					if !strings.HasPrefix(line, "cat ") {
						continue
					}
					data, err := exec.Command("/bin/sh", "-c", line).Output()
					fixtureOK(err)
					detail = string(data)
				}
				if detail == "" || strings.Contains(prompt, "Literal checks:") {
					t.Fatal(prompt)
				}
			}
			if test.name == "spec directory drift" {
				out.onInstalled = func() {
					link := filepath.Join(f.root, "project specs")
					fixtureOK(os.Remove(link))
					fixtureOK(os.Symlink("alternate specs", link))
				}
			}
			if test.name == "evidence lost before final save" || test.name == "prepare evidence lost before final save" {
				out.onFinalSave = func() {
					var handoff setupHandoff
					fixtureOK(readJSON(attempt, "handoff.json", &handoff))
					fixtureOK(verifyEvidence(attempt, f.root, handoff.Verified.Proof))
					assertAbsent(t, filepath.Join(attempt, "evidence", "cleanup-pending"))
					lost := filepath.Join(attempt, "evidence")
					if test.name == "prepare evidence lost before final save" {
						lost = filepath.Join(lost, "prepare")
					}
					fixtureOK(os.RemoveAll(lost))
				}
			}
			args := []string{"setup"}
			verbose := strings.HasPrefix(test.name, "verbose")
			if verbose {
				args = append(args, "--verbose")
			}
			in := &observedUpgradeInput{input: strings.NewReader(test.answer), output: out}
			var diagnostics bytes.Buffer
			code := (cli{in: in, out: out, err: io.MultiWriter(&diagnostics, out), setupAuthOwner: fixtureSetupAuthOwner()}).run(args)
			stderr := diagnostics.String()
			transcript := out.String()
			for _, secret := range []string{"synthetic-access", "synthetic-id", "synthetic-refresh", "PRIVATE_PROOF_DETAIL", "PRIVATE_INSTALL_DETAIL"} {
				if strings.Contains(transcript+detail, secret) {
					t.Fatal("disclosed private data")
				}
			}
			if code != 0 && strings.Contains(transcript, "Verification saved.") {
				t.Fatal(transcript)
			}
			if code != test.code || !strings.Contains(transcript, test.result) || strings.Contains(transcript, "/exit") || strings.Contains(transcript, composeFixtureAuth) {
				t.Fatalf("setup exit %d, want %d and %q\n%s", code, test.code, test.result, transcript)
			}
			assertAbsent(t, f.codexLog)
			if test.name == "missing login" || test.name == "unsafe path" {
				if in.reads != 0 || strings.Contains(transcript, "Choose 1 or 2") {
					t.Fatal("offered approval for unavailable review")
				}
				assertManagedBackup(t, f.p.personal, old.Files)
				if prompts != 0 || contents(t, recordPath) != before {
					t.Fatal("unsafe or missing inputs should block before consent without replacing verification")
				}
				assertAbsent(t, trace)
				return
			}
			if prompts != 1 || strings.Contains(transcript, review.Token) {
				t.Fatalf("expected one prompt and a private token, got %d\n%s", prompts, transcript)
			}
			if test.name == "preview output failure" || test.name == "short inline" {
				if in.reads != 0 || strings.Contains(transcript, "Installed managed Compose") || strings.Contains(transcript, "Running the approved") {
					t.Fatal(transcript)
				}
				assertAbsent(t, trace)
			} else {
				if in.reads == 0 || !strings.HasSuffix(in.first, "Choose 1 or 2: ") {
					t.Fatal(in.reads, in.first)
				}
				assertTranscriptOrder(t, in.first, "Replace the personal Managed Compose", review.Destination,
					"Preserve the old kit", review.Backup, "Changed files: "+composeEntry, "Keep compose.toml byte for byte",
					review.Revision, composeSocket, "29.0.0", "2.40.1", managedTestSettings(auth).Image, auth, "Proof check: \"verify\"",
					"local Docker", "installs this exact preview", "temporary Docker resources", "disposable checkout",
					"read-only checkout and Git", "job network", "private copy", "transfer data", "Docker socket",
					"collects evidence", "credential copies", "1. Install and verify", "2. Stop", "Choose 1 or 2:")
				if verbose {
					assertTranscriptOrder(t, in.first, f.root, review.Destination, "Preview ID: "+review.ID, old.SpecDir, "Prerequisites: [\"docker\"]")
				}
				if inline && !strings.Contains(in.first, "Literal checks:") || !inline && !strings.Contains(in.first, "cat '") {
					t.Fatal(in.first)
				}
				assertTranscriptOrder(t, transcript, review.Destination, review.Backup, review.Revision, auth, "read-only checkout and Git", "job network", "private copy", "transfer data", "Docker socket", "credential copies", "1. Install and verify", "2. Stop", "Choose 1 or 2:")
			}
			assertTranscriptOrder(t, detail, review.Destination, review.Backup, review.Revision, review.ID, old.SpecDir, "Docker boundary (pinned)", composeSocket, "29.0.0", "2.40.1", managedTestSettings(auth).Image, "Implementation reviews enabled: false", "\"verify\"", "\"literal\"", auth, "file metadata checked")
			if strings.Contains(detail, review.Token) || strings.Contains(detail, composeFixtureAuth) {
				t.Fatal("private review data disclosed")
			}
			if test.name == "inline review" {
				assertTranscriptOrder(t, detail, "Literal checks:", "Choose 1 or 2:")
			}
			for _, file := range old.Files {
				if !strings.Contains(detail, filepath.Join(attempt, composeStage, file.Path)) || !strings.Contains(detail, fmt.Sprintf("%04o %s ->", file.Mode, file.SHA256)) {
					t.Fatalf("missing staged path or identity for %q", file.Path)
				}
			}
			if test.installed && code != 0 && test.name != "missing intent" && test.name != "unreadable intent" {
				assertTranscriptOrder(t, transcript, "Installed managed Compose", "Upgrade not verified.", "no new verification was saved")
				if strings.Contains(transcript, "Verification saved.") {
					t.Fatal(transcript)
				}
			}
			if test.installed && code == 0 {
				assertTranscriptOrder(t, transcript, "installing the approved kit", "Running the approved setup proof", "Proof and cleanup confirmed", "saving verification", "Verification saved", "wranglr doctor")
			}
			if !test.installed {
				if test.name == "backup collision" {
					if contents(t, review.Backup) != "occupant" {
						t.Fatal("occupied backup path was overwritten")
					}
				} else {
					assertAbsent(t, review.Backup)
				}
				assertManagedBackup(t, f.p.personal, old.Files)
			} else {
				backupDir, err := os.Stat(review.Backup)
				fixtureOK(err)
				if !os.SameFile(oldDir, backupDir) {
					t.Fatal("backup does not preserve the original directory")
				}
				assertManagedBackup(t, review.Backup, old.Files)
				if contents(t, filepath.Join(f.p.personal, composeSettingsFile)) != raw {
					t.Fatal("installed settings differ from the exact staged bytes")
				}
			}
			switch test.result {
			case "Verification saved":
				current, book, err := f.p.verified()
				fixtureOK(err)
				fixtureOK(book.verifyManagedExecutable())
				if current.Proof.ID == old.Proof.ID || current.Proof.Revision != review.Revision || current.SpecDir != old.SpecDir {
					t.Fatalf("saved proof does not bind the reviewed revision and settings: %+v", current)
				}
				assertAbsent(t, attempt)
			default:
				if contents(t, recordPath) != before {
					t.Fatal("stopped or failed upgrade replaced the prior record")
				}
			}
			switch test.name {
			case "unreadable intent", "missing intent":
				if test.name == "unreadable intent" {
					if !strings.HasPrefix(stderr, "proof cleanup is unconfirmed.") || strings.Contains(transcript, "saving verification") {
						t.Fatal(transcript)
					}
					assertTranscriptOrder(t, stderr, "Use the proof ID", "Managed install state is uncertain", "Reconcile the destination", attempt, "setup proof failed during native start.")
				} else if !strings.HasPrefix(stderr, "Managed install state is uncertain. Reconcile the destination") {
					t.Fatal(stderr)
				}
				if !strings.Contains(stderr, attempt) || !strings.Contains(stderr, "native start") || strings.Contains(stderr, expectedLoginRecovery) {
					t.Fatal(stderr)
				}
				_, err := os.Stat(attempt)
				fixtureOK(err)
			case "unknown proof", "verbose unknown proof":
				assertTranscriptOrder(t, stderr, "Upgrade not verified.", "Inspect the kit", "wranglr setup --interactive", "native start", "Proof cleanup confirmed.")
				if strings.Contains(stderr, expectedLoginRecovery) || strings.Contains(stderr, "Failed upgrade stage: native start. Cause: proof did not complete.") != verbose {
					t.Fatal(stderr)
				}
			case "refresh":
				assertTranscriptOrder(t, transcript, "Upgrade not verified.", expectedLoginRecovery, "isolated Codex login", "without offering sign-in")
				if strings.Contains(transcript, "Reconcile the destination") {
					t.Fatal(transcript)
				}
				write(t, filepath.Join(attempt, "evidence", "stale-login.log"), "previous installation failed: isolated login refresh failed", 0600)
				_, doctor := f.checkCalls(t, []string{"doctor"}, "", 1, doctorRepair, modelFreeCalls, "")
				assertTranscriptOrder(t, doctor, "Saved project verification could not be confirmed", "wranglr setup --interactive", "FAIL Verified cookbook:", "Not checked Managed launcher:", "Not checked Recipe readiness:")
				for _, inference := range []string{"login", "refresh", "install", "upgrade", "ready to start"} {
					if strings.Contains(strings.ToLower(doctor), inference) {
						t.Fatal(doctor)
					}
				}
				_, inspection := f.checkCalls(t, []string{"setup", "--interactive"}, "1\n", 1, "Startup sign-in skipped", append(slices.Clone(modelFreeCalls), "--cd"), "")
				if strings.Contains(inspection, "Managed login is missing") || contents(t, recordPath) != before {
					t.Fatal(inspection)
				}
			case "inline review", "preview drift", "stop", "EOF", "no default", "preview output failure", "revision drift":
				assertAbsent(t, trace)
			case "interrupted intent", "interrupted intent during readiness":
				if !strings.HasPrefix(stderr, "previous managed install was interrupted. Reconcile the destination") {
					t.Fatal(stderr)
				}
				if test.name == "interrupted intent" {
					assertAbsent(t, trace)
				} else if got := strings.Fields(contents(t, trace)); !slices.Equal(got, []string{"version", "--format", "compose", "version", "image", "inspect"}) {
					t.Fatalf("interrupted intent ran Docker beyond read-only pin checks: %v", got)
				}
				if !strings.Contains(transcript, attempt) {
					t.Fatal("interrupted intent did not report the retained attempt path")
				}
				intent, err := readComposeSetupInstall(attempt)
				fixtureOK(err)
				if intent.Installed {
					t.Fatal("an interrupted intent was overwritten")
				}
				expect(t, 1, "previous managed install was interrupted", "setup")
			case "proof readiness failure":
				assertTranscriptOrder(t, transcript, "proof prepare evidence is missing", "Reconcile the destination", "Upgrade not verified.")
				expect(t, 1, "proof prepare evidence is missing", "setup")
			case "evidence lost before final save":
				assertTranscriptOrder(t, stderr, "Upgrade not verified.", "wranglr setup --interactive", "Final verification or save failed", "Cannot confirm setup handoff proof evidence", "complete a fresh proof", "Proof cleanup confirmed.")
				for _, unexpected := range []string{"before prepare", "Reconcile", "Private evidence:", attempt} {
					if strings.Contains(stderr, unexpected) {
						t.Fatal(stderr)
					}
				}
				assertAbsent(t, attempt)
			case "prepare evidence lost before final save":
				assertTranscriptOrder(t, stderr, "Upgrade not verified.", "wranglr setup --interactive", "Cannot confirm setup handoff proof evidence", "complete a fresh proof", "Proof cleanup confirmed.")
				if strings.Contains(stderr, "Reconcile") {
					t.Fatal(stderr)
				}
				var handoff setupHandoff
				fixtureOK(readJSON(attempt, "handoff.json", &handoff))
				evidence := filepath.Join(attempt, "evidence")
				stopped := filepath.Join(evidence, handoff.Verified.Proof.StopEvidence, "stopped.json")
				receipt := contents(t, stopped)
				write(t, stopped, strings.Replace(receipt, handoff.Verified.Proof.ID, "setup-unrelated", 1), 0600)
				expect(t, 1, "proof prepare evidence is missing", "setup", "--interactive")
				write(t, stopped, receipt, 0600)
				marker := filepath.Join(evidence, "cleanup-pending")
				mkdir(t, marker)
				code, out := invoke("", "setup", "--interactive")
				if code != 1 || !strings.Contains(out, fmt.Sprintf("proof cleanup is unconfirmed for setup attempt %q", filepath.Base(attempt))) ||
					!strings.Contains(out, "Restore access to its cleanup marker") || strings.Contains(out, marker) {
					t.Fatal(code, out)
				}
				fixtureOK(os.Remove(marker))
				expect(t, 1, "Setup cancelled or incomplete", "setup", "--interactive")
				if contents(t, recordPath) != before || contents(t, stopped) != receipt {
					t.Fatal("retry changed verification or retained cleanup evidence")
				}
			case "cleanup failure":
				if !strings.HasPrefix(stderr, "proof cleanup is unconfirmed.") {
					t.Fatal(stderr)
				}
				assertTranscriptOrder(t, stderr, "proof cleanup is unconfirmed", attempt, "Use the proof ID", "Confirm that proof execution has stopped", "retry setup", "Upgrade not verified.")
				expect(t, 1, "proof cleanup is unconfirmed", "setup")
			}
		})
	}
}

func TestManagedLaunchPreflightOrder(t *testing.T) {
	f, _, _, old := verifiedOldManagedKit(t, false)
	fixturePluginHome(t, f)
	recordPath := filepath.Join(f.p.state, "verified.json")
	saved := contents(t, recordPath)
	trace := filepath.Join(f.base, "calls")
	docker := filepath.Join(f.base, "bin", "docker")
	dockerShim := contents(t, docker)
	codex := filepath.Join(f.base, "bin", "codex")
	write(t, codex, "#!/bin/sh\nprintf 'codex %s\\n' \"$*\" >>"+shellArg(trace)+"\n"+
		strings.TrimPrefix(contents(t, codex), "#!/bin/sh\n"), 0700)
	write(t, docker, "#!/bin/sh\nprintf 'docker %s\\n' \"$5\" >>"+shellArg(trace)+"\n"+
		strings.TrimPrefix(dockerShim, "#!/bin/sh\n"), 0700)
	helperSentinel := filepath.Join(f.p.personal, doctorComposeHelperSentinel)
	write(t, helperSentinel, "", 0600)
	for _, args := range [][]string{nil, {"fork", fixtureID}} {
		fixtureOK(os.Remove(recordPath))
		expect(t, 1, setupRequired, args...)
		write(t, recordPath, saved, 0600)
		expect(t, 1, errStaleManagedLauncher.Error(), args...)
		extra := filepath.Join(f.p.personal, "cookbook.md")
		original := contents(t, extra)
		write(t, extra, "tampered", 0600)
		expect(t, 1, "setup --interactive", args...)
		write(t, extra, original, 0600)
		assertAbsent(t, trace)
		if contents(t, helperSentinel) != "" {
			t.Fatal("launch invoked the rejected managed helper")
		}
	}
	fixtureOK(os.Remove(helperSentinel))
	if contents(t, recordPath) != saved {
		t.Fatal("launch changed the verification record")
	}

	status, transcript := invoke("1\n", "setup")
	if status != 0 {
		t.Fatalf("upgrade failed: %s", transcript)
	}
	if contents(t, recordPath) == saved {
		t.Fatalf("upgrade kept the old record %s", old.Proof.ID)
	}
	for _, args := range [][]string{nil, {"fork", fixtureID}} {
		t.Setenv("WRANGLR_OLD_CODEX", "yes")
		write(t, trace, "", 0600)
		expect(t, 1, "upgrade codex", args...)
		if got := contents(t, trace); got != "codex --version\n" {
			t.Fatalf("version gate called extra processes: %s", got)
		}
		t.Setenv("WRANGLR_OLD_CODEX", "")
		for _, problem := range []struct{ skill, diagnostic string }{
			{"old", "install version " + pluginVersion},
			{"unknown", "did not return its local skills list"},
			{"malformed", "skill discovery returned no skills/list data"},
			{"wrong-project", "skill discovery did not return a skills list for the requested project"},
		} {
			t.Setenv("WRANGLR_SKILL", problem.skill)
			write(t, trace, "", 0600)
			expect(t, 1, problem.diagnostic, args...)
			if got := contents(t, trace); got != "codex --version\ncodex app-server --listen stdio://\n" {
				t.Fatalf("plugin preflight called extra processes: %s", got)
			}
		}
		t.Setenv("WRANGLR_SKILL", "")
		write(t, trace, "", 0600)
		expect(t, 0, "", args...)
		assertTranscriptOrder(t, contents(t, trace), "codex --version", "codex app-server", "docker version", "docker compose", "docker image", "codex ")
		if !strings.Contains(contents(t, trace), "$wranglr:wranglr-lead") {
			t.Fatal("passing preflight did not start the Lead")
		}
	}

	write(t, trace, "", 0600)
	write(t, docker, "#!/bin/sh\nif [ \"$5\" = image ]; then printf changed >>"+shellArg(filepath.Join(f.p.personal, "cookbook.md"))+"; fi\n"+
		strings.TrimPrefix(dockerShim, "#!/bin/sh\n"), 0700)
	expect(t, 1, "setup --interactive")
	if got := contents(t, trace); got != "codex --version\ncodex app-server --listen stdio://\ncodex plugin marketplace list --json\ncodex plugin list --marketplace wranglr-local --json\n" {
		t.Fatalf("Lead opened after readiness changed the verified files: %s", got)
	}
}

func TestManagedUpgradeRoutingKeepsInteractiveEscape(t *testing.T) {
	for _, name := range []string{"explicit interactive", "extra file", "unrecognized metadata", "matching"} {
		t.Run(name, func(t *testing.T) {
			f, auth, _, _ := verifiedOldManagedKit(t, false)
			args := []string{"setup"}
			switch name {
			case "explicit interactive":
				args = append(args, "--interactive")
			case "extra file":
				write(t, filepath.Join(f.p.personal, "owner-notes"), "unexpected inventory", 0600)
			case "unrecognized metadata":
				write(t, filepath.Join(f.p.personal, composeSettingsFile), "legacy_field = 'unknown'\n", 0600)
			case "matching":
				result, output := invoke("1\n", "setup")
				if result != 0 {
					t.Fatal(output)
				}
			}
			calls, out := f.checkCalls(t, args, "", 1, "no verification saved", append(modelFreeCalls[:len(modelFreeCalls):len(modelFreeCalls)], "--cd"), "")
			if strings.Contains(out, "Install and verify") {
				t.Fatalf("ordinary setup opened the deterministic prompt: %s", out)
			}
			checkPrompt(t, calls[len(calls)-1], []string{"-c", autoReviewOverride, "--cd", f.root, "--"}, "$wranglr:wranglr-setup\n")
			if name == "explicit interactive" && !strings.Contains(calls[len(calls)-1][5], auth) {
				t.Fatal("interactive setup did not preserve the isolated login pin")
			}
		})
	}
}

func TestManagedUpgradeAcrossCookbookTemplateChange(t *testing.T) {
	for _, edited := range []bool{false, true} {
		name := "intact previous release"
		if edited {
			name = "edited after verification"
		}
		t.Run(name, func(t *testing.T) {
			f, _, settings, record := verifiedOldManagedKit(t, false)
			path := filepath.Join(f.p.personal, "cookbook.md")
			current := contents(t, path)
			// Model a different embedded template recorded by the previous release.
			previous := "# Previous release cookbook\n"
			write(t, path, previous, 0600)
			for i := range record.Files {
				if record.Files[i].Path == "cookbook.md" {
					record.Files[i].SHA256 = digestBytes([]byte(previous))
				}
			}
			fixtureOK(saveJSON(f.p.state, "verified.json", record))
			if edited {
				write(t, path, previous+"Unverified edit.\n", 0600)
				f.checkCalls(t, []string{"setup"}, "1\n", 1, "no verification saved", append(modelFreeCalls[:len(modelFreeCalls):len(modelFreeCalls)], "--cd"), "")
				if contents(t, path) == current {
					t.Fatal("upgrade replaced an edited kit")
				}
				return
			}
			expect(t, 1, errStaleManagedLauncher.Error(), "doctor")
			status, output := invoke("1\n", "setup")
			if status != 0 || !strings.Contains(output, "Verification saved") {
				t.Fatalf("upgrade failed: %s", output)
			}
			if contents(t, path) != current || contents(t, filepath.Join(f.p.personal, composeSettingsFile)) != settings {
				t.Fatal("upgrade did not install the current template and preserve saved settings")
			}
			_, _, err := f.p.verified()
			fixtureOK(err)
		})
	}
}

func TestManagedUpgradeCancelsWhileWaiting(t *testing.T) {
	f, _, _, old := verifiedOldManagedKit(t, false)
	recordPath := filepath.Join(f.p.state, "verified.json")
	before := contents(t, recordPath)
	trace := filepath.Join(f.base, "docker-before-consent")
	write(t, filepath.Join(f.base, "bin", "docker"), "#!/bin/sh\ntouch "+shellArg(trace)+"\nexit 98\n", 0700)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, f.tool, "fixture-cli", "setup")
	var signalErr error
	signaled := false
	out := &upgradeTranscript{onPrompt: func() error {
		signaled = true
		signalErr = cmd.Process.Signal(os.Interrupt)
		return nil
	}}
	cmd.Stdout, cmd.Stderr = out, out
	stdin, err := cmd.StdinPipe()
	fixtureOK(err)
	defer stdin.Close()
	err = cmd.Run()
	var exit *exec.ExitError
	if !signaled || signalErr != nil || ctx.Err() != nil || !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(out.String(), "context canceled") {
		t.Fatalf("interrupt while waiting: %v, signal %v, context %v\n%s", err, signalErr, ctx.Err(), out)
	}
	assertAbsent(t, trace)
	assertAbsent(t, f.codexLog)
	assertManagedBackup(t, f.p.personal, old.Files)
	if contents(t, recordPath) != before {
		t.Fatal("cancellation replaced verification")
	}
}

func TestUpgradeReviewAndRecoveryPresentation(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "owner's review")
	mkdir(t, dir)
	auth := filepath.Join(dir, "isolated login")
	settings := managedTestSettings(auth)
	raw, err := toml.Marshal(settings)
	fixtureOK(err)
	upgrade := managedUpgrade{settings: settings, raw: raw, specDir: filepath.Join(dir, "specs")}
	attempt := setupAttempt{ManagedAuth: auth}
	var files []fileIdentity
	for _, path := range []string{"cookbook.md", composeTemplateFile, composeSettingsFile, composeEntry, "wranglr.toml"} {
		files = append(files, fileIdentity{Path: path, Mode: 0600, SHA256: digestBytes([]byte(path))})
	}
	files[2].SHA256 = digestBytes(raw)
	review := composeSetupReview{Token: "PRIVATE_TOKEN", ID: composePreviewID(files), Revision: strings.Repeat("a", 40), OldFiles: slices.Clone(files), Destination: filepath.Join(dir, "kit"), Backup: filepath.Join(dir, "backup")}
	review.OldFiles[3].SHA256 = digestBytes([]byte("old"))
	prompt, err := upgradePrompt(dir, attempt, upgrade, review, files, files[3])
	fixtureOK(err)
	_, rest, ok := strings.Cut(prompt, "\ncat ")
	if !ok {
		t.Fatal(prompt)
	}
	command, _, _ := strings.Cut(rest, "\n")
	detail, err := exec.Command("/bin/sh", "-c", "cat "+command).Output()
	fixtureOK(err)
	if strings.Contains(prompt+string(detail), review.Token) || !strings.Contains(string(detail), review.ID) {
		t.Fatal("wrong review identity or token disclosure")
	}
	inline, err := upgradePrompt(dir, attempt, upgrade, review, files, files[3])
	fixtureOK(err)
	if !strings.HasSuffix(inline, string(detail)) {
		t.Fatal("incomplete inline review")
	}
	// Bind a coherent alternate preview, including its regenerated metadata
	// and ID. It still cannot support the preserved-settings claim.
	changed := settings
	changed.EngineVersion = "28.0.0"
	drift, err := toml.Marshal(changed)
	fixtureOK(err)
	metadata, err := composeKitMetadata(drift, auth)
	fixtureOK(err)
	alternate := slices.Clone(files)
	for i, file := range alternate {
		if data, ok := metadata[file.Path]; ok {
			alternate[i].SHA256 = digestBytes(data)
		}
	}
	other := review
	other.ID = composePreviewID(alternate)
	if prompt, err := upgradePrompt(dir, attempt, upgrade, other, alternate, files[3]); err == nil || prompt != "" || !strings.Contains(err.Error(), "staged settings differ") {
		t.Fatal("offered a choice for changed settings", prompt, err)
	}
	mkdir(t, filepath.Join(dir, "evidence", "prepare"))
	install := composeSetupInstall{Review: review, Installed: true}
	proof := setupProofFailure{proofSummary{Prepared: true, ReadinessPassed: true, Quiescent: true}, errors.Join(errComposeAuthRefresh, errors.New("FAKE_SECRET\nchild output"))}
	out := upgradeFailure(dir, install, "", postInstallError("proof", proof, false), nil).Error()
	assertTranscriptOrder(t, out, "Upgrade not verified.", loginRecovery, "native start", review.Destination, review.Backup)
	if strings.Contains(out, "FAKE_SECRET") {
		t.Fatal(out)
	}
	out = upgradeFailure(dir, install, "", postInstallError("proof", proof, false), errors.New("unconfirmed cleanup")).Error()
	if !strings.HasPrefix(out, "unconfirmed cleanup") || strings.Contains(out, loginRecovery) || strings.Contains(out, "Proof cleanup confirmed.") {
		t.Fatal(out)
	}
	proof.cause = errors.New("FAKE_SECRET\nprivate record")
	for _, verbose := range []bool{false, true} {
		public := postInstallError("proof", proof, verbose)
		if strings.Contains(public.Error(), "FAKE_SECRET") || strings.Contains(public.Error(), "private record") || public.refresh {
			t.Fatal(public)
		}
		out = upgradeFailure(dir, install, "", public, nil).Error()
		assertTranscriptOrder(t, out, "Upgrade not verified.", "Inspect the kit", "native start", "Proof cleanup confirmed.")
	}
}
