package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

type verification struct {
	Version                                      int
	Root, Selection, Cookbook, SpecDir, Boundary string
	Runner                                       string `json:"Runner,omitempty"`
	Files                                        []fileIdentity
	Prerequisites                                []string
	Proof                                        proofSummary
}

var errVerificationMissing = errors.New("project has no saved verification")

func (p project) verified() (verification, cookbook, error) {
	var record verification
	if err := readJSON(p.state, "verified.json", &record); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if _, statErr := os.Lstat(filepath.Join(p.state, "verified.json")); errors.Is(statErr, os.ErrNotExist) {
				return record, cookbook{}, errVerificationMissing
			}
		}
		return record, cookbook{}, fmt.Errorf("read verified selection: %w", err)
	}
	book, err := p.match(record)
	return record, book, err
}

func (p project) match(record verification) (cookbook, error) {
	return p.matchCookbook(record, "")
}

func (p project) matchCookbook(record verification, pinnedSpecDir string) (cookbook, error) {
	if record.Version != 1 || record.Root != p.root || !record.Proof.complete() {
		return cookbook{}, errors.New("the verification record is incomplete or belongs to another project")
	}
	book, err := p.loadCookbookWithSpecDir(record.Selection, pinnedSpecDir)
	if err != nil {
		return cookbook{}, fmt.Errorf("inspect selected cookbook: %w", err)
	}
	if record.Cookbook != book.Dir || record.SpecDir != book.SpecDir || record.Boundary != book.Config.Boundary || record.Runner != book.Config.Runner ||
		!slices.Equal(record.Files, book.Files) || !slices.Equal(record.Prerequisites, book.Config.Prerequisites) {
		return cookbook{}, errors.New("the selected cookbook, spec directory or its verified inputs changed")
	}
	return book, nil
}

func (c cli) doctor() int {
	git, gitErr := checkGit()
	c.checkLine("Git (2.0.0+)", git, gitErr)

	root, rootErr := gitRoot("")
	if gitErr != nil {
		rootErr = gitErr
	}
	var codex string
	client, codexErr := resolvePluginClient(root)
	if codexErr == nil {
		defer client.anchor.Close()
		codex, codexErr = client.checkVersion()
	}
	c.checkLine("Codex (0.172.0+)", codex, codexErr)
	c.checkLine("Git project", root, rootErr)
	if rootErr != nil {
		fmt.Fprintln(c.err, "Run wranglr doctor from the project's Git checkout.")
	}
	var skillsErr error
	if codexErr == nil && rootErr == nil {
		skillsErr = client.requireInstalled(setupSkill, leadSkill)
		c.checkLine("Installed Codex skills", "$"+setupSkill+", $"+leadSkill, skillsErr)
	}
	if rootErr != nil {
		return 1
	}
	p, err := projectAt(root)
	var book cookbook
	var record verification
	if err == nil {
		record, book, err = p.verified()
	}
	if errors.Is(err, errVerificationMissing) {
		fmt.Fprintln(c.out, "Cookbook: not set up")
		fmt.Fprintln(c.err, setupRequired)
		return 1
	}
	c.checkLine("Verified cookbook", fmt.Sprintf("%s at %s (%s)", record.Selection, book.Dir, record.Boundary), err)
	if err != nil {
		fmt.Fprintln(c.err, p.managedVerificationError(record, err))
		return 1
	}
	if record.Selection == "personal" && book.Config.Runner == composeRunner {
		if err := book.verifyManagedExecutable(); err != nil {
			fmt.Fprintln(c.err, "Doctor could not confirm that the frozen wranglr-compose matches the running executable.")
			fmt.Fprintln(c.err, err)
			return 1
		}
	}
	prereqErr := book.prerequisites()
	c.checkLine("Recipe prerequisites", fmt.Sprint(record.Prerequisites), prereqErr)
	var readyErr error
	if prereqErr == nil {
		readyErr = book.ready(root)
		if readyErr == nil {
			_, readyErr = p.match(record)
		}
		c.checkLine("Recipe readiness", "passed", readyErr)
	}
	if errors.Join(prereqErr, readyErr) != nil && !errors.Is(readyErr, errScratch) {
		fmt.Fprintln(c.err, setupRequired)
	}
	if errors.Join(codexErr, skillsErr, prereqErr, readyErr) != nil {
		return 1
	}
	return 0
}

func (c cli) checkLine(label, value string, err error) {
	if err != nil {
		fmt.Fprintf(c.err, "%s: %v\n", label, err)
		return
	}
	fmt.Fprintf(c.out, "%s: %s\n", label, value)
}

func (c cli) lead(sessionID string) error {
	root, record, err := c.leadProject(sessionID == "")
	// Selection can succeed even when a later project readiness check fails.
	if c.pluginHome.anchor != nil {
		defer c.pluginHome.anchor.Close()
	}
	if err != nil {
		return err
	}
	prompt := fmt.Sprintf("$%s\nWranglr project root: %q\nVerified %s cookbook: %q\nSpec directory: %q\nUse this selection as project context. Setup verification grants no feature-work or publication approval.",
		leadSkill, root, record.Selection, record.Cookbook, record.SpecDir)
	if sessionID == "" {
		return c.interactive(root, "--cd", root, "--", prompt)
	}
	prompt += "\nThis is an independent fork. Ignore inherited requests to continue or manage the original conversation's work, jobs, approvals, or implementation sessions. Confirm the side task and its repository with the owner before acting. Forking creates no job, branch, or PR. Produce a fork summary only on request. A summary grants no authorization."
	return c.interactive(root, "fork", "--cd", root, "--", sessionID, prompt)
}

func (c *cli) leadProject(bare bool) (string, verification, error) {
	if _, err := checkGit(); err != nil {
		return "", verification{}, err
	}
	root, err := gitRoot("")
	if err != nil {
		return "", verification{}, err
	}
	p, err := projectAt(root)
	if err != nil {
		return "", verification{}, err
	}
	record, book, err := p.verified()
	if err != nil {
		return "", verification{}, p.managedVerificationError(record, err)
	}
	if record.Selection == "personal" && book.Config.Runner == composeRunner {
		if err := book.verifyManagedExecutable(); err != nil {
			return "", verification{}, err
		}
	}
	if err := book.prerequisites(); err != nil {
		return "", verification{}, err
	}
	c.pluginHome, err = resolvePluginClient(root)
	if err != nil {
		return "", verification{}, err
	}
	if bare {
		err = c.ensurePlugin(&c.pluginHome, true)
	} else if _, err = c.pluginHome.checkVersion(); err == nil {
		err = c.pluginHome.requireInstalled(leadSkill)
	}
	if err != nil {
		return "", verification{}, err
	}
	if err := book.ready(root); err != nil {
		return "", verification{}, err
	}
	if _, err := p.match(record); err != nil {
		return "", verification{}, launchVerificationError(err)
	}
	return root, record, nil
}

func launchVerificationError(err error) error {
	if errors.Is(err, errVerificationMissing) {
		return fmt.Errorf("%s %w", setupRequired, err)
	}
	return fmt.Errorf("Saved project verification could not be confirmed. Inspect the verified selection and use `wranglr setup --interactive` for explicit repair: %w", err)
}
