package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

const implementationByteLimit = 512 << 20

// Hold validation to a bounded stream even when the recipe exceeds its own
// output limits. Inspect fixed regular paths without following symlinks.
func openImplementationFile(root *os.Root, name string) (*os.File, int64, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() || info.Size() > implementationByteLimit {
		return nil, 0, fmt.Errorf("%s is not a regular evidence file within the transfer limit", name)
	}
	file, err := openCheckedEvidenceFile(root, name, info)
	if err != nil {
		return nil, 0, err
	}
	return file, info.Size(), nil
}

// Open a path already checked by the caller and verify the opened descriptor
// before reading or syncing it. A replacement FIFO must not block the open.
func openCheckedEvidenceFile(root *os.Root, name string, info os.FileInfo) (*os.File, error) {
	parent, leaf := filepath.Split(name)
	if leaf == "" || leaf == "." || leaf == ".." {
		return nil, fmt.Errorf("invalid evidence filename %q", name)
	}
	if parent == "" {
		parent = "."
	}
	dir, err := root.OpenFile(parent, os.O_RDONLY|unix.O_DIRECTORY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	// os.Root follows in-root symlinks. Resolve the parent with it, then
	// request a no-follow open of the leaf relative to the held directory.
	fd, err := unix.Openat(int(dir.Fd()), leaf, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, &os.PathError{Op: "openat", Path: name, Err: err}
	}
	file := os.NewFile(uintptr(fd), name)
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) || info.Size() != opened.Size() {
		file.Close()
		return nil, fmt.Errorf("evidence file %s changed during opening", name)
	}
	return file, nil
}

func implementationFile(ctx context.Context, root *os.Root, name string) (implementationStream, error) {
	return readImplementationStream(ctx, root, name, false)
}

func readImplementationStream(ctx context.Context, root *os.Root, name string, private bool) (implementationStream, error) {
	file, size, err := openImplementationFile(root, name)
	if err != nil {
		return implementationStream{}, err
	}
	defer file.Close()
	if private {
		info, err := file.Stat()
		if err != nil {
			return implementationStream{}, err
		}
		if info.Mode().Perm()&0077 != 0 {
			return implementationStream{}, fmt.Errorf("%s must be private (no group or other permissions)", name)
		}
		if info.Mode().Perm()&0400 == 0 {
			return implementationStream{}, fmt.Errorf("%s must be readable by its owner", name)
		}
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(contextReader{ctx, file}, size+1))
	if err != nil || n != size {
		return implementationStream{}, fmt.Errorf("incomplete evidence file %s: %w", name, errors.Join(err, io.ErrUnexpectedEOF))
	}
	return implementationStream{&n, fmt.Sprintf("%x", hash.Sum(nil))}, nil
}

type contextReader struct {
	ctx context.Context
	io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func checkBundleHeader(root *os.Root, name, format, prerequisite, candidate, ref string) error {
	file, err := root.Open(name)
	if err != nil {
		return err
	}
	defer file.Close()
	lines := bufio.NewScanner(io.LimitReader(file, 64<<10))
	lines.Buffer(make([]byte, 4096), 64<<10)
	if !lines.Scan() || (lines.Text() != "# v2 git bundle" && lines.Text() != "# v3 git bundle") {
		return errors.New("unsupported candidate bundle header")
	}
	v3 := lines.Text() == "# v3 git bundle"
	if v3 {
		if !lines.Scan() || lines.Text() != "@object-format="+format {
			return errors.New("candidate bundle must use only the approved object-format capability")
		}
	} else if format != "sha1" {
		return errors.New("version 2 candidate bundle does not match the approved object format")
	}
	if !lines.Scan() {
		return errors.New("candidate bundle lacks the sealed prerequisite")
	}
	actual, _, _ := strings.Cut(lines.Text(), " ")
	if actual != "-"+prerequisite || !lines.Scan() || lines.Text() != candidate+" "+ref ||
		!lines.Scan() || lines.Text() != "" {
		return errors.New("candidate bundle must advertise exactly the approved topic and sealed prerequisite")
	}
	return nil
}

func boundedImplementationGit(ctx context.Context, dir string, output io.Writer, args ...string) error {
	executable, _ := ctx.Value(deliveryGitKey{}).(string)
	git := (planningGit{dir: dir, executable: executable}).command(nil, args...)
	cmd := boundedCommand(ctx, dir, git.Path, git.Args[1:]...)
	cmd.Env = git.Env
	var diagnostics limitedOutput
	cmd.Stdout, cmd.Stderr = output, &diagnostics
	if err := cmd.Run(); err != nil || ctx.Err() != nil {
		return fmt.Errorf("git %s: %w: %s", args[0], errors.Join(err, ctx.Err()), strings.TrimSpace(diagnostics.buffer.String()))
	}
	return nil
}

func implementationGitOutput(ctx context.Context, dir string, args ...string) (string, error) {
	var output limitedOutput
	err := boundedImplementationGit(ctx, dir, &output, args...)
	if output.truncated {
		err = errors.Join(err, fmt.Errorf("git %s inspection output exceeded its limit", args[0]))
	}
	return output.buffer.String(), err
}

func inspectImplementationBundle(ctx context.Context, evidence, dir string, approved approvedPlan, previous, candidate string, inspect func(store, specMode string) error) error {
	store, cleanup, err := hostTempDir("wranglr-candidate-verification-")
	if err != nil {
		return err
	}
	defer cleanup()
	return inspectImplementationStore(ctx, store, filepath.Join(evidence, "approved.bundle"), dir, approved, previous, candidate, inspect)
}

func inspectImplementationStore(ctx context.Context, store, staged, dir string, approved approvedPlan, previous, candidate string, inspect func(store, specMode string) error) error {
	binding := approved.binding()
	start := binding.executionStart()
	if !revisionPattern.MatchString(candidate) || len(candidate) != len(binding.Commit) {
		return errors.New("invalid candidate object ID")
	}
	format := "sha1"
	if len(binding.Commit) == 64 {
		format = "sha256"
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := checkBundleHeader(root, "candidate.bundle", format, start, candidate, approved.branchRef()); err != nil {
		return err
	}

	get := func(args ...string) (string, error) { return implementationGitOutput(ctx, store, args...) }
	bundle := filepath.Join(dir, "candidate.bundle")
	for _, args := range [][]string{
		{"init", "--quiet", "--bare", "--template=", "--object-format=" + format},
		{"bundle", "verify", staged},
	} {
		if _, err := get(args...); err != nil {
			return err
		}
	}
	refs, err := get("bundle", "unbundle", staged)
	if err != nil || refs != start+" "+approved.branchRef()+"\n" {
		return fmt.Errorf("staged approval bundle does not import the sealed topic: %v", err)
	}
	if _, err := get("update-ref", approved.branchRef(), start); err != nil {
		return err
	}
	if _, err := get("bundle", "verify", bundle); err != nil {
		return err
	}
	refs, err = get("bundle", "unbundle", bundle)
	if err != nil || refs != candidate+" "+approved.branchRef()+"\n" {
		return fmt.Errorf("candidate bundle does not import the observed topic: %v", err)
	}
	if err := boundedImplementationGit(ctx, store, io.Discard, "fsck", "--strict", "--full", "--no-reflogs", "--no-dangling", start, candidate); err != nil {
		return err
	}
	parents, err := get("rev-list", "--parents", "-n", "1", binding.Commit)
	if err != nil || parents != binding.Commit+" "+binding.Parent+"\n" {
		return errors.New("approval bundle does not preserve the sealed commit and parent")
	}
	change, err := get("diff-tree", "-r", "--no-commit-id", "--name-status", "-z", binding.Parent, binding.Commit)
	if err != nil || change != "A\x00"+binding.SpecPath+"\x00" {
		return errors.New("approval bundle does not preserve the spec-only change")
	}
	specEntry, err := get("ls-tree", "-z", binding.Commit, "--", binding.SpecPath)
	if err != nil || (!strings.HasPrefix(specEntry, "100644 blob ") && !strings.HasPrefix(specEntry, "100755 blob ")) {
		return errors.New("sealed spec does not name a regular Git blob")
	}
	mode, _, _ := strings.Cut(specEntry, " ")
	if approved.RepairProof != nil && mode != approved.RepairProof.SpecMode {
		return errors.New("approval bundle changed the original spec mode")
	}
	hash := sha256.New()
	if err := boundedImplementationGit(ctx, store, hash, "cat-file", "blob", binding.Commit+":"+binding.SpecPath); err != nil {
		return err
	}
	if fmt.Sprintf("%x", hash.Sum(nil)) != binding.SpecSHA256 {
		return errors.New("approval bundle does not preserve the raw spec digest")
	}

	if start != binding.Commit {
		if err := verifyContinuationSpecHistory(get, binding.Commit, start, binding.SpecPath, specEntry); err != nil {
			return err
		}
	}
	history, err := get("rev-list", "--reverse", "--parents", start+".."+candidate)
	if err != nil {
		return err
	}
	parent, extends := start, false
	for row := range strings.SplitSeq(strings.TrimSuffix(history, "\n"), "\n") {
		fields := strings.Fields(row)
		if len(fields) != 2 || fields[1] != parent {
			return errors.New("candidate is not a nonempty linear extension of the sealed commit")
		}
		extends = extends || parent == previous
		commit := fields[0]
		entry, err := get("ls-tree", "-z", commit, "--", binding.SpecPath)
		if err != nil || entry != specEntry {
			return errors.New("candidate history modified the approved spec entry")
		}
		identity := approved.GitIdentity.identities()
		value, err := get("log", "-1", "--format=%an <%ae>%n%cn <%ce>", commit)
		if err != nil || value != identity[0]+"\n"+identity[1]+"\n" {
			return errors.New("candidate commit has an unapproved Git identity")
		}
		parent = commit
	}
	if !extends || parent != candidate {
		return errors.New("candidate does not strictly extend the previous verified revision")
	}
	if approved.Setup.Runner == composeRunner && previous != start {
		trees, err := get("rev-parse", previous+"^{tree}", candidate+"^{tree}")
		ids := strings.Fields(trees)
		if err != nil || len(ids) != 2 || ids[0] == ids[1] {
			return errors.New("managed validation repair lacks a real change from the failed candidate")
		}
	}
	if approved.Repair != nil {
		trees, err := get("rev-parse", "--verify", candidate+"^{tree}")
		baseline, baseErr := get("rev-parse", "--verify", start+"^{tree}")
		if err != nil || baseErr != nil {
			return errors.New("linked candidate and sealed tree must be readable")
		}
		if approved.revalidationOnly() {
			if trees != baseline || history != candidate+" "+binding.Commit+"\n" {
				return errors.New("revalidation-only requires one commit preserving the sealed tree")
			}
		} else if trees == baseline && binding.ReviewBaseline == "" {
			return errors.New("linked correction has no delta from the sealed tree")
		}
	}
	return inspect(store, mode)
}

func saveImplementationDiff(ctx context.Context, store, dir, base, candidate string) error {
	file, err := os.OpenFile(filepath.Join(dir, "candidate.diff"), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	output := diffLimit{file, implementationByteLimit}
	err = boundedImplementationGit(ctx, store, &output, "diff", "--no-ext-diff", "--no-textconv", "--binary", base, candidate)
	return errors.Join(err, file.Sync(), file.Close(), syncDirectory(dir))
}

type diffLimit struct {
	io.Writer
	remaining int
}

func (out *diffLimit) Write(data []byte) (int, error) {
	if len(data) > out.remaining {
		return 0, errors.New("candidate diff exceeds evidence limit")
	}
	n, err := out.Writer.Write(data)
	out.remaining -= n
	return n, err
}

// The digest uses fixed file names and byte identities rather than loading a
// candidate bundle or a project's check streams into memory.
func implementationEvidenceDigest(ctx context.Context, dir string, names ...string) (string, error) {
	var evidence bytes.Buffer
	if err := appendImplementationEvidence(ctx, dir, &evidence, names...); err != nil {
		return "", err
	}
	return digestBytes(evidence.Bytes()), nil
}

func appendImplementationEvidence(ctx context.Context, dir string, evidence *bytes.Buffer, names ...string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, name := range names {
		stream, err := implementationFile(ctx, root, name)
		if err != nil {
			return err
		}
		fmt.Fprintf(evidence, "%s %d %s\n", name, *stream.Bytes, stream.SHA256)
	}
	return nil
}
