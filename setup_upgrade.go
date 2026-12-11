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
	directory   composeDirectoryID
	files       []fileIdentity
	raw         []byte
	settings    composeSettings
}

func (p project) detectManagedUpgrade(launcher fileIdentity) *managedUpgrade {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		return nil
	}
	record, book, err := p.verified()
	if err != nil || !record.hasBoundManagedRunner() || !errors.Is(book.matchManagedLauncher(launcher), errStaleManagedLauncher) {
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
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	directory, files, err := p.inspectComposeDestination(ctx, attempt)
	info, statErr := root.Stat(".")
	if err != nil || statErr != nil || directory != composeDirID(info) || !matchComposeFiles(files, book.Files) {
		return nil
	}
	return &managedUpgrade{destination, directory, files, raw, settings}
}

func (c cli) upgradeManagedCompose(p project, dir string, attempt setupAttempt, input *bufio.Reader, executable string, running fileIdentity, upgrade managedUpgrade) (err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("managed upgrade did not save verification: %w\nInspect the blocker before retrying. Use `wranglr setup --interactive` for explicit repair, pin changes or login recovery, or review a custom cookbook.", err)
		}
	}()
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
	review, files, err := stageReviewedCompose(stageCtx, p, dir, attempt, upgrade.raw, launcher, binary, false, &upgrade)
	launcher.Close()
	if err != nil {
		return err
	}
	c.showComposePreview(dir, review, files, binary, false)
	c.showManagedUpgradeScope(attempt, upgrade.settings)

	approved, err := c.confirmManagedUpgrade(ctx, input)
	if err != nil {
		return err
	}
	if !approved {
		fmt.Fprintln(c.out, "Managed upgrade stopped. The installed kit and verification were left in place.")
		return nil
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
	if _, err := p.runSetupProof(ctx, dir, attempt, "personal", []string{review.ID, review.Revision}); err != nil {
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

func (c cli) showManagedUpgradeScope(attempt setupAttempt, settings composeSettings) {
	specDir := defaultSpecDir
	if settings.SpecDir != nil {
		specDir = *settings.SpecDir
	}
	fmt.Fprintf(c.out, "Spec directory: %q\nDocker boundary (pinned): %s, Engine %q, Compose %q, Linux amd64 image %s\n", specDir, composeSocket, settings.EngineVersion, settings.ComposeVersion, settings.Image)
	fmt.Fprintf(c.out, "Implementation reviews enabled: %t\nSetup proof check: %q\nLiteral checks:\n", settings.Reviews, settings.SetupCheck)
	for _, check := range settings.Checks {
		fmt.Fprintf(c.out, "  %q: argv %q, failure exits %v\n", check.Name, check.Argv, check.FailureExits)
	}
	fmt.Fprintf(c.out, "Isolated Codex login source: %q (file metadata checked)\n", attempt.ManagedAuth)
	fmt.Fprintln(c.out, "Approval checks the saved pins with local Docker, preserves the old kit, and installs the exact preview. Proof creates a scoped checkout from the reviewed commit and temporary Docker resources, runs a native Codex start and resume with read-only project access, runs the named check, collects evidence, and confirms cleanup. During model turns, the sandbox shares its job network and uses a private copy of the isolated login. The guest has no host login or Docker socket.")
}

func (c cli) confirmManagedUpgrade(ctx context.Context, input *bufio.Reader) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	fmt.Fprint(c.out, "1. Install and verify\n2. Stop\nChoose 1 or 2: ")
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
