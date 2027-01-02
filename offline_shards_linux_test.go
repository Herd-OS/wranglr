package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Substitute only image preflight and Go commands. Both real shard
// executables discover and partition the same three-test module, then
// rendezvous inside go test so a serial launch cannot pass.
func TestOfflineShards(t *testing.T) {
	bin := t.TempDir()
	for _, name := range []string{"goshard", "offline"} {
		if out, err := exec.Command("go", "build", "-o", filepath.Join(bin, name), "./scripts/"+name).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	write(t, filepath.Join(bin, "go"), offlineFakeGo, 0700)
	write(t, filepath.Join(bin, "gofmt"), "#!/bin/sh\necho gofmt \"$@\" >>commands\n", 0700)
	adapter := contents(t, "scripts/check-cli-offline")
	start := strings.Index(adapter, `if [ "$#" -eq 0 ]; then`)
	if start < 0 {
		t.Fatal("missing dispatch")
	}
	full := contents(t, "scripts/check-cli-full")
	for _, tc := range []struct {
		mode       string
		code       int
		diagnostic string
	}{
		{"success", 0, "CLI smoke passed"},
		{"default", 0, "CLI smoke passed"},
		{"serial", 0, "CLI smoke passed"},
		{"serial-empty", 2, "incomplete"},
		{"serial-missing", 2, "incomplete"},
		{"serial-no-skip", 2, "unexpected smoke"},
		{"serial-invalid", 2, "unexpected package"},
		{"serial-truncated", 2, "unexpected EOF"},
		{"serial-wrong-exit", 2, "inconsistent serial"},
		{"smoke-empty", 2, "incomplete"},
		{"smoke-skip", 2, "unexpected smoke"},
		{"smoke-missing", 2, "incomplete"},
		{"smoke-invalid", 2, "unexpected test event"},
		{"smoke-wrong-exit", 2, "inconsistent smoke"},
		{"smoke-truncated", 2, "unexpected EOF"},
		{"real-failure", 1, "overlapping literal sibling failure"},
		{"failed-build", 2, "FailedBuild"},
		{"split-timeout", 2, "unexpected package event"},
		{"ordinary-output", 1, "verified test failure"},
		{"held-invalid", 2, "invalid character"},
		{"held-child", 2, "unfinished children of TestA"},
		{"fifo-plan", 2, "shard 0: missing or invalid plan"},
		{"oversized-plan", 2, "shard 0: missing or invalid plan"},
		{"fifo-result", 2, "shard 0: runner or completion error"},
		{"oversized-result", 2, "shard 0: runner or completion error"},
		{"runner-peer", 2, "shard 1: runner or completion error"},
		{"zero-exit-peer", 2, "i/o timeout"},
		{"clean-missing0", 2, "shard 0: runner or completion error"},
		{"clean-missing1", 2, "shard 1: runner or completion error"},
		{"unsupported", 2, "invalid arguments"},
		{"invalid-peer", 2, "shard 1: runner or completion error"},
		{"fail0", 1, "shard 0: verified test failure"},
		{"fail1", 1, "shard 1: verified test failure"},
		{"bad-peer", 2, "invalid plan"},
		{"missing0", 2, "shard 0: runner or completion error"},
		{"missing1", 2, "shard 1: runner or completion error"},
		{"runner", 2, "exit status 1"},
		{"malformed", 2, "exit status 1"},
		{"incomplete", 2, "exit status 1"},
		{"unassigned", 2, "unexpected test event"},
		{"wrong-package", 2, "unexpected event"},
		{"wrong-order", 2, "unexpected test event"},
		{"contradiction", 2, "invalid failure trailer"},
		{"duplicate-trailer", 2, "invalid failure trailer"},
		{"no-footer", 2, "unexpected package event"},
		{"wrong-exit", 2, "inconsistent test failure"},
		{"timeout", 2, "unexpected package event"},
		{"missing-plan", 2, "invalid plan"},
		{"duplicate", 2, "invalid plan"},
		{"invalid", 2, "invalid plan"},
		{"mismatch", 2, "shard 0 and shard 1 plans differ"},
		{"interrupt", 2, "context canceled"},
		{"adapter-interrupt", 2, "context canceled"},
		{"launcher", 2, "start:"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			dir := t.TempDir()
			for _, d := range []string{"scripts/goshard", "modules"} {
				if err := os.MkdirAll(filepath.Join(dir, d), 0700); err != nil {
					t.Fatal(err)
				}
			}
			write(t, filepath.Join(dir, "scripts/goshard/costs.json"), "{}", 0600)
			write(t, filepath.Join(dir, "scripts/check-cli-full"), full, 0700)
			write(t, filepath.Join(dir, "fixture_test.go"), "package fixture\nfunc TestA(){}; func TestB(){}; func TestPluginInstallSmoke(){}\n", 0600)
			if tc.mode == "real-failure" {
				write(t, filepath.Join(dir, "go.mod"), "module github.com/herd-os/wranglr\n\ngo 1.27.4\n", 0600)
				write(t, filepath.Join(dir, "fixture_test.go"), `package fixture
import "testing"
func TestA(t *testing.T) {
    t.Parallel()
    t.Run("nested/label",func(t *testing.T) {
        t.Parallel()
        t.Fatal("deliberate fixture failure")
    })

    started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
    go func() {
        defer close(done)
        t.Run("sub", func(t *testing.T) {
            close(started)
            <-release
        })
    }()
    <-started
    t.Run("sub/child", func(t *testing.T) {
        t.Error("overlapping literal sibling failure")
    })
    close(release)
    <-done
}
func TestB(t *testing.T) {}
func TestPluginInstallSmoke(t *testing.T) { t.Skip() }
`, 0600)
			}
			write(t, filepath.Join(dir, "adapter"), `#!/bin/sh
fail(){ echo "invalid arguments"; exit 2; }
scratch=$PWD
echo $$ >adapter-pid
`+adapter[start:], 0700)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "./adapter")
			switch {
			case strings.HasPrefix(tc.mode, "serial"):
				cmd.Args = append(cmd.Args, "--serial")
			case tc.mode == "unsupported":
				cmd.Args = append(cmd.Args, "--serial", "--parallel")
			case tc.mode != "default":
				cmd.Args = append(cmd.Args, "--parallel")
			}
			cmd.Dir = dir
			cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "BIN=" + bin, "MODE=" + tc.mode, "GOMODCACHE=" + dir + "/modules", "WRANGLR_PLUGIN_SMOKE=1"}
			if tc.mode == "real-failure" {
				cache, err := exec.Command("go", "env", "GOCACHE").Output()
				if err != nil {
					t.Fatal(err)
				}
				cmd.Env = append(cmd.Env, "REALGO="+runtime.GOROOT()+"/bin/go", "REALCACHE="+strings.TrimSpace(string(cache)), "CGO_ENABLED=0", "GOPROXY=off", "GOTOOLCHAIN=local")
			}
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			cmd.WaitDelay = time.Second
			err := cmd.Run()
			out := stdout.String() + stderr.String()
			if ctx.Err() != nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != tc.code || !strings.Contains(out, tc.diagnostic) || strings.Contains(out, "enabled plugin smoke") != (tc.code == 0 || strings.HasPrefix(tc.mode, "smoke-")) {
				t.Fatalf("expected %d with %q, got %v: %s", tc.code, tc.diagnostic, err, out)
			}
			if tc.mode != "unsupported" {
				serial := strings.HasPrefix(tc.mode, "serial")
				if tc.mode == "default" {
					serial = strings.Contains(out, "offline Go suite --serial")
					if !serial && !strings.Contains(out, "offline Go suite --parallel") {
						t.Fatal(out)
					}
				}
				want := "gofmt -l .\nvet ./...\n"
				if serial {
					want += "test -count=1 -json -timeout 20m ./...\n"
				} else {
					want += "parallel\n"
				}
				if tc.code == 0 || strings.HasPrefix(tc.mode, "smoke-") {
					want += "test -count=1 -json -run ^TestPluginInstallSmoke$ .\n"
				}
				if tc.code == 0 {
					want += "CLI build\n"
				}
				if got := contents(t, filepath.Join(dir, "commands")); got != want {
					t.Fatalf("commands %q, want %q", got, want)
				}
				if tc.code == 0 && !strings.Contains(out, `"Test":"TestPluginInstallSmoke","Action":"pass"`) {
					t.Fatal(out)
				}
			}
			if tc.mode == "bad-peer" || tc.mode == "invalid-peer" || tc.mode == "runner-peer" || tc.mode == "zero-exit-peer" {
				if !strings.Contains(out, "shard 0: verified test failure") {
					t.Fatal(out)
				}
			}
			if tc.mode == "zero-exit-peer" && !strings.Contains(out, "shard 1: runner or completion error") {
				t.Fatal(out)
			}
			if tc.mode == "success" {
				for _, token := range []string{"[shard 0] plan=", "[shard 1] plan=", "TestPluginInstallSmoke skip", "TestB pass", "TestA pass"} {
					if !strings.Contains(out, token) {
						t.Fatalf("missing %q: %s", token, out)
					}
				}
			}
			if tc.mode == "fail0" || tc.mode == "fail1" || tc.mode == "held-invalid" || tc.mode == "held-child" || tc.mode == "runner-peer" || tc.mode == "zero-exit-peer" || tc.mode == "real-failure" {
				pid, err := strconv.Atoi(strings.TrimSpace(contents(t, filepath.Join(dir, "peer"))))
				if err != nil || syscall.Kill(pid, 0) != syscall.ESRCH {
					t.Fatalf("peer %d still present: %v", pid, err)
				}
			}
			// Classify the actual adapter streams and exit through the frozen check.
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			record := func(name string, data string) implementationStream {
				file := implementationLog(3, name)
				write(t, filepath.Join(dir, file), data, 0600)
				stream, err := implementationFile(t.Context(), root, file)
				if err != nil {
					t.Fatal(err)
				}
				return stream
			}
			receipt := implementationCheckReceipt{Status: "exit", Exit: []byte(strconv.Itoa(cmd.ProcessState.ExitCode())), Stdout: record("stdout", stdout.String()), Stderr: record("stderr", stderr.String())}
			got, err := verifyImplementationCheck(t.Context(), root, 3, repairCheckPlan[3], receipt)
			if err != nil || got != []string{"passed", "check_failed", "unclassified_exit_2"}[tc.code] {
				t.Fatalf("classification %s: %v", got, err)
			}
		})
	}
}

const offlineFakeGo = `#!/bin/sh
set -eu
case "$1" in
  vet) echo "$*" >>commands; exit 0 ;;
  build)
    case "$4" in
      ./scripts/goshard)
        case "$MODE" in
          launcher) ;;
          clean-missing*)
            cat >"$3" <<'SHARD'
#!/bin/sh
printf 'plan=%064d\n' 0 >"$4"
if [ "$MODE" != "clean-missing$2" ]; then echo pass >"$6"; fi
exit 0
SHARD
            chmod +x "$3" ;;
          *) ln -s "$BIN/goshard" "$3" ;;
        esac ;;
      ./scripts/offline) echo parallel >>commands; printf '#!/bin/sh\necho $$ >coordinator\nexec "$BIN/offline" "$@"\n' >"$3"; chmod +x "$3"  ;;
      .)
        echo "CLI build" >>commands
        cat >"$3" <<'CLI'
#!/bin/sh
case "$1" in
  --version) echo 'wranglr 0.0.0-dev' ;;
  --help) echo 'wranglr --help' >&2; exit 2 ;;
  compose-v2) echo wranglr.toml >&2; exit 1 ;;
esac
CLI
        chmod +x "$3" ;;
    esac
    exit 0 ;;
  list)
    echo '{"Dir":".","ImportPath":"github.com/herd-os/wranglr","TestGoFiles":["fixture_test.go"]}'
    exit 0 ;;
esac
p=github.com/herd-os/wranglr
event() {
  printf '{"Package":"%s","Test":"%s","Action":"%s","Output":"%s"}\n' "$p" "$1" "$2" "${3-}"
}
if [ "${WRANGLR_PLUGIN_SMOKE-unset}" = 1 ]; then
  echo "$*" >>commands
  [ "$#" = 6 ] && [ "$5" = '^TestPluginInstallSmoke$' ] && [ "$6" = . ] || exit 93
  case "$MODE" in
    smoke-empty) exit 0 ;;
    smoke-truncated) echo '{'; exit 0 ;;
  esac
  event '' start
  if [ "$MODE" = smoke-invalid ]; then event TestOther run; fi
  event TestPluginInstallSmoke run
  if [ "$MODE" = smoke-skip ]; then event TestPluginInstallSmoke skip; else event TestPluginInstallSmoke pass; fi
  if [ "$MODE" != smoke-missing ]; then event '' pass; fi
  if [ "$MODE" = smoke-wrong-exit ]; then exit 1; fi
  exit 0
fi
[ "${WRANGLR_PLUGIN_SMOKE-unset}" = unset ]
case "$*" in
  'test -count=1 -json -timeout 20m ./...') echo "$*" >>commands
    case "$MODE" in
      serial-empty) exit 0 ;;
      serial-truncated) echo '{'; exit 0 ;;
      serial-invalid) p=other ;;
    esac
    event '' start
    event TestA run; event TestA pass
    event TestB run; event TestB pass
    event TestPluginInstallSmoke run
    if [ "$MODE" = serial-no-skip ]; then event TestPluginInstallSmoke pass; else event TestPluginInstallSmoke skip; fi
    if [ "$MODE" != serial-missing ]; then event '' pass; fi
    if [ "$MODE" = serial-wrong-exit ]; then exit 1; fi
    exit 0 ;;
  *-list*) printf 'TestA\nTestB\nTestPluginInstallSmoke\nok %s 0.1s\n' "$p"; exit 0 ;;
esac
case "$HOME" in
  "$PWD/0/home") n=0; test=TestA ;;
  "$PWD/1/home") n=1; test=TestB ;;
  *) exit 90 ;;
esac
[ "$GOCACHE" = "$PWD/$n/build" ] && [ "$GOMODCACHE" = "$PWD/$n/modules" ] || exit 91
wait_for() {
  i=0
  while [ ! -s "$1" ]; do
    i=$((i+1))
    [ "$i" -lt 300 ] || exit 92
    /bin/sleep 0.005
  done
}
echo $$ > "$n/ready"
wait_for "$((1-n))/ready"
case "$MODE:$n" in
  success:1) wait_for 0/result ;;
  invalid-peer:1) echo '{}'; exec /bin/sleep 4 ;;
  invalid-peer:0|runner-peer:0) wait_for 1/result ;;
  runner-peer:1)
    /bin/sleep 20 & echo $! >peer
    event '' start; event TestB run; event TestB pass; event '' pass
    exit 2 ;;
  zero-exit-peer:0)
    # Release the real failure only after the contradictory runner exited.
    runner=$(cat 1/ready)
    i=0
    while kill -0 "$runner" 2>/dev/null; do
      i=$((i+1))
      [ "$i" -lt 300 ] || exit 92
      /bin/sleep 0.005
    done ;;
  held-invalid:0)
    wait_for 1/result
    /bin/sleep 20 & echo $! >peer
    echo '!invalid'; exec /bin/sleep 20 ;;
  real-failure:1|fail0:1|fail1:0) echo $$ >peer ;;
  real-failure:0) wait_for peer; export GOCACHE="$REALCACHE"; exec "$REALGO" "$@" ;;
  bad-peer:1)
    echo extra >> "$n/plan"
    echo $$ >peer
    exec /bin/sleep 4 ;;
  fail0:0|fail1:1|bad-peer:0) wait_for peer ;;
  missing0:0|missing1:1) kill -KILL "$PPID"; exit 0 ;;
  runner:0) exit 1 ;;
  adapter-interrupt:0) kill -TERM "$(cat adapter-pid)"; exec /bin/sleep 4 ;;
  interrupt:0) kill -INT "$(cat coordinator)"; exec /bin/sleep 4 ;;
  fifo-plan:0) rm 0/plan; mkfifo 0/plan ;;
  oversized-plan:0) printf '%08000d' 0 >0/plan ;;
  fifo-result:0) mkfifo 0/result ;;
  oversized-result:0) printf '%08000d' 0 >0/result ;;
  missing-plan:0) rm 0/plan ;;
  invalid:0) echo plan=bad >0/plan ;;
  duplicate:0) cat 1/plan >>0/plan ;;
  mismatch:0) printf 'plan=%064d\n' 0 >0/plan ;;
esac
event '' start
if [ "$n" = 0 ]; then
  event TestPluginInstallSmoke run
  event TestPluginInstallSmoke skip
fi
case "$MODE:$n" in
  fail1:1|zero-exit-peer:1) ;;
  *:1|fail1:0|success:*|default:*|smoke-*:*|fifo-*:*|oversized-*:*|missing-plan:*|invalid:*|duplicate:*|mismatch:*|missing1:0)
    event "$test" run; event "$test" pass; event '' pass; exit 0 ;;
esac
case "$MODE" in
  unassigned) test=TestOther ;;
  wrong-package) p=other ;;
  wrong-order) event "$test" fail ;;
esac
event "$test" run
case "$MODE" in
  held-child)
    wait_for 1/result
    /bin/sleep 3 & echo $! >peer
    event "$test/child" run
    event "$test" fail
    exit 1 ;;
  split-timeout)
    event "$test/sub" run
    event "$test/sub" fail
    event "$test" output 'pan'
    event "$test" output 'ic: test timed'
    event "$test" output ' out after 20m0s\n' ;;
  ordinary-output)
    event "$test" output '    fixture.go:1: panic: test timed out after 20m0s\n'
    event "$test" output 'panic: test timed out after 20m0s\n'
    event "$test" output 'testing.(*M).startAlarm.func1()\n' ;;
esac
if [ "$MODE" = timeout ]; then event "$test" output 'panic: test timed out after 20m0s\n'; fi
case "$MODE" in
  timeout|split-timeout)
    event "$test" output 'goroutine 17 [running]:\n'
    event "$test" output 'testing.(*M).startAlarm.func1()\n'
    # The panic aborts the test binary. Only cmd/go's summary and package
    # failure follow, without the test terminal frame or testing footer.
    event '' output "FAIL\t$p\t20.000s\n"
    event '' fail
    exit 1 ;;
esac
event "$test" fail
if [ "$MODE" != no-footer ]; then
  event '' output 'FAIL\n'
  event '' output "FAIL\t$p\t0.1s\n"
fi
case "$MODE" in
  failed-build) printf '{"Package":"%s","Action":"fail","FailedBuild":"%s"}\n' "$p" "$p" ;;
  incomplete) exit 1 ;;
  duplicate-trailer) event '' output "FAIL\t$p\t0.1s\n"; event '' fail ;;
  contradiction) event '' pass ;;
  *) event '' fail ;;
esac
if [ "$MODE" = malformed ]; then echo '{'; fi
if [ "$MODE:$n" = zero-exit-peer:1 ]; then
  # Hold the Go stdout pipe open after emitting the full failure trailer
  # and exiting zero, long enough for the shard reader's deadline.
  /bin/sleep 3 & echo $! >peer
  exit 0
fi
if [ "$MODE" = wrong-exit ]; then exit 0; fi
exit 1
`
