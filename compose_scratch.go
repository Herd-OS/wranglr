package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
)

// A failed managed readiness process may report only a bounded allocation
// suffix or ancestor depth and a system error (or a fixed reason). Never reproduce
// arbitrary recipe diagnostics in a private job report.
type clientScratchFailure struct {
	Operation string        `json:"operation"`
	Entry     string        `json:"entry"`
	Ancestor  uint16        `json:"ancestor,omitempty"`
	Errno     syscall.Errno `json:"errno"`
}

var clientEntry = regexp.MustCompile(`^wranglr-compose-client-[0-9]{1,10}(/docker-client)?$`)

func (c cli) clientScratchError(err error) error {
	var report clientScratchFailure
	var pathErr *os.PathError
	switch {
	case errors.Is(err, errDirectory):
		report.Operation = "directory"
	case errors.Is(err, errOwner):
		report.Operation = "owner"
	case errors.Is(err, errPermissions):
		report.Operation = "permissions"
	case errors.As(err, &pathErr) && errors.As(err, &report.Errno):
		report.Operation = pathErr.Op
		dir := os.Getenv("TMPDIR")
		if pathErr.Path != dir {
			report.Entry, _ = filepath.Rel(dir, pathErr.Path)
			if report.Operation == "mkdir" && dir == os.Getenv(defaultScratchEnv) {
				for depth, path := uint16(1), filepath.Dir(dir); path != dir; depth, dir, path = depth+1, path, filepath.Dir(path) {
					if path == pathErr.Path {
						report.Entry, report.Ancestor = "", depth
						break
					}
				}
			}
			if report.Ancestor == 0 && !clientEntry.MatchString(report.Entry) {
				return err
			}
		}
	case errors.Is(err, syscall.ENOTDIR):
		report.Operation = "stat"
		report.Errno = syscall.ENOTDIR
	default:
		return err
	}
	_ = json.NewEncoder(c.out).Encode(report)
	return err
}

func readClientScratchFailure(out *limitedOutput, dir string, isDefault bool) error {
	var report clientScratchFailure
	if out.truncated || out.buffer.Len() > 256 || decodeJobJSONWithKeys(out.buffer.Bytes(), &report, true) != nil {
		return nil
	}
	var cause error
	switch report.Operation {
	case "directory":
		cause = errDirectory
	case "owner":
		cause = errOwner
	case "permissions":
		cause = errPermissions
	case "mkdir", "stat", "lstat", "open", "readdirent":
		if report.Errno == 0 || report.Errno > 133 || report.Entry != "" && !clientEntry.MatchString(report.Entry) {
			return nil
		}
		if report.Ancestor != 0 && (!isDefault || report.Operation != "mkdir" || report.Entry != "") {
			return nil
		}
		path := filepath.Join(dir, report.Entry)
		for range report.Ancestor {
			parent := filepath.Dir(path)
			if parent == path {
				return nil
			}
			path = parent
		}
		return fmt.Errorf("%w: prepare managed Compose readiness client: %w", errScratch, &os.PathError{Op: report.Operation, Path: path, Err: report.Errno})
	default:
		return nil
	}
	if report.Errno != 0 || report.Entry != "" || report.Ancestor != 0 {
		return nil
	}
	return fmt.Errorf("%w: inspect managed Compose readiness directory %q: %w", errScratch, dir, cause)
}
