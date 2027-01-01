package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

type ciContext struct {
	Type                                          string `json:"__typename"`
	Name, Context, DetailsURL, Status, Conclusion string
	ID                                            string
	IsRequired                                    *bool
}
type ciRollup struct {
	Errors []json.RawMessage
	Data   struct {
		Repository struct {
			PullRequest struct {
				ID, HeadRefOID string
				Commits        struct {
					Nodes []struct {
						Commit struct {
							OID               string
							StatusCheckRollup *struct {
								Contexts struct {
									TotalCount *int
									PageInfo   struct{ HasNextPage *bool }
									Nodes      []ciContext
								}
							}
						}
					}
				}
			}
		}
	}
}

func (o *ciObserver) inventory() (map[string][]ciContext, bool) {
	var raw []byte
	var r ciRollup
	if o.read(func(ctx context.Context) error { var err error; raw, err = o.rollup(ctx, o.ciDelivery); return err }) != nil ||
		json.Unmarshal(raw, &r) != nil || len(r.Errors) > 0 {
		return nil, false
	}
	pr := r.Data.Repository.PullRequest
	if pr.ID != o.PR.NodeID || pr.HeadRefOID != o.Head || len(pr.Commits.Nodes) != 1 {
		return nil, false
	}
	c := pr.Commits.Nodes[0].Commit
	m := map[string][]ciContext{}
	if c.OID != o.Head {
		return nil, false
	}
	if c.StatusCheckRollup == nil {
		return m, true
	}
	rows := c.StatusCheckRollup.Contexts
	if rows.PageInfo.HasNextPage == nil || *rows.PageInfo.HasNextPage || rows.TotalCount == nil || *rows.TotalCount != len(rows.Nodes) || len(rows.Nodes) > 100 {
		return nil, false
	}
	for _, v := range rows.Nodes {
		if v.IsRequired == nil {
			return nil, false
		}
		if v.Type == "StatusContext" {
			v.Name = v.Context
		} else if v.Type != "CheckRun" {
			return nil, false
		}
		if !nonblank(v.Name) || len(v.Name) > 200 {
			return nil, false
		}
		_, approved := o.gates[v.Name]
		if *v.IsRequired || approved {
			m[v.Name] = append(m[v.Name], v)
		}
	}
	return m, true
}

type ciRepo struct {
	ID       int64
	FullName string `json:"full_name"`
}
type ciAssociation struct {
	Number     int64
	Base, Head publicationPullSide
}
type ciSource struct {
	ID      int64
	HeadSHA string          `json:"head_sha"`
	PRs     []ciAssociation `json:"pull_requests"`
}
type ciApp struct {
	ID   int64
	Slug string
}
type ciCheck struct {
	Node string `json:"node_id"`
	ciSource
	Name, Status, Conclusion string
	Details                  string `json:"details_url"`
	App                      ciApp
	Suite                    struct{ ID int64 } `json:"check_suite"`
}
type ciStep struct {
	Started                  time.Time `json:"started_at"`
	Completed                time.Time `json:"completed_at"`
	Number                   int
	Name, Status, Conclusion string
}
type ciJob struct {
	ciSource
	Name, Status, Conclusion string
	Run                      int64  `json:"run_id"`
	Attempt                  int64  `json:"run_attempt"`
	URL                      string `json:"html_url"`
	CheckURL                 string `json:"check_run_url"`
	Steps                    []ciStep
}
type ciRun struct {
	ciSource
	Event, Path string
	Repository  ciRepo
	HeadRepo    ciRepo `json:"head_repository"`
	Workflow    int64  `json:"workflow_id"`
	Suite       int64  `json:"check_suite_id"`
	Attempt     int64  `json:"run_attempt"`
}
type ciSuite struct {
	ciSource
	App        ciApp
	Repository ciRepo
}

func (o *ciObserver) source(s ciSource) bool {
	if s.HeadSHA != o.Head || s.ID <= 0 {
		return false
	}
	for _, a := range s.PRs {
		if a.Number != o.PR.Number || a.Base.Repo.ID != o.PR.RepositoryID || a.Head.Repo.ID != o.PR.RepositoryID ||
			"refs/heads/"+a.Base.Ref != o.Destination.BaseRef || "refs/heads/"+a.Head.Ref != o.Destination.TopicRef ||
			a.Base.SHA != o.Base || a.Head.SHA != o.Head ||
			(a.Base.Repo.FullName != "" && a.Base.Repo.FullName != o.repo) || (a.Head.Repo.FullName != "" && a.Head.Repo.FullName != o.repo) {
			return false
		}
	}
	return true
}
func (o *ciObserver) ids(link string) (int64, int64) {
	tail, ok := strings.CutPrefix(link, "https://"+o.Destination.Repository+"/actions/runs/")
	run, job, found := strings.Cut(tail, "/job/")
	r, e := strconv.ParseInt(run, 10, 64)
	j, f := strconv.ParseInt(job, 10, 64)
	if !ok || !found || e != nil || f != nil || r <= 0 || j <= 0 || fmt.Sprintf("%d/job/%d", r, j) != tail {
		return 0, 0
	}
	return r, j
}
func (o *ciObserver) workflow(g ciGate, oid string) bool {
	var file struct{ Path, Encoding, Content string }
	if !o.get("contents/"+g.Path+"?ref="+oid, &file) || file.Path != g.Path || file.Encoding != "base64" {
		return false
	}
	b, err := base64.StdEncoding.DecodeString(file.Content)
	return err == nil && digestBytes(b) == g.Digest && strings.Contains(string(b), "actions/checkout@"+g.Pin)
}

type ciJoin struct {
	Run   ciRun
	Check ciCheck
	Job   ciJob
	Suite ciSuite
}

func (o *ciObserver) join(v ciContext, g ciGate) (ciJoin, bool) {
	var x ciJoin
	run, job := o.ids(v.DetailsURL)
	if v.Type != "CheckRun" || job == 0 || !nonblank(v.ID) {
		return x, false
	}
	api := "https://" + o.host + "/api/v3/"
	if o.host == "github.com" {
		api = "https://api.github.com/"
	}
	if !o.get(fmt.Sprintf("actions/jobs/%d", job), &x.Job) {
		return x, false
	}
	tail, ok := strings.CutPrefix(x.Job.CheckURL, api+"repos/"+o.repo+"/check-runs/")
	checkID, err := strconv.ParseInt(tail, 10, 64)
	if !ok || err != nil || checkID <= 0 || strconv.FormatInt(checkID, 10) != tail {
		return x, false
	}
	checkPath := "check-runs/" + tail
	if !o.get(checkPath, &x.Check) {
		return x, false
	}
	j, c := x.Job, x.Check
	app := ciApp{o.Policy.App, "github-actions"}
	if j.ID != job || j.Run != run || j.Attempt <= 0 || j.URL != v.DetailsURL || j.CheckURL != api+"repos/"+o.repo+"/"+checkPath ||
		c.ID != checkID || c.Node != v.ID || c.Details != j.URL || c.Suite.ID <= 0 || c.App != app ||
		j.Name != v.Name || c.Name != j.Name || j.Status != c.Status || j.Conclusion != c.Conclusion || !strings.EqualFold(v.Status, c.Status) || !strings.EqualFold(v.Conclusion, c.Conclusion) ||
		!o.source(j.ciSource) || !o.source(c.ciSource) {
		return x, false
	}
	repo := ciRepo{o.PR.RepositoryID, o.repo}
	runPath := fmt.Sprintf("actions/runs/%d", run)
	suitePath := fmt.Sprintf("check-suites/%d", c.Suite.ID)
	attemptPath := fmt.Sprintf("%s/attempts/%d", runPath, j.Attempt)
	var a ciRun
	if !o.get(runPath, &x.Run) || !o.get(attemptPath, &a) || !o.get(suitePath, &x.Suite) {
		return x, false
	}
	r, s := x.Run, x.Suite
	if r.ID != run || r.Workflow != g.Workflow || r.Path != g.Path || r.Attempt != j.Attempt || r.Suite != c.Suite.ID || r.Repository != repo || r.HeadRepo != repo || r.Event != "pull_request" ||
		!o.source(r.ciSource) || !reflect.DeepEqual(a, r) || s.ID != r.Suite || s.App != app || s.Repository != repo || !o.source(s.ciSource) {
		return x, false
	}
	jobs, ok := ciPages[ciJob](o, attemptPath+"/jobs?", "jobs", func(j ciJob) (int64, string) { return j.ID, j.Name }, v.Name)
	if !ok || !reflect.DeepEqual(jobs, j) {
		return x, false
	}
	checks, ok := ciPages[ciCheck](o, suitePath+"/check-runs?filter=all&", "check_runs", func(c ciCheck) (int64, string) { return c.ID, c.Name }, v.Name)
	return x, ok && reflect.DeepEqual(checks, c)
}

// Require stable page totals, no gaps or duplicate IDs, and a unique named member.
func ciPages[T any](o *ciObserver, path, key string, identity func(T) (int64, string), name string) (T, bool) {
	var match T
	total, count := -1, 0
	seen := map[int64]bool{}
	for page := 1; page <= 5; page++ {
		var raw map[string]json.RawMessage
		var rows []T
		var n int
		if !o.get(fmt.Sprintf("%sper_page=100&page=%d", path, page), &raw) || json.Unmarshal(raw[key], &rows) != nil || json.Unmarshal(raw["total_count"], &n) != nil ||
			n <= 0 || n > 500 || (total != -1 && total != n) || len(rows) != min(100, n-len(seen)) {
			return match, false
		}
		total = n
		for _, row := range rows {
			id, label := identity(row)
			if id <= 0 || seen[id] || label == "" {
				return match, false
			}
			seen[id] = true
			if label == name {
				count++
				match = row
			}
		}
		if len(seen) == total {
			return match, count == 1
		}
	}
	return match, false
}
func (o *ciObserver) unverified(reason string) []ciEvidence {
	var names []string
	for name := range o.gates {
		names = append(names, name)
	}
	sort.Strings(names)
	var out []ciEvidence
	for _, name := range names {
		gate := name
		if name == "linux-0" || name == "linux-1" {
			gate = linuxGate
		}
		out = append(out, ciEvidence{Gate: gate, Job: name, Kind: "unverified", Reason: reason})
	}
	return out
}
func (o *ciObserver) batch() []ciEvidence {
	inventory, ok := o.inventory()
	if !ok {
		return o.unverified("PR rollup or required inventory incomplete")
	}
	o.cache = make(map[string]json.RawMessage)
	out := o.unverified("workflow, suite, attempt or job identity unverified")
	for name := range inventory {
		if _, approved := o.gates[name]; !approved {
			out = append(out, ciEvidence{Gate: name, Job: name, Kind: "unverified", Reason: "required gate lacks approved policy"})
		}
	}
	joins := map[string]ciJoin{}
	runs := map[int64]ciRun{}
	var merge, shard string
	conflict := false
	for i := range out {
		e := &out[i]
		g, ok := o.gates[e.Job]
		if !ok {
			continue
		}
		rows := inventory[e.Job]
		if len(rows) == 0 {
			e.Kind = "pending"
			e.Reason = "missing from PR rollup"
			continue
		}
		if len(rows) != 1 {
			e.Reason = "competing gate identities"
			continue
		}
		v := rows[0]
		if slices.Contains([]string{"QUEUED", "IN_PROGRESS", "WAITING", "PENDING", "REQUESTED"}, v.Status) {
			e.Kind = "pending"
			e.Reason = v.Status
			continue
		}
		x, ok := o.join(v, g)
		if !ok || x.Job.Status != "completed" {
			continue
		}
		joins[e.Job] = x
		r := x.Run
		if old, found := runs[g.Workflow]; found && !reflect.DeepEqual(old, r) {
			conflict = true
		}
		runs[g.Workflow] = r
		e.Path, e.Details, e.Workflow, e.Run, e.Attempt, e.Suite, e.Check, e.ID = g.Path, v.DetailsURL, g.Workflow, r.ID, r.Attempt, r.Suite, x.Check.ID, x.Job.ID
		e.Status, e.Conclusion = x.Job.Status, x.Job.Conclusion
		if !o.workflow(g, o.Head) {
			e.Reason = "workflow revision unverified"
			continue
		}
		if e.Job == linuxGate {
			if len(x.Job.Steps) == 0 || !aggregateStep(x.Job) {
				e.Reason = "missing or contradictory Linux aggregate step"
				continue
			}
		} else {
			oid, ok := o.checkout(x.Job, g, e)
			if !ok {
				e.Reason = "checkout evidence unavailable or contradictory"
				if e.Conclusion != "success" {
					e.Kind = "non-project failure"
					e.Reason = "checkout unverified: " + ciConclusion(e.Conclusion)
				}
				continue
			}
			e.Tested = oid
			e.RevisionKind = "source"
			if oid != o.Head {
				e.RevisionKind = "merge"
				if merge != "" && merge != oid {
					conflict = true
				}
				merge = oid
			}
			if e.Job != e.Gate {
				if shard != "" && shard != oid {
					conflict = true
				}
				shard = oid
			}
		}
		e.Kind, e.Reason = ciConclusion(e.Conclusion), ""
		if e.Kind == "unverified" {
			e.Reason = "unsupported or absent conclusion"
		}
		if e.Conclusion == "failure" && e.Tested != "" && g.Project != "" && e.Diagnostic != "" {
			for _, step := range x.Job.Steps {
				if step.Name == g.Project && step.Status == "completed" && step.Conclusion == "failure" && step.Number > 2 {
					e.Kind = "project step failed"
					e.Diagnostic = fmt.Sprintf("job %d step %d at %s: %s", e.ID, step.Number, e.Tested, e.Diagnostic)
				}
			}
		}
	}
	clear(o.cache)
	for name, x := range joins {
		y, ok := o.join(inventory[name][0], o.gates[name])
		if !ok || !reflect.DeepEqual(x, y) {
			conflict = true
		}
	}
	latest, ok := o.inventory()
	if !ok || !reflect.DeepEqual(inventory, latest) || conflict {
		for i := range out {
			out[i].Kind = "unverified"
			out[i].Reason = "gate identities, current attempts or tested revisions disagree"
		}
	}
	return out
}
func ciConclusion(c string) string {
	switch c {
	case "success", "cancelled", "skipped", "timed_out", "neutral", "action_required", "startup_failure":
		return c
	case "failure":
		return "infrastructure or unclassified failure"
	}
	return "unverified"
}

func aggregateStep(j ciJob) bool {
	count := 0
	for _, step := range j.Steps {
		if strings.Contains(step.Name, "actions/checkout@") {
			return false
		}
		if step.Name == "Require both shards and identical plans" {
			count++
			if step.Status != "completed" || step.Conclusion != j.Conclusion {
				return false
			}
		}
	}
	return count == 1
}
