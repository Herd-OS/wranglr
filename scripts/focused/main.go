// Command focused is the Wranglr-specific selector for check-cli-offline.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Match the supervisor's per-stream artifact limit. Spool test output
// and conversion to scratch, keeping only one event in memory at a time.
const streamLimit = 512 << 20
const metadataLimit = 8 << 20

type boundedWriter struct {
	dst    io.Writer
	left   int64
	failed bool
}

func (w *boundedWriter) Write(data []byte) (int, error) {
	if int64(len(data)) > w.left {
		w.failed = true
		return 0, errors.New("focused output exceeds artifact limit")
	}
	n, err := w.dst.Write(data)
	w.left -= int64(n)
	if err != nil || n != len(data) {
		w.failed = true
	}
	return n, err
}

var diagnostics = &boundedWriter{dst: os.Stderr, left: streamLimit}

func main() {
	code, err := run()
	if err != nil {
		fmt.Fprintln(diagnostics, err)
		os.Exit(2)
	}
	os.Exit(code)
}

func output(name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	var data bytes.Buffer
	capture := &boundedWriter{dst: &data, left: metadataLimit}
	cmd.Stdout, cmd.Stderr = capture, diagnostics
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return data.Bytes(), nil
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
	raw, err := os.Create(filepath.Join(scratch, "raw"))
	if err != nil {
		return 2, err
	}
	defer raw.Close()
	capture := &boundedWriter{dst: raw, left: streamLimit}
	cmd.Stdout, cmd.Stderr = capture, capture
	err = cmd.Run()
	var exit *exec.ExitError
	if capture.failed || cmd.ProcessState == nil || err != nil && !errors.As(err, &exit) {
		return 2, errors.Join(err, errors.New("incomplete focused test output"))
	}
	r.Exit = cmd.ProcessState.ExitCode()
	if _, err := raw.Seek(0, 0); err != nil {
		return 2, err
	}
	events, err := os.Create(filepath.Join(scratch, "events"))
	if err != nil {
		return 2, err
	}
	defer events.Close()
	convert := exec.Command("go", "tool", "test2json")
	convert.Stdin, convert.Stdout, convert.Stderr = raw, &boundedWriter{dst: events, left: streamLimit}, diagnostics
	if err := convert.Run(); err != nil {
		return 2, err
	}
	if _, err := events.Seek(0, 0); err != nil {
		return 2, err
	}
	return r.emit(events, &boundedWriter{dst: os.Stdout, left: streamLimit})
}

// Stream the JSON array, retaining only top-level state transitions for
// classification. test2json emits a single JSON object per line.
func (r report) emit(src io.Reader, dst io.Writer) (int, error) {
	header, err := json.Marshal(struct {
		Candidate, Comparison, Mode string
		Paths, Names                []string
		Exit                        int
	}{r.Candidate, r.Comparison, r.Mode, r.Paths, r.Names, r.Exit})
	if err != nil {
		return 2, err
	}
	if _, err := fmt.Fprintf(dst, `%s,"Events":[`, header[:len(header)-1]); err != nil {
		return 2, err
	}
	scanner := bufio.NewScanner(src)
	scanner.Buffer(nil, 1<<20)
	first := true
	enc := json.NewEncoder(dst)
	for scanner.Scan() {
		var e event
		if err := json.Unmarshal(scanner.Bytes(), &e); err != nil {
			return 2, err
		}
		if !first {
			if _, err := io.WriteString(dst, ","); err != nil {
				return 2, err
			}
		}
		first = false
		if err := enc.Encode(e); err != nil {
			return 2, err
		}
		if e.Test != "" && !strings.Contains(e.Test, "/") && e.Action != "output" && e.Action != "pause" && e.Action != "cont" {
			index, ok := slices.BinarySearch(r.Names, e.Test)
			if len(r.Events) >= 2*len(r.Names) || !ok || len(e.Action) > 8 {
				return 2, errors.New("unexpected test transitions")
			}
			e.Test, e.Output = r.Names[index], ""
			r.Events = append(r.Events, e)
		}
	}
	if err := scanner.Err(); err != nil {
		return 2, err
	}
	if _, err := io.WriteString(dst, "]}\n"); err != nil {
		return 2, err
	}
	return r.result()
}
