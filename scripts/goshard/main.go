package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
)

const root = "github.com/herd-os/wranglr"
const smoke = "TestPluginInstallSmoke"

type event struct {
	Package, Test, Action, Output string
	Elapsed                       float64
}

func check(r io.Reader, p string, names []string, enabled bool) error {
	pending := map[string]string{}
	for _, name := range names {
		if name != "" {
			pending[name] = "run"
		}
	}
	started, done := false, false
	dec := json.NewDecoder(r)
	for {
		var e event
		err := dec.Decode(&e)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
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
		if e.Test == "" {
			switch e.Action {
			case "output":
			case "pass":
				done = true
			case "skip":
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
		state, ok := pending[top]
		if !ok || e.Action == "fail" {
			return fmt.Errorf("unexpected test event %+v", e)
		}
		if sub {
			if state != "finish" {
				return fmt.Errorf("subtest outside active test: %s", e.Test)
			}
			continue
		}
		switch e.Action {
		case "run":
			if state != "run" {
				return fmt.Errorf("duplicate run of %s", top)
			}
			pending[top] = "finish"
		case "output", "pause", "cont":
		case "pass", "skip":
			if state != "finish" {
				return fmt.Errorf("missing run of %s", top)
			}
			if p == root && top == smoke && (e.Action == "pass") != enabled {
				return fmt.Errorf("unexpected smoke %s (enabled=%t)", e.Action, enabled)
			}
			delete(pending, top)
			fmt.Printf("%s:%s %s %.3fs\n", p, top, e.Action, e.Elapsed)
		default:
			return fmt.Errorf("unexpected test action %q", e.Action)
		}
	}
	if !done || len(pending) > 0 {
		return fmt.Errorf("incomplete %s, pending %v", p, pending)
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
	data, err := cmd.Output()
	if err == nil {
		err = check(bytes.NewReader(data), p, names, enabled)
	}
	if err != nil {
		os.Stderr.Write(data)
		return fmt.Errorf("%s: %w", p, err)
	}
	return nil
}

func main() {
	n := flag.Int("shards", 2, "number of shards (2 or 4)")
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
	if (*n != 2 && *n != 4) || *index < 0 || *index >= *n {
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
	plan := partition(all, costs, *n)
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
			log.Fatal(err)
		}
	}
}
