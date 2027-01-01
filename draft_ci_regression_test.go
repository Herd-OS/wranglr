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

const ciFailureLog = `2027-01-01T00:00:05Z ##[group]Run PATH="$PWD/scripts/plugin-check/node_modules/.bin:$PATH" ./scripts/check-cli --linux-shard-0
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
	case linuxGate:
		names = []string{"Set up job", "Require both shards and identical plans"}
	case "linux-0":
		names = append(names, goAction, node, install, cliStep+" --linux-shard-0")
	case "linux-1":
		names = append(names, goAction, `Run go run ./scripts/goshard -index 1 -plan-output "$GITHUB_OUTPUT"`)
	case macGate:
		names = append(names, goAction, node, install, cliStep)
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
func (f *ciFixture) step(n, index int, c string) {
	for _, j := range []ciJSON{f.responses[fmt.Sprintf("actions/jobs/%d", 20+n)].(ciJSON), f.list("jobs")[n]} {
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
	case "rounds", "advanced edit":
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
	if grant == "rounds" || grant == "advanced edit" {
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
	if grant == "docs" || grant == "implementation" {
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
		case 0:
			oid, kind = "", ""
		case 1, 2:
			gate = linuxGate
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
				last := []ciJSON{rows[5]}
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
	f.responses[ciChecksPage+"1"] = ciJSON{"check_runs": append(f.list("check_runs"), old), "total_count": 7}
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
		{"failure", strings.Replace(ciFailureLog, "--linux-shard-0", "--other", 1), "infrastructure or unclassified failure"},
		{"cancelled", "", "cancelled"}, {"skipped", "", "skipped"}, {"timed_out", "", "timed_out"}, {"neutral", "", "neutral"}, {"", "", "unverified"},
	} {
		f := newCIFixture(t)
		f.rows[1]["conclusion"] = strings.ToUpper(tc.conclusion)
		for _, j := range []ciJSON{f.responses["actions/jobs/21"].(ciJSON), f.responses["check-runs/121"].(ciJSON), f.list("jobs")[1], f.list("check_runs")[1]} {
			j["conclusion"] = tc.conclusion
		}
		f.step(1, 5, tc.conclusion)
		f.logs[21] += tc.log
		r := f.result()
		e := ciFind(t, r, "linux-0")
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
	gaps := map[string]string{"plugin-check": "pending IN_PROGRESS", "linux-1": "unverified job unavailable", "external": "unverified required gate lacks approved policy"}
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
	f.rows = f.rows[:6]
	f.rows[4]["status"], f.rows[4]["conclusion"] = "COMPLETED", "SUCCESS"
	f.responses["actions/jobs/22"] = ciCopy(f.list("jobs")[2])
	f.Policy.Deadline = f.nowAt.Add(time.Second)
	before := f.refsRead
	if r := f.result(); r.Disposition != "green" || f.refsRead-before != 3 {
		t.Fatal(r)
	}
}

func TestDraftCIObserverContinuation(t *testing.T) {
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
	t.Run("checkout boundary", func(t *testing.T) {
		f := newCIFixture(t)
		raw := f.logs[21]
		const stamp = "2027-01-01T00:00:00.5Z "
		conflict := stamp + "[command]/usr/bin/git log -1 --format=%H\n" + stamp + f.Head + "\n"
		next := "##[group]" + ciFixtureSteps("linux-0")[2]["name"].(string) + "\n"
		boundary := "2027-01-01T00:00:01Z " + next + "2027-01-01T00:00:01.01Z ##[endgroup]\n"
		const later = "2027-01-01T00:00:04Z project output\n"
		for _, job := range []ciJSON{f.responses["actions/jobs/21"].(ciJSON), f.list("jobs")[1]} {
			job["steps"].([]ciJSON)[0]["started_at"] = "2026-12-31T23:59:58Z"
		}
		const setup = "2026-12-31T23:59:59Z runner setup\n"
		const start = "2027-01-01T00:00:00Z "
		for name, prefix := range map[string]string{
			"prefix command":            start + "[command]/usr/bin/git checkout other\n",
			"prefix oid":                start + f.Head + "\n",
			"valid setup":               setup,
			"setup overlap":             start + "runner setup complete\n",
			"premature checkout":        setup + "2026-12-31T23:59:59Z ##[group]Run actions/checkout@" + checkoutPin + "\n",
			"backdated before checkout": "2027-01-01T00:00:00Z setup complete\n" + setup,
			"backdated during setup":    setup + "2026-12-31T23:59:58Z earlier\n",
			"malformed checkout prefix": setup + "bad ##[group]Run actions/checkout@" + checkoutPin + "\n",
		} {
			t.Run(name, func(t *testing.T) {
				f.logs[21] = prefix + raw + later
				f.Policy.Deadline = f.nowAt.Add(time.Second)
				if r := f.result(); (r.Disposition == "green") != (name == "valid setup" || name == "setup overlap") {
					t.Fatal(r.Disposition)
				}
			})
		}
		for name, tail := range map[string]string{"clean later output": "", "backdated command": conflict, "backdated oid": stamp + f.Head + "\n", "malformed late boundary": "bad ##[endgroup]\n", "late repeated group": "2027-01-01T00:00:05Z " + next} {
			t.Run(name, func(t *testing.T) {
				f.logs[21] = raw + later + tail
				f.Policy.Deadline = f.nowAt.Add(time.Second)
				r := f.result()
				if (r.Disposition == "green") != (tail == "") {
					t.Fatal(r.Disposition)
				}
			})
		}
		beforeOutput, _, found := strings.Cut(raw, "2027-01-01T00:00:02.234Z ")
		if !found {
			t.Fatal("missing later project output")
		}
		for name, marker := range map[string]string{
			"other pin":  "##[group]Run actions/checkout@" + f.Base,
			"ref":        "    ref: other",
			"input":      "  with:",
			"repository": "    repository: other/project",
			"revision":   f.Head,
			"checkout":   "[command]/usr/bin/git checkout other",
			"log":        "[command]/usr/bin/git log -1 --format=%H",
		} {
			t.Run("overlap "+name, func(t *testing.T) {
				for _, tc := range []struct {
					stamp string
					pass  bool
				}{
					{"2027-01-01T00:00:01.3Z ", false},
					{"2027-01-01T00:00:03Z ", true},
				} {
					f.logs[21] = beforeOutput + tc.stamp + marker + "\n"
					f.Policy.Deadline = f.nowAt.Add(time.Second)
					if r := f.result(); (r.Disposition == "green") != tc.pass {
						t.Fatal(tc.stamp, r.Disposition)
					}
				}
			})
		}
		const closeNext = "2027-01-01T00:00:01.2Z ##[endgroup]"
		const echo = "2027-01-01T00:00:01.15Z "
		t.Run("action label alone", func(t *testing.T) {
			f.logs[21] = strings.Replace(raw, "[command]/usr/bin/git log -1 --format=%H\n"+start+f.merge, "HEAD is now at "+f.merge+" merge", 1)
			f.Policy.Deadline = f.nowAt.Add(time.Second)
			if r := f.result(); r.Disposition == "green" {
				t.Fatal(r.Disposition)
			}
		})
		for name, input := range map[string]string{
			"unknown revision":     "    revision: " + f.Head,
			"unknown input":        "    other: git worktree add elsewhere",
			"incomplete input":     "    ref:",
			"empty environment":    "  env:",
			"environment path":     "  env:\n" + start + "    path: other",
			"environment command":  "  env:\n" + start + "    CI: git reset --hard",
			"environment revision": "  env:\n" + start + "    CANDIDATE_COMMIT: " + f.Head,
		} {
			t.Run(name, func(t *testing.T) {
				f.logs[21] = strings.Replace(raw, "##[endgroup]", input+"\n"+start+"##[endgroup]", 1)
				f.Policy.Deadline = f.nowAt.Add(time.Second)
				if r := f.result(); r.Disposition == "green" {
					t.Fatal(r.Disposition)
				}
			})
		}
		const file = "git-credentials-12345678-1234-1234-1234-123456789abc.config"
		const hostFile = "/home/runner/work/_temp/" + file
		const containerFile = "/github/runner_temp/" + file
		const hostKey = "includeif.gitdir:/home/runner/work/project/project/.git.path"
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
		full := strings.Join([]string{
			"    token: ***", "    ssh-strict: true", "    ssh-user: git", "    clean: true",
			"    sparse-checkout-cone-mode: true", "    fetch-depth: 1", "    fetch-tags: false",
			"    show-progress: true", "    lfs: false", "    submodules: false", "    set-safe-directory: true",
			"  env:", "    GOTOOLCHAIN: local", "##[endgroup]",
			"Syncing repository: example/project", "##[group]Getting Git version info",
			"[command]/usr/bin/git version", "git version 2.52.0", "##[endgroup]",
			"Temporarily overriding HOME='/home/runner/work/_temp/home' before making global git config changes",
			"Adding repository directory to the temporary git global config as a safe directory",
			"[command]/usr/bin/git config --global --add safe.directory /home/runner/work/project/project",
			"##[group]Initializing the repository", git + "init /home/runner/work/project/project",
			`hint: will change to "main" in Git 3.0. To configure the initial branch name`,
			`hint: Disable this message with "git config set advice.defaultBranchName false"`,
			"Initialized empty Git repository in /home/runner/work/project/project/.git/",
			"[command]/usr/bin/git remote add origin https://github.com/example/project", "##[endgroup]",
			"##[group]Disabling automatic garbage collection", "[command]/usr/bin/git config --local gc.auto 0", "##[endgroup]",
			"##[group]Setting up auth", queries, origins,
			git + "config --file " + hostFile + " http.https://github.com/.extraheader AUTHORIZATION: basic ***",
			git + "config --local includeIf.gitdir:/home/runner/work/project/project/.git.path " + hostFile,
			git + "config --local includeIf.gitdir:/github/workspace/.git.path " + containerFile,
			"##[endgroup]", "##[group]Fetching the repository",
			"[command]/usr/bin/git -c protocol.version=2 fetch --no-tags --prune --no-recurse-submodules --progress --depth=1 origin +" + f.merge + ":refs/remotes/pull/4/merge",
			"From https://github.com/example/project", " * [new ref]         " + f.merge + " -> pull/4/merge", "##[endgroup]",
			"##[group]Determining the checkout info", "##[endgroup]",
			"[command]/usr/bin/git sparse-checkout disable", "[command]/usr/bin/git config --local --unset-all extensions.worktreeConfig",
			"##[group]Checking out the ref", "[command]/usr/bin/git checkout --progress --force refs/remotes/pull/4/merge",
			"Note: switching to 'refs/remotes/pull/4/merge'.", "You are in 'detached HEAD' state. You can look around, make experimental",
			"  git switch -c <new-branch-name>", "Or undo this operation with:", "  git switch -",
			"Turn off this advice by setting config variable advice.detachedHead to false",
			"HEAD is now at " + f.merge[:7] + " Merge " + f.Head + " into " + f.Base, "##[endgroup]",
			git + "log -1 --format=%H", f.merge, removal,
		}, "\n"+start)
		runner := func(log, oid, body string) string {
			return strings.Replace(log, "##[endgroup]\n"+start+git+"log -1 --format=%H\n"+start+oid, body, 1)
		}
		t.Run("direct runner", func(t *testing.T) {
			direct := f.logs[25]
			defer func() { f.logs[25] = direct }()
			f.logs[21] = raw
			body := strings.NewReplacer(
				"GOTOOLCHAIN: local", "CANDIDATE_COMMIT: "+f.Head,
				"--progress --depth=1 origin +"+f.merge+":refs/remotes/pull/4/merge", "--depth=1 origin "+f.Head,
				" * [new ref]         "+f.merge+" -> pull/4/merge", " * branch            "+f.Head+" -> FETCH_HEAD",
				"refs/remotes/pull/4/merge", f.Head,
				f.merge+"\n", f.Head+"\n",
				f.merge[:7]+" Merge "+f.Head+" into "+f.Base, f.Head[:7]+" subject",
			).Replace(full)
			body = strings.ReplaceAll(body, "/usr/bin/git ", "/opt/homebrew/bin/git ")
			log := runner(direct, f.Head, body)
			log = strings.Replace(log, closeNext, echo+"  env:\n"+echo+"    CANDIDATE_COMMIT: "+f.Head+"\n"+closeNext, 1)
			for _, tc := range []struct {
				from, to string
				pass     bool
			}{
				{"subject", "subject", true},
				{"subject", "Improve Git compatibility", true},
				{"subject", "Handle repositories where HEAD is missing", true},
				{"subject", "Validate checkout markers through the next runner input group and corroborate HEAD", true},
				{"subject", "notice: HEAD is now at " + f.Base[:7], false},
				{"subject", "notice: git switch other", false},
				{"subject", "[command]git co other", false},
				{"subject", "notice: path: other", false},
				{f.Head + " -> FETCH_HEAD", f.Base + " -> FETCH_HEAD", false},
			} {
				f.logs[25] = strings.Replace(log, tc.from, tc.to, 1)
				f.Policy.Deadline = f.nowAt.Add(time.Second)
				if r := f.result(); (r.Disposition == "green") != tc.pass || tc.pass && ciFind(t, r, "release-candidate (ubuntu-latest, linux_amd64)").Tested != f.Head {
					t.Errorf("%q: %s", tc.to, r.Disposition)
				}
			}
		})
		const removing = "##[group]Removing auth"
		for name, replacement := range map[string][2]string{
			"wrong init banner":        {"repository in /home/runner/work/project/project/.git/", "repository in /other/project/.git/"},
			"unsafe init":              {"init /home", "init /../home"},
			"extra init argument":      {"init /home", "init --bare /home"},
			"extra progress":           {"--progress --depth", "--progress --progress --depth"},
			"unmasked header":          {"basic ***", "basic visible"},
			"unconfirmed cleanup file": {removal, strings.ReplaceAll(removal, "123456789abc.config", "123456789def.config")},
			"missing setup include":    {git + "config --local includeIf.gitdir:/github/workspace/.git.path " + containerFile + "\n" + start, ""},
			"wrong cleanup file":       {"--unset " + hostKey + " " + hostFile, "--unset " + hostKey + " " + containerFile},
			"wrong cleanup query":      {"--get-all " + containerKey, "--get-all " + hostKey},
			"wrong cleanup output":     {"Removing credentials config '" + hostFile + "'", "Removing credentials config '" + containerFile + "'"},
			"missing cleanup close":    {removal, strings.TrimSuffix(removal, "\n"+start+"##[endgroup]")},
			"empty cleanup":            {removal, removing + "\n" + start + "##[endgroup]"},
			"repeated cleanup":         {removal, removal + "\n" + start + removal},
			"late cleanup":             {removing, "other output\n" + start + removing},
			"cleanup config":           {removing, removing + "\n" + start + git + "config --local gc.auto 0"},
			"cleanup checkout":         {removing, removing + "\n" + start + git + "checkout --force " + f.merge},
			"cleanup unrelated git":    {removing, removing + "\n" + start + git + "version"},
			"cleanup revision":         {removing, removing + "\n" + start + f.merge},
			"cleanup path":             {removing, removing + "\n" + start + "path: other"},
			"after cleanup":            {removal, removal + "\n" + start + git + "log -1 --format=%H"},
			"supported runner":         {},
			"wrong pull":               {"pull/4/merge", "pull/5/merge"},
			"wrong fetch":              {"+" + f.merge, "+" + f.Head},
			"conflicting fetch scope":  {f.merge + " -> pull/4/merge", "refs/pull/5/merge -> pull/5/merge"},
			"unsupported fetch row":    {"[new ref]         " + f.merge, "[new branch]      main"},
			"invalid fetch source":     {f.merge + " ->", "invalid ->"},
			"wrong fetch destination":  {"-> pull/4/merge", "-> pull/5/merge"},
			"wrong fetch output":       {f.merge + " ->", f.Base + " ->"},
			"wrong merge subject":      {"into " + f.Base, "into " + f.Head},
			"extra config argument":    {"gc.auto 0", "gc.auto 0 --file other"},
		} {
			t.Run(name, func(t *testing.T) {
				body := strings.Replace(full, replacement[0], replacement[1], 1)
				if name != "supported runner" && body == full {
					t.Fatal("fixture unchanged")
				}
				f.logs[21] = runner(raw, f.merge, body)
				f.Policy.Deadline = f.nowAt.Add(time.Second)
				if r := f.result(); (r.Disposition == "green") != (name == "supported runner") || name == "supported runner" && ciFind(t, r, "linux-0").Tested != f.merge {
					t.Fatal(r.Disposition)
				}
			})
		}
		const lateEcho = "2027-01-01T00:00:02.1Z "
		const lateClose = "2027-01-01T00:00:02.2Z ##[endgroup]"
		const sparse = "git sparse-checkout set only-this"
		headAt := "HEAD is now at " + f.Head + " other commit"
		for _, tc := range []struct {
			name, beforeLog, afterOID, nextInput, laterOutput string
			pass                                              bool
		}{
			{name: "before repository", beforeLog: "Syncing repository: other/project"},
			{name: "before worktree variable", beforeLog: "GIT_WORK_TREE=other"},
			{name: "before bare switch", beforeLog: "git switch -"},
			{name: "before worktree", beforeLog: "[command]/usr/bin/git worktree add other"},
			{name: "premature cleanup", beforeLog: "##[group]Removing auth"},
			{name: "sparse heading", beforeLog: "##[group]Setting up sparse checkout"},
			{name: "LFS heading", beforeLog: "##[group]Fetching LFS objects"},
			{name: "submodule heading", beforeLog: "##[group]Fetching submodules"},
			{name: "REST heading", beforeLog: "##[group]Downloading the repository using the GitHub REST API"},
			{name: "before sparse", beforeLog: sparse},
			{name: "before global option", beforeLog: "git -C other checkout --force " + f.merge},
			{name: "before alias", beforeLog: "[command]git co other"},
			{name: "fake executable", beforeLog: "[command]git -C other /usr/bin/git log -1 --format=%H"},
			{name: "extra checkout args", beforeLog: "[command]/usr/bin/git checkout --progress --force " + f.merge + " -- path"},
			{name: "wrong checkout", beforeLog: "[command]/usr/bin/git checkout --force " + f.Head},
			{name: "malformed disable", beforeLog: "[command]/usr/bin/git sparse-checkout disable other"},
			{name: "embedded oid", beforeLog: "notice: tested " + f.Head},
			{name: "embedded label", beforeLog: "notice: HEAD is now at " + f.Head[:8]},
			{name: "second label", beforeLog: "HEAD is now at " + f.merge[:7] + " HEAD=" + f.Head[:7]},
			{name: "second oid", beforeLog: "HEAD is now at " + f.merge[:7] + " other " + f.Head},
			{name: "head assignment", beforeLog: "HEAD=" + f.Head},
			{name: "matching labels", beforeLog: "HEAD: " + f.merge + "\n" + start + "HEAD is now at " + f.merge[:8] + " merge", pass: true},
			{name: "next incomplete with", nextInput: lateEcho + "  env:"},
			{name: "next incomplete value", nextInput: lateEcho + "    go-version-file:"},
			{name: "next embedded label", nextInput: lateEcho + "    other: HEAD=" + f.Head[:7]},
			{name: "post embedded label", afterOID: "notice: HEAD is now at " + f.Head[:7]},
			{name: "closed inputs sparse", beforeLog: "    sparse-checkout: only-this"},
			{name: "post OID sparse", afterOID: sparse},
			{name: "post OID worktree", afterOID: "/usr/bin/git worktree add other"},
			{name: "next sparse", nextInput: echo + sparse},
			{name: "late next repository", nextInput: lateEcho + "    repository: other/project"},
			{name: "post OID labeled revision", afterOID: headAt},
			{name: "next labeled revision", nextInput: echo + headAt},
			{name: "conflicting action revision", beforeLog: headAt},
			{name: "matching full action revision", beforeLog: "HEAD is now at " + f.merge + " merge", pass: true},
			{name: "valid action and extended next inputs", pass: true,
				beforeLog: "[command]/usr/bin/git sparse-checkout disable\n" + start +
					"[command]/usr/bin/git checkout --progress --force " + f.merge + "\n" + start +
					"HEAD is now at " + f.merge[:7] + " merge",
				nextInput:   lateEcho + "    go-version-file: go.mod\n" + lateEcho + "  env:\n" + lateEcho + "    CI: true",
				laterOutput: "2027-01-01T00:00:03Z " + sparse + "\n" + later},
		} {
			t.Run(tc.name, func(t *testing.T) {
				log := raw
				if tc.beforeLog != "" {
					log = strings.Replace(log, "[command]", tc.beforeLog+"\n"+start+"[command]", 1)
				}
				if tc.afterOID != "" {
					log = strings.Replace(log, start+f.merge+"\n", start+f.merge+"\n"+stamp+tc.afterOID+"\n", 1)
				}
				if tc.nextInput != "" {
					log = strings.Replace(log, closeNext, echo+"  with:\n"+tc.nextInput+"\n"+lateClose, 1)
				}
				f.logs[21] = log + tc.laterOutput
				f.Policy.Deadline = f.nowAt.Add(time.Second)
				if r := f.result(); (r.Disposition == "green") != tc.pass || tc.pass && ciFind(t, r, "linux-0").Tested != f.merge {
					t.Fatal(r.Disposition)
				}
			})
		}
		for name, input := range map[string]string{
			"repository": "    repository: other/project",
			"ref":        "    ref: other",
			"checkout":   "git checkout other",
			"revision":   f.Head,
			"valid":      "    go-version: 1.27",
		} {
			t.Run("next group "+name, func(t *testing.T) {
				log := strings.Replace(raw, "[command]", "[command]/usr/bin/git checkout --force "+f.merge+"\n"+start+"[command]", 1)
				f.logs[21] = setup + strings.Replace(log, closeNext, echo+"  with:\n"+echo+input+"\n"+echo+"  env:\n"+echo+"    CI: true\n"+closeNext, 1)
				f.Policy.Deadline = f.nowAt.Add(time.Second)
				if r := f.result(); (r.Disposition == "green") != (name == "valid") {
					t.Fatal(r.Disposition)
				}
			})
		}
		for name, gap := range map[string]string{
			"post OID checkout": stamp + "git checkout other\n",
			"post OID path":     stamp + "    path: other\n",
			"post OID heading":  stamp + "  ##[group]Run misleading\n",
			"valid":             "", "malformed": "bad row\n", "later git": conflict,
			"hidden": "bad row\n" + conflict, "false group": stamp + "##[group]Run misleading\n" + conflict,
			"early next":            stamp + next + conflict,
			"complete false group":  boundary + strings.ReplaceAll(conflict, stamp, "2027-01-01T00:00:01.02Z "),
			"malformed after close": boundary + "bad row\n", "repeated boundary": boundary,
			"false next": "2027-01-01T00:00:01Z " + next + strings.ReplaceAll(conflict, stamp, "2027-01-01T00:00:01Z "),
		} {
			t.Run(name, func(t *testing.T) {
				f.logs[21] = strings.Replace(raw, "2027-01-01T00:00:01.123Z", gap+"2027-01-01T00:00:01.123Z", 1)
				f.Policy.Deadline = f.nowAt.Add(time.Second)
				r := f.result()
				if (r.Disposition == "green") != (gap == "") || gap == "" && ciFind(t, r, "linux-0").Tested != f.merge {
					t.Fatal(r.Disposition)
				}
			})
		}
	})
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
