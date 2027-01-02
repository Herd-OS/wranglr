package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestPartition(t *testing.T) {
	a, b, newName := item{"a", "TestSame"}, item{"b", "TestSame"}, item{"a", "TestAdded"}
	all := []item{b, newName, a}
	costs := map[string]int64{a.key(): 100, b.key(): 100}
	plan := partition(all, costs, 0)
	if !reflect.DeepEqual(plan, [][]item{{a, newName}, {b}}) {
		t.Fatal(plan)
	}
	if err := verify(all, plan); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][][]item{
		{all}, {all, nil}, {nil, all}, {{a}, {b}}, {{a, newName}, {b, a}}, {{a}, {b, {"a", "TestOther"}}},
	} {
		if verify(all, bad) == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
	if verify(nil, nil) == nil || verify(append(all, a), plan) == nil {
		t.Fatal("invalid discovery")
	}
	slices.Reverse(all)
	if !reflect.DeepEqual(plan, partition(all, costs, 0)) {
		t.Fatal("assignment depends on inventory order")
	}
	for _, allowance := range []int64{50, 50_000} {
		shifted := partition(all, costs, allowance)
		if err := verify(all, shifted); err != nil || shifted[1][0] != a {
			t.Fatalf("shared allowance %d: %v, %v", allowance, shifted, err)
		}
	}
	t.Run("native weights", func(t *testing.T) {
		t.Chdir(t.TempDir())
		if weights, offset, err := schedulingCosts("darwin", ""); err != nil || offset != 0 || len(weights) != 0 {
			t.Fatalf("missing optional weights: %v, %d, %v", weights, offset, err)
		}
		if err := os.MkdirAll("scripts/goshard", 0700); err != nil {
			t.Fatal(err)
		}
		for platform, file := range map[string]string{"linux": "costs.json", "darwin": "darwin-test-ms.json"} {
			if err := os.WriteFile("scripts/goshard/"+file, []byte(`{"`+platform+`":10}`), 0600); err != nil {
				t.Fatal(err)
			}
			weights, offset, err := schedulingCosts(platform, "")
			if err != nil || weights[platform] != 10 || (offset > 0) != (platform == "darwin") {
				t.Fatalf("%s: %v, offset %d, %v", platform, weights, offset, err)
			}
		}
	})
	if pattern(nil) != "^$" || pattern([]string{"TestA", "TestB+"}) != `^(TestA|TestB\+)$` {
		t.Fatal("unsafe pattern")
	}
}

func TestListErrors(t *testing.T) {
	p := pkg{Dir: t.TempDir(), ImportPath: "p", TestGoFiles: []string{"p_test.go"}}
	if err := os.WriteFile(filepath.Join(p.Dir, "p_test.go"), []byte("package p; func TestA(t *testing.T) {}; func TestB(t *testing.T) {}"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{"", "ok p 1s\n", "TestA\nok p 1s\n", "TestA\n", "TestA\nok p", "TestA\nok q 1s\n", "TestA\nTestA\nok p 1s\n", "TestA/child\nok p 1s\n", "ok p invalid\n"} {
		if _, err := parseList(p, data); err == nil {
			t.Fatalf("accepted %q", data)
		}
	}
}

func TestRealGoSelection(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "goshard")
	if out, err := exec.Command("go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	t.Chdir(dir)
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	t.Setenv("WRANGLR_PLUGIN_SMOKE", "")
	for _, sub := range []string{"empty", "other", "bench", "setup"} {
		if err := os.Mkdir(sub, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for path, src := range map[string]string{
		"go.mod":     "module " + root + "\n\ngo 1.27.4\n",
		"costs.json": "{}",
		"output0":    "",
		"output1":    "",
		"other/other_test.go": `package other_test
import ("os"; "testing"; "fmt")
func TestMain(m *testing.M) {
 switch os.Getenv("SUPPRESS_LIST") {
 case "all": return
 case "partial": fmt.Println("TestA"); return
 }
 os.Exit(m.Run())
}
func TestA(t *testing.T) { t.Skip("runtime skip") }
func TestB(t *testing.T) {}
`,
		"bench/bench_test.go": `package bench; import "testing"; func BenchmarkOnly(b *testing.B) {}`,
		"setup/setup_test.go": `package setup; import "testing"; func TestMain(m *testing.M) { m.Run() }`,
		"empty/build.go":      "package empty\n",
		"ordinary_test.go": `package fixture
import ("os"; "testing"; "fmt"; "flag")
func TestMain(m *testing.M) {
 flag.Parse()
 if os.Getenv("WRONG_SELECTION")=="1" && flag.Lookup("test.list").Value.String()=="" {
  flag.Set("test.run", "^TestA$")
 }
 os.Setenv("IN_MAIN","yes")
 os.Exit(m.Run())
}
func TestA(t *testing.T) { t.Run("child",func(t *testing.T){
 if os.Getenv("IN_MAIN")!="yes" { t.Fatal("no TestMain") }
 if err:=os.WriteFile("marker",nil,0600);err!=nil{t.Fatal(err)}
}) }
func TestAdded(t *testing.T) {
 f,err:=os.OpenFile("added",os.O_CREATE|os.O_EXCL,0600); if err!=nil{ t.Fatal(err) };f.Close()
}
func TestPluginInstallSmoke(t *testing.T) { if os.Getenv("WRANGLR_PLUGIN_SMOKE")!="1" { t.Skip() } }
func FuzzSeeds(f *testing.F) { f.Add("seed"); f.Fuzz(func(t *testing.T,s string){}) }
func Example() { fmt.Println("ok")
 // Output: ok
}
func BenchmarkOnly(b *testing.B) {}
`,
		"native_darwin_test.go": "package fixture\nimport \"testing\"\nfunc TestDarwin(t *testing.T) {}\n",
		"linux_linux_test.go":   "package fixture\nimport \"testing\"\nfunc TestLinux(t *testing.T) {}\n",
	} {
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	all, err := discover()
	if err != nil {
		t.Fatal(err)
	}
	want := []item{{root, "TestA"}, {root, "TestAdded"}, {root, smoke}, {root, "FuzzSeeds"}, {root, "Example"}, {root + "/empty", ""},
		{root + "/other", "TestA"}, {root + "/other", "TestB"}, {root + "/bench", ""}, {root + "/setup", ""}}
	if runtime.GOOS == "linux" {
		want = append(want, item{root, "TestLinux"})
	} else if runtime.GOOS == "darwin" {
		want = append(want, item{root, "TestDarwin"})
	}
	if len(all) != len(want) {
		t.Fatal(all)
	}
	for _, i := range want {
		if !slices.Contains(all, i) {
			t.Fatal(i)
		}
	}
	plan := partition(all, nil, 0)
	if err := verify(all, plan); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WRANGLR_PLUGIN_SMOKE", "1")
	encoded, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	wantOutput := fmt.Sprintf("plan=%x\n", sha256.Sum256(encoded))
	for index, shard := range plan {
		path := "output" + strconv.Itoa(index)
		out, err := exec.Command(binary, "-index", strconv.Itoa(index), "-costs", "costs.json", "-plan-output", path).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		if output, err := os.ReadFile(path); err != nil || string(output) != wantOutput {
			t.Fatalf("shard %d plan output %q, want %q (%v)", index, output, wantOutput, err)
		}
		for _, i := range want {
			if i.Name == "" {
				continue
			}
			result := "pass"
			if i.Name == smoke || i == (item{root + "/other", "TestA"}) {
				result = "skip"
			}
			if strings.Contains(string(out), i.key()+" "+result+" ") != slices.Contains(shard, i) {
				t.Fatalf("shard %d, %v: %s", index, i, out)
			}
		}
	}
	t.Setenv("WRANGLR_PLUGIN_SMOKE", "")
	if out, err := exec.Command(binary, "-smoke").CombinedOutput(); err != nil || !strings.Contains(string(out), root+":"+smoke+" pass ") {
		t.Fatalf("smoke %v: %s", err, out)
	}
	t.Run("unexpected selection", func(t *testing.T) {
		t.Setenv("WRONG_SELECTION", "1")
		out, err := exec.Command(binary, "-index", "1", "-costs", "costs.json").CombinedOutput()
		if err == nil || !strings.Contains(string(out), "unexpected test event") {
			t.Fatalf("%v: %s", err, out)
		}
	})
	t.Run("build-only completion", func(t *testing.T) {
		const fake = `#!/bin/sh
[ "$*" = 'test -count=1 -json -timeout 20m -run ^$ empty' ] || exit 99
echo '{"Action":"start","Package":"empty"}'
if [ "$OUTCOME" != truncated ]; then echo '{"Action":"skip","Package":"empty"}'; fi
if [ "$OUTCOME" = nonzero ]; then exit 17; fi
`
		if err := os.WriteFile("go", []byte(fake), 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
		for _, outcome := range []string{"success", "truncated", "nonzero"} {
			t.Setenv("OUTCOME", outcome)
			if err := run("empty", []string{""}, false); (err == nil) != (outcome == "success") {
				t.Fatalf("%s: %v", outcome, err)
			}
		}
	})
	runFakeSmoke := func(t *testing.T, fakeGo string) ([]byte, error) {
		t.Helper()
		if err := os.WriteFile("go", []byte(fakeGo), 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
		log, err := os.Create("diagnostics")
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(binary, "-smoke")
		cmd.Stderr = log
		runErr := cmd.Run()
		log.Close()
		out, err := os.ReadFile("diagnostics")
		if err != nil {
			t.Fatal(err)
		}
		return out, runErr
	}
	t.Run("unexpected event retains diagnostics", func(t *testing.T) {
		// Write both events together so Decode reads ahead, then hold stdout
		// open until the runner reports the error. The fake Go exits zero.
		fakeGo := `#!/bin/sh
printf '%s\n' '{"Package":"` + root + `","Action":"start"}
{"Package":"` + root + `","Action":"run","Test":"TestUnexpected"}
{"Package":"` + root + `","Action":"output","Output":"buffered diagnostic\n"}'
i=0
while ! grep -q 'unexpected test event' diagnostics; do
  [ "$i" -lt 100 ] || exit 0
  sleep 0.05
  i=$((i+1))
done
echo '{"Action":"output","Output":"later diagnostic\n"}'
`
		out, runErr := runFakeSmoke(t, fakeGo)
		if runErr == nil || !bytes.Contains(out, []byte("TestUnexpected")) ||
			!bytes.Contains(out, []byte("buffered diagnostic")) || !bytes.Contains(out, []byte("later diagnostic")) {
			t.Fatalf("expected prompt failure and both diagnostics: %v, %s", runErr, out)
		}
	})
	t.Run("unfinished smoke child", func(t *testing.T) {
		// Simulate a zero exit with a missing child result and a passing parent.
		fakeGo := `#!/bin/sh
cat <<'EOF'
{"Action":"start"}
{"Action":"run","Test":"TestPluginInstallSmoke"}
{"Action":"output","Test":"TestPluginInstallSmoke","Output":"before cutoff\n"}
EOF
i=0
while ! grep -qx "before cutoff" diagnostics; do
  [ "$i" -lt 100 ] || exit 1
  sleep 0.05
  i=$((i+1))
done
cat <<'EOF'
{"Action":"run","Test":"TestPluginInstallSmoke/child"}
{"Action":"pass","Test":"TestPluginInstallSmoke"}
{"Action":"pass"}
EOF
`
		fakeGo = strings.ReplaceAll(fakeGo, `{"Action"`, `{"Package":"`+root+`","Action"`)
		out, runErr := runFakeSmoke(t, fakeGo)
		if runErr == nil || !strings.Contains(string(out), "incomplete "+root+", pending map["+smoke+"/child") {
			t.Fatalf("expected live output then incomplete smoke: %v, %s", runErr, out)
		}
	})
	for _, mode := range []string{"all", "partial"} {
		t.Setenv("SUPPRESS_LIST", mode)
		if _, err := discover(); err == nil || !strings.Contains(err.Error(), "listing for "+root+"/other") {
			t.Fatalf("%s listing: %v", mode, err)
		}
	}
	t.Setenv("SUPPRESS_LIST", "")
	for _, path := range []string{"marker", "added"} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile("broken.go", []byte("package ???"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := discover(); err == nil {
		t.Fatal("accepted broken build")
	}
	if err := run(root, []string{"TestA"}, false); err == nil {
		t.Fatal("accepted failed command")
	}
}

func TestHostedShardTimeoutLikeOutput(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	const pkg = "example.test/hosted"
	if err := os.WriteFile("go.mod", []byte("module "+pkg+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("hosted_test.go", []byte(`package hosted
import "testing"
func TestLogsTimeout(t *testing.T) {
	t.Log("expected diagnostic: panic: test timed out after 20m0s")
}
`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run(pkg, []string{"TestLogsTimeout"}, false); err != nil {
		t.Fatal(err)
	}
}

func TestOutcomes(t *testing.T) {
	stream := func(enabled bool, actions ...string) error {
		var buf bytes.Buffer
		for _, a := range actions {
			action, name, _ := strings.Cut(a, ":")
			if err := json.NewEncoder(&buf).Encode(event{Package: root, Action: action, Test: name}); err != nil {
				t.Fatal(err)
			}
		}
		return check(json.NewDecoder(&buf), root, []string{smoke}, enabled)
	}
	start, pass, skip := "run:"+smoke, "pass:"+smoke, "skip:"+smoke
	if stream(true, "start", start, pass, "pass") != nil || stream(false, "start", start, skip, "pass") != nil {
		t.Fatal("valid outcome rejected")
	}
	for _, bad := range [][]string{
		{"start", start, pass, "pass"}, {"start", start, skip}, {"start", "pass"}, {"start", start, skip, skip, "pass"},
		{"start", "run:TestUnexpected", "pass"},
		{"start", "output:" + smoke, start, skip, "pass"},
		{"start", start, start + "/child", skip, "pass"},
		{"start", start, pass + "/child", skip, "pass"},
		{"start", start, start + "/child", start + "/child", pass + "/child", skip, "pass"},
		{"start", start, start + "/child", "unknown:" + smoke + "/child", pass + "/child", skip, "pass"},
		{"start", start, skip, "fail"}, {"start", skip, "pass"},
	} {
		if stream(false, bad...) == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
	if stream(true, "start", start, skip, "pass") == nil {
		t.Fatal("enabled smoke skipped")
	}
}

func TestLocalFailureOrder(t *testing.T) {
	checkFailure := func(actions string, names ...string) error {
		if len(names) == 0 {
			names = []string{"TestA", "TestB"}
		}
		v := newValidation(root, names, false, true, true)
		if err := v.accept(event{Package: root, Action: "start"}); err != nil {
			return err
		}
		for _, step := range strings.Fields(actions) {
			action, test, _ := strings.Cut(step, ":")
			e := event{Package: root, Action: action, Test: test}
			switch action {
			case "frame", "error-frame", "untyped-frame":
				e.Action = "output"
				e.Output = "=== RUN   " + test + "\n"
				wire := map[string]string{
					"Package": e.Package, "Test": e.Test,
					"Action": e.Action, "Output": e.Output,
				}
				switch action {
				case "frame":
					wire["OutputType"] = "frame"
				case "error-frame":
					wire["OutputType"] = "error"
				}
				data, err := json.Marshal(wire)
				if err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(data, &e); err != nil {
					t.Fatal(err)
				}
			}
			if err := v.accept(e); err != nil {
				return err
			}
		}
		for _, out := range []string{"FAIL\n", "FAIL\t" + root + "\t0.01s\n"} {
			if err := v.accept(event{Package: root, Action: "output", Output: out}); err != nil {
				return err
			}
		}
		if err := v.accept(event{Package: root, Action: "fail"}); err != nil {
			return err
		}
		return v.finish()
	}
	for _, good := range []string{
		"run:TestA fail:TestA run:TestB pass:TestB",
		"run:TestA pause:TestA run:TestB pause:TestB cont:TestB cont:TestA run:TestA/sub run:TestA/sub/child fail:TestA/sub/child fail:TestA/sub pass:TestB fail:TestA",
		"run:TestA run:TestA/sub pause:TestA/sub run:TestA/other pass:TestA/other cont:TestA/sub fail:TestA/sub fail:TestA run:TestB pass:TestB",
	} {
		if err := checkFailure(good); err != errFailure {
			t.Fatalf("%s: %v", good, err)
		}
	}
	for _, bad := range []string{
		"run:TestA run:TestB fail:TestA pass:TestB",
		"run:TestA pause:TestA run:TestB cont:TestA fail:TestA pass:TestB",
		"run:TestA pause:TestA cont:TestA fail:TestA run:TestB pass:TestB",
		"run:TestA pause:TestA run:TestB pass:TestB cont:TestA pause:TestA cont:TestA fail:TestA",
		"run:TestA run:TestA/sub pause:TestA/sub cont:TestA/sub pause:TestA/sub cont:TestA/sub fail:TestA/sub fail:TestA run:TestB pass:TestB",
		"run:TestA run:TestA/missing/child fail:TestA/missing/child fail:TestA run:TestB pass:TestB",
		"run:TestA run:TestA/sub pass:TestA/sub run:TestA/sub/child fail:TestA/sub/child fail:TestA run:TestB pass:TestB",
		"run:TestA run:TestA/sub pause:TestA/sub run:TestA/sub/child fail:TestA/sub/child cont:TestA/sub fail:TestA/sub fail:TestA run:TestB pass:TestB",
	} {
		if err := checkFailure(bad); err == nil || err == errFailure {
			t.Fatalf("accepted %s", bad)
		}
	}

	const overlapping = "run:TestA run:TestA/sub run:TestA/sub/child frame:TestA/sub/child fail:TestA/sub/child pass:TestA/sub fail:TestA"
	for _, tc := range []struct {
		name, actions, diagnostic string
		names                     []string
	}{
		{"phases", "run:TestA pause:TestA cont:TestA fail:TestA run:FuzzA run:FuzzA/seed#0 pass:FuzzA/seed#0 pass:FuzzA run:Example pass:Example", "", []string{"TestA", "FuzzA", "Example"}},
		{"paused-before-example", "run:TestA pause:TestA run:Example pass:Example cont:TestA fail:TestA", "out of order run: Example", []string{"TestA", "Example"}},
		{"paused-before-fuzz", "run:TestA pause:TestA run:FuzzA pass:FuzzA cont:TestA fail:TestA", "out of order run: FuzzA", []string{"TestA", "FuzzA"}},
		{"fuzz-after-example", "run:TestA fail:TestA run:Example pass:Example run:FuzzA pass:FuzzA", "out of order run: FuzzA", []string{"TestA", "FuzzA", "Example"}},
		{"unfinished-child", "run:TestA run:TestA/sub run:TestA/sub/child fail:TestA/sub", "unfinished children of TestA/sub", []string{"TestA"}},
		{"literal-label-before-prefix", "run:TestA run:TestA/sub/child frame:TestA/sub/child pause:TestA/sub/child run:TestA/sub pass:TestA/sub cont:TestA/sub/child fail:TestA/sub/child fail:TestA", "", []string{"TestA"}},
		{"literal-label-after-prefix", "run:TestA run:TestA/sub pass:TestA/sub run:TestA/sub/child frame:TestA/sub/child fail:TestA/sub/child fail:TestA", "", []string{"TestA"}},
		{"overlap-typed-frame", overlapping, "", []string{"TestA"}},
		{"overlap-error-frame", strings.Replace(overlapping, "frame:", "error-frame:", 1), "invalid run frame type", []string{"TestA"}},
		{"overlap-untyped-frame", strings.Replace(overlapping, "frame:", "untyped-frame:", 1), "invalid run frame type", []string{"TestA"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkFailure(tc.actions, tc.names...)
			if tc.diagnostic == "" {
				if err != errFailure {
					t.Fatalf("expected verified failure, got %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
				t.Fatalf("expected %q, got %v", tc.diagnostic, err)
			}
		})
	}
}

func TestLocalTimeoutFragments(t *testing.T) {
	const panicLine = "panic: test timed out after 20m0s\n"
	for split := 1; split < len(panicLine); split++ {
		v := newValidation(root, []string{"TestA"}, false, true, true)
		var err error
		for _, e := range []event{
			{Package: root, Action: "start"},
			{Package: root, Test: "TestA", Action: "run"},
			{Package: root, Test: "TestA", Action: "output", Output: panicLine[:split]},
			{Package: root, Test: "TestA", Action: "output", Output: panicLine[split:]},
			{Package: root, Test: "TestA", Action: "output", Output: "testing.(*M).startAlarm.func1()\n"},
			{Package: root, Action: "output", Output: "FAIL\t" + root + "\t20.000s\n"},
			{Package: root, Action: "fail"},
		} {
			if err = v.accept(e); err != nil {
				break
			}
		}
		if err == nil {
			err = v.finish()
		}
		if err == nil || err == errFailure {
			t.Fatalf("accepted runtime termination with a split panic at %d: %v", split, err)
		}
	}
	// cmd/go adds its kill diagnostic before the package summary, so it
	// cannot complete the ordinary failure trailer even if FAIL was printed.
	for _, line := range []string{"*** Test killed with quit: ran too long (21m0s).\n", "*** Test killed: ran too long (21m0s).\n"} {
		v := validation{pkg: root, local: true, raw: true, started: true, failed: true, footer: true}
		if err := v.accept(event{Package: root, Action: "output", Output: line}); err == nil {
			t.Fatalf("accepted kill diagnostic in failure trailer: %q", line)
		}
	}
}
