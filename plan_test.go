package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func planningFixture(t *testing.T, config string) (fixture, planningBrief) {
	t.Helper()
	return planningFixtureWithOwner(t, t, config)
}

func planningFixtureWithOwner(t, owner *testing.T, config string) (fixture, planningBrief) {
	t.Helper()
	f := newFixtureWithOwner(t, owner)
	git(t, f.root, "branch", "-M", "main")
	git(t, f.root, "switch", "-qc", "release")
	write(t, filepath.Join(f.root, ".gitignore"), "*.ignored\n", 0600)
	write(t, filepath.Join(f.root, ".gitattributes"), "*.md text eol=crlf filter=fixture\n", 0600)
	write(t, filepath.Join(f.root, "tracked"), "base content\n", 0600)
	write(t, filepath.Join(f.root, "base.md"), "# Tracked content\n", 0600)
	write(t, filepath.Join(f.root, "empty"), "", 0600)
	commitPlanningFixture(t, f.root, "release base", ".gitignore", ".gitattributes", "tracked", "base.md", "empty")
	base := strings.TrimSpace(git(t, f.root, "rev-parse", "HEAD"))
	write(t, filepath.Join(f.root, "advanced"), "base ref advanced\n", 0600)
	commitPlanningFixture(t, f.root, "advance release", "advanced")
	git(t, f.root, "switch", "-q", "main")
	git(t, f.root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	setPlanningVerification(t, f, config)
	return f, planningBrief{
		Source: f.root, PhaseID: "fixture.3",
		Design:        planningReference{"fixture plan", "approved plan digest"},
		Prerequisites: []planningReference{{"fixture PR #17", base}, {"fixture manual setting", "owner confirmed plain"}},
		PRBaseRef:     "refs/heads/release", BaseID: base, DefaultRef: "refs/heads/main",
		TopicBranch: "feat/spec", SpecFilename: "phase plan.md",
		RequiredChecks: []string{"go test ./..."},
		GitIdentity:    planningIdentity{"Fixture Author", "author@example.invalid", "Fixture Committer", "committer@example.invalid"},
	}
}

func commitPlanningFixture(t *testing.T, dir, message string, paths ...string) {
	t.Helper()
	git(t, dir, append([]string{"add", "--"}, paths...)...)
	git(t, dir, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", message)
}

func setPlanningVerification(t *testing.T, f fixture, config string) {
	t.Helper()
	dir, err := f.p.personalDir()
	if err != nil {
		t.Fatal(err)
	}
	f.writeCookbook(t, dir, "success", config)
	write(t, filepath.Join(dir, "recipe"), "#!/bin/sh\nprintf 'unexpected cookbook launch\\n' >> "+
		shellArg(filepath.Join(f.base, "recipe.log"))+"\nexit 97\n", 0700)
	book, err := f.p.loadCookbook("personal")
	if err != nil {
		t.Fatal(err)
	}
	id := "00000000-1234-1234-1234-123456789abc"
	record := verification{
		Version: 1, Root: f.root, Selection: "personal", Cookbook: book.Dir, SpecDir: book.SpecDir,
		Boundary: book.Config.Boundary, Files: book.Files, Prerequisites: book.Config.Prerequisites,
		Proof: proofSummary{
			ID: "setup-fixture", Revision: strings.Repeat("a", 40), SessionID: id, ResumedID: id,
			StopEvidence: "stop-1", OwnerConfirmed: true, ReadinessPassed: true,
			Prepared: true, Validated: true, Collected: true, Quiescent: true,
		},
	}
	mkdir(t, f.p.state)
	if err := saveJSON(f.p.state, "verified.json", record); err != nil {
		t.Fatal(err)
	}
}

func planCall(t *testing.T, input, result any, args ...string) (int, string) {
	t.Helper()
	var stdin, stdout, stderr bytes.Buffer
	if input != nil {
		if err := json.NewEncoder(&stdin).Encode(input); err != nil {
			t.Fatal(err)
		}
	}
	status := (cli{in: &stdin, out: &stdout, err: &stderr}).run(append([]string{"plan"}, args...))
	if status != 0 {
		if stdout.Len() != 0 || stderr.Len() == 0 {
			t.Fatalf("expected diagnostics on stderr only; stdout %q stderr %q", &stdout, &stderr)
		}
	} else {
		if stderr.Len() != 0 {
			t.Fatalf("unexpected stderr %q", &stderr)
		}
		if result != nil {
			if err := json.Unmarshal(stdout.Bytes(), result); err != nil {
				t.Fatalf("invalid result %q: %v", &stdout, err)
			}
		}
	}
	return status, stderr.String()
}

func planSuccess(t *testing.T, input, result any, args ...string) {
	t.Helper()
	if status, diagnostic := planCall(t, input, result, args...); status != 0 {
		t.Fatalf("plan %v: exit %d: %s", args, status, diagnostic)
	}
}

func planFails(t *testing.T, input any, diagnostic string, args ...string) {
	t.Helper()
	if status, stderr := planCall(t, input, nil, args...); status != 1 || !strings.Contains(stderr, diagnostic) {
		t.Fatalf("plan %v: exit %d, stderr %q, want exit 1 and %q", args, status, stderr, diagnostic)
	}
}

func writeDraft(t *testing.T, job preparedPlan, data string) {
	t.Helper()
	path := filepath.Join(job.Checkout, job.SpecPath)
	mkdir(t, filepath.Dir(path))
	write(t, path, data, 0600)
}

func preparedFixture(t *testing.T, config string) (preparedPlan, planningBrief) {
	t.Helper()
	_, brief := planningFixture(t, config)
	var job preparedPlan
	planSuccess(t, brief, &job, "prepare")
	return job, brief
}

func reviewDraft(t *testing.T, job preparedPlan) planningApproval {
	t.Helper()
	var proposal reviewProposal
	planSuccess(t, nil, &proposal, "review", job.JobID)
	corrections, seconds := int64(1), int64(120)
	return planningApproval{
		Binding: proposal.Binding, Decision: "owner approved revised fixture spec",
		Consumption:       planningConsumption{&corrections, &seconds},
		DraftReviewSHA256: draftReviewHash(proposal.DraftReviewSHA256),
	}
}

func assertAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("%q must be absent, stat: %v", path, err)
	}
}

func TestPlanPreparePinnedAndIsolated(t *testing.T) {
	f, brief := planningFixture(t, "")
	const staged, unstaged = "owner's staged bytes\n", "owner's working bytes\n"
	write(t, filepath.Join(f.root, "owner staged"), staged, 0600)
	git(t, f.root, "add", "--", "owner staged")
	write(t, filepath.Join(f.root, "owner unstaged"), unstaged, 0600)
	status := git(t, f.root, "status", "--porcelain=v1", "-z")
	refs := git(t, f.root, "show-ref")
	index := contents(t, filepath.Join(f.root, ".git", "index"))

	sentinel := filepath.Join(f.base, "external-command-ran")
	trigger := "touch " + shellArg(sentinel)
	git(t, f.root, "config", "filter.fixture.smudge", trigger)
	git(t, f.root, "config", "filter.fixture.clean", trigger)
	git(t, f.root, "remote", "add", "origin", "ext::"+trigger)
	hook := filepath.Join(f.base, "hooks")
	mkdir(t, hook)
	for _, name := range []string{"post-checkout", "reference-transaction", "pre-commit"} {
		write(t, filepath.Join(hook, name), "#!/bin/sh\n"+trigger+"\n", 0700)
	}
	git(t, f.root, "config", "core.hooksPath", hook)
	ownerGlobal := filepath.Join(f.base, "global.gitconfig")
	write(t, ownerGlobal, fmt.Sprintf("[core]\n hooksPath = %q\n[filter \"fixture\"]\n clean = %s\n smudge = %s\n", hook, trigger, trigger), 0600)
	otherCheckout := filepath.Join(f.base, "other checkout")
	mkdir(t, otherCheckout)
	git(t, otherCheckout, "init", "-q", "--template=")
	transport := filepath.Join(f.base, "git-transport-attempt")
	installPlanGitShim(t, `
for fixture_arg do
  case "$fixture_arg" in
    clone|fetch|fetch-pack|ls-remote|pull|push|send-pack|submodule)
      printf '%s\n' "$fixture_arg" >> `+shellArg(transport)+`
      exit 97
      ;;
  esac
done`)
	var a, b preparedPlan
	setOverrides := func(t *testing.T) {
		t.Setenv("GIT_DIR", filepath.Join(f.base, "nonexistent.git"))
		t.Setenv("GIT_INDEX_FILE", filepath.Join(f.base, "redirected-index"))
		t.Setenv("GIT_CONFIG_GLOBAL", ownerGlobal)
		t.Setenv("GIT_CONFIG_COUNT", "1")
		t.Setenv("GIT_CONFIG_KEY_0", "core.hooksPath")
		t.Setenv("GIT_CONFIG_VALUE_0", hook)
		t.Setenv("GIT_ALLOW_PROTOCOL", "ext")
	}
	t.Run("ignores inherited Git overrides", func(t *testing.T) {
		t.Chdir(otherCheckout)
		setOverrides(t)
		planSuccess(t, brief, &a, "prepare")
		planSuccess(t, brief, &b, "prepare")
		missing := brief
		missing.PRBaseRef = "refs/heads/absent"
		planFails(t, missing, "unavailable", "prepare")
	})
	if a.JobID == b.JobID || a.Checkout == b.Checkout || a.SpecPath != "docs/specs/phase plan.md" ||
		a.BaseID != brief.BaseID || a.TopicBranch != brief.TopicBranch || a.PublicationAuthorized ||
		*a.Limits.CorrectionsPerCategory != 2 || *a.Limits.ActiveSeconds != 14400 {
		t.Fatalf("unexpected prepare results: %+v %+v", a, b)
	}
	for _, job := range []preparedPlan{a, b} {
		wantCheckout := filepath.Join(os.Getenv("XDG_STATE_HOME"), "wranglr", "jobs", job.JobID, "checkout")
		if job.Checkout != wantCheckout || job.Setup.Root != f.root {
			t.Fatalf("prepare did not bind the requested source and private XDG checkout: %+v", job)
		}
		if tip := git(t, job.Checkout, "rev-parse", "HEAD"); tip != brief.BaseID+"\n" {
			t.Fatalf("checkout tip = %q, want pinned %s", tip, brief.BaseID)
		}
		if ref := git(t, job.Checkout, "symbolic-ref", "HEAD"); ref != "refs/heads/feat/spec\n" {
			t.Fatalf("checkout branch = %q", ref)
		}
		if info, err := os.Stat(job.directory()); err != nil || info.Mode().Perm() != 0700 {
			t.Fatalf("expected private job directory: %v %v", info, err)
		}
		assertAbsent(t, filepath.Join(job.Checkout, "advanced"))
		assertAbsent(t, filepath.Join(job.Checkout, "owner staged"))
		assertAbsent(t, filepath.Join(job.Checkout, "owner unstaged"))
		if got := contents(t, filepath.Join(job.Checkout, "base.md")); got != "# Tracked content\n" {
			t.Fatalf("pinned Markdown did not retain its raw content: %q", got)
		}
		assertAbsent(t, filepath.Join(job.Checkout, ".git", "objects", "info", "alternates"))
		assertAbsent(t, filepath.Join(job.directory(), handoffFile))
	}
	writeDraft(t, a, "# Independent draft\n")
	assertSourceUnchanged := func() {
		t.Helper()
		if contents(t, filepath.Join(f.root, "owner staged")) != staged ||
			contents(t, filepath.Join(f.root, "owner unstaged")) != unstaged {
			t.Fatal("source working files changed")
		}
		if got := contents(t, filepath.Join(f.root, ".git", "index")); got != index {
			t.Fatal("source index changed")
		}
		if got := git(t, f.root, "status", "--porcelain=v1", "-z"); got != status {
			t.Fatalf("source status changed: %q, want %q", got, status)
		}
		if got := git(t, f.root, "show-ref"); got != refs {
			t.Fatalf("source refs changed: %q, want %q", got, refs)
		}
	}
	assertSourceUnchanged()
	independent := observePlanningGit(t, b)
	t.Run("review and seal isolate Git too", func(t *testing.T) {
		setOverrides(t)
		approval := reviewDraft(t, a)
		planSuccess(t, approval, nil, "seal", a.JobID)
	})
	assertSourceUnchanged()
	assertAbsent(t, filepath.Join(b.Checkout, b.SpecPath))
	if after := observePlanningGit(t, b); after != independent {
		t.Fatal("sealing the first job changed the second job's Git state")
	}
	for _, path := range []string{sentinel, transport, f.codexLog, filepath.Join(f.base, "recipe.log"), filepath.Join(f.base, "redirected-index")} {
		assertAbsent(t, path)
	}
}

func TestPlanPrepareRejectsInvalidBriefOrVerification(t *testing.T) {
	f, brief := planningFixture(t, "")
	cases := []struct {
		name, diagnostic string
		change           func(*planningBrief)
	}{
		{"missing default", "explicit", func(b *planningBrief) { b.DefaultRef = "" }},
		{"topic is base", "must differ", func(b *planningBrief) { b.TopicBranch = "release" }},
		{"topic is default", "must differ", func(b *planningBrief) { b.TopicBranch = "main" }},
		{"missing base", "unavailable", func(b *planningBrief) { b.PRBaseRef = "refs/heads/absent" }},
		{"absent commit", "must be a local commit", func(b *planningBrief) { b.BaseID = strings.Repeat("f", 40) }},
		{"unreachable base", "not reachable", func(b *planningBrief) { b.PRBaseRef = "refs/heads/main"; b.TopicBranch = "fixture" }},
		{"invalid branch", "invalid planning branch", func(b *planningBrief) { b.TopicBranch = "wrong branch" }},
		{"relative source", "canonical source", func(b *planningBrief) { b.Source = "." }},
		{"unsafe filename", "single new .md filename", func(b *planningBrief) { b.SpecFilename = "../phase.md" }},
		{"non-Markdown filename", "single new .md filename", func(b *planningBrief) { b.SpecFilename = "phase.txt" }},
		{"missing checks", "required_checks", func(b *planningBrief) { b.RequiredChecks = nil }},
		{"blank check", "required_checks", func(b *planningBrief) { b.RequiredChecks = []string{" "} }},
		{"normalized author", "GIT_AUTHOR_IDENT exactly", func(b *planningBrief) { b.GitIdentity.AuthorName = `"Fixture Author"` }},
		{"normalized committer", "GIT_COMMITTER_IDENT exactly", func(b *planningBrief) { b.GitIdentity.CommitterName = ":Fixture Committer:" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := brief
			tc.change(&b)
			planFails(t, b, tc.diagnostic, "prepare")
		})
	}
	git(t, f.root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/other")
	planFails(t, brief, "conflicts", "prepare")
	git(t, f.root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	recordPath := filepath.Join(f.p.state, "verified.json")
	before := contents(t, recordPath)
	var record verification
	if err := readJSON(f.p.state, "verified.json", &record); err != nil {
		t.Fatal(err)
	}
	record.Root = f.base
	if err := saveJSON(f.p.state, "verified.json", record); err != nil {
		t.Fatal(err)
	}
	planFails(t, brief, "another project", "prepare")
	write(t, recordPath, before, 0600)
	write(t, filepath.Join(record.Cookbook, "cookbook.md"), "changed verified input", 0600)
	planFails(t, brief, "verified inputs changed", "prepare")
}

func TestPlanRemoteTrackingBaseChecksItsRemoteHEAD(t *testing.T) {
	f, brief := planningFixture(t, "")
	brief.PRBaseRef = "refs/remotes/upstream/release"
	git(t, f.root, "update-ref", brief.PRBaseRef, "refs/heads/release")
	git(t, f.root, "symbolic-ref", "refs/remotes/upstream/HEAD", "refs/remotes/upstream/other")
	planFails(t, brief, "conflicts", "prepare")
	git(t, f.root, "symbolic-ref", "refs/remotes/upstream/HEAD", "refs/remotes/upstream/main")
	planSuccess(t, brief, nil, "prepare")

	git(t, f.root, "remote", "add", "org/upstream", "/no-remote-contact")
	brief.PRBaseRef = "refs/remotes/org/upstream/release"
	git(t, f.root, "update-ref", brief.PRBaseRef, "refs/heads/release")
	git(t, f.root, "symbolic-ref", "refs/remotes/org/upstream/HEAD", "refs/remotes/org/upstream/other")
	planFails(t, brief, "conflicts", "prepare")
	git(t, f.root, "symbolic-ref", "refs/remotes/org/upstream/HEAD", "refs/remotes/org/upstream/main")
	planSuccess(t, brief, nil, "prepare")

	brief.PRBaseRef = "refs/heads/release"
	git(t, f.root, "config", "branch.release.remote", "upstream")
	git(t, f.root, "config", "branch.release.merge", "refs/heads/release")
	git(t, f.root, "symbolic-ref", "refs/remotes/upstream/HEAD", "refs/remotes/upstream/other")
	planFails(t, brief, "conflicts", "prepare")
}

func TestPlanRejectsAnIncompleteLocalHistory(t *testing.T) {
	f, brief := planningFixture(t, "")
	write(t, filepath.Join(f.root, ".git", "shallow"), brief.BaseID+"\n", 0600)
	planFails(t, brief, "approved base history is incomplete", "prepare")
}

func TestPlanRejectsRecordsTooLargeToRead(t *testing.T) {
	_, brief := planningFixture(t, "")
	brief.Design.Revision = ""
	encoded, err := json.Marshal(brief)
	if err != nil {
		t.Fatal(err)
	}
	brief.Design.Revision = strings.Repeat("a", smallFileLimit-len(encoded)-1)
	planFails(t, brief, "prepared.json exceeds", "prepare")
	brief.Design.Revision = strings.Repeat("a", 4000)
	var job preparedPlan
	planSuccess(t, brief, &job, "prepare")
	writeDraft(t, job, "# Draft\n")
	approval := reviewDraft(t, job)
	approval.Decision = strings.Repeat("a", smallFileLimit-700)
	before := git(t, job.Checkout, "fsck", "--no-reflogs", "--unreachable")
	planFails(t, approval, "seal-pending.json exceeds", "seal", job.JobID)
	assertAbsent(t, filepath.Join(job.directory(), handoffFile))
	assertAbsent(t, filepath.Join(job.directory(), pendingSeal))
	if tip := git(t, job.Checkout, "rev-parse", "HEAD"); tip != job.BaseID+"\n" {
		t.Fatalf("oversized approval advanced HEAD: %q", tip)
	}
	if after := git(t, job.Checkout, "fsck", "--no-reflogs", "--unreachable"); after != before {
		t.Fatalf("oversized approval wrote objects: before %q after %q", before, after)
	}
}

func TestPlanSpecPathsAtPinnedBase(t *testing.T) {
	f, brief := planningFixture(t, "spec_dir = \"spec directory\"\n")
	git(t, f.root, "switch", "-q", "release")
	mkdir(t, filepath.Join(f.root, "actual directory"))
	write(t, filepath.Join(f.root, "actual directory", "README"), "keep", 0600)
	if err := os.Symlink("actual directory", filepath.Join(f.root, "spec directory")); err != nil {
		t.Fatal(err)
	}
	commitPlanningFixture(t, f.root, "add in-tree alias", "actual directory", "spec directory")
	brief.BaseID = strings.TrimSpace(git(t, f.root, "rev-parse", "HEAD"))
	git(t, f.root, "switch", "-q", "main")
	var job preparedPlan
	planSuccess(t, brief, &job, "prepare")
	if job.SpecPath != "actual directory/phase plan.md" || job.Setup.SpecDir != filepath.Join(f.root, "spec directory") {
		t.Fatalf("prepare did not use the pinned checkout's relative spec_dir: %+v", job)
	}
	writeDraft(t, job, "# in-tree alias\n")
	reviewDraft(t, job)

	git(t, f.root, "switch", "-q", "release")
	write(t, filepath.Join(f.root, "actual directory", brief.SpecFilename), "existing file", 0600)
	commitPlanningFixture(t, f.root, "add existing spec", "actual directory")
	brief.BaseID = strings.TrimSpace(git(t, f.root, "rev-parse", "HEAD"))
	git(t, f.root, "switch", "-q", "main")
	planFails(t, brief, "already exists", "prepare")

	git(t, f.root, "switch", "-q", "release")
	link := filepath.Join(f.root, "spec directory")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(f.base, link); err != nil {
		t.Fatal(err)
	}
	commitPlanningFixture(t, f.root, "replace in-tree alias with escape", "spec directory")
	brief.BaseID = strings.TrimSpace(git(t, f.root, "rev-parse", "HEAD"))
	git(t, f.root, "switch", "-q", "main")
	planFails(t, brief, "escapes", "prepare")

	setPlanningVerification(t, f, "spec_dir = \".git/info\"\n")
	brief.BaseID = strings.TrimSpace(git(t, f.root, "rev-parse", "refs/heads/release"))
	planFails(t, brief, "Git metadata", "prepare")
}

type planningGitObservation struct {
	refs, index, objects string
}

func observePlanningGit(t *testing.T, job preparedPlan) planningGitObservation {
	t.Helper()
	return planningGitObservation{
		refs:    git(t, job.Checkout, "show-ref"),
		index:   contents(t, filepath.Join(job.Checkout, ".git", "index")),
		objects: git(t, job.Checkout, "cat-file", "--batch-all-objects", "--batch-check=%(objectname) %(objecttype)"),
	}
}

func TestPlanReviewAndSealExactBytes(t *testing.T) {
	f, brief := planningFixture(t, "")
	corrections, active := int64(1), int64(150)
	brief.Limits = planningLimits{&corrections, &active, ""}
	var job preparedPlan
	planSuccess(t, brief, &job, "prepare")
	var proposal, again reviewProposal
	writeDraft(t, job, "# First draft\r\n")
	beforeReview := observePlanningGit(t, job)
	planSuccess(t, nil, &proposal, "review", job.JobID)
	planSuccess(t, nil, &again, "review", job.JobID)
	if proposal != again || contents(t, proposal.Copy) != "# First draft\r\n" || within(job.Checkout, proposal.Copy) {
		t.Fatalf("invalid review copy: %+v", proposal)
	}
	if info, err := os.Stat(proposal.Copy); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("expected private review copy: %v %v", info, err)
	}
	if after := observePlanningGit(t, job); after != beforeReview {
		t.Fatal("review changed Git refs, index or object inventory")
	}
	assertAbsent(t, filepath.Join(job.directory(), handoffFile))
	revised := "# Revised draft\r\n\nStill literal.\r\n"
	writeDraft(t, job, revised)
	approval := reviewDraft(t, job)
	if after := observePlanningGit(t, job); after != beforeReview {
		t.Fatal("revision review changed Git refs, index or object inventory")
	}
	stale := approval
	stale.Binding = proposal.Binding
	planFails(t, stale, "differs from the approved", "seal", job.JobID)
	if contents(t, proposal.Copy) != "# First draft\r\n" {
		t.Fatal("review overwrote prior proposal")
	}

	var sealed, stored approvedPlan
	planSuccess(t, approval, &sealed, "seal", job.JobID)
	if err := readJSON(job.directory(), handoffFile, &stored); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(sealed, stored) || !reflect.DeepEqual(sealed.preparedPlan, job) ||
		!reflect.DeepEqual(sealed.Approval, approval) || sealed.Setup.Selection != "personal" ||
		!reflect.DeepEqual(sealed.Design, brief.Design) || !reflect.DeepEqual(sealed.Prerequisites, brief.Prerequisites) {
		t.Fatalf("wrong handoff: %+v", stored)
	}
	location := f.p.personal
	config := filepath.Join(location, "wranglr.toml")
	configDigest := fmt.Sprintf("%x", sha256.Sum256([]byte(contents(t, config))))
	if stored.Setup.Root != f.root || stored.Setup.Cookbook != location || stored.Setup.Boundary != "fixture remote" ||
		!slices.ContainsFunc(stored.Setup.Files, func(file fileIdentity) bool {
			return file.Path == "wranglr.toml" && file.Target == config && file.SHA256 == configDigest
		}) || stored.PublicationAuthorized || !slices.Equal(stored.RequiredChecks, []string{"go test ./..."}) ||
		stored.Limits.CorrectionsPerCategory == nil || *stored.Limits.CorrectionsPerCategory != 1 ||
		stored.Limits.ActiveSeconds == nil || *stored.Limits.ActiveSeconds != 150 {
		t.Fatalf("handoff lost verified setup or agreed allowances: %+v", stored)
	}
	if ref := git(t, job.Checkout, "symbolic-ref", "HEAD"); ref != "refs/heads/feat/spec\n" {
		t.Fatalf("unexpected sealed branch: %q", ref)
	}
	if got := git(t, job.Checkout, "rev-list", "--parents", "-n", "1", "HEAD"); got != sealed.CommitID+" "+job.BaseID+"\n" {
		t.Fatalf("unexpected parent or commit: %q", got)
	}
	if diff := git(t, job.Checkout, "diff-tree", "--no-commit-id", "-r", "--name-status", "HEAD"); diff != "A\t"+job.SpecPath+"\n" {
		t.Fatalf("unexpected commit diff: %q", diff)
	}
	wantDigest := fmt.Sprintf("%x", sha256.Sum256([]byte(revised)))
	if got := git(t, job.Checkout, "cat-file", "blob", sealed.CommitID+":"+job.SpecPath); got != revised || approval.Binding.SHA256 != wantDigest {
		t.Fatalf("commit blob differs from approved bytes: %q", got)
	}
	identity := "%an <%ae>%n%cn <%ce>"
	if got := git(t, job.Checkout, "log", "-1", "--format="+identity); got != "Fixture Author <author@example.invalid>\nFixture Committer <committer@example.invalid>\n" {
		t.Fatalf("unexpected commit identity: %q", got)
	}
	if status := git(t, job.Checkout, "status", "--porcelain=v1", "--ignored"); status != "" {
		t.Fatalf("sealed checkout is dirty: %q", status)
	}
	assertAbsent(t, filepath.Join(job.directory(), pendingSeal))

	beforeRepeat := observePlanningGit(t, job)
	recordPath := filepath.Join(job.directory(), handoffFile)
	originalHandoff := contents(t, recordPath)
	var repeated approvedPlan
	planSuccess(t, approval, &repeated, "seal", job.JobID)
	if !reflect.DeepEqual(sealed, repeated) || observePlanningGit(t, job) != beforeRepeat || contents(t, recordPath) != originalHandoff {
		t.Fatal("exact approval repeat changed the sealed result, Git state or handoff")
	}
	write(t, filepath.Join(job.Checkout, "unexpected.ignored"), "dirty after seal\n", 0600)
	planFails(t, approval, "unexpected checkout path", "seal", job.JobID)
	if contents(t, recordPath) != originalHandoff || observePlanningGit(t, job) != beforeRepeat {
		t.Fatal("repeat against a dirty checkout changed Git state or handoff")
	}
}

func TestPlanSealRejectsUnapprovedOrTamperedProposal(t *testing.T) {
	job, _ := preparedFixture(t, "")
	writeDraft(t, job, "# Draft\n")
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("# Draft\n")))
	zero, seconds := int64(0), int64(3)
	binding := proposalBinding{"", job.JobID, job.SpecPath, job.BaseID, digest, ""}
	approval := planningApproval{Binding: binding, Decision: "owner ok", Consumption: planningConsumption{&zero, &seconds}}
	planFails(t, approval, "read approved review copy", "seal", job.JobID)
	var proposal reviewProposal
	planSuccess(t, nil, &proposal, "review", job.JobID)
	if binding != proposal.Binding {
		t.Fatalf("review binding = %+v, want %+v", proposal.Binding, binding)
	}
	overCorrections, overSeconds := int64(3), int64(14401)
	cases := []struct {
		name, diagnostic string
		change           func(*planningApproval)
	}{
		{"wrong job", "binding", func(a *planningApproval) { a.Binding.JobID = "plan-34" }},
		{"wrong path", "binding", func(a *planningApproval) { a.Binding.SpecPath = "elsewhere.md" }},
		{"wrong base", "binding", func(a *planningApproval) { a.Binding.BaseID = strings.Repeat("f", 40) }},
		{"missing digest", "binding", func(a *planningApproval) { a.Binding.SHA256 = "" }},
		{"unknown digest", "review copy", func(a *planningApproval) { a.Binding.SHA256 = strings.Repeat("f", 64) }},
		{"no decision", "decision reference", func(a *planningApproval) { a.Decision = "" }},
		{"unknown consumption", "known nonnegative", func(a *planningApproval) { a.Consumption = planningConsumption{} }},
		{"too many corrections", "exceeds", func(a *planningApproval) { a.Consumption.Corrections = &overCorrections }},
		{"too much active time", "exceeds", func(a *planningApproval) { a.Consumption.ActiveSeconds = &overSeconds }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bad := approval
			tc.change(&bad)
			planFails(t, bad, tc.diagnostic, "seal", job.JobID)
		})
	}
	write(t, proposal.Copy, "# Tampered copy\n", 0600)
	planFails(t, nil, "existing review copy differs", "review", job.JobID)
	planFails(t, approval, "does not match the approved digest", "seal", job.JobID)
	if tip := git(t, job.Checkout, "rev-parse", "HEAD"); tip != job.BaseID+"\n" {
		t.Fatalf("unapproved seal advanced HEAD: %q", tip)
	}
	assertAbsent(t, filepath.Join(job.directory(), handoffFile))
	assertAbsent(t, filepath.Join(job.directory(), pendingSeal))
}

func TestPlanChecksCheckoutBeforeReviewAndSeal(t *testing.T) {
	f, brief := planningFixture(t, "")
	cases := []struct {
		name, diagnostic string
		change           func(*testing.T, preparedPlan)
	}{
		{"ignored artifact", "including ignored files", func(t *testing.T, p preparedPlan) {
			write(t, filepath.Join(p.Checkout, "local.ignored"), "artifact", 0600)
		}},
		{"unrelated directory", "unexpected checkout path", func(t *testing.T, p preparedPlan) {
			mkdir(t, filepath.Join(p.Checkout, "empty.ignored"))
		}},
		{"nested Git metadata", "unexpected checkout path", func(t *testing.T, p preparedPlan) {
			mkdir(t, filepath.Join(p.Checkout, filepath.Dir(p.SpecPath), ".git"))
		}},
		{"unrelated untracked", "including ignored files", func(t *testing.T, p preparedPlan) {
			write(t, filepath.Join(p.Checkout, "another.md"), "untracked", 0600)
		}},
		{"unrelated tracked", "changes to tracked", func(t *testing.T, p preparedPlan) {
			write(t, filepath.Join(p.Checkout, "tracked"), "tracked delta", 0600)
		}},
		{"staged spec", "index differs", func(t *testing.T, p preparedPlan) {
			git(t, p.Checkout, "add", "--", p.SpecPath)
		}},
		{"intent to re-add tracked empty file", "index differs", func(t *testing.T, p preparedPlan) {
			git(t, p.Checkout, "rm", "--cached", "empty")
			git(t, p.Checkout, "add", "--intent-to-add", "empty")
		}},
		{"assume unchanged", "index differs", func(t *testing.T, p preparedPlan) {
			git(t, p.Checkout, "update-index", "--assume-unchanged", "tracked")
			write(t, filepath.Join(p.Checkout, "tracked"), "hidden change", 0600)
		}},
		{"changed topic", "recorded topic", func(t *testing.T, p preparedPlan) {
			git(t, p.Checkout, "switch", "-qc", "other")
		}},
		{"symbolic topic", "direct ref", func(t *testing.T, p preparedPlan) {
			git(t, p.Checkout, "branch", "other")
			git(t, p.Checkout, "symbolic-ref", p.branchRef(), "refs/heads/other")
		}},
		{"advanced topic", "preserve Git and job state", func(t *testing.T, p preparedPlan) {
			git(t, p.Checkout, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
				"commit", "-qm", "unexpected", "--allow-empty")
		}},
		{"parent escape after prepare", "escapes", func(t *testing.T, p preparedPlan) {
			parent := filepath.Dir(filepath.Join(p.Checkout, p.SpecPath))
			if err := os.Rename(parent, filepath.Join(f.base, "moved specs")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(f.base, "moved specs"), parent); err != nil {
				t.Fatal(err)
			}
		}},
		{"symlink leaf", "regular file", func(t *testing.T, p preparedPlan) {
			path := filepath.Join(p.Checkout, p.SpecPath)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(p.Checkout, "tracked"), path); err != nil {
				t.Fatal(err)
			}
		}},
		{"redirected Git objects", "metadata must be independent", func(t *testing.T, p preparedPlan) {
			redirectPlanningMetadata(t, p, "objects")
		}},
		{"redirected nested topic ref", "metadata must be independent", func(t *testing.T, p preparedPlan) {
			redirectPlanningMetadata(t, p, "refs/heads/feat")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var job preparedPlan
			planSuccess(t, brief, &job, "prepare")
			writeDraft(t, job, "# Draft before tampering\n")
			approval := reviewDraft(t, job)
			tc.change(t, job)
			tip := git(t, job.Checkout, "rev-parse", "HEAD")
			planFails(t, nil, tc.diagnostic, "review", job.JobID)
			planFails(t, approval, tc.diagnostic, "seal", job.JobID)
			if after := git(t, job.Checkout, "rev-parse", "HEAD"); after != tip {
				t.Fatalf("failed seal altered HEAD: before %q after %q", tip, after)
			}
			assertAbsent(t, filepath.Join(job.directory(), handoffFile))
		})
	}
}

func redirectPlanningMetadata(t *testing.T, job preparedPlan, relative string) {
	t.Helper()
	path := filepath.Join(job.Checkout, ".git", relative)
	outside := filepath.Join(t.TempDir(), "external")
	if err := os.Rename(path, outside); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, path); err != nil {
		t.Fatal(err)
	}
}

func installPlanGitShim(t *testing.T, body string) {
	t.Helper()
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	shim := "#!/bin/sh\nfixture_git=" + shellArg(gitPath) + "\n" + body + "\nexec \"$fixture_git\" \"$@\"\n"
	write(t, filepath.Join(bin, "git"), shim, 0700)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func interceptPlanCAS(t *testing.T, body string) {
	t.Helper()
	installPlanGitShim(t, `
fixture_update=no
for fixture_arg do
  if [ "$fixture_arg" = update-ref ]; then
    fixture_update=yes
  elif [ "$fixture_update" = yes ] && [ "$fixture_arg" = --stdin ]; then
`+body+`
    break
  fi
done`)
}

func TestPlanSealRejectsADifferentTipIntroducedDuringCAS(t *testing.T) {
	job, _ := preparedFixture(t, "")
	writeDraft(t, job, "# Approved draft\n")
	approval := reviewDraft(t, job)
	newTip := strings.TrimSpace(git(t, job.Checkout, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
		"commit-tree", job.BaseID+"^{tree}", "-p", job.BaseID, "-m", "concurrent unrelated tip"))
	interceptPlanCAS(t, `    "$fixture_git" update-ref `+shellArg(job.branchRef())+" "+shellArg(newTip)+` || exit $?`)
	planFails(t, approval, "conditionally update topic branch", "seal", job.JobID)
	if tip := git(t, job.Checkout, "rev-parse", "HEAD"); tip != newTip+"\n" {
		t.Fatalf("aborted seal lost concurrent tip: %q", tip)
	}
	assertAbsent(t, filepath.Join(job.directory(), handoffFile))
	planFails(t, approval, pendingSeal, "seal", job.JobID)
}

func TestPlanSealRejectsASymbolicTopicIntroducedDuringCAS(t *testing.T) {
	job, _ := preparedFixture(t, "")
	writeDraft(t, job, "# Approved draft\n")
	approval := reviewDraft(t, job)
	git(t, job.Checkout, "branch", "other")
	interceptPlanCAS(t, `    "$fixture_git" symbolic-ref `+shellArg(job.branchRef())+` refs/heads/other || exit $?`)
	planFails(t, approval, "recorded topic branch must be a direct ref", "seal", job.JobID)
	if ref := git(t, job.Checkout, "symbolic-ref", "--no-recurse", job.branchRef()); ref != "refs/heads/other\n" {
		t.Fatalf("aborted seal replaced the symbolic topic: %q", ref)
	}
	if tip := git(t, job.Checkout, "rev-parse", "refs/heads/other"); tip != job.BaseID+"\n" {
		t.Fatalf("aborted seal updated the other branch: %q", tip)
	}
	assertAbsent(t, filepath.Join(job.directory(), handoffFile))
	planFails(t, approval, pendingSeal, "seal", job.JobID)
}

func TestPlanSealPreventsConcurrentStaging(t *testing.T) {
	job, _ := preparedFixture(t, "")
	writeDraft(t, job, "# Approved draft\n")
	approval := reviewDraft(t, job)
	sentinel := filepath.Join(job.directory(), "index-lock-checked")
	interceptPlanCAS(t, `
    printf 'unrelated content\n' > concurrent
    if fixture_error=$("$fixture_git" add concurrent 2>&1); then
      exit 97
    fi
    case "$fixture_error" in
      *index.lock*) ;;
      *) printf '%s\n' "$fixture_error" >&2; exit 96 ;;
    esac
    rm concurrent
    printf 'staging rejected\n' > `+shellArg(sentinel))
	planSuccess(t, approval, nil, "seal", job.JobID)
	if got := contents(t, sentinel); got != "staging rejected\n" {
		t.Fatalf("expected external Git to try staging while sealing: %q", got)
	}
}

func TestPlanSealStopsAfterAnAmbiguousRefUpdate(t *testing.T) {
	_, brief := planningFixture(t, "")
	brief.DraftIntent = fixtureDraftIntent(brief)
	var job preparedPlan
	planSuccess(t, brief, &job, "prepare")
	writeDraft(t, job, "# Approved draft\n")
	approval := reviewDraft(t, job)
	interceptPlanCAS(t, `
    "$fixture_git" "$@" || exit $?
    exit 98
`)
	planFails(t, approval, "seal interrupted", "seal", job.JobID)
	var pending approvedPlan
	if err := readJSON(job.directory(), pendingSeal, &pending); err != nil {
		t.Fatal(err)
	}
	assertAbsent(t, filepath.Join(job.directory(), handoffFile))
	if !reflect.DeepEqual(pending.Approval, approval) || !reflect.DeepEqual(pending.preparedPlan, job) {
		t.Fatalf("interrupted seal lost the exact approval: %+v", pending)
	}
	if _, err := readSealedJob(job.directory()); err == nil || !strings.Contains(err.Error(), "seal is incomplete") {
		t.Fatalf("interrupted combined approval was readable as sealed: %v", err)
	}
	planFails(t, approval, pendingSeal, "seal", job.JobID)
	if tip := git(t, job.Checkout, "rev-parse", "HEAD"); tip != pending.CommitID+"\n" || pending.CommitID == job.BaseID {
		t.Fatalf("expected to preserve the actual advanced ref: %q vs %+v", tip, pending)
	}
	if staged := git(t, job.Checkout, "diff", "--cached", "--name-status", job.BaseID); staged != "" {
		t.Fatalf("expected to preserve the original index: %q", staged)
	}
}

func TestPlanSealPreservesAnUnmatchedCommit(t *testing.T) {
	job, _ := preparedFixture(t, "")
	writeDraft(t, job, "# Approved draft\n")
	approval := reviewDraft(t, job)
	var sealed approvedPlan
	planSuccess(t, approval, &sealed, "seal", job.JobID)
	altered := approval
	altered.Decision = "different owner decision"
	planFails(t, altered, "inconsistent", "seal", job.JobID)

	dir := job.directory()
	if err := os.Rename(filepath.Join(dir, handoffFile), filepath.Join(dir, pendingSeal)); err != nil {
		t.Fatal(err)
	}
	planFails(t, approval, pendingSeal, "seal", job.JobID)
	assertAbsent(t, filepath.Join(dir, handoffFile))
	if err := os.Rename(filepath.Join(dir, pendingSeal), filepath.Join(dir, "retained-evidence.json")); err != nil {
		t.Fatal(err)
	}
	planFails(t, approval, "preserve Git and job state", "seal", job.JobID)
	assertAbsent(t, filepath.Join(dir, handoffFile))
	if got := git(t, job.Checkout, "rev-parse", "HEAD"); got != sealed.CommitID+"\n" {
		t.Fatalf("unmatched commit changed: %q", got)
	}
}
