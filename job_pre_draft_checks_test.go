package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Exercise real bundle creation, disposable checkout, pre/postflight and
// stream receipts without an image. The process stand-in only records Git.
func TestPrivateCandidateChecks(t *testing.T) {
	ctx := t.Context()
	dir := canonicalTempDir(t)
	g := composeGuestRun{dir: dir, action: "check", in: filepath.Join(dir, "in"), out: filepath.Join(dir, "out"), authSource: filepath.Join(dir, "absent"), chown: func(string, int) error { return nil }}
	for _, path := range []string{g.in, g.out, g.private(), g.checkout()} {
		fixtureOK(os.Mkdir(path, 0700))
	}
	git(t, g.checkout(), "init", "-q", "-b", "topic")
	const spec = "docs/specs/approved #%.md"
	fixtureOK(os.MkdirAll(filepath.Dir(filepath.Join(g.checkout(), spec)), 0700))
	write(t, filepath.Join(g.checkout(), spec), "proposal", 0700)
	commitPlanningFixture(t, g.checkout(), "approval", ".")
	start := strings.TrimSpace(git(t, g.checkout(), "rev-parse", "HEAD"))
	write(t, filepath.Join(g.checkout(), "file"), "final", 0600)
	commitPlanningFixture(t, g.checkout(), "candidate", ".")
	c := strings.TrimSpace(git(t, g.checkout(), "rev-parse", "HEAD"))
	id := planningIdentity{"Fixture", "fixture@example.invalid", "Fixture", "fixture@example.invalid"}
	fixtureOK(composeConfigureGit(ctx, g.checkout(), &id))
	g.req.Version = jobAgreement
	g.req.Job = jobRequest{Mode: "implement", Attempt: 1, jobBinding: jobBinding{Start: start, Commit: start, Branch: "topic", SpecPath: spec, SpecSHA256: digestBytes([]byte("proposal"))}, Implementation: &implementationDispatch{Head: c, Context: &implementationContext{}}}
	g.state = composeGuestState{Identity: &id, Candidate: c, Implementation: &implementationPrepared{}, GitConfig: digestBytes([]byte(contents(t, filepath.Join(g.checkout(), ".git", "config"))))}
	g.state.SpecEntry = fixtureValue(composeSpecEntry(ctx, g.checkout(), g.req.Job.jobBinding, start))
	root := fixtureValue(os.OpenRoot(g.out))
	defer root.Close()
	g.process = func(ctx context.Context, cmd *exec.Cmd, out, stdout, stderr string) (composeNativeStatus, error) {
		if cmd.SysProcAttr.Credential.Uid != composeCheckUID || cmd.Dir == g.checkout() || !reflect.DeepEqual(cmd.Args, g.req.Check.Argv) {
			t.Fatal("wrong checker boundary")
		}
		head := strings.TrimSpace(git(t, cmd.Dir, "rev-parse", "HEAD"))
		if head != c || git(t, cmd.Dir, "rev-parse", "--is-shallow-repository") != "false\n" || git(t, cmd.Dir, "show", head+"^:"+spec) != "proposal" {
			t.Fatal("missing exact history")
		}
		if contents(t, filepath.Join(cmd.Dir, spec)) != "proposal" {
			t.Fatal("candidate lost its approved spec")
		}
		write(t, filepath.Join(out, stdout), head, 0600)
		write(t, filepath.Join(out, stderr), "", 0600)
		return composeNativeStatus{Status: "exit", Exit: new(int(0)), Elapsed: 1}, nil
	}
	for i, def := range repairCheckPlan {
		g.req.Check, g.req.Position, g.req.BudgetMS = def, i, 5000
		fixtureOK(g.check(ctx))
		var check composeCheckTransfer
		fixtureOK(readJSON(g.out, "check.json", &check))
		fixtureOK(os.Remove(filepath.Join(g.out, "check.json")))
		r := check.Receipt
		if r.Revision != c || !r.InputsVerified || r.Name != def.Name || !reflect.DeepEqual(r.Argv, def.Argv) || fixtureValue(verifyImplementationCheck(ctx, root, i, def, r)) != "passed" {
			t.Fatal("wrong candidate check receipt")
		}
		r.Stdout.SHA256 = ""
		if _, err := verifyImplementationCheck(ctx, root, i, def, r); err == nil {
			t.Fatal("accepted stale candidate stream")
		}
	}
	if strings.TrimSpace(git(t, g.checkout(), "rev-parse", "HEAD")) != c {
		t.Fatal("writer moved")
	}
	g.state.StagesSHA256 = digestBytes([]byte("staged"))
	g.req.Job.Implementation.StagesSHA256 = g.state.StagesSHA256
	g.state.Prepared.jobBinding = g.req.Job.jobBinding
	g.process = func(context.Context, *exec.Cmd, string, string, string) (composeNativeStatus, error) {
		t.Fatal("unverified comparison reached checker")
		return composeNativeStatus{}, nil
	}
	g.req.Job.Start = c
	if err := g.check(ctx); err == nil || !strings.Contains(err.Error(), "approval changed") {
		t.Fatalf("substituted comparison: %v", err)
	}
	g.req.Job.Start = strings.Repeat("a", len(start))
	g.state.Prepared.jobBinding = g.req.Job.jobBinding
	if err := g.check(ctx); err == nil || !strings.Contains(err.Error(), "comparison history") {
		t.Fatalf("missing comparison: %v", err)
	}
}

func TestPrivateCandidatePlan(t *testing.T) {
	cfg := cookbookConfig{Version: jobAgreement, Implementation: new(true), ImplementationReviews: true, Runner: composeRunner}
	cfg.ImplementationChecks = repairCheckPlan
	p := preparedPlan{planningBrief: planningBrief{RequiredChecks: repairCheckNames}}
	fixtureOK(p.preDraftChecks(cfg, repairCheckPlan))
	if p.preDraftChecks(cfg, repairCheckPlan[3:]) == nil {
		t.Fatal("accepted partial plan")
	}
	changed := append([]implementationCheck(nil), repairCheckPlan...)
	changed[0], changed[1] = changed[1], changed[0]
	if p.preDraftChecks(cfg, changed) == nil {
		t.Fatal("accepted reordered checks")
	}
	copy(changed, repairCheckPlan)
	changed[0].FailureExits = []int{1}
	if p.preDraftChecks(cfg, changed) == nil {
		t.Fatal("accepted changed failure exits")
	}
	changed[0] = repairCheckPlan[0]
	changed[0].Argv = []string{"changed"}
	if p.preDraftChecks(cfg, changed) == nil {
		t.Fatal("accepted changed argv")
	}
}
