package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type historicalValidationRecords map[string]json.RawMessage

func historicalValidationApprovals(t *testing.T) map[string]historicalValidationRecords {
	t.Helper()
	// Produced by capture_test.go in testdata/legacy-validation, run at
	// 643079f068ed104c649729d96394d88d2b0f2af9. The capture keeps wire order and
	// replaces only per-run inputs and their dependent digests with slots.
	var capture map[string]historicalValidationRecords
	fixtureOK(json.Unmarshal(fixtureValue(os.ReadFile("testdata/legacy-validation/approvals.json")), &capture))
	return capture
}

func historicalValidationSHA256(data string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(data)))
}

func TestHistoricalValidationDraftApproval(t *testing.T) {
	requireOwnerFixtureHost(t)
	records := historicalValidationApprovals(t)["draft"]
	f, b := managedPlanningFixtureWithReviews(t, true, repairCheckNames)
	replayHistoricalValidationApproval(t, f, b, records, true)
}

func replayHistoricalValidationApproval(t *testing.T, f fixture, b planningBrief, records historicalValidationRecords, draft bool) approvedPlan {
	t.Helper()
	// Build only the filesystem and Git inputs. Install all approval records
	// from the historical capture without preparing, reviewing or sealing anew.
	jobs := fixtureValue(jobsDirectory())
	mkdir(t, jobs)
	dir := fixtureValue(os.MkdirTemp(jobs, "plan-"))
	checkout := filepath.Join(dir, "checkout")
	mkdir(t, checkout)
	source, g := planningGit{dir: b.Source}, planningGit{dir: checkout}
	fixtureOK(g.initialize(source, fixtureValue(source.objectFormat()), b))
	const specPath = "docs/specs/phase plan.md"
	spec := filepath.Join(checkout, specPath)
	mkdir(t, filepath.Dir(spec))
	write(t, spec, validationFixtureSpec, 0600)
	config := historicalValidationSHA256(contents(t, filepath.Join(checkout, ".git", "config")))
	fixtureValue(g.output("add", "--", specPath))
	tree := strings.TrimSpace(fixtureValue(g.output("write-tree")))
	commit := strings.TrimSpace(fixtureValue(g.input("", b.GitIdentity.environment(),
		"commit-tree", tree, "-p", b.BaseID, "--no-gpg-sign", "-m", "Historical validation fixture")))
	fixtureValue(g.output("update-ref", "refs/heads/"+b.TopicBranch, commit, b.BaseID))

	var review struct {
		Binding struct {
			Path   string `json:"spec_path"`
			SHA256 string `json:"sha256"`
		} `json:"binding"`
	}
	fixtureOK(json.Unmarshal(records["review.json"], &review))
	if review.Binding.Path != specPath || review.Binding.SHA256 != historicalValidationSHA256(validationFixtureSpec) {
		t.Fatal("the captured review does not bind the exact fixture spec")
	}
	copyPath := filepath.Join(dir, "proposal-"+review.Binding.SHA256+".md")
	write(t, copyPath, validationFixtureSpec, 0600)

	quoted := func(s string) string { return string(fixtureValue(json.Marshal(s))) }
	slots := []string{
		quoted("@checkout@"), quoted(checkout),
		quoted("@source@"), quoted(b.Source),
		quoted("@job@"), quoted(filepath.Base(dir)),
		quoted("@base@"), quoted(b.BaseID),
		quoted("@config@"), quoted(config),
		quoted("@copy@"), quoted(copyPath),
		quoted("@commit@"), quoted(commit),
		quoted("@setup@"), strings.TrimSpace(contents(t, filepath.Join(f.p.state, "verified.json"))),
		quoted("@decision@"), quoted("synthetic legacy validation decision"),
		quoted("@choice@"), quoted("1"),
	}
	render := func(name string) string {
		t.Helper()
		raw, ok := records[name]
		if !ok {
			t.Fatalf("missing historical %s", name)
		}
		return strings.NewReplacer(slots...).Replace(string(raw))
	}
	prepared := render("prepared.json")
	preparedHash := historicalValidationSHA256(prepared)
	slots = append(slots, quoted("@prepared@"), quoted(preparedHash))
	if draft {
		// Rebind the old digest preimages using captured JSON, including the
		// original binding and policies. The capture test checked this recipe
		// against the digest issued by the historical producer.
		var wire struct {
			Binding json.RawMessage
			Round   json.RawMessage `json:"automatic_repair_policy"`
			Private json.RawMessage `json:"pre_draft_repair"`
		}
		fixtureOK(json.Unmarshal([]byte(render("review.json")), &wire))
		draftHash := historicalValidationSHA256(fmt.Sprintf(`{"prepared_sha256":%q,"binding":%s,"effects":["initial_topic_push","draft_create","ordinary_in_scope_topic_fast_forward","managed_draft_stop_summary_body_only"]}`, preparedHash, wire.Binding))
		roundHash := historicalValidationSHA256(fmt.Sprintf(`{"draft_review_sha256":%q,"policy":%s}`, draftHash, wire.Round))
		reviewHash := historicalValidationSHA256(fmt.Sprintf(`{"original_draft_review_sha256":%q,"pre_draft_repair":%s}`, roundHash, wire.Private))
		slots = append(slots, quoted("@review@"), quoted(reviewHash))
	}
	handoff := render("approved.json")
	handoffHash := historicalValidationSHA256(handoff)
	slots = append(slots, quoted("@handoff@"), quoted(handoffHash))

	for _, name := range []string{"prepared.json", "approved.json", "draft-prepared.json", "draft-reviewed.json", "draft-decision.json"} {
		if _, ok := records[name]; ok {
			write(t, filepath.Join(dir, name), render(name)+"\n", 0600)
		}
	}
	var capturedReview struct {
		Binding     json.RawMessage
		DraftSHA256 string `json:"draft_review_sha256"`
	}
	var capturedSeal struct{ Approval json.RawMessage }
	fixtureOK(json.Unmarshal([]byte(render("review.json")), &capturedReview))
	fixtureOK(json.Unmarshal([]byte(handoff), &capturedSeal))
	loaded := fixtureValue(readJobPreparation(dir))
	a := fixtureValue(readSealedJob(dir))
	if preparedDigest(loaded) != preparedHash || handoffDigest(a) != handoffHash ||
		!bytes.Equal(fixtureValue(json.Marshal(a.Approval.Binding)), capturedReview.Binding) ||
		string(a.Approval.DraftReviewSHA256) != capturedReview.DraftSHA256 ||
		a.Limits.ValidationRepairs != "" || a.Approval.Binding.ValidationRepairs != "" {
		t.Fatal("the candidate changed historical approval identity or allowance")
	}

	var stdout, stderr bytes.Buffer
	c := cli{in: bytes.NewReader(capturedSeal.Approval), out: &stdout, err: &stderr}
	if c.run([]string{"plan", "seal", a.JobID}) != 0 || stderr.Len() != 0 || strings.TrimSpace(stdout.String()) != handoff {
		t.Fatalf("historical seal did not replay exactly: %s", stderr.String())
	}
	for _, allowance := range []validationAllowance{"0", "1"} {
		changed := a.Approval
		changed.Binding.ValidationRepairs = allowance
		planFails(t, changed, "approval binding", "seal", a.JobID)
	}

	if _, allowed := a.draftAuthority(); allowed != draft || a.hasPreDraftGrant() != draft || a.hasDraftRounds() != draft {
		t.Fatal("historical draft authority changed")
	}
	if draft {
		fixtureOK(a.checkFreshDraftReview(a.Approval, true))
		fixtureOK(modernDraftGrant(dir, a, draftInitialPush, draftCreate, draftFastForward, draftStopSummary))
		if string(fixtureValue(json.Marshal(a.draftDecisionEvidence()))) != render("draft-decision.json") {
			t.Fatal("historical draft decision identity changed")
		}
	}
	decision := continuationDecision{ValidationRepairs: "1", AutomaticReviewRepair: draft}
	if draft {
		decision.Rounds = &roundPrepareInput{Ordinal: 1}
	}
	if a.continuationAllowance(decision, !draft) != "0" {
		t.Fatal("historical omission granted continuation validation repair")
	}
	for name := range records {
		if name != "review.json" && contents(t, filepath.Join(dir, name)) != render(name)+"\n" {
			t.Fatalf("seal replay rewrote %s", name)
		}
	}
	return a
}
