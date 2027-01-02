package main

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

const composeTransferLimit = 2 << 30

const composeBoundaryErrorFile = "boundary-error.json"

var errComposeBoundary = errors.New("managed guest did not verify the requested operation")
var errComposeReadOnlyMount = errors.New("Docker read-only mount probe could not verify checkout and Git reads, EROFS writes, private state isolation and writable scratch")
var errComposeModelTools = errors.New("job image is missing verified Codex model tools; install the pinned Linux amd64 Codex 0.174.0 codex-code-mode-host and codex-exec-server executables alongside codex in /usr/local/bin, then pin the rebuilt image")

type composeBoundaryFailure struct {
	ReadOnlyMount, RoleConflict, AuthRefresh, ModelTools bool
	Offline                                              composeOfflineFailure
	ReviewReportSave                                     bool `json:",omitempty"`
}

func readComposeBoundaryFailure(dir string) (composeBoundaryFailure, error) {
	var marker composeBoundaryFailure
	err := readJSON(dir, composeBoundaryErrorFile, &marker)
	return marker, err
}

// Offline guest diagnostics carry only a fixed phase code. Early failures can
// use the process exit status when there is no response archive to transfer.
type composeOfflineFailure int

const (
	composeGuestSupervisor composeOfflineFailure = 40 + iota
	composeGuestWorkspace
	composeGuestRequestInput
	composeGuestPreparedState
	composeGuestTransfer
	composeGuestPrepare
	composeGuestCheckInputs
	composeGuestCheckStage
	composeGuestCheckAuth
	composeGuestCheckProcess
	composeGuestCheckPostflight
	composeGuestCheckResult
)

func (f composeOfflineFailure) reason() string {
	switch f {
	case composeGuestSupervisor:
		return "expected a root supervisor at PID 1"
	case composeGuestWorkspace:
		return "could not open private operation storage"
	case composeGuestRequestInput:
		return "could not read or validate the request envelope"
	case composeGuestPreparedState:
		return "prepared state is missing, unreadable or does not match the request"
	case composeGuestTransfer:
		return "could not return the bounded evidence archive"
	case composeGuestPrepare:
		return "could not prepare the approved checkout and pinned native launch configuration"
	case composeGuestCheckInputs:
		return "sealed check inputs or source checkout could not be verified"
	case composeGuestCheckStage:
		return "independent check checkout could not be staged or verified"
	case composeGuestCheckAuth:
		return "auth absence could not be verified in the check container"
	case composeGuestCheckProcess:
		return "literal check execution or process supervision failed"
	case composeGuestCheckPostflight:
		return "could not verify the checkout and Git state after the check"
	case composeGuestCheckResult:
		return "check did not pass or its evidence could not be recorded"
	default:
		return ""
	}
}

func (f composeOfflineFailure) Error() string { return "managed guest: " + f.reason() }

func composeOfflineOperation(action string) bool {
	return action == "prepare" || action == "proof-validate" || action == "check" || action == composeReadOnlyProbe ||
		action == composeReviewPrepare || action == composeReviewClear || action == composeReviewProbe
}

type composeGuestRequest struct {
	Terminal     string                `json:",omitempty"`
	TerminalPlan []implementationCheck `json:",omitempty"`
	Version      int
	Proof        recipeRequest
	Job          jobRequest
	Owner        string
	Check        implementationCheck
	Position     int
	BudgetMS     int64
	Review       *composePreparedReview `json:",omitempty"`
}

type composeTransferFile struct {
	Root string
	Path string
}

func writeComposeArchive(ctx context.Context, w io.Writer, files map[string]composeTransferFile, metrics composeTaskEvidence) error {
	tw := tar.NewWriter(w)
	var total int64
	for _, name := range slices.Sorted(maps.Keys(files)) {
		file := files[name]
		root, err := os.OpenRoot(file.Root)
		if err != nil {
			return err
		}
		err = packComposeFile(ctx, tw, name, root, file.Path, &total)
		if err = errors.Join(err, root.Close()); err != nil {
			return err
		}
	}
	// Both 512 MiB streams and the small receipt fit with room to spare.
	// Send metrics last, from memory, without opening another guest file.
	if metrics.complete() && total+int64(len(metrics)) <= composeTransferLimit {
		if err := tw.WriteHeader(&tar.Header{Name: composeTaskFile, Mode: 0600, Size: int64(len(metrics)), Typeflag: tar.TypeReg, Format: tar.FormatUSTAR}); err != nil {
			return err
		}
		if _, err := io.WriteString(tw, string(metrics)); err != nil {
			return err
		}
	}
	return tw.Close()
}

func packComposeFile(ctx context.Context, tw *tar.Writer, name string, root *os.Root, path string, total *int64) error {
	file, size, err := openImplementationFile(root, path)
	if err != nil {
		return err
	}
	defer file.Close()
	*total += size
	if *total > composeTransferLimit {
		return errors.New("managed Compose transfer exceeds the aggregate limit")
	}
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: size, Typeflag: tar.TypeReg, Format: tar.FormatUSTAR}); err != nil {
		return err
	}
	n, err := io.Copy(tw, io.LimitReader(contextReader{ctx, file}, size+1))
	if err != nil || n != size {
		return fmt.Errorf("managed Compose source %s changed during transfer: %w", name, errors.Join(err, io.ErrUnexpectedEOF))
	}
	return ctx.Err()
}

func readComposeArchive(ctx context.Context, r io.Reader, dir string, allowed map[string]int64, metrics *composeTaskEvidence) error {
	tr := tar.NewReader(r)
	var total int64
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return ctx.Err()
		}
		if err != nil {
			return err
		}
		limit, ok := allowed[h.Name]
		isMetric := metrics != nil && h.Name == composeTaskFile
		if isMetric {
			limit, ok = composeTaskEvidenceLimit, true
		}
		total += h.Size
		if !ok || filepath.Base(h.Name) != h.Name || h.Typeflag != tar.TypeReg || h.Size < 0 || h.Size > limit || total > composeTransferLimit {
			return errors.New("managed Compose returned an unapproved transfer entry")
		}
		if isMetric {
			data := make([]byte, h.Size)
			if _, err := io.ReadFull(contextReader{ctx, tr}, data); err != nil {
				return err
			}
			*metrics = composeTaskEvidence(data)
			metrics = nil // Reject duplicates through the normal allowlist.
			continue
		}
		f, err := os.OpenFile(filepath.Join(dir, h.Name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		_, cp := io.CopyN(f, contextReader{ctx, tr}, h.Size)
		if err := errors.Join(cp, f.Close()); err != nil {
			return err
		}
	}
}

type composeLimitedWriter struct {
	w      io.Writer
	left   int64
	failed bool
}

func (l *composeLimitedWriter) Write(data []byte) (int, error) {
	if l.left < int64(len(data)) {
		l.failed = true
		return 0, errors.New("managed Compose transfer exceeds its wire limit")
	}
	n, err := l.w.Write(data)
	l.failed = l.failed || err != nil || n != len(data)
	l.left -= int64(n)
	return n, err
}

func composeLocalFile(path string) composeTransferFile {
	return composeTransferFile{filepath.Dir(path), filepath.Base(path)}
}

func (e *composeEngine) exchange(ctx context.Context, action string, req composeGuestRequest, files map[string]composeTransferFile, output string, allowed map[string]int64) error {
	return e.exchangeArchive(ctx, action, req, files, output, allowed, nil, nil)
}

const composeOutputArchive = "output.tar"

var errTerminalArchiveWrite = errors.New("terminal review archive write was incomplete")

func completeComposeArchive(archive *os.File, size int64) (bool, error) {
	var footer, empty [1024]byte // Two terminating tar blocks.
	if size < int64(len(footer)) {
		return false, nil
	}
	_, err := archive.ReadAt(footer[:], size-int64(len(footer)))
	return err == nil && bytes.Equal(footer[:], empty[:]), err
}

func (e *composeEngine) exchangeArchive(ctx context.Context, action string, req composeGuestRequest, files map[string]composeTransferFile, output string, allowed map[string]int64, attachedArchive func(string) context.Context, receivedArchive func(*os.File, map[string]int64) error) error {
	scratch, err := os.MkdirTemp(e.dir, "transfer-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	req.Owner = e.owner.Name
	if err := saveJSON(scratch, "request.json", req); err != nil {
		return err
	}
	if files == nil {
		files = map[string]composeTransferFile{}
	}
	files["request.json"] = composeLocalFile(filepath.Join(scratch, "request.json"))
	input, err := os.OpenFile(filepath.Join(scratch, "input.tar"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer input.Close()
	if err := writeComposeArchive(ctx, input, files, ""); err != nil {
		return err
	}
	if _, err := input.Seek(0, io.SeekStart); err != nil {
		return err
	}
	archiveDir := scratch
	if receivedArchive != nil {
		// The terminal caller owns the archive through extraction and durable
		// binding. Transfer scratch cleanup must leave that copy intact.
		archiveDir = output
	}
	out, err := os.OpenFile(filepath.Join(archiveDir, composeOutputArchive), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer out.Close()
	var attached func() (context.Context, error)
	if attachedArchive != nil {
		attached = func() (context.Context, error) {
			finalize := attachedArchive(out.Name())
			return finalize, errors.Join(out.Sync(), syncDirectory(archiveDir), finalize.Err())
		}
	}
	writer := &composeLimitedWriter{w: out, left: composeTransferLimit + (1 << 20)}
	if err := e.runWithAttach(ctx, action, input, writer, attached); err != nil {
		if attachedArchive != nil && writer.failed {
			return errors.Join(errTerminalArchiveWrite, err)
		}
		return err
	}
	if composeOfflineOperation(action) || action == composeReviewTurn {
		phase := "offline"
		if action == composeReviewTurn {
			phase = "review"
		}
		info, err := out.Stat()
		if err != nil {
			return err
		}
		if complete, _ := completeComposeArchive(out, info.Size()); !complete {
			return fmt.Errorf("managed guest returned no complete %s evidence archive", phase)
		}
	}
	if _, err := out.Seek(0, io.SeekStart); err != nil {
		return err
	}
	inventory := map[string]int64{composeBoundaryErrorFile: smallFileLimit}
	maps.Copy(inventory, allowed)
	if receivedArchive != nil {
		return receivedArchive(out, inventory)
	}
	received := filepath.Join(scratch, "received")
	if err := os.Mkdir(received, 0700); err != nil {
		return err
	}
	var metrics *composeTaskEvidence
	if action == "check" || action == "proof-validate" {
		metrics = new(composeTaskEvidence)
	}
	if err := readComposeArchive(ctx, out, received, inventory, metrics); err != nil {
		return err
	}
	entries, err := os.ReadDir(received)
	if err != nil {
		return err
	}
	var boundaryFailure error
	for _, entry := range entries {
		name := entry.Name()
		if name == composeBoundaryErrorFile {
			boundaryFailure = errComposeBoundary
			marker, err := readComposeBoundaryFailure(received)
			if err != nil {
				return err
			}
			if marker.ReadOnlyMount {
				boundaryFailure = errors.Join(boundaryFailure, errComposeReadOnlyMount)
			}
			if marker.AuthRefresh {
				boundaryFailure = errors.Join(boundaryFailure, errComposeAuthRefresh)
			}
			if marker.RoleConflict {
				boundaryFailure = errors.Join(boundaryFailure, errComposeRoleConflict)
			}
			if marker.ModelTools && (action == "prepare" || composeModelTurn(action)) {
				boundaryFailure = errors.Join(boundaryFailure, errComposeModelTools)
			}
			if composeOfflineOperation(action) && marker.Offline.reason() != "" {
				boundaryFailure = errors.Join(boundaryFailure, marker.Offline)
			}
			continue
		}
		if err := publishComposeOutput(ctx, filepath.Join(received, name), filepath.Join(output, name)); err != nil {
			return err
		}
	}
	if action == "prepare" && boundaryFailure == nil {
		if _, err := os.Stat(filepath.Join(received, "prepared.json")); err != nil {
			return errors.New("managed prepare did not return its required prepared evidence")
		}
	}
	if metrics != nil {
		metrics.retain(e.dir, req.Job.Attempt, req.Position)
	}
	return boundaryFailure
}
