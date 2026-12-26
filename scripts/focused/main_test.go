package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestFocusedAdapter(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(t.TempDir(), "selector")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build selector: %s %v", out, err)
	}
	git := func(args ...string) string {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=a@example.invalid", "GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=a@example.invalid")
		data, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v %s", err, data)
		}
		return strings.TrimSpace(string(data))
	}
	write := func(path, text string) {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	commit := func() string { git("add", "."); git("commit", "-qm", "fixture"); return git("rev-parse", "HEAD") }
	git("init", "-q")
	write("go.mod", "module example.invalid/fixture\n\ngo 1.23\n")
	write("app.go", "package app\nconst Value = false\n")
	const prefix = "package app\nimport \"testing\"\n"
	write("main_test.go", prefix+"func TestSmoke(t *testing.T){}\n")
	write("app_test.go", prefix+"func TestSibling(t *testing.T){}\n")
	base := commit()
	run := func(code int, mode string, tests ...string) {
		cmd := exec.CommandContext(t.Context(), bin)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "WRANGLR_CHECK_BASE_OID="+base, "GOWORK=off", "GOPROXY=off", "GOTOOLCHAIN=local")
		data, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if code == 0 && err != nil || code != 0 && (!errors.As(err, &exit) || exit.ExitCode() != code) {
			t.Fatalf("want %d, got %v %s", code, err, data)
		}
		if mode == "" {
			return
		}
		var r report
		if err := json.Unmarshal(data, &r); err != nil || r.Mode != mode || r.Comparison != base || r.Candidate != git("rev-parse", "HEAD") || !slices.Equal(r.Names, tests) || r.Exit != code {
			t.Fatalf("invalid events %s", data)
		}
	}
	write("guide.md", "docs")
	commit()
	run(0, "fallback", "TestSmoke")
	write("regression_test.go", prefix+"func TestRegression(t *testing.T){if !Value { t.Fatal(\"regression\") }}\n")
	commit()
	run(1, "changed files", "TestRegression")
	write("app.go", "package app\nconst Value=true\n")
	write("regression_test.go", prefix+"func TestCorrected(t *testing.T){if !Value {t.Fatal()}}\n")
	write("external_test.go", strings.Replace(prefix, "package app", "package app_test", 1)+"func TestExternal(t *testing.T){}\n")
	write("unused_test.go", "//go:build never\n\npackage app\n")
	commit()
	run(0, "changed files", "TestCorrected", "TestExternal", "TestSibling")
	write("regression_test.go", prefix+"func TestSkip(t *testing.T){t.Skip()}\n")
	commit()
	run(2, "")
	write("main_test.go", prefix+"func TestSmoke(t *testing.T){t.Skip()}\n")
	base = commit()
	write("guide.md", "next")
	commit()
	run(2, "")
	write("main_test.go", "//go:build never\n\n"+prefix+"func TestSibling(t *testing.T){}\n")
	base = commit()
	write("guide.md", "more")
	commit()
	run(2, "")
	base = strings.Repeat("0", len(base))
	run(2, "")
}

func TestNoEmptyPass(t *testing.T) {
	for _, r := range []report{{}, {Names: []string{"TestMissing"}}, {Names: []string{"TestMissing"}, Events: []event{{Action: "run", Test: "TestMissing"}}}, {Names: []string{"TestMissing"}, Events: []event{{Action: "pass", Test: "TestMissing"}}}} {
		if code, err := r.result(); err == nil || code != 2 {
			t.Fatal("accepted missing events")
		}
	}
}
