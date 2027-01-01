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
	plan := partition(all, costs)
	if !reflect.DeepEqual(plan, [][]item{{a, newName}, {b}}) {
		t.Fatal(plan)
	}
	if err := verify(all, plan); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][][]item{
		{{a}, {b}}, {{a, newName}, {b, a}}, {{a}, {b, {"a", "TestOther"}}},
	} {
		if verify(all, bad) == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
	if verify(nil, nil) == nil || verify(append(all, a), plan) == nil {
		t.Fatal("invalid discovery")
	}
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
		"linux_linux_test.go": "package fixture\nimport \"testing\"\nfunc TestLinux(t *testing.T) {}\n",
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
	}
	if len(all) != len(want) {
		t.Fatal(all)
	}
	for _, i := range want {
		if !slices.Contains(all, i) {
			t.Fatal(i)
		}
	}
	plan := partition(all, nil)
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
		return check(json.NewDecoder(&buf), newValidation(root, []string{smoke}, enabled, false, false))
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
	checkFailure := func(actions string) error {
		v := newValidation(root, []string{"TestA", "TestB"}, false, true, true)
		if err := v.accept(event{Package: root, Action: "start"}); err != nil {
			return err
		}
		for _, step := range strings.Fields(actions) {
			action, test, _ := strings.Cut(step, ":")
			if err := v.accept(event{Package: root, Action: action, Test: "Test" + test}); err != nil {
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
		"run:A fail:A run:B pass:B",
		"run:A pause:A run:B pause:B cont:B cont:A run:A/sub run:A/sub/child fail:A/sub/child fail:A/sub pass:B fail:A",
		"run:A run:A/sub pause:A/sub run:A/other pass:A/other cont:A/sub fail:A/sub fail:A run:B pass:B",
	} {
		if err := checkFailure(good); err != errFailure {
			t.Fatalf("%s: %v", good, err)
		}
	}
	for _, bad := range []string{
		"run:A run:B fail:A pass:B",
		"run:A pause:A run:B cont:A fail:A pass:B",
		"run:A pause:A cont:A fail:A run:B pass:B",
		"run:A pause:A run:B pass:B cont:A pause:A cont:A fail:A",
		"run:A run:A/sub pause:A/sub cont:A/sub pause:A/sub cont:A/sub fail:A/sub fail:A run:B pass:B",
		"run:A run:A/missing/child fail:A/missing/child fail:A run:B pass:B",
		"run:A run:A/sub pass:A/sub run:A/sub/child fail:A/sub/child fail:A run:B pass:B",
		"run:A run:A/sub pause:A/sub run:A/sub/child fail:A/sub/child cont:A/sub fail:A/sub fail:A run:B pass:B",
	} {
		if err := checkFailure(bad); err == nil || err == errFailure {
			t.Fatalf("accepted %s", bad)
		}
	}
}

func TestLocalTimeoutFragments(t *testing.T) {
	const panicLine = "panic: test timed out after 20m0s\n"
	const alarmFrame = "testing.(*M).startAlarm.func1()\n"
	for _, line := range []string{panicLine, alarmFrame} {
		for split := range len(line) {
			v := validation{local: true}
			if line == alarmFrame {
				v.recordRuntimeOutput(panicLine)
			}
			v.recordRuntimeOutput(line[:split])
			v.recordRuntimeOutput(line[split:])
			if line == panicLine {
				v.recordRuntimeOutput(alarmFrame)
			}
			if !v.runtimeTimeout() {
				t.Fatalf("missed %q at %d", line, split)
			}
		}
	}
	for _, output := range []string{
		strings.Repeat("x", 1<<20) + panicLine + alarmFrame,
		panicLine,
		"    log: " + panicLine + alarmFrame,
		"panic: test timed\n out after 20m0s\n" + alarmFrame,
	} {
		v := validation{local: true}
		v.recordRuntimeOutput(output)
		if v.runtimeTimeout() || len(v.line) > 64 {
			t.Fatal("ordinary output treated as timeout or retained")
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
