package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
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

type doctorRow struct {
	label, detail   string
	failed, skipped bool
}

func doctorLabels(terminal bool) (string, string) {
	_, disabled := os.LookupEnv("NO_COLOR")
	term := os.Getenv("TERM")
	locale := os.Getenv("LC_ALL")
	if locale == "" {
		locale = os.Getenv("LC_CTYPE")
	}
	if locale == "" {
		locale = os.Getenv("LANG")
	}
	locale = strings.ToLower(strings.ReplaceAll(locale, "-", ""))
	if !terminal || disabled || term == "" || term == "dumb" || !strings.Contains(locale, "utf8") {
		return "PASS", "FAIL"
	}
	return "\x1b[32m✓\x1b[0m", "\x1b[31m✗\x1b[0m"
}

func (c cli) printDoctor(rows []doctorRow) int {
	terminal := false
	if f, ok := c.out.(*os.File); ok {
		_, err := unix.IoctlGetWinsize(int(f.Fd()), unix.TIOCGWINSZ)
		terminal = err == nil
	}
	pass, fail := doctorLabels(terminal)
	status := 0
	for _, row := range rows {
		if row.failed {
			fmt.Fprintln(c.err, row.detail)
			status = 1
			break
		}
	}
	for _, row := range rows {
		mark := pass
		if row.skipped {
			mark = "Not checked"
		} else if row.failed {
			mark = fail
		}
		fmt.Fprintf(c.out, "%s %s: %s\n", mark, row.label, row.detail)
	}
	if status == 0 {
		fmt.Fprintln(c.out, "Ready to start: wranglr")
	}
	return status
}

func toolRow(name, prefix, version, minimum string, err error, verbose bool) doctorRow {
	row := doctorRow{label: name, detail: "available", failed: err != nil}
	observed := ""
	if tail, ok := strings.CutPrefix(version, prefix); ok {
		observed = versionPattern.FindString(tail)
	}
	if err != nil {
		action := "install"
		if observed != "" {
			action = "upgrade"
		}
		row.detail = fmt.Sprintf("Missing or unsupported %s. %s %s %s or newer on PATH.", name, action, strings.ToLower(name), minimum)
	}
	if verbose && observed != "" {
		row.detail += " (" + observed + ")"
	}
	return row
}

const homeProblem = "Cannot verify the selected Codex home. Check HOME and CODEX_HOME and verify the intended installation before retrying."

// Keep the selected home open for discovery and any subsequent handoff.
// The caller closes the anchor even when the version check fails.
func (c *cli) codexRow(root string) doctorRow {
	var err error
	c.pluginHome, err = resolvePluginClient(root)
	if err != nil {
		return doctorRow{label: "Codex", failed: true, detail: homeProblem}
	}
	version, err := c.pluginHome.checkVersion()
	if errors.Is(err, errPluginHomeChanged) || c.pluginHome.checkHome() != nil {
		return doctorRow{label: "Codex", failed: true, detail: homeProblem}
	}
	return toolRow("Codex", "codex-cli ", version, "0.172.0", err, c.verbose)
}

const doctorRepair = "Saved project verification could not be confirmed. Inspect and reverify with `wranglr setup --interactive`."

func (c cli) doctorScratchFailure(err error) int {
	detail := fmt.Sprintf("Host scratch unavailable. Check TMPDIR and private directory permissions, and set XDG_STATE_HOME outside the consumer Git checkout. %q", err.Error())
	rows := []doctorRow{{label: "Host scratch", detail: detail, failed: true}}
	for _, label := range []string{"Git", "Codex", "Git checkout", "Setup and Lead skills", "Verified cookbook", "Recipe prerequisites", "Recipe readiness"} {
		rows = append(rows, doctorRow{label: label, detail: "requires host scratch", skipped: true})
	}
	return c.printDoctor(rows)
}

func (c cli) doctor() int {
	git, gitErr := checkGit()
	root, rootErr := gitRoot("")
	codex := c.codexRow(root)
	if c.pluginHome.anchor != nil {
		defer c.pluginHome.anchor.Close()
	}
	rows := []doctorRow{
		toolRow("Git", "git version ", git, "2.0.0", gitErr, c.verbose),
		codex,
	}
	skip := func(label, reason string) {
		rows = append(rows, doctorRow{label: label, detail: reason, skipped: true})
	}
	add := func(label, detail string, err error) {
		rows = append(rows, doctorRow{label: label, detail: detail, failed: err != nil})
	}
	finishBlocked := func(why string) int {
		skip("Recipe prerequisites", why)
		skip("Recipe readiness", why)
		return c.printDoctor(rows)
	}
	if gitErr != nil {
		rootErr = gitErr
		skip("Git checkout", "requires Git")
	} else {
		detail := "found"
		if rootErr != nil {
			detail = "Checkout unavailable. Run wranglr doctor from the project's Git checkout."
		} else if c.verbose {
			detail = fmt.Sprintf("%q", root)
		}
		add("Git checkout", detail, rootErr)
	}
	const skills = "Setup and Lead skills"
	if !codex.failed && rootErr == nil {
		err := c.pluginHome.requireInstalled(setupSkill, leadSkill)
		detail := "enabled"
		if err != nil {
			detail = err.Error()
		}
		add(skills, detail, err)
	} else {
		skip(skills, "requires Codex and a Git checkout")
	}
	if rootErr != nil {
		skip("Verified cookbook", "requires a Git checkout")
		return finishBlocked("requires a verified cookbook")
	}
	p, err := projectAt(root)
	if err != nil {
		add("Project state", "Cannot initialize project state. Check XDG_CONFIG_HOME and set XDG_STATE_HOME outside the consumer Git checkout.", err)
		skip("Verified cookbook", "requires project state")
		return finishBlocked("requires a verified cookbook")
	}
	record, book, err := p.verified()
	if err != nil {
		detail := doctorRepair
		if errors.Is(err, errVerificationMissing) {
			detail = setupRequired
		} else if errors.Is(p.managedVerificationError(record, err), errStaleManagedLauncher) {
			detail = errStaleManagedLauncher.Error()
		}
		add("Verified cookbook", detail, err)
		if record.hasBoundManagedRunner() {
			skip("Managed launcher", "requires a verified cookbook")
		}
		return finishBlocked("requires a verified cookbook")
	}
	detail := record.Selection
	if record.Runner != "" {
		detail += fmt.Sprintf(" (%q)", record.Runner)
	}
	if c.verbose {
		detail += fmt.Sprintf(" at %q, spec directory %q", book.Dir, book.SpecDir)
	}
	add("Verified cookbook", detail, nil)
	if record.Selection == "personal" && book.Config.Runner == composeRunner {
		if err := book.verifyManagedExecutable(); err != nil {
			detail := doctorRepair
			if errors.Is(err, errStaleManagedLauncher) {
				detail = errStaleManagedLauncher.Error()
			}
			add("Managed launcher", "Doctor could not confirm that the frozen wranglr-compose matches the running executable. "+detail, err)
			return finishBlocked("requires a matching managed launcher")
		}
		detail := "matches"
		if c.verbose {
			for _, file := range book.Files {
				if file.Path == composeEntry || file.Path == composeSettingsFile {
					detail += fmt.Sprintf(", %s SHA-256 %s", file.Path, file.SHA256)
				}
			}
		}
		add("Managed launcher", detail, nil)
	}
	prereqErr := book.prerequisites()
	detail = fmt.Sprintf("%q", record.Prerequisites)
	if len(record.Prerequisites) == 0 {
		detail = "none required"
	}
	if prereqErr != nil {
		detail = "Prerequisite check stopped. Check executable names and PATH for " + detail
		var missing *exec.Error
		if errors.As(prereqErr, &missing) {
			detail = fmt.Sprintf("Executable unavailable. Install %q on PATH.", missing.Name)
		}
	}
	add("Recipe prerequisites", detail, prereqErr)
	if prereqErr != nil {
		skip("Recipe readiness", "requires recipe prerequisites")
		return c.printDoctor(rows)
	}
	err = book.ready(root)
	detail = "passed"
	rechecking := err == nil
	if rechecking {
		if _, err = p.match(record); err != nil {
			detail = "Verified inputs changed or became unavailable. " + doctorRepair
		}
	} else if errors.Is(err, errScratch) {
		detail = fmt.Sprintf("Check host scratch permissions and location. %q", err.Error())
	} else {
		detail = "Recipe readiness failed. Inspect the selected recipe and its required services."
	}
	if c.verbose && err != nil {
		cause := "recipe did not confirm readiness"
		var exit *exec.ExitError
		switch {
		case errors.Is(err, errScratch):
			cause = "host scratch unavailable"
		case errors.As(err, &exit):
			cause = fmt.Sprintf("recipe exited with status %d", exit.ExitCode())
		case rechecking:
			cause = "verified inputs could not be rechecked"
		}
		detail += " Failed stage: readiness. Cause: " + cause + "."
	}
	add("Recipe readiness", detail, err)
	return c.printDoctor(rows)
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
