package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/pelletier/go-toml/v2"
)

func managedTestSettings(path string) composeSettings {
	return composeSettings{
		Image: "sha256:" + strings.Repeat("a", 64), AuthFile: path, EngineVersion: "29.0.0", ComposeVersion: "2.40.1",
		SetupCheck: "verify", Checks: []implementationCheck{{Name: "verify", Argv: []string{"/bin/sh", "-c",
			`test -z "${OPENAI_API_KEY-}${CODEX_HOME-}" || exit 19; test ! -e application.txt && exit 0; case "$(cat application.txt)" in final) exit 0;; intermediate) exit 1;; *) exit 17;; esac`,
		}, FailureExits: []int{1}}, {Name: "literal", Argv: []string{"/bin/sh", "-c", `printf %s "$1"`, "check", "literal ; $argument with spaces"}, FailureExits: []int{}}},
	}
}

func TestManagedComposeStagesAndFreezesExactKit(t *testing.T) {
	dir := t.TempDir()
	stage := filepath.Join(dir, "stage")
	installed := filepath.Join(dir, "personal", "selected")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	settings := managedTestSettings(filepath.Join(dir, "separate-api-key"))
	config := filepath.Join(dir, "input.toml")
	data, err := toml.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := stageComposeKit(t.Context(), stage, executable, config); err != nil {
		t.Fatal(err)
	}
	if err := installComposeKit(t.Context(), stage, executable, installed); err != nil {
		t.Fatal(err)
	}
	if err := installComposeKit(t.Context(), stage, executable, installed); !errors.Is(err, os.ErrExist) {
		t.Fatalf("occupied location: %v", err)
	}
	p := project{root: filepath.Join(dir, "consumer"), personal: installed}
	if err := os.Mkdir(p.root, 0700); err != nil {
		t.Fatal(err)
	}
	book, err := p.loadCookbook("personal")
	if err != nil {
		t.Fatal(err)
	}
	if err := book.verifyManagedExecutable(); err != nil {
		t.Fatal(err)
	}
	frozen, err := snapshotCookbook(t.Context(), filepath.Join(dir, "frozen"), book)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"cookbook.md", "wranglr.toml", composeSettingsFile, composeTemplateFile, composeEntry} {
		if _, err := os.Stat(filepath.Join(frozen.Dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(installed, composeSettingsFile), []byte("refresh"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd, clean, err := frozen.recipeCommand(t.Context(), recipeOperation{"inventory", composeArgv("inventory")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clean()
	out, err := cmd.CombinedOutput()
	if err != nil || !bytes.Contains(out, []byte(composeRunner)) {
		t.Fatalf("frozen inventory: %s %v", out, err)
	}
	if err := os.Remove(filepath.Join(frozen.Dir, composeTemplateFile)); err != nil {
		t.Fatal(err)
	}
	cmd, clean, err = frozen.recipeCommand(t.Context(), recipeOperation{"stop", frozen.Config.Stop}, nil)
	if err != nil || cmd == nil {
		t.Fatalf("stop must be independent of the non-stop model: %v", err)
	}
	clean()
}

func TestManagedComposeInputCopyFailsClosed(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	path := filepath.Join(dir, "release")
	if err := os.WriteFile(path, []byte("release"), 0700); err != nil {
		t.Fatal(err)
	}
	identity, err := identifyInputFile(t.Context(), root, "release", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("swap"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := streamManagedFile(t.Context(), root, identity, io.Discard); err == nil {
		t.Fatal("changed managed input was admitted")
	}
	if err := os.Truncate(path, implementationByteLimit+1); err != nil {
		t.Fatal(err)
	}
	if err := streamManagedFile(t.Context(), root, identity, io.Discard); err == nil {
		t.Fatal("oversized managed input was admitted")
	}
}

func TestManagedComposePlanAndDispatchLimits(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("host runtime fixture exercises Linux amd64 only")
	}
	_, brief := managedPlanningFixture(t)
	if _, err := preparePlan(brief); err == nil || !strings.Contains(err.Error(), "corrections_per_category = 0") {
		t.Fatalf("default allowance: %v", err)
	}
	positive := int64(1)
	brief.Limits.CorrectionsPerCategory = &positive
	if _, err := preparePlan(brief); err == nil || !strings.Contains(err.Error(), "corrections_per_category = 0") {
		t.Fatalf("positive allowance: %v", err)
	}
	zero := int64(0)
	brief.Limits.CorrectionsPerCategory = &zero
	plan, err := preparePlan(brief)
	if err != nil {
		t.Fatal(err)
	}
	plan.Limits.CorrectionsPerCategory = &positive
	if _, err := plan.seal(planningApproval{}); err == nil || !strings.Contains(err.Error(), "corrections_per_category = 0") {
		t.Fatalf("seal accepted positive allowance: %v", err)
	}
	approval := approveImplementation(t, brief, 600, 0)
	approval.Limits.CorrectionsPerCategory = &positive
	p, err := projectAt(brief.Source)
	if err != nil {
		t.Fatal(err)
	}
	_, book, err := p.verified()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := startImplementation(t.Context(), approval.directory(), jobOutcome{}, approval, book, "fixture"); err == nil || !strings.Contains(err.Error(), "corrections_per_category = 0") {
		t.Fatalf("dispatch accepted positive allowance: %v", err)
	}
}

func managedPlanningFixture(t *testing.T) (fixture, planningBrief) {
	t.Helper()
	f, brief := implementationFixture(t)
	brief.RequiredChecks = []string{"verify", "literal"}
	p, err := projectAt(f.root)
	if err != nil {
		t.Fatal(err)
	}
	var verified verification
	if err := readJSON(p.state, "verified.json", &verified); err != nil {
		t.Fatal(err)
	}
	settings := managedTestSettings(filepath.Join(f.base, "isolated-key"))
	if err := os.WriteFile(settings.AuthFile, []byte("fixture-isolated-value\n"), 0600); err != nil {
		t.Fatal(err)
	}
	raw, err := toml.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(f.base, "compose-input.toml")
	if err := os.WriteFile(input, raw, 0600); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	location, err := p.personalDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(location), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(location, filepath.Join(f.base, "previous-cookbook")); err != nil {
		t.Fatal(err)
	}
	if err := stageComposeKit(t.Context(), location, exe, input); err != nil {
		t.Fatal(err)
	}
	book, err := p.loadCookbook("personal")
	if err != nil {
		t.Fatal(err)
	}
	verified.Selection, verified.Runner, verified.Cookbook, verified.Boundary, verified.Files, verified.Prerequisites =
		"personal", composeRunner, book.Dir, book.Config.Boundary, book.Files, book.Config.Prerequisites
	verified.SpecDir = book.SpecDir
	if err := saveJSON(p.state, "verified.json", verified); err != nil {
		t.Fatal(err)
	}
	installManagedDockerStub(t, filepath.Join(f.base, "bin"))
	return f, brief
}

func installManagedDockerStub(t *testing.T, bin string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	shim := "#!/bin/sh\nexec " + shellArg(exe) + " fixture-compose-docker \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(shim), 0700); err != nil {
		t.Fatal(err)
	}
}

func TestManagedComposeRealHostPipeline(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("host runtime fixture exercises Linux amd64 only")
	}
	for _, tc := range []struct{ name, value, expected string }{{"passing", "final", "ready"}, {"failure", "intermediate", "validation_failed"}, {"infrastructure", "other", "blocked"}} {
		t.Run(tc.name, func(t *testing.T) {
			_, brief := managedPlanningFixture(t)
			a := approveImplementation(t, brief, 600, 0)
			write(t, filepath.Join(a.directory(), "fixture-candidate"), tc.value, 0600)
			stdout, stderr, code := callManagedCLI("job", "run", a.JobID, "--implement")
			var result jobOutcome
			if err := json.Unmarshal([]byte(stdout), &result); err != nil || result.Outcome != tc.expected {
				t.Fatalf("job: expected %s, got code=%d stdout=%s stderr=%s (%v)", tc.expected, code, stdout, stderr, err)
			}
			if result.CleanupPending {
				t.Fatalf("unexpected host checkout or cleanup: %+v", result)
			}
			if !strings.Contains(stdout, "candidate") {
				t.Fatalf("candidate was not returned: %s", stdout)
			}
			ownerDir := filepath.Join(a.directory(), "compose-owner")
			var owner composeOwner
			if err := readJSON(ownerDir, composeJournal, &owner); err != nil {
				t.Fatal(err)
			}
			if !owner.Permanent || owner.Container.Name != "" || owner.Network.Name != "" || owner.Volume.Name != "" {
				t.Fatalf("owned resources not removed: %+v", owner)
			}
			trace, err := os.ReadFile(filepath.Join(ownerDir, "docker-trace"))
			if err != nil {
				t.Fatal(err)
			}
			count := 1
			if tc.expected == "ready" {
				count = 2
				log, err := os.ReadFile(filepath.Join(a.directory(), "execution", "implementation-1", "collect", "check-0002.stdout"))
				if err != nil || string(log) != "literal ; $argument with spaces" {
					t.Fatalf("literal argv evidence: %q %v", log, err)
				}
			}
			if strings.Count(string(trace), "launch turn\n") != 1 || strings.Count(string(trace), "launch check\n") != count {
				t.Fatalf("unexpected native or check launches:\n%s", trace)
			}
			if err := os.Remove(filepath.Join(a.directory(), "execution", "implementation-1", "turn", "turn.json")); err != nil {
				t.Fatal(err)
			}
			if _, stderr, code = callManagedCLI("job", "stop", a.JobID); code != 0 {
				t.Fatalf("repeated explicit stop: %d %s", code, stderr)
			}
		})
	}
}

func TestManagedComposeLegacyProofAndOrdinaryReadiness(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("host runtime fixture exercises Linux amd64 only")
	}
	f, brief := managedPlanningFixture(t)
	p, err := projectAt(brief.Source)
	if err != nil {
		t.Fatal(err)
	}
	_, book, err := p.verified()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "setup-fixture")
	evidence := filepath.Join(dir, "evidence")
	if err := os.MkdirAll(evidence, 0700); err != nil {
		t.Fatal(err)
	}
	proof, err := book.prove(t.Context(), f.root, "setup-fixture", evidence)
	if err != nil || !proof.complete() {
		t.Fatalf("v1 proof: %+v %v", proof, err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "compose-owner", "docker-trace"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "launch prepare\nlaunch proof-validate\nlaunch turn\nlaunch turn\nlaunch proof-collect\n") {
		t.Fatalf("wrong proof step order: %s", data)
	}
	a := approveImplementation(t, brief, 600, 0)
	stdout, stderr, code := callManagedCLI("job", "run", a.JobID)
	var result jobOutcome
	if err := json.Unmarshal([]byte(stdout), &result); err != nil || code != 0 || result.Outcome != "ready" || result.CleanupPending {
		t.Fatalf("v2 readiness: %d %s %s %v", code, stdout, stderr, err)
	}
}

func TestManagedComposeCheckExitObservation(t *testing.T) {
	for _, tc := range []struct {
		script, status string
		code           int
		timeout        time.Duration
	}{
		{"exit 124", "exit", 124, time.Second},
		{"kill -TERM $$", "signal", -1, time.Second},
		{"while :; do :; done", "timeout", -1, 20 * time.Millisecond},
	} {
		t.Run(tc.status, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), tc.timeout)
			defer cancel()
			cmd := exec.CommandContext(ctx, "/bin/sh", "-c", tc.script)
			cmd.SysProcAttr = composeFixtureProcessGroup()
			dir := t.TempDir()
			res, err := captureComposeProcess(ctx, cmd, dir, "stdout", "stderr", func() error { return nil })
			if err != nil || res.Status != tc.status || tc.code >= 0 && (res.Exit == nil || *res.Exit != tc.code) ||
				tc.code < 0 && res.Exit != nil {
				t.Fatalf("observation: %+v %v", res, err)
			}
			for _, name := range []string{"stdout", "stderr"} {
				info, err := os.Stat(filepath.Join(dir, name))
				if err != nil || info.Size() != 0 {
					t.Fatalf("expected empty original %s: %v", name, err)
				}
			}
		})
	}
}

func callManagedCLI(args ...string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	code := (cli{in: strings.NewReader(""), out: &stdout, err: &stderr}).run(args)
	return stdout.String(), stderr.String(), code
}

func composeFixtureProcessGroup() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setpgid: true} }

type composeDockerFixture struct {
	home string
}

type composeDockerObject struct {
	composeResource
	Action string
}

func runManagedDockerFixture(args []string) error {
	home := os.Getenv("HOME")
	if len(args) < 6 || args[0] != "--config" || args[1] != filepath.Join(home, "docker-client") ||
		args[2] != "--host" || args[3] != composeSocket || os.Getenv("DOCKER_HOST") != "" || os.Getenv("OPENAI_API_KEY") != "" {
		return fmt.Errorf("ambient Docker configuration leaked or invalid command: %v", args)
	}
	f := composeDockerFixture{home}
	args = args[4:]
	switch args[0] {
	case "info":
		fmt.Println("fixture-daemon")
	case "version":
		fmt.Println("29.0.0")
	case "image":
		fmt.Println(args[len(args)-1] + " linux/amd64 null")
	case "network", "volume", "container":
		return f.resource(args[0], args[1:])
	case "compose":
		if args[1] == "version" {
			fmt.Println("2.40.1")
			return nil
		}
		return f.createContainer(args)
	default:
		return fmt.Errorf("unexpected fixture Docker command %v", args)
	}
	return nil
}

func (f composeDockerFixture) resource(kind string, args []string) error {
	path := kind + ".json"
	var obj composeDockerObject
	read := readJSON(f.home, path, &obj)
	last := args[len(args)-1]
	switch args[0] {
	case "ls":
		if read == nil {
			fmt.Println(strings.TrimPrefix(obj.Name, "/"))
		}
		if errors.Is(read, os.ErrNotExist) {
			return nil
		}
		return read
	case "create":
		obj.Name = last
		obj.ID = digestBytes([]byte(last))
		obj.Driver = "local"
		if kind == "network" {
			obj.Driver = "bridge"
		}
		obj.Labels = map[string]string{composeOwnerLabel: strings.TrimPrefix(args[2], composeOwnerLabel+"=")}
		if kind == "volume" {
			if err := os.Mkdir(filepath.Join(f.home, "fake-volume"), 0700); err != nil {
				return err
			}
		}
		if err := saveJSON(f.home, path, obj); err != nil {
			return err
		}
		fmt.Println(obj.ID)
		if _, err := os.Stat(filepath.Join(f.home, "fixture-lost-"+kind)); err == nil {
			return errors.New("fixture lost create acknowledgement")
		}
	case "inspect":
		if read != nil || (last != obj.Name && last != obj.ID && last != strings.TrimPrefix(obj.Name, "/")) {
			return errors.New("exact resource absent")
		}
		return json.NewEncoder(os.Stdout).Encode(obj)
	case "start":
		if read != nil || obj.ID != last {
			return errors.New("unknown container")
		}
		obj.State.Status, obj.State.Pid = "running", 123
		if err := saveJSON(f.home, path, obj); err != nil {
			return err
		}
		if _, err := os.Stat(filepath.Join(f.home, "fixture-lost-start")); err == nil {
			return errors.New("fixture lost start response")
		}
		if err := f.launch(obj.Action); err != nil {
			trace, _ := os.OpenFile(filepath.Join(f.home, "docker-trace"), os.O_APPEND|os.O_WRONLY, 0600)
			if trace != nil {
				_, _ = fmt.Fprintln(trace, err)
				_ = trace.Close()
			}
			return err
		}
		obj.State.Status, obj.State.Pid = "exited", 0
		return saveJSON(f.home, path, obj)
	case "stop":
		if read != nil || obj.ID != last {
			return errors.New("unknown container")
		}
		obj.State.Status, obj.State.Pid = "exited", 0
		return saveJSON(f.home, path, obj)
	case "rm":
		if read != nil || (kind == "volume" && obj.Name != last || kind != "volume" && obj.ID != last) {
			return errors.New("wrong resource removal target")
		}
		if _, err := os.Stat(filepath.Join(f.home, "fixture-deny-remove")); err == nil {
			return errors.New("fixture cleanup refused")
		}
		if kind == "volume" {
			if err := os.RemoveAll(filepath.Join(f.home, "fake-volume")); err != nil {
				return err
			}
		}
		return os.Remove(filepath.Join(f.home, path))
	default:
		return fmt.Errorf("unexpected fixture resource command %s %v", kind, args)
	}
	return nil
}

func (f composeDockerFixture) createContainer(args []string) error {
	file := filepath.Join(f.home, "model.json")
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var model struct {
		Services map[string]struct {
			Image             string
			Container         string `json:"container_name"`
			Network           string `json:"network_mode"`
			Command, Networks []string
			Labels            map[string]string
			Volumes           []struct {
				Type, Source, Target string
				RO                   bool `json:"read_only"`
			}
		}
		Volumes, Networks map[string]struct{ Name string }
	}
	if err := json.Unmarshal(data, &model); err != nil {
		return err
	}
	s := model.Services["job"]
	var obj composeDockerObject
	obj.Name, obj.ID, obj.Image = "/"+s.Container, digestBytes([]byte(s.Container)), s.Image
	obj.Config.Labels = s.Labels
	obj.Config.Labels["com.docker.compose.project"] = args[2]
	obj.Config.Labels["com.docker.compose.service"] = "job"
	obj.Config.User, obj.Config.OpenStdin = "0:0", true
	obj.HostConfig.ReadonlyRootfs = true
	obj.HostConfig.NetworkMode = s.Network
	if len(s.Networks) > 0 {
		obj.HostConfig.NetworkMode = model.Networks[s.Networks[0]].Name
	}
	obj.Path, obj.Args = composeGuestBinary, s.Command
	obj.Action = s.Command[2]
	obj.State.Status = "created"
	for _, m := range s.Volumes {
		item := struct {
			Type, Name, Source, Destination string
			RW                              bool
		}{Type: m.Type, Source: m.Source, Destination: m.Target, RW: !m.RO}
		if m.Type == "volume" {
			item.Name = model.Volumes[m.Source].Name
		}
		obj.Mounts = append(obj.Mounts, item)
	}
	if err := saveJSON(f.home, "container.json", obj); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(f.home, "fixture-lost-container")); err == nil {
		return errors.New("fixture lost create acknowledgement")
	}
	return nil
}

func (f composeDockerFixture) launch(action string) error {
	trace, err := os.OpenFile(filepath.Join(f.home, "docker-trace"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintln(trace, "launch", action)
	_ = trace.Close()
	dir := filepath.Join(f.home, "fake-volume")
	if err := os.MkdirAll(filepath.Join(dir, ".runner"), 0700); err != nil {
		return err
	}
	private, err := os.MkdirTemp(filepath.Join(dir, ".runner"), "operation-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(private)
	g := composeGuestRun{dir: dir, in: filepath.Join(private, "in"), out: filepath.Join(private, "out"), action: action,
		chown: func(string, int) error { return nil }, process: func(ctx context.Context, cmd *exec.Cmd, dir, out, diagnostic string) (composeNativeStatus, error) {
			cmd.SysProcAttr.Credential = nil
			return captureComposeProcess(ctx, cmd, dir, out, diagnostic, func() error { return nil })
		},
	}
	for _, p := range []string{g.in, g.out} {
		if err := os.Mkdir(p, 0700); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	allowed := map[string]int64{"request.json": smallFileLimit, "approved.bundle": implementationByteLimit, "plugin.json": smallFileLimit,
		"skill.md": smallFileLimit, "skill-ui.yaml": smallFileLimit, "role.toml": smallFileLimit, "schema.json": smallFileLimit,
	}
	if err := readComposeArchive(ctx, os.Stdin, g.in, allowed); err != nil {
		return err
	}
	if err := readJSON(g.in, "request.json", &g.req); err != nil {
		return err
	}
	if action != "prepare" {
		if err := readJSON(g.private(), "state.json", &g.state); err != nil {
			return err
		}
	}
	switch action {
	case "prepare":
		err = f.prepareGuest(ctx, &g)
	case "turn":
		err = f.nativeGuest(ctx, &g)
	case "collect":
		err = g.collect(ctx)
	case "proof-collect":
		err = g.proofCollect(ctx)
	case "check", "proof-validate":
		err = g.check(ctx)
	default:
		err = fmt.Errorf("unknown fixture guest action %s", action)
	}
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(g.out)
	if err != nil {
		return err
	}
	files := map[string]composeTransferFile{}
	for _, entry := range entries {
		files[entry.Name()] = composeLocalFile(filepath.Join(g.out, entry.Name()))
	}
	return writeComposeArchive(ctx, os.Stdout, files)
}

func (f composeDockerFixture) prepareGuest(ctx context.Context, g *composeGuestRun) error {
	req := g.req.Job
	binding := req.jobBinding
	g.state.Owner = g.req.Owner
	g.state.Proof = g.req.Proof
	if g.req.Version == 1 {
		binding.Commit = g.req.Proof.Revision
	}
	if err := g.importBundle(ctx, binding, req.Implementation); err != nil {
		return err
	}
	if g.req.Version == 1 {
		if err := g.save(); err != nil {
			return err
		}
		return saveJSON(g.out, "prepared.json", preparedResult{g.req.Proof.ProofID, binding.Commit, g.checkout(), true, true})
	}
	entry, err := composeSpecEntry(ctx, g.checkout(), binding, binding.Commit)
	if err != nil {
		return err
	}
	g.state.SpecEntry = entry
	g.state.Prepared = jobPrepared{jobObservation: jobObservation{binding, g.checkout(), true, true, true},
		Independent: true, PrivateState: true, Skill: *req.Skill, Codex: composeDiscoveryVersion}
	if req.Implementation == nil {
		if err := g.save(); err != nil {
			return err
		}
		return saveJSON(g.out, "prepared.json", g.state.Prepared)
	}
	g.state.Implementation = &implementationPrepared{jobPrepared: g.state.Prepared, Mode: req.Mode, Attempt: req.Attempt,
		Context: implementationContext{jobContext: jobContext{"fixture-boundary", "fixture-checkout", "fixture-home", g.checkout(), "danger-full-access"},
			LogDir: filepath.Join(g.private(), "checks"), SkillResolved: true, Isolated: true, Role: req.Implementation.Role}}
	if err := g.save(); err != nil {
		return err
	}
	return saveJSON(g.out, "prepared.json", g.state.Implementation)
}

func (f composeDockerFixture) nativeGuest(ctx context.Context, g *composeGuestRun) error {
	req := g.req.Job
	if g.req.Version == 1 {
		if g.req.Proof.Mode == "resume" && g.req.Proof.SessionID != g.state.Session {
			return errors.New("fixture got wrong root")
		}
		if err := writeSyncedFile(filepath.Join(g.private(), g.req.Proof.Mode+".json"), []byte(`{"ok":true}`)); err != nil {
			return err
		}
		if err := writeSyncedFile(filepath.Join(g.out, "result.json"), []byte(`{"ok":true}`)); err != nil {
			return err
		}
	} else if req.Implementation == nil {
		skill, _ := jobInstruction(executionSkillDir+"/SKILL.md", false)
		result := jobResult{true, req.SpecSHA256, readinessMarker(skill)}
		g.state.Readiness = &result
		if err := saveJSON(g.out, "result.json", result); err != nil {
			return err
		}
	} else {
		value, err := os.ReadFile(filepath.Join(filepath.Dir(f.home), "fixture-candidate"))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(g.checkout(), "application.txt"), value, 0600); err != nil {
			return err
		}
		for _, args := range [][]string{{"add", "--", "application.txt"}, {"commit", "-qm", "fixture candidate"}} {
			if _, err := composeGitOutput(ctx, g.checkout(), args...); err != nil {
				return err
			}
		}
		head, err := composeGitOutput(ctx, g.checkout(), "rev-parse", "--verify", "HEAD")
		if err != nil {
			return err
		}
		result := strings.TrimSpace(head)
		fault, _ := os.ReadFile(filepath.Join(filepath.Dir(f.home), "fixture-fault"))
		switch string(fault) {
		case "wrong-oid":
			result = strings.Repeat("b", len(result))
		case "ignored":
			if err := os.WriteFile(filepath.Join(g.checkout(), "new.ignored"), nil, 0600); err != nil {
				return err
			}
		case "dirty":
			if err := os.WriteFile(filepath.Join(g.checkout(), "application.txt"), []byte("uncommitted"), 0600); err != nil {
				return err
			}
		case "spec-mode":
			if err := os.Chmod(filepath.Join(g.checkout(), req.SpecPath), 0755); err != nil {
				return err
			}
			for _, args := range [][]string{{"add", "--", req.SpecPath}, {"commit", "-qm", "change spec mode"}} {
				if _, err := composeGitOutput(ctx, g.checkout(), args...); err != nil {
					return err
				}
			}
			head, err := composeGitOutput(ctx, g.checkout(), "rev-parse", "--verify", "HEAD")
			if err != nil {
				return err
			}
			result = strings.TrimSpace(head)
		}
		if err := saveJSON(g.out, "result.json", implementationResult{Candidate: &result}); err != nil {
			return err
		}
	}
	g.state.Session = fixtureID
	if err := g.save(); err != nil {
		return err
	}
	events := fmt.Sprintf("{\"type\":\"thread.started\",\"thread_id\":%q}\n{\"type\":\"turn.started\"}\n{\"type\":\"turn.completed\"}\n", fixtureID)
	if err := writeSyncedFile(filepath.Join(g.out, "stdout"), []byte(events)); err != nil {
		return err
	}
	if err := writeSyncedFile(filepath.Join(g.out, "stderr"), nil); err != nil {
		return err
	}
	exit, ms := 0, int64(1)
	switch {
	case g.req.Version == 1:
	case req.Implementation != nil:
		if err := saveJSON(g.out, "turn.json", implementationTurn{implementationPrepared: *g.state.Implementation, Head: req.Commit, Root: fixtureID,
			NativeStatus: "exit", NativeExit: json.RawMessage("0"), ElapsedMS: &ms,
		}); err != nil {
			return err
		}
	default:
		if err := saveJSON(g.out, "turn.json", jobTurnEvidence{g.state.Prepared, &exit, &ms}); err != nil {
			return err
		}
	}
	return saveJSON(g.out, "native-status.json", composeNativeStatus{Status: "exit", Exit: &exit, Elapsed: ms})
}

func TestManagedComposeRejectsUnverifiedCandidates(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("host runtime fixture exercises Linux amd64 only")
	}
	for _, fault := range []string{"wrong-oid", "ignored", "dirty", "spec-mode"} {
		t.Run(fault, func(t *testing.T) {
			_, brief := managedPlanningFixture(t)
			a := approveImplementation(t, brief, 600, 0)
			write(t, filepath.Join(a.directory(), "fixture-candidate"), "final", 0600)
			write(t, filepath.Join(a.directory(), "fixture-fault"), fault, 0600)
			stdout, stderr, _ := callManagedCLI("job", "run", a.JobID, "--implement")
			var result jobOutcome
			if err := json.Unmarshal([]byte(stdout), &result); err != nil || result.Outcome != "ambiguous" || result.Candidate != "" ||
				result.BoundaryState != "quiescent_retained" {
				t.Fatalf("bad candidate disposition: %s %s %v", stdout, stderr, err)
			}
			dir := filepath.Join(a.directory(), "compose-owner")
			trace, err := os.ReadFile(filepath.Join(dir, "docker-trace"))
			if err != nil || strings.Contains(string(trace), "launch check") {
				t.Fatalf("checks launched for rejected candidate: %s %v", trace, err)
			}
			var owner composeOwner
			if err := readJSON(dir, composeJournal, &owner); err != nil {
				t.Fatal(err)
			}
			if owner.Volume.Name == "" || owner.Container.Name != "" || owner.Network.Name != "" || !owner.Permanent {
				t.Fatalf("potential unreturned work was not protected: %+v", owner)
			}
		})
	}
}

func TestManagedComposeReconcilesTransportAndFencesDelayedWork(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("host runtime fixture exercises Linux amd64 only")
	}
	for _, fault := range []string{"fixture-lost-container", "fixture-lost-start"} {
		t.Run(fault, func(t *testing.T) {
			base := canonicalTempDir(t)
			bin := filepath.Join(base, "bin")
			mkdir(t, bin)
			installManagedDockerStub(t, bin)
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			dir := filepath.Join(base, "setup-transport", "evidence")
			mkdir(t, dir)
			settings := managedTestSettings(filepath.Join(base, "auth"))
			e, close, err := lockComposeOwner(dir, "setup-transport", settings)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := lockComposeOwner(dir, "setup-transport", settings); err == nil {
				t.Fatal("duplicate owner lock accepted")
			}
			if err := e.bindDaemon(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := e.claim("prepare"); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(e.dir, fault), "fault", 0600)
			if err := e.run(t.Context(), "prepare", false, nil, io.Discard); err == nil {
				t.Fatal("lost transport reported success")
			}
			if err := e.claim("prepare"); err == nil {
				t.Fatal("delayed duplicate launch accepted")
			}
			close()
			e, close, err = lockComposeOwner(dir, "setup-transport", settings)
			if err != nil {
				t.Fatal(err)
			}
			defer close()
			write(t, filepath.Join(e.dir, "fixture-deny-remove"), "fault", 0600)
			if err := e.stop(t.Context(), true); err == nil {
				t.Fatal("unconfirmed removal acknowledged")
			}
			if !e.owner.Permanent || e.owner.Container.Name == "" || e.owner.Volume.Name == "" {
				t.Fatal("lost ownership after unconfirmed cleanup")
			}
			if err := e.claim("turn"); err == nil {
				t.Fatal("delayed turn bypassed permanent fence")
			}
			if err := os.Remove(filepath.Join(e.dir, "fixture-deny-remove")); err != nil {
				t.Fatal(err)
			}
			if err := e.stop(t.Context(), true); err != nil || e.owner.Volume.Name == "" {
				t.Fatalf("retain after loss: %+v %v", e.owner, err)
			}
			for range 2 {
				if err := e.stop(t.Context(), false); err != nil || e.owner.Volume.Name != "" {
					t.Fatalf("destroy after loss: %+v %v", e.owner, err)
				}
			}
		})
	}
}
