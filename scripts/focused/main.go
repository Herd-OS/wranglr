// Command focused is the Wranglr-specific selector for check-cli-offline.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

func main() {
	code, err := run()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	os.Exit(code)
}

func output(name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	cmd.Stderr = os.Stderr
	return cmd.Output()
}

func changed(base, head string) ([]string, bool, error) {
	paths, err := output("git", "diff", "--name-only", "-z", "--no-renames", "--no-ext-diff", "--no-textconv", base, head, "--")
	if err != nil {
		return nil, false, err
	}
	data, err := output("go", "list", "-json", ".")
	if err != nil {
		return nil, false, err
	}
	var pkg struct{ TestGoFiles, XTestGoFiles []string }
	if err = json.Unmarshal(data, &pkg); err != nil {
		return nil, false, err
	}
	eligible := slices.Concat(pkg.TestGoFiles, pkg.XTestGoFiles)
	var selected []string
	for _, path := range strings.Split(string(paths), "\x00") {
		if strings.Contains(path, "/") || !strings.HasSuffix(path, ".go") {
			continue
		}
		if !strings.HasSuffix(path, "_test.go") {
			path = strings.TrimSuffix(path, ".go") + "_test.go"
		}
		if slices.Contains(eligible, path) {
			selected = append(selected, path)
		}
	}
	slices.Sort(selected)
	return slices.Compact(selected), slices.Contains(eligible, "main_test.go"), nil
}

func names(paths []string, listed []string) ([]string, error) {
	var tests []string
	for _, path := range paths {
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil {
				continue
			}
			name := fn.Name.Name
			suffix, ok := strings.CutPrefix(name, "Test")
			r, _ := utf8.DecodeRuneInString(suffix)
			if !ok || unicode.IsLower(r) {
				continue
			}
			count := 0
			for _, registered := range listed {
				if name == registered {
					count++
				}
			}
			if name == "TestMain" && count == 0 {
				continue
			}
			if count != 1 || slices.Contains(tests, name) {
				return nil, fmt.Errorf("ambiguous or missing test %q", name)
			}
			tests = append(tests, name)
		}
	}
	slices.Sort(tests)
	return tests, nil
}

type event struct{ Action, Test, Output string }
type report struct {
	Candidate, Comparison, Mode string
	Paths, Names                []string
	Events                      []event
	Exit                        int
}

func (r report) result() (int, error) {
	states := map[string]string{}
	failed := false
	for _, e := range r.Events {
		if e.Test == "" || strings.Contains(e.Test, "/") || e.Action == "output" || e.Action == "pause" || e.Action == "cont" {
			continue
		}
		if !slices.Contains(r.Names, e.Test) {
			return 2, errors.New("unexpected top-level test")
		}
		switch e.Action {
		case "run":
			if states[e.Test] != "" {
				return 2, errors.New("duplicate run")
			}
		case "pass", "fail":
			if states[e.Test] != "run" {
				return 2, errors.New("missing run")
			}
			failed = failed || e.Action == "fail"
		default:
			return 2, errors.New("skipped or incomplete test")
		}
		states[e.Test] = e.Action
	}
	for _, name := range r.Names {
		if states[name] != "pass" && states[name] != "fail" {
			return 2, errors.New("missing completion for " + name)
		}
	}
	if len(r.Names) > 0 {
		if failed && r.Exit == 1 {
			return 1, nil
		}
		if !failed && r.Exit == 0 {
			return 0, nil
		}
	}
	return 2, errors.New("inconsistent test termination")
}

func run() (int, error) {
	head, err := output("git", "rev-parse", "--verify", "HEAD")
	if err != nil {
		return 2, err
	}
	r := report{Candidate: strings.TrimSpace(string(head)), Comparison: os.Getenv("WRANGLR_CHECK_BASE_OID"), Mode: "changed files"}
	if !regexp.MustCompile("^[0-9a-f]{40}([0-9a-f]{24})?$").MatchString(r.Comparison) || len(r.Comparison) != len(r.Candidate) {
		return 2, errors.New("missing full comparison OID")
	}
	if _, err = output("git", "merge-base", "--is-ancestor", r.Comparison, r.Candidate); err != nil {
		return 2, err
	}
	var smoke bool
	r.Paths, smoke, err = changed(r.Comparison, r.Candidate)
	if err != nil {
		return 2, err
	}
	scratch, err := os.MkdirTemp("", "focused-")
	if err != nil {
		return 2, err
	}
	defer os.RemoveAll(scratch)
	bin := filepath.Join(scratch, "root.test")
	if _, err = output("go", "test", "-c", "-o", bin, "."); err != nil {
		return 2, err
	}
	listing, err := output(bin, "-test.list=^Test", "-test.timeout=20m")
	if err != nil {
		return 2, err
	}
	listed := strings.Split(string(listing), "\n")
	r.Names, err = names(r.Paths, listed)
	if err != nil {
		return 2, err
	}
	if len(r.Names) == 0 {
		if !smoke {
			return 2, errors.New("smoke tests unavailable for this build")
		}
		r.Paths = []string{"main_test.go"}
		r.Mode = "fallback"
		r.Names, err = names(r.Paths, listed)
		if err != nil {
			return 2, err
		}
	}
	if len(r.Names) == 0 {
		return 2, errors.New("empty smoke selection")
	}
	var patterns []string
	for _, name := range r.Names {
		patterns = append(patterns, regexp.QuoteMeta(name))
	}
	cmd := exec.Command(bin, "-test.v=test2json", "-test.timeout=20m", "-test.run=^("+strings.Join(patterns, "|")+")$")
	var stream bytes.Buffer
	cmd.Stdout = &stream
	cmd.Stderr = &stream
	err = cmd.Run()
	if cmd.ProcessState == nil {
		return 2, err
	}
	r.Exit = cmd.ProcessState.ExitCode()
	convert := exec.Command("go", "tool", "test2json")
	convert.Stdin = &stream
	data, err := convert.Output()
	if err != nil {
		return 2, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	for dec.More() {
		var e event
		if err := dec.Decode(&e); err != nil {
			return 2, err
		}
		r.Events = append(r.Events, e)
	}
	if err := json.NewEncoder(os.Stdout).Encode(r); err != nil {
		return 2, err
	}
	return r.result()
}
