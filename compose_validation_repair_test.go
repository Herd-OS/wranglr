package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestManagedComposeValidationRepair(t *testing.T) {
	requireLinuxAMD64ReviewFixture(t)
	for _, tc := range []struct {
		name, sequence, outcome string
		failedChecks            []int
		seconds                 int64
		draft                   bool
	}{
		{"fail_then_pass", "first final", ownerFindingsOutcome, []int{1, 0}, 60, true},
		{"increasing_prefix", "first second final", "reviews_complete_no_findings", []int{1, 2, 0}, 60, false},
		{"repeated_position", "first repeat", "validation_failed", []int{1, 1}, 60, false},
		{"regressed_position", "second first", "validation_failed", []int{2, 1}, 60, false},
		{"undeclared_exit", "undeclared", "blocked", []int{1}, 60, false},
		{"infrastructure", "first final", "ambiguous", []int{0}, 60, false},
		{"boundary_mismatch", "first final", "blocked", []int{1, 0}, 60, false},
		{"exhausted_budget", "first final", "validation_failed", []int{1}, 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, brief := managedPlanningFixtureWithSettings(t, true, []string{"verify", "literal"}, func(settings *composeSettings) {
				settings.ValidationRepair = true
				settings.Checks[0].Argv[2] = `test -z "${CODEX_HOME-}${OPENAI_API_KEY-}" || exit 19; test ! -e application.txt && exit 0; case "$(cat application.txt)" in first|repeat) printf 'first defect'; exit 1;; undeclared) exit 17;; esac`
				settings.Checks[1].Argv = []string{"/bin/sh", "-c", `test "$(cat application.txt)" != second || exit 1; printf %s "literal ; \$argument with spaces"`}
				settings.Checks[1].FailureExits = []int{1}
			})
			a := approveManagedValidationFixture(t, brief, tc.seconds, tc.draft)
			approvalPath := filepath.Join(a.directory(), handoffFile)
			sealed := contents(t, approvalPath)
			write(t, filepath.Join(a.directory(), "fixture-candidate"), "unused", 0600)
			write(t, filepath.Join(a.directory(), "fixture-repair-sequence"), tc.sequence, 0600)
			if tc.draft {
				write(t, filepath.Join(a.directory(), "fixture-review-fault"), "owner-findings", 0600)
			}
			if tc.name == "infrastructure" {
				write(t, filepath.Join(a.directory(), "fixture-validation-infrastructure"), "", 0600)
			}
			if tc.name == "boundary_mismatch" {
				write(t, filepath.Join(a.directory(), "fixture-validation-boundary-mismatch"), "", 0600)
			}
			stdout, stderr, code := callManagedCLI("job", "run", a.JobID, "--implement")
			var outcome jobOutcome
			if err := json.Unmarshal([]byte(stdout), &outcome); err != nil || outcome.Outcome != tc.outcome {
				rawTrace, _ := os.ReadFile(filepath.Join(a.directory(), "compose-owner", "docker-trace"))
				t.Logf("trace:\n%s", rawTrace)
				for i := range len(outcome.ValidationAttempts) {
					for _, operation := range []string{"turn", "collect", "terminal-retain"} {
						raw, _ := os.ReadFile(filepath.Join(outcome.EvidenceDir, fmt.Sprintf("implementation-%d", i+1), operation, "stderr"))
						t.Logf("attempt %d %s stderr %s", i+1, operation, raw)
					}
				}
				t.Fatalf("expected %s, got code=%d stdout=%s stderr=%s (%v)", tc.outcome, code, stdout, stderr, err)
			}
			if contents(t, approvalPath) != sealed || outcome.JobID != a.JobID || len(outcome.ValidationAttempts) != len(tc.failedChecks) {
				t.Fatalf("job, approval, or attempt history changed: %+v", outcome)
			}
			trace := contents(t, filepath.Join(a.directory(), "compose-owner", "docker-trace"))
			if strings.Count(trace, "launch turn\n") != len(tc.failedChecks) {
				t.Fatalf("unexpected writer launches:\n%s", trace)
			}
			if tc.name == "infrastructure" || tc.name == "boundary_mismatch" {
				if !outcome.CleanupPending && outcome.BoundaryState != "quiescent_retained" {
					t.Fatalf("uncertain work lost its preservation fence: %+v", outcome)
				}
				if strings.Count(trace, "native turn\n") != 1 || strings.Contains(trace, "launch review-turn") {
					t.Fatalf("boundary uncertainty reached another native operation:\n%s", trace)
				}
				if tc.name == "boundary_mismatch" && (!revisionPattern.MatchString(outcome.Candidate) || outcome.Validation != "check_failed") {
					t.Fatalf("boundary mismatch lost the last verified candidate: %+v", outcome)
				}
				return
			}
			var record jobExecution
			fixtureOK(readJobJSON(a.directory(), jobRecordFile, &record))
			roots, receipts := map[string]bool{}, map[string]bool{}
			for i, attempt := range record.Implementation.Attempts {
				if roots[attempt.NativeRoot] || receipts[attempt.CollectionSHA256] || attempt.TurnElapsed == nil || attempt.CheckElapsed == nil ||
					attempt.FailedCheck != tc.failedChecks[i] {
					t.Fatalf("attempt %d has inconsistent evidence: %+v", i+1, attempt)
				}
				roots[attempt.NativeRoot], receipts[attempt.CollectionSHA256] = true, true
				collect := filepath.Join(record.implementationAttemptDir(i+1), "collect")
				receipt := fixtureValue(readCollectionReceipt(collect))
				checks := tc.failedChecks[i]
				if checks == 0 {
					checks = len(record.Implementation.Checks)
				}
				if len(receipt.Checks) != checks || len(receipt.Checks)+len(receipt.Unrun) != len(record.Implementation.Checks) ||
					*attempt.TurnElapsed <= 0 || *attempt.CheckElapsed <= 0 {
					t.Fatalf("attempt %d did not account for the sealed check sequence and time charges: %+v", i+1, receipt)
				}
				for index, check := range receipt.Checks {
					if !reflect.DeepEqual(check.Argv, record.Implementation.Checks[index].Argv) ||
						check.Revision != attempt.Candidate || !check.InputsVerified {
						t.Fatalf("attempt %d had inconsistent check %d: %+v", i+1, index+1, check)
					}
				}
				if i < len(tc.failedChecks)-1 && len(attempt.Reviews) != 0 {
					t.Fatalf("review ran on failed attempt %d", i+1)
				}
			}
			if !reviewOutcome(tc.outcome) {
				if strings.Contains(trace, "launch review-turn") || !strings.Contains(outcome.Validation, "check") && tc.name != "undeclared_exit" {
					t.Fatalf("unexpected terminal validation or reviews: %+v\n%s", outcome, trace)
				}
				return
			}
			status := requireJobState(t, f, a.JobID, "status", 0, tc.outcome, "removed")
			if len(status.Reviews) != len(reviewPasses) || len(status.ValidationAttempts) != len(tc.failedChecks) {
				t.Fatalf("status lost verified review or validation history: %+v", status)
			}
			for _, review := range status.Reviews {
				if review.Report == nil || review.Report.Candidate != status.Candidate {
					t.Fatalf("review did not bind the final candidate: %+v", review)
				}
			}
			args := []string{"job", "collect", a.JobID}
			if tc.draft {
				args = append(args, "--for-draft")
			}
			firstLog := filepath.Join(record.implementationAttemptDir(1), "collect", implementationLog(0, "stdout"))
			original := contents(t, firstLog)
			write(t, firstLog, "drifted check evidence", 0600)
			if _, diagnostic, code := callManagedCLI(args...); code == 0 || !strings.Contains(diagnostic, "attempt 1") {
				t.Fatalf("collection did not reject prior evidence drift: %d %s", code, diagnostic)
			}
			write(t, firstLog, original, 0600)
			stdout, stderr, code = callManagedCLI(args...)
			var delivered deliveryResult
			if err := json.Unmarshal([]byte(stdout), &delivered); err != nil || code != 0 || delivered.Candidate != status.Candidate {
				t.Fatalf("collection did not bind the final candidate: %d %s %s (%v)", code, stdout, stderr, err)
			}
			previous := a.CommitID
			for _, attempt := range record.Implementation.Attempts {
				if parent := strings.TrimSpace(git(t, delivered.DeliveryGitDir, "rev-parse", attempt.Candidate+"^")); parent != previous {
					t.Fatalf("candidate %s did not extend %s", attempt.Candidate, previous)
				}
				if raw := git(t, delivered.DeliveryGitDir, "show", attempt.Candidate+":"+a.SpecPath); raw != fixtureSpec {
					t.Fatalf("candidate %s changed the approved spec", attempt.Candidate)
				}
				previous = attempt.Candidate
			}
			var owner composeOwner
			fixtureOK(readJSON(filepath.Join(a.directory(), "compose-owner"), composeJournal, &owner))
			if !owner.Permanent || owner.Container.Name != "" || owner.Network.Name != "" || owner.Volume.Name != "" {
				t.Fatalf("collection preceded resource removal: %+v", owner)
			}
			if _, err := os.Stat(filepath.Join(a.directory(), "delivery.git")); err != nil {
				t.Fatal(err)
			}
		})
	}
	t.Run("older_runner", func(t *testing.T) {
		f, brief := managedPlanningFixture(t)
		a := approveImplementation(t, brief, 60, 0)
		write(t, filepath.Join(a.directory(), "fixture-candidate"), "intermediate", 0600)
		requireJobState(t, f, a.JobID, "run", 1, "validation_failed", "removed", "--implement")
		status := requireJobState(t, f, a.JobID, "status", 0, "validation_failed", "removed")
		if status.LastAttempt != 1 || len(status.ValidationAttempts) != 0 || status.Validation != "check_failed" {
			t.Fatalf("older sealed runner lost its one-turn interpretation: %+v", status)
		}
	})
}

func approveManagedValidationFixture(t *testing.T, brief planningBrief, seconds int64, draft bool) approvedPlan {
	t.Helper()
	if !draft {
		return approveImplementation(t, brief, seconds, 0)
	}
	brief.DraftIntent = fixtureDraftIntent(brief)
	brief.Limits = planningLimits{new(int64(0)), new(seconds)}
	var prepared preparedPlan
	planSuccess(t, brief, &prepared, "prepare")
	writeDraft(t, prepared, fixtureSpec)
	var review reviewProposal
	planSuccess(t, nil, &review, "review", prepared.JobID)
	decision := planningApproval{Binding: review.Binding, Decision: "Simulated owner approved the exact draft",
		Consumption: planningConsumption{new(int64(0)), new(int64(0))}, DraftReviewSHA256: draftReviewHash(review.DraftReviewSHA256)}
	var approved approvedPlan
	planSuccess(t, decision, &approved, "seal", prepared.JobID)
	return approved
}
