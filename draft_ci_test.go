package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var ciTestRoot = fixtureValue(os.Getwd())

type ciJSON = map[string]any
type ciFixture struct {
	ciDelivery
	ciReads
	merge        string
	nowAt        time.Time
	responses    map[string]any
	rows         []ciJSON
	logs         map[int64]string
	refsRead     int
	change       int
	pendingUntil time.Time
	flipAttempt  bool
}

func newCIFixture(t *testing.T) *ciFixture {
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "topic")
	git(t, dir, "config", "user.name", "Fixture")
	git(t, dir, "config", "user.email", "fixture@example.invalid")
	commit := func(s string) string {
		git(t, dir, "commit", "--allow-empty", "-qm", s)
		return strings.TrimSpace(git(t, dir, "rev-parse", "HEAD"))
	}
	b, base, h := commit("B"), commit("T"), commit("H")
	m := strings.TrimSpace(git(t, dir, "commit-tree", h+"^{tree}", "-p", base, "-p", h, "-m", "merge"))
	draft := true
	d := ciDelivery{Job: "plan-example", Decision: "accepted", Destination: draftIntent{"github.com/example/project", "https://github.com/example/project", "https", "refs/heads/main", "refs/heads/topic"}, Store: dir, PR: continuationDraft{9, 4, "PR_node", "https://github.com/example/project/pull/4"}, Draft: &draft, Original: b, Base: base, Head: h}
	return rawCIFixture(t, d, m)
}
func rawCIFixture(t *testing.T, d ciDelivery, merge string) *ciFixture {
	t.Helper()
	f := &ciFixture{ciDelivery: d, merge: merge, nowAt: time.Unix(100, 0), responses: map[string]any{}, logs: map[int64]string{}}
	f.Policy = ciPolicy{Profile: "wranglr", App: 1, Checks: 2, Deadline: f.nowAt.Add(time.Second), Additional: map[string]ciGate{}}
	f.now = func() time.Time { return f.nowAt }
	f.sleep = func(wait time.Duration) { f.nowAt = f.nowAt.Add(wait) }
	host, repo, _ := strings.Cut(d.Destination.Repository, "/")
	api := "https://" + host + "/api/v3/"
	if host == "github.com" {
		api = "https://api.github.com/"
	}
	root := "repos/" + repo
	f.refs = func(_ context.Context, dest draftIntent, o *continuationObservation) error {
		f.refsRead++
		h := f.Head
		if f.refsRead == f.change {
			h = f.Base
		}
		return parseContinuationRefs([]byte(f.Base+"\t"+dest.BaseRef+"\n"+h+"\t"+dest.TopicRef+"\n"), dest, o)
	}
	f.api = func(ctx context.Context, h, path string, out any) error {
		if _, ok := ctx.Deadline(); !ok || h != host || !(path == root || strings.HasPrefix(path, root+"/")) {
			t.Fatal("unbounded or unscoped read", path)
		}
		key := strings.TrimPrefix(strings.TrimPrefix(path, root), "/")
		data, ok := f.responses[key]
		if !ok {
			return errors.New("unavailable")
		}
		raw := fixtureValue(json.Marshal(data))
		if f.flipAttempt && key == "actions/runs/12" {
			data.(ciJSON)["run_attempt"] = 3
		}
		return json.Unmarshal(raw, out)
	}
	f.log = func(_ context.Context, _ ciDelivery, id int64) ([]byte, error) { return []byte(f.logs[id]), nil }
	f.rollup = func(_ context.Context, _ ciDelivery) ([]byte, error) {
		rows := f.rows
		if f.nowAt.Before(f.pendingUntil) {
			rows = nil
		}
		contexts := ciJSON{"nodes": rows, "totalCount": len(rows), "pageInfo": ciJSON{"hasNextPage": false}}
		commit := ciJSON{"oid": d.Head, "statusCheckRollup": ciJSON{"contexts": contexts}}
		pull := ciJSON{"id": d.PR.NodeID, "headRefOid": d.Head, "commits": ciJSON{"nodes": []ciJSON{{"commit": commit}}}}
		return json.Marshal(ciJSON{"data": ciJSON{"repository": ciJSON{"pullRequest": pull}}})
	}
	repository := ciJSON{"id": d.PR.RepositoryID, "full_name": repo, "default_branch": "main"}
	f.responses[""] = repository
	side := func(ref, oid string) ciJSON {
		return ciJSON{"ref": strings.TrimPrefix(ref, "refs/heads/"), "sha": oid, "repo": repository}
	}
	pr := ciJSON{"number": d.PR.Number, "node_id": d.PR.NodeID, "html_url": d.PR.URL, "draft": *d.Draft, "state": "open", "base": side(d.Destination.BaseRef, d.Base), "head": side(d.Destination.TopicRef, d.Head)}
	f.responses[fmt.Sprintf("pulls/%d", d.PR.Number)] = pr
	f.responses["git/commits/"+merge] = ciJSON{"sha": merge, "parents": []ciJSON{{"sha": d.Base}, {"sha": d.Head}}}
	workflow := fixtureValue(os.ReadFile(filepath.Join(ciTestRoot, checksPath)))
	for _, oid := range []string{d.Head, merge} {
		f.responses["contents/"+checksPath+"?ref="+oid] = ciJSON{"path": checksPath, "encoding": "base64", "content": base64.StdEncoding.EncodeToString(workflow)}
	}
	app := ciJSON{"id": 1, "slug": "github-actions"}
	f.responses["actions/workflows/2"] = ciJSON{"id": 2, "path": checksPath}
	run := ciJSON{"id": 12, "head_branch": strings.TrimPrefix(d.Destination.TopicRef, "refs/heads/"), "head_sha": d.Head, "run_attempt": 2, "workflow_id": 2, "path": checksPath, "event": "pull_request", "repository": repository, "head_repository": repository, "check_suite_id": 11, "pull_requests": []ciJSON{pr}}
	f.responses["actions/runs/12"] = run
	f.responses["actions/runs/12/attempts/2"] = ciCopy(run)
	f.responses["check-suites/11"] = ciJSON{"id": 11, "head_sha": d.Head, "app": app, "repository": repository, "pull_requests": []ciJSON{pr}}
	var jobs, checks []ciJSON
	release := "release-candidate (ubuntu-latest, linux_amd64)"
	f.Policy.Additional[release] = ciGate{Workflow: 2, Path: checksPath, Digest: checksDigest, Pin: checkoutPin, Direct: true}
	for n, name := range []string{linuxGate, "linux-0", "linux-1", macGate, "plugin-check", release, "macos-0", "macos-1"} {
		id := int64(n + 20)
		details := fmt.Sprintf("https://%s/actions/runs/12/job/%d", d.Destination.Repository, id)
		f.rows = append(f.rows, ciJSON{"__typename": "CheckRun", "name": name, "id": fmt.Sprint("CHECK_", id), "detailsUrl": details, "status": "COMPLETED", "conclusion": "SUCCESS", "isRequired": name == release})
		check := ciJSON{"node_id": fmt.Sprint("CHECK_", id), "id": id + 100, "name": name, "details_url": details, "app": app, "check_suite": ciJSON{"id": 11}, "head_sha": d.Head, "status": "completed", "conclusion": "success"}
		checks = append(checks, ciCopy(check))
		path := fmt.Sprintf("check-runs/%d", id+100)
		f.responses[path] = check
		steps := ciFixtureSteps(name)
		job := ciJSON{"id": id, "name": name, "run_attempt": 2, "run_id": 12, "head_sha": d.Head, "html_url": details, "check_run_url": api + root + "/" + path, "steps": steps, "status": "completed", "conclusion": "success"}
		jobs = append(jobs, ciCopy(job))
		f.responses[fmt.Sprintf("actions/jobs/%d", id)] = job
		if len(steps) > 2 {
			oid := merge
			if name == release {
				oid = d.Head
			}
			f.logs[id] = f.checkoutLog(name, steps[2]["name"].(string), oid)
		}

	}
	f.responses["actions/runs/12/attempts/2/jobs?per_page=100&page=1"] = ciJSON{"jobs": jobs, "total_count": len(jobs)}
	f.responses["check-suites/11/check-runs?filter=all&per_page=100&page=1"] = ciJSON{"check_runs": checks, "total_count": len(checks)}
	return f
}
func (f *ciFixture) result() ciResult { return (cli{ciReads: &f.ciReads}).pollCI(f.ciDelivery, false) }
func (f *ciFixture) fail(n int) {
	f.rows[n]["conclusion"] = "FAILURE"
	f.responses[fmt.Sprintf("actions/jobs/%d", 20+n)].(ciJSON)["conclusion"] = "failure"
	f.list("jobs")[n]["conclusion"] = "failure"
	f.list("check_runs")[n]["conclusion"] = "failure"
	f.responses[fmt.Sprintf("check-runs/%d", 120+n)].(ciJSON)["conclusion"] = "failure"
}
func TestDraftCIObserverEvidence(t *testing.T) {
	t.Run("raw regressions", ciRawRegressions)
	t.Run("checkout proof", ciCheckoutProof)
	t.Run("signed log hops", checkCILogHops)
	t.Run("other workflow", checkIndependentWorkflow)
	f := newCIFixture(t)
	if r := f.result(); r.Disposition != "green" || len(r.Gates) != 8 || r.Source != f.Head || f.Base == f.Original {
		t.Fatalf("%+v", r)
	}
	t.Run("merge workflow digest", func(t *testing.T) {
		f := rawCIFixture(t, f.ciDelivery, f.merge)
		f.responses["contents/"+checksPath+"?ref="+f.merge].(ciJSON)["content"] = "eA=="
		checkCIUnverified(t, f.result(), "macos-1", "checkout evidence")
	})
	t.Run("runner cleanup", func(t *testing.T) {
		steps := ciFixtureSteps("linux-0")
		post := func(i int) string { return "Post " + steps[i]["name"].(string) }
		withPosts := rawCIFixture(t, f.ciDelivery, f.merge)
		withPosts.appendSteps(0, "Complete job")
		withPosts.appendSteps(1, post(3), post(2), post(1), "Complete job")
		withPosts.appendSteps(7, post(1), "Complete job")
		if r := withPosts.result(); r.Disposition != "green" {
			t.Fatal(r)
		}
		withPosts.step(1, 6, "skipped") // setup-node
		withPosts.step(7, 4, "skipped") // checkout
		r := withPosts.result()
		checkCIUnverified(t, r, "linux-0", "required project steps")
		checkCIUnverified(t, r, "macos-1", "required project steps")
		for _, tail := range [][]string{{post(1), post(2)}, {post(2), post(2)}, {"Complete job", post(1)}} {
			bad := rawCIFixture(t, f.ciDelivery, f.merge)
			bad.appendSteps(1, tail...)
			checkCIUnverified(t, bad.result(), "linux-0", "required project steps")
		}
	})
	for _, n := range []int{0, 1, 2, 3, 6, 7} {
		name := f.rows[n]["name"].(string)
		reason := "required project steps"
		if n == 0 || n == 3 {
			reason = "Go aggregate step"
		} else {
			t.Run(name+" wrong command", func(t *testing.T) {
				f := rawCIFixture(t, f.ciDelivery, f.merge)
				for _, job := range f.jobCopies(n) {
					steps := job["steps"].([]ciJSON)
					steps[len(steps)-1]["name"] = "Run true"
				}
				checkCIUnverified(t, f.result(), name, reason)
			})
		}
		t.Run(name+" extra command", func(t *testing.T) {
			f := rawCIFixture(t, f.ciDelivery, f.merge)
			f.appendSteps(n, "Post Run ./scripts/check-cli")
			checkCIUnverified(t, f.result(), name, reason)
		})
	}
	for name, change := range map[string]func(*ciFixture){
		"stale":                       func(f *ciFixture) { f.responses["actions/jobs/24"].(ciJSON)["head_sha"] = f.Base },
		"missing macOS shard":         func(f *ciFixture) { f.rows = f.rows[:7] },
		"failed macOS shard":          func(f *ciFixture) { f.fail(6); f.step(6, 5, "failure") },
		"wrong macOS attempt":         func(f *ciFixture) { f.responses["actions/jobs/27"].(ciJSON)["run_attempt"] = 1 },
		"missing macOS checkout":      func(f *ciFixture) { delete(f.logs, 26) },
		"wrong macOS revision":        func(f *ciFixture) { f.logs[27] = strings.ReplaceAll(f.logs[27], f.merge, f.Head) },
		"skipped macOS shard command": func(f *ciFixture) { f.step(7, 3, "skipped") },
		"skipped macOS verification":  func(f *ciFixture) { f.step(3, 1, "skipped") },
		"missing shard":               func(f *ciFixture) { f.rows = append(f.rows[:2], f.rows[3:]...) },
		"missing approved":            func(f *ciFixture) { f.rows = append(f.rows[:5], f.rows[6:]...) },
		"wrong attempt":               func(f *ciFixture) { f.responses["actions/jobs/22"].(ciJSON)["run_attempt"] = 1 },
		"changing attempt":            func(f *ciFixture) { f.flipAttempt = true },
		"wrong merge": func(f *ciFixture) {
			for key := range f.responses {
				if strings.HasPrefix(key, "git/commits/") {
					f.responses[key].(ciJSON)["parents"] = []ciJSON{{"sha": f.Head}, {"sha": f.Base}}
				}
			}
		},
		"disagreeing shards": func(f *ciFixture) {
			other := strings.TrimSpace(git(t, f.Store, "commit-tree", f.Head+"^{tree}", "-p", f.Base, "-p", f.Head, "-m", "other merge"))
			for key := range f.responses {
				if oid, ok := strings.CutPrefix(key, "git/commits/"); ok {
					f.logs[22] = f.checkoutLog("linux-1", ciFixtureSteps("linux-1")[2]["name"].(string), other)
					f.responses["git/commits/"+other] = ciJSON{"sha": other, "parents": []ciJSON{{"sha": f.Base}, {"sha": f.Head}}}
					f.responses["contents/"+checksPath+"?ref="+other] = f.responses["contents/"+checksPath+"?ref="+oid]
					break
				}
			}
		},
		"outside checkout time": func(f *ciFixture) { f.logs[22] = strings.ReplaceAll(f.logs[22], "T00:00:00Z", "T00:00:03Z") },
		"wrong source association": func(f *ciFixture) {
			f.responses["actions/runs/12"].(ciJSON)["pull_requests"] = []ciJSON{{"number": 999}}
		},
		"other app": func(f *ciFixture) {
			f.responses["check-runs/122"].(ciJSON)["app"] = ciJSON{"id": 2, "slug": "github-actions"}
		},
		"truncated jobs": func(f *ciFixture) {
			f.responses["actions/runs/12/attempts/2/jobs?per_page=100&page=1"].(ciJSON)["total_count"] = 101
		},
		"required": func(f *ciFixture) {
			f.rows = append(f.rows, ciJSON{"__typename": "StatusContext", "context": "external", "isRequired": true})
		},
		"competing":        func(f *ciFixture) { f.rows = append(f.rows, f.rows[1]) },
		"wrong repository": func(f *ciFixture) { f.rows[3]["detailsUrl"] = "https://github.com/other/repo/actions/runs/12/job/23" },
		"late output": func(f *ciFixture) {
			f.logs[21] = strings.Replace(f.logs[21], "[command]", "##[group]Run project\n2027-01-01T00:00:00Z [command]", 1)
		},
		"remote movement":  func(f *ciFixture) { f.change = 2 },
		"handoff movement": func(f *ciFixture) { f.change = 3 },
	} {
		t.Run(name, func(t *testing.T) {
			f := newCIFixture(t)
			change(f)
			if r := f.result(); r.Disposition == "green" {
				t.Fatal(r)
			}
		})
	}
	for _, tc := range []struct {
		gate, child    string
		summary, shard int
	}{
		{linuxGate, "linux-0", 0, 1},
		{macGate, "macos-0", 3, 6},
	} {
		t.Run(tc.child+" different Checks run", func(t *testing.T) {
			f := rawCIFixture(t, f.ciDelivery, f.merge)
			run := ciCopy(f.responses["actions/runs/12"].(ciJSON))
			run["id"], run["check_suite_id"] = 42, 41
			f.responses["actions/runs/42"] = run
			f.responses["actions/runs/42/attempts/2"] = ciCopy(run)
			suite := ciCopy(f.responses["check-suites/11"].(ciJSON))
			suite["id"] = 41
			f.responses["check-suites/41"] = suite

			// Keep the child's job and check IDs, moving both memberships with it.
			n := tc.shard
			job := f.responses[fmt.Sprintf("actions/jobs/%d", 20+n)].(ciJSON)
			check := f.responses[fmt.Sprintf("check-runs/%d", 120+n)].(ciJSON)
			details := strings.Replace(job["html_url"].(string), "/runs/12/", "/runs/42/", 1)
			f.rows[n]["detailsUrl"] = details
			job["run_id"], job["html_url"] = 42, details
			check["check_suite"], check["details_url"] = ciJSON{"id": 41}, details
			move := func(page, dest, key string, row ciJSON) {
				rows := f.list(key)
				f.responses[page+"1"] = ciJSON{key: append(rows[:n], rows[n+1:]...), "total_count": len(rows) - 1}
				f.responses[dest+"1"] = ciJSON{key: []ciJSON{ciCopy(row)}, "total_count": 1}
			}
			move(ciJobsPage, strings.Replace(ciJobsPage, "/12/", "/42/", 1), "jobs", job)
			move(ciChecksPage, strings.Replace(ciChecksPage, "/11/", "/41/", 1), "check_runs", check)
			r := f.result()
			for _, name := range []string{tc.child, tc.gate} {
				checkCIUnverified(t, r, name, "jobs disagree on workflow run or attempt")
			}
		})
		t.Run(tc.child+" failure", func(t *testing.T) {
			f := rawCIFixture(t, f.ciDelivery, f.merge)
			f.fail(tc.summary)
			f.step(tc.summary, 1, "failure")
			f.fail(tc.shard)
			steps := ciFixtureSteps(tc.child)
			post := func(i int) string { return "Post " + steps[i]["name"].(string) }
			f.appendSteps(tc.shard, post(3), post(2), post(1), "Complete job")
			f.step(tc.shard, 5, "failure")
			f.step(tc.shard, 6, "skipped")
			f.step(tc.shard, 7, "skipped")
			id := int64(20 + tc.shard)
			f.logs[id] += ciFailureLog
			r := f.result()
			e := ciFind(t, r, tc.child)
			want := fmt.Sprintf("job %d step 6 at %s: Go test failure", id, f.merge)
			if e.Gate != tc.gate || e.ID != id || e.Kind != "project step failed" || e.Tested != f.merge || e.Diagnostic != want ||
				ciFind(t, r, tc.gate).Conclusion != "failure" || r.Disposition != "failed" {
				t.Fatal(r)
			}
		})
	}
}
func TestDraftCIObserverWait(t *testing.T) {
	t.Run("deadlines", ciDeadlines)
	f := newCIFixture(t)
	f.Policy.Deadline = time.Time{}
	f.pendingUntil = f.nowAt.Add(11 * time.Minute)
	if r := f.result(); r.Disposition != "green" || f.nowAt.Before(f.pendingUntil) {
		t.Fatal(r)
	}
	f.Policy.Deadline = f.nowAt.Add(43 * time.Second)
	f.pendingUntil = f.nowAt.Add(time.Minute)
	r := f.result()
	if r.Disposition != "deadline" || !f.nowAt.Equal(f.Policy.Deadline) || len(r.Gates) != 8 || r.Gates[0].Reason != "missing from PR rollup" || !strings.Contains(r.Next, "fresh binding") {
		t.Fatal(r)
	}
	f.Policy.Deadline = time.Time{}
	if f.result().Disposition != "green" {
		t.Fatal("resume failed")
	}
	old := f.Head
	git(t, f.Store, "commit", "--allow-empty", "-qm", "new accepted head")
	f.Head = strings.TrimSpace(git(t, f.Store, "rev-parse", "HEAD"))
	// Advance the authorized and live pins together while the transport
	// still serves the predecessor's rollup. No binding failure can mask it.
	f.responses["pulls/4"].(ciJSON)["head"].(ciJSON)["sha"] = f.Head
	f.Policy.Deadline = f.nowAt.Add(time.Second)
	before := f.refsRead
	if r := f.result(); r.Disposition != "deadline" || f.refsRead-before != 3 || r.Source != f.Head || r.Gates[0].Reason != ciUnverified+": PR rollup or required inventory incomplete" {
		t.Fatal(r)
	}
	merge := strings.TrimSpace(git(t, f.Store, "commit-tree", f.Head+"^{tree}", "-p", f.Base, "-p", f.Head, "-m", "new merge"))
	fresh := rawCIFixture(t, f.ciDelivery, merge)
	for path, raw := range fresh.responses {
		if path != "" && path != "pulls/4" {
			f.responses[path] = raw
		}
	}
	f.logs, f.rollup = fresh.logs, fresh.rollup
	f.Policy.Deadline = f.nowAt.Add(time.Second)
	if r := f.result(); r.Disposition != "green" || r.Source != f.Head || r.Source == old || ciFind(t, r, "linux-1").Tested != merge {
		t.Fatal(r)
	}
}
func TestDraftCIObserverCallers(t *testing.T) {
	for _, route := range []string{"draft", "follow-up"} {
		t.Run(route, func(t *testing.T) {
			guide, confirmed, completion := "delivery.md", "release effect locks after the confirmed final update", "before handoff"
			wantAction := "Hand back the bound failure and gaps. Do not repair on this observation alone. Apply existing final-head admission rules where eligible."
			if route == "follow-up" {
				guide, confirmed, completion = "recovery.md", "After confirming the authorized open or update and verifying the final head", "for completion"
				wantAction = "Hand back the bound failure and gaps to the owner. Follow-up CI is read-only."
			}
			doc := strings.Join(strings.Fields(contents(t, filepath.Join(leadDraftReferences(), guide))), " ")
			_, after, ok := strings.Cut(doc, confirmed)
			_, gate, found := strings.Cut(after, "wranglr job observe-draft-ci "+route+" < ci.json")
			if !ok || !found || !strings.Contains(gate, "Require exit zero and `Disposition` equal to `green` "+completion) {
				t.Fatal("missing post-confirmation observer or completion gate", route)
			}
			f, input := ciCaller(t, route)
			for key, bad := range (ciJSON{"route": "wrong", "decision": "stale", "confirmation": publicationDisposition{Outcome: "unknown"}}) {
				old := input[key]
				input[key] = bad
				var out, diag bytes.Buffer
				c := cli{ciReads: &f.ciReads, in: bytes.NewReader(fixtureValue(json.Marshal(input))), out: &out, err: &diag}
				if c.run([]string{"job", "observe-draft-ci", route}) == 0 || f.refsRead != 0 {
					t.Fatalf("polled before matching %s", key)
				}
				input[key] = old
			}

			for _, pass := range []bool{true, false} {
				if !pass {
					f.fail(4)
				}
				var out, diag bytes.Buffer
				c := cli{ciReads: &f.ciReads, in: bytes.NewReader(fixtureValue(json.Marshal(input))), out: &out, err: &diag}
				code := c.run([]string{"job", "observe-draft-ci", route})
				var r ciResult
				if json.Unmarshal(out.Bytes(), &r) != nil || (code == 0) != pass || (r.Disposition == "green") != pass || r.Decision != f.Decision || r.Source != f.Head || r.PR != f.PR || (!pass && (r.Disposition != "failed" || r.Next != wantAction || ciFind(t, r, "plugin-check").Kind != "infrastructure or unclassified failure")) {
					t.Fatal(out.String(), diag.String())
				}
			}
		})
	}
	t.Run("confirmed repair", func(t *testing.T) { runPrivatePreDraftRepair(t, checkRepairedObserver) })
}

func checkRepairedObserver(t *testing.T, p approvedPlan, store string, final finalizationResult, _ string, remote *fixtureContinuationRemote) {
	g := planningGit{dir: store, bare: true}
	tree := strings.TrimSpace(fixtureValue(g.output("rev-parse", final.Final+"^{tree}")))
	merge := strings.TrimSpace(fixtureValue(g.input("merge\n", p.GitIdentity.environment(), "commit-tree", tree, "-p", p.BaseID, "-p", final.Final)))
	draft := true
	f := rawCIFixture(t, ciDelivery{Destination: *p.DraftIntent, Store: store, PR: final.Draft, Draft: &draft, Original: p.BaseID, Base: p.BaseID, Head: final.Final}, merge)
	h := draftHandoff{Initial: final, Observation: final.Effect.After, Appendix: final.Appendix, Source: final.Final, Policy: f.Policy}
	for _, pass := range []bool{true, false} {
		if !pass {
			h.Disposition = "passed"
			f.fail(4)
		}
		var output, diagnostic bytes.Buffer
		command := cli{ciReads: &f.ciReads, in: bytes.NewReader(fixtureValue(json.Marshal(h))), out: &output, err: &diagnostic, finalRemote: remote}
		code := command.run([]string{"job", "verify-managed-draft-handoff", p.JobID})
		var decision struct{ Eligible bool }
		var observation ciResult
		if json.Unmarshal(output.Bytes(), &decision) != nil || json.NewDecoder(&diagnostic).Decode(&observation) != nil ||
			observation.Decision != p.Approval.Decision || observation.Job != p.JobID || observation.PR != final.Draft || observation.Source != final.Final || (code == 0) != pass || decision.Eligible != pass || (observation.Disposition == "green") != pass || (!pass && observation.Disposition != "failed") {
			t.Fatalf("handoff %d %s %+v %s", code, output.String(), observation, diagnostic.String())
		}
	}
}

func checkCILogHops(t *testing.T) {
	for _, tc := range []struct {
		location     string
		status, want int
	}{
		{"https://logs.example.invalid/path?sig=secret", 200, 2},
		{"https://logs.example.invalid/path?sig=secret", 302, 2},
		{"https://other.invalid/path?sig=secret", 200, 1},
		{"http://logs.example.invalid/path?sig=secret", 200, 1},
		{"https://logs.example.invalid/path?x=secret", 200, 1},
	} {
		count := 0
		req := fixtureValue(publicationAPIRequest(t.Context(), "GET", "https://api.github.com/repos/org/repo/actions/jobs/1/logs", nil))
		req.Header.Set("Authorization", "Bearer token")
		tr := publicationTestTransport(func(r *http.Request) (*http.Response, error) {
			count++
			status := 302
			if count == 1 {
				if r.Header.Get("Authorization") != "Bearer token" {
					t.Fatal("missing auth")
				}
			} else {
				if r.URL.String() != tc.location || len(r.Header) != 0 {
					t.Fatal("unexpected redirect or forwarded headers")
				}
				status = tc.status
			}
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("log")), Header: http.Header{"Location": {tc.location}}}, nil
		})
		body, err := ciLogHops(tr, req, []string{"logs.example.invalid"})
		if count != tc.want || (err == nil) != (tc.want == 2 && tc.status == 200) || strings.Contains(fmt.Sprint(err), "secret") || (err == nil && string(body) != "log") {
			t.Fatal("redirect was not isolated")
		}
	}
}
func checkIndependentWorkflow(t *testing.T) {
	f := newCIFixture(t)
	name := "additional"
	path := ".github/workflows/additional.yml"
	workflow := []byte("name: Extra\non: pull_request\njobs:\n  additional:\n    runs-on: ubuntu-latest\n    steps:\n    - uses: actions/checkout@" + checkoutPin + "\n      with:\n        persist-credentials: false\n        ref: ${{ github.event.pull_request.head.sha }}\n    - run: true\n")
	f.Policy.Additional[name] = ciGate{Project: "Run true", Workflow: 32, Path: path, Digest: digestBytes(workflow), Pin: checkoutPin, Direct: true}
	f.responses["contents/"+path+"?ref="+f.Head] = ciJSON{"path": path, "encoding": "base64", "content": base64.StdEncoding.EncodeToString(workflow)}
	details := "https://github.com/example/project/actions/runs/42/job/45"
	f.rows = append(f.rows, ciJSON{"__typename": "CheckRun", "name": name, "id": "CHECK_45", "detailsUrl": details, "status": "COMPLETED", "conclusion": "SUCCESS", "isRequired": true})
	copyRow := func(key string, fields ciJSON) ciJSON {
		row := ciJSON{}
		for k, v := range f.responses[key].(ciJSON) {
			row[k] = v
		}
		for k, v := range fields {
			row[k] = v
		}
		return row
	}
	run := copyRow("actions/runs/12", ciJSON{"id": 42, "workflow_id": 32, "path": path, "check_suite_id": 41, "run_attempt": 4})
	f.responses["actions/workflows/32"] = ciJSON{"id": 32, "path": path}
	f.responses["actions/runs/42"] = run
	f.responses["actions/runs/42/attempts/4"] = run
	f.responses["check-suites/41"] = copyRow("check-suites/11", ciJSON{"id": 41})
	job := copyRow("actions/jobs/25", ciJSON{"id": 45, "name": name, "run_id": 42, "run_attempt": 4, "html_url": details, "check_run_url": "https://api.github.com/repos/example/project/check-runs/145"})
	check := copyRow("check-runs/125", ciJSON{"id": 145, "name": name, "node_id": "CHECK_45", "details_url": details, "check_suite": ciJSON{"id": 41}})
	steps := ciFixtureSteps("additional")
	job["steps"] = steps
	f.responses["actions/jobs/45"] = job
	f.responses["check-runs/145"] = check
	f.responses["actions/runs/42/attempts/4/jobs?per_page=100&page=1"] = ciJSON{"jobs": []ciJSON{ciCopy(job)}, "total_count": 1}
	f.responses["check-suites/41/check-runs?filter=all&per_page=100&page=1"] = ciJSON{"check_runs": []ciJSON{ciCopy(check)}, "total_count": 1}
	const next = "2027-01-01T00:00:01.123Z "
	const shell = "  shell: /usr/bin/bash -e {0}"
	const end = "##[endgroup]"
	raw := f.checkoutLog(name, "Run true", f.Head)
	full := strings.Replace(raw, next+end, next+"true\n"+next+shell+"\n"+next+end+"\n"+next+"ok", 1)
	f.logs[45] = full
	if r := f.result(); r.Disposition != "green" {
		t.Fatal(r)
	}
	f.Policy.Profile = "generic"
	f.Policy.Checks = 0
	f.Policy.Additional = map[string]ciGate{name: f.Policy.Additional[name]}
	f.rows = f.rows[len(f.rows)-1:]
	if r := f.result(); r.Disposition != "green" || len(r.Gates) != 1 || r.Gates[0].Gate != name || r.Gates[0].Tested != f.Head {
		t.Fatal(r)
	}
	t.Run("independent checks filename", func(t *testing.T) {
		gate := f.Policy.Additional[name]
		wf := f.responses["actions/workflows/32"].(ciJSON)
		key := "contents/" + checksPath + "?ref=" + f.Head
		saved, now, deadline := f.responses[key], f.nowAt, f.Policy.Deadline
		jobs := f.responses["actions/runs/42/attempts/4/jobs?per_page=100&page=1"].(ciJSON)["jobs"].([]ciJSON)
		checks := f.responses["check-suites/41/check-runs?filter=all&per_page=100&page=1"].(ciJSON)["check_runs"].([]ciJSON)
		defer func() {
			f.Policy.Additional[name], wf["path"], run["path"], f.responses[key] = gate, path, path, saved
			f.nowAt, f.Policy.Deadline = now, deadline
			f.rows[0]["conclusion"], f.logs[45] = "SUCCESS", full
			for _, row := range []ciJSON{job, check, jobs[0], checks[0]} {
				row["conclusion"] = "success"
			}
		}()
		pinned := gate
		pinned.Path = checksPath
		f.Policy.Additional[name], wf["path"], run["path"] = pinned, checksPath, checksPath
		f.responses[key] = ciJSON{"path": checksPath, "encoding": "base64", "content": base64.StdEncoding.EncodeToString(workflow)}
		r := f.result()
		if e := ciFind(t, r, name); r.Disposition != "green" || e.Tested != f.Head || e.RevisionKind != "source" {
			t.Errorf("complete independent shell got %s, tested %q (%s), want green at %s", r.Disposition, e.Tested, e.Reason, f.Head)
		}
		f.rows[0]["conclusion"], f.logs[45] = "FAILURE", raw
		for _, row := range []ciJSON{job, check, jobs[0], checks[0]} {
			row["conclusion"] = "failure"
		}
		f.Policy.Deadline = f.nowAt.Add(time.Second)
		checkCIUnverified(t, f.result(), name, "checkout evidence")
	})
	t.Run("checkout progress", func(t *testing.T) {
		const start = "2027-01-01T00:00:00Z "
		defer func() { f.logs[45] = full }()
		f.logs[45] = start + "Complete job name: additional\n" + strings.NewReplacer(
			"From https://", "Receiving objects: 100% (5/5), done.\n"+start+"From https://",
			"Note: switching", "Updating files: 100% (3/3), done.\n"+start+"Note: switching",
			next+"true", next+"\x1b[36;1mtrue\x1b[0m",
		).Replace(full)
		r := f.result()
		e := ciFind(t, r, name)
		if r.Disposition != "green" || e.Tested != f.Head || e.RevisionKind != "source" {
			t.Fatalf("got %s, tested %q kind %q (%s), want green, tested %q kind source", r.Disposition, e.Tested, e.RevisionKind, e.Reason, f.Head)
		}
	})
	t.Run("shell boundary", func(t *testing.T) {
		defer func() { f.logs[45] = full }()
		for _, tc := range []struct{ from, to string }{
			{next + "true", next + "false"},
			{next + "true", next + "true\n" + next + "true"},
			{next + "true\n" + next + shell + "\n", ""},
			{next + shell + "\n", ""},
			{next + end + "\n", ""},
			{next + "ok", next + f.Base},
			{next + "ok", next + "##[group]Run other"},
			{next + "ok", next + "[command]/usr/bin/git checkout " + f.Base},
			{"From https://", "Updating files: 100% (3/3), done.\n2027-01-01T00:00:00Z From https://"},
		} {
			f.logs[45] = strings.Replace(full, tc.from, tc.to, 1)
			f.Policy.Deadline = f.nowAt.Add(time.Second)
			checkCIUnverified(t, f.result(), name, "checkout evidence")
		}
	})
	for _, bad := range []string{
		strings.Replace(string(workflow), checkoutPin, f.Base, 1) + "  decoy:\n    runs-on: ubuntu-latest\n    steps:\n    - uses: actions/checkout@" + checkoutPin + "\n",
		strings.Replace(string(workflow), "persist-credentials: false", "persist-credentials: true", 1),
		strings.Replace(string(workflow), "    steps:", "    steps:\n    - run: echo before", 1),
		strings.Replace(string(workflow), "github.event.pull_request.head.sha", "github.sha", 1),
	} {
		gate := f.Policy.Additional[name]
		gate.Digest = digestBytes([]byte(bad))
		f.Policy.Additional[name] = gate
		f.responses["contents/"+path+"?ref="+f.Head].(ciJSON)["content"] = base64.StdEncoding.EncodeToString([]byte(bad))
		f.Policy.Deadline = f.nowAt.Add(time.Second)
		if r := f.result(); r.Disposition != "deadline" || r.Gates[0].Reason != ciUnverified+": workflow revision unverified" {
			t.Fatal(r)
		}
	}
	gate := f.Policy.Additional[name]
	gate.Digest = digestBytes(workflow)
	f.Policy.Additional[name] = gate
	f.responses["contents/"+path+"?ref="+f.Head].(ciJSON)["content"] = base64.StdEncoding.EncodeToString(workflow)
	f.Policy.Deadline = f.nowAt.Add(time.Second)
	delete(f.logs, 45)
	if f.result().Disposition == "green" {
		t.Fatal("borrowed checkout from Checks")
	}
}
