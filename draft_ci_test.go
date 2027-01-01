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
	f := &ciFixture{ciDelivery: d, nowAt: time.Unix(100, 0), responses: map[string]any{}, logs: map[int64]string{}}
	f.Policy = ciPolicy{App: 1, Checks: 2, Deadline: f.nowAt.Add(time.Second), Additional: map[string]ciGate{}}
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
	run := ciJSON{"id": 12, "head_sha": d.Head, "run_attempt": 2, "workflow_id": 2, "path": checksPath, "event": "pull_request", "repository": repository, "head_repository": repository, "check_suite_id": 11, "pull_requests": []ciJSON{pr}}
	f.responses["actions/runs/12"] = run
	f.responses["actions/runs/12/attempts/2"] = run
	f.responses["check-suites/11"] = ciJSON{"id": 11, "head_sha": d.Head, "app": app, "repository": repository, "pull_requests": []ciJSON{pr}}
	var jobs, checks []ciJSON
	release := "release-candidate (ubuntu-latest, linux_amd64)"
	f.Policy.Additional[release] = ciGate{Workflow: 2, Path: checksPath, Digest: checksDigest, Pin: checkoutPin, Direct: true}
	for n, name := range []string{linuxGate, "linux-0", "linux-1", macGate, "plugin-check", release} {
		id := int64(n + 20)
		details := fmt.Sprintf("https://%s/actions/runs/12/job/%d", d.Destination.Repository, id)
		f.rows = append(f.rows, ciJSON{"__typename": "CheckRun", "name": name, "id": fmt.Sprint("CHECK_", id), "detailsUrl": details, "status": "COMPLETED", "conclusion": "SUCCESS", "isRequired": name == release})
		check := ciJSON{"node_id": fmt.Sprint("CHECK_", id), "id": id + 100, "name": name, "details_url": details, "app": app, "check_suite": ciJSON{"id": 11}, "head_sha": d.Head, "status": "completed", "conclusion": "success"}
		checks = append(checks, check)
		path := fmt.Sprintf("check-runs/%d", id+100)
		f.responses[path] = check
		steps := []ciJSON{{"name": "Set up job", "number": 1}, {"number": 2, "started_at": "2027-01-01T00:00:00Z", "completed_at": "2027-01-01T00:00:01Z", "name": "Run actions/checkout@" + checkoutPin, "status": "completed", "conclusion": "success"}, {"name": "Run PATH=\"$PWD/scripts/plugin-check/node_modules/.bin:$PATH\" ./scripts/check-cli --linux-shard-0", "number": 3, "status": "completed", "conclusion": "success"}}
		if name == linuxGate {
			steps = []ciJSON{{"name": "Require both shards and identical plans", "status": "completed", "conclusion": "success"}}
		}
		job := ciJSON{"id": id, "name": name, "run_attempt": 2, "run_id": 12, "head_sha": d.Head, "html_url": details, "check_run_url": api + root + "/" + path, "steps": steps, "status": "completed", "conclusion": "success"}
		jobs = append(jobs, job)
		f.responses[fmt.Sprintf("actions/jobs/%d", id)] = job
		oid := merge
		lines := []string{"##[group]Run actions/checkout@" + checkoutPin, "  persist-credentials: false"}
		if name == release {
			oid = d.Head
			lines = append(lines, "  ref: "+oid)
		}
		lines = append(lines, "##[endgroup]", "[command]/usr/bin/git log -1 --format=%H", oid, "##[group]Run project", d.Base)
		for _, line := range lines {
			f.logs[id] += "2027-01-01T00:00:00Z " + line + "\n"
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
	f.responses[fmt.Sprintf("check-runs/%d", 120+n)].(ciJSON)["conclusion"] = "failure"
}
func TestDraftCIObserverEvidence(t *testing.T) {
	t.Run("signed log hops", checkCILogHops)
	t.Run("other workflow", checkIndependentWorkflow)
	f := newCIFixture(t)
	if r := f.result(); r.Disposition != "green" || len(r.Gates) != 6 || r.Source != f.Head || f.Base == f.Original {
		t.Fatalf("%+v", r)
	}
	for name, change := range map[string]func(*ciFixture){
		"stale":            func(f *ciFixture) { f.responses["actions/jobs/24"].(ciJSON)["head_sha"] = f.Base },
		"missing shard":    func(f *ciFixture) { f.rows = append(f.rows[:2], f.rows[3:]...) },
		"missing approved": func(f *ciFixture) { f.rows = f.rows[:5] },
		"wrong attempt":    func(f *ciFixture) { f.responses["actions/jobs/22"].(ciJSON)["run_attempt"] = 1 },
		"changing attempt": func(f *ciFixture) { f.flipAttempt = true },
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
					f.logs[22] = strings.Replace(f.logs[22], oid, other, 1)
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
	f = newCIFixture(t)
	f.fail(0)
	f.responses["actions/jobs/20"].(ciJSON)["steps"].([]ciJSON)[0]["conclusion"] = "failure"
	f.fail(1)
	f.logs[21] = strings.Replace(f.logs[21], "##[group]Run project", "##[group]Run PATH=\"$PWD/scripts/plugin-check/node_modules/.bin:$PATH\" ./scripts/check-cli --linux-shard-0\n2027-01-01T00:00:00Z --- FAIL: TestFixture", 1)
	f.responses["actions/jobs/21"].(ciJSON)["steps"].([]ciJSON)[2]["conclusion"] = "failure"
	r := f.result()
	for _, e := range r.Gates {
		if e.Job == "linux-0" && e.Gate == linuxGate && e.Kind == "project step failed" && e.Tested != "" && e.Diagnostic != "" && r.Disposition == "failed" {
			return
		}
	}
	t.Fatal(r)
}
func TestDraftCIObserverWait(t *testing.T) {
	f := newCIFixture(t)
	f.Policy.Deadline = time.Time{}
	f.pendingUntil = f.nowAt.Add(11 * time.Minute)
	if r := f.result(); r.Disposition != "green" || f.nowAt.Before(f.pendingUntil) {
		t.Fatal(r)
	}
	f.Policy.Deadline = f.nowAt.Add(43 * time.Second)
	f.pendingUntil = f.nowAt.Add(time.Minute)
	r := f.result()
	if r.Disposition != "deadline" || !f.nowAt.Equal(f.Policy.Deadline) || len(r.Gates) != 6 || r.Gates[0].Reason != "missing from PR rollup" || !strings.Contains(r.Next, "fresh binding") {
		t.Fatal(r)
	}
	f.Policy.Deadline = time.Time{}
	if f.result().Disposition != "green" {
		t.Fatal("resume failed")
	}
	old := f.Head
	git(t, f.Store, "commit", "--allow-empty", "-qm", "new accepted head")
	f.Head = strings.TrimSpace(git(t, f.Store, "rev-parse", "HEAD"))
	if f.result().Disposition == "green" {
		t.Fatal("old evidence passed")
	}
	merge := strings.TrimSpace(git(t, f.Store, "commit-tree", f.Head+"^{tree}", "-p", f.Base, "-p", f.Head, "-m", "new merge"))
	fresh := rawCIFixture(t, f.ciDelivery, merge)
	if r := fresh.result(); r.Disposition != "green" || r.Source == old {
		t.Fatal(r)
	}
}
func TestDraftCIObserverCallers(t *testing.T) {
	for _, route := range []string{"draft", "follow-up"} {
		t.Run(route, func(t *testing.T) {
			f := newCIFixture(t)
			*f.Draft = route == "draft"
			f.responses["pulls/4"].(ciJSON)["draft"] = *f.Draft
			for _, pass := range []bool{true, false} {
				if !pass {
					f.fail(4)
				}
				var out, diag bytes.Buffer
				c := cli{ciReads: &f.ciReads, in: bytes.NewReader(fixtureValue(json.Marshal(f.ciDelivery))), out: &out, err: &diag}
				code := c.run([]string{"job", "observe-draft-ci", route})
				var r ciResult
				if json.Unmarshal(out.Bytes(), &r) != nil || (code == 0) != pass || (r.Disposition == "green") != pass {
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
			f.fail(4)
		}
		var output, diagnostic bytes.Buffer
		command := cli{ciReads: &f.ciReads, in: bytes.NewReader(fixtureValue(json.Marshal(h))), out: &output, err: &diagnostic, finalRemote: remote}
		code := command.run([]string{"job", "verify-managed-draft-handoff", p.JobID})
		var decision struct{ Eligible bool }
		var observation ciResult
		if json.Unmarshal(output.Bytes(), &decision) != nil || json.NewDecoder(&diagnostic).Decode(&observation) != nil ||
			(code == 0) != pass || decision.Eligible != pass || (observation.Disposition == "green") != pass || (!pass && observation.Disposition != "failed") {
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
	f.Policy.Additional[name] = ciGate{Workflow: 32, Path: path, Digest: digestBytes(workflow), Pin: checkoutPin, Direct: true}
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
	f.responses["actions/runs/42"] = run
	f.responses["actions/runs/42/attempts/4"] = run
	f.responses["check-suites/41"] = copyRow("check-suites/11", ciJSON{"id": 41})
	job := copyRow("actions/jobs/25", ciJSON{"id": 45, "name": name, "run_id": 42, "run_attempt": 4, "html_url": details, "check_run_url": "https://api.github.com/repos/example/project/check-runs/145"})
	check := copyRow("check-runs/125", ciJSON{"id": 145, "name": name, "node_id": "CHECK_45", "details_url": details, "check_suite": ciJSON{"id": 41}})
	f.responses["actions/jobs/45"] = job
	f.responses["check-runs/145"] = check
	f.responses["actions/runs/42/attempts/4/jobs?per_page=100&page=1"] = ciJSON{"jobs": []ciJSON{job}, "total_count": 1}
	f.responses["check-suites/41/check-runs?filter=all&per_page=100&page=1"] = ciJSON{"check_runs": []ciJSON{check}, "total_count": 1}
	f.logs[45] = f.logs[25]
	if r := f.result(); r.Disposition != "green" {
		t.Fatal(r)
	}
	delete(f.logs, 45)
	if f.result().Disposition == "green" {
		t.Fatal("borrowed checkout from Checks")
	}
}
