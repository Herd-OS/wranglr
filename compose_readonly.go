package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

type composeReadOnlyEvidence struct {
	Revision, Checkout string
	UID, GID           int
	Policy             string
}

func composeReadOnlyResult(head, checkout string) composeReadOnlyEvidence {
	return composeReadOnlyEvidence{head, checkout, composeNativeUID, composeNativeUID, "Docker-enforced read-only"}
}

func (g composeGuestRun) probeReadOnly(ctx context.Context) (err error) {
	if g.req.Version != 1 || g.state.Session != "" {
		return errors.New("read-only qualification requires a prepared setup proof before its first turn")
	}
	if err := requireAbsent(filepath.Dir(composeGuestAuth), filepath.Base(composeGuestAuth)); err != nil {
		return errors.New("auth must be absent from read-only qualification")
	}
	if _, err := os.Lstat(filepath.Join(g.private(), "validated.json")); err != nil {
		return err
	}
	head := g.req.Proof.Revision
	if err := g.verifyCheckout(ctx, g.checkout(), head, true); err != nil {
		return err
	}
	p, err := g.nativeLayout()
	if err != nil {
		return err
	}
	if err := g.stageNative(p); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, removeComposeNative(p.dir)) }()
	if err := g.readOnly(ctx, p, head); err != nil {
		return err
	}
	return saveJSON(g.out, "read-only.json", composeReadOnlyResult(head, g.checkout()))
}

func verifyComposeReadOnly(ctx context.Context, p composeDiscovery, head string) error {
	// The frozen bind may be executable only by the supervisor. Stage its
	// exact bytes in the root-owned tmpfs directory for the native UID probe.
	helper, err := stageComposeReadOnlyHelper(ctx, p.dir, composeGuestBinary)
	if err != nil {
		return errComposeReadOnlyMount
	}
	cmd := p.command(ctx, helper, composeRunner, "read-only-check", head)
	if err := errors.Join(cmd.Run(), removeComposeNative(helper)); err != nil {
		return errComposeReadOnlyMount
	}
	return nil
}

func stageComposeReadOnlyHelper(ctx context.Context, dir, source string) (string, error) {
	f, err := os.CreateTemp(dir, "mount-check-")
	if err != nil {
		return "", err
	}
	err = copyComposeOutput(ctx, source, f)
	if err := errors.Join(err, f.Chmod(0555), f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// This model-free helper uses the same unprivileged UID, cwd and scratch as
// the native CLI. Its checks complement the exact Docker mount inspection.
func composeReadOnlyCheck(head string) error {
	checkout := filepath.Join(composeWork, "checkout")
	cwd, err := os.Getwd()
	if err != nil || cwd != checkout || !revisionPattern.MatchString(head) ||
		os.Getuid() != composeNativeUID || os.Geteuid() != composeNativeUID ||
		os.Getgid() != composeNativeUID || os.Getegid() != composeNativeUID {
		return errComposeReadOnlyMount
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	root, rootErr := composeGitOutput(ctx, checkout, "rev-parse", "--show-toplevel")
	revision, revErr := composeGitOutput(ctx, checkout, "rev-parse", "--verify", "HEAD")
	if rootErr != nil || revErr != nil || root != checkout+"\n" || revision != head+"\n" {
		return errComposeReadOnlyMount
	}
	if err := verifyComposeTree(ctx, checkout, head); err != nil {
		return errComposeReadOnlyMount
	}
	if _, err := os.ReadDir(filepath.Join(composeWork, ".runner")); !errors.Is(err, os.ErrPermission) {
		return errComposeReadOnlyMount
	}
	for _, dir := range []string{checkout, filepath.Join(checkout, ".git", "refs", "heads")} {
		if err := requireComposeMountReadOnly(dir); err != nil {
			return err
		}
	}
	scratch, err := os.CreateTemp(filepath.Join(composeNativeDir, "tmp"), "mount-probe-")
	if err != nil {
		return errComposeReadOnlyMount
	}
	if err := errors.Join(scratch.Close(), os.Remove(scratch.Name())); err != nil {
		return errComposeReadOnlyMount
	}
	return nil
}

func requireComposeMountReadOnly(dir string) error {
	const probe = "wranglr-read-only-probe"
	if err := requireAbsent(dir, probe); err != nil {
		return errComposeReadOnlyMount
	}
	path := filepath.Join(dir, probe)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err == nil {
		_ = f.Close()
		_ = os.Remove(path)
	}
	if !errors.Is(err, syscall.EROFS) {
		return errComposeReadOnlyMount
	}
	return requireAbsent(dir, probe)
}
