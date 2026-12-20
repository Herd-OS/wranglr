package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func runCollectCLI(t *testing.T, f fixture, args ...string) ([]byte, string, int) {
	t.Helper()
	cmd := exec.Command(f.tool, append([]string{"fixture-cli", "job", "collect"}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.Output()
	if err == nil {
		return stdout, stderr.String(), 0
	}
	exit, ok := err.(*exec.ExitError)
	if !ok {
		t.Fatal(err)
	}
	return stdout, stderr.String(), exit.ExitCode()
}

func deliveryCheckoutState(t *testing.T, checkout string) []string {
	t.Helper()
	state := []string{
		git(t, checkout, "--no-optional-locks", "status", "--porcelain=v1", "--untracked-files=all", "--ignored"),
		git(t, checkout, "show-ref"),
	}
	for _, name := range []string{"index", "config", "HEAD"} {
		state = append(state, contents(t, filepath.Join(checkout, ".git", name)))
	}
	return state
}

func assertCollectIsolation(t *testing.T, f fixture, a approvedPlan) {
	t.Helper()
	source := deliveryCheckoutState(t, a.Source)
	plan := deliveryCheckoutState(t, a.Checkout)
	calls := jobCalls(t, f, a.JobID)
	t.Cleanup(func() {
		if !slices.Equal(source, deliveryCheckoutState(t, a.Source)) ||
			!slices.Equal(plan, deliveryCheckoutState(t, a.Checkout)) {
			t.Error("collect changed the source or planning checkout")
		}
		if !slices.Equal(calls, jobCalls(t, f, a.JobID)) {
			t.Error("collect invoked the cookbook or native fixture")
		}
		left, err := filepath.Glob(filepath.Join(a.directory(), ".delivery-*"))
		if err != nil || len(left) != 0 {
			t.Errorf("left delivery scratch %v: %v", left, err)
		}
	})
}

func TestJobCollectReviewedCandidates(t *testing.T) {
	for _, tc := range []struct {
		name, config, fault, outcome, checkOutput string
	}{
		{"clean empty plan", reviewFixtureConfig, "", "reviews_complete_no_findings", ""},
		{"unchanged resolution", resolutionFixtureConfig, "resolution-unchanged", resolutionDone, "intermediate\n"},
		{"changed resolution after repair", resolutionFixtureConfig, "", resolutionDone, "corrected\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := strings.Replace(tc.config, "intermediate) exit 1;; final)", "intermediate|corrected|final)", 1)
			repair := tc.name == "changed resolution after repair"
			if repair {
				config = strings.Replace(tc.config, "final) exit 0", "final|corrected) exit 0", 1)
			}
			f, brief := sandboxFixture(t, "2", "success", config)
			brief.RequiredChecks = []string{}
			if tc.checkOutput != "" {
				brief.RequiredChecks = []string{"inspect value"}
			}
			a := approveImplementation(t, brief, 60, 2)
			logResolutionFailures(t, a)
			implementationFault(t, f, a, tc.fault)
			var status jobOutcome
			if repair {
				requireJobState(t, f, a.JobID, "run", 0, "repair_pending", "quiescent_retained", "--implement")
				status = requireJobState(t, f, a.JobID, "resume", 0, tc.outcome, "removed")
			} else {
				status = requireJobState(t, f, a.JobID, "run", 0, tc.outcome, "removed", "--implement")
			}
			collection := filepath.Join(status.EvidenceDir, "implementation-1", "collect")
			var baselineID string
			if repair {
				collection = filepath.Join(status.Resolution.Evidence, "resolution-collect")
				baseline := filepath.Join(status.EvidenceDir, "implementation-2", "collect")
				baselineID = fixtureValue(readCollectionReceipt(baseline)).Candidate
				if contents(t, filepath.Join(baseline, "check-0001.stdout")) != "final\n" ||
					status.Candidate == baselineID || status.Resolution.Baseline != baselineID {
					t.Fatal("fixture did not establish distinct checked revisions")
				}
			} else if tc.name == "unchanged resolution" && (status.Candidate != status.Resolution.Baseline || len(status.Resolution.Verification) != 1) {
				t.Fatal("fixture did not establish verified unchanged dispositions")
			}
			if tc.checkOutput != "" && contents(t, filepath.Join(collection, "check-0001.stdout")) != tc.checkOutput {
				t.Fatalf("fixture collected the wrong check output at %s", collection)
			}
			selected := fixtureValue(readCollectionReceipt(collection))
			if len(selected.Checks) != len(brief.RequiredChecks) {
				t.Fatal("selected receipt lacks the sealed check plan")
			}
			validation := "no_checks_required"
			for _, check := range selected.Checks {
				validation = "passed"
				if check.Revision != selected.Candidate {
					t.Fatalf("check %q bound to %s, want selected revision %s", check.Name, check.Revision, selected.Candidate)
				}
			}

			// The current setup is deliberately unusable. Collect has only frozen evidence.
			write(t, filepath.Join(f.p.personal, "wranglr.toml"), "broken current cookbook", 0600)
			assertCollectIsolation(t, f, a)
			hooks := t.TempDir()
			sentinel := filepath.Join(hooks, "fired")
			hook := "#!/bin/sh\nprintf '\\n' >" + shellArg(sentinel) + "\n"
			write(t, filepath.Join(hooks, "reference-transaction"), hook, 0700)
			write(t, filepath.Join(hooks, "post-checkout"), hook, 0700)
			t.Setenv("GIT_CONFIG_COUNT", "1")
			t.Setenv("GIT_CONFIG_KEY_0", "core.hooksPath")
			t.Setenv("GIT_CONFIG_VALUE_0", hooks)
			t.Setenv("GIT_TEMPLATE_DIR", t.TempDir())

			data, diag, code := runCollectCLI(t, f, a.JobID)
			if code != 0 || diag != "" {
				t.Fatalf("collect exit %d: %s, stdout %s", code, diag, data)
			}
			store := filepath.Join(a.directory(), "delivery.git")
			var result deliveryResult
			if err := decodeJobJSON(data, &result); err != nil {
				t.Fatal(err)
			}
			want := deliveryResult{a.JobID, store, a.branchRef(), a.BaseID, a.CommitID, a.SpecPath, digestBytes([]byte(fixtureSpec)),
				selected.Candidate, validation, tc.outcome, status.EvidenceDir, collection, ""}
			if result != want {
				t.Fatalf("delivery metadata %+v, want %+v", result, want)
			}
			if strings.Contains(string(data), `"owner_acceptance_receipt"`) {
				t.Fatalf("ordinary delivery acquired an acceptance receipt path: %s", data)
			}
			assertAbsent(t, filepath.Join(store, ownerAcceptanceReceiptFile))
			assertAbsent(t, sentinel)
			t.Setenv("GIT_CONFIG_COUNT", "0")
			assertDeliveryGit(t, result, a)
			if repair && (git(t, store, "rev-parse", result.Candidate+"^") != baselineID+"\n" ||
				git(t, store, "cat-file", "blob", result.Candidate+":application.txt") != "corrected\n") {
				t.Fatal("delivered correction did not extend the independently collected baseline")
			}

			// A Lead ref update is an independent object operation after import.
			git(t, store, "update-ref", result.TopicRef, result.SpecCommit, result.Candidate)
			requireCollectRefusal(t, f, a, store)
			if got := git(t, store, "rev-parse", "HEAD"); got != result.SpecCommit+"\n" {
				t.Fatalf("collect overwrote the moved topic: %s", got)
			}
		})
	}
}

func assertDeliveryGit(t *testing.T, result deliveryResult, a approvedPlan) {
	t.Helper()
	store := result.DeliveryGitDir
	for _, check := range []struct {
		args []string
		want string
	}{
		{[]string{"symbolic-ref", "--no-recurse", "HEAD"}, a.branchRef() + "\n"},
		{[]string{"for-each-ref", "--format=%(objectname) %(refname) %(symref)"}, result.Candidate + " " + a.branchRef() + " \n"},
		{[]string{"rev-parse", "--is-bare-repository", "--show-object-format"}, "true\n" + git(t, a.Checkout, "rev-parse", "--show-object-format")},
		{[]string{"rev-list", "--parents", "-n", "1", a.CommitID}, a.CommitID + " " + a.BaseID + "\n"},
		{[]string{"cat-file", "blob", result.Candidate + ":" + a.SpecPath}, fixtureSpec},
	} {
		if got := git(t, store, check.args...); got != check.want {
			t.Fatalf("git %v = %q, want %q", check.args, got, check.want)
		}
	}
	git(t, store, "merge-base", "--is-ancestor", a.CommitID, result.Candidate)
	git(t, store, "fsck", "--strict")
	assertAbsent(t, filepath.Join(store, "index"))
	assertAbsent(t, filepath.Join(store, "hooks"))
	assertAbsent(t, filepath.Join(store, "objects", "info", "alternates"))
}

func requireCollectRefusal(t *testing.T, f fixture, a approvedPlan, diagnostic string) {
	t.Helper()
	if output, diag, code := runCollectCLI(t, f, a.JobID); code != 1 || len(output) != 0 || !strings.Contains(diag, diagnostic) {
		t.Fatalf("expected collect refusal containing %q: exit %d stdout %s stderr %s", diagnostic, code, output, diag)
	}
}

func TestJobCollectNonDeliverableOutcomes(t *testing.T) {
	for _, tc := range []struct {
		config, fault, outcome, boundary, diagnostic string
		code                                         int
	}{
		{implementationFixtureConfig, "", "ready", "removed", "must support focused", 0},
		{reviewFixtureConfig, "review-gaps", "reviews_incomplete", "removed", "no deliverable", 1},
		{reviewFixtureConfig, "review-corrupt-later", "reviews_complete_with_findings", "removed", "without exact owner acceptance", 0},
		{resolutionFixtureConfig, "resolution-lost", resolutionBlocked, "quiescent_retained", "confirmed removal", 1},
		{resolutionFixtureConfig, "", resolutionBlocked, "removed", "no deliverable", 1},
		{reviewFixtureConfig, "lost-stop", "ambiguous", "unknown", "confirmed removal", 1},
	} {
		t.Run(tc.outcome+"/"+tc.fault, func(t *testing.T) {
			config := strings.Replace(tc.config, "intermediate) exit 1;; final)", "intermediate|final)", 1)
			f, brief := sandboxFixture(t, "2", "success", config)
			brief.RequiredChecks = []string{"inspect value"}
			a := approveImplementation(t, brief, 60, 1)
			implementationFault(t, f, a, tc.fault)
			status := requireJobState(t, f, a.JobID, "run", tc.code, tc.outcome, tc.boundary, "--implement")
			if status.Candidate == "" {
				t.Fatal("fixture did not retain an advisory candidate")
			}
			if tc.boundary == "quiescent_retained" {
				requireJobState(t, f, a.JobID, "stop", 0, "stopped", "removed")
			}
			assertCollectIsolation(t, f, a)
			requireCollectRefusal(t, f, a, tc.diagnostic)
			assertAbsent(t, filepath.Join(a.directory(), "delivery.git"))
		})
	}
}

func TestJobCollectRejectsUnboundOrCorruptEvidence(t *testing.T) {
	config := strings.Replace(reviewFixtureConfig, "intermediate) exit 1;; final)", "intermediate|final)", 1)
	f, brief := sandboxFixture(t, "2", "success", config)
	brief.RequiredChecks = []string{"inspect value"}
	a := approveImplementation(t, brief, 60, 1)
	status := requireJobState(t, f, a.JobID, "run", 0, "reviews_complete_no_findings", "removed", "--implement")
	record := readExecution(t, a)
	cleanup := fixtureValue(record.readCleanup(a.directory()))
	collection := filepath.Join(status.EvidenceDir, "implementation-1", "collect")
	bundle := filepath.Join(collection, "candidate.bundle")
	receipt := filepath.Join(collection, "collected.json")
	cleanDir := filepath.Join(status.EvidenceDir, cleanup.Receipt)
	replace := func(t *testing.T, path, value string) {
		t.Helper()
		original := contents(t, path)
		mode := fixtureValue(os.Stat(path)).Mode().Perm()
		write(t, path, value, mode)
		t.Cleanup(func() { write(t, path, original, mode) })
	}
	sparseReplacement := func(t *testing.T, path string) {
		t.Helper()
		replace(t, path, "")
		fixtureOK(os.Truncate(path, implementationByteLimit+1))
	}
	for _, tc := range []struct {
		name, diag string
		change     func(*testing.T)
	}{
		{"status-looking data", "invalid execution.json", func(t *testing.T) {
			replace(t, filepath.Join(a.directory(), jobRecordFile), fmt.Sprintf(`{"job_id":%q,"outcome":%q,"candidate":%q}`, a.JobID, status.Outcome, status.Candidate))
		}},
		{"active", "finished implementation", func(t *testing.T) {
			active := readExecution(t, a)
			active.Stage, active.Outcome, active.Implementation.BoundaryDisposition = "review", "pending", ""
			replace(t, filepath.Join(a.directory(), jobRecordFile), string(fixtureValue(encodeRecipeRequest(active))))
		}},
		{"cleanup receipt", "permanent fencing", func(t *testing.T) {
			var destroyed implementationDestroyed
			fixtureOK(readImplementationJSON(cleanDir, "stopped.json", &destroyed))
			destroyed.Fenced = false
			replace(t, filepath.Join(cleanDir, "stopped.json"), string(fixtureValue(encodeRecipeRequest(destroyed))))
		}},
		{"review cleanup receipt", "review resource removal", func(t *testing.T) {
			var destroyed implementationDestroyed
			fixtureOK(readImplementationJSON(cleanDir, "stopped.json", &destroyed))
			destroyed.ReviewsRemoved = false
			replace(t, filepath.Join(cleanDir, "stopped.json"), string(fixtureValue(encodeRecipeRequest(destroyed))))
		}},
		{"cleanup invocation", "destructive cleanup invocation", func(t *testing.T) {
			replace(t, filepath.Join(cleanDir, "invocation.json"), "{}")
		}},
		{"orphaned recheck", "orphaned implementation recheck", func(t *testing.T) {
			orphan := filepath.Join(filepath.Dir(collection), "recheck")
			fixtureOK(os.Mkdir(orphan, 0700))
			t.Cleanup(func() { fixtureOK(os.Remove(orphan)) })
		}},
		{"unexpected collection artifact", "unexpected or oversized implementation artifact", func(t *testing.T) {
			extra := filepath.Join(collection, "unexpected")
			write(t, extra, "unexpected capture", 0600)
			t.Cleanup(func() { fixtureOK(os.Remove(extra)) })
		}},
		{"oversized writer stream", "unexpected or oversized implementation artifact", func(t *testing.T) {
			sparseReplacement(t, filepath.Join(filepath.Dir(collection), "turn", "stderr"))
		}},
		{"oversized frozen cookbook input", "within the transfer limit", func(t *testing.T) {
			sparseReplacement(t, filepath.Join(record.CookbookDir, "recipe"))
		}},
		{"oversized frozen review asset", "within the transfer limit", func(t *testing.T) {
			sparseReplacement(t, filepath.Join(record.EvidenceDir, "review-assets", "SKILL.md"))
		}},
		{"missing check receipts", "approved check sequence", func(t *testing.T) {
			observed := fixtureValue(readCollectionReceipt(collection))
			observed.Checks = []implementationCheckReceipt{}
			replace(t, receipt, string(fixtureValue(encodeRecipeRequest(observed))))
		}},
		{"wrong check revision", "invalid check 1", func(t *testing.T) {
			observed := fixtureValue(readCollectionReceipt(collection))
			observed.Checks[0].Revision = a.CommitID
			replace(t, receipt, string(fixtureValue(encodeRecipeRequest(observed))))
		}},
		{"check bytes", "recorded byte count and digest", func(t *testing.T) {
			replace(t, filepath.Join(collection, "check-0001.stdout"), "changed stream")
		}},
		{"report bytes", "review report missing", func(t *testing.T) {
			replace(t, filepath.Join(status.Reviews[0].Evidence, "result.json"), "{}")
		}},
		{"mismatched bundle", "bundle receipt", func(t *testing.T) {
			replace(t, bundle, "substituted bytes")
		}},
		{"linked bundle", "unexpected or oversized implementation artifact", func(t *testing.T) {
			target := filepath.Join(t.TempDir(), "fixture")
			fixtureOK(os.Rename(bundle, target))
			fixtureOK(os.Symlink(target, bundle))
			t.Cleanup(func() {
				fixtureOK(os.Remove(bundle))
				fixtureOK(os.Rename(target, bundle))
			})
		}},
		{"busy", "busy", func(t *testing.T) {
			_, unlock, err := lockJob(a.JobID)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(unlock)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.change(t)
			assertCollectIsolation(t, f, a)
			requireCollectRefusal(t, f, a, tc.diag)
			assertAbsent(t, filepath.Join(a.directory(), "delivery.git"))
		})
	}

	t.Run("existing empty destination", func(t *testing.T) {
		destination := filepath.Join(a.directory(), "delivery.git")
		fixtureOK(os.Mkdir(destination, 0700))
		before := fixtureValue(os.Stat(destination))
		assertCollectIsolation(t, f, a)
		requireCollectRefusal(t, f, a, destination)
		after := fixtureValue(os.Stat(destination))
		entries := fixtureValue(os.ReadDir(destination))
		if !os.SameFile(before, after) || len(entries) != 0 {
			t.Fatal("collect overwrote an incomplete destination")
		}
	})
}

func TestJobCollectConsumesBoundBundleBytes(t *testing.T) {
	f, brief := sandboxFixture(t, "2", "success", reviewFixtureConfig)
	brief.RequiredChecks = []string{}
	a := approveImplementation(t, brief, 60, 1)
	status := requireJobState(t, f, a.JobID, "run", 0, "reviews_complete_no_findings", "removed", "--implement")
	assertCollectIsolation(t, f, a)
	baselineBundle := filepath.Join(status.EvidenceDir, "implementation-1", "collect", "candidate.bundle")
	approvalBundle := filepath.Join(status.EvidenceDir, "approved.bundle")
	installPlanGitShim(t, `
for fixture_arg do
  if [ "$fixture_arg" = init ]; then
    printf 'substituted candidate bytes' >`+shellArg(baselineBundle)+`
    printf 'substituted approval bytes' >`+shellArg(approvalBundle)+`
    break
  fi
done`)
	data, diag, code := runCollectCLI(t, f, a.JobID)
	if code != 0 || diag != "" {
		t.Fatalf("expected the already bound snapshots to import: %s %s", data, diag)
	}
	var result deliveryResult
	fixtureOK(decodeJobJSON(data, &result))
	if result.Candidate != status.Candidate || contents(t, baselineBundle) != "substituted candidate bytes" ||
		contents(t, approvalBundle) != "substituted approval bytes" {
		t.Fatal("bundle substitution fixture did not exercise point of use")
	}
	assertDeliveryGit(t, result, a)
}

func TestSnapshotDeliveryBundleRejectsReplacementBytes(t *testing.T) {
	source := t.TempDir()
	for _, name := range []string{"approved.bundle", "candidate.bundle"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(source, name)
			original := "original recorded bytes"
			write(t, path, original, 0600)
			expected := digestBytes([]byte(contents(t, path)))
			write(t, path, "modified recorded bytes", 0600)
			err := snapshotDeliveryBundle(context.Background(), source, filepath.Join(t.TempDir(), name), expected)
			if err == nil || !strings.Contains(err.Error(), "changed before import") {
				t.Fatalf("replacement accepted despite the original recorded digest: %v", err)
			}
		})
	}
}

func TestJobCollectPreservesDestinationCreatedBeforePromotion(t *testing.T) {
	f, brief := sandboxFixture(t, "2", "success", reviewFixtureConfig)
	brief.RequiredChecks = []string{}
	a := approveImplementation(t, brief, 60, 1)
	requireJobState(t, f, a.JobID, "run", 0, "reviews_complete_no_findings", "removed", "--implement")
	assertCollectIsolation(t, f, a)
	empty := filepath.Join(a.directory(), "fixture-empty")
	fixtureOK(os.Mkdir(empty, 0700))
	before := fixtureValue(os.Stat(empty))
	store := filepath.Join(a.directory(), "delivery.git")
	installPlanGitShim(t, `
case "$*" in
  *"symbolic-ref --no-recurse HEAD") mv `+shellArg(empty)+` `+shellArg(store)+` || exit 1 ;;
esac`)
	requireCollectRefusal(t, f, a, "install delivery repository at "+store)
	after := fixtureValue(os.Stat(store))
	if !os.SameFile(before, after) || len(fixtureValue(os.ReadDir(store))) != 0 {
		t.Fatal("promotion replaced the destination that appeared after the initial absence check")
	}
}

func TestJobCollectUsage(t *testing.T) {
	var out, diag bytes.Buffer
	c := cli{out: &out, err: &diag}
	if code := c.run([]string{"job", "--help"}); code != 0 || !strings.Contains(out.String(), "job collect JOB_ID [--owner-acceptance FILE | --for-draft]") {
		t.Fatalf("collect missing from job help: %d %s", code, &out)
	}
	for _, args := range [][]string{
		{"job", "collect"}, {"job", "collect", "plan-id", "--publish"},
		{"job", "collect", "plan-id", "--owner-acceptance"},
		{"job", "collect", "plan-id", "--owner-acceptance", ""},
		{"job", "collect", "plan-id", "--owner-acceptance", "file", "--owner-acceptance", "file"},
		{"job", "collect", "plan-id", "--for-draft", "--owner-acceptance", "file"},
		{"job", "collect", "plan-id", "--owner-acceptance", "file", "--for-draft"},
		{"job", "collect", "plan-id", "--owner-acceptance", "--for-draft"},
		{"job", "collect", "plan-id", "--for-draft", "--for-draft"},
		{"job", "collect", "--for-draft", "plan-id"},
		{"job", "collect", "plan-id", "--for-draft", "true"},
		{"job", "collect", "plan-id", "--for-draft=true"},
	} {
		out.Reset()
		diag.Reset()
		if code := c.run(args); code != 2 || out.Len() != 0 || !strings.Contains(diag.String(), "job collect JOB_ID") {
			t.Fatalf("unexpected syntax handling for %s: %d %s %s", args, code, &out, &diag)
		}
	}
}

func TestJobCollectForDraft(t *testing.T) {
	requireOwnerFixtureHost(t)
	f, brief := managedPlanningFixtureWithReviews(t, true, []string{"verify", "literal"})
	brief.DraftIntent = fixtureDraftIntent(brief)
	// Replay a grant issued before private pre-draft repair.
	brief.Limits = planningLimits{new(int64(0)), new(int64(82)), ""}
	var prepared preparedPlan
	planSuccess(t, brief, &prepared, "prepare")
	writeDraft(t, prepared, fixtureSpec)
	decision := reviewDraft(t, prepared)
	fixtureOK(os.Remove(filepath.Join(prepared.directory(), draftReviewFile)))
	decision.DraftReviewSHA256 = draftReviewHash(prepared.legacyRoundsDigest(decision.Binding))
	decision.Consumption = planningConsumption{new(int64(0)), new(int64(22))}
	var a approvedPlan
	planSuccess(t, decision, &a, "seal", prepared.JobID)
	dir := a.directory()
	store := filepath.Join(dir, "delivery.git")
	write(t, filepath.Join(dir, "fixture-candidate"), "final", 0600)
	write(t, filepath.Join(dir, "fixture-review-fault"), "draft-findings", 0600)
	requireJobState(t, f, a.JobID, "run", 0, ownerFindingsOutcome, "removed", "--implement")
	status := requireJobState(t, f, a.JobID, "status", 0, ownerFindingsOutcome, "removed")
	if status.Validation != "passed" || len(status.Reviews) != 3 {
		t.Fatalf("fixture lacks verified checks and reviews: %+v", status)
	}
	tests := status.Reviews[2]
	if tests.Pass != "tests" || tests.Report == nil || len(tests.Report.Findings) != 1 {
		t.Fatalf("fixture lacks an unresolved test finding: %+v", tests)
	}
	assertCollectIsolation(t, f, a)
	assertOwnerFixtureEvidenceUnchanged(t, a)
	requireCollectRefusal(t, f, a, "without exact owner acceptance")
	assertAbsent(t, store)

	t.Run("drifted review report", func(t *testing.T) {
		path := filepath.Join(tests.Evidence, "result.json")
		original := contents(t, path)
		t.Cleanup(func() { write(t, path, original, 0600) })
		drifted := strings.Replace(original, "one fixed value", "a new value", 1)
		if drifted == original {
			t.Fatal("fixture report was not changed")
		}
		write(t, path, drifted, 0600)
		requireDraftCollectRefusal(t, f, a, "review tests evidence or timing changed")
	})

	data, diag, code := runCollectCLI(t, f, a.JobID, "--for-draft")
	if code != 0 || diag != "" {
		t.Fatalf("draft collect exit %d: %s, stdout %s", code, diag, data)
	}
	var result deliveryResult
	fixtureOK(decodeJobJSON(data, &result))
	var fields map[string]json.RawMessage
	fixtureOK(json.Unmarshal(data, &fields))
	want := deliveryResult{
		JobID: a.JobID, DeliveryGitDir: store, TopicRef: a.branchRef(), BaseID: a.BaseID,
		SpecCommit: a.CommitID, SpecPath: a.SpecPath, SpecSHA256: a.binding().SpecSHA256,
		Candidate: status.Candidate, Validation: "passed", Outcome: ownerFindingsOutcome, EvidenceDir: status.EvidenceDir,
		CollectionDir: filepath.Join(status.EvidenceDir, "implementation-1", "collect"),
	}
	if result != want || len(fields) != 12 {
		t.Fatalf("draft delivery JSON %s, want %+v with 12 fields", data, want)
	}
	assertDeliveryGit(t, result, a)
	assertAbsent(t, filepath.Join(store, ownerAcceptanceReceiptFile))
}

func TestJobCollectForDraftRejectsLocalSealWithIntent(t *testing.T) {
	requireOwnerFixtureHost(t)
	f, brief := managedPlanningFixtureWithReviews(t, true, []string{"verify", "literal"})
	brief.DraftIntent = fixtureDraftIntent(brief)
	brief.Limits.CorrectionsPerCategory = new(int64(0))
	var job preparedPlan
	planSuccess(t, brief, &job, "prepare")
	writeDraft(t, job, fixtureSpec)
	approval := reviewDraft(t, job)
	approval.DraftReviewSHA256 = ""
	var a approvedPlan
	planSuccess(t, approval, &a, "seal", job.JobID)
	write(t, filepath.Join(a.directory(), "fixture-candidate"), "final", 0600)
	write(t, filepath.Join(a.directory(), "fixture-review-fault"), "draft-findings", 0600)
	requireJobState(t, f, a.JobID, "run", 0, ownerFindingsOutcome, "removed", "--implement")
	requireDraftCollectRefusal(t, f, a, "requires sealed draft authority")
}

func requireDraftCollectRefusal(t *testing.T, f fixture, a approvedPlan, diagnostic string) {
	t.Helper()
	if output, diag, code := runCollectCLI(t, f, a.JobID, "--for-draft"); code != 1 || len(output) != 0 || !strings.Contains(diag, diagnostic) {
		t.Fatalf("expected draft collect refusal containing %q: exit %d stdout %s stderr %s", diagnostic, code, output, diag)
	}
	assertAbsent(t, filepath.Join(a.directory(), "delivery.git"))
}
