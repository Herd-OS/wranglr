package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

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
