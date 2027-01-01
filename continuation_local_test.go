package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestManagedLocalReviewRepair(t *testing.T) {
	for _, scenario := range []string{"four-blockers", "validation-repair", "validation-omitted", "validation-denied", "validation-origin-zero", "validation-origin-changed", "local-choice-with-draft-intent", "incomplete-origin"} {
		t.Run(scenario, func(t *testing.T) {
			requireOwnerFixtureHost(t)
			git := fixtureValue(exec.LookPath("git"))
			f, original, prior := setupLocalReviewOrigin(t, t, scenario, git)
			if scenario != "local-choice-with-draft-intent" && scenario != "incomplete-origin" {
				testLocalReviewRepair(t, scenario, f, original, prior, git)
			}
		})
	}

	owner := t
	var f fixture
	var original approvedPlan
	var prior jobOutcome
	var git string
	var restore func(*testing.T)
	for _, scenario := range []string{"validation-origin-legacy", "delivery", "bundle-before-prepare", "bundle-after-seal", "report-before-prepare", "report-after-seal",
		"missing-removal", "scope-changed", "draft-authority-before-prepare", "draft-authority-after-seal", "child-draft-authority-after-seal",
		"claim-interruption", "torn-closure", "torn-inspection", "rejected-review", "incomplete-followup", "nonmaterial"} {
		t.Run(scenario, func(t *testing.T) {
			requireOwnerFixtureHost(t)
			if restore == nil {
				if git == "" {
					git = fixtureValue(exec.LookPath("git"))
				}
				f, original, prior = setupLocalReviewOrigin(t, owner, "", git)
				restore = f.seedManagedCases(t, owner)
			}
			restore(t)
			testLocalReviewRepair(t, scenario, f, original, prior, git)
		})
	}
}

func setupLocalReviewOrigin(t, owner *testing.T, scenario, git string) (fixture, approvedPlan, jobOutcome) {
	t.Helper()
	checks := []string{"verify", "literal"}
	if scenario == "local-private-checks" {
		checks = repairCheckNames
	}
	f, brief := managedPlanningFixtureWithOwner(t, owner, true, checks)
	if scenario == "local-private-checks" {
		seedPrivateCheckInputs(t, f, &brief)
	}
	log := installLocalRemoteTripwires(t, filepath.Join(f.base, "bin"), git)
	defer checkLocalRemoteTripwire(t, "original job", log)
	brief.Limits = planningLimits{new(int64(0)), new(int64(14400)), ""}
	switch scenario {
	case "validation-repair", "validation-denied", "validation-omitted", "validation-origin-changed":
		brief.Limits.ValidationRepairs = grantRepair
	case "validation-origin-zero":
		brief.Limits.ValidationRepairs = "0"
	}
	if scenario == "local-choice-with-draft-intent" {
		brief.DraftIntent = fixtureDraftIntent(brief)
	}
	var prepared preparedPlan
	if scenario == "" {
		prepared = legacyValidationPreparation(t, brief)
	} else {
		planSuccess(t, brief, &prepared, "prepare")
	}
	spec, fault := "# Application behavior\n\nVerify each approved application input.\n", "rounds-original"
	if scenario == "four-blockers" {
		spec, fault = privateRepairSpec, "rounds-local-four-original"
	}
	if scenario == "local-private-checks" {
		spec, fault = privateRepairSpec, "rounds-private-original"
	}
	writeDraft(t, prepared, spec)
	approval := reviewDraft(t, prepared)
	if scenario == "local-choice-with-draft-intent" {
		approval.Decision = "simulated local choice 2"
		approval.DraftReviewSHA256 = ""
	}
	var original approvedPlan
	planSuccess(t, approval, &original, "seal", prepared.JobID)
	dir := original.directory()
	if scenario == "local-choice-with-draft-intent" {
		if _, granted := original.draftAuthority(); granted || original.DraftIntent == nil {
			t.Fatal("local choice must retain intent without publication authority")
		}
		d := localContinuationDecision{continuationDecision: continuationDecision{OriginalJob: original.JobID, Candidate: original.CommitID, PlanningSeconds: new(int64(1))}}
		planFails(t, d, "original local implementation", "prepare", "--managed-local-review-repair")
		assertAbsent(t, filepath.Join(dir, continuationFile))
		return f, original, jobOutcome{}
	}
	write(t, filepath.Join(dir, "fixture-candidate"), "final", 0600)
	if scenario == "incomplete-origin" {
		write(t, filepath.Join(dir, "fixture-review-fault"), "coverage-gap", 0600)
		out := requireJobState(t, f, original.JobID, "run", 1, "reviews_incomplete", "removed", "--implement")
		d := localContinuationDecision{continuationDecision: continuationDecision{
			OriginalJob: original.JobID, Candidate: out.Candidate, PlanningSeconds: new(int64(1)),
		}}
		planFails(t, d, "completely reviewed", "prepare", "--managed-local-review-repair")
		assertAbsent(t, filepath.Join(dir, continuationFile))
		return f, original, jobOutcome{}
	}
	write(t, filepath.Join(dir, "fixture-review-fault"), fault, 0600)
	requireJobState(t, f, original.JobID, "run", 0, ownerFindingsOutcome, "removed", "--implement")
	prior := requireJobState(t, f, original.JobID, "status", 0, ownerFindingsOutcome, "removed")
	if _, _, code := runCollectCLI(t, f, original.JobID); code == 0 {
		t.Fatal("finding-bearing original was collected")
	}
	assertAbsent(t, filepath.Join(dir, "delivery.git"))
	return f, original, prior
}

func testLocalReviewRepair(t *testing.T, scenario string, f fixture, original approvedPlan, prior jobOutcome, git string) {
	log := installLocalRemoteTripwires(t, filepath.Join(f.base, "bin"), git)
	t.Cleanup(func() { checkLocalRemoteTripwire(t, "local repair", log) })
	ctx := t.Context()
	dir := original.directory()
	groups := fixtureRoundGroups(prior, "case-1")
	groups[0].Disposition, groups[0].Triage = "blocker", &roundTriage{Priority: "P2", Relation: roundConcernNew}
	a := fixtureRoundAssignment("case-1")
	d := localContinuationDecision{continuationDecision: continuationDecision{
		OriginalJob: original.JobID, Candidate: prior.Candidate, Decision: a.Decision,
		Requirement: a.Requirement, Assignment: a.Assignment, ScopeReason: a.ScopeReason,
		PlanningSeconds: new(int64(3)), Findings: []continuationSelection{groups[0].Entries[0]},
	}, Groups: groups}
	switch scenario {
	case "four-blockers":
		assertPrivateChecks(t, original, prior)
		d = fourBlockerDecision(t, original, prior, true)
		d.PlanningSeconds = new(int64(3))
		if err := d.verifyPrivateGroups(prior, privateRepairSpec, true); err == nil {
			t.Fatal("pre-draft repair retained an excluded finding")
		}
		bad := d
		bad.Findings = d.Findings[:3]
		if err := bad.verifyPrivateGroups(prior, privateRepairSpec, false); err == nil {
			t.Fatal("accepted missing fourth representative")
		}
		bad.Findings = append(d.Findings, bad.Groups[4].Entries[0])
		planFails(t, bad, "excluded groups", "prepare", "--managed-local-review-repair")
		assertAbsent(t, filepath.Join(dir, localReservationPin))
	case "validation-repair", "validation-origin-legacy", "validation-origin-zero", "validation-origin-changed":
		d.ValidationRepairs = grantRepair
	case "validation-denied":
		d.ValidationRepairs = "0"
	}
	wantAllowance := d.ValidationRepairs
	if strings.HasPrefix(scenario, "validation-") && scenario != "validation-repair" && scenario != "validation-origin-changed" && wantAllowance == grantRepair {
		wantAllowance = "0"
	}
	bundle := filepath.Join(prior.EvidenceDir, "implementation-1", "collect", "candidate.bundle")
	before := contents(t, bundle)
	report := filepath.Join(prior.Reviews[1].Evidence, "result.json")
	if scenario == "report-before-prepare" || scenario == "missing-removal" {
		path := report
		if scenario == "missing-removal" {
			path = filepath.Join(dir, jobCleanupFile)
		}
		fixtureOK(os.Remove(path))
		planFails(t, d, "verified findings", "prepare", "--managed-local-review-repair")
		assertAbsent(t, filepath.Join(dir, continuationFile))
		return
	}
	if scenario == "bundle-before-prepare" {
		write(t, bundle, before+"changed", 0600)
		planFails(t, d, "candidate", "prepare", "--managed-local-review-repair")
		assertAbsent(t, filepath.Join(dir, continuationFile))
		return
	}
	if scenario == "draft-authority-before-prepare" {
		withLocalDraftConflicts(t, dir, func(t *testing.T, name string) {
			planFails(t, d, name, "prepare", "--managed-local-review-repair")
			assertAbsent(t, filepath.Join(dir, continuationFile))
			assertAbsent(t, filepath.Join(dir, localReservationPin))
		})
		return
	}

	var child preparedPlan
	planSuccess(t, d, &child, "prepare", "--managed-local-review-repair")
	planFails(t, d, continuationFile, "prepare", "--managed-local-review-repair")
	planFails(t, d.continuationDecision, continuationFile, "prepare", "--managed-reviewed-continuation")
	if err := localFixtureCLI(f, draftPublicationInput{Candidate: prior.Candidate}, nil, "open-managed-draft", original.JobID); err == nil {
		t.Fatal("draft entry accepted a local repair reservation")
	}
	var review reviewProposal
	planSuccess(t, nil, &review, "review", child.JobID)
	if child.Limits.ValidationRepairs != wantAllowance || review.Binding.ValidationRepairs != wantAllowance {
		t.Fatal("prepared continuation or local preview escalated validation repair authority")
	}
	if review.LocalRepair == nil || review.LocalRepair.Start != prior.Candidate || review.LocalRepair.SpecCommit != original.CommitID ||
		child.RepairProof.ReviewBaseline != "" || !review.LocalRepair.LocalOnly ||
		*child.RepairProof.Carried.ActiveSeconds != *prior.Consumption.ActiveSeconds+3 {
		t.Fatalf("unexpected local repair review: %+v", review.LocalRepair)
	}
	ca := planningApproval{Binding: review.Binding, Decision: "simulated owner reply: Fix remaining issues",
		Consumption: planningConsumption{prior.Consumption.Corrections, new(*child.RepairProof.Carried.ActiveSeconds + 1)}}
	planFails(t, ca, "distinct owner decision", "seal", child.JobID)
	ca.LocalRepairSHA256 = review.LocalRepair.Digest
	if scenario == "four-blockers" {
		if !reflect.DeepEqual(review.LocalRepair.Groups, d.Groups) || !reflect.DeepEqual(review.LocalRepair.Decision, d.continuationDecision) {
			t.Fatal("review lost exact selections or excluded disposition")
		}
		stale := ca
		stale.LocalRepairSHA256 = prior.Reviews[0].EvidenceSHA256
		planFails(t, stale, "distinct owner decision", "seal", child.JobID)
		reused := ca
		reused.Decision = d.Decision
		planFails(t, reused, "distinct owner decision", "seal", child.JobID)
		assertAbsent(t, filepath.Join(dir, localClaimPin))
		assertAbsent(t, filepath.Join(child.directory(), handoffFile))
	}
	originalDecision := ca
	originalDecision.Decision = original.Approval.Decision + " "
	planFails(t, originalDecision, "distinct owner decision", "seal", child.JobID)
	exhausted := ca
	exhausted.Consumption.ActiveSeconds = child.Limits.ActiveSeconds
	planFails(t, exhausted, "remaining active time", "seal", child.JobID)
	if scenario == "four-blockers" {
		withPrivateAlias(t, dir, child, "prepared.json", func() {
			planFails(t, ca, "duplicate JSON key", "seal", child.JobID)
			assertAbsent(t, filepath.Join(child.directory(), handoffFile))
			assertAbsent(t, filepath.Join(dir, localClaimPin))
		})
	}
	var sealed approvedPlan
	planSuccess(t, ca, &sealed, "seal", child.JobID)
	planSuccess(t, ca, &sealed, "seal", child.JobID)
	if scenario == "four-blockers" {
		for _, name := range []string{"prepared.json", handoffFile} {
			withPrivateAlias(t, dir, child, name, func() {
				if _, code, diag := runSandboxCLI(t, f, child.JobID, "run", "--implement"); code == 0 || !strings.Contains(diag, "duplicate JSON key") {
					t.Fatalf("dispatch with ambiguous %s: %d %s", name, code, diag)
				}
				assertAbsent(t, filepath.Join(child.directory(), jobRecordFile))
				assertAbsent(t, filepath.Join(dir, localClaimPin))
				assertAbsent(t, filepath.Join(dir, localClosurePin))
			})
		}
		t.Run("unclaimed orphan", func(t *testing.T) { checkOrphanCandidate(t, f, dir, sealed, false) })
	}
	if scenario == "draft-authority-after-seal" || scenario == "child-draft-authority-after-seal" {
		conflictDir := dir
		if scenario == "child-draft-authority-after-seal" {
			conflictDir = child.directory()
		}
		reservation := filepath.Join(dir, continuationFile)
		before := contents(t, reservation)
		withLocalDraftConflicts(t, conflictDir, func(t *testing.T, name string) {
			wantDiagnostic := name
			if scenario == "draft-authority-after-seal" && name == ".publication-fixture" {
				wantDiagnostic = "local repair journal conflict: continuation requires reconciled publication, delivery and reservation records"
			}
			if _, code, diag := runSandboxCLI(t, f, child.JobID, "run", "--implement"); code != 1 || !strings.Contains(diag, wantDiagnostic) {
				t.Fatalf("dispatch under conflicting authority exited %d: %s", code, diag)
			}
			assertAbsent(t, filepath.Join(dir, localClaimPin))
			if contents(t, reservation) != before {
				t.Fatal("refused dispatch changed the reservation")
			}
			assertAbsent(t, filepath.Join(child.directory(), jobRecordFile))
			assertAbsent(t, filepath.Join(child.directory(), jobAttemptDir))
			assertAbsent(t, filepath.Join(child.directory(), "compose-owner"))
		})
		return
	}
	if scenario == "bundle-after-seal" || scenario == "report-after-seal" {
		path := bundle
		if scenario == "report-after-seal" {
			path = report
		}
		fixtureOK(os.Remove(path))
		assertLocalRunRefused(t, f, child.JobID)
		assertAbsent(t, filepath.Join(child.directory(), jobRecordFile))
		return
	}
	if scenario == "scope-changed" {
		sealed.PublicationAuthorized = true
		fixtureOK(replaceJSON(child.directory(), handoffFile, ".test-", sealed, true))
		assertLocalRunRefused(t, f, child.JobID)
		assertAbsent(t, filepath.Join(child.directory(), jobRecordFile))
		return
	}
	if scenario == "claim-interruption" {
		fixtureOK(sealed.verifyContinuationBinding(true))
		requireJobState(t, f, child.JobID, "status", 0, "spent_unresolved", "unknown")
		requireJobState(t, f, child.JobID, "resume", 1, "spent_unresolved", "unknown")
		requireJobState(t, f, child.JobID, "stop", 0, "spent_unresolved", "unknown")
		assertLocalRunRefused(t, f, child.JobID)
		assertAbsent(t, filepath.Join(child.directory(), jobRecordFile))
		return
	}
	fault, outcome, exit := "rounds-local-final", "reviews_complete_no_findings", 0
	switch scenario {
	case "four-blockers":
		fault = "rounds-local-four-final"
	case "rejected-review":
		fault, outcome, exit = "rounds-local-rejected", "blocked", 1
	case "incomplete-followup":
		fault, outcome, exit = "rounds-local-gap", "blocked", 1
	case "nonmaterial":
		fault = "rounds-local-nonprogress"
	}
	candidate := "final"
	if strings.HasPrefix(scenario, "validation-") {
		if wantAllowance != grantRepair {
			outcome, exit = "validation_failed", 1
		}
		candidate = "intermediate"
	}
	write(t, filepath.Join(child.directory(), "fixture-candidate"), candidate, 0600)
	write(t, filepath.Join(child.directory(), "fixture-review-fault"), fault, 0600)
	write(t, filepath.Join(child.directory(), "fixture-expected-baseline"), prior.Candidate, 0600)
	write(t, filepath.Join(child.directory(), "fixture-expected-start"), prior.Candidate, 0600)
	write(t, filepath.Join(child.directory(), "fixture-expected-assignment"), d.writerAssignment(), 0600)
	if scenario == "validation-origin-changed" {
		assertChangedContinuationOriginRefused(t, f, sealed, report)
		return
	}
	requireJobState(t, f, child.JobID, "run", exit, outcome, "removed", "--implement")
	out := requireJobState(t, f, child.JobID, "status", 0, outcome, "removed")
	if strings.HasPrefix(scenario, "validation-") && wantAllowance != grantRepair {
		assertDeniedContinuationValidationRepair(t, sealed, out, wantAllowance)
		claim := fixtureValue(sealed.readOneOffClaim(dir))
		if claim.Prepared != preparedDigest(child) || claim.Claim != handoffDigest(sealed) {
			t.Fatal("narrowed allowance did not bind to the exact local reservation")
		}
		return
	}
	if scenario == "validation-repair" {
		assertContinuationRepair(t, sealed, out, prior)
	}
	if _, _, code := runCollectCLI(t, f, child.JobID); code == 0 {
		t.Fatal("child was collected before closure and inspection")
	}
	if scenario == "torn-closure" {
		r := fixtureValue(sealed.readOneOffClaim(dir))
		closed, evidence, err := localClosure(ctx, sealed, r, func(jobOutcome, inspectedDelivery) error { return nil })
		fixtureOK(err)
		r.Closed, r.Local.Candidate = &closed, evidence
		assertLocalTornTransition(t, f, dir, child, out, localClosurePin, r.closurePin(), nil)
		return
	}
	checkReplay := func(t *testing.T) {
		journal := filepath.Join(dir, continuationFile)
		saved := contents(t, journal)
		handoff := filepath.Join(child.directory(), handoffFile)
		originalSeal := contents(t, handoff)
		var again approvedPlan
		planSuccess(t, ca, &again, "seal", child.JobID)
		if !reflect.DeepEqual(again, sealed) || contents(t, journal) != saved {
			t.Fatal("seal replay changed the child or reservation")
		}
		damaged := strings.Replace(saved, `"finding":0,`, "", 1)
		write(t, journal, damaged, 0600)
		planFails(t, ca, "explicit integer index", "seal", child.JobID)
		if contents(t, journal) != damaged {
			t.Fatal("seal rewrote damaged selection")
		}
		write(t, journal, saved, 0600)
		priorReport := contents(t, report)
		write(t, report, priorReport+" ", 0600)
		defer write(t, report, priorReport, 0600)
		planFails(t, ca, "verified findings", "seal", child.JobID)
		if err := localFixtureCLI(f, nil, nil, "close-reviewed-continuation", child.JobID); err == nil || !strings.Contains(err.Error(), "verified findings") {
			t.Fatalf("closure with changed original report: %v", err)
		}
		if contents(t, handoff) != originalSeal || contents(t, journal) != saved || fixtureValue(sealed.readOneOffClaim(dir)).Claim != handoffDigest(sealed) {
			t.Fatal("refused replay changed the handoff or spent claim")
		}
	}
	if scenario == "four-blockers" {
		t.Run("claimed orphan", func(t *testing.T) { checkOrphanCandidate(t, f, dir, sealed, true) })
		checkAmbiguousPrivateSeal(t, f, dir, sealed)
		t.Run("claimed", checkReplay)
		assertAbsent(t, filepath.Join(dir, localClosurePin))
	}
	var closed, replayed continuationClosure
	fixtureOK(localFixtureCLI(f, nil, &closed, "close-reviewed-continuation", child.JobID))
	if scenario == "four-blockers" {
		t.Run("closed", checkReplay)
	}
	fixtureOK(localFixtureCLI(f, nil, &replayed, "close-reviewed-continuation", child.JobID))
	requireJobState(t, f, child.JobID, "stop", 0, "stopped", "removed")
	if !reflect.DeepEqual(closed, replayed) || closed.HandoffSHA256 != handoffDigest(sealed) || closed.Revision != out.Candidate || closed.Local == nil {
		t.Fatal("closure is not bound to the exact child candidate and approval")
	}
	r := fixtureValue(sealed.readOneOffClaim(dir))
	inspection := roundInspection{Ordinal: 1, Claim: r.Claim, Closure: closed.Local.Closure,
		Predecessor: prior.Candidate, Candidate: out.Candidate, PlanningSeconds: new(int64(1))}
	if scenario == "four-blockers" {
		assertPrivateChecks(t, sealed, out)
		assertPrivateClaim(t, sealed, r, d)
		if _, ok := sealed.draftAuthority(); ok || len(closed.Local.GroupDigests) != 4 {
			t.Fatal("unexpected local authority or repair scope")
		}
	}
	if exit != 0 {
		for _, later := range out.Reviews[1:] {
			if later.State != "not_run" {
				t.Fatal("local repair review continued after the first rejected or incomplete report")
			}
		}
		if scenario == "rejected-review" && len(out.Reviews[0].Rejected) != 1 {
			t.Fatal("local repair did not retain exactly one rejected review attempt")
		}
		inspection.Decision, inspection.Reason = roundStop, "ineligible_terminal"
		fixtureOK(localFixtureCLI(f, inspection, nil, "close-reviewed-continuation", child.JobID, "--inspect"))
		if _, _, code := runCollectCLI(t, f, child.JobID); code == 0 {
			t.Fatal("ineligible repair was collected")
		}
		return
	}
	fixtureOK(localFixtureFix(ctx, sealed, r, out, &inspection, scenario != "nonmaterial"))
	if scenario == "four-blockers" {
		invalid := inspection
		invalid.Groups = d.Groups[:1]
		for _, replacement := range []string{"", `"finding":null,`} {
			raw := bytes.Replace(fixtureValue(json.Marshal(invalid)), []byte(`"finding":0,`), []byte(replacement), 1)
			if err := localFixtureCLI(f, json.RawMessage(raw), nil, "close-reviewed-continuation", child.JobID, "--inspect"); err == nil || !strings.Contains(err.Error(), "explicit integer index") {
				t.Fatalf("invalid inspection index: %v", err)
			}
		}
		assertAbsent(t, filepath.Join(dir, localInspectionPin))
	}
	if scenario == "torn-inspection" {
		assertLocalTornTransition(t, f, dir, child, out, localInspectionPin, continuationDigest(inspection), &inspection)
		return
	}
	if scenario == "nonmaterial" {
		wasAccepted := inspection
		wasAccepted.Decision, wasAccepted.Reason = roundAccept, ""
		if _, err := closeContinuationWithInspection(ctx, child.JobID, &wasAccepted); err == nil {
			t.Fatal("a finding-free report and changed tree substituted for material repair")
		}
		fixtureOK(localFixtureCLI(f, inspection, nil, "close-reviewed-continuation", child.JobID, "--inspect"))
		if _, _, code := runCollectCLI(t, f, child.JobID); code == 0 {
			t.Fatal("a stopped nonmaterial repair was collected")
		}
		return
	}
	bad := inspection
	bad.Fixes = inspection.Fixes[:len(inspection.Fixes)-1]
	if _, err := closeContinuationWithInspection(ctx, child.JobID, &bad); err == nil {
		t.Fatal("inspection accepted without direct evidence of a material fix")
	}
	fixtureOK(localFixtureCLI(f, inspection, nil, "close-reviewed-continuation", child.JobID, "--inspect"))
	fixtureOK(localFixtureCLI(f, inspection, nil, "close-reviewed-continuation", child.JobID, "--inspect"))
	if _, diag, code := runCollectCLI(t, f, child.JobID); code != 0 {
		t.Fatalf("private collection refused: %s", diag)
	}
	assertLocalRunRefused(t, f, child.JobID)
	after := requireJobState(t, f, original.JobID, "status", 0, ownerFindingsOutcome, "removed")
	if !reflect.DeepEqual(prior, after) || contents(t, bundle) != before {
		t.Fatal("original terminal evidence changed")
	}
	assertAbsent(t, filepath.Join(dir, "delivery.git"))
}

func withLocalDraftConflicts(t *testing.T, dir string, check func(*testing.T, string)) {
	t.Helper()
	for _, name := range []string{publicationFile, publicationBlockerFile, draftDecisionFile, draftDecisionTemp + "fixture", ".publication-fixture"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, name)
			write(t, path, "{}", 0600)
			t.Cleanup(func() { fixtureOK(os.Remove(path)) })
			check(t, name)
		})
	}
}

func assertLocalTornTransition(t *testing.T, f fixture, dir string, child preparedPlan, want jobOutcome, pin, digest string, inspection *roundInspection) {
	t.Helper()
	paths := []string{filepath.Join(dir, continuationFile), filepath.Join(dir, localClaimPin),
		filepath.Join(child.directory(), jobRecordFile), filepath.Join(child.directory(), jobCleanupFile)}
	before := make(map[string]string)
	for _, path := range paths {
		before[path] = contents(t, path)
	}
	// Reproduce the first durable write of writeLocalContinuation.
	fixtureOK(replaceJSON(dir, pin, ".continuation-", digest, true))
	before[filepath.Join(dir, pin)] = contents(t, filepath.Join(dir, pin))

	got, code, diag := runSandboxCLI(t, f, child.JobID, "status")
	if code != 1 || !strings.Contains(got.Reason, errLocalRepairJournalConflict.Error()) || !strings.Contains(diag, pin) {
		t.Fatalf("status missed the torn transition: %+v, exit %d, stderr %q", got, code, diag)
	}
	got.Reason, got.NextAction = want.Reason, want.NextAction
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("status changed the verified child evidence\ngot  %+v\nwant %+v", got, want)
	}
	args := []string{"close-reviewed-continuation", child.JobID}
	if inspection != nil {
		args = append(args, "--inspect")
	}
	if err := localFixtureCLI(f, inspection, nil, args...); err == nil || !strings.Contains(err.Error(), pin) {
		t.Fatalf("registration should refuse the torn transition: %v", err)
	}
	if _, diag, code := runCollectCLI(t, f, child.JobID); code != 1 || !strings.Contains(diag, pin) {
		t.Fatalf("collection should refuse the torn transition, exit %d: %s", code, diag)
	}
	for _, command := range [][]string{{"resume"}, {"stop"}, {"stop", "--preserve"}} {
		if _, code, diag := runSandboxCLI(t, f, child.JobID, command[0], command[1:]...); code != 1 || !strings.Contains(diag, pin) {
			t.Fatalf("%v should refuse the torn transition, exit %d: %s", command, code, diag)
		}
	}
	assertLocalRunRefused(t, f, child.JobID)
	assertAbsent(t, filepath.Join(child.directory(), "delivery.git"))
	assertAbsent(t, filepath.Join(child.directory(), jobAttemptDir, jobPreservationDir))
	for path, want := range before {
		if contents(t, path) != want {
			t.Fatalf("read-only status or refused operation changed %s", path)
		}
	}
}

func checkOrphanCandidate(t *testing.T, f fixture, dir string, child approvedPlan, claimed bool) {
	t.Helper()
	journal, pin := filepath.Join(dir, continuationFile), filepath.Join(dir, localClaimPin)
	saved := contents(t, journal)
	r := fixtureValue(child.readOneOffClaim(dir))
	if r.Closed != nil || r.Local.Candidate != nil || (r.Claim != "") != claimed {
		t.Fatal("expected an open reservation at the requested claim state")
	}
	var spent string
	if claimed {
		spent = contents(t, pin)
	}
	r.Local.Candidate = &r.Local.Origin
	damaged := string(fixtureValue(json.Marshal(r)))
	write(t, journal, damaged, 0600)
	defer write(t, journal, saved, 0600)
	const diagnostic = "candidate evidence without a closure"
	planFails(t, child.Approval, diagnostic, "seal", child.JobID)
	if claimed {
		if err := localFixtureCLI(f, nil, nil, "close-reviewed-continuation", child.JobID); err == nil || !strings.Contains(err.Error(), diagnostic) {
			t.Fatalf("closure with orphan candidate: %v", err)
		}
		if contents(t, pin) != spent {
			t.Fatal("changed spent claim")
		}
	} else {
		assertLocalRunRefused(t, f, child.JobID)
		assertAbsent(t, pin)
		assertAbsent(t, filepath.Join(child.directory(), jobRecordFile))
	}
	assertAbsent(t, filepath.Join(dir, localClosurePin))
	if contents(t, journal) != damaged {
		t.Fatal("overwrote orphan evidence")
	}
}

func withPrivateAlias(t *testing.T, dir string, child preparedPlan, name string, check func()) {
	t.Helper()
	journal, path := filepath.Join(dir, continuationFile), filepath.Join(child.directory(), name)
	saved, original := contents(t, journal), contents(t, path)
	damaged := strings.Replace(original, "{", `{"ſource":"conflict",`, 1)
	write(t, path, damaged, 0600)
	defer write(t, path, original, 0600)
	check()
	if contents(t, path) != damaged || contents(t, journal) != saved {
		t.Fatal("refusal changed retained evidence")
	}
}

func checkAmbiguousPrivateSeal(t *testing.T, f fixture, dir string, child approvedPlan) {
	t.Helper()
	journal, pin := filepath.Join(dir, continuationFile), filepath.Join(dir, localClaimPin)
	saved, spent := contents(t, journal), contents(t, pin)
	for _, name := range []string{"prepared.json", handoffFile} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(child.directory(), name)
			original := contents(t, path)
			defer write(t, path, original, 0600)
			for _, key := range []string{"source", "ſource"} {
				// The genuine source comes last, so ordinary decoding masks the conflict.
				damaged := strings.Replace(original, "{", `{"`+key+`":"conflict",`, 1)
				write(t, path, damaged, 0600)
				planFails(t, child.Approval, "duplicate JSON key", "seal", child.JobID)
				if err := localFixtureCLI(f, nil, nil, "close-reviewed-continuation", child.JobID); err == nil || !strings.Contains(err.Error(), "duplicate JSON key") {
					t.Fatalf("closure with ambiguous %s: %v", name, err)
				}
				assertAbsent(t, filepath.Join(dir, localClosurePin))
				if contents(t, path) != damaged || contents(t, journal) != saved || contents(t, pin) != spent {
					t.Fatal("refusal changed the child or claim")
				}
			}
			write(t, path, original, 0600)
			var again approvedPlan
			planSuccess(t, child.Approval, &again, "seal", child.JobID)
			if !reflect.DeepEqual(again, child) || contents(t, path) != original || contents(t, journal) != saved || contents(t, pin) != spent {
				t.Fatal("restored replay changed the child or claim")
			}
		})
	}
}

func assertLocalRunRefused(t *testing.T, f fixture, id string) {
	t.Helper()
	if _, code, _ := runSandboxCLI(t, f, id, "run", "--implement"); code == 0 {
		t.Fatal("spent or stale local repair launched a writer")
	}
}

func localFixtureFix(ctx context.Context, p approvedPlan, r continuationReservation, out jobOutcome, i *roundInspection, material bool) error {
	_, _, err := localClosure(ctx, p, r, func(_ jobOutcome, imported inspectedDelivery) error {
		store := imported.store
		patches, err := roundPatches(ctx, store, p, i.Predecessor, i.Candidate)
		if err != nil {
			return err
		}
		path, disposition := "case-1.txt", "fixed"
		if !material {
			path, disposition = "repair-evidence.txt", "unresolved"
		}
		before, err := implementationGitOutput(ctx, store, "ls-tree", "-z", i.Predecessor, "--", path)
		if err != nil {
			return err
		}
		entry, err := implementationGitOutput(ctx, store, "ls-tree", "-z", i.Candidate, "--", path)
		if err != nil {
			return err
		}
		i.Patches, i.Scope, i.Exposure, i.Checks, i.Decision = &patches, true, true, true, roundAccept
		i.Fixes = []roundFixEvidence{{GroupSHA256: continuationDigest(r.Local.Groups[0]), ID: "case-1",
			Disposition: disposition, Path: path, BeforeEntry: before, AfterEntry: entry, AfterCode: "assert expected behavior for case-1",
			Behavior: "The new assertion exercises the approved input that had no assertion in the predecessor."}}
		if !material {
			i.Decision, i.Reason = roundStop, "nonprogress"
			i.Fixes[0].BeforeCode, i.Fixes[0].AfterCode = "stable assertion one", "stable assertion one"
			i.Fixes[0].Behavior = "The assertion stayed unchanged while the writer changed an unrelated file."
		}
		for _, group := range r.Local.Groups[1:] {
			if !group.blocks() {
				continue
			}
			path := group.RepairPaths[0]
			entry, err := implementationGitOutput(ctx, store, "ls-tree", "-z", i.Candidate, "--", path)
			if err != nil {
				return err
			}
			i.Fixes = append(i.Fixes, roundFixEvidence{GroupSHA256: continuationDigest(group), ID: group.ID, Disposition: "fixed", Path: path, AfterEntry: entry, AfterCode: "assert expected behavior for " + group.ID, Behavior: "Added the missing input assertion for " + group.ID})
		}
		if !strings.Contains(entry, path) || out.Outcome != "reviews_complete_no_findings" {
			panic("fixture repair lacks the expected assertion or finding-free reports")
		}
		return nil
	})
	return err
}

func localFixtureCLI(f fixture, input, output any, args ...string) error {
	cmd := exec.Command(f.tool, append([]string{"fixture-cli", "job"}, args...)...)
	if input != nil {
		raw, err := json.Marshal(input)
		if err != nil {
			return err
		}
		cmd.Stdin = bytes.NewReader(raw)
	}
	raw, err := cmd.Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			return errors.Join(err, errors.New(string(exit.Stderr)))
		}
		return err
	}
	if output != nil {
		return json.Unmarshal(raw, output)
	}
	return nil
}

func installLocalRemoteTripwires(t *testing.T, bin, git string) string {
	t.Helper()
	// The parent keeps the shims on PATH. Each invocation sends their output
	// to a fresh log owned by the original run or the selected repair case.
	log := filepath.Join(t.TempDir(), "unexpected-remote-effects")
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'" }
	write(t, filepath.Join(bin, "git"), fmt.Sprintf(`#!/bin/sh
effect=
local_endpoint=
for arg do
	case "$arg" in
		ls-remote|push|fetch|https://*|http://*|ssh://*|git@*)
			effect="$arg"
			;;
		"${WRANGLR_TEST_PRIVATE_DRAFT_ENDPOINT:-}")
			local_endpoint="$arg"
			;;
	esac
done
case "$effect" in
	'') ;;
	fetch)
		if test -n "$local_endpoint" && test -n "${WRANGLR_TEST_PRIVATE_DRAFT_BASE:-}"; then
			case "$*" in
				*" fetch --no-tags --no-recurse-submodules --no-write-fetch-head --no-auto-maintenance -- $local_endpoint $WRANGLR_TEST_PRIVATE_DRAFT_BASE:refs/wranglr/observed-base")
					exec %s "$@" ;;
			esac
		fi
		printf 'git fetch\n' >> %s
		exit 97
		;;
	ls-remote|push)
		if test -n "$local_endpoint"; then exec %s "$@"; fi
		printf 'git %%s\n' "$effect" >> %s
		exit 97
		;;
	*)
		printf 'git %%s\n' "$effect" >> %s
		exit 97
		;;
esac
exec %s "$@"
`, quote(git), quote(log), quote(git), quote(log), quote(log), quote(git)), 0700)
	write(t, filepath.Join(bin, "gh"), fmt.Sprintf(`#!/bin/sh
printf 'GitHub access\n' >> %s
exit 97
`, quote(log)), 0700)
	return log
}

func checkLocalRemoteTripwire(t *testing.T, phase, log string) {
	t.Helper()
	if data, err := os.ReadFile(log); !os.IsNotExist(err) {
		t.Errorf("%s: expected zero GitHub and remote Git operations, got %q (%v)", phase, data, err)
	}
}

func TestLocalRemoteTripwireLogsAreIsolated(t *testing.T) {
	requireOwnerFixtureHost(t)
	bin := t.TempDir()
	runTripwire := func(tool string, args ...string) {
		t.Helper()
		err := exec.CommandContext(t.Context(), filepath.Join(bin, tool), args...).Run()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 97 {
			t.Fatalf("%s tripwire returned %v, want exit 97", tool, err)
		}
	}
	unexpectedGit := filepath.Join(bin, "no-fallback-git")
	originalLog := installLocalRemoteTripwires(t, bin, unexpectedGit)
	runTripwire("git", "ls-remote")
	repairLog := installLocalRemoteTripwires(t, bin, unexpectedGit)
	assertAbsent(t, repairLog)
	runTripwire("gh")
	if original, repair := contents(t, originalLog), contents(t, repairLog); original != "git ls-remote\n" || repair != "GitHub access\n" {
		t.Fatalf("unexpected tripwire logs: original %q, repair %q", original, repair)
	}
}
