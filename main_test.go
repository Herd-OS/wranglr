package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	const hint = "\nRun wranglr --help for usage.\n"
	tests := []struct {
		name   string
		args   []string
		stdout string
		stderr string
		status int
	}{
		{name: "short help", args: []string{"-h"}, stdout: usage},
		{name: "long help", args: []string{"--help"}, stdout: usage},
		{name: "plan help", args: []string{"plan", "--help"}, stdout: planUsage},
		{name: "plan missing job", args: []string{"plan", "review"}, stderr: planUsage, status: 2},
		{name: "version", args: []string{"--version"}, stdout: "wranglr 0.0.0-dev\n"},
		{name: "unknown flag", args: []string{"--verbose"}, stderr: `wranglr: unsupported arguments ["--verbose"]` + hint, status: 2},
		{name: "job help", args: []string{"job", "--help"}, stdout: jobUsage},
		{name: "job missing ID", args: []string{"job", "run"}, stderr: jobUsage, status: 2},
		{name: "fork last", args: []string{"fork", "--last"}, stderr: "Usage: wranglr fork SESSION_ID\nSupply the UUID of the source Codex conversation.\n", status: 2},
		{name: "extra after short help", args: []string{"-h", "extra"}, stderr: `wranglr: unsupported arguments ["-h" "extra"]` + hint, status: 2},
		{name: "extra after long help", args: []string{"--help", "extra"}, stderr: `wranglr: unsupported arguments ["--help" "extra"]` + hint, status: 2},
		{name: "extra after version", args: []string{"--version", "extra"}, stderr: `wranglr: unsupported arguments ["--version" "extra"]` + hint, status: 2},
		{name: "empty argument", args: []string{""}, stderr: `wranglr: unsupported arguments [""]` + hint, status: 2},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			status := (cli{out: &stdout, err: &stderr}).run(test.args)
			if stdout.String() != test.stdout || stderr.String() != test.stderr || status != test.status {
				t.Fatalf("run(%q) = (%q, %q, %d), want (%q, %q, %d)",
					test.args, stdout.String(), stderr.String(), status, test.stdout, test.stderr, test.status)
			}
		})
	}
}

func TestHelpListsSetupAndLaunchCommands(t *testing.T) {
	_, help := invoke("", "--help")
	for _, command := range []string{"(none)", "setup [--interactive] [--verbose]", "fork SESSION_ID", "doctor [--verbose]", "plan", "job"} {
		if !strings.Contains(help, command) {
			t.Fatalf("help does not describe %q: %s", command, help)
		}
	}
}

func TestPlanRejectsMalformedInput(t *testing.T) {
	for _, input := range []string{`{"source":`, `{} {}`, `{"unknown_field": true}`} {
		var stdout, stderr bytes.Buffer
		status := (cli{in: strings.NewReader(input), out: &stdout, err: &stderr}).run([]string{"plan", "prepare"})
		if status != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "planning") {
			t.Fatalf("plan prepare with %q = status %d, stdout %q, stderr %q", input, status, &stdout, &stderr)
		}
	}
}
