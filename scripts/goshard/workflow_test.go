package main

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// checks.yml uses two-space block mappings and one sequence of steps per
// job. Keep each value through the next sibling, including blank script lines.
// Unsupported layouts and duplicate keys fail the check.
func workflowFields(block string) map[string]string {
	m := map[string]string{}
	var key string
	for _, line := range strings.Split(block, "\n") {
		if strings.HasPrefix(line, "  ") && key != "" {
			m[key] += "\n" + line[2:]
			continue
		}
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			if key != "" {
				m[key] += "\n"
			}
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if _, dup := m[k]; !ok || dup || k == "" || strings.TrimSpace(k) != k {
			return nil
		}
		key = k
		m[key] = strings.TrimSpace(v)
	}
	for k, v := range m {
		m[k] = strings.Trim(v, "\n")
	}
	return m
}

const cliCommand = `PATH="$PWD/scripts/plugin-check/node_modules/.bin:$PATH" ./scripts/check-cli`
const installCommand = "npm --prefix scripts/plugin-check ci --ignore-scripts --no-audit --no-fund"
const always = "${{ always() }}"

func jobSteps(block string) ([]map[string]string, error) {
	steps, ok := strings.CutPrefix(block, "- ")
	if !ok {
		return nil, fmt.Errorf("missing steps")
	}
	var result []map[string]string
	for _, step := range strings.Split(steps, "\n- ") {
		// Align the first field (after "- ") with the other step fields.
		m := workflowFields(strings.ReplaceAll(step, "\n  ", "\n"))
		if m == nil || m["continue-on-error"] != "" || m["shell"] != "" {
			return nil, fmt.Errorf("invalid or failure-masking step %q", step)
		}
		result = append(result, m)
	}
	return result, nil
}

func comparisonScript(data string) (string, error) {
	workflow := workflowFields(data)
	if workflow["defaults"] != "" {
		return "", fmt.Errorf("unexpected workflow defaults")
	}
	jobs := workflowFields(workflow["jobs"])
	commands := map[string][]string{
		"go":        {installCommand, cliCommand},
		"compare-0": {installCommand, cliCommand + " --compare-linux-shard"},
		"compare-1": {`go run ./scripts/goshard -index 1 -plan-output "$GITHUB_OUTPUT"`},
	}
	for name, want := range commands {
		job := workflowFields(jobs[name])
		if job["if"] != "" || job["needs"] != "" || job["name"] != "" || job["continue-on-error"] != "" || job["defaults"] != "" || job["timeout-minutes"] != "25" {
			return "", fmt.Errorf("%s: expected independent job with 25 minute cap", name)
		}
		steps, err := jobSteps(job["steps"])
		if err != nil {
			return "", fmt.Errorf("%s: %w", name, err)
		}
		var runs []string
		for _, step := range steps {
			if step["if"] != "" {
				return "", fmt.Errorf("%s: conditional step", name)
			}
			if run := step["run"]; run != "" {
				runs = append(runs, run)
			}
		}
		if !slices.Equal(runs, want) {
			return "", fmt.Errorf("%s: unexpected commands %q", name, runs)
		}
		if name == "go" {
			strategy := workflowFields(job["strategy"])
			matrix := workflowFields(strategy["matrix"])
			if job["runs-on"] != "${{ matrix.os }}" || strategy["fail-fast"] != "false" ||
				len(matrix) != 1 || matrix["os"] != "[ubuntu-latest, macos-latest]" {
				return "", fmt.Errorf("serial matrix changed")
			}
			continue
		}
		last := steps[len(steps)-1]
		if job["runs-on"] != "ubuntu-latest" || job["strategy"] != "" || workflowFields(job["outputs"])["plan"] != "${{ steps.shard.outputs.plan }}" ||
			last["id"] != "shard" || last["run"] != want[len(want)-1] {
			return "", fmt.Errorf("%s: incorrect producer or plan output", name)
		}
	}

	gate := workflowFields(jobs["compare-linux"])
	if gate["needs"] != "[compare-0, compare-1]" || gate["if"] != always || gate["runs-on"] != "ubuntu-latest" ||
		gate["continue-on-error"] != "" || gate["defaults"] != "" || gate["timeout-minutes"] != "25" || gate["strategy"] != "" {
		return "", fmt.Errorf("invalid aggregate job")
	}
	steps, err := jobSteps(gate["steps"])
	if err != nil || len(steps) != 1 || steps[0]["if"] != always {
		return "", fmt.Errorf("expected one unconditional verification step, got %v (%v)", steps, err)
	}
	wantEnv := map[string]string{
		"FIRST":  "${{ needs.compare-0.result }}",
		"SECOND": "${{ needs.compare-1.result }}",
		"PLAN_A": "${{ needs.compare-0.outputs.plan }}",
		"PLAN_B": "${{ needs.compare-1.outputs.plan }}",
	}
	if !maps.Equal(workflowFields(steps[0]["env"]), wantEnv) {
		return "", fmt.Errorf("incorrect gate inputs")
	}
	script, ok := strings.CutPrefix(steps[0]["run"], "|\n")
	if !ok {
		return "", fmt.Errorf("missing verification script")
	}
	return script, nil
}

func checkComparison(dir, data string) error {
	script, err := comparisonScript(data)
	if err != nil {
		return err
	}
	check := func(a, b, x, y string) error {
		cmd := exec.Command("/bin/sh", "-ec", script)
		cmd.Dir = dir
		cmd.Env = []string{"FIRST=" + a, "SECOND=" + b, "PLAN_A=" + x, "PLAN_B=" + y}
		err := cmd.Run()
		want := a == "success" && b == "success" && x != "" && x == y
		if (err == nil) != want || err != nil && cmd.ProcessState == nil {
			return fmt.Errorf("results %q %q plans %q %q: want success=%t, got %v", a, b, x, y, want, err)
		}
		return nil
	}
	results := []string{"success", "", "skipped", "failure", "cancelled", "timed_out"}
	for _, a := range results {
		for _, b := range results {
			if err := check(a, b, "abc", "abc"); err != nil {
				return err
			}
		}
	}
	for _, plans := range [][2]string{{"", ""}, {"", "abc"}, {"abc", ""}, {"abc", "different"}} {
		if err := check("success", "success", plans[0], plans[1]); err != nil {
			return err
		}
	}
	return nil
}

func TestComparisonGate(t *testing.T) {
	raw, err := os.ReadFile("../../.github/workflows/checks.yml")
	if err != nil {
		t.Fatal(err)
	}
	data := string(raw)
	dir := t.TempDir()
	if err := checkComparison(dir, data); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, from, to string }{
		{"missing dependency", "[compare-0, compare-1]", "[compare-0]"},
		{"job success only", "    if: " + always, "    if: ${{ success() }}"},
		{"moved condition", "    if: " + always + "\n    runs-on: ubuntu-latest", "    env:\n      if: " + always + "\n    runs-on: ubuntu-latest"},
		{"step success only", "        if: " + always, "        if: ${{ success() }}"},
		{"moved step condition", "        if: " + always + "\n        env:", "        env:\n          if: " + always},
		{"masked gate", "  compare-linux:", "  compare-linux:\n    continue-on-error: true"},
		{"masked verification", "        if: " + always, "        continue-on-error: true\n        if: " + always},
		{"masked producer", "  compare-1:", "  compare-1:\n    continue-on-error: true"},
		{"masked shard", "      - id: shard", "      - id: shard\n        continue-on-error: true"},
		{"wrong step output", "steps.shard.outputs.plan", "steps.other.outputs.plan"},
		{"duplicate result", "needs.compare-1.result", "needs.compare-0.result"},
		{"duplicate plan", "needs.compare-1.outputs.plan", "needs.compare-0.outputs.plan"},
		{"duplicate index", "-index 1", "-index 0"},
		{"ignored exit", "--compare-linux-shard", "--compare-linux-shard || true"},
		{"trailing producer control", "--compare-linux-shard", "--compare-linux-shard\n\n        continue-on-error: true"},
		{"trailing gate command", `= "$PLAN_B"`, `= "$PLAN_B"` + "\n\n          exit 0"},
		{"skipped shard", "      - id: shard", "      - id: shard\n        if: false"},
		{"serial dependency", "  go:\n", "  go:\n    needs: compare-linux\n"},
		{"masked serial", "  go:\n", "  go:\n    continue-on-error: true\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := strings.Replace(data, tc.from, tc.to, 1)
			if changed == data {
				t.Fatal("mutation missed workflow")
			}
			if err := checkComparison(dir, changed); err == nil {
				t.Fatal("accepted broken workflow")
			}
		})
	}
}

// Stop at each Go command in turn. A later successful command must never
// conceal a failure, even when the shard has already emitted its plan.
func TestCheckCLIFailures(t *testing.T) {
	dir := t.TempDir()
	cli, err := filepath.Abs("../check-cli")
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"gofmt": `exit 0`,
		"go": `echo "$*" >> "$TRACE"
if [ "$*" = "$FAIL" ]; then exit 42; fi
if [ "$1" = build ]; then exit 99; fi`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, lane := range []struct{ args, commands []string }{
		{[]string{"--compare-linux-shard"}, []string{"vet ./...", "run ./scripts/goshard -index 0 -plan-output plan", "run ./scripts/goshard -smoke"}},
		{nil, []string{"vet ./...", "test -timeout 20m ./...", "test -count=1 -run ^TestPluginInstallSmoke$ ."}},
	} {
		for i, fail := range lane.commands {
			trace := filepath.Join(t.TempDir(), "trace")
			cmd := exec.Command(cli, lane.args...)
			cmd.Dir = dir
			cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin", "GITHUB_OUTPUT=plan", "TRACE=" + trace, "FAIL=" + fail}
			out, err := cmd.CombinedOutput()
			got, readErr := os.ReadFile(trace)
			if err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 42 || readErr != nil || string(got) != strings.Join(lane.commands[:i+1], "\n")+"\n" {
				t.Fatalf("failure at %q: %v, %s, trace %q (%v)", fail, err, out, got, readErr)
			}
		}
	}
}
