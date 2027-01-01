package main

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
)

var ciGitLog = regexp.MustCompile(`^\[command\](?:[^ ]*/)?git log -1 --format=(?:%H|'%H'|"%H")$`)

// Outside checkout action output, any Git invocation is ambiguous, including
// aliases and commands with global options.
var ciGitCommand = regexp.MustCompile(`(?i)(?:^|\[command\]|\s)(?:\S*[/\\])?git(?:\.exe)?(?:\s|$)`)
var ciHeadAt = regexp.MustCompile(`^HEAD is now at ([0-9a-f]{4,40})(?:\s|$)`)
var ciHeadLabel = regexp.MustCompile(`(?i)^HEAD\s+is\s+now\s+at\b`)
var ciRevisionOutput = regexp.MustCompile(`(?i)\b[0-9a-f]{40}(?:[0-9a-f]{24})?\b`)

// At second precision setup and the next step can overlap checkout. Their
// output cannot supply a second checkout, input selection or revision.
func ciCheckoutMarker(line string) bool {
	line = strings.TrimSpace(line)
	if strings.HasPrefix(line, "##[group]Run actions/checkout@") || ciHeadLabel.MatchString(line) || ciRevisionOutput.MatchString(line) || ciGitCommand.MatchString(line) {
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
	oid, actionHead := "", ""
	_, repository, _ := strings.Cut(d.Destination.Repository, "/")
	var previous time.Time
	nextGroup, ended := false, false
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
			if line == "##[endgroup]" {
				ended = true
				continue
			}
			// The pinned next action can echo its own with/env headers.
			// The entire group must be free of conflicting checkout evidence.
			if line != "  with:" && ciCheckoutMarker(line) {
				return "", false
			}
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "##[group]") || strings.HasPrefix(trimmed, "[command]") {
				return "", false
			}
			continue
		}
		if strings.HasPrefix(line, "##[group]Run ") {
			if active {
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
					if key == "ref" || key == "persist-credentials" || key == "repository" {
						return "", false
					}
					continue
				}
				if _, dup := fields[key]; dup {
					return "", false
				}
				// Non-default source or worktree selection would contradict
				// the approved checkout even when the echoed SHA matches.
				switch key {
				case "path", "sparse-checkout", "filter", "github-server-url", "ssh-key":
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
				case "clean":
					if value != "true" {
						return "", false
					}
				}
				fields[key] = value
			}
			continue
		}
		if want {
			if !revisionPattern.MatchString(line) || len(line) != 40 || oid != "" || !strings.HasPrefix(line, actionHead) {
				return "", false
			}
			oid = line
			want = false
			continue
		}
		trimmed := strings.TrimSpace(line)
		switch {
		case oid != "" && (ciCheckoutMarker(line) || strings.HasPrefix(trimmed, "[command]") || strings.HasPrefix(trimmed, "##[group]")):
			return "", false
		case ciGitLog.MatchString(line):
			want = true
		case revisionPattern.MatchString(trimmed), ciCheckoutInput(trimmed), strings.Contains(line, "git log -1 --format="):
			return "", false
		case ciHeadLabel.MatchString(trimmed):
			// Git may abbreviate HEAD during checkout. Only the subsequent
			// canonical log command and full OID can establish the revision.
			match := ciHeadAt.FindStringSubmatch(trimmed)
			if match == nil || actionHead != "" {
				return "", false
			}
			actionHead = match[1]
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
