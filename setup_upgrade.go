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
)

type managedUpgrade struct {
	destination string
	specDir     string
	directory   composeDirectoryID
	files       []fileIdentity
	raw         []byte
	settings    composeSettings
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
	book, err := p.match(record)
	if err != nil {
		return nil
	}
	destination, err := p.personalDir()
	if err != nil || destination != book.Dir {
		return nil
	}
	root, err := openComposePreview(destination)
	if err != nil {
		return nil
	}
	defer root.Close()
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	directory, files, err := inspectVerifiedCompose(ctx, root, book, "")
	if err != nil {
		return nil
	}
	raw, err := readBoundComposeSettings(root, book.Files)
	if err != nil {
		return nil
	}
	settings, err := parseComposeSettings(raw)
	if err != nil {
		return nil
	}
	attempt := setupAttempt{Personal: destination, ManagedAuth: settings.AuthFile}
	if err := p.checkComposeSetupScope(attempt); err != nil {
		return nil
	}
	return &managedUpgrade{destination: destination, specDir: book.SpecDir, directory: directory, files: files, raw: raw, settings: settings}
}

func (c cli) upgradeManagedCompose(p project, dir string, attempt setupAttempt, input *bufio.Reader, executable string, running fileIdentity, upgrade managedUpgrade) (err error) {
	defer func() {
		if err != nil && !errors.Is(err, errScratch) {
			err = fmt.Errorf("managed upgrade did not save verification: %w\nInspect the blocker before retrying. Use `wranglr setup --interactive` for explicit repair, pin changes or login recovery, or review a custom cookbook.", err)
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
	prompt := composePreviewText(dir, review, files, binary, false) + managedUpgradeScope(attempt, upgrade)
	approved, err := c.confirmManagedUpgrade(ctx, input, prompt)
	if err != nil {
		return err
	}
	if !approved {
		fmt.Fprintln(c.out, "Managed upgrade stopped. The installed kit and verification were left in place.")
		return nil
	}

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
	if _, err := p.runSetupProof(ctx, dir, attempt, "personal", []string{review.ID, review.Revision}, c.setupAuthOwner); err != nil {
		return err
	}
	if err := checkPendingCleanup(filepath.Join(dir, "evidence")); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := p.saveSetupVerification(dir, attempt, &review); err != nil {
		return err
	}
	fmt.Fprintln(c.out, "Verification saved. Run `wranglr doctor` to check setup or `wranglr` to start.")
	return nil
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
	fmt.Fprintln(&out, "Approval checks the saved pins with local Docker, preserves the old kit, and installs the exact preview. Proof creates a scoped checkout from the reviewed commit and temporary Docker resources, runs a native Codex start and resume with read-only project access, runs the named check, collects evidence, and confirms cleanup. During model turns, the sandbox shares its job network and uses a private copy of the isolated login. The guest has no host login or Docker socket.")
	return out.String()
}

func (c cli) confirmManagedUpgrade(ctx context.Context, input *bufio.Reader, preview string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	prompt := preview + "1. Install and verify\n2. Stop\nChoose 1 or 2: "
	n, err := fmt.Fprint(c.out, prompt)
	if err != nil {
		return false, fmt.Errorf("display managed upgrade for approval: %w", err)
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
			return false, fmt.Errorf("read managed upgrade decision: %w", selected.err)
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
