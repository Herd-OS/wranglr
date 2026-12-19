package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const rawCheckoutAttributes = "* -text -crlf !eol -filter -ident !working-tree-encoding\n"

func (id planningIdentity) environment() []string {
	return []string{"GIT_AUTHOR_NAME=" + id.AuthorName, "GIT_AUTHOR_EMAIL=" + id.AuthorEmail,
		"GIT_COMMITTER_NAME=" + id.CommitterName, "GIT_COMMITTER_EMAIL=" + id.CommitterEmail}
}

func (id planningIdentity) identities() [2]string {
	return [2]string{id.AuthorName + " <" + id.AuthorEmail + ">", id.CommitterName + " <" + id.CommitterEmail + ">"}
}

type planningGit struct {
	dir, index, executable string
	bare                   bool
}

func (g planningGit) command(environment []string, args ...string) *exec.Cmd {
	options := []string{"--no-optional-locks", "--no-replace-objects", "--literal-pathspecs",
		"-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false",
		"-c", "core.attributesFile=" + os.DevNull, "-c", "submodule.recurse=false"}
	if g.bare {
		options = append(options, "--git-dir="+g.dir)
	}
	executable := g.executable
	if executable == "" {
		executable = "git"
	}
	cmd := exec.Command(executable, append(options, args...)...)
	cmd.Dir = g.dir
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "GIT_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_ATTR_NOSYSTEM=1",
		"GIT_ALLOW_PROTOCOL=", "GIT_NO_LAZY_FETCH=1", "GIT_GRAFT_FILE="+os.DevNull, "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	if g.index != "" {
		cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+g.index)
	}
	cmd.Env = append(cmd.Env, environment...)
	return cmd
}

func (g planningGit) run(input io.Reader, output io.Writer, environment []string, args ...string) error {
	cmd := g.command(environment, args...)
	var stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = input, output, &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func (p preparedPlan) advanceTopic(commit string) error {
	cmd := p.git().command(nil, "update-ref", "--stdin")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		return err
	}
	var diagnostics bytes.Buffer
	cmd.Stderr = &diagnostics
	if err := cmd.Start(); err != nil {
		return err
	}
	responses := bufio.NewScanner(stdout)
	exchange := func(request, response string) error {
		if _, err := io.WriteString(stdin, request); err != nil {
			return err
		}
		if !responses.Scan() {
			return errors.Join(io.ErrUnexpectedEOF, responses.Err())
		}
		if responses.Text() != response {
			return fmt.Errorf("unexpected Git reference transaction response %q", responses.Text())
		}
		return nil
	}
	updateErr := func() error {
		if err := exchange("start\n", "start: ok"); err != nil {
			return err
		}
		update := "option no-deref\nupdate " + p.branchRef() + " " + commit + " " + p.BaseID + "\nprepare\n"
		if err := exchange(update, "prepare: ok"); err != nil {
			return err
		}
		// The old ID check alone also accepts a symbolic ref at the same ID.
		// Inspect the ref type after Git has locked the prepared transaction.
		if err := p.checkTopicBranch(); err != nil {
			return errors.Join(err, exchange("abort\n", "abort: ok"))
		}
		return exchange("commit\n", "commit: ok")
	}()
	stdin.Close()
	if err := errors.Join(updateErr, cmd.Wait()); err != nil {
		return fmt.Errorf("conditionally update topic branch: %w%s", err, diagnostics.String())
	}
	return nil
}

func (g planningGit) output(args ...string) (string, error) {
	return g.input("", nil, args...)
}

func (g planningGit) input(input string, environment []string, args ...string) (string, error) {
	var out strings.Builder
	err := g.run(strings.NewReader(input), &out, environment, args...)
	return out.String(), err
}

func gitExited(err error, code int) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == code
}

func (g planningGit) checkBase(brief planningBrief) (string, error) {
	top, err := g.output("rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	if strings.TrimSuffix(top, "\n") != g.dir {
		return "", errors.New("source must be the canonical Git checkout root")
	}
	remote, base, def, err := g.planningBranches(brief)
	if err != nil {
		return "", err
	}
	if brief.DraftIntent != nil {
		destinationBase, err := g.draftBaseRef(brief.PRBaseRef, remote, base)
		if err != nil {
			return "", err
		}
		if brief.DraftIntent.BaseRef != destinationBase {
			return "", errors.New("draft_intent base ref differs from the resolved planning branch")
		}
	}
	if err := g.checkRemoteDefault(remote, base, def); err != nil {
		return "", err
	}
	tip, err := g.output("show-ref", "--verify", "--hash", brief.PRBaseRef)
	if err != nil {
		return "", fmt.Errorf("local PR base ref %q is unavailable: %w", brief.PRBaseRef, err)
	}
	resolved, err := g.output("rev-parse", "--verify", brief.BaseID+"^{commit}")
	if err != nil || resolved != brief.BaseID+"\n" {
		return "", fmt.Errorf("approved base %s must be a local commit's full ID", brief.BaseID)
	}
	if _, err := g.output("merge-base", "--is-ancestor", brief.BaseID, strings.TrimSpace(tip)); err != nil {
		return "", fmt.Errorf("approved base is not reachable from %q: %w", brief.PRBaseRef, err)
	}
	return g.objectFormat()
}

func (g planningGit) objectFormat() (string, error) {
	format, err := g.output("rev-parse", "--show-object-format")
	if err != nil {
		return "", err
	}
	format = strings.TrimSpace(format)
	if format != "sha1" && format != "sha256" {
		return "", errors.New("planning requires Git with object-format support")
	}
	return format, nil
}

func (g planningGit) planningBranches(brief planningBrief) (remote, base, def string, err error) {
	base, local := strings.CutPrefix(brief.PRBaseRef, "refs/heads/")
	if !local {
		var remoteRef bool
		base, remoteRef = strings.CutPrefix(brief.PRBaseRef, "refs/remotes/")
		if !remoteRef {
			return "", "", "", errors.New("provide a full PR base branch ref and an explicit refs/heads/ default ref")
		}
		remote, base, err = g.splitRemoteBase(base)
		if err != nil {
			return "", "", "", err
		}
	}
	def, localDefault := strings.CutPrefix(brief.DefaultRef, "refs/heads/")
	if base == "" || !localDefault || def == "" {
		return "", "", "", errors.New("provide a full PR base branch ref and an explicit refs/heads/ default ref")
	}
	if brief.TopicBranch == base || brief.TopicBranch == def {
		return "", "", "", errors.New("topic branch must differ from the PR base and default branch")
	}
	if brief.TopicBranch == "" || strings.HasPrefix(brief.TopicBranch, "-") || brief.TopicBranch == "HEAD" {
		return "", "", "", errors.New("invalid topic branch name")
	}
	for _, ref := range []string{brief.PRBaseRef, brief.DefaultRef, "refs/heads/" + brief.TopicBranch} {
		if _, err := g.output("check-ref-format", ref); err != nil {
			return "", "", "", fmt.Errorf("invalid planning branch ref %q: %w", ref, err)
		}
	}
	return remote, base, def, nil
}

func (g planningGit) splitRemoteBase(path string) (string, string, error) {
	configured, err := g.output("remote")
	if err != nil {
		return "", "", err
	}
	var remote, branch string
	for name := range strings.SplitSeq(strings.TrimSuffix(configured, "\n"), "\n") {
		if suffix, match := strings.CutPrefix(path, name+"/"); match && name != "" {
			if remote != "" {
				return "", "", fmt.Errorf("PR base %q matches multiple configured remote namespaces", path)
			}
			remote, branch = name, suffix
		}
	}
	if remote == "" {
		remote, branch, _ = strings.Cut(path, "/")
	}
	return remote, branch, nil
}

func (g planningGit) checkRemoteDefault(remote, baseBranch, defaultBranch string) error {
	for _, branch := range []string{baseBranch, defaultBranch} {
		if remote != "" && remote != "." {
			break
		}
		value, err := g.output("config", "--get", "branch."+branch+".remote")
		if err != nil && !gitExited(err, 1) {
			return err
		}
		remote = strings.TrimSuffix(value, "\n")
	}
	if remote == "" || remote == "." {
		remote = "origin"
	}
	prefix := "refs/remotes/" + remote + "/"
	target, err := g.output("symbolic-ref", "-q", "--no-recurse", prefix+"HEAD")
	if gitExited(err, 1) {
		return nil
	}
	if err != nil {
		return err
	}
	if target != prefix+defaultBranch+"\n" {
		return fmt.Errorf("local remote HEAD %q conflicts with the supplied default branch %q; reconcile before preparing", strings.TrimSpace(target), defaultBranch)
	}
	return nil
}

func (g planningGit) initialize(source planningGit, format string, brief planningBrief) error {
	if _, err := g.output("init", "--quiet", "--template=", "--object-format="+format); err != nil {
		return err
	}
	identities := brief.GitIdentity.identities()
	for i, variable := range []string{"GIT_AUTHOR_IDENT", "GIT_COMMITTER_IDENT"} {
		identity, err := g.input("", brief.GitIdentity.environment(), "var", variable)
		if err != nil || !strings.HasPrefix(identity, identities[i]+" ") {
			return fmt.Errorf("Git cannot represent the supplied %s exactly", variable)
		}
	}
	metadata := filepath.Join(g.dir, ".git")
	if err := os.MkdirAll(filepath.Join(metadata, "info"), 0700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(metadata, "info", "attributes"), []byte(rawCheckoutAttributes), 0600); err != nil {
		return err
	}
	pack, err := hostTempFile("base-*.pack")
	if err != nil {
		return err
	}
	defer scratchFileCleanup(pack)()
	defer pack.Close()
	if err := source.run(strings.NewReader(brief.BaseID+"\n"), pack, nil, "pack-objects", "--stdout", "--revs"); err != nil {
		return fmt.Errorf("%w: write base transfer pack %q: %w", errScratch, pack.Name(), err)
	}
	if err := pack.Sync(); err != nil {
		return fmt.Errorf("%w: finalize base transfer pack: %w", errScratch, err)
	}
	if _, err := pack.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := g.run(pack, io.Discard, nil, "index-pack", "--stdin"); err != nil {
		return err
	}
	if _, err := g.output("rev-list", "--objects", "--quiet", brief.BaseID); err != nil {
		return fmt.Errorf("approved base history is incomplete in the local object store: %w", err)
	}
	ref := "refs/heads/" + brief.TopicBranch
	for _, args := range [][]string{
		{"update-ref", ref, brief.BaseID},
		{"symbolic-ref", "HEAD", ref},
		{"read-tree", "--reset", "-u", brief.BaseID},
	} {
		if _, err := g.output(args...); err != nil {
			return err
		}
	}
	return nil
}

func (g planningGit) temporaryIndex() (planningGit, func(), error) {
	dir, err := os.MkdirTemp(filepath.Dir(g.dir), "index-")
	if err != nil {
		return planningGit{}, nil, err
	}
	return planningGit{dir: g.dir, index: filepath.Join(dir, "index")}, func() { os.RemoveAll(dir) }, nil
}
