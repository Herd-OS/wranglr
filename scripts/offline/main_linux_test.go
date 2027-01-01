package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Only the coordinator subprocess should become a subreaper.
func TestShardCleanup(t *testing.T) {
	if mode := os.Getenv("OFFLINE_CLEANUP_CASE"); mode != "" {
		ctx, stop := signal.NotifyContext(t.Context(), os.Interrupt)
		defer stop()
		if mode == "timeout" {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, 500*time.Millisecond)
			defer cancel()
		}
		cmd := func(scratch string, index int) *exec.Cmd {
			if index == 1 {
				for end := time.Now().Add(time.Second); ; {
					if _, err := os.Stat("holder"); err == nil {
						break
					}
					if time.Now().After(end) {
						t.Fatal("shard 0 did not start")
					}
					time.Sleep(time.Millisecond)
				}
				if mode == "start" {
					return exec.Command("./absent")
				}
			}
			return exec.Command("/bin/sh", "-ec", cleanupFixture, "fixture", strconv.Itoa(index), strconv.Itoa(os.Getpid()))
		}
		os.Exit(coordinate(ctx, ".", cmd))
	}
	for _, tc := range []struct {
		mode string
		code int
		want string
	}{
		{"start", 2, "shard 1: start:"},
		{"timeout", 2, "context deadline exceeded"},
		{"interrupt", 2, "context canceled"},
		{"success", 0, "stream holder"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			dir := t.TempDir()
			for _, name := range []string{"0", "1"} {
				if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestShardCleanup$")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "OFFLINE_CLEANUP_CASE="+tc.mode)
			cmd.WaitDelay = time.Second
			out, err := cmd.CombinedOutput()
			if ctx.Err() != nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != tc.code || !strings.Contains(string(out), tc.want) {
				t.Fatalf("expected %d with %q, got %v: %s", tc.code, tc.want, err, out)
			}
			files := []string{"0/pid", "holder"}
			if tc.mode != "start" {
				files = append(files, "1/pid")
			}
			for _, name := range files {
				data, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil {
					t.Fatal(err)
				}
				var pid int
				if _, err := fmt.Sscan(string(data), &pid); err != nil || pid <= 0 || syscall.Kill(pid, 0) != syscall.ESRCH {
					t.Fatalf("%s was not reaped: %q", name, data)
				}
			}
			if tc.mode == "success" || tc.mode == "interrupt" {
				for _, name := range []string{"0/result", "1/result"} {
					if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
						t.Fatal(err)
					}
				}
			}
		})
	}
}

const cleanupFixture = `
echo $$ > "$1/pid"
printf 'plan=%064d\n' 0 > "$1/plan"
if [ "$1" = 0 ]; then
  /bin/sh -ec '
    if [ "$OFFLINE_CLEANUP_CASE" = interrupt ]; then
      trap "kill -INT $1; exit 0" TERM
    else
      trap "" TERM
    fi
    echo "stream holder"
    echo $$ >holder
    i=0
    while [ "$i" -lt 300 ]; do /bin/sleep 0.01; i=$((i+1)); done
  ' holder "$2" &
  i=0
  while [ ! -s 1/pid ]; do /bin/sleep 0.005; i=$((i+1)); [ "$i" -lt 500 ]; done
fi
if [ "$OFFLINE_CLEANUP_CASE" = timeout ]; then exec /bin/sleep 5; fi
echo pass > "$1/result"
`

func TestBoundedEvidence(t *testing.T) {
	for _, name := range []string{"plan", "result"} {
		for _, kind := range []string{"fifo", "oversized", "symlink", "directory", "empty"} {
			t.Run(name+"-"+kind, func(t *testing.T) {
				dir := t.TempDir()
				path := filepath.Join(dir, name)
				var err error
				limit := int64(70)
				if name == "result" {
					limit = 8
				}
				switch kind {
				case "fifo":
					err = syscall.Mkfifo(path, 0600)
				case "oversized":
					err = os.WriteFile(path, make([]byte, limit+1), 0600)
				case "symlink":
					target := filepath.Join(dir, "regular")
					if err := os.WriteFile(target, []byte("pass\n"), 0600); err != nil {
						t.Fatal(err)
					}
					err = os.Symlink(target, path)
				case "directory":
					err = os.Mkdir(path, 0700)
				case "empty":
					err = os.WriteFile(path, nil, 0600)
				}
				if err != nil {
					t.Fatal(err)
				}
				done := make(chan error, 1)
				go func() { _, err := evidence(path, limit); done <- err }()
				select {
				case err := <-done:
					if err == nil {
						t.Fatal("accepted invalid evidence")
					}
				case <-time.After(time.Second):
					t.Fatal("evidence read blocked")
				}
			})
		}
	}
}
