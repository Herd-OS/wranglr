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
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

const terminalPostflightDiagnostic = "{\"diagnostic\":\"fixture nonzero last message\"}\n"

func (f composeDockerFixture) captureReview(ctx context.Context, cmd *exec.Cmd, dir, out, diagnostic string) (composeNativeStatus, error) {
	if f.reviewFault() == "terminal-launch-refusal" {
		trace, err := os.ReadFile(filepath.Join(f.home, "docker-trace"))
		if err != nil {
			return composeNativeStatus{}, err
		}
		if bytes.Contains(trace, []byte("review fixture complexity ")) {
			return composeNativeStatus{Status: "launch"}, nil
		}
	}
	status, err := captureComposeProcess(ctx, cmd, dir, out, diagnostic, func() error { return nil })
	if err == nil {
		switch f.reviewFault() {
		case "input-drift":
			err = os.WriteFile(filepath.Join(cmd.Dir, "checks", "check-0001.stdout"), []byte("replaced stream"), 0600)
		case "terminal-zero-postflight":
			trace, err := os.ReadFile(filepath.Join(f.home, "docker-trace"))
			if err != nil {
				return status, err
			}
			if status.Status == "exit" && status.Exit != nil && *status.Exit == 0 && bytes.Contains(trace, []byte("review fixture correctness ")) {
				err = os.WriteFile(filepath.Join(cmd.Dir, "checks", "check-0001.stdout"), []byte("replaced stream"), 0600)
				if err != nil {
					return status, err
				}
			}
		case "terminal-nonzero-postflight":
			if status.Status == "exit" && status.Exit != nil && *status.Exit == 7 {
				err = os.WriteFile(filepath.Join(cmd.Dir, "checks", "check-0001.stdout"), []byte("replaced stream"), 0600)
			}
		case "terminal-signal", "terminal-timeout":
			trace, err := os.ReadFile(filepath.Join(f.home, "docker-trace"))
			if err != nil {
				return status, err
			}
			if bytes.Contains(trace, []byte("review fixture correctness ")) {
				status.Status, status.Exit = "signal", nil
				if f.reviewFault() == "terminal-timeout" {
					// Inject the supervisor outcome with its measured process
					// elapsed time, without waiting out the host reservation.
					status.Status = "timeout"
				}
			}
		case "native-interrupted":
			status.Status, status.Exit = "canceled", nil
		}
	}
	return status, err
}

func (f composeDockerFixture) reviewFault() string {
	base := filepath.Dir(f.home)
	if filepath.Base(filepath.Dir(filepath.Dir(base))) == "terminal-acceptance" {
		base = filepath.Dir(filepath.Dir(filepath.Dir(base)))
	}
	fault, _ := os.ReadFile(filepath.Join(base, "fixture-review-fault"))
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
	if staged, err := readSealedJob(filepath.Dir(f.home)); err == nil && staged.Stages != nil {
		if staged.successor {
			if data, err := os.ReadFile(filepath.Join(staged.directory(), "fixture-corrected-review")); err == nil {
				fault = string(data)
			}
		}
		if !slices.Equal(reviewCheckNames(manifest), staged.RequiredChecks) || len(manifest.Unrun) != 0 {
			panic("staged manifest changed")
		}
		for n, c := range manifest.Checks {
			if c.Revision != candidate || !slices.Equal(c.Argv, staged.Stages.Focused[n].Argv) || string(c.Exit) != "0" {
				panic("staged review lost focused evidence")
			}
		}
	} else if strings.HasPrefix(fault, "rounds-readme-") {
		plan := fixtureValue(readSealedJob(filepath.Dir(f.home)))
		if !slices.Equal(reviewCheckNames(manifest), plan.RequiredChecks) || len(manifest.Unrun) != 0 {
			panic("README review lost its check selection")
		}
	} else if fault == "owner-findings-empty-checks" {
		if len(manifest.Checks) != 0 || len(manifest.Unrun) != 0 {
			panic("empty sealed plan supplied check rows")
		}
	} else if fault == "rounds-private-original" || fault == "rounds-private-final" {
		plan := fixtureValue(readSealedJob(filepath.Dir(f.home)))
		if slices.Equal(plan.RequiredChecks, []string{"check-cli"}) {
			if !slices.Equal(reviewCheckNames(manifest), plan.RequiredChecks) || !slices.Equal(manifest.Checks[0].Argv, repairCheckPlan[3].Argv) || manifest.Checks[0].Revision != candidate || string(manifest.Checks[0].Exit) != "0" {
				panic("bounded application review lost the checked candidate")
			}
		} else if !slices.Equal(reviewCheckNames(manifest), repairCheckNames) || !matchesSimulatedCheck(
			string(fixtureValue(os.ReadFile(filepath.Join(view, "checks", "check-0002.stdout")))), repairCheckPlan[1].Argv, candidate) {
			panic("private repair review lost ordered check evidence at the candidate")
		}
	} else if fault == "validation-repair" || fault == "validation-repair-findings" {
		if !slices.Equal(reviewCheckNames(manifest), repairCheckNames) {
			panic("repaired review lost check order")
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
	tracePath := filepath.Join(f.home, "docker-trace")
	previous := string(fixtureValue(os.ReadFile(tracePath)))
	ordinal := strings.Count(previous, "review fixture "+pass+" ") + 1
	trace := fixtureValue(os.OpenFile(tracePath, os.O_APPEND|os.O_WRONLY, 0600))
	_, err := fmt.Fprintln(trace, "review fixture", pass, candidate, home)
	fixtureOK(err)
	fixtureOK(trace.Close())
	report := reviewResult{Pass: pass, Candidate: candidate, Coverage: "complete", Scope: "fixture candidate and checks",
		Gaps: []reviewGap{}, Findings: []reviewFinding{}}
	if strings.HasPrefix(fault, "rounds-") {
		fixtureRoundReport(&report, fault, prompt, filepath.Dir(f.home))
	}
	switch fault {
	case "terminal-blocker", "terminal-report-save", "terminal-nonzero-report-save", "terminal-empty-attach", "terminal-report-read", "terminal-attach-loss", "terminal-partial-attach", "terminal-clear-loss":
		if pass == "correctness" {
			if _, err := os.Stat(filepath.Join(view, "checkout", "debug.txt")); err == nil {
				report.Findings = []reviewFinding{{reviewLocation{"source", &candidate, "debug.txt", new("1")}, "The correction includes debug.txt.", "This violates the explicit exclusion in the fixture spec.", "Remove the debug file."}}
			}
		}
	case "timeout":
		time.Sleep(30 * time.Second)
	case "coverage-gap", "terminal-save-check", "terminal-incomplete-root":
		if pass == "correctness" {
			report.Coverage, report.Gaps = "incomplete", []reviewGap{{Scope: "unseen branch", Reason: "fixture gap"}}
		}
	case "owner-findings", "owner-findings-empty-checks", "draft-findings", "automatic-draft-findings":
		draft := fault == "draft-findings" || fault == "automatic-draft-findings"
		if (draft && pass == "tests") || (!draft && pass == "correctness") {
			source, observation := "application.txt", "The fixture uses one fixed value."
			if fault == "automatic-draft-findings" {
				source, observation = "fixture-behavior.sh", "The accepted alternate input has no regression assertion."
			}
			position := "1"
			report.Findings = []reviewFinding{{
				Location:    reviewLocation{Kind: "source", Revision: &candidate, Reference: source, Position: &position},
				Observation: observation,
				Impact:      "An alternate value is not exercised.",
				Suggestion:  "Add an alternate-value case.",
			}}
		}
	case "validation-repair-findings":
		if pass == "tests" {
			report.Findings = []reviewFinding{{
				Location:    reviewLocation{Kind: "source", Revision: &candidate, Reference: "scripts/check-cli-offline", Position: new("1")},
				Observation: "The fixture omits an alternate setup case.",
				Impact:      "A regression in alternate setup would be missed.",
				Suggestion:  "Cover alternate setup.",
			}}
		}
	case "report-candidate":
		report.Candidate = strings.Repeat("c", len(candidate))
	case "nonblocking-findings":
		if pass != "complexity" {
			report.Findings = []reviewFinding{{
				Location:    reviewLocation{Kind: "source", Revision: &candidate, Reference: "application.txt", Position: new("1")},
				Observation: "Private optional observation", Impact: "Private optional impact", Suggestion: "Private optional suggestion",
			}}
			if pass == "tests" {
				note := report.Findings[0]
				note.Observation = "Private dismissed observation"
				report.Findings = append(report.Findings, note)
			}
		}
	case "draft-findings-limit":
		if pass == "tests" {
			for _, input := range []string{"alternate", "empty", "uppercase", "whitespace"} {
				report.Findings = append(report.Findings, reviewFinding{
					Location:    reviewLocation{Kind: "source", Revision: &candidate, Reference: "application.txt", Position: new("1")},
					Observation: fmt.Sprintf("The %s input is not covered.", input),
					Impact:      fmt.Sprintf("A regression for the %s input would go undetected.", input),
					Suggestion:  fmt.Sprintf("Add a regression case for the %s input.", input),
				})
			}
		}
	case "continuation-nonblocking":
		if pass == "tests" {
			report.Findings = []reviewFinding{{
				Location:    reviewLocation{Kind: "source", Revision: &candidate, Reference: "alternate-test.txt", Position: new("1")},
				Observation: "The new assertion could have a more descriptive name.",
				Impact:      "A clearer name would improve readability.",
				Suggestion:  "Consider renaming the assertion.",
			}}
		}
	case "recover-report", "repeat-class", "exhausted-rejection", "missing-capture", "tampered-capture", "tampered-receipt", "cleanup-uncertain", "reused-retry-root", "retry-verdict-drift", "truncated-transfer", "native-interrupted":
		invalid := "checks/manifest.json"
		if fault == "repeat-class" && ordinal == 3 {
			invalid = "outside check with a different name"
		}
		if ordinal == 1 && pass != "correctness" || fault == "repeat-class" && ordinal == 3 {
			position, line := "", "2"
			report.Findings = []reviewFinding{
				{reviewLocation{"check", &candidate, invalid, &position}, "Unverified named check.", "Fixture impact.", "Fixture suggestion."},
				{reviewLocation{"source", &candidate, "application.txt", &line}, "Rejected-only observation.", "Fixture impact.", "Fixture suggestion."},
			}
		}
		if fault == "repeat-class" && ordinal == 2 {
			report.Candidate = "wrong candidate in the report only"
		}
		if ordinal > 1 {
			expected := "invalid_check_reference"
			if fault == "repeat-class" && ordinal == 3 {
				expected = "invalid_candidate"
			}
			if !strings.Contains(prompt, "preceding report with "+expected) || !strings.Contains(prompt, `["verify" "literal"]`) ||
				strings.Contains(prompt, "Rejected-only observation") {
				panic("retry did not receive exact bounded feedback and a fresh scope")
			}
		}
		if fault == "recover-report" && pass == "tests" && ordinal == 2 {
			source := string(fixtureValue(os.ReadFile(filepath.Join(view, "checkout", "stream-test.txt"))))
			if !strings.Contains(source, "copy(stdout)\ncopy(stdout)") || strings.Contains(source, "copy(stderr)") {
				panic("fresh tests reviewer did not observe the dual-stream fixture defect")
			}
			line := "2"
			report.Scope = "Inspected both output streams in source and the named runner receipts. Lead's separate Doctor check is outside this review view."
			report.Findings = []reviewFinding{{reviewLocation{"source", &candidate, "stream-test.txt", &line},
				"The fixture copies stdout twice and omits stderr.", "The stderr path can regress without detection.", "Exercise each stream independently."}}
		}
	}
	switch {
	case pass == "correctness" && fault == "terminal-timeout":
		fixtureOK(os.WriteFile(args[9], bytes.Repeat([]byte{'x'}, smallFileLimit+1), 0600))
	case pass == "correctness" && fault == "terminal-signal":
		fixtureOK(os.Mkdir(args[9], 0700))
	case pass == "correctness" && fault == "terminal-nonzero":
		fmt.Fprintln(os.Stderr, "fixture native failure")
		return 7
	case pass == "correctness" && fault == "terminal-zero-postflight":
		fixtureOK(os.WriteFile(args[9], []byte(terminalPostflightDiagnostic), 0600))
	case pass == "correctness" && fault == "terminal-nonzero-report-save":
		fixtureOK(os.WriteFile(args[9], fixtureValue(json.Marshal(report)), 0600))
		fmt.Fprintln(os.Stderr, "fixture native failure")
		return 7
	case pass == "correctness" && fault == "terminal-nonzero-postflight":
		fixtureOK(os.WriteFile(args[9], []byte(terminalPostflightDiagnostic), 0600))
		fmt.Fprintln(os.Stderr, "fixture native failure")
		return 7
	case pass == "correctness" && fault == "terminal-empty-report":
		fixtureOK(os.WriteFile(args[9], nil, 0600))
	case pass == "correctness" && fault == "terminal-malformed-report":
		fixtureOK(os.WriteFile(args[9], []byte("{"), 0600))
	case pass == "correctness" && fault == "terminal-oversized-report":
		raw := fixtureValue(json.Marshal(report))
		raw = append(raw, strings.Repeat(" ", smallFileLimit+1-len(raw))...)
		fixtureOK(os.WriteFile(args[9], raw, 0600))
	case pass == "correctness" && fault == "terminal-missing-report":
	case pass == "correctness" && fault == "terminal-nonregular-report":
		fixtureOK(os.Mkdir(args[9], 0700))
	default:
		fixtureOK(os.WriteFile(args[9], fixtureValue(json.Marshal(report)), 0600))
	}
	root := fmt.Sprintf("%08d-1111-2222-3333-bbbbbbbbbbbb", strings.Count(previous, "review fixture ")+7)
	if strings.Contains(f.home, "/terminal-acceptance/") {
		root = digestBytes([]byte(f.home + pass))[:8] + root[8:]
	}
	if fault == "terminal-first-reused-root" && pass == "correctness" {
		var prior terminalReviewerIdentity
		fixtureOK(readImplementationJSON(filepath.Join(filepath.Dir(f.home), "evidence", "review-complexity"), terminalReviewerIdentityFile, &prior))
		root = prior.Root
	}
	if reuse, ok := strings.CutPrefix(fault, "terminal-reuse-root:"); ok && pass == "correctness" {
		root = reuse
	}
	if fault == "stale-root" {

		root = fixtureID
	}
	if fault == "reused-retry-root" && ordinal == 2 {
		root = "00000007-1111-2222-3333-bbbbbbbbbbbb"
	}
	fmt.Printf("{\"type\":\"thread.started\",\"thread_id\":%q}\n{\"type\":\"turn.started\"}\n{\"type\":\"turn.completed\"}\n", root)
	return 0
}

func TestManagedComposeReviewPipelineFixture(t *testing.T) {
	requireLinuxAMD64ReviewFixture(t)
	const all = "complexity correctness tests"
	for _, tc := range []struct {
		name, outcome, launches string
	}{
		{"", "reviews_complete_no_findings", all},
		{"owner-findings", "reviews_complete_with_findings", all},
		{"owner-findings-empty-checks", "reviews_complete_with_findings", all},
		{"coverage-gap", "reviews_incomplete", all},
		{"recover-report", "reviews_complete_with_findings", "complexity complexity correctness tests tests"},
		{"repeat-class", "blocked", "complexity complexity complexity"},
		{"exhausted-rejection", "timeout", "complexity"},
		{"report-candidate", "blocked", "complexity complexity"},
		{"reused-retry-root", "ambiguous", "complexity complexity"},
		{"retry-verdict-drift", "ambiguous", "complexity"},
		{"next-pass-verdict-drift", "ambiguous", "complexity"},
		{"truncated-transfer", "ambiguous", "complexity"},
		{"native-interrupted", "interrupted", "complexity"},
		{"stale-root", "ambiguous", "complexity"},
		{"mount-refusal", "blocked", ""},
		{"mount-alias", "ambiguous", ""},
		{"input-drift", "ambiguous", "complexity"},
		{"timeout", "timeout", "complexity"},
		{"transport-loss", "ambiguous", "complexity"},
		{"missing-capture", "ambiguous", "complexity"},
		{"tampered-capture", "ambiguous", "complexity"},
		{"tampered-receipt", "ambiguous", "complexity"},
		{"cleanup-uncertain", "ambiguous", "complexity"},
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
			switch tc.name {
			case "timeout":
				seconds = 6
			case "exhausted-rejection":
				seconds = 3
			}
			f, a := newManagedReviewFixture(t, tc.name, "final", seconds)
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
			tracePath := filepath.Join(ownerDir, "docker-trace")
			trace := contents(t, tracePath)
			if strings.Count(trace, "launch check\n") != wantChecks || strings.Count(trace, "native turn\n") != 1 {
				t.Fatalf("review repeated or missed writer or checks: %s", trace)
			}
			var launches, phases []string
			homes := make(map[string]bool)
			for _, line := range strings.Split(trace, "\n") {
				if strings.HasPrefix(line, "launch review-") {
					phases = append(phases, strings.TrimPrefix(line, "launch "))
				}
				if !strings.HasPrefix(line, "review fixture ") {
					continue
				}
				fields := strings.Fields(line)
				if fields[3] != result.Candidate || homes[fields[4]] {
					t.Fatalf("review did not use the exact candidate or a fresh home: %s", trace)
				}
				launches = append(launches, fields[2])
				homes[fields[4]] = true
				assertAbsent(t, filepath.Dir(fields[4]))
			}
			if !slices.Equal(launches, strings.Fields(tc.launches)) {
				t.Fatalf("native review launches = %v, expected %q: %s", launches, tc.launches, trace)
			}
			var record jobExecution
			fixtureOK(readJobJSON(a.directory(), jobRecordFile, &record))
			fixtureOK(record.checkImplementationLedger())
			attempt := record.Implementation.Attempts[0]
			entries := reviewRecords(attempt.Reviews)
			remaining := seconds - *attempt.TurnElapsed - *attempt.CheckElapsed
			captures := make(map[string]string)
			roots, views := make(map[string]bool), make(map[string]bool)
			for _, entry := range entries {
				if entry.record.Seconds != remaining {
					t.Fatalf("reservation %d differs from remaining allowance %d", entry.record.Seconds, remaining)
				}
				if entry.record.Elapsed == nil {
					if entry.managed.Verdict != (reviewVerdict{}) {
						t.Fatal("unreconciled evidence authorized a verdict")
					}
					continue
				}
				remaining -= *entry.record.Elapsed
				if entry.managed.Verdict.RawSHA256 == "" {
					continue
				}
				evidence := filepath.Join(result.EvidenceDir, "implementation-1", entry.operation())
				var receipt reviewReceipt
				if err := readImplementationJSON(evidence, "review.json", &receipt); err != nil ||
					receipt.Root == fixtureID || roots[receipt.Root] || views[receipt.Pre.View.Checkout] ||
					receipt.Candidate != result.Candidate || receipt.Protocol != entry.protocol() ||
					receipt.ManifestSHA256 != attempt.ReviewManifestSHA256 || receipt.Route != composeDirectReviewRoute ||
					receipt.Direct == nil || receipt.Direct.Launches != 1 || receipt.Saved != nil ||
					receipt.InvokedRole != "" || receipt.Assignments != 0 ||
					!owner.Claims[entry.operation()] || !owner.Claims[entry.operation()+"-complete"] ||
					*entry.record.Elapsed != implementationCharge(*receipt.ElapsedMS, entry.record.Seconds) {
					t.Fatalf("invalid qualified managed review: %+v %v", receipt, err)
				}
				roots[receipt.Root], views[receipt.Pre.View.Checkout] = true, true
				for _, file := range []string{"result.json", "review.json", "invocation.json", "exit.json", "stdout", "stderr", managedReviewCleanupFile} {
					path := filepath.Join(evidence, file)
					captures[path] = contents(t, path)
				}
				if digestBytes([]byte(captures[filepath.Join(evidence, "result.json")])) != entry.managed.Verdict.RawSHA256 {
					t.Fatal("host verdict does not bind the original report")
				}
			}
			if tc.outcome == "ambiguous" && (len(entries) == 0 || entries[len(entries)-1].record.Elapsed != nil || result.ReservedSeconds == 0) {
				t.Fatalf("uncertain review incorrectly reconciled its reservation: %+v", result)
			}
			if tc.name == "recover-report" || tc.name == "repeat-class" || tc.name == "exhausted-rejection" {
				var wantPhases []string
				for range launches {
					wantPhases = append(wantPhases, composeReviewPrepare, composeReviewProbe, composeReviewTurn, composeReviewClear)
				}
				if !slices.Equal(phases, wantPhases) || len(roots) != len(launches) || *result.RemainingSeconds != remaining || result.ReservedSeconds != 0 {
					t.Fatalf("recovery phase, evidence or budget mismatch: %v %+v", phases, result)
				}
				checkManagedReviewRecoveryFixture(t, f, a, tc.name, result, entries)
			}
			inspected, diagnostic, _ := callManagedCLI("job", "status", a.JobID)
			var replayed jobOutcome
			if err := json.Unmarshal([]byte(inspected), &replayed); err != nil ||
				replayed.Outcome != result.Outcome || replayed.ReservedSeconds != result.ReservedSeconds ||
				tc.outcome != "ambiguous" && !reflect.DeepEqual(replayed.Reviews, result.Reviews) {
				t.Fatalf("status did not reverify direct evidence: %s %s %v", inspected, diagnostic, err)
			}
			for _, command := range [][]string{{"run", a.JobID, "--implement"}, {"resume", a.JobID}} {
				if _, _, code := callManagedCLI(append([]string{"job"}, command...)...); code == 0 {
					t.Fatalf("managed review replay accepted: %v", command)
				}
			}
			if contents(t, tracePath) != trace {
				t.Fatal("status, collection gate or replay request launched boundary work")
			}
			for path, raw := range captures {
				if contents(t, path) != raw {
					t.Fatalf("capture changed during replay: %s", path)
				}
			}
		})
	}
}

func checkManagedReviewRecoveryFixture(t *testing.T, f fixture, a approvedPlan, fault string, result jobOutcome, entries []reviewEntry) {
	t.Helper()
	if _, diagnostic, code := callManagedCLI("job", "collect", a.JobID); code == 0 ||
		fault == "recover-report" && !strings.Contains(diagnostic, "exact owner acceptance") {
		t.Fatalf("recovered review bypassed the collection gate: %d %s", code, diagnostic)
	}
	switch fault {
	case "recover-report":
		for _, index := range []int{0, 2} {
			summary := result.Reviews[index]
			if len(summary.Rejected) != 1 || summary.Rejected[0].Rejection != reviewCheck.diagnostic(0) ||
				summary.Report == nil || !strings.HasSuffix(summary.Evidence, "-retry-2") ||
				summary.EvidenceSHA256 == summary.Rejected[0].EvidenceSHA256 {
				t.Fatalf("review did not retain qualified rejection separately: %+v", summary)
			}
		}
		complexity, tests := result.Reviews[0].Report, result.Reviews[2].Report
		if len(complexity.Findings) != 0 || len(tests.Findings) != 1 || len(tests.Gaps) != 0 ||
			tests.Findings[0].Location.Kind != "source" || !strings.Contains(tests.Findings[0].Observation, "stdout twice") ||
			!strings.Contains(tests.Scope, "outside this review view") {
			t.Fatalf("aggregate does not contain the fresh report's verified finding: %+v", result.Reviews)
		}

		decision := ownerAcceptance{Version: 1, Decision: "accept_unresolved_findings", JobID: a.JobID,
			Candidate: result.Candidate, Reviews: ownerFixtureDigests(result)}
		decision.Reviews["tests"] = result.Reviews[2].Rejected[0].EvidenceSHA256
		wrong := filepath.Join(f.base, "rejected-review-decision.json")
		writeJobRecord(t, f.base, filepath.Base(wrong), decision)
		if _, diagnostic, code := callManagedCLI("job", "collect", a.JobID, "--owner-acceptance", wrong); code == 0 ||
			!strings.Contains(diagnostic, "review") {
			t.Fatalf("owner acceptance bound to a rejected attempt passed: %d %s", code, diagnostic)
		}
		decision.Reviews = ownerFixtureDigests(result)
		path := saveOwnerFixtureDecision(t, f, decision)
		output, diagnostic, code := callManagedCLI("job", "collect", a.JobID, "--owner-acceptance", path)
		var delivery deliveryResult
		if err := json.Unmarshal([]byte(output), &delivery); err != nil || code != 0 {
			t.Fatalf("accepted reports did not support exact owner collection: %d %s %s (%v)", code, output, diagnostic, err)
		}
		assertOwnerFixtureDelivery(t, delivery, a, result, decision)
	case "repeat-class":
		diagnostics := result.Reviews[0].Rejected
		if len(diagnostics) != 3 || diagnostics[0].Rejection != reviewCheck.diagnostic(0) ||
			diagnostics[1].Rejection != reviewCandidateField.diagnostic(-1) || diagnostics[2].Rejection != diagnostics[0].Rejection ||
			diagnostics[0].RawSHA256 == diagnostics[2].RawSHA256 || !strings.Contains(result.Reason, "no progress") {
			t.Fatalf("A → B → A did not stop on the repeated class: %+v", result)
		}
		for i, entry := range entries {
			if entry.protocol().Ordinal != i+1 || i > 0 && entry.protocol().PredecessorSHA256 != entries[i-1].record.EvidenceSHA256 {
				t.Fatalf("unbound predecessor: %+v", entry.protocol())
			}
		}
	case "exhausted-rejection":
		if len(result.Reviews[0].Rejected) != 1 || *result.RemainingSeconds != 0 ||
			!strings.Contains(result.Reason, "allowance exhausted after invalid_check_reference") {
			t.Fatalf("new class did not stop at exhausted allowance: %+v", result)
		}
	}
}

func newManagedReviewFixture(t *testing.T, fault, value string, seconds int64) (fixture, approvedPlan) {
	t.Helper()
	return newManagedReviewFixtureWithOwner(t, t, fault, value, seconds)
}

func newManagedReviewFixtureWithOwner(t, owner *testing.T, fault, value string, seconds int64) (fixture, approvedPlan) {
	t.Helper()
	checks := []string{"verify", "literal"}
	if fault == "owner-findings-empty-checks" {
		checks = []string{}
	}
	f, brief := managedPlanningFixtureWithOwner(t, owner, true, checks)
	if value == "intermediate" {
		// Exercise the review gate after one failed writer.
		brief.Limits.ValidationRepairs = "0"
	}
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

func (f composeDockerFixture) reviewCaptureFault() error {
	fault := f.reviewFault()
	switch fault {
	case "terminal-clear-loss":
		var receipt reviewReceipt
		if err := readImplementationJSON(filepath.Join(f.home, terminalReviewCaptureDir), "review.json", &receipt); err != nil {
			return err
		}
		if receipt.Pass == "correctness" {
			return errors.New("fixture lost terminal review clear acknowledgement")
		}
	case "cleanup-uncertain":
		return fmt.Errorf("fixture lost review clear acknowledgement")
	case "missing-capture", "tampered-capture", "tampered-receipt", "terminal-unauthenticated-review":
		dir := filepath.Join(f.home, terminalReviewCaptureDir)
		if fault != "terminal-unauthenticated-review" {
			stages, err := filepath.Glob(filepath.Join(f.home, "review-receipt-*"))
			if err != nil || len(stages) != 1 {
				return fmt.Errorf("fixture could not identify the single pending review capture: %v", err)
			}
			dir = stages[0]
		}
		switch fault {
		case "missing-capture":
			return os.Remove(filepath.Join(dir, "result.json"))
		case "tampered-capture":
			return os.WriteFile(filepath.Join(dir, "result.json"), []byte(`{"bad":"after receipt"}`), 0600)
		default:
			var receipt reviewReceipt
			if err := readImplementationJSON(dir, "review.json", &receipt); err != nil {
				return err
			}
			if fault == "terminal-unauthenticated-review" {
				if receipt.Pass != "correctness" {
					return nil
				}
				receipt.Root = fixtureID
			} else {
				receipt.Protocol.Ordinal++
			}
			return saveJSON(dir, "review.json", receipt)
		}
	}
	return nil
}

// Simulate a changed durable host verdict after the controller reserves the
// next reviewer and before the wrapper qualifies that intent under its lock.
func (f composeDockerFixture) reviewIntentFault() error {
	fault := f.reviewFault()
	if fault != "retry-verdict-drift" && fault != "next-pass-verdict-drift" {
		return nil
	}
	dir := filepath.Dir(f.home)
	var record jobExecution
	if err := readJobJSON(dir, jobRecordFile, &record); err != nil || record.Stage != "review" {
		return nil
	}
	entries := reviewRecords(record.Implementation.Attempts[0].Reviews)
	if len(entries) != 2 || entries[1].record.Elapsed != nil {
		return nil
	}
	entries[0].managed.Verdict.Rejection = reviewCandidateField.diagnostic(-1)
	return record.save(dir)
}
