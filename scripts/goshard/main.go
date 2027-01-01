package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

const root = "github.com/herd-os/wranglr"
const smoke = "TestPluginInstallSmoke"

type event struct {
	Package, Test, Action, Output string
	Elapsed                       float64
}

// Only a complete failing invocation with the ordinary testing footer and
// go test exit 1 can produce a local repair result.
var errFailure = errors.New("verified test failure")

func check(dec *json.Decoder, p string, names []string, enabled bool) error {
	pending := map[string]string{}
	for _, name := range names {
		if name != "" {
			pending[name] = "run"
		}
	}
	children := map[string]bool{}
	started, done := false, false
	failed, footer, summary := false, false, false
	failedChild := map[string]bool{}
	terminal := ""
	for {
		var e event
		err := dec.Decode(&e)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if e.Output != "" {
			fmt.Fprint(os.Stderr, e.Output)
			if e.Action != "output" || strings.Contains(e.Output, "panic: test timed out after") || strings.Contains(e.Output, "test killed with quit") {
				return fmt.Errorf("invalid or timed out test output: %s", e.Output)
			}
		}
		if e.Package != p || done {
			return fmt.Errorf("unexpected event %+v", e)
		}
		if !started {
			if e.Action != "start" || e.Test != "" {
				return fmt.Errorf("expected package start for %s", p)
			}
			started = true
			continue
		}
		if footer {
			if !summary && e.Test == "" && e.Action == "output" {
				duration, ok := strings.CutPrefix(e.Output, "FAIL\t"+p+"\t")
				elapsed, err := time.ParseDuration(strings.TrimSuffix(duration, "\n"))
				if ok && err == nil && elapsed >= 0 && strings.HasSuffix(duration, "\n") {
					summary = true
					continue
				}
			}
			if !summary || e.Test != "" || e.Action != "fail" {
				return fmt.Errorf("invalid failure trailer %+v", e)
			}
			done = true
			terminal = e.Action
			continue
		}
		if e.Test == "" {
			switch e.Action {
			case "output":
				if e.Output == "PASS\n" && len(pending) != 0 {
					return fmt.Errorf("premature pass footer for %s", p)
				}
				if e.Output == "FAIL\n" {
					if !failed || len(pending) != 0 {
						return fmt.Errorf("premature failure footer for %s", p)
					}
					footer = true
				} else if failed {
					return fmt.Errorf("unexpected failure output %+v", e)
				}
			case "pass":
				if failed {
					return fmt.Errorf("passing package with failed tests: %s", p)
				}
				terminal = e.Action
				done = true
			case "skip":
				terminal = e.Action
				if len(names) != 1 || names[0] != "" {
					return fmt.Errorf("package %s skipped", p)
				}
				done = true
			default:
				return fmt.Errorf("unexpected package event %+v", e)
			}
			continue
		}
		top, _, sub := strings.Cut(e.Test, "/")
		if sub {
			if pending[top] != "finish" {
				return fmt.Errorf("subtest outside active test: %s", e.Test)
			}
			if e.Action == "run" && !children[e.Test] {
				pending[e.Test] = "run"
				children[e.Test] = true
			}
		}
		expected := "finish"
		if e.Action == "run" {
			expected = "run"
		}
		if e.Action == "cont" {
			expected = "paused"
		}
		if pending[e.Test] != expected {
			return fmt.Errorf("unexpected test event %+v", e)
		}
		switch e.Action {
		case "run":
			pending[e.Test] = "finish"
		case "output":
		case "pause":
			pending[e.Test] = "paused"
		case "cont":
			pending[e.Test] = "finish"
		case "pass", "skip", "fail":
			if failedChild[e.Test] && e.Action != "fail" {
				return fmt.Errorf("failed child of %s", e.Test)
			}
			if e.Action == "fail" {
				if sub {
					// Subtest names can themselves contain slashes.
					for parent := e.Test; strings.Contains(parent, "/"); {
						parent = parent[:strings.LastIndexByte(parent, '/')]
						if pending[parent] != "" {
							failedChild[parent] = true
						}
					}
				} else {
					failed = true
				}
			}
			delete(pending, e.Test)
			if sub {
				continue
			}
			if p == root && top == smoke && (e.Action == "fail" || (e.Action == "pass") != enabled) {
				return fmt.Errorf("unexpected smoke %s (enabled=%t)", e.Action, enabled)
			}
			fmt.Printf("%s:%s %s %.3fs\n", p, top, e.Action, e.Elapsed)
		default:
			return fmt.Errorf("unexpected test action %q", e.Action)
		}
	}
	if !done || len(pending) > 0 {
		return fmt.Errorf("incomplete %s, pending %v", p, pending)
	}
	fmt.Printf("%s package %s\n", p, terminal)
	if failed {
		return errFailure
	}
	return nil
}

func run(p string, names []string, enabled bool) error {
	args := []string{"test", "-count=1", "-json"}
	if !enabled {
		args = append(args, "-timeout", "20m")
	}
	target := p
	if enabled {
		target = "."
	}
	filter := pattern(names)
	if enabled {
		filter = "^TestPluginInstallSmoke$"
	}
	args = append(args, "-run", filter, target)
	cmd := exec.Command("go", args...)
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "running %s\n", p)
	if err := cmd.Start(); err != nil {
		return err
	}
	dec := json.NewDecoder(stdout)
	checkErr := check(dec, p, names, enabled)
	if checkErr != nil && checkErr != errFailure {
		// Persist evidence errors before draining a potentially still-running
		// command so peer cancellation cannot mask them.
		complete("invalid")
		// Report before waiting for Go, including any output read ahead by Decode.
		fmt.Fprintf(os.Stderr, "%s: %v\n", p, checkErr)
		io.Copy(os.Stderr, io.MultiReader(dec.Buffered(), stdout))
	}
	waitErr := cmd.Wait()
	if checkErr == errFailure {
		if cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 1 {
			return errFailure
		}
		return fmt.Errorf("%s: inconsistent test failure, go test returned %v", p, waitErr)
	}
	if err := errors.Join(checkErr, waitErr); err != nil {
		return fmt.Errorf("%s: %w", p, err)
	}
	return nil
}

var localResult = flag.String("local-result", "", "private offline completion file")

func complete(result string) {
	if *localResult != "" {
		if err := os.WriteFile(*localResult, []byte(result+"\n"), 0600); err != nil {
			log.Fatal(err)
		}
	}
}

func main() {
	index := flag.Int("index", -1, "zero-based shard index")
	costsPath := flag.String("costs", "scripts/goshard/costs.json", "package:name milliseconds")
	planOutput := flag.String("plan-output", "", "GitHub Actions step output file")
	enabled := flag.Bool("smoke", false, "run only the enabled plugin smoke")
	flag.Parse()
	if *enabled {
		if err := os.Setenv("WRANGLR_PLUGIN_SMOKE", "1"); err != nil {
			log.Fatal(err)
		}
		if err := run(root, []string{smoke}, true); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *index < 0 || *index >= shardCount {
		log.Fatal("invalid shard selection")
	}
	if err := os.Unsetenv("WRANGLR_PLUGIN_SMOKE"); err != nil {
		log.Fatal(err)
	}
	data, err := os.ReadFile(*costsPath)
	if err != nil {
		log.Fatal(err)
	}
	var costs map[string]int64
	if err := json.Unmarshal(data, &costs); err != nil {
		log.Fatal(err)
	}
	all, err := discover()
	if err != nil {
		log.Fatal(err)
	}
	plan := partition(all, costs)
	if err := verify(all, plan); err != nil {
		log.Fatal(err)
	}
	encoded, err := json.Marshal(plan)
	if err != nil {
		log.Fatal(err)
	}
	line := fmt.Sprintf("plan=%x\n", sha256.Sum256(encoded))
	fmt.Print(line)
	if *planOutput != "" {
		out, err := os.OpenFile(*planOutput, os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			log.Fatal(err)
		}
		if _, err := out.WriteString(line); err != nil {
			log.Fatal(err)
		}
		if err := out.Close(); err != nil {
			log.Fatal(err)
		}
	}
	assigned := map[string][]string{}
	for _, i := range plan[*index] {
		assigned[i.Package] = append(assigned[i.Package], i.Name)
	}
	if len(assigned) == 0 {
		fmt.Println("empty shard")
	}
	for _, p := range slices.Sorted(maps.Keys(assigned)) {
		if err := run(p, assigned[p], false); err != nil {
			if err == errFailure {
				complete("fail")
			}
			log.Fatal(err)
		}
	}
	complete("pass")
}
