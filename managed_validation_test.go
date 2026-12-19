package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

var repairCheckNames = []string{"offline-go", "status-collection", "plugin-check", "check-cli"}
var repairCheckPlan = []implementationCheck{
	{Name: "offline-go", Argv: []string{"/usr/local/bin/wranglr-go-check", "probe"}, FailureExits: []int{}},
	{Name: "status-collection", Argv: []string{"/usr/local/bin/wranglr-go-check", "status-collection"}, FailureExits: []int{}},
	{Name: "plugin-check", Argv: []string{"/usr/local/bin/wranglr-plugin-check"}, FailureExits: []int{1}},
	{Name: "check-cli", Argv: []string{"./scripts/check-cli-offline"}, FailureExits: []int{1}},
}

const readinessFixtureScript = `#!/bin/sh
set -eu
attempt=$HOME/installation-attempt
mkdir -p "$attempt/client/home"
export HOME="$attempt/client/home"
readiness() {
 touch "$HOME/../interrupted"
}
readiness
if ! test -f "$attempt/interrupted"; then touch "$attempt/installed"; fi
test ! -e "$attempt/installed" || { echo 'interruption during readiness must prevent installation' >&2; exit 1; }
`

func fixtureValidationWriter(dir, job, prompt string, repair bool) implementationResult {
	git := func(args ...string) string { return fixtureValue(composeGitOutput(context.Background(), dir, args...)) }
	scenario, _ := os.ReadFile(filepath.Join(job, "fixture-validation"))
	script := readinessFixtureScript
	if repair {
		if string(scenario) == "lost" {
			fixtureOK(os.WriteFile(filepath.Join(job, "fixture-lost-after-turn"), nil, 0600))
		}
		old := strings.TrimSpace(git("rev-parse", "HEAD"))
		if !strings.Contains(prompt, old) || !strings.Contains(prompt, "Untrusted stderr") {
			panic("missing failed candidate or diagnostics")
		}
		if len(scenario) == 0 {
			assignment, err := os.ReadFile(filepath.Join(job, "fixture-expected-assignment"))
			if err == nil && !strings.Contains(prompt, fmt.Sprintf("%q", assignment)) {
				panic("missing continuation assignment")
			}
			fixtureOK(os.WriteFile(filepath.Join(dir, "application.txt"), []byte("final"), 0600))
		} else {
			if !strings.Contains(prompt, "interruption during readiness") || !strings.Contains(prompt, `"check-cli" exited 1`) {
				panic("missing check identity or diagnostic")
			}
			switch string(scenario) {
			case "unrelated":
				return implementationResult{Blocker: &implementationBlocker{Kind: "scope", Reason: "unrelated cause"}}
			case "empty":
				git("commit", "--allow-empty", "-qm", "no progress")
				return implementationResult{Candidate: new(strings.TrimSpace(git("rev-parse", "HEAD")))}
			case "second":
				script += "# ineffective change\n"
			default:
				script = strings.Replace(script, "$HOME/../interrupted", "$attempt/interrupted", 1)
			}
		}
	} else {
		if string(scenario) == "infrastructure" {
			script = "#!/bin/sh\nexit 2\n"
		}
		if string(scenario) == "passing" {
			script = strings.Replace(script, "$HOME/../interrupted", "$attempt/interrupted", 1)
		}
	}
	if len(scenario) > 0 {
		fixtureOK(os.MkdirAll(filepath.Join(dir, "scripts"), 0700))
		fixtureOK(os.WriteFile(filepath.Join(dir, "scripts/check-cli-offline"), []byte(script), 0700))
	}
	git("add", "--all")
	git("commit", "-qm", "readiness fixture")
	return implementationResult{Candidate: new(strings.TrimSpace(git("rev-parse", "HEAD")))}
}

func TestManagedValidationRepair(t *testing.T) {
	for _, tc := range []struct {
		scenario         string
		allowance        validationAllowance
		result, boundary string
		writers          int
	}{
		{"lost", "1", "ambiguous", "quiescent_retained", 2},
		{"missing", "1", "ambiguous", "quiescent_retained", 1},
		{"exhausted", "1", "validation_failed", "removed", 1},
		{"fixed", "1", "reviews_complete_no_findings", "removed", 2},
		{"passing", "1", "reviews_complete_no_findings", "removed", 1},
		{"legacy", "", "validation_failed", "removed", 1},
		{"zero", "0", "validation_failed", "removed", 1},
		{"infrastructure", "1", "blocked", "removed", 1},
		{"second", "1", "validation_failed", "removed", 2},
		{"unrelated", "1", "blocked", "quiescent_retained", 2},
		{"empty", "1", "ambiguous", "quiescent_retained", 2},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			f, b := managedPlanningFixtureWithReviews(t, true, repairCheckNames)
			b.Limits.ValidationRepairs = tc.allowance
			seconds := int64(600)
			if tc.scenario == "exhausted" {
				seconds = 2
			}
			a := approveImplementation(t, b, seconds, 0)
			write(t, filepath.Join(a.directory(), "fixture-validation"), tc.scenario, 0600)
			write(t, filepath.Join(a.directory(), "fixture-review-fault"), "validation-repair", 0600)
			exit := 1
			if tc.result == "reviews_complete_no_findings" {
				exit = 0
			}
			requireJobState(t, f, a.JobID, "run", exit, tc.result, tc.boundary, "--implement")
			out := requireJobState(t, f, a.JobID, "status", 0, tc.result, tc.boundary)
			trace := filepath.Join(a.directory(), "compose-owner", "docker-trace")
			if strings.Count(contents(t, trace), "native turn") != tc.writers || out.ValidationRepairAttempted != (tc.writers == 2) || *out.ValidationCorrections != 0 || out.LastAttempt != tc.writers {
				t.Fatalf("wrong repair accounting: %+v", out)
			}
			var record jobExecution
			fixtureOK(readJobJSON(a.directory(), jobRecordFile, &record))
			attempts := record.Implementation.Attempts
			if len(attempts) != tc.writers || !reflect.DeepEqual(record.Implementation.Checks, repairCheckPlan) {
				t.Fatal("wrong frozen plan or claim")
			}
			for i, attempt := range attempts {
				if attempt.CollectionSHA256 == "" {
					continue
				}
				dir := filepath.Join(record.implementationAttemptDir(i+1), "collect")
				observed := fixtureValue(readCollectionReceipt(dir))
				if len(observed.Checks) != len(repairCheckPlan) {
					t.Fatal("incomplete check rerun")
				}
				for j, check := range observed.Checks {
					if j < 3 {
						observedOutput := contents(t, filepath.Join(dir, implementationLog(j, "stdout")))
						if !strings.Contains(observedOutput, strings.Join(repairCheckPlan[j].Argv, " ")) || !strings.Contains(observedOutput, attempt.Candidate) {
							t.Fatal("simulated image program saw a different input")
						}
					}
					if check.Name != repairCheckNames[j] || check.Revision != attempt.Candidate || !reflect.DeepEqual(check.Argv, repairCheckPlan[j].Argv) {
						t.Fatal("check order, arguments or revision changed")
					}
				}
				if i == 0 && tc.scenario != "passing" && tc.scenario != "infrastructure" {
					if attempt.FailedExit == nil || *attempt.FailedExit != 1 || attempt.FailedCheck != 4 || !strings.Contains(contents(t, filepath.Join(dir, implementationLog(3, "stderr"))), "interruption during readiness") {
						t.Fatal("missing failure evidence")
					}
				}
			}
			if exit == 0 {
				if len(out.Reviews) != 3 {
					t.Fatal("missing reviews")
				}
				for _, review := range out.Reviews {
					if review.Report.Candidate != out.Candidate {
						t.Fatal("stale review")
					}
				}
				if tc.writers == 2 {
					// A later passing receipt cannot replace any of the failed evidence.
					log := filepath.Join(record.implementationAttemptDir(1), "collect", implementationLog(3, "stderr"))
					saved := contents(t, log)
					write(t, log, saved+"altered", 0600)
					if _, code, _ := runSandboxCLI(t, f, a.JobID, "status"); code == 0 {
						t.Fatal("status accepted a changed first diagnostic")
					}
					if _, _, code := runCollectCLI(t, f, a.JobID); code == 0 {
						t.Fatal("collection accepted a changed first diagnostic")
					}
					write(t, log, saved, 0600)
					revalidation := a
					revalidation.Repair = &repairInput{RevalidateOnly: true}
					denied := record
					body := *record.Implementation
					denied.Implementation = &body
					body.HandoffSHA256 = handoffDigest(revalidation)
					if err := denied.validateFailedCandidate(t.Context(), revalidation); err == nil || !strings.Contains(err.Error(), "no sealed") {
						t.Fatal("revalidation-only admitted another writer")
					}
				}
				data, diag, code := runCollectCLI(t, f, a.JobID)
				var receipt deliveryResult
				if code != 0 || json.Unmarshal(data, &receipt) != nil || receipt.Candidate != out.Candidate {
					t.Fatalf("collection differs: %s %s", data, diag)
				}
				if tc.writers == 2 {
					if git(t, receipt.DeliveryGitDir, "rev-parse", out.Candidate+"^") != attempts[0].Candidate+"\n" || git(t, receipt.DeliveryGitDir, "show", out.Candidate+":scripts/check-cli-offline") != strings.Replace(readinessFixtureScript, "$HOME/../interrupted", "$attempt/interrupted", 1) {
						t.Fatal("repair did not preserve the original assertion or candidate")
					}
				}
			} else if len(attempts[tc.writers-1].Reviews) != 0 || strings.Contains(contents(t, trace), "review fixture") {
				t.Fatal("review launched on failed candidate")
			}
			if tc.scenario == "lost" {
				// Simulate the same durable reservation before a terminal result was saved.
				record.Stage, record.Outcome, record.CleanupPending = "turn", "pending", true
				record.Implementation.BoundaryDisposition = ""
				record.Implementation.TerminalRetainSHA256 = ""
				fixtureOK(record.save(a.directory()))
				pending := requireJobState(t, f, a.JobID, "status", 0, "ambiguous", "unknown")
				if !pending.ValidationRepairAttempted || pending.ReservedSeconds != out.ReservedSeconds || pending.RemainingSeconds != nil {
					t.Fatal("unconfirmed repair lost its claim or reservation")
				}
			}
			if tc.scenario == "lost" && (out.ReservedSeconds == 0 || out.RemainingSeconds != nil) {
				t.Fatal("lost writer regained reserved time")
			}
			if tc.scenario == "unrelated" {
				checkout := filepath.Join(a.directory(), "compose-owner", "fake-volume", "checkout")
				if strings.TrimSpace(git(t, checkout, "rev-parse", "HEAD")) != attempts[0].Candidate || git(t, checkout, "status", "--porcelain") != "" {
					t.Fatal("unrelated diagnosis changed checkout")
				}
			}
			runSandboxCLI(t, f, a.JobID, "resume")
			runSandboxCLI(t, f, a.JobID, "run", "--implement")
			if strings.Count(contents(t, trace), "native turn") != tc.writers {
				t.Fatal("writer replayed")
			}
		})
	}
}

func assertContinuationRepair(t *testing.T, p approvedPlan, out, prior jobOutcome) {
	t.Helper()
	var r jobExecution
	fixtureOK(readJobJSON(p.directory(), jobRecordFile, &r))
	if p.Limits.ValidationRepairs != grantRepair || p.Approval.Binding.ValidationRepairs != grantRepair ||
		!out.ValidationRepairAttempted || len(r.Implementation.Attempts) != 2 || *out.ValidationCorrections != 0 ||
		p.RepairProof.Start != prior.Candidate || *r.CarriedConsumption.ActiveSeconds <= *prior.Consumption.ActiveSeconds {
		t.Fatal("missing continuation grant, baseline, or repair evidence")
	}
	used := *r.CarriedConsumption.ActiveSeconds
	for i, a := range r.Implementation.Attempts {
		if *a.TurnElapsed <= 0 || *a.CheckElapsed <= 0 || a.TurnSeconds != *r.Limits.ActiveSeconds-used || *a.CheckSeconds != a.TurnSeconds-*a.TurnElapsed {
			t.Fatal("repair replenished time")
		}
		used += *a.TurnElapsed + *a.CheckElapsed
		if i == 0 && (a.Validation != "check_failed" || len(a.Reviews) != 0) {
			t.Fatal("failed correction reviewed")
		}
		for _, review := range reviewRecords(a.Reviews) {
			used += *review.record.Elapsed
		}
	}
	if *out.Consumption.ActiveSeconds != used || *out.RemainingSeconds != *r.Limits.ActiveSeconds-used || len(out.Reviews) != 3 {
		t.Fatal("repair or review charge lost")
	}
	for _, review := range out.Reviews {
		if review.Report.Candidate != out.Candidate {
			t.Fatal("wrong correction reviewed")
		}
	}
}

func TestValidationRepairApproval(t *testing.T) {
	for _, value := range []string{"null", "-1", "2", "true", "1.0", "1e0", `"1"`, "{}", "[]", `0,"validation_repairs":1`} {
		for _, dst := range []any{new(planningLimits), new(proposalBinding), new(continuationDecision)} {
			if err := decodePlanningInput(strings.NewReader(`{"validation_repairs":`+value+`}`), dst); err == nil {
				t.Fatalf("accepted %s for %T", value, dst)
			}
		}
	}
	for _, draft := range []bool{false, true} {
		t.Run(fmt.Sprintf("draft-%t", draft), func(t *testing.T) {
			_, brief := managedPlanningFixtureWithReviews(t, true, []string{"verify", "literal"})
			if draft {
				brief.DraftIntent = fixtureDraftIntent(brief)
			}
			for _, grant := range []validationAllowance{"", "0", "1"} {
				brief.Limits = planningLimits{new(int64(0)), new(int64(600)), grant}
				var p preparedPlan
				planSuccess(t, brief, &p, "prepare")
				writeDraft(t, p, fixtureSpec)
				var review reviewProposal
				planSuccess(t, nil, &review, "review", p.JobID)
				if review.Binding.ValidationRepairs != grant || review.ValidationRepairScope == "" || draft && (review.RoundPolicy == nil || review.RoundPolicy.ValidationRepairs != grant) {
					t.Fatal("review did not disclose the exact grant")
				}
				if grant == "" && strings.Contains(string(fixtureValue(json.Marshal(review.Binding))), "validation_repairs") {
					t.Fatal("legacy binding changed")
				}
				a := reviewDraft(t, p)
				if draft {
					a.DraftOwnerResponse = "1"
				}
				for _, other := range []validationAllowance{"", "0", "1"} {
					if other == grant {
						continue
					}
					mismatch := a
					mismatch.Binding.ValidationRepairs = other
					planFails(t, mismatch, "approval binding", "seal", p.JobID)
					if p.localReviewDigest(a.Binding) == p.localReviewDigest(mismatch.Binding) || p.roundsDraftReviewDigest(a.Binding) == p.roundsDraftReviewDigest(mismatch.Binding) {
						t.Fatal("review digest ignored repair grant")
					}
				}
				var sealed approvedPlan
				planSuccess(t, a, &sealed, "seal", p.JobID)
				for _, requested := range []validationAllowance{"", "0", "1"} {
					decision := continuationDecision{ValidationRepairs: requested, AutomaticReviewRepair: draft}
					if draft {
						decision.Rounds = &roundPrepareInput{Ordinal: 1}
					}
					if (sealed.continuationAllowance(decision, !draft) == grantRepair) != (grant == grantRepair && requested == grantRepair) {
						t.Fatal("continuation escalated or lost authority")
					}
					if draft {
						legacy := sealed
						legacy.Approval.DraftReviewSHA256 = draftReviewHash(p.draftReviewDigest(a.Binding))
						if legacy.continuationAllowance(decision, false) == grantRepair {
							t.Fatal("draft authority without explicit policy enabled a repair")
						}
					}
				}
			}
		})
	}
}
