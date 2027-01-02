package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestJobCollectTerminalCandidateAcceptance(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("Managed Compose requires Linux amd64")
	}
	f, brief := managedPlanningFixtureWithReviews(t, true, []string{"verify", "literal"})
	scratch := filepath.Join(f.base, "explicit-host-scratch")
	mkdir(t, scratch)
	t.Setenv("TMPDIR", scratch)
	installed := filepath.Join(f.p.personal, composeEntry)
	current := fixtureValue(os.ReadFile(installed))
	install := func(data []byte) {
		write(t, installed, string(data), 0700)
		book := fixtureValue(f.p.loadCookbook("personal"))
		var v verification
		fixtureOK(readJSON(f.p.state, "verified.json", &v))
		v.Files = book.Files
		fixtureOK(saveJSON(f.p.state, "verified.json", v))
	}
	legacyTrace := filepath.Join(f.base, "legacy-operations")
	legacy := fmt.Sprintf(`#!/bin/sh
case "$1:$2" in
 compose-v2:readiness|compose-v2:prepare|compose-v2:turn|compose-v2:collect|compose-v2:stop) ;;
 *) exit 98 ;;
esac
echo "$2" >> %q
exec %q "$@"
`, legacyTrace, fixtureValue(os.Executable()))
	install([]byte(legacy))
	brief.Limits.ValidationRepairs = "0"
	const requirement = "Set application.txt to final and include no debug.txt file."
	p := approveImplementationWithSpec(t, brief, 600, 0, 0, fixtureSpec+"\n"+requirement+"\n")
	write(t, filepath.Join(p.directory(), "fixture-candidate"), "intermediate", 0600)
	out, diag, code := callManagedCLI("job", "run", p.JobID, "--implement")
	var result jobOutcome
	if json.Unmarshal([]byte(out), &result) != nil || code != 1 || result.Outcome != "validation_failed" || result.Validation != "check_failed" || result.CleanupPending {
		t.Fatalf("origin %d %s %s", code, out, diag)
	}
	var r jobExecution
	fixtureOK(readJobJSON(p.directory(), jobRecordFile, &r))
	owner := fixtureValue(readManagedReviewOwner(r.EvidenceDir, p.JobID, r.Implementation.Prepared.Context.Boundary))
	if !owner.Permanent || len(owner.Claims) != 3 || r.Implementation.BoundaryDisposition != "removed" {
		t.Fatalf("owner %+v", owner)
	}
	oldOperations := contents(t, legacyTrace)
	if !strings.Contains(oldOperations, "turn\ncollect\nstop\n") {
		t.Fatalf("old operation set: %s", oldOperations)
	}
	install(current)
	if _, _, code := callManagedCLI("job", "collect", p.JobID); code == 0 {
		t.Fatal("collected failed job")
	}
	dir := t.TempDir()
	for _, pair := range p.GitIdentity.environment() {
		key, value, _ := strings.Cut(pair, "=")
		t.Setenv(key, value)
	}
	git(t, dir, "init", "-q")
	for _, bundle := range []string{filepath.Join(r.EvidenceDir, "approved.bundle"), filepath.Join(r.implementationAttemptDir(1), "collect", "candidate.bundle")} {
		git(t, dir, "bundle", "unbundle", bundle)
	}
	git(t, dir, "checkout", "-qb", "wranglr-terminal-correction", result.Candidate)
	snapshot := func() map[string]string {
		files := map[string]string{}
		fixtureOK(filepath.WalkDir(p.directory(), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if entry.Name() == "terminal-acceptance" {
					return filepath.SkipDir
				}
				return nil
			}
			if entry.Name() != "fixture-review-fault" {
				files[path] = digestBytes(fixtureValue(os.ReadFile(path)))
			}
			return nil
		}))
		return files
	}
	original := snapshot()
	restore := f.seedManagedCases(t, t)
	for _, scenario := range []string{"accept", "nonblocking", "blocker", "retry", "uncertain", "cleanup", "failed-check"} {
		t.Run(scenario, func(t *testing.T) {
			restore(t)
			root := filepath.Join(p.directory(), "terminal-acceptance")
			bundle := filepath.Join(dir, "correction.bundle")
			file := filepath.Join(dir, "decision.json")
			args := []string{"job", "accept-terminal-candidate", p.JobID, "--correction-bundle", bundle, "--decision", file}
			run := func(want string, argv ...string) terminalResult {
				t.Helper()
				var stdout, stderr strings.Builder
				code := (cli{in: strings.NewReader(""), out: &stdout, err: &stderr, setupAuthOwner: fixtureSetupAuthOwner()}).run(argv)
				var got terminalResult
				if json.Unmarshal([]byte(stdout.String()), &got) != nil || got.Outcome != want || (code == 0) != (want == terminalAccepted) {
					t.Fatalf("wanted %s, got %d %s %s", want, code, stdout.String(), stderr.String())
				}
				return got
			}
			read := func() terminalRecord { var r terminalRecord; fixtureOK(readJobJSON(root, terminalState, &r)); return r }
			fault := func(name string) { write(t, filepath.Join(p.directory(), "fixture-review-fault"), name, 0600) }
			correction := func(kind string) terminalDecision {
				git(t, dir, "reset", "--hard", result.Candidate)
				paths := []string{"application.txt"}
				switch kind {
				case "failed-check":
					write(t, filepath.Join(dir, "debug.txt"), "still failing", 0600)
					paths = []string{"debug.txt"}
					git(t, dir, "add", "debug.txt")
				case "empty":
				case "mode":
					git(t, dir, "update-index", "--chmod=+x", "application.txt")
				case "spec-mode":
					git(t, dir, "update-index", "--chmod=+x", p.SpecPath)
					paths = []string{p.SpecPath}
				case "spec":
					write(t, filepath.Join(dir, p.SpecPath), "changed", 0600)
					git(t, dir, "add", p.SpecPath)
					paths = []string{p.SpecPath}
				default:
					write(t, filepath.Join(dir, "application.txt"), "final", 0600)
					if kind == "blocker" {
						write(t, filepath.Join(dir, "debug.txt"), "debug", 0600)
						paths = append(paths, "debug.txt")
					}
					git(t, dir, append([]string{"add", "--"}, paths...)...)
				}
				git(t, dir, "commit", "--allow-empty", "-qm", "fixture "+kind)
				switch kind {
				case "range":
					git(t, dir, "commit", "--allow-empty", "-qm", "extra commit")
				case "merge", "unrelated":
					parents := []string{"-p", p.CommitID}
					if kind == "merge" {
						parents = append(parents, "-p", result.Candidate)
					}
					other := strings.TrimSpace(git(t, dir, append([]string{"commit-tree", "HEAD^{tree}", "-m", "other"}, parents...)...))
					git(t, dir, "reset", "--hard", other)
				}
				head := strings.TrimSpace(git(t, dir, "rev-parse", "HEAD"))
				prerequisite := result.Candidate
				if kind == "unrelated" {
					prerequisite = p.CommitID
				}
				bargs := []string{"bundle", "create", bundle, "refs/heads/wranglr-terminal-correction", "^" + prerequisite}
				if kind == "forged" {
					bargs = bargs[:4]
				}
				git(t, dir, bargs...)
				patch := git(t, dir, "diff", "--binary", "--full-index", "--no-ext-diff", "--no-textconv", "--no-color", "--no-renames", "--src-prefix=a/", "--dst-prefix=b/", "--diff-algorithm=myers", "--no-indent-heuristic", "--unified=3", "--ignore-submodules=none", result.Candidate, head, "--")
				d := terminalDecision{Version: 1, Decision: "verify_terminal_correction", JobID: p.JobID, Handoff: handoffDigest(p), Retained: result.Candidate, Candidate: head, Patch: digestBytes([]byte(patch)), Paths: paths, Requirement: requirement, Scope: "Set the tracked value to final to satisfy verify."}
				fixtureOK(saveJSON(dir, "decision.json", d))
				return d
			}
			const refused = "terminal_candidate_refused"
			if scenario == "accept" {
				for _, bad := range []string{"empty", "mode", "spec", "spec-mode", "range", "merge", "unrelated", "forged"} {
					correction(bad)
					run(refused, args...)
					assertAbsent(t, root)
				}
				d := correction("swapped")
				correction("valid")
				for _, mutate := range []func(*terminalDecision){func(x *terminalDecision) { x.Patch = "wrong" }, func(x *terminalDecision) { x.Paths = []string{"other"} }, func(x *terminalDecision) { x.Candidate = d.Candidate }} {
					bad := correction("valid")
					mutate(&bad)
					fixtureOK(saveJSON(dir, "decision.json", bad))
					run(refused, args...)
					assertAbsent(t, root)
				}
				correction("valid")
				for _, path := range []string{filepath.Join(r.implementationAttemptDir(1), "collect", "candidate.bundle"), filepath.Join(p.directory(), "compose-owner", composeJournal)} {
					fixtureOK(os.Rename(path, path+".held"))
					run(refused, args...)
					assertAbsent(t, root)
					fixtureOK(os.Rename(path+".held", path))
				}
			}
			d := correction(scenario)
			expected := terminalAccepted
			switch scenario {
			case "cleanup":
				fault("terminal-lost-removal")
				run(terminalRunning, args...)
				correction("replacement")
				run(terminalRunning, args...)
				assertAbsent(t, filepath.Join(root, "accepted"))
				fault("")
				if read().Attempts[0].State != terminalRunning {
					t.Fatal("unresolved cleanup spent another slot")
				}
				return
			case "failed-check":
				run(terminalFailed, args...)
				failed := read().Attempts[0]
				trace := contents(t, filepath.Join(filepath.Dir(failed.evidence(root)), "compose-owner", "docker-trace"))
				if strings.Contains(trace, "review") || strings.Count(trace, "launch check\n") != 1 {
					t.Fatal(trace)
				}
				assertAbsent(t, filepath.Join(root, "accepted"))
				return
			case "blocker":
				fault("terminal-blocker")
				expected = terminalPending
			case "nonblocking":
				fault("owner-findings")
				expected = terminalPending
			case "retry", "uncertain":
				fault("coverage-gap")
				expected = terminalFailed
			}
			first := run(expected, args...)
			if first != run(expected, args...) {
				t.Fatal("launch replay changed")
			}
			ledger := read()
			a := *ledger.last()
			if a.Runner != digestBytes(current) || a.Charge < 1 || a.Reserved != a.Charge+a.Balance || a.Cleanup == "" {
				t.Fatalf("unsettled %+v", a)
			}
			trace := func(a terminalAttempt) string {
				return contents(t, filepath.Join(filepath.Dir(a.evidence(root)), "compose-owner", "docker-trace"))
			}
			initial := trace(a)
			if strings.Contains(initial, "launch turn") || strings.Count(initial, "launch check\n") != 2 {
				t.Fatal(initial)
			}
			if expected == terminalPending {
				_, unlock, err := lockJob(p.JobID)
				fixtureOK(err)
				unlock()
				triage := terminalTriage{p.JobID, handoffDigest(p), 1, a.Invocation, d.Candidate, map[string]string{}, nil}
				for _, pass := range a.Reviews {
					triage.Reviews[pass.Pass] = pass.EvidenceSHA256
					var report reviewResult
					fixtureOK(readJobJSON(filepath.Join(a.evidence(root), reviewOperation(pass.Pass)), "result.json", &report))
					for i, finding := range report.Findings {
						group := roundFindingGroup{ID: "concern", Requirement: requirement, Disposition: "dismissed", Evidence: "The fixture requires only the fixed value final, which is present.", Entries: []continuationSelection{{pass.Pass, pass.EvidenceSHA256, i, finding.Location}}, Triage: &roundTriage{"P2", "new", nil}}
						if scenario == "blocker" {
							group.Disposition = "blocker"
							group.Evidence = "debug.txt is present despite the explicit exclusion."
							group.RepairPaths = []string{"debug.txt"}
						}
						triage.Groups = append(triage.Groups, group)
					}
				}
				triageArgs := []string{"job", "accept-terminal-candidate", p.JobID, "--triage", filepath.Join(dir, "triage.json")}
				submit := func(v terminalTriage, want string) terminalResult {
					t.Helper()
					fixtureOK(saveJSON(dir, "triage.json", v))
					return run(want, triageArgs...)
				}
				if len(triage.Groups) != 1 || len(triage.Reviews) != 3 {
					t.Fatal("expected one concern with two empty passes")
				}
				if scenario == "nonblocking" {
					for _, mutate := range []func(*terminalTriage){
						func(x *terminalTriage) { delete(x.Reviews, "tests") }, func(x *terminalTriage) { x.Attempt++ }, func(x *terminalTriage) { x.Invocation += "x" }, func(x *terminalTriage) { x.Handoff += "x" }, func(x *terminalTriage) { x.Candidate = result.Candidate }, func(x *terminalTriage) { x.Groups[0].Entries[0].Location.Reference = "other" }, func(x *terminalTriage) { x.Groups = nil }, func(x *terminalTriage) { g := &x.Groups[0]; g.Entries = append(g.Entries, g.Entries...) }, func(x *terminalTriage) { x.Groups[0].Disposition = "uncertain" }} {
						var bad terminalTriage
						fixtureOK(json.Unmarshal(fixtureValue(json.Marshal(triage)), &bad))
						mutate(&bad)
						submit(bad, refused)
					}
					// A conflicting destination survives an interrupted promotion.
					mkdir(t, filepath.Join(root, "accepted"))
					submit(triage, refused)
					fixtureOK(os.Remove(filepath.Join(root, "accepted")))
					submit(triage, terminalAccepted)
					submit(triage, terminalAccepted)
				} else {
					replacement := correction("replacement")
					run(refused, args...)
					submit(triage, terminalBlocked)
					submit(triage, terminalBlocked)
					assertAbsent(t, filepath.Join(root, "accepted"))
					blocked := read().Attempts[0]
					run(refused, args...)
					replacement.Decision = "verify_terminal_replacement"
					replacement.Blocked = 1
					replacement.BlockedDigest = continuationDigest(blocked)
					replacement.Groups = []string{"unbound"}
					replacement.Scope = "Set final to fix verify and omit debug.txt to honor the exclusion."
					fixtureOK(saveJSON(dir, "decision.json", replacement))
					run(refused, args...)
					replacement.Groups = []string{continuationDigest(triage.Groups[0])}
					same := replacement
					same.Patch = d.Patch
					fixtureOK(saveJSON(dir, "decision.json", same))
					run(refused, args...)
					originalBundle := fixtureValue(os.ReadFile(bundle))
					git(t, dir, "reset", "--hard", d.Candidate)
					git(t, dir, "rm", "debug.txt")
					git(t, dir, "commit", "-qm", "child of blocker")
					child := replacement
					child.Candidate = strings.TrimSpace(git(t, dir, "rev-parse", "HEAD"))
					git(t, dir, "bundle", "create", bundle, "refs/heads/wranglr-terminal-correction", "^"+result.Candidate)
					fixtureOK(saveJSON(dir, "decision.json", child))
					run(refused, args...)
					fixtureOK(os.WriteFile(bundle, originalBundle, 0600))
					fixtureOK(saveJSON(dir, "decision.json", replacement))
					run(terminalAccepted, args...)
					submit(triage, refused)
					d = replacement
				}
			} else if scenario == "retry" || scenario == "uncertain" {
				fault("")
				if scenario == "uncertain" {
					// Simulate a controller interruption after removal, before elapsed time was saved.
					ledger.Attempts[0] = terminalAttempt{terminalInput: a.terminalInput, State: terminalRunning, EvidenceDir: a.EvidenceDir}
					fixtureOK(os.Remove(filepath.Join(a.evidence(root), "measurement.json")))
					fixtureOK(ledger.save(root))
					run(terminalFailed, args...)
					if read().Attempts[0].Balance != 0 {
						t.Fatal("unverified time refunded")
					}
					run(refused, append(args, "--retry")...)
					assertAbsent(t, filepath.Join(root, "accepted"))
					return
				}
				run(terminalAccepted, append(args, "--retry")...)
			}
			if trace(a) != initial {
				t.Fatal("replayed or reused first launch")
			}
			accepted := run(terminalAccepted, args...)
			var receipt terminalRecord
			fixtureOK(readJobJSON(filepath.Dir(accepted.Receipt), "receipt.json", &receipt))
			last := receipt.last()
			if accepted.Candidate != d.Candidate || last.Decision.Candidate != d.Candidate || len(last.Reviews) != 3 || last.Manifest == "" || last.Checks == "" || strings.Count(trace(*last), "review fixture ") != 3 {
				t.Fatal("wrong acceptance evidence")
			}
			if last.Ordinal == 2 {
				if last.Reserved != a.Balance || last.Invocation == a.Invocation || last.Manifest == a.Manifest || last.Checks == a.Checks {
					t.Fatal("reused time or evidence")
				}
				for _, name := range []string{"checks.json", "review-complexity/review.json"} {
					target := filepath.Join(last.evidence(root), name)
					prior := filepath.Join(a.evidence(root), name)
					saved := fixtureValue(os.ReadFile(target))
					fixtureOK(os.WriteFile(target, fixtureValue(os.ReadFile(prior)), 0600))
					run(refused, args...)
					fixtureOK(os.WriteFile(target, saved, 0600))
				}
				if scenario == "blocker" {
					run(refused, append(args, "--retry")...)
				}
				if scenario == "retry" {
					run(terminalAccepted, append(args, "--retry")...)
				}
			}
			if contents(t, legacyTrace) != oldOperations || !reflect.DeepEqual(original, snapshot()) {
				t.Fatal("original job or publication state changed")
			}
			if _, _, code := callManagedCLI("job", "collect", p.JobID); code == 0 {
				t.Fatal("accepted candidate escaped to collection")
			}
			if scenario == "accept" {
				store := filepath.Join(filepath.Dir(accepted.Receipt), "candidate.git")
				git(t, store, "update-ref", p.branchRef(), result.Candidate)
				run(refused, args...)
				git(t, store, "update-ref", p.branchRef(), d.Candidate)
				for _, path := range []string{"checks.json", "review-tests/review.json", "review-correctness/result.json", "check-0001.stdout"} {
					target := filepath.Join(a.evidence(root), path)
					fixtureOK(os.Rename(target, target+".held"))
					run(refused, args...)
					fixtureOK(os.Rename(target+".held", target))
				}
			}
		})
	}
}
