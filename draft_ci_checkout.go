package main

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"
)

var ciVersion = regexp.MustCompile(`^git version [0-9]+(?:\.[0-9]+){2,3}(?: \(Apple Git-[0-9.]+\))?$`)

const ciAuthOrigins = `submodule foreach --recursive git config --local --show-origin --name-only --get-regexp remote.origin.url`

var ciAuthQueries = []string{
	"Removing SSH command configuration",
	`git config --local --name-only --get-regexp core\.sshCommand`,
	`git submodule foreach --recursive sh -c "git config --local --name-only --get-regexp 'core\.sshCommand' && git config --local --unset-all 'core.sshCommand' || :"`,
	"Removing HTTP extra header",
	`git config --local --name-only --get-regexp http\.https\:\/\/github\.com\/\.extraheader`,
	`git submodule foreach --recursive sh -c "git config --local --name-only --get-regexp 'http\.https\:\/\/github\.com\/\.extraheader' && git config --local --unset-all 'http.https://github.com/.extraheader' || :"`,
	"Removing includeIf entries pointing to credentials config files",
	`git config --local --name-only --get-regexp ^includeIf\.gitdir:`,
}

func ciLogLine(row string, step ciStep) (string, bool) {
	stamp, line, ok := strings.Cut(strings.TrimSuffix(row, "\r"), " ")
	at, err := time.Parse(time.RFC3339Nano, strings.TrimPrefix(stamp, "\ufeff"))
	return line, ok && err == nil && !at.Before(step.Started) && !at.Truncate(time.Second).After(step.Completed)
}

// Frame both steps before interpreting any output. API times have second
// precision. In an overlapping second only framed rows are admissible.
func checkoutRevision(data []byte, g ciGate, d ciDelivery, job string, setup, step, next ciStep) (string, bool) {
	var action, following ciRows
	var previous time.Time
	closed, setupDone := false, false
	for row := range strings.SplitSeq(strings.TrimSuffix(strings.TrimPrefix(string(data), "\ufeff"), "\n"), "\n") {
		stamp, line, ok := strings.Cut(strings.TrimSuffix(row, "\r"), " ")
		at, err := time.Parse(time.RFC3339Nano, stamp)
		if !ok || err != nil || at.Before(previous) || strings.ContainsAny(line, "\r\x00") {
			return "", false
		}
		previous = at
		if at.Before(step.Started) {
			if strings.HasPrefix(line, "##[group]Run ") {
				return "", false
			}
			continue
		}
		second := at.Truncate(time.Second)
		switch {
		case len(action) == 0 && !setupDone && second.Equal(setup.Completed) && line == "Complete job name: "+job:
			setupDone = true
		case closed:
			if line == "##[group]"+next.Name || strings.HasPrefix(line, "##[group]Run actions/checkout@") {
				return "", false
			}
			if !second.After(step.Completed) && !ciAdjacentOutput(line, g) {
				return "", false
			}
		case len(following) != 0 || line == "##[group]"+next.Name:
			if at.Before(next.Started) || second.After(next.Completed) || len(following) >= 32 {
				return "", false
			}
			following = append(following, line)
			closed = line == "##[endgroup]"
		default:
			if second.After(step.Completed) || len(action) >= 160 {
				return "", false
			}
			action = append(action, line)
		}
	}
	if !closed || g.Pin != checkoutPin || !following.boundary(g, d) ||
		!action.take("##[group]"+step.Name, "  with:") {
		return "", false
	}
	_, repo, _ := strings.Cut(d.Destination.Repository, "/")
	const persist = "    persist-credentials: false"
	if g.Direct {
		ref := "    ref: " + d.Head
		if !action.take(ref, persist) && !action.take(persist, ref) {
			return "", false
		}
	} else if !action.take(persist) {
		return "", false
	}
	if !action.take("    repository: "+repo,
		"    token: ***", "    ssh-strict: true", "    ssh-user: git", "    clean: true",
		"    sparse-checkout-cone-mode: true", "    fetch-depth: 1", "    fetch-tags: false",
		"    show-progress: true", "    lfs: false", "    submodules: false", "    set-safe-directory: true") ||
		!action.environment(g, d) || !action.take("##[endgroup]", "Syncing repository: "+repo, "##[group]Getting Git version info") {
		return "", false
	}
	return action.checkout(g.Direct, d)
}

// Only known output from the framed next step can share checkout's last second.
func ciAdjacentOutput(line string, g ciGate) bool {
	name := g.steps[0]
	switch {
	case !g.builtInChecks:
		return line == "ok" || line == "Done"
	case strings.HasPrefix(name, "Run actions/setup-go@"):
		return line == "Setup go version spec go.mod"
	case strings.HasPrefix(name, "Run actions/setup-node@"):
		return line == "Attempting to download 26.13.1..."
	default:
		return false
	}
}

type ciRows []string

func (r *ciRows) take(lines ...string) bool {
	if len(*r) < len(lines) {
		return false
	}
	for i, line := range lines {
		if (*r)[i] != line {
			return false
		}
	}
	*r = (*r)[len(lines):]
	return true
}

func (r *ciRows) pop() string {
	if len(*r) == 0 {
		return ""
	}
	line := (*r)[0]
	*r = (*r)[1:]
	return line
}

func (r *ciRows) environment(g ciGate, d ciDelivery) bool {
	if !g.builtInChecks {
		return true
	}
	if g.Direct {
		return r.take("  env:", "    CANDIDATE_COMMIT: "+d.Head)
	}
	if strings.HasPrefix(g.steps[0], "Run actions/setup-go@") {
		return r.take("  env:", "    GOTOOLCHAIN: local")
	}
	return true
}

func (r ciRows) boundary(g ciGate, d ciDelivery) bool {
	name := g.steps[0]
	if !r.take("##[group]" + name) {
		return false
	}
	switch {
	case !g.builtInChecks:
		// The observer already matched name to the pinned workflow's first run step.
		cmd, ok := strings.CutPrefix(name, "Run ")
		if !ok || cmd == "" {
			return false
		}
		if !r.take(cmd) && !r.take("  "+cmd) && !r.take("\x1b[36;1m"+cmd+"\x1b[0m") {
			return false
		}
		if !r.take("  shell: /usr/bin/bash -e {0}") && !r.take("  shell: /usr/bin/bash --noprofile --norc -e -o pipefail {0}") {
			return false
		}
	case strings.HasPrefix(name, "Run actions/setup-go@"):
		if !r.take("  with:", "    go-version-file: go.mod", "    cache: false") {
			return false
		}
		r.take("    check-latest: false")
		r.take("    token: ***")
	case strings.HasPrefix(name, "Run actions/setup-node@"):
		if !r.take("  with:", "    node-version: 26.13.1", "    package-manager-cache: false") {
			return false
		}
		r.take("    always-auth: false")
		r.take("    check-latest: false")
		r.take("    token: ***")
	}
	return r.environment(g, d) && r.take("##[endgroup]") && len(r) == 0
}

var ciGitVersion = regexp.MustCompile(`^(\[command\](?:/(?:usr/bin|usr/local/bin|opt/homebrew/bin|opt/local/bin)/)?git )version$`)

const ciUUID = `[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}`

var ciCredentials = regexp.MustCompile(`^git-credentials-` + ciUUID + `\.config$`)
var ciTemporaryHome = regexp.MustCompile(`^(?:home|` + ciUUID + `)$`)

func (r *ciRows) authQueries(git string) bool {
	for _, row := range ciAuthQueries {
		if args, ok := strings.CutPrefix(row, "git "); ok {
			row = git + args
		}
		if !r.take(row) {
			return false
		}
	}
	return true
}

func (r ciRows) checkout(direct bool, d ciDelivery) (string, bool) {
	const end = "##[endgroup]"

	_, repo, _ := strings.Cut(d.Destination.Repository, "/")
	root := "/home/runner/work"
	if len(r) > 0 && strings.HasPrefix(r[0], "Working directory is '/Users/runner/work/") {
		root = "/Users/runner/work"
	}
	dir := root + "/" + path.Base(repo) + "/" + path.Base(repo)
	r.take("Working directory is '" + dir + "'")
	m := ciGitVersion.FindStringSubmatch(r.pop())
	if m == nil || !ciVersion.MatchString(r.pop()) || !r.take(end) {
		return "", false
	}
	git := m[1]
	temp := root + "/_temp/"
	home, ok := strings.CutPrefix(r.pop(), "Temporarily overriding HOME='"+temp)
	home, closed := strings.CutSuffix(home, "' before making global git config changes")
	if !ok || !closed || !ciTemporaryHome.MatchString(home) ||
		!r.take("Adding repository directory to the temporary git global config as a safe directory",
			git+"config --global --add safe.directory "+dir) {
		return "", false
	}
	r.take("Deleting the contents of '" + dir + "'")
	if !r.take("##[group]Initializing the repository", git+"init "+dir) {
		return "", false
	}
	r.take(ciInitAdvice...)
	if !r.take("Initialized empty Git repository in "+dir+"/.git/", git+"remote add origin https://"+d.Destination.Repository, end,
		"##[group]Disabling automatic garbage collection", git+"config --local gc.auto 0", end,
		"##[group]Setting up auth") || !r.authQueries(git) || !r.take(git+ciAuthOrigins) {
		return "", false
	}
	file, ok := strings.CutPrefix(r.pop(), git+"config --file "+temp)
	file, closed = strings.CutSuffix(file, " http.https://github.com/.extraheader AUTHORIZATION: basic ***")
	host, container := temp+file, "/github/runner_temp/"+file
	hostKey, containerKey := "gitdir:"+dir+"/.git.path", "gitdir:/github/workspace/.git.path"
	if !ok || !closed || !ciCredentials.MatchString(file) ||
		!r.take(git+"config --local includeIf."+hostKey+" "+host, git+"config --local includeIf."+containerKey+" "+container, end,
			"##[group]Fetching the repository") {
		return "", false
	}
	oid, ok := r.revision(git, direct, d)
	if !ok || !r.take("##[group]Removing auth") || !r.authQueries(git) {
		return "", false
	}
	h, c := "includeif."+hostKey, "includeif."+containerKey
	if !r.take(h, c, git+"config --local --get-all "+h, host, git+"config --local --unset "+h+" "+host,
		git+"config --local --get-all "+c, container, git+"config --local --unset "+c+" "+container,
		git+ciAuthOrigins, "Removing credentials config '"+host+"'", end) || len(r) != 0 {
		return "", false
	}
	return oid, true
}

const ciProgressCount = ` *(?:100|[0-9]{1,2})% \([0-9]+/[0-9]+\)`
const ciProgressSize = `(?:, [0-9]+(?:\.[0-9]+)? (?:bytes|[KMG]iB) \| [0-9]+(?:\.[0-9]+)? (?:bytes|[KMG]iB)/s)?`

var ciFetchProgress = regexp.MustCompile(`^(?:remote: (?:Enumerating objects: [0-9]+, done\.|(?:Counting|Compressing) objects:` + ciProgressCount +
	`(?:, done\.)?|Total [0-9]+ \(delta [0-9]+\), reused [0-9]+ \(delta [0-9]+\), pack-reused [0-9]+(?: \(from [0-9]+\))?)|Receiving objects:` +
	ciProgressCount + ciProgressSize + `(?:, done\.)?|Resolving deltas:` + ciProgressCount + `(?:, done\.)?) *$`)
var ciCheckoutProgress = regexp.MustCompile(`^Updating files:` + ciProgressCount + `(?:, done\.)? *$`)

func (r *ciRows) progress(pattern *regexp.Regexp) {
	for len(*r) > 0 && pattern.MatchString((*r)[0]) {
		r.pop()
	}
}

func (r *ciRows) revision(git string, direct bool, d ciDelivery) (string, bool) {
	fetch, ok := strings.CutPrefix(r.pop(), git+"-c protocol.version=2 fetch --no-tags --prune --no-recurse-submodules ")
	spec, depth := strings.CutPrefix(strings.TrimPrefix(fetch, "--progress "), "--depth=1 origin ")
	if !ok || !depth {
		return "", false
	}
	oid, target := d.Head, d.Head
	result := " * branch            " + oid + " -> FETCH_HEAD"
	if !direct {
		pull := fmt.Sprintf("pull/%d/merge", d.PR.Number)
		target = "refs/remotes/" + pull
		source, ref, found := strings.Cut(spec, ":")
		oid, ok = strings.CutPrefix(source, "+")
		if !found || ref != target || !ok || len(oid) != 40 || !revisionPattern.MatchString(oid) {
			return "", false
		}
		result = " * [new ref]         " + oid + " -> " + pull
	} else if spec != oid {
		return "", false
	}
	r.progress(ciFetchProgress)
	if !r.take("From https://"+d.Destination.Repository, result, "##[endgroup]",
		"##[group]Determining the checkout info", "##[endgroup]", git+"sparse-checkout disable",
		git+"config --local --unset-all extensions.worktreeConfig", "##[group]Checking out the ref",
		git+"checkout --progress --force "+target) {
		return "", false
	}
	r.progress(ciCheckoutProgress)
	if r.take("Note: switching to '" + target + "'.") {
		r.take(ciDetachedAdvice...)
	}
	// Only the subject in Git's HEAD summary is opaque. It may itself
	// describe commands or revisions and is never proof of the commit.
	summary, ok := strings.CutPrefix(r.pop(), "HEAD is now at ")
	short, _, _ := strings.Cut(summary, " ")
	if !ok || len(short) < 7 || !strings.HasPrefix(oid, short) ||
		!r.take("##[endgroup]", git+"log -1 --format=%H") {
		return "", false
	}
	tested := r.pop()
	if tested != oid {
		return "", false
	}
	return tested, true
}

var ciInitAdvice = []string{
	"hint: Using 'master' as the name for the initial branch. This default branch name",
	"hint: will change to \"main\" in Git 3.0. To configure the initial branch name",
	"hint: to use in all of your new repositories, which will suppress this warning,",
	"hint: call:",
	"hint:",
	"hint: ",
	"hint:",
	"hint: Names commonly chosen instead of 'master' are 'main', 'trunk' and",
	"hint: 'development'. The just-created branch can be renamed via this command:",
	"hint:",
	"hint: ",
	"hint:",
	"hint: Disable this message with \"git config set advice.defaultBranchName false\"",
}

var ciDetachedAdvice = []string{
	"",
	"You are in 'detached HEAD' state. You can look around, make experimental",
	"changes and commit them, and you can discard any commits you make in this",
	"state without impacting any branches by switching back to a branch.",
	"",
	"If you want to create a new branch to retain commits you create, you may",
	"do so (now or later) by using -c with the switch command. Example:",
	"",
	"  git switch -c <new-branch-name>",
	"",
	"Or undo this operation with:",
	"",
	"  git switch -",
	"",
	"Turn off this advice by setting config variable advice.detachedHead to false",
	"",
}

func (o *ciObserver) checkout(j ciJob, g ciGate, e *ciEvidence) (string, bool) {
	if len(j.Steps) < 3 || len(g.steps) == 0 {
		return "", false
	}
	setup, step := j.Steps[0], j.Steps[1]
	if setup.Number != 1 || setup.Name != "Set up job" || setup.Status != "completed" || setup.Conclusion != "success" || setup.Started.IsZero() || setup.Completed.Before(setup.Started) || step.Started.Before(setup.Completed) || step.Started.IsZero() || step.Completed.Before(step.Started) || step.Number != 2 || step.Name != "Run actions/checkout@"+g.Pin || step.Status != "completed" || step.Conclusion != "success" {
		return "", false
	}
	next := j.Steps[2]
	if next.Number != 3 || next.Name != g.steps[0] || next.Started.Before(step.Completed) || next.Completed.Before(next.Started) {
		return "", false
	}
	var data []byte
	if o.read(func(ctx context.Context) error { var err error; data, err = o.log(ctx, o.ciDelivery, j.ID); return err }) != nil {
		return "", false
	}
	oid, ok := checkoutRevision(data, g, o.ciDelivery, j.Name, setup, step, next)
	if !ok {
		return "", false
	}
	if oid == o.Head {
		if !g.Direct {
			return "", false
		}
	} else {
		if g.Direct || oid == o.Base || oid == o.Original {
			return "", false
		}
		var commit struct {
			SHA     string
			Parents []struct{ SHA string }
		}
		if !o.get("git/commits/"+oid, &commit) || commit.SHA != oid || len(commit.Parents) != 2 || commit.Parents[0].SHA != o.Base || commit.Parents[1].SHA != o.Head || !o.workflow(&g, j.Name, oid) {
			return "", false
		}
	}
	if j.Conclusion == "failure" {
		if failed, ok := ciProjectSteps(j, g); ok {
			if diag := projectDiagnostic(data, failed); diag != "" {
				e.Diagnostic = fmt.Sprintf("job %d step %d at %s: %s", j.ID, failed.Number, oid, diag)
			}
		}
	}
	return oid, true
}

// For failures, require one failed project step with successful prerequisites.
// For green, all approved steps must have run successfully in order.
func ciProjectSteps(j ciJob, g ciGate) (ciStep, bool) {
	var failed ciStep
	if len(g.steps) == 0 || len(j.Steps) < 2+len(g.steps) {
		return failed, false
	}
	if g.parent != "" && !goRunnerSteps(j, g, 2+len(g.steps)) {
		return failed, false
	}
	prev := j.Steps[1].Completed
	for i, s := range j.Steps[2:] {
		if s.Number <= j.Steps[i+1].Number || s.Status != "completed" {
			return failed, false
		}
		if i < len(g.steps) {
			if s.Name != g.steps[i] || s.Number != i+3 {
				return failed, false
			}
		} else if s.Name == g.Project || strings.HasPrefix(s.Name, "Run actions/checkout@") {
			return failed, false
		}
		if s.Conclusion == "skipped" && (failed.Number != 0 || i >= len(g.steps)) {
			continue
		}
		if s.Started.Before(prev) || s.Completed.Before(s.Started) {
			return failed, false
		}
		prev = s.Completed
		if s.Conclusion == "success" {
			continue
		}
		if s.Conclusion != "failure" || j.Conclusion != "failure" || s.Name != g.Project || failed.Number != 0 {
			return failed, false
		}
		failed = s
	}
	return failed, j.Conclusion == "success" || failed.Number != 0
}

// Only emit recognized categories. Neither a generic nonzero exit nor raw
// runner text identifies a project defect.
func projectDiagnostic(data []byte, step ciStep) string {
	active, output := false, false
	diag := ""
	for row := range strings.SplitSeq(string(data), "\n") {
		line, ok := ciLogLine(row, step)
		if !ok {
			if active {
				break
			}
			continue
		}
		if strings.HasPrefix(line, "##[group]Run ") {
			if line == "##[group]"+step.Name {
				if active {
					return ""
				}
				active = true
			} else if active {
				break
			}
			continue
		}
		if !active {
			continue
		}
		if line == "##[endgroup]" {
			output = true
			continue
		}
		if !output {
			continue
		}
		switch {
		case strings.HasPrefix(line, "--- FAIL: "):
			diag = "Go test failure"
		case strings.HasPrefix(line, "not ok "):
			diag = "TAP test failure"
		case strings.Contains(line, "[build failed]"):
			diag = "Go build failure"
		}
	}
	return diag
}
