package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// Inventory the serial suite without running any additional test binaries.
// Package streams may interleave. Each has its own expected top-level tests.
func serialInventory() (map[string]*validation, error) {
	data, err := output("list", "-json=Dir,ImportPath,TestGoFiles,XTestGoFiles", "./...")
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	packages := map[string]*validation{}
	foundSmoke := false
	for {
		var p pkg
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			return nil, err
		}
		if p.ImportPath == "" || packages[p.ImportPath] != nil {
			return nil, fmt.Errorf("invalid package %q", p.ImportPath)
		}
		names, err := declaredNames(p)
		if err != nil {
			return nil, err
		}
		ordinary := []string{}
		for _, name := range names {
			if strings.HasPrefix(name, "Benchmark") {
				continue
			}
			if name == smoke && p.ImportPath == root {
				foundSmoke = true
			}
			ordinary = append(ordinary, name)
		}
		if len(ordinary) == 0 {
			ordinary = append(ordinary, "")
		}
		packages[p.ImportPath] = newValidation(p.ImportPath, ordinary, false, true, true)
	}
	if !foundSmoke {
		return nil, fmt.Errorf("missing %s", smoke)
	}
	return packages, nil
}

// Preserve the unmodified JSON stream for the Lead's parity comparison.
func localSuite(lane string) error {
	args := []string{"test", "-count=1", "-json"}
	var packages map[string]*validation
	switch lane {
	case "serial":
		var err error
		packages, err = serialInventory()
		if err != nil {
			return err
		}
		args = append(args, "-timeout", "20m", "./...")
	case "smoke":
		packages = map[string]*validation{root: newValidation(root, []string{smoke}, true, true, true)}
		args = append(args, "-run", "^TestPluginInstallSmoke$", ".")
	default:
		return fmt.Errorf("invalid local suite %q", lane)
	}
	cmd := exec.Command("go", args...)
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	stream := io.TeeReader(stdout, os.Stdout)
	dec := json.NewDecoder(stream)
	var failure, runtimeTimeout bool
	for {
		var e event
		err = dec.Decode(&e)
		if err == io.EOF {
			err = nil
			break
		}
		if err != nil {
			break
		}
		v := packages[e.Package]
		if v == nil {
			err = fmt.Errorf("unexpected package %q", e.Package)
			break
		}
		if err = v.accept(e); err != nil {
			break
		}
	}
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}
	waitErr := cmd.Wait()
	for _, v := range packages {
		if err := v.finish(); err == errFailure {
			failure = true
			runtimeTimeout = runtimeTimeout || v.runtimeTimeout()
		} else if err != nil {
			return err
		}
	}
	if failure && cmd.ProcessState.ExitCode() == 1 {
		if runtimeTimeout {
			return fmt.Errorf("%s: timed out test output", lane)
		}
		return errFailure
	}
	if failure || waitErr != nil {
		return fmt.Errorf("inconsistent %s outcome: %v", lane, waitErr)
	}
	return nil
}
