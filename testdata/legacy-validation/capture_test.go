package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// Copy this file into the package root at 643079f068ed104c649729d96394d88d2b0f2af9.
func TestCaptureLegacyValidationApprovals(t *testing.T) {
	requireOwnerFixtureHost(t)
	captured := make(map[string]map[string]json.RawMessage)
	for _, kind := range []string{"local", "draft"} {
		t.Run(kind, func(t *testing.T) {
			f, brief := managedPlanningFixtureWithReviews(t, true, repairCheckNames)
			brief.Limits = planningLimits{new(int64(0)), new(int64(622)), ""}
			if kind == "draft" {
				brief.DraftIntent = fixtureDraftIntent(brief)
			}
			var p preparedPlan
			planSuccess(t, brief, &p, "prepare")
			writeDraft(t, p, validationFixtureSpec)

			var stdout, stderr bytes.Buffer
			c := cli{in: strings.NewReader(""), out: &stdout, err: &stderr}
			if c.run([]string{"plan", "review", p.JobID}) != 0 || stderr.Len() != 0 {
				t.Fatal(stderr.String())
			}
			rawReview := bytes.TrimSpace(stdout.Bytes())
			var review reviewProposal
			fixtureOK(json.Unmarshal(rawReview, &review))
			const decision = "synthetic legacy validation decision"
			approval := planningApproval{Binding: review.Binding, Decision: decision,
				Consumption:       planningConsumption{new(int64(0)), new(int64(22))},
				DraftReviewSHA256: draftReviewHash(review.DraftReviewSHA256)}
			const choice = "1"
			if kind == "draft" {
				approval.DraftOwnerResponse = choice
			}
			var a approvedPlan
			planSuccess(t, approval, &a, "seal", p.JobID)
			loaded := fixtureValue(readSealedJob(p.directory()))
			fixtureOK(loaded.checkSealedCheckout())
			if _, grant := loaded.draftAuthority(); grant != (kind == "draft") ||
				loaded.hasPreDraftGrant() != (kind == "draft") || loaded.Limits.ValidationRepairs != "" {
				t.Fatal("unexpected historical approval authority")
			}

			record := func(name string) string {
				return strings.TrimSpace(contents(t, filepath.Join(p.directory(), name)))
			}
			prepared, handoff := record("prepared.json"), record(handoffFile)
			var inputs struct{ Setup json.RawMessage }
			fixtureOK(json.Unmarshal([]byte(prepared), &inputs))
			digest := func(data string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(data))) }
			quoted := func(s string) string { return string(fixtureValue(json.Marshal(s))) }
			slots := []string{
				quoted(p.Checkout), quoted("@checkout@"),
				quoted(p.Source), quoted("@source@"),
				quoted(p.JobID), quoted("@job@"),
				quoted(p.BaseID), quoted("@base@"),
				quoted(p.GitConfigSHA256), quoted("@config@"),
				quoted(review.Copy), quoted("@copy@"),
				quoted(a.CommitID), quoted("@commit@"),
				string(inputs.Setup), quoted("@setup@"),
				quoted(decision), quoted("@decision@"),
			}
			records := map[string]string{"prepared.json": prepared, "review.json": string(rawReview), handoffFile: handoff}
			if kind == "draft" {
				fixtureOK(modernDraftGrant(p.directory(), loaded, draftInitialPush, draftCreate, draftFastForward, draftStopSummary))
				var wire struct {
					Binding json.RawMessage
					Round   json.RawMessage `json:"automatic_repair_policy"`
					Private json.RawMessage `json:"pre_draft_repair"`
				}
				fixtureOK(json.Unmarshal(rawReview, &wire))
				preparedHash := digest(prepared)
				draft := digest(fmt.Sprintf(`{"prepared_sha256":%q,"binding":%s,"effects":["initial_topic_push","draft_create","ordinary_in_scope_topic_fast_forward","managed_draft_stop_summary_body_only"]}`, preparedHash, wire.Binding))
				round := digest(fmt.Sprintf(`{"draft_review_sha256":%q,"policy":%s}`, draft, wire.Round))
				reviewHash := digest(fmt.Sprintf(`{"original_draft_review_sha256":%q,"pre_draft_repair":%s}`, round, wire.Private))
				if reviewHash != review.DraftReviewSHA256 || record(draftPreparationFile) != quoted(preparedHash) ||
					handoffDigest(a) != digest(handoff) {
					t.Fatal("portable digest recipe differs from the historical producer")
				}
				slots = append(slots, quoted(preparedHash), quoted("@prepared@"), quoted(reviewHash), quoted("@review@"),
					quoted(digest(handoff)), quoted("@handoff@"), quoted(choice), quoted("@choice@"))
				for _, name := range []string{draftPreparationFile, draftReviewFile, draftDecisionFile} {
					records[name] = record(name)
				}
			}
			normalize := strings.NewReplacer(slots...)
			out := make(map[string]json.RawMessage)
			for name, raw := range records {
				normalized := normalize.Replace(raw)
				if strings.Contains(normalized, "validation_repairs") || strings.Contains(normalized, f.base) ||
					strings.Contains(normalized, f.tool) || strings.Contains(normalized, decision) || !json.Valid([]byte(normalized)) {
					t.Fatalf("%s contains unrecognized capture data", name)
				}
				out[name] = json.RawMessage(normalized)
			}
			if kind == "local" {
				dir := p.directory()
				write(t, filepath.Join(dir, "fixture-validation"), "legacy", 0600)
				write(t, filepath.Join(dir, "fixture-review-fault"), "validation-repair", 0600)
				requireJobState(t, f, p.JobID, "run", 1, "validation_failed", "removed", "--implement")
				status := requireJobState(t, f, p.JobID, "status", 0, "validation_failed", "removed")
				if status.LastAttempt != 1 || status.ValidationRepairAttempted || record(handoffFile) != handoff {
					t.Fatal("historical omission changed the seal or attempted a repair")
				}
			}
			captured[kind] = out
		})
	}
	if !t.Failed() {
		fmt.Printf("LEGACY_VALIDATION_CAPTURE=%s\n", fixtureValue(json.Marshal(captured)))
	}
}
