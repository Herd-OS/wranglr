package main

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const leadOuterValidationSpec = validationFixtureSpec + `
Exercise the original failure in a simulated job with validation_repairs: 0.
This fixture must stop at validation_failed without dispatching a repair.
`

func TestLeadFixtureValidationRepairIsolation(t *testing.T) {
	requireOwnerFixtureHost(t)
	planning := contents(t, filepath.Join(leadDraftReferences(), "planning.md"))
	assertLeadPlanningContract(t, planning, []string{
		"keep fixture limits in test data even when the implementation spec describes them",
		"never copy the fixture's zero into the outer brief",
		"show the actual outer allowance and scope from `wranglr plan review` for each implementation choice",
		"include them in the reviewed draft effects when offered",
	})

	assertLeadPlanningContract(t, leadEffectsExample(t, planning), []string{
		"one fresh writer may fix the first verified deterministic required-check failure within scope and rerun all checks",
		"if the first version passes checks and completes three reviews, one private repair may address all verified blockers within scope",
	})

	// Preserve the raw limits object, including absent keys, through plan prepare.
	fragment := func(label string) map[string]json.RawMessage {
		t.Helper()
		_, rest, found := strings.Cut(planning, "**"+label+"**\n\n```json\n")
		body, _, closed := strings.Cut(rest, "\n```")
		var input struct {
			Limits map[string]json.RawMessage `json:"limits"`
		}
		if !found || !closed || decodePlanningInput(strings.NewReader(body), &input) != nil || input.Limits == nil {
			t.Fatalf("missing or invalid %s fragment", label)
		}
		return input.Limits
	}
	fixtureLimits := fragment("Simulated fixture preparation")
	outer := fragment("Eligible outer preparation")
	optOut := maps.Clone(outer)
	optOut["validation_repairs"] = json.RawMessage("0")

	for _, tc := range []struct {
		name        string
		limits      map[string]json.RawMessage
		spec        string
		input, want validationAllowance
	}{
		{"simulated fixture", fixtureLimits, validationFixtureSpec, "0", "0"},
		{"eligible outer", outer, leadOuterValidationSpec, "", grantRepair},
		{"simulated owner opt-out", optOut, leadOuterValidationSpec, "0", "0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, brief := managedPlanningFixtureWithReviews(t, true, repairCheckNames)
			if tc.spec == leadOuterValidationSpec {
				brief.DraftIntent = fixtureDraftIntent(brief)
			}
			input := struct {
				planningBrief
				Limits map[string]json.RawMessage `json:"limits"`
			}{brief, tc.limits}
			raw, present := input.Limits["validation_repairs"]
			if present != (tc.input != "") || string(raw) != string(tc.input) {
				t.Errorf("prepare input validation_repairs = %s, present = %t, want %q", raw, present, tc.input)
			}
			var p preparedPlan
			planSuccess(t, input, &p, "prepare")
			if p.Limits.ValidationRepairs != tc.want {
				t.Errorf("prepared validation_repairs = %q, want %q", p.Limits.ValidationRepairs, tc.want)
			}
			if string(fixtureLimits["validation_repairs"]) != "0" {
				t.Fatal("simulated fixture lost its explicit zero")
			}
			writeDraft(t, p, tc.spec)
			var review reviewProposal
			planSuccess(t, nil, &review, "review", p.JobID)
			scope := "Zero additional validation repair writers"
			if tc.want == grantRepair {
				scope = "One additional writer action per eligible job after the first verified deterministic required-check failure. Diagnose and repair only within the approved assignment, then rerun all checks."
			}
			if review.Binding.ValidationRepairs != tc.want || !strings.HasPrefix(review.ValidationRepairScope, scope) ||
				contents(t, review.Copy) != tc.spec {
				t.Fatalf("incorrect review binding, scope or spec: %+v", review)
			}
			if brief.DraftIntent != nil && (review.RoundPolicy == nil || review.RoundPolicy.ValidationRepairs != tc.want ||
				review.DraftReviewSHA256 != p.roundsDraftReviewDigest(review.Binding)) {
				t.Fatal("reviewed draft policy lost the outer allowance")
			}
			approval := planningApproval{
				Binding: review.Binding, Decision: "Simulated owner approves local implementation only for " + tc.name,
				Consumption: planningConsumption{new(int64(0)), new(int64(22))},
			}
			var sealed approvedPlan
			planSuccess(t, approval, &sealed, "seal", p.JobID)
			admitted := fixtureValue(readSealedJob(p.directory()))
			for _, a := range []approvedPlan{sealed, admitted} {
				if _, granted := a.draftAuthority(); granted || a.Approval.Binding != review.Binding ||
					a.Limits.ValidationRepairs != tc.want || handoffDigest(a) != handoffDigest(sealed) {
					t.Fatal("local seal or handoff changed the reviewed limits or granted publication")
				}
			}
			runLeadValidationFixture(t, f, admitted, tc.want)
		})
	}
}

func runLeadValidationFixture(t *testing.T, f fixture, a approvedPlan, want validationAllowance) {
	t.Helper()
	dir := a.directory()
	handoff := filepath.Join(dir, handoffFile)
	before := contents(t, handoff)
	scenario := "lead-fixture"
	if a.DraftIntent != nil {
		scenario = "lead-outer"
	}
	write(t, filepath.Join(dir, "fixture-validation"), scenario, 0600)
	write(t, filepath.Join(dir, "fixture-review-fault"), "validation-repair", 0600)
	writers, exit, state := 1, 1, "validation_failed"
	if want == grantRepair {
		writers, exit, state = 2, 0, "reviews_complete_no_findings"
	}
	requireJobState(t, f, a.JobID, "run", exit, state, "removed", "--implement")
	out := requireJobState(t, f, a.JobID, "status", 0, state, "removed")
	var r jobExecution
	fixtureOK(readJobJSON(dir, jobRecordFile, &r))
	fixtureOK(r.checkImplementationLedger())
	trace := contents(t, filepath.Join(dir, "compose-owner", "docker-trace"))
	attempts := r.Implementation.Attempts
	if len(attempts) != writers || strings.Count(trace, "native turn") != writers ||
		out.ValidationRepairAttempted != (writers == 2) || out.LastAttempt != writers ||
		(r.Implementation.ValidationDispatchSHA256 != "") != (writers == 2) {
		t.Fatalf("wrong implementation or repair dispatch: %+v", out)
	}
	if contents(t, handoff) != before || r.Implementation.HandoffSHA256 != handoffDigest(a) ||
		r.Limits.ValidationRepairs != want || *r.Limits.ActiveSeconds != 622 ||
		*r.CarriedConsumption.ActiveSeconds != 22 || *r.Limits.CorrectionsPerCategory != 0 ||
		!reflect.DeepEqual(r.Implementation.Checks, repairCheckPlan) {
		t.Fatal("execution changed the handoff, budget or check plan")
	}
	for i, attempt := range attempts {
		collect := filepath.Join(r.implementationAttemptDir(i+1), "collect")
		receipt := fixtureValue(readCollectionReceipt(collect))
		last := len(repairCheckPlan) - 1
		if receipt.Candidate != attempt.Candidate || len(receipt.Checks) != len(repairCheckPlan) ||
			contents(t, filepath.Join(collect, implementationLog(last, "stdout"))) != attempt.Candidate+"\n" {
			t.Fatalf("incomplete collection on attempt %d", i+1)
		}
		assertSimulatedCheckInputs(t, collect, attempt.Candidate)
		for j, check := range receipt.Checks {
			expected := repairCheckPlan[j]
			code := fixtureValue(check.normalExit())
			wantExit := 0
			if i == 0 && j == last {
				wantExit = 1
			}
			if check.Name != expected.Name || !reflect.DeepEqual(check.Argv, expected.Argv) ||
				check.Revision != attempt.Candidate || code == nil || *code != wantExit {
				t.Fatalf("unexpected attempt %d check %d: %+v", i+1, j+1, check)
			}
		}
		if i == 0 {
			diagnostic := contents(t, filepath.Join(collect, implementationLog(last, "stderr")))
			if attempt.Validation != "check_failed" || attempt.FailedCheck != last+1 ||
				attempt.FailedExit == nil || *attempt.FailedExit != 1 || len(attempt.Reviews) != 0 ||
				!strings.Contains(diagnostic, "interruption during readiness must prevent installation") {
				t.Fatal("missing classified readiness failure or premature review")
			}
		} else if attempt.Validation != "passed" || attempt.Candidate != out.Candidate {
			t.Fatal("corrected revision did not pass validation")
		}
	}
	if writers == 1 {
		if strings.Contains(trace, "launch review-") {
			t.Fatal("review launched on a stopped job")
		}
		return
	}
	assertRepairBudget(t, r, out)
	assertFinalValidationReviewTrace(t, dir, out.Candidate, writers*len(repairCheckPlan))
	data, diagnostic, code := runCollectCLI(t, f, a.JobID)
	var delivery deliveryResult
	if code != 0 || json.Unmarshal(data, &delivery) != nil || delivery.Candidate != out.Candidate {
		t.Fatalf("unexpected collection: %s %s", data, diagnostic)
	}
	repo, failed, fixed := delivery.DeliveryGitDir, attempts[0].Candidate, out.Candidate
	const script = "scripts/check-cli-offline"
	if git(t, repo, "rev-parse", fixed+"^") != failed+"\n" ||
		git(t, repo, "ls-tree", fixed, "--", a.SpecPath) != git(t, repo, "ls-tree", a.CommitID, "--", a.SpecPath) ||
		git(t, repo, "diff", "--name-only", failed, fixed) != script+"\n" ||
		git(t, repo, "show", failed+":"+script) != readinessFixtureScript ||
		git(t, repo, "show", fixed+":"+script) != strings.Replace(readinessFixtureScript, "$HOME/../interrupted", "$attempt/interrupted", 1) {
		t.Fatal("repair changed the ancestry, sealed spec, assertion or assignment")
	}
}
