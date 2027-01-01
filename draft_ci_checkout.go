package main

import (
	"context"
	"regexp"
	"strings"
	"time"
)

var ciGitLog = regexp.MustCompile(`^\[command\](?:[^ ]*/)?git log -1 --format=['"]?%H['"]?$`)

// Only the first action following runner setup can supply the checkout.
// Stop at the next step even if the expected git command never appeared.
func checkoutRevision(data []byte, g ciGate, head string, step ciStep) (string, bool) {
	start := "##[group]Run actions/checkout@" + g.Pin
	active, want, persist, ref := false, false, false, false
	oid := ""
	for row := range strings.SplitSeq(string(data), "\n") {
		stamp, line, ok := strings.Cut(strings.TrimSuffix(row, "\r"), " ")
		if !ok {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, strings.TrimPrefix(stamp, "\ufeff"))
		if err != nil {
			continue
		}
		// The Jobs API reports whole seconds. The runner log has subsecond precision.
		if at.Before(step.Started) {
			continue
		}
		if at.Truncate(time.Second).After(step.Completed) {
			break
		}
		if strings.HasPrefix(line, "##[group]Run ") {
			if active {
				break
			}
			if line != start {
				return "", false
			}
			active = true
			continue
		}
		if !active {
			continue
		}
		if want {
			if !revisionPattern.MatchString(line) || len(line) != 40 || oid != "" {
				return "", false
			}
			oid = line
			want = false
			continue
		}
		switch {
		case strings.HasPrefix(strings.TrimSpace(line), "persist-credentials:"):
			if persist || strings.TrimSpace(line) != "persist-credentials: false" {
				return "", false
			}
			persist = true
		case strings.HasPrefix(strings.TrimSpace(line), "ref:"):
			if ref || !g.Direct || strings.TrimSpace(line) != "ref: "+head {
				return "", false
			}
			ref = true
		case ciGitLog.MatchString(line):
			want = true
		case revisionPattern.MatchString(line):
			return "", false
		}
	}
	return oid, oid != "" && !want && persist && ref == g.Direct
}
func (o *ciObserver) checkout(j ciJob, g ciGate, e *ciEvidence) (string, bool) {
	if len(j.Steps) < 3 {
		return "", false
	}
	step := j.Steps[1]
	if step.Started.IsZero() || step.Completed.Before(step.Started) || step.Number != 2 || step.Name != "Run actions/checkout@"+g.Pin || step.Status != "completed" || step.Conclusion != "success" {
		return "", false
	}
	var data []byte
	if o.read(func(ctx context.Context) error { var err error; data, err = o.log(ctx, o.ciDelivery, j.ID); return err }) != nil {
		return "", false
	}
	oid, ok := checkoutRevision(data, g, o.Head, step)
	if !ok {
		return "", false
	}
	if j.Conclusion == "failure" && g.Project != "" {
		e.Diagnostic = projectDiagnostic(data, g.Project)
	}
	if oid == o.Head {
		return oid, g.Direct
	}
	if g.Direct || oid == o.Base || oid == o.Original {
		return "", false
	}
	var commit struct {
		SHA     string
		Parents []struct{ SHA string }
	}
	return oid, o.get("git/commits/"+oid, &commit) && commit.SHA == oid && len(commit.Parents) == 2 && commit.Parents[0].SHA == o.Base && commit.Parents[1].SHA == o.Head && o.workflow(g, oid)
}

// Emit only recognized diagnostic categories. Raw runner text can contain
// credentials, control sequences, signed URLs or instructions.
func projectDiagnostic(data []byte, step string) string {
	active := false
	for row := range strings.SplitSeq(string(data), "\n") {
		_, line, _ := strings.Cut(strings.TrimSuffix(row, "\r"), " ")
		if strings.HasPrefix(line, "##[group]Run ") {
			if active {
				break
			}
			active = line == "##[group]"+step
		}
		if !active {
			continue
		}
		switch {
		case strings.HasPrefix(line, "--- FAIL: "):
			return "Go test failure"
		case strings.HasPrefix(line, "not ok "):
			return "TAP test failure"
		case strings.Contains(line, "[build failed]"):
			return "Go build failure"
		case strings.HasPrefix(line, "##[error]Process completed with exit code "):
			return "project command exited unsuccessfully"
		}
	}
	return ""
}
