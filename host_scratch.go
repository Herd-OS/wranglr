package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// Bind the marker to the selected path so changing TMPDIR in a nested
// invocation still selects an ordinary override.
const defaultScratchEnv = "WRANGLR_DEFAULT_TMPDIR"

var (
	errScratch     = errors.New("host scratch")
	errDirectory   = errors.New("expected a real directory, not a symlink or file")
	errOwner       = errors.New("directory is not owned by the effective user")
	errPermissions = errors.New("unsafe permissions: group and other permission bits must be clear")
)

func hostScratch() (string, error) {
	return hostScratchForProject("", true)
}

func hostScratchForProject(root string, create bool) (string, error) {
	dir := os.Getenv("TMPDIR")
	if dir == "" {
		state, err := xdgPath("XDG_STATE_HOME", ".local/state")
		if err != nil {
			return "", fmt.Errorf("%w: select directory: %w", errScratch, err)
		}
		dir = filepath.Join(state, "wranglr", "tmp")
		if root == "" {
			// Some host operations can run outside a Git checkout.
			root, _ = gitRoot("")
		}
		if root != "" {
			parent, err := canonicalPath(filepath.Dir(dir))
			if err != nil {
				return "", fmt.Errorf("%w: resolve parent of default %q: %w", errScratch, dir, err)
			}
			if within(root, filepath.Join(parent, filepath.Base(dir))) {
				return "", fmt.Errorf("%w: select default %q: set XDG_STATE_HOME outside the consumer Git checkout", errScratch, dir)
			}
		}
	} else if dir != os.Getenv(defaultScratchEnv) {
		if !filepath.IsAbs(dir) {
			cwd, err := os.Getwd()
			if err != nil {
				return "", fmt.Errorf("%w: anchor %q: %w", errScratch, dir, err)
			}
			dir = cwd + string(os.PathSeparator) + dir
		}
		// Let the kernel traverse the complete spelling first. Resolve links
		// before helpers can lexically clean a link/.. pair with filepath.Join.
		info, err := os.Stat(dir)
		if err == nil && !info.IsDir() {
			err = syscall.ENOTDIR
		}
		if err == nil {
			var resolved string
			resolved, err = filepath.EvalSymlinks(dir)
			if err == nil {
				return resolved, nil
			}
		}
		return "", fmt.Errorf("%w: inspect override %q: %w", errScratch, dir, err)
	}
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		if !create {
			return dir, nil
		}
		if err = os.MkdirAll(dir, 0700); err != nil {
			return "", fmt.Errorf("%w: create default %q: %w", errScratch, dir, err)
		}
		info, err = os.Lstat(dir)
	}
	if err == nil {
		switch {
		case !info.IsDir():
			err = errDirectory
		case !ownedByUser(info):
			err = errOwner
		case info.Mode().Perm()&0077 != 0:
			err = errPermissions
		}
	}
	if err != nil {
		return "", fmt.Errorf("%w: inspect default %q: %w", errScratch, dir, err)
	}
	return dir, nil
}

// Run once at the host CLI boundary. Child processes inherit the selection,
// and each Wranglr allocation rechecks the original policy.
func exportScratch() (func(), error) {
	return exportScratchForProject("", true)
}

func exportScratchForProject(root string, create bool) (func(), error) {
	old, had := os.LookupEnv("TMPDIR")
	marker, marked := os.LookupEnv(defaultScratchEnv)
	dir, err := hostScratchForProject(root, create)
	if err != nil {
		return nil, err
	}
	restore := func() {
		if had {
			_ = os.Setenv("TMPDIR", old)
		} else {
			_ = os.Unsetenv("TMPDIR")
		}
		if marked {
			_ = os.Setenv(defaultScratchEnv, marker)
		} else {
			_ = os.Unsetenv(defaultScratchEnv)
		}
	}
	if old == "" || old == marker {
		err = os.Setenv(defaultScratchEnv, dir)
	} else {
		err = os.Unsetenv(defaultScratchEnv)
	}
	if err == nil {
		err = os.Setenv("TMPDIR", dir)
	}
	if err != nil {
		restore()
		return nil, err
	}
	return restore, nil
}

func hostTempDir(pattern string) (string, func(), error) {
	dir, err := hostScratch()
	if err != nil {
		return "", nil, err
	}
	path, err := os.MkdirTemp(dir, pattern)
	if err != nil {
		return "", nil, fmt.Errorf("%w: create %s directory in %q: %w", errScratch, pattern, dir, err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", nil, fmt.Errorf("%w: inspect allocated directory: %w", errScratch, err)
	}
	return path, scratchEntryCleanup(path, info), nil
}

func hostTempFile(pattern string) (*os.File, error) {
	dir, err := hostScratch()
	if err != nil {
		return nil, err
	}
	file, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return nil, fmt.Errorf("%w: create %s file in %q: %w", errScratch, pattern, dir, err)
	}
	return file, nil
}

// Retain the parent so a rename cannot redirect removal into its replacement.
// Search-only overrides may prevent opening the parent, so also check identity
// before falling back to the pathname.
func scratchEntryCleanup(path string, info os.FileInfo) func() {
	parent, _ := os.OpenRoot(filepath.Dir(path))
	return func() {
		if parent != nil {
			defer parent.Close()
			name := filepath.Base(path)
			if current, err := parent.Lstat(name); err == nil && os.SameFile(info, current) {
				if info.IsDir() {
					_ = parent.RemoveAll(name)
				} else {
					_ = parent.Remove(name)
				}
			}
		} else if current, err := os.Lstat(path); err == nil && os.SameFile(info, current) {
			if info.IsDir() {
				_ = os.RemoveAll(path)
			} else {
				_ = os.Remove(path)
			}
		}
	}
}
