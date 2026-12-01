package main

import (
	"bytes"
	"testing"
)

func TestRun(t *testing.T) {
	const help = "Usage: wranglr [option]\n\nOptions:\n  -h, --help  Show this help.\n  --version   Show the development version.\n"
	const hint = "\nRun wranglr --help for usage.\n"
	tests := []struct {
		name   string
		args   []string
		stdout string
		stderr string
		status int
	}{
		{name: "no arguments", stdout: help},
		{name: "short help", args: []string{"-h"}, stdout: help},
		{name: "long help", args: []string{"--help"}, stdout: help},
		{name: "version", args: []string{"--version"}, stdout: "wranglr 0.0.0-dev\n"},
		{name: "unknown flag", args: []string{"--verbose"}, stderr: `wranglr: unsupported arguments ["--verbose"]` + hint, status: 2},
		{name: "setup", args: []string{"setup"}, stderr: `wranglr: unsupported arguments ["setup"]` + hint, status: 2},
		{name: "job run", args: []string{"job", "run"}, stderr: `wranglr: unsupported arguments ["job" "run"]` + hint, status: 2},
		{name: "extra after short help", args: []string{"-h", "extra"}, stderr: `wranglr: unsupported arguments ["-h" "extra"]` + hint, status: 2},
		{name: "extra after long help", args: []string{"--help", "extra"}, stderr: `wranglr: unsupported arguments ["--help" "extra"]` + hint, status: 2},
		{name: "extra after version", args: []string{"--version", "extra"}, stderr: `wranglr: unsupported arguments ["--version" "extra"]` + hint, status: 2},
		{name: "empty argument", args: []string{""}, stderr: `wranglr: unsupported arguments [""]` + hint, status: 2},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			status := run(test.args, &stdout, &stderr)
			if stdout.String() != test.stdout || stderr.String() != test.stderr || status != test.status {
				t.Fatalf("run(%q) = (%q, %q, %d), want (%q, %q, %d)",
					test.args, stdout.String(), stderr.String(), status, test.stdout, test.stderr, test.status)
			}
		})
	}
}
