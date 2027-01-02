package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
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
	for _, scenario := range []string{"accept", "origin-receipt-swap", "nonblocking", "blocker", "retry", "retry-reused-incomplete-root", "uncertain", "cleanup", "failed-check",
		"retry-reused-empty-report-root", "retry-reused-malformed-root", "retry-reused-missing-report-root", "retry-reused-oversized-report-root", "retry-reused-canceled-root", "unauthenticated-review",
		"retry-reused-nonregular-report-root", "retry-canceled-clean-report", "retry-canceled-report-finding",
		"cancel-completed-capture", "cancel-completed-attach", "completed-capture-sync", "completed-capture-extract", "terminal-clear-loss", "terminal-report-save", "terminal-nonzero-report-save", "terminal-report-read", "terminal-attach-loss", "terminal-partial-attach", "terminal-empty-attach", "terminal-zero-postflight", "terminal-nonzero-postflight", "terminal-nonzero", "terminal-signal", "terminal-timeout", "terminal-launch-refusal", "terminal-preparation-refusal", "terminal-first-reused-root", "first-pre-dispatch", "second-pre-dispatch", "evidence-sync", "stale-check", "wrong-position", "wrong-intent", "failed-transfer", "wrong-check-metadata"} {
		t.Run(scenario, func(t *testing.T) {
			restore(t)
			root := filepath.Join(p.directory(), "terminal-acceptance")
			bundle := filepath.Join(dir, "correction.bundle")
			file := filepath.Join(dir, "decision.json")
			args := []string{"job", "accept-terminal-candidate", p.JobID, "--correction-bundle", bundle, "--decision", file}
			var terminalSync, ledgerSync, volumeClaimSync, reviewSync func(string) error
			var beforeVolumeCreate func(context.CancelFunc)
			var reviewerCaptured, reviewReceived, reviewAttached func(string, context.CancelFunc)
			var beforeOriginSnapshot func(string)
			run := func(want string, argv ...string) terminalResult {
				t.Helper()
				var stdout, stderr strings.Builder
				code := (cli{in: strings.NewReader(""), out: &stdout, err: &stderr, setupAuthOwner: fixtureSetupAuthOwner(), terminalSync: terminalSync, terminalLedgerSync: ledgerSync, terminalVolumeClaimSync: volumeClaimSync, terminalBeforeVolumeCreate: beforeVolumeCreate, terminalBeforeOriginSnapshot: beforeOriginSnapshot, terminalReviewerCaptured: reviewerCaptured, terminalReviewReceived: reviewReceived, terminalReviewAttached: reviewAttached, terminalReviewSync: reviewSync}).run(argv)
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
					if slices.Contains([]string{"blocker", "cancel-completed-capture", "cancel-completed-attach", "completed-capture-sync", "completed-capture-extract", "terminal-clear-loss", "terminal-report-save", "terminal-nonzero-report-save", "terminal-report-read", "terminal-attach-loss", "terminal-partial-attach", "terminal-empty-attach"}, kind) {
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
			if scenario == "origin-receipt-swap" {
				collect := filepath.Join(r.implementationAttemptDir(1), "collect")
				bundlePath := filepath.Join(collect, "candidate.bundle")
				receiptPath := filepath.Join(collect, "collected.json")
				originalBundle := fixtureValue(os.ReadFile(bundlePath))
				originalReceipt := fixtureValue(os.ReadFile(receiptPath))
				t.Cleanup(func() {
					fixtureOK(os.WriteFile(bundlePath, originalBundle, 0600))
					fixtureOK(os.WriteFile(receiptPath, originalReceipt, 0600))
				})
				// Change only the prerequisite description. The replacement
				// imports the same objects at the same refs with different bytes.
				header, pack, ok := bytes.Cut(originalBundle, []byte("\n\n"))
				if !ok {
					t.Fatal("retained bundle has no header separator")
				}
				lines := strings.Split(string(header), "\n")
				changed := false
				for i, line := range lines {
					if strings.HasPrefix(line, "-") {
						prerequisite, _, _ := strings.Cut(line, " ")
						lines[i] = prerequisite + " substituted fixture description"
						changed = true
					}
				}
				if !changed {
					t.Fatal("retained bundle has no prerequisite")
				}
				substitute := append([]byte(strings.Join(lines, "\n")+"\n\n"), pack...)
				alternate := filepath.Join(t.TempDir(), "candidate.bundle")
				fixtureOK(os.WriteFile(alternate, substitute, 0600))
				git(t, dir, "bundle", "verify", alternate)
				receipt := fixtureValue(readCollectionReceipt(collect))
				receipt.BundleSHA256 = digestBytes(substitute)
				swaps := 0
				beforeOriginSnapshot = func(path string) {
					if path != collect {
						t.Fatalf("unexpected collection at snapshot boundary: %s", path)
					}
					swaps++
					fixtureOK(os.WriteFile(bundlePath, substitute, 0600))
					fixtureOK(replaceJSON(collect, "collected.json", ".fixture-", receipt, true))
				}
				got := run(refused, args...)
				if swaps != 1 || !strings.Contains(got.Reason, "original collection evidence changed before snapshot") {
					t.Fatalf("substituted origin was not refused at snapshot selection: %+v", got)
				}
				assertAbsent(t, root)
				return
			}
			trace := func(a terminalAttempt) string {
				return contents(t, filepath.Join(a.ownerDir(root), "docker-trace"))
			}
			owner := func(a terminalAttempt) composeOwner {
				var o composeOwner
				fixtureOK(readReviewRetentionOwner(a.ownerDir(root), &o))
				return o
			}
			assertRunning := func(want terminalResult, prior []terminalAttempt) terminalAttempt {
				t.Helper()
				ledger := read()
				a := *ledger.last()
				if len(ledger.Attempts) != len(prior)+1 || !reflect.DeepEqual(ledger.Attempts[:len(prior)], prior) ||
					a.Ordinal != want.Attempt || a.Invocation != want.Invocation || a.State != terminalRunning ||
					a.Charge != 0 || a.Balance != 0 || a.Evidence != "" || a.Cleanup != "" {
					t.Fatalf("reservation changed before settlement: %+v", ledger)
				}
				assertAbsent(t, filepath.Join(root, "accepted"))
				return a
			}
			if scenario == "first-pre-dispatch" || scenario == "second-pre-dispatch" {
				prior := []terminalAttempt{}
				launchArgs := args
				if scenario == "second-pre-dispatch" {
					fault("coverage-gap")
					run(terminalFailed, args...)
					prior = read().Attempts
					fault("")
					launchArgs = append(args, "--retry")
				} else {
					// No reservation was published by this interrupted atomic write.
					mkdir(t, root)
					write(t, filepath.Join(root, ".verification-123"), "partial", 0600)
				}
				const setupFailure = "fixture interrupted before invocation installation"
				terminalSync = func(path string) error {
					if !strings.HasPrefix(filepath.Base(path), ".invocation-") {
						t.Fatalf("unexpected sync at %s", path)
					}
					return errors.New(setupFailure)
				}
				pending := run(terminalRunning, launchArgs...)
				a := assertRunning(pending, prior)
				allowance := read().Origin.Allowance
				if len(prior) == 1 {
					allowance = prior[0].Balance
				}
				if a.Reserved != allowance || a.Owner != "" || a.SetupError != setupFailure {
					t.Fatalf("wrong reservation before installation: %+v", a)
				}
				assertAbsent(t, filepath.Join(root, a.Invocation))
				terminalSync = nil
				var stagedOwner, stagedSeed, pin string
				if scenario == "first-pre-dispatch" {
					const interrupted = "fixture interrupted after staging pin"
					ledgerSync = func(path string) error {
						if err := syncDirectory(path); err != nil {
							return err
						}
						if pin == "" {
							pin = read().last().Transport
							if pin != "" {
								return errors.New(interrupted)
							}
						}
						return nil
					}
					run(terminalRunning, launchArgs...)
					ledgerSync = nil
					a = assertRunning(pending, prior)
					if pin == "" || a.Transport != pin || a.Owner != "" || a.SetupError != interrupted {
						t.Fatalf("fixture did not stop after the exact staging pin: %+v", a)
					}
					assertAbsent(t, filepath.Join(root, a.Invocation))
					staged := filepath.Join(root, a.stageName(), p.JobID)
					stagedOwner = contents(t, filepath.Join(staged, "compose-owner", composeJournal))
					stagedSeed = contents(t, filepath.Join(staged, "evidence", "seed.bundle"))
				}
				fault("terminal-wrong-daemon")
				run(terminalRunning, launchArgs...)
				a = assertRunning(pending, prior)
				o := owner(a)
				if pin != "" {
					if a.Transport != pin || contents(t, filepath.Join(a.ownerDir(root), composeJournal)) != stagedOwner ||
						contents(t, filepath.Join(a.evidence(root), "seed.bundle")) != stagedSeed {
						t.Fatal("resumed invocation replaced the pinned staging bytes or owner")
					}
					assertAbsent(t, filepath.Join(root, a.stageName()))
				}
				if a.Owner != o.Name || o.Daemon != "" || len(o.Claims) != 0 || !strings.Contains(a.SetupError, "approved boundary") {
					t.Fatalf("bound the wrong daemon: %+v %+v", a, o)
				}
				fault("terminal-readiness")
				run(terminalRunning, launchArgs...)
				a = assertRunning(pending, prior)
				o = owner(a)
				if o.Name != a.Owner || o.Daemon != "fixture-daemon" || len(o.Claims) != 1 ||
					!o.Claims[a.intent(terminalSource{terminalOrigin: read().Origin})] || o.Volume != (composeClaim{}) ||
					!strings.Contains(a.SetupError, "local Docker Engine") {
					t.Fatalf("unexpected owner at the dispatch boundary: %+v %+v", a, o)
				}
				assertAbsent(t, filepath.Join(a.ownerDir(root), "docker-trace"))
				fault("")
				if scenario == "second-pre-dispatch" {
					before := read()
					run(terminalRunning, args...)
					if !reflect.DeepEqual(read(), before) || !reflect.DeepEqual(owner(a), o) {
						t.Fatal("plain repeat acted on a reserved retry")
					}
					assertAbsent(t, filepath.Join(a.ownerDir(root), "docker-trace"))
				} else {
					seed := filepath.Join(a.evidence(root), "seed.bundle")
					saved := fixtureValue(os.ReadFile(seed))
					fixtureOK(os.WriteFile(seed, []byte("changed seed bytes"), 0600))
					run(terminalRunning, launchArgs...)
					drift := assertRunning(pending, prior)
					if !strings.Contains(drift.SetupError, "verification transport changed") || !reflect.DeepEqual(owner(a), o) {
						t.Fatal("staged seed drift reached dispatch")
					}
					assertAbsent(t, filepath.Join(a.ownerDir(root), "docker-trace"))
					evidence := a.evidence(root)
					pendingChecks := fixtureValue(os.ReadFile(filepath.Join(evidence, "checks.json")))
					var changed terminalChecks
					fixtureOK(json.Unmarshal(pendingChecks, &changed))
					changed.Seed = digestBytes([]byte("changed seed bytes"))
					fixtureOK(replaceJSON(evidence, "checks.json", ".fixture-", changed, true))
					run(terminalRunning, launchArgs...)
					drift = assertRunning(pending, prior)
					if !strings.Contains(drift.SetupError, "changed offline checker seed") || drift.Transport != a.Transport {
						t.Fatal("changed seed metadata bypassed the durable binding")
					}
					assertAbsent(t, filepath.Join(a.ownerDir(root), "docker-trace"))
					fixtureOK(os.WriteFile(filepath.Join(evidence, "checks.json"), pendingChecks, 0600))
					fixtureOK(os.WriteFile(seed, saved, 0600))
				}
				// An exact owner label with no journaled resource is an unknown effect.
				volume := composeDockerObject{composeResource: composeResource{Name: o.Name + "-volume", Labels: map[string]string{composeOwnerLabel: o.Name}}}
				fixtureOK(saveJSON(a.ownerDir(root), "volume.json", volume))
				fault("")
				run(terminalRunning, launchArgs...)
				assertRunning(pending, prior)
				if !reflect.DeepEqual(owner(a), o) {
					t.Fatal("unknown effect changed the owner")
				}
				var preserved composeDockerObject
				fixtureOK(readJSON(a.ownerDir(root), "volume.json", &preserved))
				if !reflect.DeepEqual(volume, preserved) {
					t.Fatal("unknown effect was removed or replaced")
				}
				assertAbsent(t, filepath.Join(a.ownerDir(root), "docker-trace"))
				fixtureOK(os.Remove(filepath.Join(a.ownerDir(root), "volume.json")))
				if scenario == "first-pre-dispatch" {
					const interrupted = "fixture interrupted volume claim directory sync"
					volumeClaimSync = func(path string) error {
						if path != a.ownerDir(root) || owner(a).Volume != (composeClaim{Name: o.Name + "-volume"}) {
							t.Fatal("fixture did not reach the renamed volume claim")
						}
						return errors.New(interrupted)
					}
					run(terminalRunning, launchArgs...)
					volumeClaimSync = nil
					rolledBack := assertRunning(pending, prior)
					if rolledBack.SetupError == "" || !strings.Contains(rolledBack.SetupError, interrupted) ||
						owner(a).Volume != (composeClaim{}) || owner(a).Permanent {
						t.Fatalf("claim-save failure did not roll back the unlaunched claim: %+v", rolledBack)
					}
					assertAbsent(t, filepath.Join(a.ownerDir(root), "docker-trace"))
					assertAbsent(t, filepath.Join(a.ownerDir(root), "volume.json"))
					noStarts := 0
					beforeVolumeCreate = func(cancel context.CancelFunc) {
						noStarts++
						if claim := owner(a).Volume; claim != (composeClaim{Name: o.Name + "-volume"}) {
							t.Fatalf("fixture did not reach the saved volume claim: %+v", claim)
						}
						cancel()
					}
					run(terminalRunning, launchArgs...)
					beforeVolumeCreate = nil
					unstarted := assertRunning(pending, prior)
					if noStarts != 1 || owner(a).Volume != (composeClaim{}) || owner(a).Permanent ||
						!strings.Contains(unstarted.SetupError, errDockerVolumeCreateNotStarted.Error()) {
						t.Fatalf("proved no-start did not restore the reservation: %+v", unstarted)
					}
					assertAbsent(t, filepath.Join(a.ownerDir(root), "docker-trace"))
					assertAbsent(t, filepath.Join(a.ownerDir(root), "volume.json"))
				}
				accepted := run(terminalAccepted, launchArgs...)
				settled := read()
				last := settled.last()
				if accepted.Invocation != pending.Invocation || last.Owner != o.Name || len(settled.Attempts) != len(prior)+1 ||
					!reflect.DeepEqual(settled.Attempts[:len(prior)], prior) || last.Reserved != allowance ||
					last.Charge != implementationCharge(last.ElapsedMS, allowance) || last.Balance != allowance-last.Charge ||
					strings.Count(trace(*last), "launch prepare\n") != 1 || strings.Count(trace(*last), "launch check\n") != 2 ||
					strings.Count(trace(*last), "review fixture ") != 3 {
					t.Fatalf("resumed verification did not use the exact reservation: %+v", settled)
				}
				if replay := run(terminalAccepted, launchArgs...); replay != accepted || !reflect.DeepEqual(read(), settled) {
					t.Fatal("settled reservation was replayed more than once")
				}
			} else if scenario == "evidence-sync" {
				syncs := 0
				terminalSync = func(path string) error {
					if filepath.Base(path) != "evidence" {
						return syncEvidence(path)
					}
					syncs++
					if _, err := os.Stat(filepath.Join(path, "measurement.json")); err != nil {
						t.Fatalf("evidence sync preceded measurement: %v", err)
					}
					if syncs <= 2 {
						return errors.New("fixture interrupted at measured evidence sync")
					}
					return syncEvidence(path)
				}
				pending := run(terminalRunning, args...)
				a := assertRunning(pending, []terminalAttempt{})
				before := read()
				launches := trace(a)
				o := owner(a)
				if syncs != 1 || !removedTerminalOwner(o) || strings.Count(launches, "launch check\n") != 2 {
					t.Fatalf("measurement was not reached after exact removal: %d %+v %s", syncs, o, launches)
				}
				var measured terminalMeasurement
				fixtureOK(readImplementationJSON(a.evidence(root), "measurement.json", &measured))
				run(terminalRunning, args...)
				assertRunning(pending, []terminalAttempt{})
				if syncs != 2 || !reflect.DeepEqual(before, read()) || trace(a) != launches {
					t.Fatal("interrupted reconciliation settled or launched")
				}
				accepted := run(terminalAccepted, args...)
				settled := read()
				last := settled.last()
				if syncs != 3 || accepted.Invocation != a.Invocation || trace(a) != launches ||
					last.Cleanup != continuationDigest(o) || last.ElapsedMS != measured.Milliseconds ||
					last.Charge != implementationCharge(measured.Milliseconds, a.Reserved) ||
					last.Balance != a.Reserved-last.Charge {
					t.Fatalf("wrong reconciliation settlement: %+v", last)
				}
				run(terminalAccepted, args...)
				if syncs != 3 || !reflect.DeepEqual(read(), settled) || trace(a) != launches {
					t.Fatal("replay resettled or relaunched")
				}
			} else if scenario == "stale-check" || scenario == "wrong-position" || scenario == "wrong-intent" || scenario == "failed-transfer" || scenario == "wrong-check-metadata" {
				launchArgs := args
				want := "terminal check transfer belongs to a different dispatch"
				if scenario == "stale-check" {
					fault("terminal-save-check")
					run(terminalFailed, args...)
					prior := read().Attempts[0]
					if prior.Checks == "" || prior.Manifest == "" || strings.Count(trace(prior), "launch check\n") != 2 {
						t.Fatal("prior attempt did not produce a valid check transfer")
					}
					fault("terminal-stale-check")
					launchArgs = append(args, "--retry")
				} else {
					fault("terminal-" + scenario)
					switch scenario {
					case "failed-transfer":
						want = composeGuestCheckInputs.Error()
					case "wrong-check-metadata":
						want = "terminal check receipt differs from the dispatched command or budget"
					}
				}
				run(terminalFailed, launchArgs...)
				a := *read().last()
				var failure string
				fixtureOK(readImplementationJSON(a.evidence(root), "failure.json", &failure))
				var checks terminalChecks
				fixtureOK(readImplementationJSON(a.evidence(root), "checks.json", &checks))
				if !strings.Contains(failure, want) || len(checks.Receipts) != 0 ||
					strings.Count(trace(a), "launch check\n") != 1 || strings.Contains(trace(a), "review") {
					t.Fatalf("invalid receipt reached qualification: %s %+v %s", failure, checks, trace(a))
				}
				assertAbsent(t, filepath.Join(a.evidence(root), implementationLog(0, "stdout")))
				assertAbsent(t, filepath.Join(a.evidence(root), implementationLog(0, "stderr")))
				assertAbsent(t, filepath.Join(root, "accepted"))
			}
			switch scenario {
			case "first-pre-dispatch", "second-pre-dispatch", "evidence-sync", "stale-check", "wrong-position", "wrong-intent", "failed-transfer", "wrong-check-metadata":
				if contents(t, legacyTrace) != oldOperations || !reflect.DeepEqual(original, snapshot()) {
					t.Fatal("original job or publication state changed")
				}
				return
			}
			expected := terminalAccepted
			var captured *terminalReviewerIdentity
			received := map[string][]byte{}
			syncFailures := 0
			partialIdentity := map[string][]byte{}
			var archiveDigest string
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
				var checks terminalChecks
				fixtureOK(readImplementationJSON(failed.evidence(root), "checks.json", &checks))
				if len(checks.Receipts) != 1 || !reflect.DeepEqual(checks.Receipts[0].Exit, json.RawMessage("1")) {
					t.Fatalf("classified nonzero check evidence was lost: %+v", checks.Receipts)
				}
				for _, stream := range []string{"stdout", "stderr"} {
					fixtureValue(os.Stat(filepath.Join(failed.evidence(root), implementationLog(0, stream))))
				}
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
			case "retry-reused-incomplete-root":
				fault("terminal-incomplete-root")
				expected = terminalFailed
			case "retry-reused-empty-report-root", "retry-reused-malformed-root", "retry-reused-missing-report-root", "retry-reused-oversized-report-root",
				"retry-reused-nonregular-report-root", "retry-reused-canceled-root", "retry-canceled-report-finding":
				switch scenario {
				case "retry-reused-empty-report-root":
					fault("terminal-empty-report")
				case "retry-reused-malformed-root":
					fault("terminal-malformed-report")
				case "retry-reused-missing-report-root":
					fault("terminal-missing-report")
				case "retry-reused-oversized-report-root":
					fault("terminal-oversized-report")
				case "retry-reused-nonregular-report-root":
					fault("terminal-nonregular-report")
				case "retry-canceled-report-finding":
					fault("owner-findings")
				}
				expected = terminalFailed
				reviewerCaptured = func(path string, cancel context.CancelFunc) {
					if filepath.Base(path) != "review-correctness" {
						return
					}
					captured = new(terminalReviewerIdentity)
					fixtureOK(readImplementationJSON(path, terminalReviewerIdentityFile, captured))
					switch scenario {
					case "retry-reused-canceled-root", "retry-canceled-report-finding":
						var report reviewResult
						fixtureOK(readJobJSON(path, "result.json", &report))
						if report.Coverage != "complete" || report.Candidate != d.Candidate ||
							(len(report.Findings) > 0) != (scenario == "retry-canceled-report-finding") {
							t.Fatalf("cancellation did not interrupt a qualifying report: %+v", report)
						}
						cancel()
					case "retry-reused-malformed-root":
						// Force the separate diagnostic write to fail after
						// the identity is durable.
						fixtureOK(os.Mkdir(filepath.Join(filepath.Dir(path), "failure.json"), 0700))
					}
				}
			case "retry-canceled-clean-report":
				expected = terminalFailed
				reviewReceived = func(archive string, cancel context.CancelFunc) {
					source := fixtureValue(os.Open(archive))
					inspection := t.TempDir()
					fixtureOK(readComposeArchive(context.Background(), source, inspection, composeTurnOutputs("review.json"), nil))
					fixtureOK(source.Close())
					var report reviewResult
					fixtureOK(readImplementationJSON(inspection, "result.json", &report))
					if report.Pass == "tests" {
						path := filepath.Join(read().last().evidence(root), "review-tests")
						assertAbsent(t, filepath.Join(path, "result.json"))
						if len(report.Findings) != 0 || report.Coverage != "complete" || report.Candidate != d.Candidate {
							t.Fatalf("final report was not clean and complete: %+v", report)
						}
						cancel()
					}
				}
				reviewerCaptured = func(path string, _ context.CancelFunc) {
					if filepath.Base(path) == "review-tests" {
						captured = new(terminalReviewerIdentity)
						fixtureOK(readImplementationJSON(path, terminalReviewerIdentityFile, captured))
					}
				}
			case "cancel-completed-capture", "cancel-completed-attach", "completed-capture-sync", "completed-capture-extract", "terminal-clear-loss":
				fault("terminal-blocker")
				expected = terminalFailed
				if scenario == "completed-capture-extract" || scenario == "terminal-clear-loss" {
					expected = terminalRunning
				}
				if scenario == "terminal-clear-loss" {
					fault(scenario)
				}
				if scenario == "completed-capture-sync" {
					expected = terminalRunning
					reviewSync = func(path string) error {
						if filepath.Base(path) == "review-correctness" {
							syncFailures++
							a := *read().last()
							var identity terminalReviewerIdentity
							fixtureOK(readImplementationJSON(path, terminalReviewerIdentityFile, &identity))
							o := owner(a)
							proof := fixtureValue(managedReviewCleanupBinding(path, o, "review-correctness"))
							fixtureOK(checkManagedReviewPhase(path, o, "review-correctness", proof))
							if identity.Phase != proof || identity.Events != digestBytes(received["stdout"]) {
								t.Fatalf("identity was not bound before directory sync: %+v", identity)
							}
							for _, name := range []string{terminalReviewerIdentityFile, managedReviewCleanupFile} {
								partialIdentity[name] = fixtureValue(os.ReadFile(filepath.Join(path, name)))
							}
							return errors.New("fixture interrupted reviewer identity directory sync")
						}
						return syncDirectory(path)
					}
				}
				if scenario == "cancel-completed-attach" {
					attaches := 0
					reviewAttached = func(archive string, cancel context.CancelFunc) {
						attaches++
						if attaches == 2 {
							archiveDigest = digestBytes(fixtureValue(os.ReadFile(archive)))
							cancel()
						}
					}
				}
				reviewReceived = func(archive string, cancel context.CancelFunc) {
					assertAbsent(t, filepath.Join(filepath.Dir(archive), "review.json"))
					// Inspect a separate copy of the acknowledged bytes. The production
					// receive directory contains only the raw archive at this point.
					source := fixtureValue(os.Open(archive))
					stage := t.TempDir()
					fixtureOK(readComposeArchive(context.Background(), source, stage, composeTurnOutputs("review.json"), nil))
					fixtureOK(source.Close())
					var receipt reviewReceipt
					fixtureOK(readImplementationJSON(stage, "review.json", &receipt))
					if receipt.Pass != "correctness" {
						return
					}
					path := filepath.Join(read().last().evidence(root), "review-correctness")
					for _, name := range []string{"review.json", "stdout", "stderr", "result.json"} {
						assertAbsent(t, filepath.Join(path, name))
						received[name] = fixtureValue(os.ReadFile(filepath.Join(stage, name)))
					}
					assertAbsent(t, filepath.Join(path, terminalReviewerIdentityFile))
					var report reviewResult
					fixtureOK(readImplementationJSON(stage, "result.json", &report))
					if receipt.ReportSHA256 != digestBytes(received["result.json"]) || report.Candidate != d.Candidate ||
						report.Coverage != "complete" || len(report.Findings) != 1 || report.Findings[0].Location.Reference != "debug.txt" {
						t.Fatalf("received capture lacks the exact material finding: %+v", report)
					}
					if scenario == "cancel-completed-attach" {
						if archiveDigest == "" || archiveDigest != digestBytes(fixtureValue(os.ReadFile(archive))) {
							t.Fatal("the archive received before exit inspection did not survive")
						}
						return
					}
					if scenario == "terminal-clear-loss" {
						archiveDigest = digestBytes(fixtureValue(os.ReadFile(archive)))
					}
					if scenario == "completed-capture-extract" {
						archiveDigest = digestBytes(fixtureValue(os.ReadFile(archive)))
						// Force the exclusive receipt extraction to fail without
						// changing the acknowledged archive.
						fixtureOK(os.Mkdir(filepath.Join(filepath.Dir(archive), "review.json"), 0700))
						return
					}
					cancel()
				}
			case "terminal-report-save", "terminal-nonzero-report-save", "terminal-report-read", "terminal-attach-loss", "terminal-partial-attach", "terminal-empty-attach", "terminal-zero-postflight", "terminal-nonzero-postflight":
				fault(scenario)
				expected = terminalRunning
			case "terminal-nonzero", "terminal-signal", "terminal-timeout", "terminal-launch-refusal", "terminal-preparation-refusal", "terminal-first-reused-root":
				fault(scenario)
				expected = terminalFailed
			case "unauthenticated-review":
				fault("terminal-unauthenticated-review")
				expected = terminalRunning
			}
			if scenario == "nonblocking" {
				// The canonical pending record is already visible at the sync
				// callback. Interrupt both the original write and replay here.
				failures := 0
				ledgerSync = func(path string) error {
					current := read()
					if current.last().State == terminalPending {
						failures++
						return errors.New("fixture interrupted ledger directory sync")
					}
					return syncDirectory(path)
				}
				for range 2 {
					got := run(refused, args...)
					if got.Evidence != "" || got.Receipt != "" || !strings.Contains(got.Reason, "fixture interrupted ledger directory sync") {
						t.Fatalf("exposed an actionable pending record: %+v", got)
					}
				}
				ledgerSync = nil
				pinned := read()
				launches := trace(*pinned.last())
				run(terminalPending, args...)
				if failures != 2 || !reflect.DeepEqual(pinned, read()) || trace(*pinned.last()) != launches {
					t.Fatal("directory sync recovery changed the pending verification")
				}
			}
			first := run(expected, args...)
			reviewerCaptured, reviewReceived, reviewAttached, reviewSync = nil, nil, nil, nil
			if slices.Contains([]string{"terminal-report-save", "terminal-nonzero-report-save", "terminal-report-read", "terminal-attach-loss", "terminal-partial-attach", "terminal-empty-attach", "terminal-zero-postflight", "terminal-nonzero-postflight"}, scenario) {
				a := assertRunning(first, []terminalAttempt{})
				before, initial := read(), trace(a)
				capture := filepath.Join(a.ownerDir(root), terminalReviewCaptureDir)
				path := filepath.Join(a.evidence(root), "review-correctness")
				archive := filepath.Join(capture, composeOutputArchive)
				raw := fixtureValue(os.ReadFile(archive))
				var unsaved []byte
				var receipt reviewReceipt
				if scenario == "terminal-empty-attach" {
					var failure string
					fixtureOK(readImplementationJSON(a.evidence(root), "failure.json", &failure))
					if len(raw) != 0 || !strings.Contains(failure, errTerminalAttachUnconfirmed.Error()) {
						t.Fatalf("fixture did not lose all archive bytes after dispatch: %d bytes, %s", len(raw), failure)
					}
					assertAbsent(t, filepath.Join(capture, composeBoundaryErrorFile))
					assertAbsent(t, filepath.Join(capture, "review.json"))
				} else if scenario == "terminal-attach-loss" || scenario == "terminal-partial-attach" {
					file := fixtureValue(os.Open(archive))
					complete := fixtureValue(completeComposeArchive(file, int64(len(raw))))
					fixtureOK(file.Close())
					if complete != (scenario == "terminal-attach-loss") ||
						!complete && !strings.Contains(initial, "fixture persisted guest exited with status 0 before attach failure") {
						t.Fatal("attach fixture did not establish the expected footer and independent exit state")
					}
					inspection := t.TempDir()
					fixtureOK(readComposeArchive(context.Background(), bytes.NewReader(raw), inspection, composeTurnOutputs("review.json"), nil))
					fixtureOK(readImplementationJSON(inspection, "review.json", &receipt))
					var report reviewResult
					fixtureOK(readImplementationJSON(inspection, "result.json", &report))
					reportBytes := fixtureValue(os.ReadFile(filepath.Join(inspection, "result.json")))
					if receipt.ReportSHA256 != digestBytes(reportBytes) || report.Candidate != d.Candidate ||
						len(report.Findings) != 1 || report.Findings[0].Location.Reference != "debug.txt" {
						t.Fatalf("failed attach lost the exact report: %+v", receipt)
					}
					var failure string
					fixtureOK(readImplementationJSON(a.evidence(root), "failure.json", &failure))
					if !strings.Contains(failure, "Compose transport failed") {
						t.Fatalf("did not fail at attach: %s", failure)
					}
					assertAbsent(t, filepath.Join(capture, "review.json"))
				} else if scenario == "terminal-zero-postflight" || scenario == "terminal-nonzero-postflight" {
					inspection := t.TempDir()
					outputs := composeTurnOutputs("review.json")
					outputs[composeBoundaryErrorFile] = smallFileLimit
					fixtureOK(readComposeArchive(context.Background(), bytes.NewReader(raw), inspection, outputs, nil))
					fixtureValue(readComposeBoundaryFailure(inspection))
					wantStderr := ""
					if scenario == "terminal-nonzero-postflight" {
						wantStderr = "fixture native failure\n"
					}
					if contents(t, filepath.Join(inspection, "result.json")) != terminalPostflightDiagnostic ||
						contents(t, filepath.Join(inspection, "stderr")) != wantStderr {
						t.Fatal("postflight refusal lost the exact failed-native diagnostics")
					}
					assertAbsent(t, filepath.Join(inspection, "review.json"))
					assertAbsent(t, filepath.Join(inspection, "native-status.json"))
				} else {
					marker := fixtureValue(readComposeBoundaryFailure(capture))
					fixtureOK(readImplementationJSON(capture, "review.json", &receipt))
					if !marker.ReviewReportSave {
						t.Fatalf("guest custody failure lost its marker: %+v", marker)
					}
					if scenario == "terminal-report-read" {
						if receipt.ReportSHA256 != "" {
							t.Fatal("read failure claimed a report digest")
						}
						assertAbsent(t, filepath.Join(capture, terminalUnsavedReviewReport))
					} else {
						var report reviewResult
						fixtureOK(readImplementationJSON(capture, terminalUnsavedReviewReport, &report))
						unsaved = fixtureValue(os.ReadFile(filepath.Join(capture, terminalUnsavedReviewReport)))
						wantDigest := digestBytes(unsaved)
						if scenario == "terminal-nonzero-report-save" {
							wantDigest = ""
							var native composeNativeStatus
							fixtureOK(readJSON(capture, "native-status.json", &native))
							fixtureOK(checkTerminalNativeReceipt(native, receipt))
							if native.Status != "exit" || native.Exit == nil || *native.Exit != 7 {
								t.Fatalf("save failure lost the observed native exit: %+v", native)
							}
						}
						if receipt.ReportSHA256 != wantDigest || report.Candidate != d.Candidate ||
							len(report.Findings) != 1 || report.Findings[0].Location.Reference != "debug.txt" {
							t.Fatalf("guest save failure lost custody: %+v", receipt)
						}
					}
				}
				if !removedTerminalOwner(owner(a)) || owner(a).Claims["review-correctness-complete"] ||
					strings.Count(initial, "review fixture ") != 2 || strings.Count(initial, "launch review-clear\n") != 2 {
					t.Fatalf("unresolved custody was not cleared or was qualified: %+v", owner(a))
				}
				assertAbsent(t, filepath.Join(path, "review.json"))
				assertAbsent(t, filepath.Join(path, terminalReviewerIdentityFile))
				assertAbsent(t, filepath.Join(a.evidence(root), "review-tests"))
				assertAbsent(t, filepath.Join(a.evidence(root), "measurement.json"))
				run(terminalRunning, append(args, "--retry")...)
				run(terminalRunning, args...)
				assertAbsent(t, filepath.Join(root, "accepted"))
				if unsaved != nil && !bytes.Equal(unsaved, fixtureValue(os.ReadFile(filepath.Join(capture, terminalUnsavedReviewReport)))) {
					t.Fatal("guest custody failure changed the retained report")
				}
				if !reflect.DeepEqual(before, read()) || trace(a) != initial ||
					!bytes.Equal(raw, fixtureValue(os.ReadFile(archive))) ||
					contents(t, legacyTrace) != oldOperations || !reflect.DeepEqual(original, snapshot()) {
					t.Fatal("custody failure settled, lost evidence, or relaunched")
				}
				return
			}
			if scenario == "completed-capture-extract" || scenario == "terminal-clear-loss" {
				a := assertRunning(first, []terminalAttempt{})
				before, initial := read(), trace(a)
				path := filepath.Join(a.evidence(root), "review-correctness")
				var failure string
				fixtureOK(readImplementationJSON(a.evidence(root), "failure.json", &failure))
				assertAbsent(t, filepath.Join(path, "review.json"))
				assertAbsent(t, filepath.Join(path, terminalReviewerIdentityFile))
				assertAbsent(t, filepath.Join(a.evidence(root), "measurement.json"))
				assertAbsent(t, filepath.Join(a.evidence(root), "review-tests"))
				wantFailure := "review.json: file exists"
				if scenario == "terminal-clear-loss" {
					wantFailure = "Compose transport failed before boundary results were confirmed: exit status 1"
				}
				o := owner(a)
				if !strings.Contains(failure, wantFailure) || !removedTerminalOwner(o) ||
					o.Claims["review-correctness-complete"] || strings.Count(initial, "review fixture ") != 2 ||
					strings.Count(initial, "launch review-clear\n") != 2 {
					t.Fatalf("%s did not leave the cleared capture unresolved (want %q): %s %+v", scenario, wantFailure, failure, o)
				}
				run(terminalRunning, append(args, "--retry")...)
				run(terminalRunning, args...)
				archive := filepath.Join(a.ownerDir(root), terminalReviewCaptureDir, composeOutputArchive)
				raw := fixtureValue(os.ReadFile(archive))
				if archiveDigest == "" || digestBytes(raw) != archiveDigest || len(received) != 4 {
					t.Fatal("acknowledged archive was lost or changed")
				}
				inspection := t.TempDir()
				fixtureOK(readComposeArchive(context.Background(), bytes.NewReader(raw), inspection, composeTurnOutputs("review.json"), nil))
				for name, want := range received {
					if !bytes.Equal(fixtureValue(os.ReadFile(filepath.Join(inspection, name))), want) {
						t.Fatalf("retained archive no longer contains exact %s", name)
					}
				}
				assertAbsent(t, filepath.Join(root, "accepted"))
				if !reflect.DeepEqual(before, read()) || trace(a) != initial ||
					contents(t, legacyTrace) != oldOperations || !reflect.DeepEqual(original, snapshot()) {
					t.Fatal("inspection changed the original job, settled, or relaunched")
				}
				return
			}
			if scenario == "completed-capture-sync" || scenario == "unauthenticated-review" {
				a := assertRunning(first, []terminalAttempt{})
				before, initial := read(), trace(a)
				path := filepath.Join(a.evidence(root), "review-correctness")
				stage := filepath.Join(a.ownerDir(root), terminalReviewCaptureDir)
				var failure string
				fixtureOK(readImplementationJSON(a.evidence(root), "failure.json", &failure))
				assertAbsent(t, filepath.Join(a.evidence(root), "measurement.json"))
				assertAbsent(t, filepath.Join(a.evidence(root), "review-tests"))
				if !removedTerminalOwner(owner(a)) || !owner(a).Claims["review-correctness-complete"] ||
					strings.Count(initial, "review fixture ") != 2 || strings.Count(initial, "launch review-clear\n") != 2 {
					t.Fatalf("did not stop with confirmed cleanup: %+v %s", owner(a), initial)
				}
				if scenario == "completed-capture-sync" {
					if syncFailures != 1 || len(received) != 4 || !strings.Contains(failure, "fixture interrupted reviewer identity directory sync") {
						t.Fatalf("did not interrupt publication of the captured finding: %s", failure)
					}
				} else {
					assertAbsent(t, filepath.Join(path, terminalReviewerIdentityFile))
					if !strings.Contains(failure, "native events do not establish a distinct review root") {
						t.Fatalf("did not reject the mismatched receipt: %s", failure)
					}
					for _, name := range []string{"review.json", "stdout", "stderr", "result.json"} {
						received[name] = fixtureValue(os.ReadFile(filepath.Join(path, name)))
					}
				}
				run(terminalRunning, append(args, "--retry")...)
				run(terminalRunning, args...)
				for name, want := range received {
					for _, dir := range []string{stage, path} {
						if !bytes.Equal(fixtureValue(os.ReadFile(filepath.Join(dir, name))), want) {
							t.Fatalf("unresolved %s changed %s", dir, name)
						}
					}
				}
				for name, want := range partialIdentity {
					if !bytes.Equal(fixtureValue(os.ReadFile(filepath.Join(path, name))), want) {
						t.Fatalf("unresolved publication changed %s", name)
					}
				}
				if !reflect.DeepEqual(before, read()) || trace(a) != initial {
					t.Fatal("unresolved capture settled or relaunched")
				}
				if contents(t, legacyTrace) != oldOperations || !reflect.DeepEqual(original, snapshot()) {
					t.Fatal("original job or publication state changed")
				}
				return
			}
			if first != run(expected, args...) {
				t.Fatal("launch replay changed")
			}
			ledger := read()
			a := *ledger.last()
			if a.Runner != digestBytes(current) || a.Charge < 1 || a.Reserved != a.Charge+a.Balance || a.Cleanup == "" {
				t.Fatalf("unsettled %+v", a)
			}
			initial := trace(a)
			if strings.Contains(initial, "launch turn") || strings.Count(initial, "launch check\n") != 2 {
				t.Fatal(initial)
			}
			if slices.Contains([]string{"terminal-nonzero", "terminal-signal", "terminal-timeout", "terminal-launch-refusal"}, scenario) {
				path := filepath.Join(a.evidence(root), "review-correctness")
				var native composeNativeStatus
				fixtureOK(readJSON(path, "native-status.json", &native))
				o := owner(a)
				evidence := "review.json"
				if scenario == "terminal-launch-refusal" {
					evidence = "blocked.json"
					assertAbsent(t, filepath.Join(path, "review.json"))
					if native.Status != "launch" || native.Exit != nil || native.Elapsed != 0 {
						t.Fatalf("unexpected launch status: %+v", native)
					}
				} else {
					var receipt reviewReceipt
					fixtureOK(readImplementationJSON(path, "review.json", &receipt))
					fixtureOK(checkTerminalNativeReceipt(native, receipt))
					if scenario == "terminal-timeout" || scenario == "terminal-signal" {
						assertAbsent(t, filepath.Join(path, "result.json"))
					}
					if scenario == "terminal-timeout" {
						var invocation jobRequest
						fixtureOK(readImplementationJSON(path, "invocation.json", &invocation))
						if native.Elapsed >= invocation.Seconds*1000 {
							t.Fatal("fixture did not exercise a supervisor elapsed time below the requested timeout")
						}
					}
					if scenario == "terminal-nonzero" && (native.Status != "exit" || string(receipt.NativeExit) != "7" ||
						!strings.Contains(contents(t, filepath.Join(path, "stderr")), "fixture native failure")) ||
						scenario == "terminal-signal" && (native.Status != "signal" || native.Exit != nil) ||
						scenario == "terminal-timeout" && (native.Status != "timeout" || native.Exit != nil) {
						t.Fatalf("unexpected native failure: %+v %+v", native, receipt)
					}
				}
				proof := fixtureValue(managedReviewCleanupFor(path, o, "review-correctness", evidence))
				fixtureOK(checkManagedReviewPhase(path, o, "review-correctness", proof))
				assertAbsent(t, filepath.Join(path, terminalReviewerIdentityFile))
				assertAbsent(t, filepath.Join(a.ownerDir(root), terminalReviewCaptureDir))
				assertAbsent(t, filepath.Join(root, "accepted"))
				if !removedTerminalOwner(o) || a.ElapsedMS <= 0 || a.Charge != implementationCharge(a.ElapsedMS, a.Reserved) ||
					len(a.Reviews) != 1 || strings.Count(initial, "launch review-turn\n") != 2 || a.Balance <= 0 {
					t.Fatalf("known native failure did not settle with its diagnostics: %+v", a)
				}
				if scenario != "terminal-launch-refusal" {
					retry := run(refused, append(args, "--retry")...)
					if !strings.Contains(retry.Reason, "unverified terminal reviewer identity") ||
						!strings.Contains(retry.Reason, errTerminalReviewFailed.Error()) {
						t.Fatalf("retry did not reach the native identity gate: %+v", retry)
					}
				}
				if run(terminalFailed, args...) != first || !reflect.DeepEqual(ledger, read()) || trace(a) != initial {
					t.Fatal("known native failure changed replay or launch trace")
				}
				if scenario == "terminal-launch-refusal" {
					fault("")
					run(terminalAccepted, append(args, "--retry")...)
					retried := read()
					last := retried.last()
					if len(retried.Attempts) != 2 || !reflect.DeepEqual(a, retried.Attempts[0]) ||
						last.Reserved != a.Balance || last.Invocation == a.Invocation || len(last.Reviews) != 3 ||
						strings.Count(trace(*last), "review fixture ") != 3 || trace(a) != initial {
						t.Fatalf("proven launch refusal did not admit exactly one fresh retry: %+v", retried)
					}
				}
				if contents(t, legacyTrace) != oldOperations || !reflect.DeepEqual(original, snapshot()) {
					t.Fatal("known native failure changed the original job")
				}
				return
			}
			if scenario == "terminal-preparation-refusal" || scenario == "terminal-first-reused-root" {
				pass, want := "complexity", "review effects lack a completed cleanup phase"
				if scenario == "terminal-first-reused-root" {
					pass, want = "correctness", errTerminalReviewRootReused.Error()
					var prior terminalReviewerIdentity
					var receipt reviewReceipt
					fixtureOK(readImplementationJSON(filepath.Join(a.evidence(root), "review-complexity"), terminalReviewerIdentityFile, &prior))
					fixtureOK(readImplementationJSON(filepath.Join(a.evidence(root), "review-correctness"), "review.json", &receipt))
					if receipt.Root != prior.Root || len(a.Reviews) != 1 {
						t.Fatalf("fixture did not exercise a first-attempt duplicate: %+v", a)
					}
				} else if strings.Contains(initial, "launch review-turn") || !owner(a).Claims["review-complexity"] ||
					owner(a).Claims["review-complexity-complete"] {
					t.Fatalf("fixture did not stop after the preparation claim: %s", initial)
				}
				assertAbsent(t, filepath.Join(a.evidence(root), reviewOperation(pass), terminalReviewerIdentityFile))
				retry := run(refused, append(args, "--retry")...)
				if !strings.Contains(retry.Reason, want) || a.Balance <= 0 || !removedTerminalOwner(owner(a)) ||
					run(terminalFailed, args...) != first || !reflect.DeepEqual(ledger, read()) || trace(a) != initial ||
					contents(t, legacyTrace) != oldOperations || !reflect.DeepEqual(original, snapshot()) {
					t.Fatalf("settled failure did not replay or reached a new launch: %+v", retry)
				}
				assertAbsent(t, filepath.Join(root, "accepted"))
				return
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
			} else if scenario == "retry-canceled-report-finding" || scenario == "cancel-completed-capture" || scenario == "cancel-completed-attach" {
				if scenario == "cancel-completed-capture" || scenario == "cancel-completed-attach" {
					path := filepath.Join(a.evidence(root), "review-correctness")
					var receipt reviewReceipt
					var status jobProcessStatus
					captured = new(terminalReviewerIdentity)
					fixtureOK(readImplementationJSON(path, "review.json", &receipt))
					fixtureOK(readImplementationJSON(path, "exit.json", &status))
					fixtureOK(readImplementationJSON(path, terminalReviewerIdentityFile, captured))
					proof := fixtureValue(managedReviewCleanupBinding(path, owner(a), "review-correctness"))
					fixtureOK(checkManagedReviewPhase(path, owner(a), "review-correctness", proof))
					want := terminalReviewerIdentity{proof, receipt.Root, receipt.Context.Checkout, receipt.Context.Private, digestBytes(received["stdout"])}
					if !status.Interrupted || status.successful() || *captured != want || len(received) != 4 ||
						strings.Count(initial, "review fixture ") != 2 || strings.Count(initial, "launch review-clear\n") != 2 {
						t.Fatalf("completed capture did not survive cancellation: %+v %+v %s", status, captured, initial)
					}
					for name, want := range received {
						if !bytes.Equal(fixtureValue(os.ReadFile(filepath.Join(path, name))), want) {
							t.Fatalf("publication changed %s", name)
						}
					}
					assertAbsent(t, filepath.Join(a.evidence(root), "review-tests"))
					assertAbsent(t, filepath.Join(a.ownerDir(root), terminalReviewCaptureDir))
				}
				retry := run(refused, append(args, "--retry")...)
				if scenario == "cancel-completed-capture" &&
					(first != run(terminalFailed, args...) || retry != run(refused, append(args, "--retry")...)) {
					t.Fatal("repeated inspection changed the recorded result")
				}
				if captured == nil || len(a.Reviews) != 1 || a.IncompleteReview != nil || a.Findings || a.Balance <= 0 ||
					!removedTerminalOwner(owner(a)) || !strings.Contains(retry.Reason, "failed attempt has a verified review finding") ||
					!reflect.DeepEqual(ledger, read()) || trace(a) != initial {
					t.Fatalf("retry did not veto the uncredited report's verified finding: %+v %+v", retry, a)
				}
				assertAbsent(t, filepath.Join(root, "accepted"))
				if contents(t, legacyTrace) != oldOperations || !reflect.DeepEqual(original, snapshot()) {
					t.Fatal("original job or publication state changed")
				}
				return
			} else if strings.HasPrefix(scenario, "retry-reused-") {
				incomplete := scenario == "retry-reused-incomplete-root"
				if a.Findings || a.Balance <= 0 || len(a.Reviews) != 1 ||
					(a.IncompleteReview != nil) != incomplete || incomplete && a.IncompleteReview.Pass != "correctness" ||
					!removedTerminalOwner(owner(a)) || strings.Count(initial, "review fixture ") != 2 {
					t.Fatalf("first attempt qualified an unfinished review or lost retry eligibility: %+v", a)
				}
				assertAbsent(t, filepath.Join(root, "accepted"))
				path := filepath.Join(a.evidence(root), "review-correctness")
				var identity terminalReviewerIdentity
				var firstReview, retryReview reviewReceipt
				fixtureOK(readImplementationJSON(path, terminalReviewerIdentityFile, &identity))
				fixtureOK(readImplementationJSON(path, "review.json", &firstReview))
				proof := fixtureValue(managedReviewCleanupBinding(path, owner(a), "review-correctness"))
				fixtureOK(checkManagedReviewPhase(path, owner(a), "review-correctness", proof))
				if identity != (terminalReviewerIdentity{proof, firstReview.Root, firstReview.Context.Checkout, firstReview.Context.Private, digestBytes(fixtureValue(os.ReadFile(filepath.Join(path, "stdout"))))}) ||
					identity.Root == "" || !incomplete && (captured == nil || *captured != identity) {
					t.Fatalf("first attempt lacks the exact authenticated identity: %+v", identity)
				}
				switch scenario {
				case "retry-reused-empty-report-root":
					if len(fixtureValue(os.ReadFile(filepath.Join(path, "result.json")))) != 0 ||
						firstReview.ReportSHA256 != digestBytes(nil) {
						t.Fatal("empty report lost its exact digest-bound evidence")
					}
				case "retry-reused-malformed-root":
					if contents(t, filepath.Join(path, "result.json")) != "{" || !fixtureValue(os.Stat(filepath.Join(a.evidence(root), "failure.json"))).IsDir() {
						t.Fatal("fixture did not retain a malformed report with an unwritable diagnostic")
					}
				case "retry-reused-missing-report-root":
					assertAbsent(t, filepath.Join(path, "result.json"))
				case "retry-reused-oversized-report-root", "retry-reused-nonregular-report-root":
					assertAbsent(t, filepath.Join(path, "result.json"))
					if firstReview.ReportSHA256 != "" || firstReview.NativeStatus != "exit" || string(firstReview.NativeExit) != "0" {
						t.Fatalf("rejected output did not preserve a receipt for the successful native exit without a report digest: %+v", firstReview)
					}
				case "retry-reused-canceled-root":
					var failure string
					fixtureOK(readImplementationJSON(a.evidence(root), "failure.json", &failure))
					if failure != context.Canceled.Error() {
						t.Fatalf("expected cancellation at the identity boundary, got %q", failure)
					}
					identityFile := filepath.Join(path, terminalReviewerIdentityFile)
					fixtureOK(os.Rename(identityFile, identityFile+".held"))
					run(refused, append(args, "--retry")...)
					fixtureOK(os.Rename(identityFile+".held", identityFile))
					if !reflect.DeepEqual(ledger, read()) || trace(a) != initial {
						t.Fatal("missing identity admitted a retry")
					}
				}
				fault("terminal-reuse-root:" + identity.Root)
				retry := append(args, "--retry")
				failed := run(terminalFailed, retry...)
				settled := read()
				last := *settled.last()
				if len(settled.Attempts) != 2 || !reflect.DeepEqual(a, settled.Attempts[0]) || last.ElapsedMS <= 0 ||
					last.Charge != implementationCharge(last.ElapsedMS, last.Reserved) || last.Cleanup == "" || len(last.Reviews) != 1 {
					t.Fatalf("reused root lost known accounting: %+v", last)
				}
				var failure string
				fixtureOK(readImplementationJSON(last.evidence(root), "failure.json", &failure))
				fixtureOK(readImplementationJSON(filepath.Join(last.evidence(root), "review-correctness"), "review.json", &retryReview))
				assertAbsent(t, filepath.Join(last.evidence(root), "review-correctness", terminalReviewerIdentityFile))
				retryTrace := trace(last)
				if last.Reserved != a.Balance || last.Decision.Candidate != a.Decision.Candidate ||
					last.Invocation == a.Invocation || firstReview.Root == "" || retryReview.Root != firstReview.Root ||
					retryReview.Context.Checkout == firstReview.Context.Checkout || retryReview.Context.Private == firstReview.Context.Private ||
					!strings.Contains(failure, "native events do not establish a distinct review root") ||
					!removedTerminalOwner(owner(last)) || strings.Count(retryTrace, "launch check\n") != 2 ||
					strings.Contains(retryTrace, "launch turn") || strings.Count(retryTrace, "review fixture ") != 2 {
					t.Fatalf("retry qualified the reused reviewer or failed to clean up: %s %+v", failure, last)
				}
				if run(terminalFailed, retry...) != failed || !reflect.DeepEqual(settled, read()) || trace(a) != initial ||
					trace(last) != retryTrace || fixtureValue(a.evidenceDigest(context.Background(), root)) != a.Evidence {
					t.Fatal("failed retry replay changed evidence")
				}
				assertAbsent(t, filepath.Join(root, "accepted"))
				if contents(t, legacyTrace) != oldOperations || !reflect.DeepEqual(original, snapshot()) {
					t.Fatal("original job or publication state changed")
				}
				return
			} else if scenario == "retry" || scenario == "uncertain" || scenario == "retry-canceled-clean-report" {
				fault("")
				if scenario == "uncertain" {
					// Simulate a controller interruption after removal, before elapsed time was saved.
					ledger.Attempts[0] = terminalAttempt{terminalInput: a.terminalInput, State: terminalRunning, EvidenceDir: a.EvidenceDir}
					fixtureOK(os.Remove(filepath.Join(a.evidence(root), "measurement.json")))
					fixtureOK((cli{}).saveTerminalRecord(root, ledger))
					run(terminalFailed, args...)
					if read().Attempts[0].Balance != 0 {
						t.Fatal("unverified time refunded")
					}
					run(refused, append(args, "--retry")...)
					assertAbsent(t, filepath.Join(root, "accepted"))
					return
				}
				if scenario == "retry-canceled-clean-report" {
					var status jobProcessStatus
					fixtureOK(readImplementationJSON(filepath.Join(a.evidence(root), "review-tests"), "exit.json", &status))
					if captured == nil || !status.Interrupted || len(a.Reviews) != 2 || a.IncompleteReview != nil || a.Findings || a.Balance <= 0 ||
						!removedTerminalOwner(owner(a)) {
						t.Fatalf("canceled clean final report qualified or lost its retry eligibility: %+v", a)
					}
					assertAbsent(t, filepath.Join(root, "accepted"))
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
					if a.IncompleteReview == nil || len(a.Reviews) != 1 || !reflect.DeepEqual(a, receipt.Attempts[0]) {
						t.Fatal("fresh retry did not preserve the first incomplete attempt")
					}
				}
				if scenario == "retry" || scenario == "retry-canceled-clean-report" {
					run(terminalAccepted, append(args, "--retry")...)
					if !reflect.DeepEqual(a, receipt.Attempts[0]) {
						t.Fatal("fresh retry changed the earlier attempt")
					}
					passes := reviewPasses[:2]
					if scenario == "retry-canceled-clean-report" {
						passes = reviewPasses[:]
					}
					for _, pass := range passes {
						var prior, fresh terminalReviewerIdentity
						fixtureOK(readImplementationJSON(filepath.Join(a.evidence(root), reviewOperation(pass)), terminalReviewerIdentityFile, &prior))
						fixtureOK(readImplementationJSON(filepath.Join(last.evidence(root), reviewOperation(pass)), terminalReviewerIdentityFile, &fresh))
						if prior.Root == fresh.Root || prior.View == fresh.View || prior.Home == fresh.Home {
							t.Fatalf("fresh retry reused %s reviewer identity", pass)
						}
					}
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

// Substitute a guest archive at fake Docker attach, before the production
// transfer reader and host capture process the result.
func (f composeDockerFixture) terminalCheckTransfer(g composeGuestRun, output io.Writer) error {
	ctx := context.Background()
	fault := f.reviewFault()
	var captured bytes.Buffer
	if err := (cli{in: os.Stdin, out: &captured, err: os.Stderr}).runComposeGuest(g); err != nil {
		return err
	}
	switch fault {
	case "terminal-wrong-position", "terminal-wrong-intent", "terminal-failed-transfer", "terminal-wrong-check-metadata":
		return f.alterTerminalCheckTransfer(ctx, g, &captured, output, fault)
	}
	saved := filepath.Join(os.Getenv(composeFixtureBaseEnv), "terminal-prior-check.tar")
	if fault == "terminal-save-check" {
		file, err := os.OpenFile(saved, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err == nil {
			_, err := file.Write(captured.Bytes())
			if err := errors.Join(err, file.Close()); err != nil {
				return err
			}
		} else if !errors.Is(err, os.ErrExist) {
			return err
		}
	} else {
		prior, err := os.ReadFile(saved)
		if err != nil {
			return err
		}
		_, err = output.Write(prior)
		return err
	}
	_, err := captured.WriteTo(output)
	return err
}

// Preserve the first check's real exit and streams while changing its
// dispatch identity or returning it with an offline boundary failure.
func (f composeDockerFixture) alterTerminalCheckTransfer(ctx context.Context, g composeGuestRun, captured io.Reader, output io.Writer, fault string) error {
	var state composeGuestState
	if err := readJSON(g.private(), "state.json", &state); err != nil {
		return err
	}
	if state.Terminal == "" || state.TerminalNext != 1 || len(state.TerminalPlan) < 2 {
		return errors.New("fixture did not complete the first seeded terminal check")
	}
	dir, err := os.MkdirTemp(f.home, "check-result-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	stdout, stderr := implementationLog(0, "stdout"), implementationLog(0, "stderr")
	var metrics composeTaskEvidence
	if err := readComposeArchive(ctx, captured, dir, map[string]int64{
		"check.json": smallFileLimit, stdout: implementationByteLimit, stderr: implementationByteLimit,
	}, &metrics); err != nil {
		return err
	}
	var result composeCheckTransfer
	if err := readJSON(dir, "check.json", &result); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	verdict, err := verifyImplementationCheck(ctx, root, 0, state.TerminalPlan[0], result.Receipt)
	if err != nil {
		return err
	}
	if verdict != "passed" || result.Receipt.Revision != state.Candidate ||
		result.Receipt.TerminalDispatch != terminalCheckDispatch(state.Terminal, state.Owner, 0, state.Candidate) {
		return errors.New("fixture did not capture a valid first terminal check receipt")
	}
	switch fault {
	case "terminal-wrong-position":
		result.Receipt.TerminalDispatch = terminalCheckDispatch(state.Terminal, state.Owner, 1, state.Candidate)
	case "terminal-wrong-intent":
		intent := digestBytes([]byte(state.Terminal + "-other-invocation"))
		result.Receipt.TerminalDispatch = terminalCheckDispatch(intent, state.Owner, 0, state.Candidate)
	case "terminal-wrong-check-metadata":
		result.Receipt.InputsVerified = false
	}
	if fault != "terminal-failed-transfer" {
		if err := replaceJSON(dir, "check.json", ".receipt-", result, false); err != nil {
			return err
		}
	}
	files := map[string]composeTransferFile{
		"check.json": composeLocalFile(filepath.Join(dir, "check.json")),
		stdout:       composeLocalFile(filepath.Join(dir, stdout)),
		stderr:       composeLocalFile(filepath.Join(dir, stderr)),
	}
	if fault == "terminal-failed-transfer" {
		if err := saveJSON(dir, composeBoundaryErrorFile, composeBoundaryFailure{Offline: composeGuestCheckInputs}); err != nil {
			return err
		}
		files[composeBoundaryErrorFile] = composeLocalFile(filepath.Join(dir, composeBoundaryErrorFile))
	}
	return writeComposeArchive(ctx, output, files, metrics)
}
