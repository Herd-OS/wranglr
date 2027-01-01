package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"
)

type managedUpgrade struct {
	destination string
	specDir     string
	directory   composeDirectoryID
	files       []fileIdentity
	raw         []byte
	settings    composeSettings
}

func (p project) managedVerificationError(record verification, err error) error {
	if record.hasBoundManagedRunner() {
		if executable, exeErr := os.Executable(); exeErr == nil {
			if launcher, launchErr := runningComposeLauncher(executable); launchErr == nil && p.detectManagedUpgrade(launcher, record) != nil {
				return errStaleManagedLauncher
			}
		}
	}
	return launchVerificationError(err)
}

func (p project) detectManagedUpgrade(launcher fileIdentity, record verification) *managedUpgrade {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		return nil
	}
	// A matching record can only exclude the fast path. A mismatch still
	// requires proving all saved identities against the installed kit.
	for _, file := range record.Files {
		if file.Path == composeEntry && compareManagedLaunchers(file, launcher) == nil {
			return nil
		}
	}
	destination, err := p.personalDir()
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	kit, err := p.inspectSavedManagedKit(ctx, record, destination, "")
	if err != nil {
		return nil
	}
	attempt := setupAttempt{Personal: destination, ManagedAuth: kit.settings.AuthFile}
	if err := p.checkComposeSetupScope(attempt); err != nil {
		return nil
	}
	return kit
}

func (c cli) upgradeManagedCompose(p project, dir string, attempt setupAttempt, input *bufio.Reader, executable string, running fileIdentity, upgrade managedUpgrade) (err error) {
	fmt.Fprintln(c.out, "Preparing the managed upgrade preview and checking the isolated login pin.")
	stage := "preview"
	cleanupConfirmed := false
	defer func() {
		if err == nil {
			return
		}
		// Sanitize proof failures before looking up any install state. The
		// private helper error chain is never a launcher diagnostic.
		if stage == "proof" || stage == "cleanup" || stage == "verification save" {
			failure := postInstallError(stage, err, c.verbose)
			failure.quiescent = failure.quiescent || cleanupConfirmed
			err = failure
			return
		}
		if errors.Is(err, errComposeLoginMissing) {
			err = fmt.Errorf("The isolated native login file is missing. Run wranglr setup --interactive for the default pin or restore the owner-managed external login at %q.", attempt.ManagedAuth)
			return
		}
		switch stage {
		case "preview", "approval":
			err = fmt.Errorf("Upgrade stopped during %s. Inspect the setup inputs before retrying. %w", stage, err)
		case "installation":
			err = fmt.Errorf("Managed replacement failed. Inspect the destination and reviewed backup before retrying. %w", err)
		}
		if c.verbose {
			err = fmt.Errorf("%w\nFailed upgrade stage: %s", err, stage)
		}
	}()
	if actual, err := canonicalPath(dir); err != nil || actual != dir || strings.ContainsAny(dir, "\r\n") {
		return errors.New("managed upgrade requires a canonical setup attempt path")
	}
	if err := p.checkActiveAttempt(attempt.ID); err != nil {
		return err
	}
	if err := checkComposeMaterialization(dir); err != nil {
		return err
	}
	if err := checkComposeInstallIntent(dir); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	stageCtx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if err := p.checkComposeSetupScope(attempt); err != nil {
		return err
	}
	launcher, binary, err := openComposeLauncher(stageCtx, executable, running)
	if err != nil {
		return err
	}
	review, files, err := c.stageReviewedCompose(stageCtx, p, dir, attempt, upgrade.raw, launcher, binary, false, &upgrade)
	launcher.Close()
	if err != nil {
		return err
	}
	prompt, err := upgradePrompt(dir, attempt, upgrade, review, files, binary)
	if err != nil {
		return err
	}
	if c.verbose {
		prompt += fmt.Sprintf("Preview ID: %s. Spec directory: %q. Prerequisites: %q.\n", review.ID, upgrade.specDir, composeConfig(upgrade.settings).Prerequisites)
	}
	stage = "approval"
	approved, err := c.confirmManagedUpgrade(ctx, input, prompt)
	if err != nil {
		return err
	}
	if !approved {
		fmt.Fprintln(c.out, "\nManaged upgrade stopped. The installed kit and verification were left in place.")
		return nil
	}

	stage = "installation"
	fmt.Fprintln(c.out, "\nChecking Docker pins and installing the approved kit for verification.")
	if _, err := readReviewedCompose(dir, review.ID, review.Revision, review.Token); err != nil {
		return err
	}
	installCtx, cancelInstall := context.WithTimeout(ctx, operationTimeout)
	defer cancelInstall()
	preview, err := openComposePreview(filepath.Join(dir, composeStage))
	if err != nil {
		return err
	}
	err = c.installReviewedCompose(installCtx, p, dir, attempt, preview, review, true)
	preview.Close()
	if err != nil {
		return err
	}
	stage = "proof"
	fmt.Fprintln(c.out, "Running the approved setup proof through cleanup.")
	if _, err := p.runSetupProof(ctx, dir, attempt, "personal", []string{review.ID, review.Revision}, c.setupAuthOwner); err != nil {
		return err
	}
	stage = "cleanup"
	if err := checkPendingCleanup(filepath.Join(dir, "evidence")); err != nil {
		return err
	}
	cleanupConfirmed = true
	if err := ctx.Err(); err != nil {
		return err
	}
	stage = "verification save"
	fmt.Fprintln(c.out, "Proof and cleanup confirmed. Rechecking inputs and saving verification.")
	if _, err := p.saveSetupVerification(dir, attempt, &review); err != nil {
		return err
	}
	fmt.Fprintln(c.out, "Verification saved. Run `wranglr doctor` to check setup or `wranglr` to start.")
	return nil
}

// This is an owner-facing projection, never an input to installation.
func upgradeReviewView(dir, body string) bool {
	path := filepath.Join(dir, "review.txt")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return false
	}
	_, writeErr := file.WriteString(body)
	info, statErr := file.Stat()
	closeErr := file.Close()
	if writeErr != nil || statErr != nil || closeErr != nil || info.Mode() != 0600 || !ownedByUser(info) {
		return false
	}
	current, err := os.Lstat(path)
	if err != nil || !os.SameFile(info, current) {
		return false
	}
	content, err := os.ReadFile(path)
	return err == nil && string(content) == body
}

func upgradePrompt(dir string, attempt setupAttempt, upgrade managedUpgrade, review composeSetupReview, files []fileIdentity, binary fileIdentity) (string, error) {
	if !filepath.IsAbs(dir) || !utf8.ValidString(dir) || strings.IndexFunc(dir, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return "", errors.New("cannot safely display staged paths. Use a printable absolute setup state path")
	}
	if len(files) != 5 || len(files) != len(review.OldFiles) || composePreviewID(files) != review.ID {
		return "", errors.New("cannot present the exact managed preview. Restart setup to review the staged files")
	}
	// The staged metadata may be internally consistent but generated from
	// different settings. Both identities must bind the preserved bytes.
	if checkBoundComposeSettings(upgrade.raw, review.OldFiles) != nil || checkBoundComposeSettings(upgrade.raw, files) != nil {
		return "", errors.New("staged settings differ from the reviewed compose.toml. Inspect the staged kit before approval")
	}
	var summary, full strings.Builder
	full.WriteString(composePreviewText(dir, review, files, binary, false))
	full.WriteString(managedUpgradeScope(attempt, upgrade))
	var changes []string
	for i, file := range files {
		old := review.OldFiles[i]
		if old.Path != file.Path {
			return "", errors.New("cannot compare the staged files with the reviewed kit. Restart setup")
		}
		if old.SHA256 != file.SHA256 || old.Mode != file.Mode {
			changes = append(changes, file.Path)
		}
	}
	fmt.Fprintf(&summary, "Replace the personal Managed Compose cookbook at %q. Preserve the old kit at %q.\nChanged files: %s. Keep compose.toml byte for byte.\n", review.Destination, review.Backup, strings.Join(changes, ", "))
	s := upgrade.settings
	fmt.Fprintf(&summary, "Git revision: %s\nPinned Docker: %s, Engine %q, Compose %q, image %s\nIsolated Codex login: %q. Proof check: %q.\n", review.Revision, composeSocket, s.EngineVersion, s.ComposeVersion, s.Image, attempt.ManagedAuth, s.SetupCheck)
	summary.WriteString("Approval checks the saved pins with local Docker, preserves the old kit, installs this exact preview and runs proof through cleanup. Native permission gates still apply.\n" +
		"Proof starts temporary Docker resources and uses a disposable checkout of the reviewed revision. Native Codex start and resume turns can read project data through read-only checkout and Git mounts.\n" +
		"During model turns Codex and its tools share the job network and can read a private copy of the pinned isolated credential. They can access network-reachable data and transfer data out of the sandbox. The guest gets neither regular host login nor the Docker socket.\n" +
		"Proof runs the named check and collects evidence. Temporary resources and credential copies must be removed before verification.\n")
	if upgradeReviewView(dir, full.String()) {
		path := filepath.Join(dir, "review.txt")
		fmt.Fprintf(&summary, "Full review: %q\nInspect it in another terminal on this host while setup waits:\ncat '%s'\n", path, strings.ReplaceAll(path, "'", "'\\''"))
	} else {
		summary.WriteString(full.String())
	}
	return summary.String(), nil
}

func managedUpgradeScope(attempt setupAttempt, upgrade managedUpgrade) string {
	var out strings.Builder
	settings := upgrade.settings
	specDir := defaultSpecDir
	if settings.SpecDir != nil {
		specDir = *settings.SpecDir
	}
	fmt.Fprintf(&out, "Spec directory: %q (resolved to %q)\nDocker boundary (pinned): %s, Engine %q, Compose %q, Linux amd64 image %s\n", specDir, upgrade.specDir, composeSocket, settings.EngineVersion, settings.ComposeVersion, settings.Image)
	fmt.Fprintf(&out, "Implementation reviews enabled: %t\nSetup proof check: %q\nLiteral checks:\n", settings.Reviews, settings.SetupCheck)
	for _, check := range settings.Checks {
		fmt.Fprintf(&out, "  %q: argv %q, failure exits %v\n", check.Name, check.Argv, check.FailureExits)
	}
	fmt.Fprintf(&out, "Isolated Codex login source: %q (file metadata checked)\n", attempt.ManagedAuth)
	return out.String()
}

func (c cli) confirmManagedUpgrade(ctx context.Context, input *bufio.Reader, preview string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	prompt := preview + "1. Install and verify\n2. Stop\nChoose 1 or 2: "
	n, err := fmt.Fprint(c.out, prompt)
	if err != nil {
		return false, errors.New("could not display managed upgrade for approval. Check the output stream")
	}
	if n != len(prompt) {
		return false, fmt.Errorf("display managed upgrade for approval: %w", io.ErrShortWrite)
	}
	type choice struct {
		line string
		err  error
	}
	answer := make(chan choice, 1)
	go func() {
		line, err := input.ReadSlice('\n')
		answer <- choice{string(line), err}
	}()
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case selected := <-answer:
		if errors.Is(selected.err, io.EOF) {
			return false, nil
		}
		if selected.err != nil {
			return false, errors.New("could not read managed upgrade decision. Check the input stream")
		}
		switch strings.ToLower(strings.TrimSpace(selected.line)) {
		case "1", "install and verify", "yes":
			return ctx.Err() == nil, ctx.Err()
		case "2", "stop":
			return false, nil
		default:
			return false, errors.New("upgrade requires an explicit Install and verify or Stop choice")
		}
	}
}

const upgradeNotVerified = "Upgrade not verified. The kit was installed and no new verification was saved."
const loginRecovery = "Run wranglr setup --interactive to repair and verify the sandbox setup. Sign in if prompted."

// Retain the helper's error chain and output. The launcher only displays
// milestones established by this proof, never a child's diagnostics.
type setupProofFailure struct {
	proof proofSummary
	cause error
}

func (e setupProofFailure) Error() string { return e.cause.Error() }
func (e setupProofFailure) Unwrap() error { return e.cause }
func (e setupProofFailure) stage() string {
	switch {
	case !e.proof.ReadinessPassed:
		return "prerequisites or readiness"
	case !e.proof.Prepared:
		return "prepare"
	case e.proof.SessionID == "":
		return "native start"
	case e.proof.ResumedID == "" || e.proof.ResumedID != e.proof.SessionID:
		return "native resume"
	case !e.proof.Collected:
		return "collection"
	default:
		return "cleanup"
	}
}

func reconcileSetup(dir, reason string) error {
	paths := "the destination and backup"
	if readableSetupDirectory(dir) {
		paths = fmt.Sprintf("the destination, backup and retained attempt at %q", dir)
	}
	return fmt.Errorf("%s. Reconcile %s using the cookbook agreement. Confirm execution has stopped and temporary resources and credential copies are gone before retrying.", reason, paths)
}

// A completed installation means an absent intent is unexpected. Keep
// this fact separate from the ability to read the retained install record.
type postInstallFailure struct {
	error
	refresh, quiescent bool
}

func postInstallError(stage string, failure error, verbose bool) postInstallFailure {
	var proof setupProofFailure
	var refresh bool
	cause := "approved inputs or proof handoff could not be confirmed"
	switch {
	case errors.As(failure, &proof):
		stage = proof.stage()
		refresh = proof.proof.Quiescent && errors.Is(proof, errComposeAuthRefresh)
		cause = "proof did not complete"
		if refresh {
			cause = "isolated login refresh failed"
		}
		failure = fmt.Errorf("setup proof failed during %s.", stage)
	case stage == "proof":
		if errors.Is(failure, errReviewedSpecDrift) {
			failure = errReviewedSpecDrift
		} else {
			failure = errors.New("setup proof failed while checking installed inputs or recording the handoff.")
		}
	case stage == "cleanup":
		cause = "cleanup check failed or setup was interrupted"
		failure = errors.New("Setup stopped during cleanup checks.")
	case stage == "verification save":
		failure = fmt.Errorf("Final verification or save failed: %w", failure)
	}
	if verbose {
		failure = fmt.Errorf("%w\nFailed upgrade stage: %s. Cause: %s.", failure, stage, cause)
	}
	return postInstallFailure{error: failure, refresh: refresh, quiescent: proof.proof.Quiescent}
}

func upgradeFailure(dir string, install composeSetupInstall, reason string, failure, cleanup error) error {
	var post postInstallFailure
	status := upgradeNotVerified
	action := "Inspect the kit and reverify with wranglr setup --interactive."
	if errors.As(failure, &post) && post.quiescent && cleanup == nil {
		failure = fmt.Errorf("%w Proof cleanup confirmed.", failure)
	}
	if post.refresh {
		action = loginRecovery + " The sandbox uses an isolated Codex login separate from regular Codex login. If the saved binding cannot be confirmed, setup opens inspection without offering sign-in."
	}
	if !install.Installed {
		status = "Managed replacement is uncertain. No new verification was saved."
	} else if reason == "" && cleanup == nil {
		status += " " + action
	}
	result := install.Review.failure(fmt.Errorf("%s\n%w", status, failure))
	if reason != "" {
		result = errors.Join(reconcileSetup(dir, reason), result)
	}
	return errors.Join(cleanup, result)
}
