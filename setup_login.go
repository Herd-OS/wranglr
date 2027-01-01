package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

const managedLoginHome = "wranglr-isolated-codex"
const fileLoginOverride = `cli_auth_credentials_store="file"`

func (c cli) setupManagedAuth(p project, input *bufio.Reader, previous verification, previousErr error) (string, error) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		return "", nil
	}

	var pinned string
	if previousErr == nil {
		if previous.Runner != composeRunner {
			return "", nil
		}
		book, err := p.match(previous)
		if err != nil {
			fmt.Fprintln(c.out, "Saved cookbook binding unconfirmed. Inspect and repair in the setup conversation. Startup sign-in skipped.")
			return "", nil
		}
		settings, err := book.boundComposeSettings()
		if err != nil {
			fmt.Fprintln(c.out, "Login binding unconfirmed. Inspect the settings in the setup conversation.")
			return "", nil
		}
		pinned = settings.AuthFile
	} else if _, err := os.Lstat(filepath.Join(p.state, "verified.json")); !errors.Is(previousErr, os.ErrNotExist) || !errors.Is(err, os.ErrNotExist) {
		return "", nil
	}

	personal, err := p.personalDir()
	if err != nil {
		return pinned, nil
	}
	repository := filepath.Join(p.root, ".wranglr")
	if pinned == "" {
		// Unverified or unrecognized files leave the selection to the TUI.
		for _, directory := range []string{personal, repository} {
			if _, err := os.Lstat(directory); !errors.Is(err, os.ErrNotExist) {
				return "", nil
			}
		}
		selected, err := c.chooseManagedLogin(input,
			"Docker sandbox setup: If a sandbox login isn't already available, Codex will\n"+
				"ask you to sign in again. Use your usual ChatGPT account. This separate login\n"+
				"is for sandbox jobs; your regular Codex login stays unchanged.\n\n"+
				"How should Wranglr run your coding jobs?\n"+
				"1. Set up a Docker sandbox (recommended)\n"+
				"2. Use my own sandbox\n"+
				"Choose [1]: ", true)
		if err != nil || !selected {
			return "", err
		}
	}

	data, err := xdgPath("XDG_DATA_HOME", ".local/share")
	if err != nil {
		if pinned != "" {
			return pinned, nil
		}
		return "", err
	}
	home := filepath.Join(data, managedLoginHome)
	auth := filepath.Join(home, composeNativeAuthName)
	if pinned != "" && pinned != auth {
		fmt.Fprintf(c.out, "Using the owner-managed isolated login pin %q.\n", pinned)
		return pinned, nil
	}
	if strings.ContainsAny(auth, "\r\n") {
		return "", errors.New("use a managed login path without line breaks")
	}
	state, err := managedComposeStateDirs(p)
	if err != nil {
		return "", err
	}
	for _, dir := range append(state, p.root, personal) {
		if within(dir, home) || within(home, dir) {
			return "", errors.New("the managed login home must be outside the project, cookbook and Wranglr state")
		}
	}
	if err := checkHostCodexScope(home, p.root); err != nil {
		return "", err
	}
	fmt.Fprintf(c.out, "Checking the isolated sandbox login at %q.\n", auth)
	if err := c.prepareManagedLogin(home, input, pinned == ""); err != nil {
		return "", fmt.Errorf("Isolated login unavailable. Inspect %q and run wranglr setup --interactive. Managed Codex sign-in failed: %w", home, err)
	}
	return auth, nil
}

func (c cli) chooseManagedLogin(input *bufio.Reader, question string, defaultManaged bool) (bool, error) {
	fmt.Fprint(c.err, question)
	answer, err := input.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("read setup choice: %w", err)
	}
	switch strings.TrimSpace(answer) {
	case "":
		return defaultManaged && err == nil, nil
	case "2":
		return false, nil
	case "1":
		return true, nil
	default:
		return false, errors.New("choose 1 or 2")
	}
}

// Resolve the host paths without cleaning away symlink/.. traversals.
func checkHostCodexScope(path, projectRoot string) error {
	pathInfo, _ := os.Stat(path)
	var homes []string
	userHome, err := os.UserHomeDir()
	if err != nil {
		if account, err := user.Current(); err == nil {
			userHome = account.HomeDir
		}
	}
	if userHome != "" {
		homes = append(homes, userHome+"/.codex")
	}
	if inherited := os.Getenv("CODEX_HOME"); inherited != "" {
		homes = append(homes, inherited)
		if !filepath.IsAbs(inherited) && projectRoot != "" {
			homes = append(homes, projectRoot+"/"+inherited)
		}
	}
	for _, home := range homes {
		if !filepath.IsAbs(home) {
			cwd, err := os.Getwd()
			if err != nil {
				return err
			}
			home = cwd + "/" + home
		}
		resolved, err := filepath.EvalSymlinks(home)
		if errors.Is(err, os.ErrNotExist) && filepath.Clean(home) == home {
			// Allow a missing normal home, but refuse an unresolved symlink.
			resolved, err = canonicalPath(home)
		}
		if err != nil {
			return errors.New("cannot establish the location of the host Codex home")
		}
		for _, candidate := range []string{filepath.Clean(home), resolved} {
			if within(candidate, path) || within(path, candidate) {
				return errors.New("the managed login must be isolated from the host Codex home")
			}
		}
		if pathInfo != nil && pathInfo.IsDir() {
			if hostInfo, err := os.Stat(resolved); err == nil && os.SameFile(pathInfo, hostInfo) {
				return errors.New("the managed login must be isolated from the host Codex home")
			}
		}
	}
	return nil
}

// Walk from the root so mkdir never follows an unvalidated ancestor, even
// when another user can create an entry under a sticky directory such as /tmp.
func createManagedLoginHome(home string) error {
	current := string(filepath.Separator)
	root, err := os.Stat(current)
	if err != nil {
		return err
	}
	// The filesystem root's owner can already replace the whole path. Use
	// its observed UID, which can differ from zero in a user namespace.
	rootUID := root.Sys().(*syscall.Stat_t).Uid
	for part := range strings.SplitSeq(strings.TrimPrefix(home, current), string(filepath.Separator)) {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			if err := os.Mkdir(current, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				return err
			}
			info, err = os.Lstat(current)
		}
		if err != nil {
			return err
		}
		if !info.IsDir() || !trustedLoginDirectory(info, rootUID) {
			return fmt.Errorf("unsafe managed login directory %q: use directories without aliases or untrusted write access", current)
		}
	}
	return nil
}

func trustedLoginDirectory(info os.FileInfo, rootUID uint32) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && (stat.Uid == rootUID || stat.Uid == 0 || stat.Uid == uint32(os.Geteuid())) &&
		(info.Mode().Perm()&0022 == 0 || info.Mode()&os.ModeSticky != 0)
}

func (c cli) prepareManagedLogin(home string, input *bufio.Reader, confirmed bool) error {
	if err := createManagedLoginHome(home); err != nil {
		return err
	}
	directory, err := os.Open(home)
	if err != nil {
		return err
	}
	defer directory.Close()
	held, err := directory.Stat()
	if err != nil {
		return err
	}
	if !held.IsDir() || held.Mode().Perm() != 0700 || !ownedByUser(held) {
		return errors.New("the managed login home must be a user-owned 0700 directory")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// Lock the directory itself so a replaced lock file cannot split the lease.
	loggedIn, err := probeManagedLogin(ctx, home, directory, held, c.setupAuthOwner)
	err = errors.Join(err, ctx.Err())
	stop()
	if err != nil {
		return err
	}
	if loggedIn {
		fmt.Fprintln(c.out, "Reusing the isolated Codex login.")
		return nil
	}
	if !confirmed {
		selected, err := c.chooseManagedLogin(input,
			"Managed login is missing. Sign-in prepares the isolated sandbox login, separate from regular Codex. Setup then resumes in the conversation for review and proof approval.\n[1] Sign in at the pinned path, [2] Continue to setup (default): ", false)
		if err != nil || !selected {
			return err
		}
	}
	if input.Buffered() != 0 {
		c.in = input
	}

	ctx, stop = signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Fprintln(c.err, "Sign in with your usual ChatGPT account to let Codex run inside the sandbox. "+
		"This login is separate from your regular Codex login. When you finish, setup will continue here.")
	cmd := managedLoginCommand(ctx, home)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = c.in, c.out, c.err
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("Codex login ended: %w", errors.Join(err, ctx.Err()))
	}
	present, err := inspectManagedLogin(home, held, c.setupAuthOwner)
	if err != nil {
		return err
	}
	if !present {
		return errors.New("Codex login did not produce the managed credential file")
	}
	loggedIn, err = managedLoginStatus(ctx, home)
	if err != nil {
		return err
	}
	if !loggedIn {
		return errors.New("Codex did not recognize the new managed ChatGPT login")
	}
	return ctx.Err()
}

func probeManagedLogin(ctx context.Context, home string, directory *os.File, held os.FileInfo, authOwner composeAuthOwner) (bool, error) {
	if err := lockManagedLogin(ctx, directory); err != nil {
		return false, err
	}
	present, err := inspectManagedLogin(home, held, authOwner)
	if err != nil || !present {
		return false, err
	}
	return managedLoginStatus(ctx, home)
}

func lockManagedLogin(ctx context.Context, dir *os.File) error {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for ctx.Err() == nil {
		err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return err
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	return ctx.Err()
}

func ownedByUser(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid())
}

func inspectManagedLogin(home string, held os.FileInfo, authOwner composeAuthOwner) (bool, error) {
	info, err := os.Lstat(home)
	if err != nil || !os.SameFile(info, held) || info.Mode().Perm() != 0700 || !ownedByUser(info) {
		return false, errors.New("the managed login home changed during sign-in")
	}
	auth := filepath.Join(home, composeNativeAuthName)
	present := false
	err = filepath.WalkDir(home, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == home {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		// The dedicated home is used with native defaults and the inline store override.
		// A local Codex config can redirect logging, state and authentication.
		if path == filepath.Join(home, "config.toml") || path == filepath.Join(home, ".codex") {
			return errors.New("the managed login home must use native defaults without local Codex configuration")
		}
		// Codex creates these helper symlinks at startup. Inspect only the leaf
		// metadata, since an earlier launcher's target may no longer exist.
		if info.Mode()&os.ModeSymlink != 0 && ownedByUser(info) &&
			info.Sys().(*syscall.Stat_t).Nlink == 1 && isManagedLoginHelperAlias(home, path) {
			return nil
		}
		if !ownedByUser(info) || info.Mode().Perm()&0022 != 0 ||
			!info.IsDir() && (!info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1) {
			return fmt.Errorf("unsafe existing file in managed login home: %q", path)
		}
		if path == auth {
			if !validComposeAuthFileWithOwner(path, info, authOwner) {
				return errors.New("the managed login file must be a private, regular 0600 credential file")
			}
			present = true
		}
		return nil
	})
	return present, err
}

func isManagedLoginHelperAlias(home, path string) bool {
	rel, err := filepath.Rel(home, path)
	if err != nil {
		return false
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) != 4 || parts[0] != "tmp" || parts[1] != "arg0-linux" {
		return false
	}
	switch parts[3] {
	case "apply_patch", "applypatch", "codex-linux-sandbox":
	default:
		return false
	}
	suffix, ok := strings.CutPrefix(parts[2], "codex-arg0")
	if !ok || suffix == "" {
		return false
	}
	for _, ch := range suffix {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9') {
			return false
		}
	}
	return true
}

func managedLoginCommand(ctx context.Context, home string, args ...string) *exec.Cmd {
	cmd := boundedCommand(ctx, home, "codex", append([]string{"login", "-c", fileLoginOverride}, args...)...)
	cmd.Env = []string{"CODEX_HOME=" + home}
	// Keep the terminal and browser session usable without inheriting keys,
	// tokens, or Codex authentication and configuration overrides.
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "HOME", "PATH", "USER", "LOGNAME", "LANG", "TERM", "COLORTERM", "TMPDIR", defaultScratchEnv,
			"DISPLAY", "WAYLAND_DISPLAY", "DBUS_SESSION_BUS_ADDRESS", "XAUTHORITY",
			"XDG_RUNTIME_DIR", "XDG_CURRENT_DESKTOP", "XDG_SESSION_TYPE", "DESKTOP_SESSION", "BROWSER":
			cmd.Env = append(cmd.Env, entry)
		default:
			if strings.HasPrefix(key, "LC_") {
				cmd.Env = append(cmd.Env, entry)
			}
		}
	}
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	return cmd
}

func managedLoginStatus(ctx context.Context, home string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, nativeTimeout)
	defer cancel()
	cmd := managedLoginCommand(ctx, home, "status")
	var stdout, stderr limitedOutput
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	unexpected := errors.New("Codex returned an unexpected managed login status; inspect the isolated login configuration")
	if stdout.truncated || stderr.truncated || stdout.buffer.Len()+stderr.buffer.Len() > limitedOutputBytes {
		return false, unexpected
	}
	// Codex can continue after these startup warnings. Other diagnostics
	// may indicate a configuration or authentication error.
	var status string
	// Separate the streams so partial lines cannot combine into a status.
	for line := range strings.SplitSeq(stdout.buffer.String()+"\n"+stderr.buffer.String(), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "",
			strings.HasPrefix(line, "WARNING: proceeding, even though we could not create PATH aliases: "),
			strings.HasPrefix(line, "WARNING: failed to clean up stale arg0 temp dirs: "):
		case status == "" && (line == "Logged in using ChatGPT" || line == "Not logged in"):
			status = line
		default:
			return false, unexpected
		}
	}
	if status == "Logged in using ChatGPT" && err == nil {
		return true, nil
	}
	var exit *exec.ExitError
	if status == "Not logged in" && errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return false, unexpected
}
