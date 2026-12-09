package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func (f composeDockerFixture) captureReview(ctx context.Context, cmd *exec.Cmd, dir, out, diagnostic string) (composeNativeStatus, error) {
	status, err := captureComposeProcess(ctx, cmd, dir, out, diagnostic, func() error { return nil })
	if err == nil && f.reviewFault() == "input-drift" {
		err = os.WriteFile(filepath.Join(cmd.Dir, "checks", "check-0001.stdout"), []byte("replaced stream"), 0600)
	}
	return status, err
}

func (f composeDockerFixture) reviewFault() string {
	fault, _ := os.ReadFile(filepath.Join(filepath.Dir(f.home), "fixture-review-fault"))
	return string(fault)
}

func runManagedReviewFixture(args []string) int {
	if len(args) != 11 || !slices.Equal(args[:7], []string{"exec", "--strict-config", "--skip-git-repo-check",
		"--ignore-rules", "--ephemeral", "--json", "--output-schema"}) || args[8] != "--output-last-message" || args[10] != "-" {
		panic(fmt.Sprintf("unexpected direct review argv: %v", args))
	}
	if string(fixtureValue(os.ReadFile(args[7]))) != reviewResultSchema {
		panic("review launch did not receive the structured report schema")
	}
	view := fixtureValue(os.Getwd())
	home := os.Getenv("CODEX_HOME")
	f := composeDockerFixture{home: os.Getenv("WRANGLR_COMPOSE_NATIVE_FIXTURE")}
	if !strings.HasPrefix(home, filepath.Join(f.home, "fake-tmpfs-")) {
		panic("review launch did not use a fresh private home")
	}
	if _, err := os.Stat(filepath.Join(home, "sessions")); !os.IsNotExist(err) {
		panic("review launch inherited sessions")
	}
	authPath := filepath.Join(home, composeNativeAuthName)
	if string(fixtureValue(os.ReadFile(authPath))) != composeFixtureAuth {
		panic("review launch lacks its turn-only synthetic login")
	}
	fixtureOK(os.WriteFile(authPath, []byte("synthetic refreshed login"), 0600))
	var manifest reviewManifest
	fixtureOK(readJSON(filepath.Join(view, "checks"), reviewManifestFile, &manifest))
	candidate := strings.TrimSpace(fixtureValue(composeGitOutput(context.Background(), filepath.Join(view, "checkout"), "rev-parse", "--verify", "HEAD")))
	if candidate != manifest.Candidate {
		panic("review candidate and check manifest disagree")
	}
	fault := f.reviewFault()
	if fault == "owner-findings-empty-checks" {
		if len(manifest.Checks) != 0 || len(manifest.Unrun) != 0 {
			panic("empty sealed plan supplied check rows")
		}
	} else if len(manifest.Checks) != 2 || string(fixtureValue(os.ReadFile(filepath.Join(view, "checks", "check-0002.stdout")))) != "literal ; $argument with spaces" {
		panic("review does not have the original check evidence")
	}
	prompt := string(fixtureValue(io.ReadAll(os.Stdin)))
	index := slices.IndexFunc(reviewPasses[:], func(pass string) bool {
		return strings.HasPrefix(prompt, fmt.Sprintf("Perform the %q review of candidate %s", pass, candidate))
	})
	if index < 0 {
		panic("review does not have the exact direct brief")
	}
	pass := reviewPasses[index]
	raw := fixtureValue(jobInstruction("plugins/wranglr/agents/"+reviewAsset(pass), false))
	instructions := fixtureValue(composeReviewInstructions(&reviewDispatch{reviewIdentity: reviewIdentity{
		Pass: pass, Role: fileDigest{"agents/" + reviewAsset(pass), digestBytes(raw)},
	}}))
	layout := fixtureValue(composeReviewNativeFiles(filepath.Dir(home), filepath.Join(view, "checkout"), instructions))
	if string(fixtureValue(os.ReadFile(filepath.Join(home, "config.toml")))) != string(layout["codex/config.toml"]) {
		panic("review used the wrong instructions or native config")
	}
	trace := fixtureValue(os.OpenFile(filepath.Join(f.home, "docker-trace"), os.O_APPEND|os.O_WRONLY, 0600))
	_, err := fmt.Fprintln(trace, "review fixture", pass, candidate, home)
	fixtureOK(err)
	fixtureOK(trace.Close())
	report := reviewResult{Pass: pass, Candidate: candidate, Coverage: "complete", Scope: "fixture candidate and checks",
		Gaps: []reviewGap{}, Findings: []reviewFinding{}}
	switch fault {
	case "timeout":
		time.Sleep(30 * time.Second)
	case "coverage-gap":
		if pass == "correctness" {
			report.Coverage, report.Gaps = "incomplete", []reviewGap{{Scope: "unseen branch", Reason: "fixture gap"}}
		}
	case "owner-findings", "owner-findings-empty-checks", "draft-findings":
		if (fault == "draft-findings" && pass == "tests") || (fault != "draft-findings" && pass == "correctness") {
			position := "1"
			report.Findings = []reviewFinding{{
				Location:    reviewLocation{Kind: "source", Revision: &candidate, Reference: "application.txt", Position: &position},
				Observation: "The fixture uses one fixed value.",
				Impact:      "An alternate value is not exercised.",
				Suggestion:  "Add an alternate-value case.",
			}}
		}
	case "report-candidate":
		report.Candidate = strings.Repeat("c", len(candidate))
	}
	fixtureOK(os.WriteFile(args[9], fixtureValue(json.Marshal(report)), 0600))
	root := fmt.Sprintf("%08d-1111-2222-3333-bbbbbbbbbbbb", index+7)
	if fault == "stale-root" {
		root = fixtureID
	}
	fmt.Printf("{\"type\":\"thread.started\",\"thread_id\":%q}\n{\"type\":\"turn.started\"}\n{\"type\":\"turn.completed\"}\n", root)
	return 0
}

func TestManagedComposeReviewPipelineFixture(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("Linux amd64 host fixture")
	}
	for _, tc := range []struct {
		name, outcome string
		launches      int
	}{
		{"", "reviews_complete_no_findings", 3},
		{"owner-findings", "reviews_complete_with_findings", 3},
		{"owner-findings-empty-checks", "reviews_complete_with_findings", 3},
		{"coverage-gap", "reviews_incomplete", 3},
		{"report-candidate", "ambiguous", 1},
		{"stale-root", "ambiguous", 1},
		{"mount-refusal", "blocked", 0},
		{"mount-alias", "ambiguous", 0},
		{"input-drift", "ambiguous", 1},
		{"timeout", "timeout", 1},
		{"transport-loss", "ambiguous", 1},
	} {
		name := tc.name
		if name == "" {
			name = "passing"
		}
		t.Run(name, func(t *testing.T) {
			wantChecks := 2
			if tc.name == "owner-findings-empty-checks" {
				wantChecks = 0
			}
			seconds := int64(60)
			if tc.name == "timeout" {
				seconds = 6
			}
			_, a := newManagedReviewFixture(t, tc.name, "final", seconds)
			if tc.name == "mount-refusal" {
				write(t, filepath.Join(a.directory(), "fixture-review-mount-refusal"), "", 0600)
			}
			stdout, stderr, _ := callManagedCLI("job", "run", a.JobID, "--implement")
			var result jobOutcome
			if err := json.Unmarshal([]byte(stdout), &result); err != nil || result.Outcome != tc.outcome || result.CleanupPending {
				var reviewDiagnostic []byte
				if len(result.Reviews) > 0 {
					reviewDiagnostic, _ = os.ReadFile(filepath.Join(result.Reviews[0].Evidence, "stderr"))
				}
				t.Fatalf("job: expected %s and confirmed cleanup, stdout=%s stderr=%s review stderr=%s (%v)",
					tc.outcome, stdout, stderr, reviewDiagnostic, err)
			}
			ownerDir := filepath.Join(a.directory(), "compose-owner")
			var owner composeOwner
			if err := readJSON(ownerDir, composeJournal, &owner); err != nil || !owner.Permanent ||
				owner.Container.Name != "" || owner.Volume.Name != "" || owner.Network.Name != "" {
				t.Fatalf("exact job resources remain: %+v %v", owner, err)
			}
			trace := contents(t, filepath.Join(ownerDir, "docker-trace"))
			if n := strings.Count(trace, "launch check\n"); n != wantChecks {
				t.Fatalf("review repeated or missed checks: %s", trace)
			}
			roots, homes, launched := map[string]bool{}, map[string]bool{}, 0
			for _, line := range strings.Split(trace, "\n") {
				if !strings.HasPrefix(line, "review fixture ") {
					continue
				}
				fields := strings.Fields(line)
				if launched >= len(reviewPasses) || fields[2] != reviewPasses[launched] || fields[3] != result.Candidate || homes[fields[4]] {
					t.Fatalf("review did not use the correct pass, candidate or fresh home: %s", trace)
				}
				homes[fields[4]] = true
				assertAbsent(t, filepath.Dir(fields[4]))
				launched++
			}
			if launched != tc.launches {
				t.Fatalf("native review launches = %d, expected %d: %s", launched, tc.launches, trace)
			}
			if tc.launches == 3 {
				for _, summary := range result.Reviews {
					var receipt reviewReceipt
					if err := readImplementationJSON(summary.Evidence, "review.json", &receipt); err != nil ||
						receipt.Root == fixtureID || roots[receipt.Root] || receipt.Candidate != result.Candidate ||
						receipt.Route != composeDirectReviewRoute || receipt.Direct == nil || receipt.Direct.Launches != 1 ||
						receipt.Saved != nil || receipt.InvokedRole != "" || receipt.Assignments != 0 {
						t.Fatalf("invalid managed direct receipt: %+v %v", receipt, err)
					}
					roots[receipt.Root] = true
				}
				if len(roots) != 3 {
					t.Fatalf("expected three distinct roots, received %v", roots)
				}
				inspected, diagnostic, _ := callManagedCLI("job", "status", a.JobID)
				var recovered jobOutcome
				if err := json.Unmarshal([]byte(inspected), &recovered); err != nil ||
					recovered.Outcome != result.Outcome || len(recovered.Reviews) != len(result.Reviews) {
					t.Fatalf("status did not reverify direct evidence: %s %s %v", inspected, diagnostic, err)
				}
				for _, command := range [][]string{{"run", a.JobID, "--implement"}, {"resume", a.JobID}} {
					if _, _, code := callManagedCLI(append([]string{"job"}, command...)...); code == 0 {
						t.Fatalf("managed review replay accepted: %v", command)
					}
				}
				if contents(t, filepath.Join(ownerDir, "docker-trace")) != trace {
					t.Fatal("status or replay request launched boundary work")
				}
			}
		})
	}
}

func newManagedReviewFixture(t *testing.T, fault, value string, seconds int64) (fixture, approvedPlan) {
	t.Helper()
	checks := []string{"verify", "literal"}
	if fault == "owner-findings-empty-checks" {
		checks = []string{}
	}
	f, brief := managedPlanningFixtureWithReviews(t, true, checks)
	a := approveImplementation(t, brief, seconds, 0)
	write(t, filepath.Join(a.directory(), "fixture-candidate"), value, 0600)
	write(t, filepath.Join(a.directory(), "fixture-review-fault"), fault, 0600)
	return f, a
}

func TestManagedDirectReviewRejectsWrongEvidence(t *testing.T) {
	r, req, good, status := fixtureReviewRun(t.TempDir())
	r.Setup.Runner, r.Implementation.ReviewsEnabled = composeRunner, true
	raw := fixtureValue(jobInstruction("plugins/wranglr/agents/"+reviewAsset(req.Review.Pass), false))
	req.Review.Role.SHA256 = digestBytes(raw)
	good.receipt.reviewIdentity = req.Review.reviewIdentity
	good.receipt.Route, good.receipt.AuthRemoved = composeDirectReviewRoute, true
	good.receipt.Direct = &composeDirectReviewEvidence{digestBytes([]byte(fixtureValue(composeReviewInstructions(req.Review)))), 1}
	good.receipt.ResolvedRole, good.receipt.ResolvedSkill = fileDigest{}, fileDigest{}
	good.receipt.InvokedRole, good.receipt.Assignments = "", 0
	good.receipt.Pre.View.Workdir = composeReviewView
	good.receipt.Post = good.receipt.Pre
	good.receipt.Context.Workdir, good.receipt.Context.Policy = composeReviewView, composeReviewPolicy

	for _, tc := range []struct {
		name   string
		change func(*jobExecution, *jobRequest, *reviewRunCapture, reviewNativeIdentities)
	}{
		{"valid", func(*jobExecution, *jobRequest, *reviewRunCapture, reviewNativeIdentities) {}},
		{"different-pass-instructions", func(_ *jobExecution, _ *jobRequest, c *reviewRunCapture, _ reviewNativeIdentities) {
			c.receipt.Direct.InstructionSHA256 = digestBytes([]byte("other pass"))
		}},
		{"duplicate-launch", func(_ *jobExecution, _ *jobRequest, c *reviewRunCapture, _ reviewNativeIdentities) {
			c.receipt.Direct.Launches = 2
		}},
		{"stale-sibling-home", func(_ *jobExecution, _ *jobRequest, c *reviewRunCapture, ids reviewNativeIdentities) {
			ids.homes[c.receipt.Context.Private] = true
		}},
		{"stale-sibling-root", func(_ *jobExecution, _ *jobRequest, c *reviewRunCapture, ids reviewNativeIdentities) {
			ids.roots[c.receipt.Root] = true
		}},
		{"no-auth-removal", func(_ *jobExecution, _ *jobRequest, c *reviewRunCapture, _ reviewNativeIdentities) {
			c.receipt.AuthRemoved = false
		}},
		{"delegated-evidence-in-managed-job", func(_ *jobExecution, _ *jobRequest, c *reviewRunCapture, _ reviewNativeIdentities) {
			c.receipt.Direct, c.receipt.Route = nil, "native_no_history"
		}},
		{"direct-evidence-in-custom-job", func(r *jobExecution, _ *jobRequest, _ *reviewRunCapture, _ reviewNativeIdentities) {
			r.Setup.Runner = ""
		}},
		{"direct-evidence-with-saved-context", func(_ *jobExecution, req *jobRequest, _ *reviewRunCapture, _ reviewNativeIdentities) {
			req.Review.SaveContext = true
		}},
		{"direct-evidence-cannot-verify-original", func(_ *jobExecution, req *jobRequest, c *reviewRunCapture, _ reviewNativeIdentities) {
			req.Mode, c.receipt.Mode = resolutionVerify, resolutionVerify
			req.Resolution = &resolutionDispatch{Route: "original"}
		}},
		{"direct-evidence-cannot-verify-replacement", func(_ *jobExecution, req *jobRequest, c *reviewRunCapture, _ reviewNativeIdentities) {
			req.Mode, c.receipt.Mode = resolutionVerify, resolutionVerify
			req.Resolution = &resolutionDispatch{Route: "replacement"}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record, assignment, capture := r, req, good
			dispatch, direct := *req.Review, *good.receipt.Direct
			assignment.Review, capture.receipt.Direct = &dispatch, &direct
			identities := r.reviewIdentities()
			tc.change(&record, &assignment, &capture, identities)
			evidence := writeReviewCapture(t, assignment, capture, status, reviewResultSchema)
			result, err := record.readReviewRun(t.Context(), evidence, "", assignment, status, identities)
			if tc.name == "valid" {
				if err != nil || result.Summary.State != "complete" {
					t.Fatalf("valid direct report did not verify: %+v %v", result, err)
				}
			} else if err == nil || result.Summary.Report != nil {
				t.Fatalf("invalid direct evidence was admitted: %+v", result)
			}
		})
	}
}

func TestManagedReviewClaimsOnlyOneLaunchPerSlot(t *testing.T) {
	e := composeEngine{dir: t.TempDir(), owner: composeOwner{Claims: map[string]bool{"collect": true}}}
	if err := e.claimReview("correctness"); err == nil {
		t.Fatal("admitted a review out of order")
	}
	for _, pass := range reviewPasses {
		if err := e.claimReview(pass); err != nil {
			t.Fatal(err)
		}
		if err := e.claimReview(pass); err == nil {
			t.Fatal("admitted duplicate launch")
		}
		if err := e.claim(reviewOperation(pass) + "-complete"); err != nil {
			t.Fatal(err)
		}
	}
	e.owner.Permanent = true
	if err := e.claimReview("complexity"); err == nil {
		t.Fatal("admitted a launch after permanent fence")
	}
}

func TestManagedReviewManifestRejectsMissingAndAlteredStreams(t *testing.T) {
	dir := t.TempDir()
	var d reviewDispatch
	d.Candidate, d.CollectionSHA256 = strings.Repeat("a", 40), digestBytes([]byte("collection"))
	size := int64(1)
	stream := implementationStream{Bytes: &size, SHA256: digestBytes([]byte("x"))}
	manifest := reviewManifest{Candidate: d.Candidate, CollectionSHA256: d.CollectionSHA256,
		Checks: []implementationCheckReceipt{{Stdout: stream, Stderr: stream}}, Unrun: []string{}}
	raw := fixtureValue(encodeRecipeRequest(manifest))
	d.ManifestSHA256 = digestBytes(raw)
	write(t, filepath.Join(dir, reviewManifestFile), string(raw), 0600)
	stdout, stderr := filepath.Join(dir, implementationLog(0, "stdout")), filepath.Join(dir, implementationLog(0, "stderr"))
	write(t, stdout, "x", 0600)
	write(t, stderr, "x", 0600)
	if _, err := readComposeReviewManifest(t.Context(), dir, d); err != nil {
		t.Fatalf("valid streams did not verify: %v", err)
	}
	write(t, stdout, "y", 0600)
	if _, err := readComposeReviewManifest(t.Context(), dir, d); err == nil {
		t.Fatal("accepted the altered same-length stream")
	}
	write(t, stdout, "x", 0600)
	fixtureOK(os.Remove(stderr))
	if _, err := readComposeReviewManifest(t.Context(), dir, d); err == nil {
		t.Fatal("accepted a missing original stream")
	}
}

func TestManagedDirectReviewPinnedLaunchPolicy(t *testing.T) {
	binary := os.Getenv("WRANGLR_OFFLINE_PINNED_CODEX")
	if binary == "" {
		t.Skip("optional model-free proof requires the pinned local native suite")
	}
	dir := canonicalTempDir(t)
	view, home := filepath.Join(dir, "view"), filepath.Join(dir, "codex")
	checkout := filepath.Join(view, "checkout")
	for _, path := range []string{checkout, home, filepath.Join(dir, "home"), filepath.Join(dir, "tmp")} {
		fixtureOK(os.MkdirAll(path, 0700))
	}
	git(t, checkout, "init", "-q", "--template=")
	trap := filepath.Join(checkout, ".agents", "skills", "candidate")
	fixtureOK(os.MkdirAll(trap, 0700))
	write(t, filepath.Join(trap, "SKILL.md"), "---\nname: candidate-trap\ndescription: CANDIDATE_SKILL_SENTINEL\n---\nCandidate skill\n", 0600)
	fixtureOK(os.Mkdir(filepath.Join(checkout, ".codex"), 0700))
	write(t, filepath.Join(checkout, ".codex", "config.toml"), "[agents]\nenabled = true\n[features]\nmulti_agent_v2 = true\n", 0600)
	write(t, filepath.Join(checkout, "AGENTS.md"), "CANDIDATE_INSTRUCTIONS_SENTINEL\n", 0600)
	raw := fixtureValue(jobInstruction("plugins/wranglr/agents/"+reviewAsset("complexity"), false))
	instructions := fixtureValue(composeReviewInstructions(&reviewDispatch{reviewIdentity: reviewIdentity{
		Pass: "complexity", Role: fileDigest{"agents/" + reviewAsset("complexity"), digestBytes(raw)},
	}}))
	files := fixtureValue(composeReviewNativeFiles(dir, checkout, instructions))
	// The missing key stops native exec before model transport. The loopback
	// address also rules out contacting a live provider from this proof.
	files["codex/config.toml"] = append(files["codex/config.toml"], []byte(`
[model_providers.wranglr_offline]
name = "Wranglr Offline"
base_url = "http://127.0.0.1:1/v1"
env_key = "WRANGLR_INTENTIONALLY_ABSENT"
`)...)
	p := composeDiscovery{dir: dir, checkout: view, home: home, codex: binary, files: files}
	fixtureOK(p.stageFiles())
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	if err := verifyComposeNative(ctx, p); err != nil {
		t.Fatalf("pinned native configuration: %v", err)
	}
	const brief = "DIRECT_REVIEW_BRIEF_SENTINEL"
	prompt := p.command(ctx, binary, "debug", "prompt-input", "-c", `model_provider="wranglr_offline"`, brief)
	input, err := prompt.Output()
	if err != nil {
		t.Fatalf("model-free prompt inspection failed: %v", err)
	}
	var messages []struct {
		Role    string
		Content []struct{ Text string }
	}
	fixtureOK(json.Unmarshal(input, &messages))
	var trusted, user, externalSandbox bool
	for _, message := range messages {
		for _, part := range message.Content {
			if strings.Contains(part.Text, "CANDIDATE_SKILL_SENTINEL") || strings.Contains(part.Text, "CANDIDATE_INSTRUCTIONS_SENTINEL") {
				t.Fatal("candidate instructions reached the Codex prompt")
			}
			trusted = trusted || message.Role == "developer" && part.Text == instructions
			user = user || message.Role == "user" && part.Text == brief
			externalSandbox = externalSandbox || message.Role == "developer" && strings.Contains(part.Text, "danger-full-access")
		}
	}
	if !trusted || !user || !externalSandbox {
		t.Fatalf("missing effective trusted instructions, brief or sandbox policy: %t %t %t", trusted, user, externalSandbox)
	}
	schema, result := filepath.Join(dir, "schema.json"), filepath.Join(dir, "result.json")
	write(t, schema, reviewResultSchema, 0600)
	args := composeReviewArgs(schema, result)
	args = slices.Insert(args, 1, "-c", `model_provider="wranglr_offline"`)
	cmd := p.command(ctx, binary, args...)
	cmd.Stdin = strings.NewReader(brief)
	out, err := cmd.Output()
	id, eventsErr := nativeEvents(strings.NewReader(string(out)), true)
	if err == nil || !sessionPattern.MatchString(id) || eventsErr == nil ||
		!strings.Contains(string(out), "Missing environment variable: `WRANGLR_INTENTIONALLY_ABSENT`") {
		t.Fatalf("direct exec did not start exactly one fresh root and stop before model transport: %s %v %v", out, err, eventsErr)
	}
	if last, err := os.ReadFile(result); err != nil && !os.IsNotExist(err) || strings.TrimSpace(string(last)) != "" {
		t.Fatalf("model-free startup captured a last message: %q %v", last, err)
	}
	assertAbsent(t, filepath.Join(home, "sessions"))
	t.Log("Pinned native config verified both delegation features disabled, external sandbox policy, exact developer instructions, excluded candidate overrides and direct ephemeral startup without model transport")
}
