package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestNativeInventory(t *testing.T) {
	all := []item{{"p", "TestDarwin"}, {"p", "FuzzSeeds"}, {"empty", ""}, {"other", "Example"}}
	plan := partition(all, nil)
	if err := verify(all, plan); err != nil {
		t.Fatal(err)
	}
	slices.Reverse(all)
	var report bytes.Buffer
	const want = "benchmark inventory packages=3 entries=3 builds=1 shard0=2 shard1=2\n" +
		"benchmark assignment shard=0 empty:\nbenchmark assignment shard=0 p:FuzzSeeds\n" +
		"benchmark assignment shard=1 other:Example\nbenchmark assignment shard=1 p:TestDarwin\n"
	for _, assignment := range [][][]item{plan, partition(all, nil)} {
		report.Reset()
		if err := reportInventory(&report, all, assignment); err != nil || report.String() != want {
			t.Fatalf("%v: %s", err, &report)
		}
	}
	for _, empty := range [][][]item{{nil, all}, {all, nil}} {
		if reportInventory(&report, all, empty) == nil {
			t.Fatal("accepted empty shard")
		}
	}
}

func TestNativeBuildCompletion(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "goshard")
	if out, err := exec.Command("go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	// Equal costs put the build-only package first, alone on shard zero.
	const fake = `#!/bin/sh
set -eu
case "$*" in
  'list -json=Dir,ImportPath,TestGoFiles,XTestGoFiles ./...')
    echo '{"ImportPath":"empty"}'
    echo '{"ImportPath":"github.com/herd-os/wranglr","Dir":".","TestGoFiles":["smoke_test.go"]}' ;;
  'test -count=1 -timeout 20m -list . empty')
    printf '?   \tempty\t[no test files]\n' ;;
  'test -count=1 -timeout 20m -list . github.com/herd-os/wranglr')
    printf 'TestPluginInstallSmoke\nok\tgithub.com/herd-os/wranglr\t0.01s\n' ;;
  'test -count=1 -json -timeout 20m -run ^$ empty')
    echo '{"Action":"start","Package":"empty"}'
    printf '%s\n' '{"Action":"output","Package":"empty","Output":"?   \tempty\t[no test files]\n"}'
    if [ "$OUTCOME" != truncated ]; then
      echo '{"Action":"skip","Package":"empty"}'
    fi
    echo "$* $OUTCOME" >> trace
    if [ "$OUTCOME" = nonzero ]; then exit 17; fi ;;
  *) exit 99 ;;
esac
`
	for name, body := range map[string]string{
		"go": fake, "costs": "{}", "smoke_test.go": "package fixture; func TestPluginInstallSmoke(t *testing.T) {}",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, outcome := range []string{"success", "truncated", "nonzero"} {
		t.Run(outcome, func(t *testing.T) {
			cmd := exec.Command(binary, "-inventory", "-index", "0", "-costs", "costs")
			cmd.Dir = dir
			cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin", "OUTCOME=" + outcome}
			out, err := cmd.CombinedOutput()
			trace, readErr := os.ReadFile(filepath.Join(dir, "trace"))
			if readErr != nil || string(trace) != "test -count=1 -json -timeout 20m -run ^$ empty "+outcome+"\n" {
				t.Fatalf("build trace %q (%v): %s", trace, readErr, out)
			}
			if err := os.Remove(filepath.Join(dir, "trace")); err != nil {
				t.Fatal(err)
			}
			exit := "0"
			if outcome == "nonzero" {
				exit = "17"
			}
			success := outcome == "success"
			if success {
				const want = "benchmark inventory packages=2 entries=1 builds=1 shard0=1 shard1=1\n" +
					"benchmark assignment shard=0 empty:\n" +
					"benchmark assignment shard=1 github.com/herd-os/wranglr:TestPluginInstallSmoke\n"
				report, _, found := strings.Cut(string(out), "plan=")
				if !found || report != want {
					t.Fatalf("unexpected inventory: %s", out)
				}
			}
			if (err == nil) != success || !strings.Contains(string(out), "benchmark package=empty exit="+exit+"\n") ||
				strings.Contains(string(out), "benchmark complete shard=0 package=empty assignments=1") != success ||
				(outcome == "truncated" && !strings.Contains(string(out), "incomplete empty")) {
				t.Fatalf("%v: %s", err, out)
			}
		})
	}
}
