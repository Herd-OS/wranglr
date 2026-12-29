package main

import (
	"bytes"
	"encoding/json"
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
	plan := partition(all, costs, 2)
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
	plan := partition(all, nil, 4)
	if err := verify(all, plan); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WRANGLR_PLUGIN_SMOKE", "1")
	for index, shard := range plan {
		out, err := exec.Command(binary, "-shards", "4", "-index", strconv.Itoa(index), "-costs", "costs.json").CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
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
		out, err := exec.Command(binary, "-shards", "4", "-index", "0", "-costs", "costs.json").CombinedOutput()
		if err == nil || !strings.Contains(string(out), "unexpected test event") {
			t.Fatalf("%v: %s", err, out)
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
		if err != nil || runErr == nil || !strings.Contains(string(out), "incomplete "+root+", pending map["+smoke+"/child") {
			t.Fatalf("expected live output then incomplete smoke: %v, %v, %s", runErr, err, out)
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

func TestOutcomes(t *testing.T) {
	stream := func(enabled bool, actions ...string) error {
		var buf bytes.Buffer
		for _, a := range actions {
			action, name, _ := strings.Cut(a, ":")
			if err := json.NewEncoder(&buf).Encode(event{Package: root, Action: action, Test: name}); err != nil {
				t.Fatal(err)
			}
		}
		return check(&buf, root, []string{smoke}, enabled)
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

func TestComparisonGate(t *testing.T) {
	data, err := os.ReadFile("../../.github/workflows/checks.yml")
	if err != nil {
		t.Fatal(err)
	}
	job := func(name string) string {
		t.Helper()
		_, block, ok := strings.Cut(string(data), "\n  "+name+":\n")
		if !ok {
			t.Fatalf("missing %s", name)
		}
		block, _, _ = strings.Cut(block, "\n\n")
		return block
	}
	for name, command := range map[string]string{
		"compare-0": `PATH="$PWD/scripts/plugin-check/node_modules/.bin:$PATH" ./scripts/check-cli --compare-linux-shard`,
		"compare-1": `go run ./scripts/goshard -index 1 -plan-output "$GITHUB_OUTPUT"`,
	} {
		block := job(name)
		if !strings.Contains(block, "\n    outputs:\n      plan: ${{ steps.shard.outputs.plan }}\n") ||
			!strings.HasSuffix(block, "\n      - id: shard\n        run: "+command) {
			t.Fatal(block)
		}
	}
	cli, err := os.ReadFile("../check-cli")
	if err != nil || !strings.Contains(string(cli), `if [ "${1-}" = --compare-linux-shard ]; then
  go run ./scripts/goshard -index 0 -plan-output "$GITHUB_OUTPUT"
  go run ./scripts/goshard -smoke
else`) {
		t.Fatalf("comparison entry point: %v", err)
	}
	gate := job("compare-linux")
	script, ok := strings.CutPrefix(gate, `    needs: [compare-0, compare-1]
    if: ${{ always() }}
    runs-on: ubuntu-latest
    timeout-minutes: 25
    steps:
      - name: Require both shards and identical plans
        if: ${{ always() }}
        env:
          FIRST: ${{ needs.compare-0.result }}
          SECOND: ${{ needs.compare-1.result }}
          PLAN_A: ${{ needs.compare-0.outputs.plan }}
          PLAN_B: ${{ needs.compare-1.outputs.plan }}
        run: |
`)
	if !ok || script != `          test "$FIRST" = success && test "$SECOND" = success &&
          test -n "$PLAN_A" && test "$PLAN_A" = "$PLAN_B"` {
		t.Fatal(gate)
	}
	for _, a := range []string{"success", "", "skipped", "failure", "cancelled", "timed_out"} {
		for _, b := range []string{"success", "", "skipped", "failure", "cancelled", "timed_out"} {
			cmd := exec.Command("/bin/sh", "-ec", script)
			cmd.Env = []string{"FIRST=" + a, "SECOND=" + b, "PLAN_A=abc", "PLAN_B=abc"}
			if (cmd.Run() == nil) != (a == "success" && b == "success") {
				t.Fatalf("results %q %q", a, b)
			}
		}
	}
	for _, plans := range [][2]string{{"", ""}, {"", "abc"}, {"abc", ""}, {"abc", "different"}} {
		cmd := exec.Command("/bin/sh", "-ec", script)
		cmd.Env = []string{"FIRST=success", "SECOND=success", "PLAN_A=" + plans[0], "PLAN_B=" + plans[1]}
		if cmd.Run() == nil {
			t.Fatalf("accepted plans %q", plans)
		}
	}
}
