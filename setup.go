package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type setupAttempt struct {
	ID, Root       string
	LauncherSHA256 string      `json:",omitempty"`
	LauncherMode   os.FileMode `json:",omitempty"`
	Personal       string      `json:",omitempty"`
	ManagedAuth    string      `json:",omitempty"`
}

type setupHandoff struct {
	Attempt  setupAttempt
	Verified verification
}

func (c cli) setup(interactive bool) (setupErr error) {
	if _, err := checkGit(); err != nil {
		return err
	}
	input := bufio.NewReader(c.in)
	root, err := gitRoot("")
	if err != nil {
		fmt.Fprint(c.err, "Enter the path to the project's Git checkout: ")
		answer, readErr := input.ReadString('\n')
		target := strings.TrimSuffix(strings.TrimSuffix(answer, "\n"), "\r")
		if target == "" {
			return fmt.Errorf("setup needs a target Git checkout; run wranglr setup from that checkout: %w", errors.Join(err, readErr))
		}
		root, err = gitRoot(target)
		if err != nil {
			return fmt.Errorf("setup needs a target Git checkout: %w", err)
		}
	}
	p, err := projectAt(root)
	if err != nil {
		return err
	}
	restore, err := exportScratchForProject(root, true)
	if err != nil {
		return err
	}
	defer restore()
	if err := os.MkdirAll(p.state, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(p.state, "setup.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("could not lock setup state for %q (is setup already running?): %w", root, err)
	}
	// Acquiring the project lock ends the old launcher's lease. Clear its ID
	// before checking retained proofs so a late helper cannot start work.
	if err := lock.Truncate(0); err != nil {
		return err
	}
	if err := p.checkPreviousSetup(); err != nil {
		return err
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	executable, err = canonicalComposeExecutable(executable)
	if err != nil {
		return err
	}
	launcher, err := runningComposeLauncher(executable)
	if err != nil {
		return err
	}
	var previous verification
	previousErr := readJSON(p.state, "verified.json", &previous)
	var upgrade *managedUpgrade
	if !interactive && previousErr == nil && previous.hasBoundManagedRunner() {
		upgrade = p.detectManagedUpgrade(launcher, previous)
	}
	var auth string
	if upgrade != nil {
		auth = upgrade.settings.AuthFile
	} else {
		c.pluginHome, err = resolvePluginClient(root)
		if err != nil {
			return err
		}
		defer c.pluginHome.anchor.Close()
		if _, err := c.pluginHome.checkVersion(); err != nil {
			return err
		}
		if err := c.pluginHome.requireInstalled(setupSkill); err != nil {
			return err
		}
		auth, err = c.setupManagedAuth(p, input, previous, previousErr)
		if err != nil {
			return err
		}
		if input.Buffered() != 0 {
			c.in = input
		}
	}
	dir, err := os.MkdirTemp(p.state, "setup-")
	if err != nil {
		return err
	}
	proofLock, err := os.OpenFile(filepath.Join(dir, "proof.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		os.RemoveAll(dir)
		return err
	}
	defer proofLock.Close()
	evidence := filepath.Join(dir, "evidence")
	keepEvidence := false
	defer func() {
		if setupErr != nil {
			if install, err := readComposeSetupInstall(dir); err == nil {
				setupErr = install.Review.failure(setupErr)
				if install.reconciliationReason(evidence) != "" {
					keepEvidence = true
					setupErr = fmt.Errorf("%w\nRetained setup attempt: %q", setupErr, dir)
				}
				if upgrade != nil {
					if cleanupErr := checkPendingCleanup(evidence); cleanupErr != nil {
						keepEvidence = true
						setupErr = errors.Join(setupErr, cleanupErr)
					} else {
						setupErr = fmt.Errorf("%w\nNo pending proof cleanup is recorded.", setupErr)
					}
				}
			}
		}
		if keepEvidence || syscall.Flock(int(proofLock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
			return
		}
		if _, err := os.Lstat(evidence); setupErr != nil && !errors.Is(err, os.ErrNotExist) {
			setupErr = fmt.Errorf("%w\nPrivate evidence: %q", setupErr, evidence)
			return
		}
		os.RemoveAll(dir)
	}()
	attempt := setupAttempt{ID: filepath.Base(dir), Root: root, LauncherSHA256: launcher.SHA256, LauncherMode: launcher.Mode, ManagedAuth: auth}
	personal, personalErr := p.personalDir()
	if personalErr == nil {
		attempt.Personal = personal
	}
	if upgrade != nil && attempt.Personal != upgrade.destination {
		return errors.New("personal destination changed before the managed upgrade; inspect it and use `wranglr setup --interactive` for repair")
	}
	if err := saveJSON(dir, "attempt.json", attempt); err != nil {
		return err
	}
	if _, err := lock.WriteString(attempt.ID); err != nil {
		return err
	}
	if upgrade != nil {
		if err := syscall.Flock(int(proofLock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			return fmt.Errorf("could not lock the managed upgrade attempt: %w", err)
		}
		return c.upgradeManagedCompose(p, dir, attempt, input, executable, launcher, *upgrade)
	}
	prompt := fmt.Sprintf("$%s\nWranglr setup for Git root %q. Repository cookbook: %q. Private setup attempt: %q. Wranglr executable: %q.",
		setupSkill, root, filepath.Join(root, ".wranglr"), dir, executable)
	if personalErr != nil {
		prompt += fmt.Sprintf("\nPersonal cookbook unavailable: %v. Ask the owner to fix their configuration or explicitly select the repository cookbook.", personalErr)
	} else {
		prompt += fmt.Sprintf("\nPersonal cookbook: %q.", attempt.Personal)
	}
	if auth != "" {
		prompt += fmt.Sprintf("\nManaged proof credential path: %q. Selecting Docker at startup or Personal Managed Compose for an upgrade authorizes inspection and private staging. For a staged kit, ask once whether to Install and verify or Stop.", auth)
	} else {
		prompt += "\nThis attempt has no managed login binding for a new Compose preview."
	}
	if previousErr == nil && previous.Root == root && previous.Proof.complete() {
		prompt += fmt.Sprintf("\nPreviously verified selection (may now be stale): %q.", previous.Selection)
	}
	sessionErr := c.interactive(root, "--cd", root, "--", prompt)
	if err := syscall.Flock(int(proofLock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		keepEvidence = true
		return fmt.Errorf("setup closed while its proof was active; verification not saved. Wait for the proof to finish cleanup before running setup again. Private evidence: %q", evidence)
	}
	if err := checkPendingCleanup(evidence); err != nil {
		keepEvidence = true
		return err
	}
	if sessionErr != nil {
		return fmt.Errorf("setup ended without saving verification: %w", sessionErr)
	}
	handoff, err := p.saveSetupVerification(dir, attempt, nil)
	if err != nil {
		return err
	}
	fmt.Fprintf(c.out, "Verified %s cookbook at %s.\n", handoff.Selection, handoff.Cookbook)
	if handoff.Runner == composeRunner {
		fmt.Fprintln(c.out, "Verification saved. Run wranglr doctor from the project checkout.")
	}
	return nil
}

func (p project) saveSetupVerification(dir string, attempt setupAttempt, review *composeSetupReview) (verification, error) {
	var handoff setupHandoff
	if err := readJSON(dir, "handoff.json", &handoff); err != nil {
		return verification{}, fmt.Errorf("setup cancelled or incomplete; no verification saved: %w", err)
	}
	record := handoff.Verified
	if handoff.Attempt != attempt || attempt.ID != record.Proof.ID {
		return verification{}, errors.New("setup handoff does not match this project and attempt")
	}
	if err := verifyEvidence(dir, p.root, record.Proof); err != nil {
		return verification{}, fmt.Errorf("setup handoff proof evidence: %w", err)
	}
	book, err := p.match(record)
	if err != nil {
		return verification{}, fmt.Errorf("setup handoff could not be verified against final files: %w", err)
	}
	if review != nil {
		if record.Selection != "personal" || record.Proof.Revision != review.Revision {
			return verification{}, errors.New("setup handoff differs from the approved managed upgrade")
		}
		if err := review.checkInstalled(book, attempt); err != nil {
			return verification{}, err
		}
		if err := review.checkRevision(p.root); err != nil {
			return verification{}, err
		}
	}
	if err := saveJSON(p.state, "verified.json", record); err != nil {
		return verification{}, err
	}
	return record, nil
}

func (p project) checkPreviousSetup() error {
	entries, err := os.ReadDir(p.state)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), "setup-") {
			if err := checkRetainedAttempt(filepath.Join(p.state, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkRetainedAttempt(dir string) error {
	evidence := filepath.Join(dir, "evidence")
	lock, err := os.Open(filepath.Join(dir, "proof.lock"))
	if err == nil {
		defer lock.Close()
		if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			if errors.Is(err, syscall.EWOULDBLOCK) {
				return fmt.Errorf("a previous setup proof is still active. Wait for it to finish cleanup before running setup again. Private evidence: %q", evidence)
			}
			return fmt.Errorf("could not check the previous setup proof: %w. Private evidence: %q", err, evidence)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("could not check the previous setup proof: %w. Private evidence: %q", err, evidence)
	}
	if err := checkPendingCleanup(evidence); err != nil {
		return err
	}
	install, err := readComposeSetupInstall(dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("could not check retained managed setup state at %q: %w", dir, err)
		}
		return nil
	}
	if reason := install.reconciliationReason(evidence); reason != "" {
		return install.Review.failure(fmt.Errorf("%s. Inspect and explicitly reconcile the paths and retained attempt at %q before retrying", reason, dir))
	}
	return nil
}

func (install composeSetupInstall) reconciliationReason(evidence string) string {
	if !install.Installed {
		return "previous managed install was interrupted"
	}
	// The prepare invocation follows the cleanup intent. Its absence also
	// covers a launcher interruption between readiness and the proof intent.
	if requireAbsent(evidence, "prepare") == nil {
		return "previous setup stopped after installing the managed kit and before prepare"
	}
	return ""
}

func checkPendingCleanup(evidence string) error {
	marker := filepath.Join(evidence, "cleanup-pending")
	if _, err := os.Lstat(marker); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("could not check proof cleanup: %w. Private evidence: %q", err, evidence)
	}
	return fmt.Errorf("proof cleanup is unconfirmed. Private evidence: %q\nUse the proof ID in %q to check its resources in the selected execution environment. Confirm that proof execution has stopped and its temporary resources, including any proof credentials, are gone. Only then remove that marker and retry setup. Keep the other evidence files.", evidence, marker)
}

func (c cli) prove(dir, selection string, pins []string) (err error) {
	root, err := gitRoot("")
	if err != nil {
		return err
	}
	p, err := projectAt(root)
	if err != nil {
		return err
	}
	dir = filepath.Clean(dir)
	id := filepath.Base(dir)
	if len(pins) != 0 {
		actual, err := canonicalPath(dir)
		if err != nil || actual != dir {
			return errors.New("staged proof requires the canonical setup attempt path")
		}
	}
	if filepath.Dir(dir) != p.state || !strings.HasPrefix(id, "setup-") {
		return errors.New("setup-proof requires the active Wranglr setup attempt for this project")
	}
	if err := p.checkActiveAttempt(id); err != nil {
		return err
	}
	lock, err := os.Open(filepath.Join(dir, "proof.lock"))
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("a proof is already running for this setup attempt: %w", err)
	}
	if err := p.checkActiveAttempt(id); err != nil {
		return err
	}
	var attempt setupAttempt
	if err := readJSON(dir, "attempt.json", &attempt); err != nil {
		return fmt.Errorf("read setup attempt: %w", err)
	}
	if attempt.ID != id || attempt.Root != root {
		return errors.New("setup attempt does not belong to this project")
	}
	record, err := p.runSetupProof(context.Background(), dir, attempt, selection, pins, c.setupAuthOwner)
	if err != nil {
		if install, readErr := readComposeSetupInstall(dir); readErr == nil {
			return install.Review.failure(err)
		}
		return err
	}
	if record.Runner == composeRunner {
		fmt.Fprintln(c.out, "Setup proof and cleanup confirmed. Type /exit now to save verification, then run wranglr doctor to check setup or wranglr to start.")
	} else {
		fmt.Fprintln(c.out, "Setup proof and cleanup confirmed. Exit the setup session to save verification.")
	}
	return nil
}

func (p project) runSetupProof(ctx context.Context, dir string, attempt setupAttempt, selection string, pins []string, authOwner composeAuthOwner) (verification, error) {
	id, root := attempt.ID, attempt.Root
	review, err := stagedComposeProof(dir, selection, pins)
	if err != nil {
		return verification{}, err
	}
	revision := ""
	book, err := p.loadCookbook(selection)
	if err != nil {
		return verification{}, err
	}
	if book.Config.Runner == composeRunner {
		if err := book.verifyManagedExecutable(); err != nil {
			return verification{}, err
		}
		if err := book.checkManagedAuth(attempt.ManagedAuth, root, authOwner); err != nil {
			return verification{}, err
		}
		if review == nil {
			if requireAbsent(dir, composeStage) != nil || requireAbsent(dir, composeReviewRecord) != nil {
				return verification{}, errors.New("staged managed proof requires a completed exact preview install")
			}
		} else {
			if err := review.checkInstalled(book, attempt); err != nil {
				return verification{}, err
			}
			if err := review.checkRevision(root); err != nil {
				return verification{}, err
			}
			revision = review.Revision
		}
	} else if review != nil {
		return verification{}, errors.New("installed managed proof scope differs from the approved review")
	}
	evidence := filepath.Join(dir, "evidence")
	if err := os.Mkdir(evidence, 0700); err != nil {
		return verification{}, fmt.Errorf("create proof evidence directory (start a new setup session to retry a proof): %w", err)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if p.checkActiveAttempt(id) != nil {
					cancel()
					return
				}
			}
		}
	}()
	proof, err := book.prove(ctx, root, id, evidence, revision)
	if err != nil {
		return verification{}, fmt.Errorf("setup proof failed; inspect private evidence at %q: %w", evidence, err)
	}
	record := verification{
		Version: 1, Root: root, Selection: selection, Cookbook: book.Dir, SpecDir: book.SpecDir,
		Boundary: book.Config.Boundary, Runner: book.Config.Runner,
		Files: book.Files, Prerequisites: book.Config.Prerequisites, Proof: proof,
	}
	if _, err := p.match(record); err != nil {
		return verification{}, fmt.Errorf("cookbook changed during proof: %w", err)
	}
	if err := saveJSON(dir, "handoff.json", setupHandoff{Attempt: attempt, Verified: record}); err != nil {
		return verification{}, err
	}

	return record, nil
}

func (p project) checkActiveAttempt(id string) error {
	lock, err := os.Open(filepath.Join(p.state, "setup.lock"))
	if err != nil {
		return err
	}
	defer lock.Close()
	err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		return errors.New("the setup launcher for this attempt is no longer active")
	}
	if !errors.Is(err, syscall.EWOULDBLOCK) {
		return err
	}
	var active = make([]byte, len(id)+1)
	n, err := lock.Read(active)
	if err != nil || string(active[:n]) != id {
		return errors.New("setup-proof does not match the active setup attempt")
	}
	return nil
}
