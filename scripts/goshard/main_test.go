package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"slices"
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
	p := pkg{ImportPath: "p", TestGoFiles: []string{"p_test.go"}}
	for _, data := range []string{"", "TestA\n", "TestA\nok p", "TestA\nok q 1s\n", "TestA\nTestA\nok p 1s\n", "TestA/child\nok p 1s\n", "ok p invalid\n"} {
		if _, err := parseList(p, data); err == nil {
			t.Fatalf("accepted %q", data)
		}
	}
}

func TestRealGoSelection(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	t.Setenv("WRANGLR_PLUGIN_SMOKE", "")
	if err := os.Mkdir("empty", 0700); err != nil {
		t.Fatal(err)
	}
	for path, src := range map[string]string{
		"go.mod":         "module " + root + "\n\ngo 1.27.4\n",
		"empty/build.go": "package empty\n",
		"ordinary_test.go": `package fixture
import ("os"; "testing"; "fmt")
func TestMain(m *testing.M) { os.Setenv("IN_MAIN","yes"); os.Exit(m.Run()) }
func TestA(t *testing.T) { t.Run("child",func(t *testing.T){
 if os.Getenv("IN_MAIN")!="yes" { t.Fatal("no TestMain") }
 if err:=os.WriteFile("marker",nil,0600);err!=nil{t.Fatal(err)}
}) }
func TestAdded(t *testing.T) {
 f,err:=os.OpenFile("added",os.O_CREATE|os.O_EXCL,0600); if err!=nil{ t.Fatal(err) };f.Close()
}
func TestPluginInstallSmoke(t *testing.T) { t.Skip() }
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
	want := []item{{root, "TestA"}, {root, "TestAdded"}, {root, smoke}, {root, "FuzzSeeds"}, {root, "Example"}, {root + "/empty", ""}}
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
	for _, shard := range plan {
		byPackage := map[string][]string{}
		for _, i := range shard {
			byPackage[i.Package] = append(byPackage[i.Package], i.Name)
		}
		for p, names := range byPackage {
			if err := run(p, names, false); err != nil {
				t.Fatal(err)
			}
		}
	}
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
		{"start", "run:TestUnexpected", "pass"}, {"start", start, skip, "fail"}, {"start", skip, "pass"},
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
	_, gate, ok := strings.Cut(string(data), "\n  compare-linux:\n")
	if !ok {
		t.Fatal("missing comparison gate")
	}
	gate, _, _ = strings.Cut(gate, "\n\n")
	for _, line := range []string{
		"    needs: [compare-0, compare-1]\n    if: ${{ always() }}",
		"        if: ${{ always() }}",
		"FIRST: ${{ needs.compare-0.result }}", "SECOND: ${{ needs.compare-1.result }}",
		"PLAN_A: ${{ needs.compare-0.outputs.plan }}", "PLAN_B: ${{ needs.compare-1.outputs.plan }}",
	} {
		if !strings.Contains(gate, line) {
			t.Fatal(line)
		}
	}
	_, script, ok := strings.Cut(gate, "run: |\n")
	if !ok {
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
	for _, plan := range []string{"", "different"} {
		cmd := exec.Command("/bin/sh", "-ec", script)
		cmd.Env = []string{"FIRST=success", "SECOND=success", "PLAN_A=abc", "PLAN_B=" + plan}
		if cmd.Run() == nil {
			t.Fatalf("accepted plan %q", plan)
		}
	}
}
