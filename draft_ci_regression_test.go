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
	switch grant {
	case "pre-seal":
		_, brief := planningFixture(t, "")
		source := planningGit{dir: brief.Source}
		format := fixtureValue(source.checkBase(brief))
		setup, book, err := fixtureValue(projectAt(brief.Source)).verified()
		fixtureOK(err)
		fixtureOK(brief.validate())
		brief.PublicationAuthorized = true
		job := fixtureValue(createPlan(fixtureValue(jobsDirectory()), brief, setup, book, source, format, nil))
		writeDraft(t, job, fixtureSpec)
		approval := reviewDraft(t, job)
		dest := fixtureDraftIntent(brief)
		auth := leadTranscriptAuthorization{true, &leadTranscriptOwnerGrant{job.JobID, job.BaseID, approval.Binding.SHA256, "host delivery", dest.Repository, dest.PushEndpoint, dest.BaseRef, dest.TopicRef, true, true}}
		approval.Decision = continuationDigest(auth)
		fixtureOK(saveJSON(job.directory(), draftDecisionFile, auth))
		planSuccess(t, approval, &p, "seal", job.JobID)
	case "rounds":
		_, brief := managedPlanningFixtureWithReviews(t, true, []string{"verify", "literal"})
		brief.DraftIntent = fixtureDraftIntent(brief)
		brief.Limits = planningLimits{new(int64), new(int64(142)), ""}
		var prepared preparedPlan
		planSuccess(t, brief, &prepared, "prepare")
		writeDraft(t, prepared, fixtureSpec)
		approval := reviewDraft(t, prepared)
		approval.Consumption = planningConsumption{new(int64), new(int64(22))}
		approval.DraftOwnerResponse = "1"
		approval.DraftReviewSHA256 = draftReviewHash(prepared.legacyRoundsDigest(approval.Binding))
		seedHistoricalDraftSeal(t, prepared, approval)
		planSuccess(t, approval, &p, "seal", prepared.JobID)
	default:
		_, brief := sandboxFixture(t, "2", "success", reviewFixtureConfig)
		brief.RequiredChecks = []string{"literal arguments"}
		brief.DraftIntent = fixtureDraftIntent(brief)
		p = approveImplementation(t, brief, 90, 3)
	}
	d := ciDelivery{Job: p.JobID, Decision: p.Approval.Decision, Original: p.BaseID, Destination: *fixtureDraftIntent(p.planningBrief), Draft: new(route == "draft"), Store: filepath.Join(p.directory(), "delivery.git")}
	d.PR = continuationDraft{9, 4, "PR_node", "https://" + d.Destination.Repository + "/pull/4"}
	fixtureOK(os.CopyFS(d.Store, os.DirFS(filepath.Join(p.Checkout, ".git"))))
	git(t, d.Store, "config", "core.bare", "true")
	g := planningGit{dir: d.Store, bare: true}
	commit := func(name string, args ...string) string {
		return strings.TrimSpace(fixtureValue(g.input(name, p.GitIdentity.environment(), append([]string{"commit-tree"}, args...)...)))
	}
	candidate := commit("candidate", p.CommitID+"^{tree}", "-p", p.CommitID)
	d.Base = commit("accepted base", p.BaseID+"^{tree}", "-p", p.BaseID)
	d.Head = commit("final", p.BaseID+"^{tree}", "-p", candidate, "-p", d.Base)
	merge := commit("tested", d.Head+"^{tree}", "-p", d.Base, "-p", d.Head)
	fixtureValue(g.output("update-ref", p.branchRef(), d.Head))
	store := fixtureValue(continuationStoreIdentity(d.Store, d.Store))
	i := publicationIntent{JobID: p.JobID, HandoffSHA256: handoffDigest(p), Decision: d.Decision, DraftReviewSHA256: p.Approval.DraftReviewSHA256, Destination: d.Destination, SpecCommit: p.CommitID, SpecPath: p.SpecPath, SpecSHA256: p.Approval.Binding.SHA256, SpecEntry: fixtureValue(p.git().output("ls-tree", "-z", p.CommitID, "--", p.SpecPath)), StoreIdentity: store}
	i.Kind, i.Base, i.Old, i.New = "push", d.Base, candidate, d.Head
	i.Outgoing = &draftInspection{d.Head, fixtureValue(continuationPatchDigest(t.Context(), d.Store, d.Base, d.Head)), true, true, "accepted"}
	refs := continuationObservation{Draft: d.PR, Repository: d.Destination.Repository, BaseRepositoryID: 9, TopicRepositoryID: 9, BaseRef: d.Destination.BaseRef, TopicRef: d.Destination.TopicRef, DefaultRef: "refs/heads/main", Base: d.Base, Topic: i.Old, GitBase: d.Base, GitTopic: i.Old, State: "open", IsDraft: *d.Draft}
	i.Before.Refs = refs
	if route == "follow-up" {
		attempt := repairAttempt{
			repairIntent: repairIntent{
				ID: strings.Repeat("a", 64), repairTrigger: repairTrigger{candidate, d.Base, "follow_up"},
				Seed: candidate, Decision: "approved follow-up", Evidence: "bound ready PR",
				Carried: p.Approval.Consumption, ValidationRemaining: p.Limits.CorrectionsPerCategory, ReviewRemaining: p.Limits.CorrectionsPerCategory,
			},
			Job: "linked", PreparedSHA256: strings.Repeat("b", 64), Claim: strings.Repeat("c", 64),
			Closed: &repairClosure{Consumption: p.Approval.Consumption, Validation: new(int64), Review: new(int64), Evidence: "accepted"},
		}
		record := repairRecord{
			Version: 1, HandoffSHA256: handoffDigest(p), Repository: d.Destination.Repository, RepositoryID: d.PR.RepositoryID,
			PRNumber: d.PR.Number, PRID: d.PR.NodeID, PRURL: d.PR.URL, Publication: d.Decision, Attempts: []repairAttempt{attempt},
		}
		fixtureOK(saveJSON(p.directory(), repairRecordFile, record))
		i.Continuation = &continuationPushIntent{ReservationSHA256: record.intentDigest(0), NewJob: attempt.Job, NewHandoffSHA256: attempt.Claim}
	}
	f := rawCIFixture(t, d, merge)
	var input ciJSON
	fixtureOK(json.Unmarshal(fixtureValue(json.Marshal(f.ciDelivery)), &input))
	input["route"] = route
	refs.Topic, refs.GitTopic = d.Head, d.Head
	confirmation := publicationDisposition{IntentSHA256: continuationDigest(i), Outcome: "confirmed", After: publicationObservation{Refs: refs}}
	journal := ciInitialPublication(t, p, i)
	journal.Effects = append(journal.Effects, publicationEffect{Intent: i, Disposition: &confirmation})
	fixtureOK(replaceJSON(p.directory(), publicationFile, ".publication-", journal, true))
	input["confirmation"] = confirmation
	return f, input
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
	for _, route := range []string{"draft", "follow-up"} {
		t.Run(route, func(t *testing.T) {
			f, input := ciCaller(t, route)
			dir := filepath.Dir(f.Store)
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
						in["accepted_base"], r.Base, r.GitBase = f.Original, f.Original, f.Original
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
			last.Intent.Base = f.Original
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
	for _, tc := range []struct{ grant, route string }{{"rounds", "draft"}, {"pre-seal", "draft"}, {"pre-seal", "follow-up"}} {
		t.Run(tc.grant+"/"+tc.route, func(t *testing.T) {
			f, in := ciRecordedCaller(t, tc.route, tc.grant)
			dir := filepath.Dir(f.Store)
			before := contents(t, filepath.Join(dir, publicationFile))
			for _, state := range []string{"original", "changed", "absent"} {
				pass := state == "original"
				if state == "changed" {
					var changed ciJSON
					fixtureOK(readJobJSON(dir, draftDecisionFile, &changed))
					if tc.grant == "pre-seal" {
						changed["owner"].(ciJSON)["endpoint"] = f.Destination.PushEndpoint + "/elsewhere"
					} else {
						changed["response"] = "no"
					}
					fixtureOK(saveJSON(dir, draftDecisionFile, changed))
				}
				if state == "absent" {
					fixtureOK(os.Remove(filepath.Join(dir, draftDecisionFile)))
				}
				f.refsRead = 0
				var out, diag bytes.Buffer
				c := cli{ciReads: &f.ciReads, in: bytes.NewReader(fixtureValue(json.Marshal(in))), out: &out, err: &diag}
				if (c.run([]string{"job", "observe-draft-ci", tc.route}) == 0) != pass || !pass && f.refsRead != 0 || contents(t, filepath.Join(dir, publicationFile)) != before {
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
		for name, gap := range map[string]string{
			"valid": "", "malformed": "bad row\n", "later git": conflict,
			"hidden": "bad row\n" + conflict, "false group": stamp + "##[group]Run misleading\n" + conflict,
			"early next": stamp + next + conflict,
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
