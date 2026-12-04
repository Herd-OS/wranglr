package main

import (
	"archive/tar"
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
var errComposeReadOnlyProfile = errors.New("the selected Docker host and image did not provide the pinned Codex read-only sandbox; verify the owner-approved namespace profile before paid turns")

type composeBoundaryFailure struct{ ReadOnlyProfile, AuthRefresh, AuthCleanup bool }

type composeGuestRequest struct {
	Version  int
	Proof    recipeRequest
	Job      jobRequest
	Owner    string
	Check    implementationCheck
	Position int
	BudgetMS int64
}

type composeTransferFile struct {
	Root string
	Path string
}

func writeComposeArchive(ctx context.Context, w io.Writer, files map[string]composeTransferFile) error {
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

func readComposeArchive(ctx context.Context, r io.Reader, dir string, allowed map[string]int64) error {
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
		total += h.Size
		if !ok || filepath.Base(h.Name) != h.Name || h.Typeflag != tar.TypeReg || h.Size < 0 || h.Size > limit || total > composeTransferLimit {
			return errors.New("managed Compose returned an unapproved transfer entry")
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

func (e *composeEngine) exchange(ctx context.Context, action string, auth bool, req composeGuestRequest, files map[string]composeTransferFile, output string, allowed map[string]int64) error {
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
	if err := writeComposeArchive(ctx, input, files); err != nil {
		return err
	}
	if _, err := input.Seek(0, io.SeekStart); err != nil {
		return err
	}
	out, err := os.OpenFile(filepath.Join(scratch, "output.tar"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer out.Close()
	if err := e.run(ctx, action, auth, input, &composeLimitedWriter{w: out, left: composeTransferLimit + (1 << 20)}); err != nil {
		return err
	}
	if _, err := out.Seek(0, io.SeekStart); err != nil {
		return err
	}
	received := filepath.Join(scratch, "received")
	if err := os.Mkdir(received, 0700); err != nil {
		return err
	}
	inventory := map[string]int64{composeBoundaryErrorFile: smallFileLimit}
	maps.Copy(inventory, allowed)
	if err := readComposeArchive(ctx, out, received, inventory); err != nil {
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
			var marker composeBoundaryFailure
			if err := readJSON(received, name, &marker); err != nil {
				return err
			}
			if marker.ReadOnlyProfile {
				boundaryFailure = errors.Join(boundaryFailure, errComposeReadOnlyProfile)
			}
			if marker.AuthRefresh {
				boundaryFailure = errors.Join(boundaryFailure, errComposeAuthRefresh)
			}
			if marker.AuthCleanup {
				boundaryFailure = errors.Join(boundaryFailure, errComposeAuthCleanup)
			}
			continue
		}
		if err := publishComposeOutput(ctx, filepath.Join(received, name), filepath.Join(output, name)); err != nil {
			return err
		}
	}
	return boundaryFailure
}
