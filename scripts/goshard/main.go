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
	"sync"
	"time"
)

const root = "github.com/herd-os/wranglr"
const smoke = "TestPluginInstallSmoke"

type event struct {
	Package, Test, Action, Output string
	Elapsed                       float64
	FailedBuild, OutputType       json.RawMessage
}

// Only a complete failing invocation with the ordinary testing footer and
// go test exit 1 can produce a local repair result. A runtime panic leaves
// the test sequence or the ordinary failure trailer unfinished.
var errFailure = errors.New("verified test failure")

type validation struct {
	pkg                                       string
	enabled, local, raw, empty                bool
	pending                                   map[string]string
	children, failedChild, paused, slashLabel map[string]bool
	started, done, failed, footer, summary    bool
	terminal, active, pendingRunFrame         string
	parallel, pausedTop                       int
	phase                                     int
	parent                                    map[string]string
	openChildren                              map[string]int
	resumed                                   bool
}

func newValidation(p string, names []string, enabled, local, raw bool) *validation {
	v := &validation{pkg: p, enabled: enabled, local: local, raw: raw,
		empty: len(names) == 1 && names[0] == "", pending: map[string]string{},
		children: map[string]bool{}, failedChild: map[string]bool{}, paused: map[string]bool{}, slashLabel: map[string]bool{}}
	if local {
		v.parent = map[string]string{}
		v.openChildren = map[string]int{}
	}
	for _, name := range names {
		if name != "" {
			v.pending[name] = "run"
		}
	}
	return v
}

func (v *validation) accept(e event) error {
	p, pending := v.pkg, v.pending
	runFrame := v.pendingRunFrame
	v.pendingRunFrame = ""
	if e.Output != "" {
		if !v.raw {
			fmt.Fprint(os.Stderr, e.Output)
		}
		if e.Action != "output" {
			return fmt.Errorf("invalid test output: %s", e.Output)
		}
	}
	if v.local && len(e.FailedBuild) > 0 {
		return fmt.Errorf("FailedBuild: %s", e.FailedBuild)
	}
	if e.Package != p || v.done {
		return fmt.Errorf("unexpected event %+v", e)
	}
	if !v.started {
		if e.Action != "start" || e.Test != "" {
			return fmt.Errorf("expected package start for %s", p)
		}
		v.started = true
		return nil
	}
	if v.footer {
		// Diagnostics appended by go test when it kills the test binary
		// also invalidate this trailer.
		if !v.summary && e.Test == "" && e.Action == "output" {
			duration, ok := strings.CutPrefix(e.Output, "FAIL\t"+p+"\t")
			elapsed, err := time.ParseDuration(strings.TrimSuffix(duration, "\n"))
			if ok && err == nil && elapsed >= 0 && strings.HasSuffix(duration, "\n") {
				v.summary = true
				return nil
			}
		}
		if !v.summary || e.Test != "" || e.Action != "fail" {
			return fmt.Errorf("invalid failure trailer %+v", e)
		}
		v.done = true
		v.terminal = e.Action
		return nil
	}
	if e.Test == "" {
		switch e.Action {
		case "output":
			if e.Output == "PASS\n" && len(pending) != 0 {
				return fmt.Errorf("premature pass footer for %s", p)
			}
			if e.Output == "FAIL\n" {
				if !v.failed || len(pending) != 0 {
					return fmt.Errorf("premature failure footer for %s", p)
				}
				v.footer = true
			} else if v.failed {
				return fmt.Errorf("unexpected failure output %+v", e)
			}
		case "pass":
			if v.local && len(pending) > 0 {
				return fmt.Errorf("incomplete %s, pending %v", p, pending)
			}
			if v.failed {
				return fmt.Errorf("passing package with failed tests: %s", p)
			}
			v.terminal = e.Action
			v.done = true
		case "skip":
			v.terminal = e.Action
			if !v.empty {
				return fmt.Errorf("package %s skipped", p)
			}
			v.done = true
		default:
			return fmt.Errorf("unexpected package event %+v", e)
		}
		return nil
	}
	top, _, sub := strings.Cut(e.Test, "/")
	if sub {
		if pending[top] != "finish" {
			return fmt.Errorf("subtest outside active test: %s", e.Test)
		}
		if e.Action == "run" && !v.children[e.Test] {
			if v.local {
				v.startChild(e.Test, top)
			}
			pending[e.Test] = "run"
			v.children[e.Test] = true
		}
		if v.local {
			needsFrame := v.slashLabel[e.Test] && e.Action != "run"
			if needsFrame || runFrame == e.Test {
				isRunFrame := e.Action == "output" && e.Output == "=== RUN   "+e.Test+"\n"
				if needsFrame && !isRunFrame {
					return fmt.Errorf("missing parent or run frame for %s", e.Test)
				}
				if isRunFrame {
					var outputType string
					if err := json.Unmarshal(e.OutputType, &outputType); err != nil || outputType != "frame" {
						return fmt.Errorf("invalid run frame type for %s", e.Test)
					}
					if runFrame == e.Test {
						// A framed run with multiple possible parents can be a
						// literal label under the top-level test.
						v.openChildren[v.parent[e.Test]]--
						v.parent[e.Test] = top
						v.openChildren[top]++
					}
					delete(v.slashLabel, e.Test)
				}
			}
			if parent := v.parent[e.Test]; pending[parent] != "finish" {
				return fmt.Errorf("inactive parent of %s", e.Test)
			}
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
	if v.local {
		if e.Action == "pause" {
			if v.paused[e.Test] {
				return fmt.Errorf("repeated pause: %s", e.Test)
			}
			v.paused[e.Test] = true
		}
		if !sub {
			switch e.Action {
			case "run":
				phase := testPhase(top)
				if v.active != "" || v.parallel > 0 || phase < v.phase ||
					(phase > v.phase && v.pausedTop > 0) || (phase == ordinaryPhase && v.resumed) {
					return fmt.Errorf("out of order run: %s", top)
				}
				v.phase = phase
				v.active = top
			case "pause":
				if v.phase != ordinaryPhase {
					return fmt.Errorf("pause outside ordinary test phase: %s", top)
				}
				v.pausedTop++
				v.active = ""
			case "cont":
				if v.active != "" {
					return fmt.Errorf("premature continue: %s", top)
				}
				v.pausedTop--
				v.parallel++
				v.resumed = true
			case "pass", "skip", "fail":
				if v.paused[top] {
					v.parallel--
				} else {
					v.active = ""
				}
			}
		}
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
		if v.local && v.openChildren[e.Test] != 0 {
			return fmt.Errorf("unfinished children of %s", e.Test)
		}
		if v.failedChild[e.Test] && e.Action != "fail" {
			return fmt.Errorf("failed child of %s", e.Test)
		}
		if e.Action == "fail" {
			if sub && v.local {
				v.failedChild[v.parent[e.Test]] = true
			} else if sub {
				// Preserve hosted handling of slash-separated names.
				for parent := e.Test; strings.Contains(parent, "/"); {
					parent = parent[:strings.LastIndexByte(parent, '/')]
					if pending[parent] != "" {
						v.failedChild[parent] = true
					}
				}
			} else {
				v.failed = true
			}
		}
		delete(pending, e.Test)
		if sub {
			if v.local {
				v.openChildren[v.parent[e.Test]]--
			}
			return nil
		}
		if p == root && top == smoke && (e.Action == "fail" || (e.Action == "pass") != v.enabled) {
			return fmt.Errorf("unexpected smoke %s (enabled=%t)", e.Action, v.enabled)
		}
		if !v.raw {
			fmt.Printf("%s:%s %s %.3fs\n", p, top, e.Action, e.Elapsed)
		}
	default:
		return fmt.Errorf("unexpected test action %q", e.Action)
	}
	return nil
}

const (
	ordinaryPhase = iota
	fuzzSeedPhase
	examplePhase
)

func testPhase(name string) int {
	switch {
	case strings.HasPrefix(name, "Fuzz"):
		return fuzzSeedPhase
	case strings.HasPrefix(name, "Example"):
		return examplePhase
	default:
		return ordinaryPhase
	}
}

// Find the active prefix at the run event. Only its following Go run
// frame can establish the alternative literal-label interpretation.
func (v *validation) startChild(name, top string) {
	lastSlash := strings.LastIndexByte(name, '/')
	parent := name[:lastSlash]
	for parent != top && v.pending[parent] != "finish" {
		parent = parent[:strings.LastIndexByte(parent, '/')]
	}
	if len(parent) != lastSlash {
		v.slashLabel[name] = true
	}
	if parent != top {
		v.pendingRunFrame = name
	}
	v.parent[name] = parent
	v.openChildren[parent]++
}

func (v *validation) finish() error {
	if !v.done || len(v.pending) > 0 {
		return fmt.Errorf("incomplete %s, pending %v", v.pkg, v.pending)
	}
	if !v.raw {
		fmt.Printf("%s package %s\n", v.pkg, v.terminal)
	}
	if v.failed {
		return errFailure
	}
	return nil
}

func check(dec *json.Decoder, p string, names []string, enabled bool) error {
	v := newValidation(p, names, enabled, *localResult != "", false)
	for {
		var e event
		if err := dec.Decode(&e); err == io.EOF {
			return v.finish()
		} else if err != nil {
			return err
		}
		if err := v.accept(e); err != nil {
			return err
		}
	}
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
	stdout, writer, err := os.Pipe()
	if err != nil {
		return err
	}
	defer stdout.Close()
	cmd.Stdout = writer
	fmt.Fprintf(os.Stderr, "running %s\n", p)
	err = cmd.Start()
	writer.Close()
	if err != nil {
		return err
	}

	// A fixture descendant may hold stdout long after the runner exits.
	// Observe its status independently of EOF and bound the pipe drain.
	waited := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		if *localResult != "" {
			if err != nil {
				complete("invalid")
			}
			_ = stdout.SetReadDeadline(time.Now().Add(time.Second))
		}
		waited <- err
	}()
	dec := json.NewDecoder(stdout)
	checkErr := check(dec, p, names, enabled)
	if checkErr != nil && checkErr != errFailure {
		// Persist evidence errors before draining a potentially still-running command.
		complete("invalid")
		// Report before waiting for Go, including any output read ahead by Decode.
		fmt.Fprintf(os.Stderr, "%s: %v\n", p, checkErr)
		if *localResult != "" {
			// Bound diagnostic draining even if the runner or its
			// descendants keep writing. The coordinator reaps orphans.
			timer := time.AfterFunc(100*time.Millisecond, func() {
				_ = cmd.Process.Kill()
				_ = stdout.Close()
			})
			defer timer.Stop()
		}
		io.Copy(os.Stderr, io.MultiReader(dec.Buffered(), stdout))
	}
	waitErr := <-waited
	if *inventory {
		fmt.Printf("benchmark package=%s exit=%d\n", p, cmd.ProcessState.ExitCode())
	}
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

var inventory = flag.Bool("inventory", false, "record native benchmark assignments and completion")
var localResult = flag.String("local-result", "", "private offline completion file")

// The first observation must create new private evidence. Never open a
// pre-existing result (which could be a FIFO), even for a provisional
// invalid status later replaced by a verified failure.
var resultFile = sync.OnceValues(func() (*os.File, error) {
	return os.OpenFile(*localResult, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
})

func complete(result string) {
	if *localResult == "" {
		return
	}
	f, err := resultFile()
	if err == nil {
		var n int
		n, err = f.WriteAt([]byte(result+"\n"), 0)
		if err == nil {
			err = f.Truncate(int64(n))
		}
	}
	if err != nil {
		log.Print(err)
		os.Exit(2)
	}
}

func main() {
	index := flag.Int("index", -1, "zero-based shard index")
	costsPath := flag.String("costs", "scripts/goshard/costs.json", "package:name milliseconds")
	planOutput := flag.String("plan-output", "", "GitHub Actions step output file")
	enabled := flag.Bool("smoke", false, "run only the enabled plugin smoke")
	suite := flag.String("local-suite", "", "offline serial or smoke validation")
	flag.Parse()
	if *suite != "" {
		if err := localSuite(*suite); err != nil {
			log.Print(err)
			if err == errFailure {
				os.Exit(1)
			}
			os.Exit(2)
		}
		return
	}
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
	if *inventory {
		if err := reportInventory(os.Stdout, all, plan); err != nil {
			log.Fatal(err)
		}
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
			} else {
				complete("invalid")
			}
			log.Fatal(err)
		}
		if *inventory {
			fmt.Printf("benchmark complete shard=%d package=%s assignments=%d\n", *index, p, len(assigned[p]))
		}
	}
	complete("pass")
}
