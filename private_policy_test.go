package main

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func historicalPolicyInput() approvedPlan {
	var p approvedPlan
	p.JobID = "fixture"
	p.SpecPath = "spec.md"
	p.BaseID = strings.Repeat("a", 40)
	p.Limits = planningLimits{new(int64(0)), new(int64(14400)), grantRepair}
	p.DraftIntent = &draftIntent{"github.example.invalid/team/project", "https://github.example.invalid/team/project.git", "https", "refs/heads/main", "refs/heads/topic"}
	p.Approval = planningApproval{Binding: proposalBinding{"", p.JobID, p.SpecPath, p.BaseID, strings.Repeat("b", 64), grantRepair}, Decision: "draft approved", DraftOwnerResponse: "1", Consumption: planningConsumption{new(int64(0)), new(int64(12))}}
	return p
}

func TestHistoricalStagedPrivatePolicy(t *testing.T) {
	requireOwnerFixtureHost(t)
	f, b := managedPlanningFixtureWithReviews(t, true, stagedFixtureChecks)
	seedPrivateCheckInputs(t, f, &b)
	b.RequiredChecks = []string{"status-collection", "offline-go"}
	b.FinalChecks = finalSelection{"plugin-check", "check-cli"}
	b.DraftIntent = fixtureDraftIntent(b)
	b.Limits = planningLimits{new(int64(0)), new(int64(600)), grantRepair}
	var p preparedPlan
	planSuccess(t, b, &p, "prepare")
	writeDraft(t, p, privateRepairSpec)
	approval := reviewDraft(t, p)
	approval.DraftOwnerResponse = "1"
	digest := p.preDraftReviewDigest(approval.Binding, p.legacyPreDraftPolicy())
	approval.DraftReviewSHA256 = draftReviewHash(digest)
	fixtureOK(replaceJSON(p.directory(), draftReviewFile, ".draft-reviewed-", reviewedDraft{approval.Binding, digest}, true))
	var sealed approvedPlan
	planSuccess(t, approval, &sealed, "seal", p.JobID)
	planSuccess(t, approval, nil, "seal", p.JobID)
	fixtureOK(sealed.verifyRoundGrant(p.directory()))
	if !reflect.DeepEqual(sealed.Stages.Focused, []implementationCheck{repairCheckPlan[1], repairCheckPlan[0]}) ||
		!reflect.DeepEqual(sealed.Stages.Final, repairCheckPlan[2:]) {
		t.Fatal("historical seal changed literal check mappings or their stage order")
	}
	config := fixtureValue(sealed.currentCookbook()).Config
	for _, tc := range []struct {
		name, diagnostic string
		focused, final   []string
		editCommand      bool
	}{
		{"missing command", "missing or changed required pre-draft check", []string{"offline-go"}, b.FinalChecks, false},
		{"changed command", "missing or changed required pre-draft check", b.RequiredChecks, b.FinalChecks, true},
		{"extra final command", "additional pre-draft checks must be focused", b.RequiredChecks, []string{"plugin-check", "check-cli", "check-cli-focused"}, false},
		{"check-cli focused", "full suite must run at final inspection", []string{"status-collection", "offline-go", "check-cli"}, []string{"plugin-check"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, c := sealed.preparedPlan, config
			p.RequiredChecks, p.FinalChecks = tc.focused, tc.final
			if tc.editCommand {
				c.ImplementationChecks = slices.Clone(c.ImplementationChecks)
				c.ImplementationChecks[0].Argv = []string{"/usr/local/bin/wranglr-go-check", "different"}
			}
			p.Stages = fixtureValue(p.resolveStages(c))
			fixtureOK(p.preDraftChecks(c, p.Stages.Focused))
			if err := p.checkReviewedPlan(sealed.legacyPreDraftPolicy(), p.Stages.Focused); err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
				t.Fatalf("historical plan should refuse %q, got %v", tc.diagnostic, err)
			}
			fixtureOK(p.checkReviewedPlan(p.preDraftPolicy(), p.Stages.Focused))
		})
	}
}

// Captured with the serializers at 6d2db43de468847e81f51b42d0e936442c145ff4
// using historicalPolicyInput. Keep both the digest and the entire decision
// literal so changes to either wire layout cannot update the expected values.
func TestHistoricalPrivatePolicies(t *testing.T) {
	p := historicalPolicyInput()
	b := p.Approval.Binding
	for _, tc := range []struct {
		name, got, digest, decision string
		private                     bool
	}{
		{"automatic", p.legacyRoundsDigest(b), "451d35824c95277ebedf05cc4ae8c4cb63b212fa686d74373f0a166c3ba48e4e",
			`{"handoff_sha256":"3e8742316fb7383171e86a0ddaf9a100094e1e54cd76f0ba72316181878cbda4","decision":"draft approved","reviewed_sha256":"451d35824c95277ebedf05cc4ae8c4cb63b212fa686d74373f0a166c3ba48e4e","binding":{"job_id":"fixture","spec_path":"spec.md","base_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","sha256":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","validation_repairs":1},"destination":{"repository":"github.example.invalid/team/project","push_endpoint":"https://github.example.invalid/team/project.git","transport":"https","base_ref":"refs/heads/main","topic_ref":"refs/heads/topic"},"response":"1","effects":["initial_topic_push","draft_create","ordinary_in_scope_topic_fast_forward","managed_draft_stop_summary_body_only"],"automatic_repair_policy":{"version":2,"total_attempts":3,"private_in_scope_repair":true,"same_draft_fast_forwards":1,"stop_body_updates":1,"validation_repairs":1}}`, false},
		{"capped", p.preDraftReviewDigest(b, p.cappedPreDraftPolicy()), "8425cbff276928d4ad176beb115dd76f863e81e8ba1876c97f2742ec1233b430",
			`{"handoff_sha256":"03a7d9bc6c2ffafaa035602ce97c9f5552da0761737076fb19f35baf2a884f25","decision":"draft approved","reviewed_sha256":"8425cbff276928d4ad176beb115dd76f863e81e8ba1876c97f2742ec1233b430","binding":{"job_id":"fixture","spec_path":"spec.md","base_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","sha256":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","validation_repairs":1},"destination":{"repository":"github.example.invalid/team/project","push_endpoint":"https://github.example.invalid/team/project.git","transport":"https","base_ref":"refs/heads/main","topic_ref":"refs/heads/topic"},"response":"1","effects":["initial_topic_push","draft_create","ordinary_in_scope_topic_fast_forward","managed_draft_stop_summary_body_only"],"pre_draft_repair":{"slots":1,"eligibility":"First personal Linux amd64 Managed Compose v2 candidate with passing ordered checks, three complete independent reviews, no resolution or generic corrections, confirmed removal and no publication","scope":"One private writer for all verified in-scope blockers (1-3), then rerun all checks and focused reviews. Require Lead acceptance before initial push and draft. No further writer or publication of blockers.","cumulative_active_seconds":14400},"automatic_repair_policy":{"version":2,"total_attempts":3,"private_in_scope_repair":true,"same_draft_fast_forwards":1,"stop_body_updates":1,"validation_repairs":1}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.digest {
				t.Fatal("historical review digest changed", tc.got)
			}
			p.Approval.DraftReviewSHA256 = draftReviewHash(tc.digest)
			if !p.hasDraftRounds() || p.hasPreDraftGrant() != tc.private || string(fixtureValue(json.Marshal(p.draftDecisionEvidence()))) != tc.decision {
				t.Fatal("historical authority or decision evidence changed")
			}
		})
	}
}

// Captured before changing eligibility, with historicalPolicyInput and an
// explicit [] selection using the all-blocker serializer at 6c46357d.
func TestHistoricalEmptyPrivatePolicy(t *testing.T) {
	p := historicalPolicyInput()
	p.RequiredChecks = []string{}
	const digest = "5660e4b623bf235a0f998a961dad6ecb72c6de3cdcff8827b1069e13d0e9fbd4"
	const decision = `{"handoff_sha256":"b065b500d53350340a86aa2038301d12e885a58492d97b34c543d10102be8bb8","decision":"draft approved","reviewed_sha256":"5660e4b623bf235a0f998a961dad6ecb72c6de3cdcff8827b1069e13d0e9fbd4","binding":{"job_id":"fixture","spec_path":"spec.md","base_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","sha256":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","validation_repairs":1},"destination":{"repository":"github.example.invalid/team/project","push_endpoint":"https://github.example.invalid/team/project.git","transport":"https","base_ref":"refs/heads/main","topic_ref":"refs/heads/topic"},"response":"1","effects":["initial_topic_push","draft_create","ordinary_in_scope_topic_fast_forward","managed_draft_stop_summary_body_only"],"pre_draft_repair":{"slots":1,"eligibility":"First personal Linux amd64 Managed Compose v2 candidate with passing ordered checks, three complete independent reviews, no resolution or generic corrections, confirmed removal and no publication","scope":"One private writer for all verified in-scope blockers regardless of count, within existing assignment, time and evidence limits, then rerun all checks and focused reviews. Require Lead acceptance before initial push and draft. No further writer or publication of blockers.","cumulative_active_seconds":14400},"automatic_repair_policy":{"version":2,"total_attempts":3,"private_in_scope_repair":true,"same_draft_fast_forwards":1,"stop_body_updates":1,"validation_repairs":1}}`
	p.Approval.DraftReviewSHA256 = digest
	policy := p.reviewedPreDraftPolicy(p.Approval)
	if policy == nil || *policy != p.legacyPreDraftPolicy() || !p.hasDraftRounds() ||
		string(fixtureValue(json.Marshal(p.draftDecisionEvidence()))) != decision {
		t.Fatal("historical empty review, effects or decision scope changed")
	}
	for _, checks := range [][]implementationCheck{{}, readmeRunnerChecks} {
		p.RequiredChecks = []string{}
		for _, c := range checks {
			p.RequiredChecks = append(p.RequiredChecks, c.Name)
		}
		for _, old := range []preDraftPolicy{p.cappedPreDraftPolicy(), p.legacyPreDraftPolicy()} {
			if p.roundsDraftReviewDigest(p.Approval.Binding) == p.preDraftReviewDigest(p.Approval.Binding, old) ||
				p.checkReviewedPlan(old, checks) == nil {
				t.Fatal("historical authority expanded to project plans")
			}
		}
		fixtureOK(p.checkReviewedPlan(p.preDraftPolicy(), checks))
		p.Approval.DraftReviewSHA256 = draftReviewHash(p.legacyRoundsDigest(p.Approval.Binding))
		if !p.hasDraftRounds() || p.hasPreDraftGrant() || p.draftDecisionEvidence().PreDraft != nil {
			t.Fatal("historical rounds-only seal gained a private repair")
		}
	}
}
