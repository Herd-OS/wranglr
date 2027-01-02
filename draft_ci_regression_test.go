package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const ciFailureLog = `2027-01-01T00:00:05Z ##[group]Run PATH="$PWD/scripts/plugin-check/node_modules/.bin:$PATH" ./scripts/check-cli --shard-0
2027-01-01T00:00:05Z ##[endgroup]
2027-01-01T00:00:05Z --- FAIL: TestFixture
`

func ciFixtureSteps(name string) []ciJSON {
	const (
		goAction = "Run actions/setup-go@44694675825211faa026b3c33043df3e48a5fa00"
		node     = "Run actions/setup-node@2028fbc5c25fe9cf00d9f06a71cc4710d4507903"
		install  = "Run npm --prefix scripts/plugin-check ci --ignore-scripts --no-audit --no-fund"
		cliStep  = `Run PATH="$PWD/scripts/plugin-check/node_modules/.bin:$PATH" ./scripts/check-cli`
	)
	names := []string{"Set up job", "Run actions/checkout@" + checkoutPin}
	switch name {
	case linuxGate, macGate:
		names = []string{"Set up job", "Require both shards and identical plans"}
	case "linux-0", "macos-0":
		names = append(names, goAction, node, install, cliStep+" --shard-0")
	case "linux-1", "macos-1":
		names = append(names, goAction, `Run go run ./scripts/goshard -index 1 -plan-output "$GITHUB_OUTPUT"`)
	case "plugin-check":
		names = append(names, node, install, "Run npm --prefix scripts/plugin-check run check")
	case "additional":
		names = append(names, "Run true")
	default:
		names = append(names, goAction, node, "Run node --test --test-isolation=none scripts/release/*.test.mjs", install, "Package candidate", "Verify candidate checksum and install", "Run actions/upload-artifact@ea165f8d65b6e75b540449e92b4886f43607fa02")
	}
	var steps []ciJSON
	for i, n := range names {
		steps = append(steps, ciJSON{"name": n, "number": i + 1, "status": "completed", "conclusion": "success", "started_at": fmt.Sprintf("2027-01-01T00:00:%02dZ", max(0, i-1)), "completed_at": fmt.Sprintf("2027-01-01T00:00:%02dZ", i)})
	}
	return steps
}

func ciCopy(row ciJSON) ciJSON {
	var out ciJSON
	fixtureOK(json.Unmarshal(fixtureValue(json.Marshal(row)), &out))
	if steps, ok := row["steps"].([]ciJSON); ok {
		var copy []ciJSON
		for _, s := range steps {
			copy = append(copy, ciCopy(s))
		}
		out["steps"] = copy
	}
	return out
}

const ciJobsPage = "actions/runs/12/attempts/2/jobs?per_page=100&page="
const ciChecksPage = "check-suites/11/check-runs?filter=all&per_page=100&page="

func (f *ciFixture) list(key string) []ciJSON {
	path := ciJobsPage
	if key == "check_runs" {
		path = ciChecksPage
	}
	return f.responses[path+"1"].(ciJSON)[key].([]ciJSON)
}
func (f *ciFixture) jobCopies(n int) []ciJSON {
	return []ciJSON{f.responses[fmt.Sprintf("actions/jobs/%d", 20+n)].(ciJSON), f.list("jobs")[n]}
}
func (f *ciFixture) appendSteps(n int, names ...string) {
	for _, job := range f.jobCopies(n) {
		steps := job["steps"].([]ciJSON)
		for _, name := range names {
			extra := ciCopy(steps[len(steps)-1])
			extra["number"], extra["name"] = len(steps)+1, name
			extra["started_at"] = extra["completed_at"]
			steps = append(steps, extra)
		}
		job["steps"] = steps
	}
}
func (f *ciFixture) step(n, index int, c string) {
	for _, j := range f.jobCopies(n) {
		j["steps"].([]ciJSON)[index]["conclusion"] = c
	}
}
func ciFind(t *testing.T, r ciResult, name string) ciEvidence {
	t.Helper()
	for _, e := range r.Gates {
		if e.Job == name {
			return e
		}
	}
	t.Fatalf("missing %s in %+v", name, r)
	return ciEvidence{}
}

func ciCaller(t *testing.T, route string) (*ciFixture, ciJSON) {
	return ciRecordedCaller(t, route, "combined")
}

func ciRecordedCaller(t *testing.T, route, grant string) (*ciFixture, ciJSON) {
	var p approvedPlan
	var sandbox fixture
	var brief planningBrief
	switch grant {
	case "pre-seal", "extensionless grant", "text reference", "word reference", "opaque path":
		sandbox, brief = sandboxFixture(t, "2", "success", reviewFixtureConfig)
		brief.RequiredChecks = []string{"literal arguments"}
		brief.Limits = planningLimits{new(int64(3)), new(int64(142)), ""}
		source := planningGit{dir: brief.Source}
		format := fixtureValue(source.checkBase(brief))
		setup, book, err := fixtureValue(projectAt(brief.Source)).verified()
		fixtureOK(err)
		fixtureOK(brief.validate())
		brief.PublicationAuthorized = true
		job := fixtureValue(createPlan(fixtureValue(jobsDirectory()), brief, setup, book, source, format, nil))
		writeDraft(t, job, fixtureSpec)
		approval := reviewDraft(t, job)
		approval.Consumption = planningConsumption{new(int64), new(int64(22))}
		dest := fixtureDraftIntent(brief)
		planSuccess(t, approval, &p, "seal", job.JobID)
		owner := legacyDraftOwnerGrant{job.JobID, job.BaseID, p.CommitID, "host delivery", dest.Repository, dest.PushEndpoint, dest.BaseRef, dest.TopicRef, true, true}
		if grant == "text reference" || grant == "word reference" || grant == "opaque path" {
			fixtureOK(saveJSON(job.directory(), draftDecisionFile, legacyDraftAuthorization{true, &owner}))
		} else {
			name := "owner-grant.json"
			if grant == "extensionless grant" {
				name = "owner-grant"
			}
			fixtureOK(saveJSON(job.directory(), name, owner))
		}
	case "rounds", "advanced edit", "edit with docs":
		// Body edits require the exact owner response, which checkApproval
		// accepts only with a bound managed runner, even outside rounds.
		requireOwnerFixtureHost(t)
		sandbox, brief = managedPlanningFixtureWithReviews(t, true, []string{"verify", "literal"})
		brief.DraftIntent = fixtureDraftIntent(brief)
		brief.Limits = planningLimits{new(int64), new(int64(142)), ""}
		var prepared preparedPlan
		planSuccess(t, brief, &prepared, "prepare")
		writeDraft(t, prepared, fixtureSpec)
		approval := reviewDraft(t, prepared)
		approval.Consumption = planningConsumption{new(int64), new(int64(22))}
		approval.DraftOwnerResponse = "1"
		if grant == "rounds" {
			approval.DraftReviewSHA256 = draftReviewHash(prepared.legacyRoundsDigest(approval.Binding))
			seedHistoricalDraftSeal(t, prepared, approval)
		}
		planSuccess(t, approval, &p, "seal", prepared.JobID)
	default:
		sandbox, brief = sandboxFixture(t, "2", "success", reviewFixtureConfig)
		brief.RequiredChecks = []string{"literal arguments"}
		brief.DraftIntent = fixtureDraftIntent(brief)
		p = approveImplementation(t, brief, 90, 3)
	}
	d := ciDelivery{Job: p.JobID, Decision: p.Approval.Decision, Original: p.BaseID, Destination: *fixtureDraftIntent(p.planningBrief), Draft: new(route == "draft"), Store: filepath.Join(p.directory(), "delivery.git")}
	switch grant {
	case "pre-seal":
		d.Decision = "owner-grant.json"
		*d.Draft = true
	case "extensionless grant":
		d.Decision = "owner-grant"
	case "opaque path":
		d.Decision = "approvals/17.json"
	case "draft assignment", "advanced edit":
		*d.Draft = true
	case "text reference":
		d.Decision = "original host delivery approval"
	case "word reference":
		d.Decision = "grant"
	}
	d.PR = continuationDraft{9, 4, "PR_node", "https://" + d.Destination.Repository + "/pull/4"}
	if grant == "rounds" || grant == "advanced edit" || grant == "edit with docs" {
		write(t, filepath.Join(p.directory(), "fixture-candidate"), "final", 0600)
	}
	status := requireJobState(t, sandbox, p.JobID, "run", 0, "reviews_complete_no_findings", "removed", "--implement")
	collected := fixtureValue(collectJob(t.Context(), p.JobID, collectOptions{}))
	g := planningGit{dir: d.Store, bare: true}
	d.Base = p.BaseID
	parent := collected.Candidate
	if grant == "executable markdown" {
		parent = ciLeadFile(t, g, p, parent, "plans/run.md", "100755")
	}
	if path, ok := strings.CutPrefix(grant, "path "); ok {
		parent = ciLeadCommit(t, g, p, parent, path)
	}
	if grant == "alternate docs" || grant == "intervening source" || grant == "stale inspection" {
		parent = ciLeadCommit(t, g, p, parent, "planning/roadmap.md")
		parent = ciLeadCommit(t, g, p, parent, "plugins/example/docs/roadmap.md")
		if grant == "intervening source" {
			parent = ciLeadCommit(t, g, p, parent, "source.go")
		}
		parent = ciLeadCommit(t, g, p, parent, "DESIGN.md")
	}
	if grant == "docs" || grant == "implementation" || grant == "edit with docs" {
		path := "plans/affected.md"
		if grant == "implementation" {
			path = "main.go"
		}
		parent = ciLeadCommit(t, g, p, parent, path)
	}
	d.Head = fixtureRepairDeletion(t, g.dir, parent, p.SpecPath, p.GitIdentity.environment())
	if grant == "mixed deletion" {
		extra := ciLeadCommit(t, g, p, d.Head, "roadmap.md")
		d.Head = strings.TrimSpace(fixtureValue(g.input("mixed cleanup", p.GitIdentity.environment(), "commit-tree", extra+"^{tree}", "-p", parent)))
	}
	store := fixtureValue(continuationStoreIdentity(d.Store, d.Store))
	i := publicationIntent{JobID: p.JobID, HandoffSHA256: handoffDigest(p), Decision: d.Decision, DraftReviewSHA256: p.Approval.DraftReviewSHA256, Destination: d.Destination, SpecCommit: p.CommitID, SpecPath: p.SpecPath, SpecSHA256: p.Approval.Binding.SHA256, SpecEntry: fixtureValue(p.git().output("ls-tree", "-z", p.CommitID, "--", p.SpecPath)), StoreIdentity: store}
	i.Kind, i.Base, i.Old, i.New = "push", d.Base, collected.Candidate, d.Head
	i.Before.Refs = continuationObservation{Draft: d.PR, Repository: d.Destination.Repository, BaseRepositoryID: 9, TopicRepositoryID: 9, BaseRef: d.Destination.BaseRef, TopicRef: d.Destination.TopicRef, DefaultRef: "refs/heads/main", Base: d.Base, Topic: i.Old, GitBase: d.Base, GitTopic: i.Old, State: "open", IsDraft: true}
	journal := ciInitialPublication(t, p, i)
	recordPush := func() publicationDisposition {
		fixtureValue(g.output("update-ref", p.branchRef(), d.Head))
		i.Outgoing = &draftInspection{d.Head, fixtureValue(continuationPatchDigest(t.Context(), d.Store, d.Base, d.Head)), true, true, "accepted"}
		if grant == "stale inspection" {
			i.Outgoing.DiffSHA256 = fixtureValue(continuationPatchDigest(t.Context(), d.Store, d.Base, collected.Candidate))
		}
		after := i.Before
		after.Refs.Topic, after.Refs.GitTopic = d.Head, d.Head
		after.AppendixSHA256 = i.SpecSHA256
		confirmation := publicationDisposition{IntentSHA256: continuationDigest(i), Outcome: "confirmed", After: after}
		journal.Effects = append(journal.Effects, publicationEffect{Intent: i, Disposition: &confirmation})
		fixtureOK(replaceJSON(p.directory(), publicationFile, ".publication-", journal, true))
		return confirmation
	}
	confirmation := recordPush()
	if route == "follow-up" || grant == "advance" {
		d.Base = strings.TrimSpace(fixtureValue(g.input("accepted base", p.GitIdentity.environment(), "commit-tree", p.BaseID+"^{tree}", "-p", p.BaseID)))
		switch grant {
		case "external":
			d.Head = ciLeadCommit(t, g, p, d.Head, "plans/approved.md")
		case "diverged":
			d.Head = ciLeadCommit(t, g, p, fixtureValue(g.createCleanup(p, collected.Candidate)), "plans/other.md")
		}
		child, linked, claim := ciLinkedCollection(t, sandbox, p, status, d, collected, grant)
		g.dir, d.Store = linked.DeliveryGitDir, linked.DeliveryGitDir
		fixtureValue(g.input("", []string{"GIT_ALLOW_PROTOCOL=file"}, "fetch", "--no-tags", collected.DeliveryGitDir, d.Base))
		i.Before = confirmation.After
		i.Before.Refs.Base, i.Before.Refs.GitBase, i.Before.Refs.IsDraft = d.Base, d.Base, *d.Draft
		i.Before.Refs.Topic, i.Before.Refs.GitTopic = d.Head, d.Head
		i.Old = d.Head
		d.Head = fixtureValue(g.createCleanup(child, linked.Candidate))
		i.Base, i.New, i.Continuation = d.Base, d.Head, claim
		i.StoreIdentity = fixtureValue(continuationStoreIdentity(d.Store, d.Store))
		confirmation = recordPush()
	}
	merge := strings.TrimSpace(fixtureValue(g.input("tested", p.GitIdentity.environment(), "commit-tree", d.Head+"^{tree}", "-p", d.Base, "-p", d.Head)))
	f := rawCIFixture(t, d, merge)
	var input ciJSON
	fixtureOK(json.Unmarshal(fixtureValue(json.Marshal(f.ciDelivery)), &input))
	input["route"] = route
	input["confirmation"] = confirmation
	return f, input
}

func ciLeadCommit(t *testing.T, g planningGit, p approvedPlan, parent, path string) string {
	t.Helper()
	return ciLeadFile(t, g, p, parent, path, "100644")
}

func ciLeadFile(t *testing.T, g planningGit, p approvedPlan, parent, path, mode string) string {
	t.Helper()
	idx, remove, err := g.temporaryIndex()
	fixtureOK(err)
	defer remove()
	idx.bare = true
	fixtureValue(idx.output("read-tree", parent))
	blob := strings.TrimSpace(fixtureValue(g.input("updated prerequisite\n", nil, "hash-object", "-w", "--stdin")))
	fixtureValue(idx.output("update-index", "--add", "--cacheinfo", mode+","+blob+","+path))
	tree := strings.TrimSpace(fixtureValue(idx.output("write-tree")))
	return strings.TrimSpace(fixtureValue(g.input("Update affected plan", p.GitIdentity.environment(), "commit-tree", tree, "-p", parent)))
}

func ciLinkedCollection(t *testing.T, f fixture, p approvedPlan, status jobOutcome, d ciDelivery, old deliveryResult, grant string) (approvedPlan, deliveryResult, *continuationPushIntent) {
	t.Helper()
	seed := planningGit{dir: canonicalTempDir(t), bare: true}
	fixtureValue(seed.output("init", "--bare", "--template="))
	fixtureOK(os.Chmod(seed.dir, 0700))
	fixtureValue(seed.input("", []string{"GIT_ALLOW_PROTOCOL=file"}, "fetch", "--no-tags", old.DeliveryGitDir, d.Head))
	fixtureValue(seed.output("update-ref", p.branchRef(), d.Head))
	input := repairInput{p.JobID, strings.Repeat("a", 64), seed.dir, p.branchRef(), "Owner assignment: complete the approved fixture value at " + d.Head, false, false}
	a := repairIntent{ID: input.Reservation, repairTrigger: repairTrigger{d.Head, d.Base, "follow_up"}, Seed: d.Head, Input: input, Decision: "approved follow-up and base " + d.Base, Evidence: "owner decision on the open PR", Carried: *status.Consumption, ValidationRemaining: new(int64(3)), ReviewRemaining: new(int64(2)), Appendix: old.Candidate, AppendixDecision: d.Decision, SpecSHA256: old.SpecSHA256, SpecMode: "100644"}
	if grant == "draft assignment" || !*d.Draft && grant != "unapproved ready" {
		// Preserve the PR state reviewed with the assignment independently
		// of either observation in the later push journal.
		a.Evidence = "assignment-pr.json"
		var j publicationJournal
		fixtureOK(readJobJSON(p.directory(), publicationFile, &j))
		observed := j.Effects[len(j.Effects)-1].Disposition.After.Refs
		observed.Base, observed.GitBase, observed.IsDraft = d.Base, d.Base, *d.Draft
		observed.Topic, observed.GitTopic = d.Head, d.Head
		if grant != "draft assignment" && grant != "unbound ready" {
			raw := append(fixtureValue(json.Marshal(observed)), '\n')
			a.Evidence = digestBytes(raw) + ".json"
		}
		fixtureOK(saveJSON(p.directory(), a.Evidence, observed))
	}
	if grant == "advanced edit" {
		a.ValidationRemaining, a.ReviewRemaining = new(int64), new(int64)
	}
	if grant == "advance" {
		fixtureValue(seed.input("", []string{"GIT_ALLOW_PROTOCOL=file"}, "fetch", "--no-tags", old.DeliveryGitDir, d.Base))
		a.Category, a.Decision, a.ValidationRemaining = "integration", "owner accepted integration at "+d.Base, new(int64(2))
		a.Seed = strings.TrimSpace(fixtureValue(seed.input("integrated", p.GitIdentity.environment(), "commit-tree", d.Head+"^{tree}", "-p", d.Head, "-p", d.Base)))
		fixtureValue(seed.output("update-ref", p.branchRef(), a.Seed, d.Head))
	}
	record := repairRecord{Version: 1, HandoffSHA256: handoffDigest(p), Repository: d.Destination.Repository, RepositoryID: d.PR.RepositoryID, PRNumber: d.PR.Number, PRID: d.PR.NodeID, PRURL: d.PR.URL, Publication: d.Decision, Attempts: []repairAttempt{{repairIntent: a}}}
	if grant == "unpublished" {
		prior := a
		prior.Category, prior.ID = "ci", strings.Repeat("b", 64)
		prior.Input.Reservation = prior.ID
		prior.Base = p.BaseID
		prior.Decision = "previous correction"
		prior.Evidence = "cancelled CI reservation"
		spent := prior.Carried
		spent.ActiveSeconds = new(*prior.Carried.ActiveSeconds + 1)
		record.Attempts[0].Carried = spent
		a.Carried = spent
		record.Attempts = append([]repairAttempt{{repairIntent: prior, Closed: &repairClosure{Consumption: spent, Validation: new(int64), Review: new(int64), Evidence: "cancelled before preparation, no writer or publication"}}}, record.Attempts...)
	}
	fixtureOK(saveJSON(p.directory(), repairRecordFile, record))
	brief := p.planningBrief
	brief.DraftIntent, brief.PublicationAuthorized, brief.BaseID, brief.Repair = nil, false, a.Seed, &input
	brief.Limits.CorrectionsPerCategory = a.ReviewRemaining
	var prepared preparedPlan
	if grant == "advanced edit" {
		// Replay a recorded follow-up without requesting a new managed write.
		setup, book, err := fixtureValue(projectAt(p.Source)).verified()
		fixtureOK(err)
		format := fixtureValue(seed.objectFormat())
		_, proof, err := prepareRepair(p.directory(), p, record, brief, setup, book, format)
		fixtureOK(err)
		state := os.Getenv("XDG_STATE_HOME")
		f, brief = sandboxFixture(t, "2", "success", reviewFixtureConfig)
		t.Setenv("XDG_STATE_HOME", state)
		t.Chdir(f.root)
		config := filepath.Join(f.p.personal, "wranglr.toml")
		write(t, config, strings.Replace(contents(t, config), "private specs/job plans", filepath.Dir(p.SpecPath), 1), 0600)
		expect(t, 0, "Verified personal", "setup")
		t.Chdir(f.base)
		setup, book, err = fixtureValue(projectAt(f.root)).verified()
		fixtureOK(err)
		brief.RequiredChecks = []string{"literal arguments"}
		brief.BaseID, brief.Repair = a.Seed, &input
		brief.Limits = planningLimits{a.ReviewRemaining, p.Limits.ActiveSeconds, ""}
		prepared = fixtureValue(createPlan(fixtureValue(jobsDirectory()), brief, setup, book, seed, format, proof))
		record.Attempts[0].Job, record.Attempts[0].PreparedSHA256 = prepared.JobID, preparedDigest(prepared)
		fixtureOK(saveJSON(p.directory(), repairRecordFile, record))
	} else {
		planSuccess(t, brief, &prepared, "prepare")
	}
	writeDraft(t, prepared, fixtureSpec)
	approval := reviewDraft(t, prepared)
	approval.Decision, approval.Consumption = a.Decision, a.Carried
	var child approvedPlan
	planSuccess(t, approval, &child, "seal", prepared.JobID)
	implementationFault(t, f, child, "linked-correction")
	out := requireJobState(t, f, child.JobID, "run", 0, "reviews_complete_no_findings", "removed", "--implement")
	fixtureOK(readJobJSON(p.directory(), repairRecordFile, &record))
	n := len(record.Attempts) - 1
	attempt := &record.Attempts[n]
	attempt.Closed = &repairClosure{Consumption: *out.Consumption, Validation: new(int64(*out.ValidationCorrections)), Review: new(repairReviewUsage(out)), Evidence: "accepted"}
	fixtureOK(saveJSON(p.directory(), repairRecordFile, record))
	linked := fixtureValue(collectJob(t.Context(), child.JobID, collectOptions{}))
	return child, linked, &continuationPushIntent{ReservationSHA256: record.intentDigest(n), NewJob: child.JobID, NewHandoffSHA256: attempt.Claim}
}

// Exercise the durable publication writer with local observations. The final
// host fast-forward is recorded separately, as it is in the delivery guide.
func ciInitialPublication(t *testing.T, p approvedPlan, final publicationIntent) publicationJournal {
	var j publicationJournal
	i := final
	i.Base, i.Old, i.Continuation = p.BaseID, "", nil
	i.Kind, i.New = "push", final.Old
	i.Outgoing = &draftInspection{i.New, fixtureValue(continuationPatchDigest(t.Context(), filepath.Join(p.directory(), "delivery.git"), p.BaseID, i.New)), true, true, "inspected candidate"}
	r := final.Before.Refs
	i.Before = publicationObservation{MatchingPRs: new(int), Refs: continuationObservation{Draft: continuationDraft{RepositoryID: r.Draft.RepositoryID}, Repository: r.Repository, BaseRef: r.BaseRef, TopicRef: r.TopicRef, DefaultRef: r.DefaultRef, GitBase: p.BaseID}}
	after := i.Before
	after.Refs.GitTopic = i.New
	fixtureValue(j.perform(p.directory(), i, "", func() (publicationObservation, error) { return after, nil }))
	i.Kind, i.Old, i.Before = "create", i.New, after
	i.Before.AppendixSHA256 = i.SpecSHA256
	i.Create = &draftCreation{"draft", digestBytes(nil), "fixture", time.Unix(100, 0).UTC()}
	r.Base, r.GitBase, r.IsDraft = p.BaseID, p.BaseID, true
	fixtureValue(j.perform(p.directory(), i, "", func() (publicationObservation, error) {
		return publicationObservation{Refs: r, MatchingPRs: new(1), Title: i.Create.Title, BodySHA256: i.Create.BodySHA256, Creator: i.Create.Creator, Created: i.Create.Started, AppendixSHA256: i.SpecSHA256}, nil
	}))
	return j
}

func ciRawRegressions(t *testing.T) {
	f := newCIFixture(t)
	for _, key := range []string{"actions/runs/12", "actions/runs/12/attempts/2"} {
		f.responses[key].(ciJSON)["path"] = checksPath + "@refs/pull/4/merge"
	}
	r := f.result()
	for n, row := range f.rows {
		name := row["name"].(string)
		e := ciFind(t, r, name)
		oid, kind, gate := f.merge, "merge", name
		switch n {
		case 0, 3:
			oid, kind = "", ""
		case 1, 2:
			gate = linuxGate
		case 6, 7:
			gate = macGate
		case 5:
			oid, kind = f.Head, "source"
		}
		if e.Tested != oid || e.RevisionKind != kind || e.Gate != gate || e.Kind != "success" || e.ID != int64(20+n) || e.Attempt != 2 || e.Run != 12 || r.Source != f.Head {
			t.Fatal(e)
		}
	}
	for name, change := range map[string]func(*ciFixture){
		"missing project": func(f *ciFixture) {
			for _, j := range []ciJSON{f.responses["actions/jobs/24"].(ciJSON), f.list("jobs")[4]} {
				j["steps"] = j["steps"].([]ciJSON)[:4]
			}
		},
		"skipped project":              func(f *ciFixture) { f.step(4, 4, "skipped") },
		"failed project":               func(f *ciFixture) { f.step(4, 4, "failure") },
		"missing release verification": func(f *ciFixture) { f.step(5, 7, "skipped") },
		"wrong pin":                    func(f *ciFixture) { f.logs[21] = strings.Replace(f.logs[21], checkoutPin, f.Base, 1) },
		"digest":                       func(f *ciFixture) { f.responses["contents/"+checksPath+"?ref="+f.Head].(ciJSON)["content"] = "eA==" },
		"wrong ref":                    func(f *ciFixture) { f.logs[25] = strings.Replace(f.logs[25], f.Head, f.Base, 1) },
		"wrong repository":             func(f *ciFixture) { f.logs[22] = strings.Replace(f.logs[22], "example/project", "other/project", 1) },
		"persist":                      func(f *ciFixture) { f.logs[21] = strings.Replace(f.logs[21], "false", "true", 1) },
		"partial checkout": func(f *ciFixture) {
			f.logs[21] = strings.Replace(f.logs[21], "##[endgroup]", "    sparse-checkout: only-this\n2027-01-01T00:00:00Z ##[endgroup]", 1)
		},
		"duplicate inputs": func(f *ciFixture) {
			f.logs[21] = strings.Replace(f.logs[21], "##[endgroup]", "    persist-credentials: false\n2027-01-01T00:00:00Z ##[endgroup]", 1)
		},
		"open input group": func(f *ciFixture) { f.logs[21] = strings.Replace(f.logs[21], "##[endgroup]", "    token: ***", 1) },
		"contradictory output": func(f *ciFixture) {
			f.logs[21] = strings.Replace(f.logs[21], f.merge, f.merge+"\n2027-01-01T00:00:00Z "+f.Head, 1)
		},
		"predecessor": func(f *ciFixture) { f.logs[21] = strings.Replace(f.logs[21], f.merge, f.Original, 1) },
		"wrong output": func(f *ciFixture) {
			f.logs[25] = strings.Replace(f.logs[25], "\n2027-01-01T00:00:00Z "+f.Head, "\n2027-01-01T00:00:00Z "+f.Base, 1)
		},
		"empty association branch": func(f *ciFixture) {
			for _, k := range []string{"actions/runs/12", "actions/runs/12/attempts/2", "check-suites/11"} {
				row := f.responses[k].(ciJSON)
				row["pull_requests"] = []ciJSON{}
				row["head_branch"] = "other"
			}
		},
		"workflow metadata": func(f *ciFixture) {
			f.responses["actions/workflows/2"].(ciJSON)["path"] = ".github/workflows/other.yml"
		},
		"workflow ref": func(f *ciFixture) {
			for _, k := range []string{"actions/runs/12", "actions/runs/12/attempts/2"} {
				f.responses[k].(ciJSON)["path"] = checksPath + "@refs/pull/5/merge"
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCIFixture(t)
			change(f)
			if r := f.result(); r.Disposition != "deadline" {
				t.Fatal(r)
			}
		})
	}
	t.Run("pagination", ciPagination)
	t.Run("history", ciHistory)
	t.Run("classification", ciClasses)
}

func ciPagination(t *testing.T) {
	for key, path := range map[string]string{"jobs": ciJobsPage, "check_runs": ciChecksPage} {
		for _, kind := range []string{"valid", "conflict", "omitted", "competing"} {
			t.Run(key+" "+kind, func(t *testing.T) {
				f := newCIFixture(t)
				rows := f.list(key)
				first := append([]ciJSON{}, rows[:5]...)
				for len(first) < 100 {
					first = append(first, ciJSON{"name": fmt.Sprint("extra-", len(first)), "id": 1000 + len(first)})
				}
				last := rows[5:]
				switch kind {
				case "conflict":
					last[0]["conclusion"] = "failure"
				case "omitted":
					last[0] = ciJSON{"id": 300, "name": "other"}
				case "competing":
					last = append(last, ciJSON{"id": 301, "name": rows[1]["name"]})
				}
				f.responses[path+"1"] = ciJSON{"total_count": 100 + len(last), key: first}
				f.responses[path+"2"] = ciJSON{"total_count": 100 + len(last), key: last}
				if r := f.result(); (r.Disposition == "green") != (kind == "valid") {
					t.Fatal(r)
				}
			})
		}
	}
}
func ciHistory(t *testing.T) {
	f := newCIFixture(t)
	old := ciCopy(f.list("check_runs")[1])
	job := ciCopy(f.list("jobs")[1])
	url := "https://github.com/example/project/actions/runs/12/job/81"
	old["id"], old["node_id"], old["details_url"] = 181, "CHECK_81", url
	job["id"], job["run_attempt"], job["html_url"], job["check_run_url"] = 81, 1, url, "https://api.github.com/repos/example/project/check-runs/181"
	f.responses["actions/jobs/81"] = job
	f.responses["check-runs/181"] = ciCopy(old)
	f.responses[ciChecksPage+"1"] = ciJSON{"check_runs": append(f.list("check_runs"), old), "total_count": len(f.rows) + 1}
	if f.result().Disposition == "green" {
		t.Fatal("unresolved prior attempt")
	}
	f.Policy.Deadline = f.nowAt.Add(time.Second)
	f.responses["actions/runs/12/attempts/1/jobs?per_page=100&page=1"] = ciJSON{"jobs": []ciJSON{ciCopy(job)}, "total_count": 1}
	if r := f.result(); r.Disposition != "green" {
		t.Fatal(r)
	}
	prior := ciCopy(f.rows[1])
	prior["id"], prior["detailsUrl"] = "CHECK_81", url
	f.rows = append([]ciJSON{prior}, f.rows...)
	if r := f.result(); r.Disposition != "green" || ciFind(t, r, "linux-0").ID != 21 {
		t.Fatal(r)
	}
	job["run_attempt"] = 2
	if f.result().Disposition == "green" {
		t.Fatal("competing current check")
	}
}
func ciClasses(t *testing.T) {
	for _, tc := range []struct{ conclusion, log, kind string }{
		{"failure", ciFailureLog, "project step failed"},
		{"failure", strings.Replace(ciFailureLog, "--- FAIL: TestFixture", "##[error]Process completed with exit code 1.", 1), "infrastructure or unclassified failure"},
		{"failure", strings.ReplaceAll(ciFailureLog, "00:00:05", "00:00:09"), "infrastructure or unclassified failure"},
		{"failure", strings.Replace(ciFailureLog, "--shard-0", "--other", 1), "infrastructure or unclassified failure"},
		{"cancelled", "", "cancelled"}, {"skipped", "", "skipped"}, {"timed_out", "", "timed_out"}, {"neutral", "", "neutral"}, {"", "", "unverified"},
	} {
		f := newCIFixture(t)
		f.rows[1]["conclusion"] = strings.ToUpper(tc.conclusion)
		for _, j := range []ciJSON{f.responses["actions/jobs/21"].(ciJSON), f.responses["check-runs/121"].(ciJSON), f.list("jobs")[1], f.list("check_runs")[1]} {
			j["conclusion"] = tc.conclusion
		}
		f.step(1, 5, tc.conclusion)
		if tc.conclusion == "cancelled" || tc.conclusion == "timed_out" {
			delete(f.logs, 21)
		}
		f.logs[21] += tc.log
		r := f.result()
		e := ciFind(t, r, "linux-0")
		if (tc.conclusion == "cancelled" || tc.conclusion == "timed_out") && e.Tested != "" {
			t.Fatal(e)
		}
		if e.Kind != tc.kind || (e.Diagnostic != "") != (tc.kind == "project step failed") || (r.Disposition == "failed") != (tc.conclusion != "") {
			t.Fatal(r)
		}
	}
}

func ciDeadlines(t *testing.T) {
	f := newCIFixture(t)
	end := f.nowAt.Add(2 * time.Hour)
	f.Policy.Deadline = time.Time{}
	f.pendingUntil = end.Add(time.Second)
	if r := f.result(); r.Disposition != "deadline" || !f.nowAt.Equal(end) || f.refsRead != 240*3 {
		t.Fatal(f.nowAt, r)
	}
	f.pendingUntil = time.Time{}
	f.Policy.Deadline = f.nowAt.Add(37 * time.Second)
	f.rows[4]["status"] = "IN_PROGRESS"
	f.rows[4]["conclusion"] = nil
	delete(f.responses, "actions/jobs/22")
	f.rows = append(f.rows, ciJSON{"__typename": "StatusContext", "context": "external", "isRequired": true})
	var sleeps []time.Duration
	f.sleep = func(d time.Duration) { sleeps = append(sleeps, d); f.nowAt = f.nowAt.Add(d) }
	roll := f.rollup
	clipped := false
	f.rollup = func(ctx context.Context, d ciDelivery) ([]byte, error) {
		deadline, ok := ctx.Deadline()
		left := min(20*time.Second, f.Policy.Deadline.Sub(f.nowAt))
		if !ok || time.Until(deadline) > left || time.Until(deadline) < left-time.Second {
			t.Fatal("read deadline", left, deadline)
		}
		if left == 7*time.Second {
			clipped = true
		}
		return roll(ctx, d)
	}
	r := f.result()
	if r.Disposition != "deadline" || !clipped || len(sleeps) != 2 || sleeps[0] != 30*time.Second || sleeps[1] != 7*time.Second {
		t.Fatal(sleeps, r)
	}
	gaps := map[string]string{"plugin-check": "pending IN_PROGRESS", "linux-1": "unverified Could not verify what CI tested: job unavailable", "external": "unverified Could not verify what CI tested: required gate lacks approved policy"}
	for _, e := range r.Gates {
		if e.Kind == "success" {
			continue
		}
		if gaps[e.Job] != e.Kind+" "+e.Reason {
			t.Fatal(e)
		}
		delete(gaps, e.Job)
	}
	if len(gaps) > 0 {
		t.Fatal(gaps)
	}
	f.Policy.Deadline = f.nowAt.Add(31 * time.Second)
	calls := 0
	f.rollup = func(ctx context.Context, d ciDelivery) ([]byte, error) {
		calls++
		if calls > 2 {
			return nil, errors.New("transient")
		}
		return roll(ctx, d)
	}
	r = f.result()
	if r.Disposition != "deadline" || ciFind(t, r, "external").Kind != "unverified" || !strings.Contains(ciFind(t, r, "plugin-check").Reason, "IN_PROGRESS") || !strings.Contains(ciFind(t, r, "linux-1").Reason, "job unavailable") {
		t.Fatal(r)
	}
	f.rollup = roll
	f.rows = f.rows[:len(f.rows)-1]
	f.rows[4]["status"], f.rows[4]["conclusion"] = "COMPLETED", "SUCCESS"
	f.responses["actions/jobs/22"] = ciCopy(f.list("jobs")[2])
	f.Policy.Deadline = f.nowAt.Add(time.Second)
	before := f.refsRead
	if r := f.result(); r.Disposition != "green" || f.refsRead-before != 3 {
		t.Fatal(r)
	}
}

func ciOrdinaryForward(t *testing.T) {
	// Replay cleanup independently of the managed authorization for a later edit.
	t.Run("portable cleanup", func(t *testing.T) { ciForwardJournal(t, "combined") })
	t.Run("portable cleanup with docs", func(t *testing.T) { ciForwardJournal(t, "docs") })
	t.Run("edit with docs", func(t *testing.T) { ciForwardJournal(t, "edit with docs") })
	t.Run("advanced edit", func(t *testing.T) { ciForwardJournal(t, "advanced edit") })
}

func ciForwardJournal(t *testing.T, grant string) {
	f, _ := ciRecordedCaller(t, "draft", grant)
	dir := filepath.Join(fixtureValue(jobsDirectory()), f.Job)
	p := fixtureValue(readSealedJob(dir))
	store := planningGit{dir: f.Store, bare: true}
	var j publicationJournal
	fixtureOK(readJobJSON(dir, publicationFile, &j))
	previous := f.Original
	advance := func(i publicationIntent, o publicationObservation, stage string) publicationObservation {
		next := ciLeadCommit(t, store, p, previous, stage+".md")
		o.Refs.Base, o.Refs.GitBase, o.Proof = next, next, nil
		got := fixtureValue(i.observeBase(t.Context(), store, nil, previous, stage, "", func() (publicationObservation, error) { return o, nil }))
		previous = next
		return got
	}
	run := func(t *testing.T, base string, wantGreen bool) {
		t.Helper()
		receipt := *j.Effects[2].Disposition
		fixtureOK(saveJSON(dir, publicationFile, j))
		path := filepath.Join(dir, publicationFile)
		before := contents(t, path)
		d := f.ciDelivery
		d.Base = base
		merge := strings.TrimSpace(fixtureValue(store.input("tested", p.GitIdentity.environment(), "commit-tree", d.Head+"^{tree}", "-p", base, "-p", d.Head)))
		live := rawCIFixture(t, d, merge)
		in := ciJSON{}
		fixtureOK(json.Unmarshal(fixtureValue(json.Marshal(live.ciDelivery)), &in))
		in["route"], in["confirmation"] = "draft", receipt
		var out, diag bytes.Buffer
		c := cli{ciReads: &live.ciReads, in: bytes.NewReader(fixtureValue(json.Marshal(in))), out: &out, err: &diag}
		var r ciResult
		code := c.run([]string{"job", "observe-draft-ci", "draft"})
		if !wantGreen {
			if code == 0 || live.refsRead != 0 {
				t.Error("invalid handoff reached CI")
			}
		} else {
			if code != 0 || live.refsRead == 0 || json.Unmarshal(out.Bytes(), &r) != nil || r.Disposition != "green" || r.AcceptedBase != base || r.Source != f.Head || r.OriginalBase != f.Original {
				t.Errorf("want green at verified base %s and head %s, got %s %s", base, f.Head, diag.String(), out.String())
			}
			live.change = live.refsRead + 1
			c.in = bytes.NewReader(fixtureValue(json.Marshal(in)))
			if c.run([]string{"job", "observe-draft-ci", "draft"}) == 0 {
				t.Error("accepted changed live head")
			}
		}
		if before != contents(t, path) {
			t.Fatal("changed publication receipt")
		}
	}
	if grant == "docs" || grant == "edit with docs" {
		push := &j.Effects[2]
		if grant == "edit with docs" {
			ciAppendBodyEdit(&j, *push)
			edit := &j.Effects[3]
			edit.Disposition.After = advance(edit.Intent, edit.Disposition.After, "edit-after")
			run(t, previous, true)
		}
		t.Run("forward cleanup", func(t *testing.T) {
			j.Effects = j.Effects[:3]
			previous = f.Original
			push.Disposition.After = advance(push.Intent, push.Disposition.After, "cleanup-after")
			run(t, previous, false)
		})
		return
	}
	create := &j.Effects[1]
	open := create.Disposition.After
	open.Refs.Base = ciLeadCommit(t, store, p, previous, "opening.md")
	open.Refs.GitBase = open.Refs.Base
	create.Disposition.After = fixtureValue(create.Intent.observeBase(t.Context(), store, nil, previous, "create-after", open.Refs.Base, func() (publicationObservation, error) { return open, nil }))
	previous = open.Refs.Base
	push := &j.Effects[2]
	push.Intent.Before = advance(push.Intent, j.Effects[1].Disposition.After, "cleanup-before")
	push.Disposition.IntentSHA256 = continuationDigest(push.Intent)
	after := push.Intent.Before
	after.Refs.Topic, after.Refs.GitTopic = f.Head, f.Head
	push.Disposition.After = advance(push.Intent, after, "cleanup-after")
	receipt := *push.Disposition
	t.Run("cleanup", func(t *testing.T) { run(t, previous, true) })
	t.Run("wrong cleanup predecessor", func(t *testing.T) {
		var bad publicationJournal
		fixtureOK(json.Unmarshal(fixtureValue(json.Marshal(j)), &bad))
		cleanup := &bad.Effects[2]
		cleanup.Intent.Before.Proof.Previous = f.Original
		cleanup.Intent.Before.Proof.Digest = cleanup.Intent.baseDigest(cleanup.Intent.Before)
		cleanup.Disposition.IntentSHA256 = continuationDigest(cleanup.Intent)
		fixtureOK(saveJSON(dir, publicationFile, bad))
		d := f.ciDelivery
		d.Base = previous
		if d.checkAuthority("draft", *cleanup.Disposition) == nil {
			t.Fatal("accepted wrong cleanup predecessor")
		}
	})
	live := advance(push.Intent, receipt.After, "live")
	j.LiveTip = liveBinding(continuationDigest(receipt), live)
	j.Live = []liveDraftCheckpoint{{live, j.LiveTip}}
	if grant == "combined" {
		run(t, previous, true)
		return
	}
	ciAppendBodyEdit(&j, *push)
	edit := &j.Effects[3]
	edit.Intent.Before = advance(edit.Intent, live, "edit-before")
	edit.Disposition.IntentSHA256 = continuationDigest(edit.Intent)
	edit.Disposition.After = advance(edit.Intent, edit.Disposition.After, "edit-after")
	t.Run("description", func(t *testing.T) { run(t, previous, true) })
	t.Run("post edit checkpoint", func(t *testing.T) {
		saved, base := j, previous
		defer func() { j, previous = saved, base }()
		post := advance(push.Intent, edit.Disposition.After, "live")
		anchor := continuationDigest([]any{j.LiveTip, edit.Disposition})
		j.LiveTip = liveBinding(anchor, post)
		j.Live = append(j.Live, liveDraftCheckpoint{post, j.LiveTip})
		run(t, previous, true)
		for _, name := range []string{"skipped edit", "old body", "post edit rewind"} {
			t.Run(name, func(t *testing.T) {
				bad, predecessor := post, anchor
				proof := *post.Proof
				bad.Proof = &proof
				switch name {
				case "skipped edit":
					predecessor = saved.LiveTip
				case "old body":
					bad.BodySHA256 = edit.Intent.Before.BodySHA256
				case "post edit rewind":
					before := edit.Intent.Before
					bad.Refs.Base, bad.Refs.GitBase = before.Refs.Base, before.Refs.GitBase
					proof.Observed, proof.Tree = before.Refs.Base, before.Proof.Tree
				}
				proof.Digest = push.Intent.baseDigest(bad)
				j.LiveTip = liveBinding(predecessor, bad)
				j.Live[1] = liveDraftCheckpoint{bad, j.LiveTip}
				run(t, bad.Refs.Base, false)
			})
		}
	})
	for _, name := range []string{
		"missing proof", "wrong predecessor", "wrong tree", "changed head", "stale result",
		"receipt substitution", "missing checkpoint", "changed appendix", "rewind", "conflict",
		"extraneous proof", "wrong checkpoint tip", "changed metadata", "stale head",
	} {
		t.Run(name, func(t *testing.T) {
			var bad publicationJournal
			fixtureOK(json.Unmarshal(fixtureValue(json.Marshal(j)), &bad))
			e := &bad.Effects[3]
			o := &e.Disposition.After
			d := f.ciDelivery
			d.Base = previous
			confirmation := receipt
			switch name {
			case "missing proof":
				e.Intent.Before.Proof = nil
			case "wrong predecessor":
				e.Intent.Before.Proof.Previous = receipt.After.Refs.Base
			case "wrong tree":
				o.Proof.Tree = f.Head
			case "changed head":
				o.Refs.Topic, o.Refs.GitTopic = f.Original, f.Original
			case "stale result":
				d.Base = receipt.After.Refs.Base
			case "receipt substitution":
				confirmation = *e.Disposition
			case "missing checkpoint":
				bad.Live, bad.LiveTip = nil, ""
			case "changed appendix":
				o.AppendixSHA256 = digestBytes(nil)
			case "rewind":
				d.Base = live.Refs.Base
				o.Refs.Base, o.Refs.GitBase, o.Proof.Observed, o.Proof.Tree = d.Base, d.Base, d.Base, live.Proof.Tree
			case "stale head":
				d.Head = push.Intent.Old
			case "wrong checkpoint tip":
				bad.LiveTip = digestBytes(nil)
			case "changed metadata":
				e.Intent.Before.Title, o.Title = "changed", "changed"
			case "conflict":
				d.Base = ciLeadCommit(t, store, p, e.Intent.Before.Refs.Base, "application.txt")
				o.Refs.Base, o.Refs.GitBase, o.Proof.Observed = d.Base, d.Base, d.Base
			case "extraneous proof":
				o.Proof.Response = f.Original
			}
			if proof := e.Intent.Before.Proof; proof != nil {
				proof.Digest = e.Intent.baseDigest(e.Intent.Before)
			}
			o.Proof.Digest = e.Intent.baseDigest(*o)
			e.Disposition.IntentSHA256 = continuationDigest(e.Intent)
			fixtureOK(saveJSON(dir, publicationFile, bad))
			if d.checkAuthority("draft", confirmation) == nil {
				t.Fatal("accepted contradictory handoff")
			}
		})
	}
}

func TestDraftCIObserverContinuation(t *testing.T) {
	t.Run("ordinary forward handoff", ciOrdinaryForward)
	t.Run("advanced description", func(t *testing.T) {
		f, in := ciRecordedCaller(t, "follow-up", "advanced edit")
		dir := filepath.Join(fixtureValue(jobsDirectory()), f.Job)
		confirmation := in["confirmation"].(publicationDisposition)
		fixtureOK(f.checkAuthority("follow-up", confirmation))
		var j publicationJournal
		fixtureOK(readJobJSON(dir, publicationFile, &j))
		push := j.Effects[len(j.Effects)-1]
		if f.Base == f.Original || j.Effects[0].Intent.Base != f.Original || push.Intent.Base != f.Base || push.Intent.Continuation == nil {
			t.Fatal("expected a linked push at an advanced base")
		}
		ciAppendBodyEdit(&j, push)
		fixtureOK(saveJSON(dir, publicationFile, j))
		path := filepath.Join(dir, publicationFile)
		before := contents(t, path)
		var out, diag bytes.Buffer
		c := cli{ciReads: &f.ciReads, in: bytes.NewReader(fixtureValue(json.Marshal(in))), out: &out, err: &diag}
		var result ciResult
		if c.run([]string{"job", "observe-draft-ci", "follow-up"}) != 0 || f.refsRead == 0 || contents(t, path) != before ||
			json.Unmarshal(out.Bytes(), &result) != nil || result.OriginalBase != f.Original || result.AcceptedBase != f.Base || result.Source != f.Head {
			t.Error(diag.String(), out.String())
		}
		for name, change := range map[string]func(*publicationEffect){
			"opening base": func(e *publicationEffect) {
				e.Intent.Base = f.Original
				e.Intent.Before.Refs.Base, e.Intent.Before.Refs.GitBase = f.Original, f.Original
				e.Disposition.After.Refs = e.Intent.Before.Refs
			},
			"changed refs": func(e *publicationEffect) { e.Disposition.After.Refs.GitTopic = f.Original },
			"failed edit":  func(e *publicationEffect) { e.Disposition.Outcome = "failed" },
		} {
			t.Run(name, func(t *testing.T) {
				var journal publicationJournal
				fixtureOK(json.Unmarshal([]byte(before), &journal))
				edit := &journal.Effects[len(journal.Effects)-1]
				change(edit)
				edit.Disposition.IntentSHA256 = continuationDigest(edit.Intent)
				fixtureOK(saveJSON(dir, publicationFile, journal))
				if f.checkAuthority("follow-up", confirmation) == nil {
					t.Fatal("accepted invalid edit")
				}
			})
		}
		write(t, path, before, 0600)
		fixtureOK(os.Remove(filepath.Join(dir, draftDecisionFile)))
		if f.checkAuthority("follow-up", confirmation) == nil {
			t.Fatal("accepted missing approval")
		}
	})
	t.Run("staged reviewed push", ciStagedPush)
	for _, tc := range []struct {
		grant, route string
		pass         bool
	}{
		{"word reference", "draft", true},
		{"executable markdown", "draft", false},
		{"mixed deletion", "draft", false}, {"stale inspection", "draft", false},
		{"path Architecture/Q1/rollout.md", "draft", true},
		{"path plugins/example/skills/run/SKILL.md", "draft", false},
		{"path nested/AGENTS.md", "draft", false},
		{"path .github/workflows/check.yml", "draft", false},
		{"alternate docs", "draft", true}, {"intervening source", "draft", false},
		{"unbound ready", "follow-up", false}, {"opaque path", "draft", true},
		{"docs", "draft", true}, {"implementation", "draft", false},
		{"unpublished", "follow-up", true}, {"unapproved ready", "follow-up", false},
		{"external", "follow-up", true}, {"diverged", "follow-up", false},
	} {
		t.Run(tc.grant, func(t *testing.T) {
			f, in := ciRecordedCaller(t, tc.route, tc.grant)
			err := f.checkAuthority(tc.route, in["confirmation"].(publicationDisposition))
			if (err == nil) != tc.pass {
				t.Fatalf("authority = %v", err)
			}
		})
	}
	t.Run("coordinated state substitution", func(t *testing.T) {
		f, in := ciRecordedCaller(t, "follow-up", "draft assignment")
		dir := filepath.Join(fixtureValue(jobsDirectory()), f.Job)
		fixtureOK(f.checkAuthority("follow-up", in["confirmation"].(publicationDisposition)))
		var j publicationJournal
		fixtureOK(readJobJSON(dir, publicationFile, &j))
		last := &j.Effects[len(j.Effects)-1]
		last.Intent.Before.Refs.IsDraft, last.Disposition.After.Refs.IsDraft, *f.Draft = false, false, false
		fixtureOK(saveJSON(dir, "assignment-pr.json", last.Intent.Before.Refs))
		last.Disposition.IntentSHA256 = continuationDigest(last.Intent)
		fixtureOK(saveJSON(dir, publicationFile, j))
		if f.checkAuthority("follow-up", *last.Disposition) == nil {
			t.Fatal("accepted replacement observation without a changed assignment")
		}
	})
	t.Run("accepted advance", func(t *testing.T) {
		f, in := ciRecordedCaller(t, "draft", "advance")
		dir := filepath.Join(fixtureValue(jobsDirectory()), f.Job)
		for _, pass := range []bool{true, false} {
			if !pass {
				fixtureOK(os.Remove(filepath.Join(dir, repairRecordFile)))
			}
			f.refsRead = 0
			var out, diag bytes.Buffer
			c := cli{ciReads: &f.ciReads, in: bytes.NewReader(fixtureValue(json.Marshal(in))), out: &out, err: &diag}
			if (c.run([]string{"job", "observe-draft-ci", "draft"}) == 0) != pass || (f.refsRead > 0) != pass || f.Base == f.Original {
				t.Fatal(pass, diag.String(), out.String())
			}
		}
	})
	for _, route := range []string{"draft", "follow-up"} {
		t.Run(route, func(t *testing.T) {
			f, input := ciCaller(t, route)
			dir := filepath.Join(fixtureValue(jobsDirectory()), f.Job)
			run := func(t *testing.T, route string, in ciJSON, pass bool) {
				t.Helper()
				reads := f.ciReads
				calls := 0
				reads.api = func(ctx context.Context, h, path string, v any) error {
					if calls == 0 {
						_, release, err := lockJob(f.Job)
						fixtureOK(err)
						release()
					}
					calls++
					return f.api(ctx, h, path, v)
				}
				var out, diag bytes.Buffer
				c := cli{ciReads: &reads, in: bytes.NewReader(fixtureValue(json.Marshal(in))), out: &out, err: &diag}
				code := c.run([]string{"job", "observe-draft-ci", route})
				if (code == 0) != pass || !pass && (calls != 0 || out.Len() != 0) {
					t.Fatalf("status %d, reads %d, %s", code, calls, diag.String())
				}
				if pass {
					var r ciResult
					fixtureOK(json.Unmarshal(out.Bytes(), &r))
					if r.Disposition != "green" || r.OriginalBase != f.Original || r.AcceptedBase != f.Base || r.Source != f.Head {
						t.Fatal(r)
					}
				}
			}
			run(t, route, input, true)
			if route == "follow-up" {
				for _, name := range []string{"linked receipt", "linked claim", "disconnected with edit", "missing state evidence", "substituted state evidence", "coordinated bound replacement", "observation head", "observation base", "observation PR"} {
					t.Run(name, func(t *testing.T) {
						var j publicationJournal
						fixtureOK(readJobJSON(dir, publicationFile, &j))
						last := &j.Effects[len(j.Effects)-1]
						c := last.Intent.Continuation
						path := filepath.Join(dir, publicationFile)
						saved := contents(t, path)
						defer write(t, path, saved, 0600)
						in := ciCopy(input)
						switch name {
						case "missing state evidence", "substituted state evidence", "coordinated bound replacement", "observation head", "observation base", "observation PR":
							var record repairRecord
							fixtureOK(readJobJSON(dir, repairRecordFile, &record))
							file := record.Attempts[0].Evidence
							path := filepath.Join(dir, file)
							defer write(t, path, contents(t, path), 0600)
							if name == "missing state evidence" {
								fixtureOK(os.Remove(path))
							} else {
								observed := last.Intent.Before.Refs
								switch name {
								case "coordinated bound replacement":
									observed.IsDraft = true
									last.Intent.Before.Refs = observed
									last.Disposition.After.Refs.IsDraft = true
									last.Disposition.IntentSHA256 = continuationDigest(last.Intent)
									in["draft"], in["confirmation"] = true, *last.Disposition
								case "observation head":
									observed.Topic, observed.GitTopic = f.Head, f.Head
								case "observation base":
									observed.Base, observed.GitBase = f.Original, f.Original
								case "observation PR":
									observed.Draft.NodeID = "another"
								default:
									observed.IsDraft = true
								}
								fixtureOK(saveJSON(dir, file, observed))
							}
						case "linked receipt":
							receipt := filepath.Join(filepath.Dir(f.Store), jobAttemptDir, "implementation-1", "collect", "collected.json")
							defer write(t, receipt, contents(t, receipt), 0600)
							fixtureOK(os.Remove(receipt))
						case "linked claim":
							path := filepath.Join(dir, repairRecordFile)
							defer write(t, path, contents(t, path), 0600)
							var record repairRecord
							fixtureOK(readJobJSON(dir, repairRecordFile, &record))
							c.NewHandoffSHA256 = digestBytes(nil)
							record.Attempts[0].Claim = c.NewHandoffSHA256
							fixtureOK(saveJSON(dir, repairRecordFile, record))
							last.Disposition.IntentSHA256 = continuationDigest(last.Intent)
							in["confirmation"] = *last.Disposition
						case "disconnected with edit":
							e := &j.Effects[2]
							e.Intent.Old, e.Intent.Before.Refs.Topic, e.Intent.Before.Refs.GitTopic = f.Original, f.Original, f.Original
							e.Disposition.IntentSHA256 = continuationDigest(e.Intent)
							ciAppendBodyEdit(&j, *last)
						}
						fixtureOK(replaceJSON(dir, publicationFile, ".publication-", j, true))
						run(t, route, in, false)
					})
				}
			}
			for _, name := range []string{"disconnected earlier push", "changed opening patch", "body edit without recorded response", "body edit drift", "arbitrary edit confirmation", "missing appendix"} {
				t.Run(name, func(t *testing.T) {
					path := filepath.Join(dir, publicationFile)
					saved := contents(t, path)
					defer write(t, path, saved, 0600)
					var j publicationJournal
					fixtureOK(readJobJSON(dir, publicationFile, &j))
					in := ciCopy(input)
					push := j.Effects[len(j.Effects)-1]
					switch name {
					case "changed opening patch":
						for n := range 2 {
							e := &j.Effects[n]
							e.Intent.Outgoing.DiffSHA256 = digestBytes(nil)
							e.Disposition.IntentSHA256 = continuationDigest(e.Intent)
						}
					case "disconnected earlier push":
						extra := push.Intent
						extra.Old, extra.New, extra.Continuation = f.Original, push.Intent.Old, nil
						extra.Before.Refs.Topic, extra.Before.Refs.GitTopic = extra.Old, extra.Old
						extra.Outgoing = j.Effects[0].Intent.Outgoing
						after := push.Intent.Before
						j.Effects = append(j.Effects[:len(j.Effects)-1], publicationEffect{Intent: extra, Disposition: &publicationDisposition{IntentSHA256: continuationDigest(extra), Outcome: "confirmed", After: after}}, push)
					case "missing appendix":
						push.Disposition.After.AppendixSHA256 = ""
						in["confirmation"] = *push.Disposition
					default:
						ciAppendBodyEdit(&j, push)
						result := j.Effects[len(j.Effects)-1].Disposition
						if name == "body edit drift" {
							result.After.Refs.GitBase = f.Head
						}
						if name == "arbitrary edit confirmation" {
							in["confirmation"] = result
						}
					}
					fixtureOK(replaceJSON(dir, publicationFile, ".publication-", j, true))
					run(t, route, in, false)
				})
			}
			for _, key := range []string{"digest", "head", "base", "pr", "route", "store", "state"} {
				t.Run(key, func(t *testing.T) {
					in := ciCopy(input)
					conf := input["confirmation"].(publicationDisposition)
					r := &conf.After.Refs
					cmd := route
					switch key {
					case "digest":
						conf.IntentSHA256 = strings.Repeat("f", 64)
					case "head":
						in["source"], r.Topic, r.GitTopic = f.Base, f.Base, f.Base
					case "base":
						in["accepted_base"], r.Base, r.GitBase = f.Head, f.Head, f.Head
					case "pr":
						r.Draft.NodeID = "another"
						in["pr"] = r.Draft
					case "route":
						if route == "draft" {
							cmd = "follow-up"
						} else {
							cmd = "draft"
							in["draft"], r.IsDraft = true, true
						}
						in["route"] = cmd
					case "store":
						other := t.TempDir()
						fixtureOK(os.CopyFS(other, os.DirFS(f.Store)))
						in["delivery_git_dir"] = other
					case "state":
						in["draft"], r.IsDraft = !*f.Draft, !*f.Draft
					}
					in["confirmation"] = conf
					run(t, cmd, in, false)
				})
			}
			var journal publicationJournal
			fixtureOK(readJobJSON(dir, publicationFile, &journal))
			last := &journal.Effects[len(journal.Effects)-1]
			last.Intent.Base = f.Head
			fixtureOK(replaceJSON(dir, publicationFile, ".publication-", journal, true))
			run(t, route, input, false)
			last.Disposition.IntentSHA256 = continuationDigest(last.Intent)
			input["confirmation"] = *last.Disposition
			fixtureOK(replaceJSON(dir, publicationFile, ".publication-", journal, true))
			run(t, route, input, false)
			fixtureOK(os.Remove(filepath.Join(dir, publicationFile)))
			run(t, route, input, false)
		})
	}
	for _, tc := range []struct{ grant, route string }{{"rounds", "draft"}, {"extensionless grant", "draft"}, {"text reference", "draft"}, {"pre-seal", "draft"}, {"pre-seal", "follow-up"}} {
		t.Run(tc.grant+"/"+tc.route, func(t *testing.T) {
			f, in := ciRecordedCaller(t, tc.route, tc.grant)
			dir := filepath.Join(fixtureValue(jobsDirectory()), f.Job)
			file := draftDecisionFile
			if tc.grant == "pre-seal" || tc.grant == "extensionless grant" {
				file = f.Decision
				var owner legacyDraftOwnerGrant
				fixtureOK(readJobJSON(dir, file, &owner))
				fixtureOK(saveJSON(dir, draftDecisionFile, owner))
				original := owner
				if tc.grant == "extensionless grant" {
					fixtureOK(os.Remove(filepath.Join(dir, file)))
					if f.checkAuthority(tc.route, in["confirmation"].(publicationDisposition)) == nil {
						t.Fatal("canonical evidence replaced missing owner-grant")
					}
				}
				owner.Base = f.Head
				fixtureOK(saveJSON(dir, file, owner))
				if f.checkAuthority(tc.route, in["confirmation"].(publicationDisposition)) == nil {
					t.Fatal("accepted wrong original base")
				}
				owner = original
				owner.Spec = f.Original
				fixtureOK(saveJSON(dir, file, owner))
				if f.checkAuthority(tc.route, in["confirmation"].(publicationDisposition)) == nil {
					t.Fatal("accepted wrong spec commit")
				}
				owner.Spec = fixtureValue(readSealedJob(dir)).Approval.Binding.SHA256
				fixtureOK(saveJSON(dir, file, owner))
				if f.checkAuthority(tc.route, in["confirmation"].(publicationDisposition)) == nil {
					t.Fatal("accepted proposal digest as spec commit")
				}
				fixtureOK(saveJSON(dir, file, original))
			}
			t.Run("description authority", func(t *testing.T) {
				var journal publicationJournal
				fixtureOK(readJobJSON(dir, publicationFile, &journal))
				path := filepath.Join(dir, publicationFile)
				defer write(t, path, contents(t, path), 0600)
				ciAppendBodyEdit(&journal, journal.Effects[len(journal.Effects)-1])
				fixtureOK(saveJSON(dir, publicationFile, journal))
				confirmation := in["confirmation"].(publicationDisposition)
				if err := f.checkAuthority(tc.route, confirmation); (err == nil) != (tc.grant == "rounds") {
					t.Fatalf("edit authority = %v", err)
				}
				if tc.grant == "rounds" {
					edit := journal.Effects[len(journal.Effects)-1].Disposition
					if f.checkAuthority(tc.route, *edit) == nil {
						t.Fatal("edit replaced push proof")
					}
					edit.After.Refs.GitBase = f.Head
					fixtureOK(saveJSON(dir, publicationFile, journal))
					if f.checkAuthority(tc.route, confirmation) == nil {
						t.Fatal("accepted metadata drift")
					}
				}
			})
			seal := contents(t, filepath.Join(dir, handoffFile))
			before := contents(t, filepath.Join(dir, publicationFile))
			for _, state := range []string{"original", "changed", "absent"} {
				pass := state == "original"
				if state == "changed" {
					var changed ciJSON
					fixtureOK(readJobJSON(dir, file, &changed))
					if tc.grant == "text reference" {
						changed["owner"].(map[string]any)["endpoint"] = "substituted"
					} else if tc.grant != "rounds" {
						changed["endpoint"] = f.Destination.PushEndpoint + "/elsewhere"
					} else {
						changed["response"] = "no"
					}
					fixtureOK(saveJSON(dir, file, changed))
				}
				if state == "absent" {
					fixtureOK(os.Remove(filepath.Join(dir, file)))
				}
				f.refsRead = 0
				var out, diag bytes.Buffer
				c := cli{ciReads: &f.ciReads, in: bytes.NewReader(fixtureValue(json.Marshal(in))), out: &out, err: &diag}
				if (c.run([]string{"job", "observe-draft-ci", tc.route}) == 0) != pass || !pass && f.refsRead != 0 || contents(t, filepath.Join(dir, publicationFile)) != before || contents(t, filepath.Join(dir, handoffFile)) != seal {
					t.Fatal(pass, diag.String())
				}
			}
		})
	}
}

// Fresh hosted workspace, pinned v6 defaults and masked temporary credentials.
// All checkout rows share a runner second. The next group overlaps the
// checkout completion second and later project text is outside that window.
func (f *ciFixture) checkoutLog(name, next, oid string) string {
	const start = "2027-01-01T00:00:00Z "
	const following = "2027-01-01T00:00:01.123Z "
	_, repo, _ := strings.Cut(f.Destination.Repository, "/")
	base := filepath.Base(repo)
	dir := "/home/runner/work/" + base + "/" + base
	const file = "git-credentials-12345678-1234-1234-1234-123456789abc.config"
	const hostFile = "/home/runner/work/_temp/" + file
	const containerFile = "/github/runner_temp/" + file
	hostKey := "includeif.gitdir:" + dir + "/.git.path"
	const containerKey = "includeif.gitdir:/github/workspace/.git.path"
	const git = "[command]/usr/bin/git "
	const origins = git + "submodule foreach --recursive git config --local --show-origin --name-only --get-regexp remote.origin.url"
	queries := strings.Join([]string{
		"Removing SSH command configuration",
		git + `config --local --name-only --get-regexp core\.sshCommand`,
		git + `submodule foreach --recursive sh -c "git config --local --name-only --get-regexp 'core\.sshCommand' && git config --local --unset-all 'core.sshCommand' || :"`,
		"Removing HTTP extra header",
		git + `config --local --name-only --get-regexp http\.https\:\/\/github\.com\/\.extraheader`,
		git + `submodule foreach --recursive sh -c "git config --local --name-only --get-regexp 'http\.https\:\/\/github\.com\/\.extraheader' && git config --local --unset-all 'http.https://github.com/.extraheader' || :"`,
		"Removing includeIf entries pointing to credentials config files",
		git + `config --local --name-only --get-regexp ^includeIf\.gitdir:`,
	}, "\n"+start)
	removal := strings.Join([]string{
		"##[group]Removing auth", queries, hostKey, containerKey,
		git + "config --local --get-all " + hostKey, hostFile,
		git + "config --local --unset " + hostKey + " " + hostFile,
		git + "config --local --get-all " + containerKey, containerFile,
		git + "config --local --unset " + containerKey + " " + containerFile,
		origins, "Removing credentials config '" + hostFile + "'", "##[endgroup]",
	}, "\n"+start)

	target := fmt.Sprintf("refs/remotes/pull/%d/merge", f.PR.Number)
	spec := "--progress --depth=1 origin +" + oid + ":" + target
	result := " * [new ref]         " + oid + " -> " + strings.TrimPrefix(target, "refs/remotes/")
	subject := "Merge " + f.Head + " into " + f.Base
	lines := []string{"##[group]Run actions/checkout@" + checkoutPin, "  with:"}
	env := []string{"  env:", "    GOTOOLCHAIN: local"}
	inputs := []string{"  with:", "    go-version-file: go.mod", "    cache: false", "    check-latest: false", "    token: ***"}
	if name == "plugin-check" {
		env = nil
		inputs = []string{"  with:", "    node-version: 26.13.1", "    package-manager-cache: false", "    check-latest: false", "    token: ***"}
	}
	if oid == f.Head {
		lines = append(lines, "    ref: "+oid)
		target = oid
		spec = "--depth=1 origin " + oid
		result = " * branch            " + oid + " -> FETCH_HEAD"
		subject = "Explain git checkout and HEAD: git switch -"
		env = []string{"  env:", "    CANDIDATE_COMMIT: " + oid}
		if name == "additional" {
			env = nil
			inputs = nil
		}
	}
	lines = append(lines, "    persist-credentials: false", "    repository: "+repo,
		"    token: ***", "    ssh-strict: true", "    ssh-user: git", "    clean: true",
		"    sparse-checkout-cone-mode: true", "    fetch-depth: 1", "    fetch-tags: false",
		"    show-progress: true", "    lfs: false", "    submodules: false", "    set-safe-directory: true")
	lines = append(lines, env...)
	lines = append(lines, "##[endgroup]",
		"Syncing repository: "+repo, "##[group]Getting Git version info", "Working directory is '"+dir+"'",
		git+"version", "git version 2.52.0", "##[endgroup]",
		"Temporarily overriding HOME='/home/runner/work/_temp/home' before making global git config changes",
		"Adding repository directory to the temporary git global config as a safe directory",
		git+"config --global --add safe.directory "+dir, "Deleting the contents of '"+dir+"'",
		"##[group]Initializing the repository", git+"init "+dir,
		"Initialized empty Git repository in "+dir+"/.git/",
		git+"remote add origin https://"+f.Destination.Repository, "##[endgroup]",
		"##[group]Disabling automatic garbage collection", git+"config --local gc.auto 0", "##[endgroup]",
		"##[group]Setting up auth", queries, origins,
		git+"config --file "+hostFile+" http.https://github.com/.extraheader AUTHORIZATION: basic ***",
		git+"config --local includeIf.gitdir:"+dir+"/.git.path "+hostFile,
		git+"config --local includeIf.gitdir:/github/workspace/.git.path "+containerFile,
		"##[endgroup]", "##[group]Fetching the repository",
		git+"-c protocol.version=2 fetch --no-tags --prune --no-recurse-submodules "+spec,
		"From https://"+f.Destination.Repository, result, "##[endgroup]",
		"##[group]Determining the checkout info", "##[endgroup]", git+"sparse-checkout disable",
		git+"config --local --unset-all extensions.worktreeConfig", "##[group]Checking out the ref",
		git+"checkout --progress --force "+target)
	if oid == f.Head {
		lines = append(lines, "Note: switching to '"+target+"'.", "",
			"You are in 'detached HEAD' state. You can look around, make experimental",
			"changes and commit them, and you can discard any commits you make in this",
			"state without impacting any branches by switching back to a branch.", "",
			"If you want to create a new branch to retain commits you create, you may",
			"do so (now or later) by using -c with the switch command. Example:", "",
			"  git switch -c <new-branch-name>", "", "Or undo this operation with:", "",
			"  git switch -", "", "Turn off this advice by setting config variable advice.detachedHead to false", "")
	}
	lines = append(lines, "HEAD is now at "+oid[:7]+" "+subject, "##[endgroup]", git+"log -1 --format=%H", oid, removal)
	boundary := append([]string{"##[group]" + next}, inputs...)
	boundary = append(boundary, env...)
	boundary = append(boundary, "##[endgroup]")
	return start + strings.Join(lines, "\n"+start) + "\n" + following + strings.Join(boundary, "\n"+following) + "\n2027-01-01T00:00:02.234Z " + f.Base + "\n"
}

func ciStagedPush(t *testing.T) {
	origin := runOriginWithChecks(t, t, "draft-findings", fixtureSpec, "", nil, false, "verify")
	sandbox, p, prior, decision, _, remote := origin.openDraft(t, "draft-findings")
	prepared := fixtureValue(prepareContinuation(t.Context(), decision, remote))
	child := runContinuationFixture(t, prepared, sandbox, "final", "continuation-repair", "reviews_complete_no_findings", 0)
	delivery := fixtureValue(collectJob(t.Context(), child.JobID, collectOptions{}))
	fixtureValue(closeContinuation(t.Context(), child.JobID))
	g := planningGit{dir: delivery.DeliveryGitDir, bare: true}
	candidate := delivery.Candidate
	inspection := continuationInspection{OriginalJob: p.JobID, NewJob: child.JobID, Old: prior.Candidate, New: candidate,
		RepairDiffSHA256:   fixtureValue(continuationPatchDigest(t.Context(), g.dir, prior.Candidate, candidate)),
		OutgoingDiffSHA256: fixtureValue(continuationPatchDigest(t.Context(), g.dir, p.BaseID, candidate)),
		ScopeVerified:      true, ExposureVerified: true, ChecksPreserved: true, Dispositions: []continuationFindingDisposition{{Selection: &decision.Findings[0], Evidence: "alternate input verified"}}}
	pushed := fixtureValue(publishContinuation(t.Context(), inspection, remote))
	var journal publicationJournal
	fixtureOK(readJobJSON(p.directory(), publicationFile, &journal))
	update := journal.Effects[2]
	incomplete := ciDelivery{Job: p.JobID, Decision: p.Approval.Decision, Destination: *p.DraftIntent, Store: g.dir, PR: pushed.After.Refs.Draft, Draft: new(true), Original: p.BaseID, Base: p.BaseID, Head: candidate}
	if incomplete.checkAuthority("draft", pushed) == nil {
		t.Fatal("reviewed candidate still contains the spec")
	}
	final := fixtureValue(g.createCleanup(child, candidate))
	fixtureValue(g.output("update-ref", p.branchRef(), final, candidate))
	i := update.Intent
	i.Old, i.New, i.Before, i.Continuation = candidate, final, pushed.After, nil
	i.StoreIdentity = fixtureValue(continuationStoreIdentity(g.dir, g.dir))
	i.Outgoing = &draftInspection{final, fixtureValue(continuationPatchDigest(t.Context(), g.dir, p.BaseID, final)), true, true, "inspected deletion"}
	after := pushed.After
	after.Refs.GitTopic, after.Refs.Topic, after.AppendixSHA256 = final, final, i.SpecSHA256
	confirmation := publicationDisposition{IntentSHA256: continuationDigest(i), Outcome: "confirmed", After: after}
	journal.Effects = append(journal.Effects, publicationEffect{Intent: i, Disposition: &confirmation, Final: update.Final})
	d := ciDelivery{Job: p.JobID, Decision: p.Approval.Decision, Destination: *p.DraftIntent, Store: g.dir, PR: after.Refs.Draft, Draft: new(true), Original: p.BaseID, Base: p.BaseID, Head: final}
	merge := strings.TrimSpace(fixtureValue(g.input("tested", p.GitIdentity.environment(), "commit-tree", final+"^{tree}", "-p", p.BaseID, "-p", final)))
	f := rawCIFixture(t, d, merge)
	var input ciJSON
	fixtureOK(json.Unmarshal(fixtureValue(json.Marshal(f.ciDelivery)), &input))
	input["route"], input["confirmation"] = "draft", confirmation
	for _, pass := range []bool{true, false} {
		if !pass {
			journal.Effects[3].Final = journal.Effects[0].Final
		}
		fixtureOK(replaceJSON(p.directory(), publicationFile, ".publication-", journal, true))
		f.refsRead = 0
		var out, diag bytes.Buffer
		c := cli{ciReads: &f.ciReads, in: bytes.NewReader(fixtureValue(json.Marshal(input))), out: &out, err: &diag}
		if (c.run([]string{"job", "observe-draft-ci", "draft"}) == 0) != pass || (f.refsRead > 0) != pass {
			t.Fatal(pass, diag.String(), out.String())
		}
	}
}

func ciAppendBodyEdit(j *publicationJournal, push publicationEffect) {
	edit := push.Intent
	edit.Kind, edit.Old, edit.Before, edit.Outgoing, edit.Continuation = "edit", edit.New, push.Disposition.After, nil, nil
	edit.Before.BodySHA256 = j.Effects[1].Disposition.After.BodySHA256
	edit.Create = &draftCreation{BodySHA256: digestBytes([]byte("updated summary"))}
	after := edit.Before
	after.BodySHA256 = edit.Create.BodySHA256
	result := publicationDisposition{IntentSHA256: continuationDigest(edit), Outcome: "confirmed", After: after}
	j.Effects = append(j.Effects, publicationEffect{Intent: edit, Disposition: &result})
}

func ciCheckoutProof(t *testing.T) {
	f := newCIFixture(t)
	const start = "2027-01-01T00:00:00Z "
	const next = "2027-01-01T00:00:01.123Z "
	const cmd = "[command]/usr/bin/git "
	const log = cmd + "log -1 --format=%H"
	const close = "##[endgroup]"
	const cleanup = "##[group]Removing auth"
	t.Run("direct head", func(t *testing.T) {
		f := newCIFixture(t)
		name := f.rows[5]["name"].(string)
		raw := f.logs[25]
		for _, tc := range []struct{ from, to string }{
			{"origin " + f.Head, "origin " + f.Base},
			{f.Head + " -> FETCH_HEAD", f.Base + " -> FETCH_HEAD"},
			{"checkout --progress --force " + f.Head, "checkout --progress --force refs/remotes/pull/4/merge"},
			{"switching to '" + f.Head, "switching to '" + f.Base},
			{"  git switch -c <new-branch-name>", "  git switch main"},
			{"CANDIDATE_COMMIT: " + f.Head, "CANDIDATE_COMMIT: " + f.Base},
		} {
			f.logs[25] = strings.Replace(raw, tc.from, tc.to, 1)
			f.Policy.Deadline = f.nowAt.Add(time.Second)
			checkCIUnverified(t, f.result(), name, "checkout evidence")
		}
		f.logs[25] = strings.NewReplacer("/usr/bin/git ", "/opt/homebrew/bin/git ", "/home/runner/work/", "/Users/runner/work/", "Explain git checkout and HEAD: git switch -", "Document HEAD is now at "+f.Base+" and git reset").Replace(raw)
		f.Policy.Deadline = f.nowAt.Add(time.Second)
		r := f.result()
		e := ciFind(t, r, name)
		if r.Disposition != "green" || e.Tested != f.Head || e.RevisionKind != "source" || e.Reason != "" {
			t.Fatal(e)
		}
	})
	raw := f.logs[21]
	proof := log + "\n" + start + f.merge
	pull := "refs/remotes/pull/4/merge"
	checkout := cmd + "checkout --progress --force " + pull
	boundary := next + "##[group]" + ciFixtureSteps("linux-0")[2]["name"].(string)
	for _, tc := range []struct{ name, from, to string }{
		{"wrong workspace", "Working directory is '/home", "Working directory is '/elsewhere"},
		{"wrong safe directory", "safe.directory /home", "safe.directory /other"},
		{"wrong origin", "remote add origin https://github.com/example", "remote add origin https://github.com/other"},
		{"wrong fetch", "+" + f.merge, "+" + f.Head},
		{"wrong fetch result", f.merge + " ->", f.Head + " ->"},
		{"wrong pull", pull, "refs/remotes/pull/5/merge"},
		{"missing fetch", start + cmd + "-c protocol.version=2 fetch --no-tags --prune --no-recurse-submodules --progress --depth=1 origin +" + f.merge + ":" + pull + "\n", ""},
		{"duplicate checkout", checkout, checkout + "\n" + start + checkout},
		{"missing checkout", start + checkout + "\n", ""},
		{"wrong kind", checkout, cmd + "checkout --progress --force " + f.merge},
		{"wrong switch", checkout, checkout + "\n" + start + "Note: switching to '" + f.Head + "'."},
		{"wrong init banner", "repository in /home", "repository in /other"},
		{"extra fetch argument", "--progress --depth", "--progress --progress --depth"},
		{"unmasked header", "basic ***", "basic exposed"},
		{"wrong cleanup query", "--get-all includeif.gitdir:/home", "--get-all includeif.gitdir:/other"},
		{"mismatched cleanup file", "123456789abc.config\n" + start + cmd + "config --local --unset ", "123456789def.config\n" + start + cmd + "config --local --unset "},
		{"after cleanup", boundary, start + "workspace now " + f.Head + "\n" + boundary},
		{"duplicate boundary", boundary, boundary + "\n" + next + close + "\n" + boundary},
		{"malformed late row", raw, raw + "no timestamp\n"},
		{"wrong summary", "HEAD is now at " + f.merge[:7], "HEAD is now at " + f.Head},
		{"unknown before", log, "unframed output\n" + start + log},
		{"conflict before", log, "revision chosen " + f.Head + "\n" + start + log},
		{"missing proof", start + proof + "\n", ""},
		{"duplicate proof", proof, proof + "\n" + start + proof},
		{"abbreviated proof", proof, log + "\n" + start + f.merge[:12]},
		{"unknown after", cleanup, "unframed output\n" + start + cleanup},
		{"conflict after", cleanup, "workspace now " + f.Head + "\n" + start + cleanup},
		{"wrong cleanup", "Removing credentials config '/home", "Removing credentials config '/other"},
		{"unclosed cleanup", start + close + "\n" + boundary, boundary},
		{"missing next", boundary, next + "##[group]Run other"},
		{"open next", next + close + "\n", ""},
		{"unexpected next input", "    cache: false", "    ref: " + f.Head},
		{"overlapping revision", next + close, next + close + "\n" + next + f.Head},
		{"premature proof", raw, start + proof + "\n" + raw},
		{"backdated row", raw, raw + start + f.Head + "\n"},
		{"partial action", raw, strings.Split(raw, "Syncing repository:")[0] + proof + "\n" + boundary + strings.Split(raw, boundary)[1]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.logs[21] = strings.Replace(raw, tc.from, tc.to, 1)
			if f.logs[21] == raw {
				t.Fatal("fixture unchanged")
			}
			f.Policy.Deadline = f.nowAt.Add(time.Second)
			r := f.result()
			checkCIUnverified(t, r, "linux-0", "checkout evidence")
		})
	}
	for _, tc := range []struct {
		name, cause string
		change      func(*ciFixture)
	}{
		{"failed job without cleanup", "checkout evidence", func(f *ciFixture) { f.logs[21] = strings.Split(f.logs[21], start+cleanup)[0] }},
		{"wrong attempt", "attempt", func(f *ciFixture) { f.responses["actions/runs/12/attempts/2"].(ciJSON)["run_attempt"] = 1 }},
		{"changed attempt", "recheck", func(f *ciFixture) { f.flipAttempt = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCIFixture(t)
			f.fail(1)
			f.step(1, 5, "failure")
			f.logs[21] += ciFailureLog
			tc.change(f)
			checkCIUnverified(t, f.result(), "linux-0", tc.cause)
		})
	}
}

func checkCIUnverified(t *testing.T, r ciResult, job, cause string) {
	t.Helper()
	e := ciFind(t, r, job)
	if r.Disposition != "deadline" || e.Kind != "unverified" || e.Tested != "" || e.RevisionKind != "" || e.Diagnostic != "" ||
		!strings.Contains(e.Reason, "Could not verify what CI tested") || !strings.Contains(e.Reason, cause) || !strings.Contains(r.Next, "fresh binding") {
		t.Fatalf("%s: %+v", r.Disposition, e)
	}
}
