package main

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
)

const ciGitPrefix = `^\[command\](?:/(?:usr/bin|usr/local/bin|opt/homebrew/bin|opt/local/bin)/)?git `

var ciGitLog = regexp.MustCompile(ciGitPrefix + `log -1 --format=(?:%H|'%H'|"%H")$`)
var ciGitEcho = regexp.MustCompile(ciGitPrefix + `(.+)$`)
var ciGitCommand = regexp.MustCompile(`(?i)\[command\]|\bgit(?:\.exe)?(?:\s|$)`)
var ciHeadAt = regexp.MustCompile(`^HEAD is now at ([0-9a-f]{4,40})(?: (.+))?$`)
var ciHeadValue = regexp.MustCompile(`^HEAD\s*[:=]\s*([0-9a-f]{4,40})$`)
var ciScopeLabel = regexp.MustCompile(`(?i)\b(?:GIT_(?:DIR|WORK_TREE|INDEX_FILE|COMMON_DIR|CONFIG\w*)|sparse-checkout|repository|ref|path)\s*[:=]`)
var ciHeadWord = regexp.MustCompile(`(?i)\bHEAD\b`)
var ciSubjectCommand = regexp.MustCompile(`(?i)\[command\]|/git(?:\.exe)?\s|\bgit(?:\.exe)?\s+(?:-|(?:checkout|switch|reset|restore|worktree|sparse-checkout|fetch|pull|clone|init|config|remote|submodule|merge|rebase|log|rev-parse|update-ref|symbolic-ref|read-tree|checkout-index)\b)`)
var ciHeadLabel = regexp.MustCompile(`(?i)\bHEAD\b\s*(?:[:=]|detached\b|is now at\b|(?:is\s+|at\s+)?[0-9a-f]{4,}\b)|\b(?:revision|commit|sha|oid)\b\s*(?:[:=]|is\b|at\b|detached\b|[0-9a-f]{4,}\b)|\bswitching to\b`)
var ciRevisionOutput = regexp.MustCompile(`(?i)[0-9a-f]{40}`)
var ciFetchRow = regexp.MustCompile(`^(?:[*+!=t-]\s+(?:\[|branch\b|.*->)|[0-9a-f]+\.\.[0-9a-f]+\s+.*->)`)
var ciFetchResult = regexp.MustCompile(`^\* (?:\[new ref\]|branch)\s+([0-9a-f]{40})\s+-> (\S+)$`)
var ciUnsupportedGroup = regexp.MustCompile(`(?i)^##\[group\].*\b(?:sparse[- ]checkout|lfs|submodules?|rest|removing auth)\b`)
var ciVersion = regexp.MustCompile(`^git version [0-9]+(?:\.[0-9]+){2,3}(?: \(Apple Git-[0-9.]+\))?$`)

// Keep the longest corroborating prefix. Only git log supplies the tested OID.
type ciCheckoutOutput struct {
	prefix                        string
	workspace, authFile           string
	hostInclude, containerInclude bool
	headAt, checkedOut, detached  bool
}

func (out *ciCheckoutOutput) agree(value string) bool {
	if strings.HasPrefix(value, out.prefix) {
		out.prefix = value
	}
	return strings.HasPrefix(out.prefix, value)
}

func (out *ciCheckoutOutput) target(target, pull string) bool {
	return pull != "" && target == pull || len(target) == 40 && revisionPattern.MatchString(target) && out.agree(target)
}

// Match complete argument lists. In particular, recognizing a Git subcommand
// alone would also admit global options, pathspecs or a second command.
func (out *ciCheckoutOutput) command(args string, d ciDelivery, direct bool, pull string) bool {
	switch args {
	case "version", "--version", "remote add origin https://" + d.Destination.Repository,
		"config --local gc.auto 0", "sparse-checkout disable", "config --local --unset-all extensions.worktreeConfig":
		return true
	}
	if dir, ok := strings.CutPrefix(args, "init "); ok {
		if out.workspace != "" || !ciRunnerPath.MatchString(dir) || path.Clean(dir) != dir || ciRevisionOutput.MatchString(dir) {
			return false
		}
		out.workspace = dir
		return true
	}
	if m := ciAuthHeader.FindStringSubmatch(args); m != nil {
		if out.authFile != "" || path.Clean(m[1]) != m[1] || ciRevisionOutput.MatchString(m[1]) {
			return false
		}
		out.authFile = m[1]
		return true
	}
	if out.authFile != "" {
		switch args {
		case "config --local includeIf.gitdir:" + out.workspace + "/.git.path " + out.authFile:
			out.hostInclude = true
			return out.workspace != ""
		case "config --local includeIf.gitdir:/github/workspace/.git.path " + out.containerFile():
			out.containerInclude = true
			return true
		}
	}
	if ciCheckoutAuth(args) {
		return true
	}
	if path, ok := strings.CutPrefix(args, "config --global --add safe.directory "); ok {
		return ciRunnerPath.MatchString(path)
	}
	if flags, ok := strings.CutPrefix(args, "-c protocol.version=2 fetch --no-tags --prune --no-recurse-submodules "); ok {
		target, ok := strings.CutPrefix(strings.TrimPrefix(flags, "--progress "), "--depth=1 origin ")
		if !ok {
			return false
		}
		if direct {
			return target == d.Head && out.agree(target)
		}
		oid, ref, ok := strings.Cut(target, ":")
		return ok && ref == pull && len(oid) == 41 && oid[0] == '+' && revisionPattern.MatchString(oid[1:]) && out.agree(oid[1:])
	}
	for _, prefix := range []string{"checkout --progress --force ", "checkout --force "} {
		if target, ok := strings.CutPrefix(args, prefix); ok {
			if out.checkedOut {
				return false
			}
			out.checkedOut = true
			return out.target(target, pull)
		}
	}
	return false
}

// checkout v6 stores its masked HTTP header in a temporary config file.
const ciAuthFile = `/(?:[\w.-]+/)*_temp/git-credentials-[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}\.config`

var ciAuthHeader = regexp.MustCompile(`^config --file (` + ciAuthFile + `) http\.https://github\.com/\.extraheader AUTHORIZATION: basic \*\*\*$`)
var ciRunnerPath = regexp.MustCompile(`^/(?:[a-zA-Z0-9_.-]+/)*[a-zA-Z0-9_.-]+$`)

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

func ciCheckoutAuth(args string) bool {
	return args == ciAuthOrigins || slices.Contains(ciAuthQueries, "git "+args)
}

func (out *ciCheckoutOutput) containerFile() string {
	return "/github/runner_temp/" + path.Base(out.authFile)
}

// Match the complete cleanup against setup. These rows never supply a revision.
func (out *ciCheckoutOutput) removal() []string {
	host := "includeif.gitdir:" + out.workspace + "/.git.path"
	const container = "includeif.gitdir:/github/workspace/.git.path"
	return append(slices.Clone(ciAuthQueries), host, container,
		"git config --local --get-all "+host, out.authFile,
		"git config --local --unset "+host+" "+out.authFile,
		"git config --local --get-all "+container, out.containerFile(),
		"git config --local --unset "+container+" "+out.containerFile(),
		"git "+ciAuthOrigins, "Removing credentials config '"+out.authFile+"'", "##[endgroup]")
}

func (out *ciCheckoutOutput) accept(line string, d ciDelivery, direct bool, pull string) bool {
	if match := ciGitEcho.FindStringSubmatch(line); match != nil {
		return out.command(match[1], d, direct, pull)
	}
	if out.detached && (line == "  git switch -c <new-branch-name>" || line == "  git switch -") {
		return true
	}
	line = strings.TrimSpace(line)
	if strings.HasPrefix(line, "Syncing repository:") {
		_, repository, _ := strings.Cut(d.Destination.Repository, "/")
		return line == "Syncing repository: "+repository
	}
	if strings.HasPrefix(line, "From ") {
		return line == "From https://"+d.Destination.Repository
	}
	if match := ciHeadAt.FindStringSubmatch(line); match != nil {
		if out.headAt || !out.agree(match[1]) {
			return false
		}
		out.headAt = true
		// The generated merge subject names the parents, not another HEAD.
		if !direct && match[2] == "Merge "+d.Head+" into "+d.Base {
			return true
		}
		return !ciSubjectCommand.MatchString(match[2]) && !ciCheckoutEvidence(match[2])
	}
	if match := ciHeadValue.FindStringSubmatch(line); match != nil {
		return out.agree(match[1])
	}
	if ciFetchRow.MatchString(line) {
		match := ciFetchResult.FindStringSubmatch(line)
		if match == nil {
			return false
		}
		if direct {
			return strings.HasPrefix(line, "* branch ") && match[2] == "FETCH_HEAD" && out.agree(match[1])
		}
		return strings.HasPrefix(line, "* [new ref] ") && match[2] == strings.TrimPrefix(pull, "refs/remotes/") && out.agree(match[1])
	}
	if target, ok := strings.CutPrefix(line, "Note: switching to '"); ok {
		target, ok = strings.CutSuffix(target, "'.")
		return ok && out.target(target, pull)
	}
	// Git's own advice and version banner are not command echoes.
	switch line {
	case "You are in 'detached HEAD' state. You can look around, make experimental":
		out.detached = true
		return true
	case `hint: will change to "main" in Git 3.0. To configure the initial branch name`,
		`hint: Disable this message with "git config set advice.defaultBranchName false"`,
		"##[group]Getting Git version info", "Adding repository directory to the temporary git global config as a safe directory",
		"hint: \tgit config --global init.defaultBranch <name>", "hint: \tgit branch -m <name>",
		"hint:   git config --global init.defaultBranch <name>", "hint:   git branch -m <name>":
		return true
	}
	if path, ok := strings.CutPrefix(line, "Initialized empty Git repository in "); ok {
		return out.workspace != "" && path == out.workspace+"/.git/"
	}
	if path, ok := strings.CutPrefix(line, "Temporarily overriding HOME='"); ok {
		path, ok = strings.CutSuffix(path, "' before making global git config changes")
		return ok && ciRunnerPath.MatchString(path)
	}
	return ciVersion.MatchString(line) || !ciCheckoutMarker(line)
}

// At second precision setup and the next step can overlap checkout. Their
// output cannot supply a second checkout, input selection or revision.
func ciCheckoutMarker(line string) bool {
	return ciGitCommand.MatchString(line) || ciHeadWord.MatchString(line) || ciCheckoutEvidence(line)
}

// A commit subject can mention Git or HEAD in ordinary prose.
func ciCheckoutEvidence(line string) bool {
	line = strings.TrimSpace(line)
	if ciUnsupportedGroup.MatchString(line) || strings.HasPrefix(line, "##[group]Run actions/checkout@") || ciScopeLabel.MatchString(line) || ciHeadLabel.MatchString(line) || ciRevisionOutput.MatchString(line) || ciFetchRow.MatchString(line) {
		return true
	}
	return ciCheckoutInput(line)
}

func ciCheckoutInput(line string) bool {
	key, _, ok := strings.Cut(line, ":")
	if ok {
		switch key {
		case "with", "ref", "repository", "persist-credentials", "path", "sparse-checkout", "filter", "github-server-url", "ssh-key", "submodules", "lfs", "fetch-tags", "fetch-depth", "clean", "revision",
			"sparse-checkout-cone-mode", "ssh-known-hosts", "ssh-strict", "ssh-user", "show-progress", "set-safe-directory":
			return true
		}
	}
	return false
}

func ciLogLine(row string, step ciStep) (string, bool) {
	stamp, line, ok := strings.Cut(strings.TrimSuffix(row, "\r"), " ")
	at, err := time.Parse(time.RFC3339Nano, strings.TrimPrefix(stamp, "\ufeff"))
	return line, ok && err == nil && !at.Before(step.Started) && !at.Truncate(time.Second).After(step.Completed)
}

// Runner input echo and action output are separate regions. A command in
// the former, or after another step starts, cannot establish a revision.
func checkoutRevision(data []byte, g ciGate, d ciDelivery, step, next ciStep) (string, bool) {
	active, inputs, with, env, want := false, false, false, false, false
	fields := map[string]string{}
	oid := ""
	var output ciCheckoutOutput
	var removal []string
	allowRemoval := false
	pull := ""
	if !g.Direct {
		pull = fmt.Sprintf("refs/remotes/pull/%d/merge", d.PR.Number)
	}
	environment := map[string]bool{}
	_, repository, _ := strings.Cut(d.Destination.Repository, "/")
	var previous time.Time
	nextGroup, ended := false, false
	nextSection, needValue := "", false
	for row := range strings.SplitSeq(strings.TrimSuffix(string(data), "\n"), "\n") {
		stamp, line, ok := strings.Cut(strings.TrimSuffix(row, "\r"), " ")
		at, err := time.Parse(time.RFC3339Nano, strings.TrimPrefix(stamp, "\ufeff"))
		// Validate chronology across setup, checkout and later output before
		// deciding whether this row can contribute checkout evidence.
		if !ok || err != nil || at.Before(previous) {
			return "", false
		}
		previous = at
		if ended {
			// Runner timestamps overlap at second precision. Keep scanning for
			// another apparent boundary, without treating later project output
			// as checkout evidence.
			if line == "##[group]"+next.Name || line == "##[group]"+step.Name {
				return "", false
			}
			if !at.Truncate(time.Second).After(step.Completed) && ciCheckoutMarker(line) {
				return "", false
			}
			continue
		}
		if at.Before(step.Started) {
			if strings.HasPrefix(line, "##[group]Run actions/checkout@") {
				return "", false
			}
			continue
		}
		if nextGroup {
			// Require the complete runner input group, including its close.
			// A heading alone can be part of the action's own output.
			if at.Truncate(time.Second).After(next.Completed) {
				return "", false
			}
			switch line {
			case "##[endgroup]":
				if needValue {
					return "", false
				}
				ended = true
			case "  with:", "  env:":
				if needValue || nextSection == "  env:" || nextSection == line {
					return "", false
				}
				nextSection, needValue = line, true
			default:
				if nextSection != "" {
					key, value, ok := strings.Cut(line, ": ")
					if !ok || !strings.HasPrefix(key, "    ") || strings.TrimSpace(key) == "" || value == "" {
						return "", false
					}
					needValue = false
					// The release job repeats its pinned source in setup-go.
					if nextSection == "  env:" && g.Direct && line == "    CANDIDATE_COMMIT: "+d.Head {
						continue
					}
				}
				if ciCheckoutMarker(line) || strings.HasPrefix(strings.TrimSpace(line), "##[group]") {
					return "", false
				}
			}
			continue
		}
		if len(removal) > 0 {
			if strings.HasPrefix(removal[0], "git ") {
				m := ciGitEcho.FindStringSubmatch(line)
				if m == nil {
					return "", false
				}
				line = "git " + m[1]
			}
			if at.Truncate(time.Second).After(step.Completed) || line != removal[0] {
				return "", false
			}
			removal = removal[1:]
			continue
		}
		if strings.HasPrefix(line, "##[group]Run ") {
			if active {
				if inputs || want || oid == "" {
					return "", false
				}
				// API step times have second precision. In the overlap only
				// the pinned next runner step can close checkout.
				if line != "##[group]"+next.Name || at.Before(next.Started) || at.Truncate(time.Second).After(next.Completed) {
					return "", false
				}
				nextGroup = true
				continue
			}
			if line != "##[group]"+step.Name || at.Truncate(time.Second).After(step.Completed) {
				return "", false
			}
			active, inputs = true, true
			continue
		}
		if at.Truncate(time.Second).After(step.Completed) {
			return "", false
		}
		if !active {
			if ciCheckoutMarker(line) {
				return "", false
			}
			continue
		}
		if inputs {
			switch line {
			case "##[endgroup]":
				if env && len(environment) == 0 {
					return "", false
				}
				inputs = false
			case "  with:":
				if with || env {
					return "", false
				}
				with = true
			case "  env:":
				if !with || env {
					return "", false
				}
				with, env = false, true
			default:
				if !strings.HasPrefix(line, "    ") {
					return "", false
				}
				key, value, ok := strings.Cut(line[4:], ": ")
				if !ok || key == "" || strings.TrimSpace(key) != key || (!with && !env) {
					return "", false
				}
				if !with {
					if environment[key] || !(key == "GOTOOLCHAIN" && value == "local" ||
						key == "CANDIDATE_COMMIT" && g.Direct && value == d.Head || key == "CI" && value == "true") {
						return "", false
					}
					environment[key] = true
					continue
				}
				if _, dup := fields[key]; dup {
					return "", false
				}
				// Non-default source or worktree selection would contradict
				// the approved checkout even when the echoed SHA matches.
				switch key {
				case "repository", "ref", "persist-credentials":
					// Checked against the delivery below.
				case "token":
					if value != "***" {
						return "", false
					}
				case "ssh-user":
					if value != "git" {
						return "", false
					}
				case "path", "sparse-checkout", "filter", "github-server-url", "ssh-key", "ssh-known-hosts":
					if value != "" {
						return "", false
					}
				case "submodules", "lfs", "fetch-tags":
					if value != "false" {
						return "", false
					}
				case "fetch-depth":
					if value != "1" {
						return "", false
					}
				case "clean", "ssh-strict", "sparse-checkout-cone-mode", "show-progress", "set-safe-directory":
					if value != "true" {
						return "", false
					}
				default:
					return "", false
				}
				fields[key] = value
			}
			continue
		}
		if want {
			if !revisionPattern.MatchString(line) || len(line) != 40 || oid != "" || !strings.HasPrefix(line, output.prefix) {
				return "", false
			}
			oid = line
			allowRemoval = true
			want = false
			continue
		}
		if allowRemoval {
			allowRemoval = false
			if line == "##[group]Removing auth" && output.hostInclude && output.containerInclude {
				removal = output.removal()
				continue
			}
		}
		trimmed := strings.TrimSpace(line)
		switch {
		case oid != "" && (ciCheckoutMarker(line) || strings.HasPrefix(trimmed, "##[group]")):
			return "", false
		case ciGitLog.MatchString(line):
			want = true
		case !output.accept(line, d, g.Direct, pull):
			return "", false
		}
	}
	ref, hasRef := fields["ref"]
	return oid, ended && oid != "" && !want && !inputs && fields["persist-credentials"] == "false" && fields["repository"] == repository && hasRef == g.Direct && (!hasRef || ref == d.Head)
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
	oid, ok := checkoutRevision(data, g, o.ciDelivery, step, next)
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
