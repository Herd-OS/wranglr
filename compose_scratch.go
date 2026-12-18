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
// suffix and a system error (or a fixed validation reason). Never reproduce
// arbitrary recipe diagnostics in a private job report.
type clientScratchFailure struct {
	Operation string        `json:"operation"`
	Entry     string        `json:"entry"`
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
		if pathErr.Path != os.Getenv("TMPDIR") {
			report.Entry, _ = filepath.Rel(os.Getenv("TMPDIR"), pathErr.Path)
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

func readClientScratchFailure(out *limitedOutput, dir string) error {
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
		return fmt.Errorf("%w: prepare managed Compose readiness client: %w", errScratch, &os.PathError{Op: report.Operation, Path: filepath.Join(dir, report.Entry), Err: report.Errno})
	default:
		return nil
	}
	if report.Errno != 0 || report.Entry != "" {
		return nil
	}
	return fmt.Errorf("%w: inspect managed Compose readiness directory %q: %w", errScratch, dir, cause)
}
