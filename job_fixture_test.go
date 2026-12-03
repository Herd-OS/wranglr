package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"
)

const fixtureJobCodex = "codex-cli 0.172.0"

func fakeJobRecipe(args []string) int {
	raw := fixtureValue(io.ReadAll(os.Stdin))
	var protocol struct{ Version int }
	fixtureOK(json.Unmarshal(raw, &protocol))
	if protocol.Version == 1 {
		if args[1] == "readiness" && filepath.Base(filepath.Dir(fixtureValue(os.Getwd()))) == jobAttemptDir {
			fakeJobReadiness(args[0])
		}
		return fakeRecipe(args, bytes.NewReader(raw))
	}
	if protocol.Version != 2 || len(args) != 3 || args[2] != "literal ; $(not-executed) and spaces" {
		panic("unexpected job recipe protocol or arguments")
	}
	var req jobRequest
	fixtureOK(decodeJobJSON(raw, &req))
	operationDir := req.EvidenceDir
	if req.Implementation != nil || req.Review != nil {
		operationDir = filepath.Join(req.EvidenceDir, fmt.Sprintf("implementation-%d", req.Attempt))
	} else if req.Attempt > 0 && args[1] != "stop" {
		operationDir = filepath.Join(req.EvidenceDir, fmt.Sprintf("attempt-%d", req.Attempt))
	}
	expectedPath := req.ArtifactDir == filepath.Join(operationDir, args[1])
	if args[1] == "turn" && req.Review != nil {
		expectedPath = req.ArtifactDir == filepath.Join(operationDir, reviewOperation(req.Review.Pass))
	}
	if args[1] == "stop" && req.Implementation != nil {
		expectedPath = operationDir == filepath.Dir(req.ArtifactDir) &&
			(filepath.Base(req.ArtifactDir) == "retain" || filepath.Base(req.ArtifactDir) == "recheck" || filepath.Base(req.ArtifactDir) == "terminal-retain")
	}
	if args[1] == "stop" && filepath.Base(req.ArtifactDir) == "stop" &&
		filepath.Dir(filepath.Dir(req.ArtifactDir)) == filepath.Join(req.EvidenceDir, jobPreservationDir) {
		expectedPath = true
	}
	if req.Resolution != nil {
		expectedPath = req.ArtifactDir == filepath.Join(operationDir, "resolution", req.Resolution.Claim)
	}
	if args[1] == "stop" && validJobStopName(filepath.Base(req.ArtifactDir)) {
		expectedPath = filepath.Dir(req.ArtifactDir) == req.EvidenceDir
	}
	if req.JobID == "" || !expectedPath ||
		!filepath.IsAbs(req.ArtifactDir) || !revisionPattern.MatchString(req.Commit) {
		panic("unexpected job request")
	}
	for _, key := range []string{"SSH_AUTH_SOCK", "CODEX_HOME", "GITHUB_TOKEN", "OPENAI_API_KEY", "GIT_DIR", "DOCKER_HOST"} {
		if _, ok := os.LookupEnv(key); ok {
			panic("job wrapper inherited " + key)
		}
	}
	cwd := fixtureValue(os.Getwd())
	if cwd != filepath.Join(req.EvidenceDir, "cookbook") {
		panic("job recipe did not run from the frozen cookbook")
	}
	if args[1] == "stop" {
		if string(fixtureValue(os.ReadFile("recipe files/stop settings"))) != "fixture stop input" {
			panic("stop lost its frozen relative input")
		}
	} else if string(fixtureValue(os.ReadFile("recipe files/prepare settings"))) != "fixture prepare input" {
		panic("job lost its frozen relative input")
	}
	f := fakeBoundary{base: args[0], req: req, behavior: fixtureJobBehavior()}
	f.dir = filepath.Join(f.base, "separate boundary", req.JobID)
	f.checkout = filepath.Join(f.dir, "boundary checkout")
	f.skill = filepath.Join(f.dir, "private Codex", "skills", "wranglr-execution")
	f.log(args[1], cwd)

	if req.Review != nil {
		return f.reviewTurn()
	}
	if req.Implementation != nil || req.Mode == "implementation_destroy" {
		return f.implementation(args[1])
	}
	if req.Attempt != 0 {
		return f.checkpoint(args[1])
	}

	switch args[1] {
	case "prepare":
		return f.prepare()
	case "turn":
		return f.turn()
	case "collect":
		return f.collect()
	case "stop":
		return f.stop()
	default:
		panic("unknown job operation")
	}
}

func fakeJobReadiness(base string) {
	var sealed approvedPlan
	fixtureOK(readJobJSON("../..", handoffFile, &sealed))
	if sealed.Repair != nil {
		var record repairRecord
		fixtureOK(readJobJSON(filepath.Join("../../..", sealed.Repair.OriginalJob), repairRecordFile, &record))
		reservation := record.Attempts[len(record.Attempts)-1]
		if reservation.Job != sealed.JobID || reservation.Claim != handoffDigest(sealed) {
			panic("linked job reached first cookbook launch without its exact durable claim")
		}
	}
	switch fixtureJobBehavior() {
	case "remove-staged-bundle":
		fixtureOK(os.Remove("../approved.bundle"))
	case "replace-staged-skill":
		fixtureOK(os.WriteFile("../codex/skills/wranglr-execution/SKILL.md", []byte("replacement"), 0600))
	case "replace-staged-recipe":
		fixtureOK(os.Chmod("recipe", 0600))
	case "edit-sealed-checkout-during-readiness":
		fixtureOK(os.WriteFile("../../checkout/readiness.ignored", nil, 0600))
	case "fail-prepare-intent":
		fixtureOK(os.Mkdir("../../execution.json", 0700))
	case "edit-live-during-readiness":
		recipe := string(fixtureValue(os.ReadFile(filepath.Join(base, "live-recipe"))))
		fixtureOK(os.WriteFile(recipe, []byte("#!/bin/sh\nexit 98\n"), 0700))
	}
}

func fixtureJobBehavior() string {
	return strings.TrimPrefix(string(fixtureValue(os.ReadFile("environment"))), "job:")
}

type fakeBoundary struct {
	base, dir, checkout, skill, behavior string
	req                                  jobRequest
}

func (f fakeBoundary) log(call, detail string) {
	file := fixtureValue(os.OpenFile(filepath.Join(f.base, "job-recipe.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600))
	fixtureOK(json.NewEncoder(file).Encode([]string{call, detail, f.req.JobID}))
	fixtureOK(file.Close())
}

func (f fakeBoundary) prepare() int {
	var execution jobExecution
	fixtureOK(readJSON(filepath.Dir(f.req.EvidenceDir), jobRecordFile, &execution))
	if execution.Stage != "prepare" || execution.Binding != f.req.jobBinding || !execution.CleanupPending {
		panic("prepare ran without a matching durable intent")
	}
	fixtureOK(os.Mkdir(f.dir, 0700))
	fixtureOK(os.WriteFile(filepath.Join(f.dir, "isolated-auth-placeholder"), nil, 0600))
	if f.behavior == "partial-prepare" {
		return 7
	}
	fixtureOK(os.Mkdir(f.checkout, 0700))
	fixtureOK(os.MkdirAll(filepath.Join(f.skill, "agents"), 0700))
	g := planningGit{dir: f.checkout}
	fixtureValue(g.output("init", "-q", "--template=", fmt.Sprintf("--object-format=%s", fixtureObjectFormat(f.req.Commit))))
	bundle := filepath.Join(f.dir, "transferred.bundle")
	copyFixtureFile(f.req.Bundle, bundle)
	ref := "refs/heads/" + f.req.Branch
	if got := fixtureValue(g.output("bundle", "list-heads", bundle)); got != f.req.Commit+" "+ref+"\n" {
		panic("unexpected bundle advertisements: " + got)
	}
	fixtureValue(g.output("bundle", "unbundle", bundle))
	fixtureValue(g.output("update-ref", ref, f.req.Commit))
	fixtureValue(g.output("symbolic-ref", "HEAD", ref))
	fixtureOK(os.MkdirAll(filepath.Join(f.checkout, ".git", "info"), 0700))
	fixtureOK(os.WriteFile(filepath.Join(f.checkout, ".git", "info", "attributes"), []byte(rawCheckoutAttributes), 0600))
	fixtureValue(g.output("read-tree", "--reset", "-u", f.req.Commit))
	if actual := string(fixtureValue(os.ReadFile(filepath.Join(f.checkout, f.req.SpecPath)))); actual != fixtureSpec {
		panic("prepared working file lost its exact bytes")
	}
	if _, err := os.Stat(filepath.Join(f.checkout, "advanced")); !errors.Is(err, os.ErrNotExist) {
		panic("bundle included a file that was committed after the approved base")
	}
	for _, path := range []string{"SKILL.md", "agents/openai.yaml"} {
		copyFixtureFile(filepath.Join(f.req.SkillDir, path), filepath.Join(f.skill, path))
	}
	if f.behavior == "missing-skill" {
		fixtureOK(os.Remove(filepath.Join(f.skill, "SKILL.md")))
	}
	p := f.prepared()
	switch f.behavior {
	case "wrong-prepare":
		p.Commit = strings.Repeat("0", len(p.Commit))
	case "wrong-prepare-parent":
		p.Parent = p.Commit
	case "wrong-prepare-job":
		p.JobID = "plan-other"
	case "old-version":
		p.Codex = "codex-cli 0.171.9"
	case "wrong-skill":
		p.Skill.Manifest = strings.Repeat("0", 64)
	case "ordinary-host":
		p.Independent = false
	}
	f.save("prepared.json", p)
	switch f.behavior {
	case "change-working-tree":
		fixtureOK(os.WriteFile(filepath.Join(f.checkout, "mutation.ignored"), []byte("edited between operations"), 0600))
	case "replace-staged-skill-after-prepare":
		fixtureOK(os.WriteFile(filepath.Join(f.req.SkillDir, "SKILL.md"), []byte("replacement after prepare"), 0600))
	case "fail-turn-intent":
		record := filepath.Join(filepath.Dir(f.req.EvidenceDir), jobRecordFile)
		backup := f.req.ArtifactDir
		if f.req.Implementation != nil {
			backup = f.dir
		}
		fixtureOK(os.Rename(record, filepath.Join(backup, "fixture-prepare-intent.json")))
		fixtureOK(os.Mkdir(record, 0700))
	case "live-edit":
		recipe := string(fixtureValue(os.ReadFile(filepath.Join(f.base, "live-recipe"))))
		installed := string(fixtureValue(os.ReadFile(filepath.Join(f.base, "live-skill"))))
		for _, path := range []string{recipe, filepath.Join(filepath.Dir(recipe), "environment"), installed} {
			fixtureOK(os.WriteFile(path, []byte("replacement after prepare"), 0700))
		}
	}
	return 0
}

func fixtureObjectFormat(commit string) string {
	if len(commit) == 64 {
		return "sha256"
	}
	return "sha1"
}

func (f fakeBoundary) turn() int {
	schema := filepath.Join(f.dir, "schema.json")
	copyFixtureFile(f.req.Schema, schema)
	prepared := f.prepared()
	if prepared.jobBinding != f.req.jobBinding || prepared.Checkout != f.req.Checkout ||
		!prepared.CleanIndex || !prepared.CleanWorktree || !reflect.DeepEqual(&prepared.Skill, f.req.Skill) ||
		prepared.Codex != f.req.Codex || f.req.Seconds <= 0 || f.req.Seconds > 180 {
		fmt.Fprintln(os.Stderr, "boundary recheck refused native start")
		return 8
	}
	skillFile := string(fixtureValue(os.ReadFile(filepath.Join(f.skill, "SKILL.md"))))
	const markerLine = "Readiness marker: "
	_, marker, _ := strings.Cut(skillFile, markerLine)
	marker = strings.Trim(strings.SplitN(marker, "\n", 2)[0], "`")
	schemaData := fixtureValue(os.ReadFile(schema))
	if marker == "" || strings.Contains(string(schemaData), marker) || strings.Contains(string(schemaData), f.req.SpecSHA256) {
		panic("fixture native result was supplied by the schema instead of the staged skill and checkout")
	}

	f.log("native-start", f.checkout)
	nativeStart := time.Now()
	fmt.Fprintln(os.Stderr, "fixture Codex diagnostics")
	if f.behavior == "malformed-event" {
		fmt.Println("{incomplete JSON")
	}
	root := fixtureID
	if f.behavior == "invalid-root" {
		root = "not-a-uuid"
	}
	fmt.Printf("{\"type\":\"thread.started\",\"thread_id\":%q}\n", root)
	if f.behavior == "duplicate-root" {
		fmt.Printf("{\"type\":\"thread.started\",\"thread_id\":%q}\n", root)
	}
	fmt.Println(`{"type":"turn.started"}`)
	switch f.behavior {
	case "timeout", "unreachable-timeout":
		fixtureOK(os.WriteFile(filepath.Join(f.dir, "detached-execution"), nil, 0600))
		time.Sleep(5 * time.Second)
	case "hold-native":
		fixtureOK(os.WriteFile(filepath.Join(f.dir, "detached-execution"), nil, 0600))
		f.awaitRelease("native")
		defer f.log("wrapper-returned", f.checkout)
	case "lost-transport":
		fixtureOK(os.WriteFile(filepath.Join(f.dir, "detached-execution"), nil, 0600))
		return 12
	case "live-edit":
		time.Sleep(1101 * time.Millisecond)
	}
	switch f.behavior {
	case "incomplete-events":
	case "failed-event":
		fmt.Println(`{"type":"turn.failed"}`)
	case "duplicate-turn":
		fmt.Println(`{"type":"turn.started"}`)
		fmt.Println(`{"type":"turn.completed"}`)
	case "duplicate-event-type":
		fmt.Println(`{"type":"turn.failed","type":"turn.completed"}`)
	case "uppercase-event-type":
		fmt.Println(`{"TYPE":"turn.completed"}`)
	default:
		fmt.Println(`{"type":"turn.completed"}`)
	}
	code, elapsed := 0, int64((time.Since(nativeStart)+time.Millisecond-1)/time.Millisecond)
	switch f.behavior {
	case "live-edit":
		elapsed = 1101
	case "nonzero":
		code = 7
	case "wrong-turn-observation":
		prepared.Checkout = "another checkout"
	case "over-time":
		elapsed = f.req.Seconds*1000 + 1
	case "impossible-time":
		elapsed = f.req.Seconds*1000 - 1
	}
	nativeExit := code
	if f.behavior == "native-exit-mismatch" {
		nativeExit = 7
	}
	f.save("turn.json", jobTurnEvidence{prepared, &nativeExit, &elapsed})
	result := jobResult{true, prepared.SpecSHA256, marker}
	if f.behavior == "wrong-result" {
		result.Marker = "wrong skill marker"
	}
	switch f.behavior {
	case "missing-result":
	case "open-result":
		fixtureOK(os.WriteFile(filepath.Join(f.req.ArtifactDir, "result.json"),
			[]byte(fmt.Sprintf(`{"ready":true,"spec_sha256":%q,"skill_marker":%q,"extra":true}`, result.SpecSHA256, result.Marker)), 0600))
	case "duplicate-result":
		fixtureOK(os.WriteFile(filepath.Join(f.req.ArtifactDir, "result.json"),
			[]byte(fmt.Sprintf(`{"ready":false,"ready":true,"spec_sha256":%q,"skill_marker":%q}`, result.SpecSHA256, result.Marker)), 0600))
	case "uppercase-result":
		fixtureOK(os.WriteFile(filepath.Join(f.req.ArtifactDir, "result.json"),
			[]byte(fmt.Sprintf(`{"READY":true,"SPEC_SHA256":%q,"SKILL_MARKER":%q}`, result.SpecSHA256, result.Marker)), 0600))
	default:
		fixtureOK(saveJSON(f.dir, "last-message.json", result))
		copyFixtureFile(filepath.Join(f.dir, "last-message.json"), filepath.Join(f.req.ArtifactDir, "result.json"))
	}
	if f.behavior == "edit-during-turn" {
		fixtureOK(os.WriteFile(filepath.Join(f.checkout, "mutation.ignored"), nil, 0600))
	}
	return code
}

func (f fakeBoundary) collect() int {
	result := jobCollected{jobObservation: f.observe()}
	fixtureOK(readJSON(f.dir, "last-message.json", &result.Result))
	switch f.behavior {
	case "wrong-collect":
		result.Checkout = "another checkout"
	case "wrong-collect-result":
		result.Result.Marker = "substituted"
	case "uppercase-collected-result":
		data := fixtureValue(json.Marshal(result))
		fixtureOK(os.WriteFile(filepath.Join(f.req.ArtifactDir, "collected.json"), bytes.Replace(data, []byte(`"ready"`), []byte(`"READY"`), 1), 0600))
		return 0
	}
	f.save("collected.json", result)
	return 0
}

func (f fakeBoundary) stop() int {
	switch f.behavior {
	case "lost-transport", "unreachable-timeout":
		return 10
	case "not-quiescent":
		f.save("stopped.json", jobStopped{f.req.JobID, false, true})
		return 0
	case "resources-not-removed":
		f.save("stopped.json", jobStopped{f.req.JobID, true, false})
		return 0
	case "hold-stop":
		if _, err := os.Stat(filepath.Join(f.base, "hold-stop-"+f.req.JobID)); err == nil {
			f.awaitRelease("stop")
		}
	case "fail-turn-intent":
		record := filepath.Join(filepath.Dir(f.req.EvidenceDir), jobRecordFile)
		fixtureOK(os.Remove(record))
		fixtureOK(os.Rename(filepath.Join(f.req.EvidenceDir, "prepare", "fixture-prepare-intent.json"), record))
	}
	fixtureOK(os.RemoveAll(f.dir))
	if _, err := os.Stat(f.dir); !errors.Is(err, os.ErrNotExist) {
		panic("fixture cannot observe resource removal")
	}
	id := f.req.JobID
	if f.behavior == "wrong-stop" {
		id = "plan-unrelated"
	}
	f.save("stopped.json", map[string]any{"job_id": id, "quiescent": true, "job_resources_removed": true})
	return 0
}

func (f fakeBoundary) awaitRelease(step string) {
	fixtureOK(os.WriteFile(filepath.Join(f.base, step+"-entered-"+f.req.JobID), nil, 0600))
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(f.base, "release-"+step+"-"+f.req.JobID)); err == nil {
			return
		}
	}
	panic("fixture barrier was never released")
}

func (f fakeBoundary) prepared() jobPrepared {
	manifest := fixtureValue(jobPackage.ReadFile("plugins/wranglr/.codex-plugin/plugin.json"))
	var plugin struct{ Name, Version string }
	fixtureOK(json.Unmarshal(manifest, &plugin))
	skill := jobSkill{Plugin: plugin.Name + "@wranglr-local", Version: plugin.Version, Name: "wranglr-execution", Manifest: digestBytes(manifest)}
	for _, path := range []string{"SKILL.md", "agents/openai.yaml"} {
		if data, err := os.ReadFile(filepath.Join(f.skill, path)); err == nil {
			skill.Files = append(skill.Files, fileDigest{path, digestBytes(data)})
		}
	}
	return jobPrepared{f.observe(), true, true, skill, fixtureJobCodex}
}

func (f fakeBoundary) observe() jobObservation {
	g := planningGit{dir: f.checkout}
	head := fixtureValue(g.output("symbolic-ref", "--no-recurse", "HEAD"))
	branch := strings.TrimPrefix(strings.TrimSuffix(head, "\n"), "refs/heads/")
	commit := strings.TrimSuffix(fixtureValue(g.output("rev-parse", "HEAD")), "\n")
	parent := strings.TrimSuffix(fixtureValue(g.output("show", "--format=%P", "-s", "HEAD")), "\n")
	blob := fixtureValue(g.output("cat-file", "blob", "HEAD:"+f.req.SpecPath))
	_, direct := g.output("symbolic-ref", "-q", "--no-recurse", strings.TrimSuffix(head, "\n"))
	_, index := g.output("diff-index", "--cached", "--quiet", "HEAD", "--")
	status := fixtureValue(g.output("status", "--porcelain", "--untracked-files=all", "--ignored"))
	return jobObservation{jobBinding{f.req.JobID, branch, commit, parent, f.req.SpecPath, digestBytes([]byte(blob))},
		f.checkout, gitExited(direct, 1), index == nil, status == ""}
}

func (f fakeBoundary) save(name string, value any) {
	fixtureOK(saveJSON(f.req.ArtifactDir, name, value))
}

func copyFixtureFile(from, to string) {
	fixtureOK(os.WriteFile(to, fixtureValue(os.ReadFile(from)), 0600))
}

func fixtureValue[T any](data T, err error) T {
	fixtureOK(err)
	return data
}

func fixtureOK(err error) {
	if err != nil {
		panic(err)
	}
}
