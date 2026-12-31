package main

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Only accept identifier keys in block mappings. For double quotes, the
// YAML escapes that can spell these identifiers are hex and Unicode escapes.
// Restrict the input before Unquote so Go-only escapes cannot become keys.
var workflowKey = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_-]*$`)
var doubleQuotedKey = regexp.MustCompile(`^"([a-zA-Z0-9_-]|\\[xuU][0-9a-fA-F]+)+"$`)

func decodeWorkflowKey(raw string) string {
	key := strings.TrimRight(raw, " \t")
	switch {
	case len(key) >= 2 && key[0] == '\'' && key[len(key)-1] == '\'':
		key = key[1 : len(key)-1]
	case doubleQuotedKey.MatchString(key):
		var err error
		key, err = strconv.Unquote(key)
		if err != nil {
			return ""
		}
	}
	if !workflowKey.MatchString(key) {
		return ""
	}
	return key
}

type workflowMapping map[string]string

func (m workflowMapping) has(key string) bool {
	_, ok := m[key]
	return ok
}

func (m workflowMapping) masksFailure() bool {
	return m.has("continue-on-error") && m["continue-on-error"] != "false"
}

// checks.yml uses two-space block mappings and one sequence of steps per
// job. Keep each value through the next sibling, including blank script lines.
// Unsupported layouts and duplicate keys fail the check.
func workflowFields(block string) workflowMapping {
	m := workflowMapping{}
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
		raw, v, ok := strings.Cut(line, ":")
		k := decodeWorkflowKey(raw)
		if !ok || k == "" || m.has(k) || (v != "" && v[0] != ' ' && v[0] != '\t') {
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

func jobSteps(block string) ([]workflowMapping, error) {
	steps, ok := strings.CutPrefix(block, "- ")
	if !ok {
		return nil, fmt.Errorf("missing steps")
	}
	var result []workflowMapping
	for _, step := range strings.Split(steps, "\n- ") {
		// Align the first field (after "- ") with the other step fields.
		m := workflowFields(strings.ReplaceAll(step, "\n  ", "\n"))
		if m == nil || m.masksFailure() || m.has("shell") {
			return nil, fmt.Errorf("invalid or failure-masking step %q", step)
		}
		result = append(result, m)
	}
	return result, nil
}

func linuxGateScript(data string) (string, error) {
	workflow := workflowFields(data)
	if workflow.has("defaults") {
		return "", fmt.Errorf("unexpected workflow defaults")
	}
	jobs := workflowFields(workflow["jobs"])
	for id, block := range jobs {
		name := strings.Trim(workflowFields(block)["name"], "'\"")
		if id != "linux" && name == "go (ubuntu-latest)" || id != "go" && name == "go (macos-latest)" {
			return "", fmt.Errorf("%s: duplicate check name %q", id, name)
		}
	}
	commands := map[string][]string{
		"go":      {installCommand, cliCommand},
		"linux-0": {installCommand, cliCommand + " --linux-shard-0"},
		"linux-1": {`go run ./scripts/goshard -index 1 -plan-output "$GITHUB_OUTPUT"`},
	}
	for name, want := range commands {
		job := workflowFields(jobs[name])
		if job.has("if") || job.has("needs") || job.has("strategy") || job.masksFailure() || job.has("defaults") || job["timeout-minutes"] != "25" {
			return "", fmt.Errorf("%s: expected independent job with 25 minute cap", name)
		}
		steps, err := jobSteps(job["steps"])
		if err != nil {
			return "", fmt.Errorf("%s: %w", name, err)
		}
		var runs []string
		for _, step := range steps {
			if step.has("if") {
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
			if job["name"] != "go (macos-latest)" || job["runs-on"] != "macos-latest" {
				return "", fmt.Errorf("expected serial macOS check")
			}
			continue
		}
		last := steps[len(steps)-1]
		if job["runs-on"] != "ubuntu-latest" || job.has("name") || workflowFields(job["outputs"])["plan"] != "${{ steps.shard.outputs.plan }}" ||
			last["id"] != "shard" || last["run"] != want[len(want)-1] {
			return "", fmt.Errorf("%s: incorrect producer or plan output", name)
		}
	}

	gate := workflowFields(jobs["linux"])
	if gate["name"] != "go (ubuntu-latest)" || gate["needs"] != "[linux-0, linux-1]" || gate["if"] != always || gate["runs-on"] != "ubuntu-latest" ||
		gate.masksFailure() || gate.has("defaults") || gate["timeout-minutes"] != "25" || gate.has("strategy") {
		return "", fmt.Errorf("invalid aggregate job")
	}
	steps, err := jobSteps(gate["steps"])
	if err != nil || len(steps) != 1 || steps[0]["if"] != always {
		return "", fmt.Errorf("expected one unconditional verification step, got %v (%v)", steps, err)
	}
	wantEnv := map[string]string{
		"FIRST":  "${{ needs.linux-0.result }}",
		"SECOND": "${{ needs.linux-1.result }}",
		"PLAN_A": "${{ needs.linux-0.outputs.plan }}",
		"PLAN_B": "${{ needs.linux-1.outputs.plan }}",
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

func checkLinuxGate(dir, data string) error {
	script, err := linuxGateScript(data)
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

func TestLinuxGate(t *testing.T) {
	raw, err := os.ReadFile("../../.github/workflows/checks.yml")
	if err != nil {
		t.Fatal(err)
	}
	data := string(raw)
	dir := t.TempDir()
	if err := checkLinuxGate(dir, data); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, from, to string }{
		{"wrong Linux name", "go (ubuntu-latest)", "go (linux)"},
		{"wrong macOS name", "go (macos-latest)", "go (macos)"},
		{"duplicate Linux check", "  linux-1:", "  extra:\n    name: 'go (ubuntu-latest)'\n  linux-1:"},
		{"serial matrix", "  go:", "  go:\n    strategy:\n      matrix:\n        os: [ubuntu-latest, macos-latest]"},
		{"missing dependency", "[linux-0, linux-1]", "[linux-0]"},
		{"job success only", "    if: " + always, "    if: ${{ success() }}"},
		{"moved condition", "    if: " + always + "\n    runs-on: ubuntu-latest", "    env:\n      if: " + always + "\n    runs-on: ubuntu-latest"},
		{"step success only", "        if: " + always, "        if: ${{ success() }}"},
		{"moved step condition", "        if: " + always + "\n        env:", "        env:\n          if: " + always},
		{"unsupported tag", "- id: shard", "- id: shard\n        !!str continue-on-error: true"},
		{"escaped mask", "  linux-1:", "  linux-1:\n    " + `"continue\u002don-error": true`},
		{"unsupported merge", "  linux-1:", "  linux-1:\n    <<: {continue-on-error: true}"},
		{"explicit step key", "- id: shard", "- id: shard\n        ? continue-on-error\n        : true"},
		{"empty step guard", "- id: shard", "- id: shard\n        if:"},
		{"masked gate", "  linux:", "  linux:\n    continue-on-error: true"},
		{"masked verification", "        if: " + always, "        continue-on-error: true\n        if: " + always},
		{"masked producer", "  linux-1:", "  linux-1:\n    continue-on-error: true"},
		{"masked shard", "      - id: shard", "      - id: shard\n        continue-on-error: true"},
		{"wrong step output", "steps.shard.outputs.plan", "steps.other.outputs.plan"},
		{"duplicate result", "needs.linux-1.result", "needs.linux-0.result"},
		{"duplicate plan", "needs.linux-1.outputs.plan", "needs.linux-0.outputs.plan"},
		{"duplicate index", "-index 1", "-index 0"},
		{"ignored exit", "--linux-shard-0", "--linux-shard-0 || true"},
		{"trailing producer control", "--linux-shard-0", "--linux-shard-0\n\n        continue-on-error: true"},
		{"trailing gate command", `= "$PLAN_B"`, `= "$PLAN_B"` + "\n\n          exit 0"},
		{"skipped shard", "      - id: shard", "      - id: shard\n        if: false"},
		{"serial dependency", "  go:\n", "  go:\n    needs: linux\n"},
		{"masked serial", "  go:\n", "  go:\n    continue-on-error: true\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := strings.Replace(data, tc.from, tc.to, 1)
			if changed == data {
				t.Fatal("mutation missed workflow")
			}
			if err := checkLinuxGate(dir, changed); err == nil {
				t.Fatal("accepted broken workflow")
			}
		})
	}

	if got := decodeWorkflowKey(`"continue\x2don\u002derror"`); got != "continue-on-error" {
		t.Fatalf("decoded escaped key as %q", got)
	}

	// Exercise the same mappings with each key spelling. Repeated keys in
	// different scopes are independent, even when their values match.
	for _, quote := range []string{"", "'", `"`} {
		key := func(s string) string { return quote + s + quote }
		mask, condition := key("continue-on-error"), key("if")
		t.Run(key("controls"), func(t *testing.T) {
			benign := strings.NewReplacer(
				"  linux:", "  "+key("linux")+":\n    "+mask+": false",
				"      - id: shard", "      - "+key("id")+": shard\n        "+mask+": false",
				"if: "+always, condition+": "+always,
				"    needs: [linux-0, linux-1]", "    "+key("needs")+": [linux-0, linux-1]",
				"    env:\n      GOTOOLCHAIN:", "    env:\n      "+condition+": 'false'\n      GOTOOLCHAIN:",
				"        run: |", "        "+key("run")+": |",
			).Replace(data)
			if err := checkLinuxGate(dir, benign); err != nil {
				t.Error(err)
			}
			for _, tc := range []struct{ name, from, to string }{
				{"producer job", "  linux-1:", "  linux-1:\n    " + mask + ": true"},
				{"producer step", "- id: shard", "- " + mask + ": true\n        id: shard"},
				{"conditional producer", "  linux-0:", "  linux-0:\n    " + condition + ": false"},
				{"conditional shard", "- id: shard", "- id: shard\n        " + condition + ": false"},
				{"aggregate", "  linux:", "  linux:\n    " + mask + ": true"},
				{"verification", "        run: |", "        " + mask + ": true\n        run: |"},
				{"skip aggregate", "\n    if: " + always, "\n    " + condition + ": false"},
				{"skip verification", "\n        if: " + always, "\n        " + condition + ": false"},
				{"duplicate job guard", "\n    if: " + always, "\n    " + condition + ": " + always + "\n    if: " + always},
				{"duplicate step guard", "\n        if: " + always, "\n        if: " + always + "\n        " + condition + ": false"},
				{"duplicate mask", "- id: shard", "- id: shard\n        continue-on-error: false\n        " + mask + ": false"},
				{"verification shell", "        run: |", "        " + key("shell") + ": bash {0}\n        run: |"},
				{"serial dependency", "  go:\n", "  go:\n    " + key("needs") + ": linux\n"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					changed := strings.Replace(data, tc.from, tc.to, 1)
					if changed == data {
						t.Fatal("mutation missed workflow")
					}
					if _, err := linuxGateScript(changed); err == nil {
						t.Fatal("accepted broken workflow")
					}
				})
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
		{[]string{"--linux-shard-0"}, []string{"vet ./...", "run ./scripts/goshard -index 0 -plan-output plan", "run ./scripts/goshard -smoke"}},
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
