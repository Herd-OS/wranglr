package main

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type leadCIObservation struct {
	Workflow     string              `json:"workflow"`
	WorkflowID   int                 `json:"workflow_id"`
	App          string              `json:"app"`
	Event        string              `json:"event"`
	RepositoryID int                 `json:"repository_id"`
	Suite        int                 `json:"suite"`
	Run          int                 `json:"run"`
	Attempt      int                 `json:"attempt"`
	AfterAttempt int                 `json:"after_attempt"`
	Source       string              `json:"source"`
	RunPRs       []leadCIAssociation `json:"run_pull_requests"`
	SuitePRs     []leadCIAssociation `json:"suite_pull_requests"`
	Named        []string            `json:"named,omitempty"`
	Required     []string            `json:"required"`
	Gates        []leadCIGate        `json:"gates"`
}

type leadCIAssociation struct {
	Number         int    `json:"number"`
	BaseRepository int    `json:"base_repository"`
	HeadRepository int    `json:"head_repository"`
	BaseRef        string `json:"base_ref"`
	HeadRef        string `json:"head_ref"`
	Base           string `json:"base"`
	Head           string `json:"head"`
}

type leadCIGate struct {
	AttemptJob   int `json:"attempt_job"`
	CheckoutStep struct {
		Job     int    `json:"job"`
		Attempt int    `json:"attempt"`
		Pin     string `json:"pin"`
		Output  string `json:"output"`
	} `json:"checkout_step"`
	Name       string `json:"name"`
	RollupJob  int    `json:"rollup_job"`
	Job        int    `json:"job"`
	Check      int    `json:"check"`
	JobCheck   int    `json:"job_check"`
	Suite      int    `json:"suite"`
	Run        int    `json:"run"`
	Attempt    int    `json:"attempt"`
	Source     string `json:"source"`
	Checkout   string `json:"checkout"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	Step       string `json:"step,omitempty"`
	Diagnostic string `json:"diagnostic,omitempty"`
}

// The transcript models structured evidence for the Lead's manual workflow.
// Git object and remote-ref observations come from disposable local stores.
func fixtureDraftAt(t *testing.T, f leadDeliveryFixture, base, head string, pr leadTranscriptPR) bool {
	t.Helper()
	return fixturePRAt(t, f, base, head, pr, true)
}

func fixturePRAt(t *testing.T, f leadDeliveryFixture, base, head string, pr leadTranscriptPR, draft bool) bool {
	t.Helper()
	ref := "refs/heads/topic"
	got := fixtureValue((planningGit{dir: f.store}).input("", []string{"GIT_ALLOW_PROTOCOL=file"},
		"ls-remote", "--refs", f.remote, "refs/heads/main", ref))
	return pr.Draft == draft && pr.Number == 17 && pr.URL == "https://"+fixtureGitHubRepo+"/pull/17" &&
		pr.Base == base && pr.Head == head && pr.BaseRef == "refs/heads/main" && pr.HeadRef == ref &&
		pr.BaseRepository == fixtureGitHubRepo && pr.HeadRepository == fixtureGitHubRepo &&
		got == f.oid[base]+"\trefs/heads/main\n"+f.oid[head]+"\t"+ref+"\n"
}

func observeFixtureCI(t *testing.T, f leadDeliveryFixture, base, head string, before, after leadTranscriptPR, ci leadCIObservation) string {
	t.Helper()
	return observeFixtureCIAtState(t, f, base, head, before, after, ci, true)
}

func observeFixtureCIAtState(t *testing.T, f leadDeliveryFixture, base, head string, before, after leadTranscriptPR, ci leadCIObservation, draft bool) string {
	t.Helper()
	if before != after || !fixturePRAt(t, f, base, head, before, draft) || bareTopic(t, f.store) != f.oid[head] {
		return "changed"
	}
	return fixtureCheckEvidence(t, f, base, head, before, ci, 99)
}

func fixtureCheckEvidence(t *testing.T, f leadDeliveryFixture, base, head string, before leadTranscriptPR, ci leadCIObservation, repository int) string {
	t.Helper()
	if ci.Required == nil || ci.RunPRs == nil || ci.SuitePRs == nil || ci.Workflow != ".github/workflows/checks.yml" || ci.WorkflowID != 9 || ci.App != "github-actions" ||
		ci.Event != "pull_request" || ci.RepositoryID != repository || ci.Source != head || ci.Suite <= 0 || ci.Run <= 0 ||
		ci.Attempt <= 0 || ci.Attempt != ci.AfterAttempt {
		return "unbound"
	}
	for _, surface := range [][]leadCIAssociation{ci.RunPRs, ci.SuitePRs} {
		for _, pr := range surface {
			if pr != (leadCIAssociation{before.Number, ci.RepositoryID, ci.RepositoryID, before.BaseRef, before.HeadRef, base, head}) {
				return "unbound"
			}
		}
	}

	gates := []string{"go (ubuntu-latest)", "go (macos-latest)", "plugin-check"}
	for _, group := range [][]string{ci.Named, ci.Required} {
		inventory := map[string]bool{}
		for _, required := range group {
			if !nonblank(required) || inventory[required] {
				return "unbound"
			}
			inventory[required] = true
			if !slices.Contains(gates, required) {
				if !slices.ContainsFunc(ci.Gates, func(g leadCIGate) bool { return g.Name == required }) {
					return "unbound required gate"
				}
				gates = append(gates, required)
			}
		}
	}
	seen := make(map[string]bool)
	jobs, checks := make(map[int]bool), make(map[int]bool)
	var revision string
	var pending, defect, infrastructure bool
	for _, gate := range ci.Gates {
		if !slices.Contains(gates, gate.Name) || seen[gate.Name] || jobs[gate.Job] || checks[gate.Check] ||
			gate.Job <= 0 || gate.AttemptJob != gate.Job || gate.RollupJob != gate.Job || gate.Check <= 0 || gate.JobCheck != gate.Check ||
			gate.Suite != ci.Suite || gate.Run != ci.Run || gate.Attempt != ci.Attempt || gate.Source != head {
			return "unbound"
		}
		seen[gate.Name], jobs[gate.Job], checks[gate.Check] = true, true, true
		if gate.Status != "completed" {
			switch gate.Status {
			case "queued", "in_progress":
				pending = true
			default:
				infrastructure = true
			}
			continue
		}
		if gate.Checkout == "" && gate.Conclusion != "success" && gate.Step == "setup" {
			infrastructure = true
			continue
		}
		step := gate.CheckoutStep
		if step.Job != gate.Job || step.Attempt != ci.Attempt || step.Pin != "1af3b93b6815bc44a9784bd300feb67ff0d1eeb3" || step.Output != gate.Checkout || gate.Checkout == "" || f.oid[gate.Checkout] == "" {
			return "unbound"
		}
		if gate.Checkout != head {
			if gate.Checkout == base || revision != "" && revision != gate.Checkout || strings.HasPrefix(gate.Name, "release-candidate (") {
				return "unbound"
			}
			revision = gate.Checkout
		}
		switch gate.Conclusion {
		case "success":
		case "failure":
			if gate.Step == "project check" && gate.Diagnostic != "" {
				defect = true
			} else {
				infrastructure = true
			}
		default:
			infrastructure = true
		}
	}
	if revision != "" {
		merge := f.oid[revision]
		if got := leadFixtureGit(t, f.store, "rev-list", "--parents", "-n", "1", merge); got != merge+" "+f.oid[base]+" "+f.oid[head]+"\n" {
			return "unbound"
		}
	}
	switch {
	case infrastructure:
		return "infrastructure"
	case pending || len(seen) != len(gates):
		return "pending"
	case defect:
		return "actionable"
	default:
		return "passed"
	}
}

func addReleaseGate(c *leadCIObservation, checkout string) {
	g := c.Gates[0]
	g.Name = "release-candidate (ubuntu-latest, linux_amd64)"
	g.Job, g.RollupJob, g.Check, g.JobCheck = 91001, 91001, 92001, 92001
	g.AttemptJob, g.CheckoutStep.Job = g.Job, g.Job
	g.Checkout, g.CheckoutStep.Output = checkout, checkout
	c.Required = append(slices.Clone(c.Required), g.Name)
	c.Gates = append(c.Gates, g)
}

func TestLeadFinalHeadTranscript(t *testing.T) {
	var transcript map[string][]leadTranscriptEvent
	fixtureOK(decodeJobJSON([]byte(contents(t, "testdata/lead-delivery-transcript.json")), &transcript))
	t.Run("cleanup base remains current", func(t *testing.T) {
		f, pr := forwardLeadDelivery(t, transcript["preauthorized findings"], "cleanup base current")
		if f.oid["L"] != "" || !fixtureDraftAt(t, f, "T", "F", pr) {
			t.Fatal("missing draft at the confirmed cleanup base")
		}
		handoffs := 0
		checkForwardRuns(t, *transcript["final head"][0].CI, f.remote, f.oid, pr, 99, func(live, state string) bool {
			if state != "passed" || live != "T" || !fixtureDraftAt(t, f, live, "F", pr) || bareTopic(t, f.store) != f.oid["F"] {
				return false
			}
			handoffs++
			return true
		})
		if handoffs != 1 {
			t.Fatalf("expected one handoff at the confirmed cleanup base, got %d", handoffs)
		}
	})
	t.Run("queued during first delivery", func(t *testing.T) {
		f, pr := forwardLeadDelivery(t, transcript["preauthorized findings"], "forward")
		if !fixtureDraftAt(t, f, "L", "F", pr) {
			t.Fatal("missing live draft")
		}
		checkForwardRuns(t, *transcript["final head"][0].CI, f.remote, f.oid, pr, 99, func(live, state string) bool {
			return state == "passed" && fixtureDraftAt(t, f, live, "F", pr) && bareTopic(t, f.store) == f.oid["F"]
		})
	})
	f := newLeadDeliveryFixture(t, false)
	published := transcript["published"]
	if _, blocker := replayLeadDeliveryTranscript(t, f, published, true); blocker != "" {
		t.Fatal(blocker)
	}
	before := *published[len(published)-2].PR
	identity := planningIdentity{"Fixture Lead", "lead@fixture.invalid", "Fixture Lead", "lead@fixture.invalid"}
	g := planningGit{dir: f.store}
	makeCommit := func(repo planningGit, message, tree string, parents ...string) string {
		args := []string{"commit-tree", strings.TrimSpace(tree), "-m", message}
		for _, parent := range parents {
			args = append(args, "-p", parent)
		}
		return strings.TrimSpace(fixtureValue(repo.input("", identity.environment(), args...)))
	}
	tree := func(repo planningGit, name string) string {
		return fixtureValue(repo.output("rev-parse", f.oid[name]+"^{tree}"))
	}
	f.oid["M"] = makeCommit(g, "Synthetic merge", tree(g, "F"), f.oid["B"], f.oid["F"])
	f.oid["wrong merge"] = makeCommit(g, "Synthetic merge with wrong parents", tree(g, "F"), f.oid["F"], f.oid["B"])
	rows := transcript["final head"]
	if len(rows) != 3 || rows[0].CI == nil || rows[1].CI == nil || rows[2].CI == nil {
		t.Fatal("transcript missing final-head observations")
	}
	passing := *rows[0].CI
	for _, tc := range []struct {
		name, want string
		edit       func(*leadCIObservation, *leadTranscriptPR)
	}{
		{"complete empty associations", "passed", func(*leadCIObservation, *leadTranscriptPR) {}},
		{"direct source", "passed", func(c *leadCIObservation, _ *leadTranscriptPR) {
			for i := range c.Gates {
				c.Gates[i].Checkout, c.Gates[i].CheckoutStep.Output = "F", "F"
			}
		}},
		{"same run release candidate", "passed", func(c *leadCIObservation, _ *leadTranscriptPR) { addReleaseGate(c, "F") }},
		{"release checkout contradicts workflow", "unbound", func(c *leadCIObservation, _ *leadTranscriptPR) { addReleaseGate(c, "M") }},
		{"predecessor as merge", "unbound", func(c *leadCIObservation, _ *leadTranscriptPR) {
			for i := range c.Gates {
				c.Gates[i].Checkout, c.Gates[i].CheckoutStep.Output = "C", "C"
			}
		}},
		{"missing named", "unbound required gate", func(c *leadCIObservation, _ *leadTranscriptPR) { c.Named = []string{"security"} }},
		{"changed workflow", "unbound", func(c *leadCIObservation, _ *leadTranscriptPR) { c.WorkflowID++ }},
		{"duplicate gate", "unbound", func(c *leadCIObservation, _ *leadTranscriptPR) { c.Gates = append(c.Gates, c.Gates[0]) }},
		{"missing attempt membership", "unbound", func(c *leadCIObservation, _ *leadTranscriptPR) { c.Gates[1].AttemptJob = 0 }},
		{"another job checkout", "unbound", func(c *leadCIObservation, _ *leadTranscriptPR) { c.Gates[1].CheckoutStep.Job++ }},
		{"another attempt checkout", "unbound", func(c *leadCIObservation, _ *leadTranscriptPR) { c.Gates[1].CheckoutStep.Attempt++ }},
		{"contradictory checkout", "unbound", func(c *leadCIObservation, _ *leadTranscriptPR) { c.Gates[1].CheckoutStep.Output = "F" }},
		{"wrong checkout pin", "unbound", func(c *leadCIObservation, _ *leadTranscriptPR) { c.Gates[1].CheckoutStep.Pin = "unapproved" }},
		{"wrong suite", "unbound", func(c *leadCIObservation, _ *leadTranscriptPR) { c.Gates[1].Suite++ }},
		{"wrong run", "unbound", func(c *leadCIObservation, _ *leadTranscriptPR) { c.Gates[1].Run++ }},
		{"wrong rollup", "unbound", func(c *leadCIObservation, _ *leadTranscriptPR) { c.Gates[1].RollupJob++ }},
		{"pending", "pending", func(c *leadCIObservation, _ *leadTranscriptPR) { c.Gates[0].Status = "queued" }},
		{"missing", "pending", func(c *leadCIObservation, _ *leadTranscriptPR) { c.Gates = c.Gates[:2] }},
		{"no checkout evidence", "unbound", func(c *leadCIObservation, _ *leadTranscriptPR) { c.Gates[0].Checkout = "" }},
		{"unbound required gate", "unbound required gate", func(c *leadCIObservation, _ *leadTranscriptPR) { c.Required = []string{"another gate"} }},
		{"attempt movement", "unbound", func(c *leadCIObservation, _ *leadTranscriptPR) { c.AfterAttempt++ }},
		{"old job attempt", "unbound", func(c *leadCIObservation, _ *leadTranscriptPR) { c.Gates[2].Attempt-- }},
		{"wrong head", "unbound", func(c *leadCIObservation, _ *leadTranscriptPR) { c.Gates[2].Source = "C" }},
		{"wrong parents", "unbound", func(c *leadCIObservation, _ *leadTranscriptPR) {
			for i := range c.Gates {
				c.Gates[i].Checkout, c.Gates[i].CheckoutStep.Output = "wrong merge", "wrong merge"
			}
		}},
		{"contradictory suite association", "unbound", func(c *leadCIObservation, p *leadTranscriptPR) {
			c.SuitePRs = []leadCIAssociation{{p.Number, 99, 99, p.BaseRef, p.HeadRef, p.Base, "C"}}
		}},
		{"contradictory run association", "unbound", func(c *leadCIObservation, p *leadTranscriptPR) {
			c.RunPRs = []leadCIAssociation{{p.Number, 98, 99, p.BaseRef, p.HeadRef, p.Base, p.Head}}
		}},
		{"unrelated check run", "unbound", func(c *leadCIObservation, _ *leadTranscriptPR) { c.Gates[2].JobCheck++ }},
		{"changed draft", "changed", func(_ *leadCIObservation, p *leadTranscriptPR) { p.Draft = false }},
		{"changed ref", "changed", func(_ *leadCIObservation, p *leadTranscriptPR) { p.HeadRef = "refs/heads/other" }},
		{"infrastructure", "infrastructure", func(c *leadCIObservation, _ *leadTranscriptPR) {
			c.Gates[0].Conclusion, c.Gates[0].Step, c.Gates[0].Checkout = "failure", "setup", ""
		}},
		{"failure without diagnosis", "infrastructure", func(c *leadCIObservation, _ *leadTranscriptPR) { c.Gates[0].Conclusion = "failure" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ci, after := passing, before
			ci.Gates = slices.Clone(ci.Gates)
			tc.edit(&ci, &after)
			if got := observeFixtureCI(t, f, "B", "F", before, after, ci); got != tc.want {
				t.Fatalf("disposition %q, want %q", got, tc.want)
			}
		})
	}

	if got := observeFixtureCI(t, f, "B", "F", before, before, *rows[1].CI); got != "actionable" {
		t.Fatalf("bound diagnostic not actionable: %s", got)
	}
	mixed := *rows[1].CI
	mixed.Gates = slices.Clone(mixed.Gates)
	mixed.Gates[1].Status = "in_progress"
	if got := observeFixtureCI(t, f, "B", "F", before, before, mixed); got != "pending" {
		t.Fatalf("project failure bypassed a pending gate: %s", got)
	}
	reserve := func(rec repairRecord, original approvedPlan, pr leadTranscriptPR, effect func()) bool {
		if observeFixtureCI(t, f, "B", "F", before, pr, *rows[1].CI) != "actionable" || rec.check(original) != nil {
			return false
		}
		effect()
		return true
	}
	cap, time, zero := int64(1), int64(20), int64(0)
	original := approvedPlan{preparedPlan: preparedPlan{planningBrief: planningBrief{PublicationAuthorized: true,
		BaseID: f.oid["B"], Limits: planningLimits{&cap, &time, ""}}},
		Approval: planningApproval{Consumption: planningConsumption{&zero, &zero}}}
	rec := repairRecord{1, handoffDigest(original), fixtureGitHubRepo, 99, 17, "node", before.URL, "grant",
		[]repairAttempt{{repairIntent: repairIntent{ID: strings.Repeat("a", 64), repairTrigger: repairTrigger{f.oid["F"], f.oid["B"], "ci"},
			Decision: "exact approval", Evidence: "bound failure", Carried: original.Approval.Consumption,
			ValidationRemaining: &zero, ReviewRemaining: &zero}}}}
	t.Run("exhausted budget", func(t *testing.T) {
		exhausted, exhaustedRecord := original, rec
		exhausted.Limits.CorrectionsPerCategory = &zero
		exhaustedRecord.HandoffSHA256 = handoffDigest(exhausted)
		if reserve(exhaustedRecord, exhausted, before, func() { t.Fatal("exhausted ledger reached a repair effect") }) {
			t.Fatal("exhausted reservation admitted")
		}
		if bareTopic(t, f.remote) != f.oid["F"] {
			t.Fatal("refusal changed the draft head")
		}
	})
	changed := before
	changed.Draft = false
	if reserve(rec, original, changed, func() { t.Fatal("changed draft reached a repair effect") }) {
		t.Fatal("stale CI authorized a repair")
	}

	// Establish the fixture's external actor separately from Lead repair.
	work := planningGit{dir: t.TempDir()}
	fixtureValue(work.output("init", "--template="))
	fixtureValue(work.input("", []string{"GIT_ALLOW_PROTOCOL=file"}, "fetch", "--no-tags", f.store, "refs/heads/topic:refs/heads/topic"))
	fixtureValue(work.output("checkout", "topic"))
	commit := func(name, data, message string) string {
		write(t, filepath.Join(work.dir, "application.txt"), data, 0600)
		fixtureValue(work.output("add", "application.txt"))
		fixtureValue(work.input("", identity.environment(), "commit", "-qm", message))
		f.oid[name] = strings.TrimSpace(fixtureValue(work.output("rev-parse", "HEAD")))
		return f.oid[name]
	}
	const ref = "refs/heads/topic"
	local := []string{"GIT_ALLOW_PROTOCOL=file"}
	push := func(from planningGit, old, new string) bool {
		if old == new {
			return false
		}
		if _, err := from.output("merge-base", "--is-ancestor", old, new); err != nil {
			return false
		}
		fixtureValue(from.input("", local, "push", "--no-follow-tags", "--recurse-submodules=no",
			"--force-with-lease="+ref+":"+old, f.remote, new+":"+ref))
		return true
	}
	// External topic advance and an independently advanced base conflict at this path.
	commit("H", "external addition\n", "External fast-forward")
	if !push(work, f.oid["F"], f.oid["H"]) || push(work, f.oid["H"], f.oid["F"]) {
		t.Fatal("external fast-forward or non-fast-forward refusal failed")
	}
	fixtureValue(work.output("checkout", "-b", "main", f.oid["B"]))
	commit("T", "base addition\n", "Advance base")
	fixtureValue(work.input("", local, "push", f.remote, f.oid["T"]+":refs/heads/main"))
	if reserve(rec, original, before, func() { t.Fatal("old F/B CI authorized work after ref movement") }) {
		t.Fatal("stale CI survived real ref movement")
	}
	repair := transcript["repaired draft"]
	if len(repair) != 6 || repair[0].Event != "adopt" || repair[0].Revision != "H" || repair[0].Topic != "T" ||
		repair[0].PR == nil || repair[0].Detail != "Owner approved exact H and T, their conflict resolution and correction of the locally reproduced failure" ||
		!fixtureDraftAt(t, f, "T", "H", *repair[0].PR) {
		t.Fatal("integration lacks a new decision bound to the observed H/T draft")
	}
	integration := rec
	integration.Attempts = []repairAttempt{{repairIntent: repairIntent{
		ID: strings.Repeat("b", 64), repairTrigger: repairTrigger{f.oid["H"], f.oid["T"], "integration"},
		Decision: repair[0].Detail, Evidence: "scoped external history and exact H/T observation",
		Carried: original.Approval.Consumption, ValidationRemaining: &zero, ReviewRemaining: &cap,
	}}}
	fixtureOK(integration.check(original))
	// The observed input is the approved remote history. The Lead starts a
	// fresh snapshot only after the new integration reservation.
	work = planningGit{dir: t.TempDir()}
	fixtureValue(work.output("init", "--template="))
	fixtureValue(work.input("", local, "fetch", "--no-tags", f.remote,
		"refs/heads/topic:refs/heads/topic", "refs/heads/main:refs/heads/main"))
	fixtureValue(work.output("checkout", "topic"))
	if _, err := work.input("", identity.environment(), "merge", "--no-commit", f.oid["T"]); !gitExited(err, 1) {
		t.Fatalf("expected ordinary merge conflict: %v", err)
	}
	if stages := fixtureValue(work.output("ls-files", "--unmerged", "application.txt")); len(strings.Split(strings.TrimSpace(stages), "\n")) != 2 {
		t.Fatalf("expected two add/add conflict stages: %s", stages)
	}
	commit("Q", "base addition\nexternal addition\n", "Integrate approved base and external additions")
	if parents := fixtureValue(work.output("rev-list", "--parents", "-n", "1", f.oid["Q"])); parents != f.oid["Q"]+" "+f.oid["H"]+" "+f.oid["T"]+"\n" ||
		fixtureValue(work.output("ls-files", "--unmerged")) != "" {
		t.Fatalf("incorrect integration: %s", parents)
	}
	if _, err := os.Stat(filepath.Join(work.dir, deliverySpecPath)); !os.IsNotExist(err) {
		t.Fatal("repair seed already contains spec")
	}
	write(t, filepath.Join(work.dir, deliverySpecPath), f.approvedBytes, 0600)
	fixtureValue(work.output("add", "--", deliverySpecPath))
	fixtureValue(work.input("", identity.environment(), "commit", "-qm", "Restore exact approved appendix"))
	f.oid["Sr"] = strings.TrimSpace(fixtureValue(work.output("rev-parse", "HEAD")))
	if entries := fixtureValue(work.output("diff-tree", "-r", "--no-commit-id", "--name-status", "-z", f.oid["Q"], f.oid["Sr"])); entries != "A\x00"+deliverySpecPath+"\x00" ||
		fixtureValue(work.output("ls-tree", f.oid["Sr"], "--", deliverySpecPath)) != leadFixtureGit(t, f.store, "ls-tree", f.oid["S"], "--", deliverySpecPath) {
		t.Fatal("linked seal did not restore exact bytes and mode")
	}
	check := func(repo planningGit, revision string) bool {
		value := fixtureValue(repo.output("show", revision+":application.txt"))
		return strings.HasSuffix(value, "\nfixed\n")
	}
	if check(g, f.oid["M"]) || check(work, f.oid["Q"]) {
		t.Fatal("fixture check did not reproduce the failure on the bound merge and approved seed")
	}
	commit("Cr", "base addition\nexternal addition\nfixed\n", "Repair the project check")
	f.oid["Fr"] = fixtureRepairDeletion(t, work.dir, f.oid["Cr"], deliverySpecPath, identity.environment())
	if got := fixtureValue(work.output("diff-tree", "-r", "--no-commit-id", "--name-status", "-z", f.oid["Cr"], f.oid["Fr"])); got != "D\x00"+deliverySpecPath+"\x00" {
		t.Fatalf("incorrect final delta %q", got)
	}
	repair = repair[1:]
	if repair[0].PR == nil || repair[1].PR == nil || repair[3].PR == nil || repair[4].PR == nil ||
		repair[0].Event != "prepush" || repair[1].Event != "postpush" || repair[2].Event != "edit" ||
		repair[3].Event != "postedit" || repair[4].Event != "handoff" {
		t.Fatal("transcript missing repaired draft effect boundaries")
	}
	publishRepair := func(t *testing.T, f leadDeliveryFixture) ([]string, string) {
		t.Helper()
		var effects []string
		tip, parent := f.oid["Fr"], f.oid["Cr"]
		edit := repair[2]
		if edit.Revision != "Fr" || edit.Detail != "pr edit 17 --repo "+fixtureGitHubRepo+" --body-file repair-body" ||
			!strings.Contains(edit.Body, "Final-head CI at {Fr} is pending") {
			t.Fatal("missing proposed repair edit or pending CI status")
		}
		render := strings.NewReplacer("{Cr}", parent, "{Fr}", tip)
		proposal, blocker := inspectLeadProposal(t, f, work.dir, tip, parent, render.Replace(edit.Body), render.Replace(edit.Link))
		if blocker != "" {
			return effects, blocker
		}
		if !fixtureDraftAt(t, f, "T", "H", *repair[0].PR) || repair[0].PR.BodyAppendix != "P" {
			t.Fatal("repair push lacks the adopted H/T draft binding")
		}
		effects = append(effects, "push")
		if !push(work, f.oid["H"], proposal.tip) {
			t.Fatal("repair did not fast-forward the adopted head")
		}
		if proposal.tip != f.oid[edit.Revision] || !fixtureDraftAt(t, f, "T", "Fr", *repair[1].PR) || repair[1].PR.BodyAppendix != "P" {
			t.Fatal("repair body edit used the wrong draft or occurred before confirmation of Fr")
		}
		remoteParent := strings.TrimSpace(leadFixtureGit(t, f.remote, "rev-parse", proposal.tip+"^"))
		if remoteParent != proposal.appendix || remoteParent != f.oid["Cr"] {
			t.Fatal("repair appendix parent differs from the checked repair")
		}
		assertFixturePermalink(t, f, proposal.link, remoteParent)
		effects = append(effects, "edit "+proposal.body)
		if !fixtureDraftAt(t, f, "T", "Fr", *repair[3].PR) || repair[3].PR.BodyAppendix != "Cr" {
			t.Fatal("same draft did not confirm the revised appendix")
		}
		return effects, ""
	}
	t.Run("removed private evidence after adopted draft", func(t *testing.T) {
		fixtureValue(work.output("checkout", "--detach", f.oid["Sr"]))
		commit("temporary", contents(t, f.sidecar)+"\n", "Record temporary repair notes")
		parent := commit("restored", "base addition\nexternal addition\nfixed\n", "Repair the project check")
		tip := fixtureRepairDeletion(t, work.dir, parent, deliverySpecPath, identity.environment())
		assertLeadCleanTip(t, f, work.dir, tip)
		if fixtureValue(work.output("diff", "--name-only", f.oid["Fr"], tip)) != "" {
			t.Fatal("negative repair must have the same tree as the clean repair")
		}
		negative := f
		negative.oid = maps.Clone(f.oid)
		negative.oid["Fr"], negative.oid["Cr"] = tip, parent
		effects, blocker := publishRepair(t, negative)
		if blocker != "private outgoing history" || len(effects) != 0 || bareTopic(t, f.remote) != f.oid["H"] {
			t.Fatalf("expected blocked repair at verified H, got %q and %v", blocker, effects)
		}
	})
	fixtureValue(work.output("checkout", "topic"))
	effects, blocker := publishRepair(t, f)
	wantBody := strings.ReplaceAll(repair[2].Body, "{Fr}", f.oid["Fr"]) + "\n\n[Implementation spec](" +
		strings.ReplaceAll(repair[2].Link, "{Cr}", f.oid["Cr"]) + ")"
	if blocker != "" || !slices.Equal(effects, []string{"push", "edit " + wantBody}) {
		t.Fatalf("unexpected repair publication: %q, %v", blocker, effects)
	}
	fixtureValue(g.input("", local, "fetch", "--no-tags", f.remote, f.oid["Fr"]))
	fixtureValue(g.output("update-ref", "--no-deref", ref, f.oid["Fr"], f.oid["F"]))
	f.oid["Mr"] = makeCommit(g, "Repaired synthetic merge", tree(g, "Fr"), f.oid["T"], f.oid["Fr"])
	if got := leadFixtureGit(t, f.store, "show", f.oid["Mr"]+":application.txt"); got != "base addition\nexternal addition\nfixed\n" || !check(g, f.oid["Mr"]) {
		t.Fatalf("repaired merge lost approved content: %q", got)
	}
	if got := observeFixtureCI(t, f, "T", "Fr", *repair[3].PR, *repair[4].PR, *rows[2].CI); got != "passed" {
		t.Fatalf("repaired draft lacks independent final-head CI: %s", got)
	}
	t.Run("ready follow-up on its exact new head", func(t *testing.T) {
		ready := *repair[4].PR
		ready.Draft = false // only the synthetic owner changes the state
		approvedReady := ready
		var effects []string
		prepare := func(observed leadTranscriptPR) {
			if observed == approvedReady && fixturePRAt(t, f, "T", "Fr", observed, approvedReady.Draft) {
				effects = append(effects, "dispatch")
			}
		}
		changed := ready
		changed.Draft = true
		prepare(changed)
		if len(effects) != 0 {
			t.Fatalf("changed state reached dispatch: %v", effects)
		}
		prepare(ready)
		if !slices.Equal(effects, []string{"dispatch"}) {
			t.Fatal("explicit ready assignment did not reach the fixture dispatch")
		}

		fixtureValue(work.output("checkout", "--detach", f.oid["Fr"]))
		commit("follow-up", "base addition\nexternal addition\nfixed\nowner follow-up\n", "Owner-approved follow-up")
		pushFollowUp := func(observed leadTranscriptPR) {
			if observed == approvedReady && fixturePRAt(t, f, "T", "Fr", observed, approvedReady.Draft) &&
				push(work, f.oid["Fr"], f.oid["follow-up"]) {
				effects = append(effects, "leased push")
			}
		}
		pushFollowUp(changed)
		if bareTopic(t, f.remote) != f.oid["Fr"] {
			t.Fatal("changed state allowed the follow-up push")
		}
		pushFollowUp(ready)
		ready.Head = "follow-up"
		if !fixturePRAt(t, f, "T", "follow-up", ready, approvedReady.Draft) {
			t.Fatal("follow-up effect failed to preserve exact ready PR identity")
		}
		fixtureValue(g.input("", local, "fetch", "--no-tags", f.remote, f.oid["follow-up"]))
		fixtureValue(g.output("update-ref", "--no-deref", ref, f.oid["follow-up"], f.oid["Fr"]))
		f.oid["follow-up merge"] = makeCommit(g, "Follow-up synthetic merge", tree(g, "follow-up"), f.oid["T"], f.oid["follow-up"])
		ci := *rows[2].CI
		ci.Source, ci.Gates = "follow-up", slices.Clone(ci.Gates)
		ci.RunPRs, ci.SuitePRs = []leadCIAssociation{}, []leadCIAssociation{}
		for i := range ci.Gates {
			ci.Gates[i].Source, ci.Gates[i].Checkout, ci.Gates[i].CheckoutStep.Output = "follow-up", "follow-up merge", "follow-up merge"
		}
		if got := observeFixtureCIAtState(t, f, "T", "follow-up", ready, ready, ci, false); got != "passed" {
			t.Fatalf("exact ready follow-up checks did not bind: %s", got)
		}
		failure := (*rows[1].CI).Gates[0]
		ci.Gates[0].Conclusion, ci.Gates[0].Step, ci.Gates[0].Diagnostic = failure.Conclusion, failure.Step, failure.Diagnostic
		if got := observeFixtureCIAtState(t, f, "T", "follow-up", ready, ready, ci, false); got != "actionable" {
			t.Fatalf("exact follow-up failure did not bind: %s", got)
		}
		counterfactualDraft := ready
		counterfactualDraft.Draft = true
		if observeFixtureCI(t, f, "T", "follow-up", counterfactualDraft, counterfactualDraft, ci) != "actionable" ||
			observeFixtureCI(t, f, "T", "follow-up", ready, ready, ci) != "changed" {
			t.Fatal("ordinary automatic-repair observation failed to enforce draft state at the current exact refs")
		}
		if got := observeFixtureCIAtState(t, f, "T", "follow-up", ready, counterfactualDraft, ci, false); got != "changed" {
			t.Fatalf("changed review state survived the recheck: %s", got)
		}
		if !slices.Equal(effects, []string{"dispatch", "leased push"}) || bareTopic(t, f.remote) != f.oid["follow-up"] || ready.Draft {
			t.Fatalf("read-only CI or a stale decision caused effects: %v", effects)
		}
	})
}

// A previously verified base is stale only when the entire run, including
// the actual checkout and nonempty associations, binds to that earlier pair.
func fixtureFirstDeliveryRun(t *testing.T, f leadDeliveryFixture, live string, pr leadTranscriptPR, ci leadCIObservation, repository int, previous ...string) string {
	t.Helper()
	state := fixtureCheckEvidence(t, f, live, "F", pr, ci, repository)
	if state != "unbound" {
		return state
	}
	for _, base := range previous {
		if base != live && fixtureCheckEvidence(t, f, base, "F", pr, ci, repository) == "passed" {
			return "pending"
		}
	}
	return state
}

func checkForwardRuns(t *testing.T, passing leadCIObservation, remote string, oids map[string]string, pr leadTranscriptPR, repository int, handoff func(string, string) bool) {
	t.Helper()

	passing.RepositoryID = repository
	f := leadDeliveryFixture{store: remote, oid: maps.Clone(oids)}
	g := planningGit{dir: remote, bare: true}
	id := planningIdentity{"Checks", "checks@fixture.invalid", "Checks", "checks@fixture.invalid"}
	for _, base := range []string{"B", "T_open", "T", "L"} {
		if f.oid[base] == "" {
			continue
		}
		tree := strings.TrimSpace(fixtureValue(g.output("merge-tree", "--write-tree", f.oid[base], f.oid["F"])))
		f.oid["merge-"+base] = strings.TrimSpace(fixtureValue(g.input("CI checkout", id.environment(), "commit-tree", tree, "-p", f.oid[base], "-p", f.oid["F"])))
	}
	current, cleanupRun := "L", "pending"
	if f.oid["L"] == "" {
		current, cleanupRun = "T", "passed"
	}
	for _, tc := range []struct{ base, checkout, want string }{
		{"B", "merge-B", "pending"}, {"T_open", "merge-T_open", "pending"}, {"T", "merge-T", cleanupRun}, {"L", "queued", "pending"},
		{"L", "wrong PR", "unbound"}, {"L", "merge-L", "passed"}, {"L", "F", "passed"},
	} {
		if f.oid[tc.base] == "" {
			continue
		}
		ci := passing
		ci.Gates = slices.Clone(passing.Gates)
		ci.RunPRs = []leadCIAssociation{{pr.Number, repository, repository, pr.BaseRef, pr.HeadRef, tc.base, "F"}}
		ci.SuitePRs = slices.Clone(ci.RunPRs)
		checkout := tc.checkout
		switch checkout {
		case "wrong PR":
			ci.RunPRs[0].Number++
			checkout = "merge-L"
		case "queued":
			ci.Gates[0].Status = "queued"
			checkout = "merge-L"
		}
		for n := range ci.Gates {
			ci.Gates[n].Checkout, ci.Gates[n].CheckoutStep.Output = checkout, checkout
		}
		state := fixtureFirstDeliveryRun(t, f, current, pr, ci, repository, "B", "T_open", "T")
		if state != tc.want || handoff(current, state) != (state == "passed") {
			t.Fatalf("checkout %s classified %s, expected %s", tc.checkout, state, tc.want)
		}
	}
}
