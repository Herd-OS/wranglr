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
		json.Unmarshal(raw, &r) != nil {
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
		return m, len(r.Errors) == 0
	}
	rows := c.StatusCheckRollup.Contexts
	complete := len(r.Errors) == 0 && rows.PageInfo.HasNextPage != nil && !*rows.PageInfo.HasNextPage && rows.TotalCount != nil && *rows.TotalCount == len(rows.Nodes) && len(rows.Nodes) <= 100
	for _, v := range rows.Nodes[:min(100, len(rows.Nodes))] {
		if v.Type == "StatusContext" {
			v.Name = v.Context
		}
		if !nonblank(v.Name) || len(v.Name) > 200 {
			complete = false
			continue
		}
		_, approved := o.gates[v.Name]
		if v.IsRequired != nil && *v.IsRequired {
			o.known[v.Name] = true
		}
		if v.IsRequired == nil || (v.Type != "CheckRun" && v.Type != "StatusContext") {
			complete = false
			continue
		}
		if *v.IsRequired || approved {
			m[v.Name] = append(m[v.Name], v)
		}
	}
	return m, complete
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
	ID         int64
	HeadBranch *string         `json:"head_branch"`
	HeadSHA    string          `json:"head_sha"`
	PRs        []ciAssociation `json:"pull_requests"`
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
	if s.HeadSHA != o.Head || s.ID <= 0 || (s.HeadBranch != nil && "refs/heads/"+*s.HeadBranch != o.Destination.TopicRef) {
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
func (o *ciObserver) workflow(g *ciGate, name, oid string) bool {
	var file struct{ Path, Encoding, Content string }
	if !o.get("contents/"+g.Path+"?ref="+oid, &file) || file.Path != g.Path || file.Encoding != "base64" {
		return false
	}
	b, err := base64.StdEncoding.DecodeString(file.Content)
	if err != nil || digestBytes(b) != g.Digest {
		return false
	}
	if len(g.steps) == 0 {
		g.steps = independentSteps(b, name, *g)
	}
	return len(g.steps) > 0
}

type ciJoin struct {
	Run        ciRun
	Check      ciCheck
	Job        ciJob
	Suite      ciSuite
	Historical map[string]ciCheck
}

func (o *ciObserver) join(v ciContext, g ciGate) (ciJoin, string) {
	var x ciJoin
	run, job := o.ids(v.DetailsURL)
	if v.Type != "CheckRun" || job == 0 || !nonblank(v.ID) {
		return x, "missing check identity or invalid details URL"
	}
	api := "https://" + o.host + "/api/v3/"
	if o.host == "github.com" {
		api = "https://api.github.com/"
	}
	if !o.get(fmt.Sprintf("actions/jobs/%d", job), &x.Job) {
		return x, "job unavailable"
	}
	tail, ok := strings.CutPrefix(x.Job.CheckURL, api+"repos/"+o.repo+"/check-runs/")
	checkID, err := strconv.ParseInt(tail, 10, 64)
	if !ok || err != nil || checkID <= 0 || strconv.FormatInt(checkID, 10) != tail {
		return x, "invalid check-run URL"
	}
	checkPath := "check-runs/" + tail
	if !o.get(checkPath, &x.Check) {
		return x, "check-run unavailable"
	}
	j, c := x.Job, x.Check
	app := ciApp{o.Policy.App, "github-actions"}
	if j.ID != job || j.Run != run || j.Attempt <= 0 || j.URL != v.DetailsURL || j.CheckURL != api+"repos/"+o.repo+"/"+checkPath ||
		c.ID != checkID || c.Node != v.ID || c.Details != j.URL || c.Suite.ID <= 0 || c.App != app ||
		j.Name != v.Name || c.Name != j.Name || j.Status != c.Status || j.Conclusion != c.Conclusion || !strings.EqualFold(v.Status, c.Status) || !strings.EqualFold(v.Conclusion, c.Conclusion) ||
		!o.source(j.ciSource) || !o.source(c.ciSource) {
		return x, "job and check-run identity, source or outcome disagree"
	}
	repo := ciRepo{o.PR.RepositoryID, o.repo}
	runPath := fmt.Sprintf("actions/runs/%d", run)
	suitePath := fmt.Sprintf("check-suites/%d", c.Suite.ID)
	attemptPath := fmt.Sprintf("%s/attempts/%d", runPath, j.Attempt)
	var a ciRun
	if !o.get(runPath, &x.Run) || !o.get(attemptPath, &a) || !o.get(suitePath, &x.Suite) {
		return x, "run, attempt or suite unavailable"
	}
	r, s := x.Run, x.Suite
	var workflow struct {
		ID   int64
		Path string
	}
	if !o.get(fmt.Sprintf("actions/workflows/%d", g.Workflow), &workflow) || workflow.ID != g.Workflow || workflow.Path != g.Path {
		return x, "workflow ID or path unverified"
	}
	path, ref, qualified := strings.Cut(r.Path, "@")
	if qualified && ref != fmt.Sprintf("refs/pull/%d/merge", o.PR.Number) && ref != o.Destination.TopicRef && ref != o.Head {
		return x, "workflow ref disagrees with PR"
	}
	if r.ID != run || r.Workflow != g.Workflow || path != g.Path || r.Attempt != j.Attempt || r.Suite != c.Suite.ID || r.Repository != repo || r.HeadRepo != repo || r.Event != "pull_request" ||
		!o.source(r.ciSource) || !reflect.DeepEqual(a, r) || s.ID != r.Suite || s.App != app || s.Repository != repo || !o.source(s.ciSource) {
		return x, "run, attempt or suite binding disagrees"
	}
	jobs, ok := ciPages[ciJob](o, attemptPath+"/jobs?", "jobs", func(j ciJob) (int64, string) { return j.ID, j.Name }, v.Name)
	if !ok || !reflect.DeepEqual(jobs, j) {
		return x, "attempt job membership incomplete or ambiguous"
	}
	x.Historical = map[string]ciCheck{}
	checks, ok := ciPages[ciCheck](o, suitePath+"/check-runs?filter=all&", "check_runs", func(row ciCheck) (int64, string) {
		if row.Name == v.Name && row.ID != c.ID && o.historical(row, x, api) {
			if _, dup := x.Historical[row.Node]; dup {
				return 0, ""
			}
			x.Historical[row.Node] = row
			return row.ID, "(historical)" + row.Name
		}
		return row.ID, row.Name
	}, v.Name)
	if !ok || !reflect.DeepEqual(checks, c) {
		return x, "suite check membership incomplete or ambiguous"
	}
	return x, ""
}

// If the rollup includes older attempts, each extra row must match a
// historical check proved by the same suite and earlier attempt pages.
func (o *ciObserver) current(rows []ciContext, g ciGate) (ciJoin, string) {
	if len(rows) == 1 {
		return o.join(rows[0], g)
	}
	for i, row := range rows {
		x, reason := o.join(row, g)
		if reason != "" {
			continue
		}
		seen := map[string]bool{row.ID: true}
		for k, other := range rows {
			if i == k {
				continue
			}
			c, ok := x.Historical[other.ID]
			if !ok || seen[other.ID] || other.Type != "CheckRun" || other.DetailsURL != c.Details || !strings.EqualFold(other.Conclusion, c.Conclusion) || !strings.EqualFold(other.Status, c.Status) {
				return ciJoin{}, "competing gate identities"
			}
			seen[other.ID] = true
		}
		return x, ""
	}
	return ciJoin{}, "competing gate identities"
}

// A suite spans attempts. A second same-name check can be excluded only
// when the exact linked job belongs to an earlier attempt of this run.
func (o *ciObserver) historical(c ciCheck, current ciJoin, api string) bool {
	run, id := o.ids(c.Details)
	if run != current.Run.ID || id == 0 || c.Suite != current.Check.Suite || c.App != current.Check.App || !o.source(c.ciSource) || !nonblank(c.Node) || c.Node == current.Check.Node {
		return false
	}
	var detail ciCheck
	if !o.get(fmt.Sprintf("check-runs/%d", c.ID), &detail) || !reflect.DeepEqual(detail, c) {
		return false
	}
	var j ciJob
	if !o.get(fmt.Sprintf("actions/jobs/%d", id), &j) || j.ID != id || j.Run != run || j.Name != c.Name || j.URL != c.Details || j.Attempt <= 0 || j.Attempt >= current.Run.Attempt || !o.source(j.ciSource) || j.CheckURL != fmt.Sprintf("%srepos/%s/check-runs/%d", api, o.repo, c.ID) || j.Conclusion != c.Conclusion || j.Status != c.Status {
		return false
	}
	member, ok := ciPages[ciJob](o, fmt.Sprintf("actions/runs/%d/attempts/%d/jobs?", run, j.Attempt), "jobs", func(job ciJob) (int64, string) { return job.ID, job.Name }, c.Name)
	return ok && reflect.DeepEqual(member, j)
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
	for name := range o.known {
		if _, approved := o.gates[name]; !approved {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	var out []ciEvidence
	for _, name := range names {
		gate := name
		if parent := o.gates[name].parent; parent != "" {
			gate = parent
		}
		out = append(out, ciEvidence{Gate: gate, Job: name, Kind: "unverified", Reason: reason})
	}
	return out
}
func (o *ciObserver) batch(previous []ciEvidence) []ciEvidence {
	inventory, ok := o.inventory()
	if !ok {
		out := o.unverified("PR rollup or required inventory incomplete")
		// Preserve the last specific gap through an incomplete read. Never
		// reuse an earlier success, terminal failure or diagnostic.
		for i, e := range out {
			if _, approved := o.gates[e.Job]; !approved {
				out[i].Reason = "required gate lacks approved policy"
				continue
			}
			for _, old := range previous {
				if old.Job == e.Job && (old.Kind == "pending" || old.Kind == "unverified") && old.Reason != "not observed before deadline" {
					out[i].Reason = "PR rollup incomplete; last observed: " + strings.TrimPrefix(old.Reason, "PR rollup incomplete; last observed: ")
				}
			}
		}
		return out
	}
	o.cache = make(map[string]json.RawMessage)
	out := o.unverified("workflow, suite, attempt or job identity unverified")
	joins := map[string]ciJoin{}
	runs := map[int64]ciRun{}
	var merge string
	mergeConflict := false
	conflicts := map[int64]bool{}
	for i := range out {
		e := &out[i]
		g, ok := o.gates[e.Job]
		if !ok {
			e.Reason = "required gate lacks approved policy"
			continue
		}
		rows := inventory[e.Job]
		if len(rows) == 0 {
			e.Kind = "pending"
			e.Reason = "missing from PR rollup"
			continue
		}
		v := rows[0]
		if len(rows) == 1 && slices.Contains([]string{"QUEUED", "IN_PROGRESS", "WAITING", "PENDING", "REQUESTED"}, v.Status) {
			e.Kind = "pending"
			e.Reason = v.Status
			continue
		}
		x, reason := o.current(rows, g)
		if reason != "" {
			e.Reason = reason
			continue
		}
		if x.Job.Status != "completed" {
			e.Reason = "job status unverified"
			continue
		}
		joins[e.Job] = x
		r := x.Run
		if old, found := runs[g.Workflow]; found && !reflect.DeepEqual(old, r) {
			conflicts[g.Workflow] = true
		}
		runs[g.Workflow] = r
		e.Path, e.Details, e.Workflow, e.Run, e.Attempt, e.Suite, e.Check, e.ID = g.Path, x.Job.URL, g.Workflow, r.ID, r.Attempt, r.Suite, x.Check.ID, x.Job.ID
		e.Status, e.Conclusion = x.Job.Status, x.Job.Conclusion
		if ciConclusion(e.Conclusion) == "unverified" {
			e.Reason = "unsupported or absent conclusion"
			continue
		}
		if !o.workflow(&g, e.Job, o.Head) {
			e.Reason = "workflow revision unverified"
			continue
		}
		if g.aggregate {
			if !aggregateStep(x.Job, g) {
				e.Reason = "missing or contradictory Go aggregate step"
				continue
			}
		} else {
			oid, ok := o.checkout(x.Job, g, e)
			if !ok {
				e.Reason = "checkout evidence unavailable or contradictory"
				if e.Conclusion != "success" && e.Conclusion != "failure" {
					e.Kind = ciConclusion(e.Conclusion)
					e.Reason = "checkout unverified: " + ciConclusion(e.Conclusion)
				}
				continue
			}
			e.Tested = oid
			e.RevisionKind = "source"
			if oid != o.Head {
				e.RevisionKind = "merge"
				if merge != "" && merge != oid {
					mergeConflict = true
				}
				merge = oid
			}
			if e.Conclusion == "success" {
				if _, ok := ciProjectSteps(x.Job, g); !ok {
					e.invalidate("required project steps missing, out of order or unsuccessful")
					continue
				}
			}
		}
		e.Kind, e.Reason = ciConclusion(e.Conclusion), ""
		if e.Diagnostic != "" {
			e.Kind = "project step failed"
		}
	}
	clear(o.cache)
	for i := range out {
		e := &out[i]
		x, joined := joins[e.Job]
		if !joined {
			continue
		}
		y, reason := o.current(inventory[e.Job], o.gates[e.Job])
		switch {
		case conflicts[e.Workflow]:
			e.invalidate("jobs disagree on workflow run or attempt")
		case reason != "":
			e.invalidate("recheck: " + reason)
		case !reflect.DeepEqual(x, y):
			e.invalidate("current attempt or job identity changed or unavailable")
		case mergeConflict && e.RevisionKind == "merge":
			e.invalidate("tested merge revisions disagree")
		}
	}
	latest, ok := o.inventory()
	for i := range out {
		e := &out[i]
		if !ok {
			if e.Kind != "pending" && e.Kind != "unverified" {
				e.invalidate("PR rollup recheck incomplete")
			}
		} else if !reflect.DeepEqual(inventory[e.Job], latest[e.Job]) {
			e.invalidate("gate changed during observation")
		}
	}
	for name := range o.known {
		if !slices.ContainsFunc(out, func(e ciEvidence) bool { return e.Job == name }) {
			if _, approved := o.gates[name]; !approved {
				out = append(out, ciEvidence{Job: name, Gate: name, Kind: "unverified", Reason: "new required gate lacks approved policy"})
			}
		}
	}
	return out
}
func (e *ciEvidence) invalidate(reason string) {
	e.Kind, e.Reason, e.Diagnostic = "unverified", reason, ""
	e.Tested, e.RevisionKind = "", ""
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

func aggregateStep(j ciJob, g ciGate) bool {
	if len(j.Steps) < 2 || j.Steps[0].Name != "Set up job" || j.Steps[0].Number != 1 || j.Steps[0].Status != "completed" || j.Steps[0].Conclusion != "success" {
		return false
	}
	step := j.Steps[1]
	return step.Number == 2 && step.Name == g.Project && step.Status == "completed" &&
		step.Conclusion == j.Conclusion && goRunnerSteps(j, g, 2)
}

// GitHub may omit runner steps. Post actions unwind the pinned actions in
// reverse order, with gaps possible in the runner's step numbers.
func goRunnerSteps(j ciJob, g ciGate, start int) bool {
	var allowed []string
	if !g.aggregate {
		for _, name := range slices.Backward(g.steps) {
			if strings.HasPrefix(name, "Run actions/") {
				allowed = append(allowed, "Post "+name)
			}
		}
		allowed = append(allowed, "Post Run actions/checkout@"+g.Pin)
	}
	allowed = append(allowed, "Complete job")
	for i, step := range j.Steps[start:] {
		pos := slices.Index(allowed, step.Name)
		if pos < 0 || step.Number <= j.Steps[start+i-1].Number || step.Status != "completed" {
			return false
		}
		// Setup actions can skip their cache post step after a project failure.
		if step.Conclusion != "success" && !(j.Conclusion == "failure" && step.Conclusion == "skipped" && strings.HasPrefix(step.Name, "Post Run actions/setup-")) {
			return false
		}
		allowed = allowed[pos+1:]
	}
	return true
}
