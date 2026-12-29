// Command goshard runs one deterministic slice of the ordinary Go suite.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
)

type item struct {
	Package, Name string
}

func (i item) key() string { return i.Package + ":" + i.Name }

type pkg struct {
	ImportPath                string
	TestGoFiles, XTestGoFiles []string
}

func (p pkg) hasTests() bool { return len(p.TestGoFiles)+len(p.XTestGoFiles) > 0 }

func output(args ...string) ([]byte, error) {
	cmd := exec.Command("go", args...)
	cmd.Stderr = os.Stderr
	data, err := cmd.Output()
	if err != nil {
		os.Stderr.Write(data)
		return nil, fmt.Errorf("go %s: %w", strings.Join(args, " "), err)
	}
	return data, nil
}

var validName = regexp.MustCompile(`^(Test|Example|Fuzz|Benchmark)[\pL\p{Nd}_]*$`)

// Require the package-specific go test trailer even if no names were printed.
// Benchmarks are listed by -list but aren't run by the ordinary suite.
func parseList(p pkg, data string) ([]item, error) {
	lines := strings.Split(data, "\n")
	if len(lines) < 2 || lines[len(lines)-1] != "" {
		return nil, fmt.Errorf("truncated list for %s", p.ImportPath)
	}
	last := strings.Fields(lines[len(lines)-2])
	if !p.hasTests() {
		if len(lines) != 2 || strings.Join(last, " ") != "? "+p.ImportPath+" [no test files]" {
			return nil, fmt.Errorf("unexpected empty package output %q", data)
		}
		return []item{{p.ImportPath, ""}}, nil
	}
	if len(last) != 3 || last[0] != "ok" || last[1] != p.ImportPath {
		return nil, fmt.Errorf("invalid list trailer for %s: %q", p.ImportPath, last)
	}
	if _, err := time.ParseDuration(last[2]); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var names []item
	for _, name := range lines[:len(lines)-2] {
		if !validName.MatchString(name) || seen[name] {
			return nil, fmt.Errorf("invalid or duplicate name %q for %s", name, p.ImportPath)
		}
		seen[name] = true
		if !strings.HasPrefix(name, "Benchmark") {
			names = append(names, item{p.ImportPath, name})
		}
	}
	// A sentinel assigns the build and any TestMain to exactly one shard.
	if len(names) == 0 {
		names = append(names, item{p.ImportPath, ""})
	}
	return names, nil
}

func discover() ([]item, error) {
	data, err := output("list", "-json=ImportPath,TestGoFiles,XTestGoFiles", "./...")
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	var all []item
	seen := map[string]bool{}
	for {
		var p pkg
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			return nil, err
		}
		if p.ImportPath == "" || seen[p.ImportPath] {
			return nil, fmt.Errorf("invalid package %q", p.ImportPath)
		}
		seen[p.ImportPath] = true
		list, err := output("test", "-count=1", "-timeout", "20m", "-list", ".", p.ImportPath)
		if err != nil {
			return nil, err
		}
		names, err := parseList(p, string(list))
		if err != nil {
			return nil, err
		}
		all = append(all, names...)
	}
	if !slices.Contains(all, item{root, smoke}) {
		return nil, fmt.Errorf("incomplete inventory, missing %s", smoke)
	}
	return all, nil
}

func partition(all []item, costs map[string]int64, n int) [][]item {
	cost := func(i item) int64 {
		if ms := costs[i.key()]; ms > 0 {
			return ms
		}
		return 10 // one tick of Go's usual test timing precision
	}
	ordered := slices.Clone(all)
	slices.SortFunc(ordered, func(a, b item) int {
		if cost(a) > cost(b) {
			return -1
		}
		if cost(a) < cost(b) {
			return 1
		}
		if a.Package != b.Package {
			return strings.Compare(a.Package, b.Package)
		}
		return strings.Compare(a.Name, b.Name)
	})
	loads := make([]int64, n)
	plan := make([][]item, n)
	for _, i := range ordered {
		k := slices.Index(loads, slices.Min(loads))
		plan[k] = append(plan[k], i)
		loads[k] += cost(i)
	}
	return plan
}

func verify(all []item, plan [][]item) error {
	left := map[item]bool{}
	for _, i := range all {
		if left[i] {
			return fmt.Errorf("duplicate discovery: %v", i)
		}
		left[i] = true
	}
	for _, shard := range plan {
		for _, i := range shard {
			if !left[i] {
				return fmt.Errorf("duplicate or unknown assignment: %v", i)
			}
			delete(left, i)
		}
	}
	if len(left) > 0 || len(all) == 0 {
		return fmt.Errorf("empty or incomplete plan: missing %v", left)
	}
	return nil
}

func pattern(names []string) string {
	var quoted []string
	for _, name := range names {
		if name != "" {
			quoted = append(quoted, regexp.QuoteMeta(name))
		}
	}
	if len(quoted) == 0 {
		return "^$"
	}
	return "^(" + strings.Join(quoted, "|") + ")$"
}
