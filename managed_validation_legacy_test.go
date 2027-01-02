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

func TestHistoricalValidationFirstSeal(t *testing.T) {
	requireOwnerFixtureHost(t)
	capture := historicalValidationApprovals(t)
	for _, kind := range []string{"local", "draft"} {
		t.Run(kind, func(t *testing.T) {
			t.Run("first-seal", func(t *testing.T) {
				f, b := managedPlanningFixtureWithReviews(t, true, repairCheckNames)
				p, render := stageHistoricalValidation(t, f, b, capture[kind], true)
				a := sealHistoricalValidation(t, p, render, kind == "draft", false)
				if kind == "draft" {
					path := filepath.Join(p.directory(), sealBindingFile)
					saved := contents(t, path)
					for _, tc := range []struct{ name, binding string }{
						{"missing", ""},
						{"torn", strings.TrimSuffix(saved, "\n")},
						{"altered", historicalValidationSHA256("other approval") + "\n"},
					} {
						t.Run(tc.name, func(t *testing.T) {
							defer write(t, path, saved, 0600)
							if tc.binding == "" {
								fixtureOK(os.Remove(path))
							} else {
								write(t, path, tc.binding, 0600)
							}
							const diagnostic = "private seal binding does not match the exact sealed approval"
							planFails(t, a.Approval, diagnostic, "seal", p.JobID)
							out, err := executeJobMode(t.Context(), "run", p.JobID, "--implement")
							if err == nil || !strings.Contains(err.Error(), diagnostic) || out.Outcome != "refused" {
								t.Fatalf("expected prelaunch refusal, got %+v, %v", out, err)
							}
							assertAbsent(t, filepath.Join(p.directory(), jobAttemptDir))
						})
					}
					planSuccess(t, a.Approval, nil, "seal", p.JobID)
				}
			})
			t.Run("review-old-preparation", func(t *testing.T) {
				f, b := managedPlanningFixtureWithReviews(t, true, repairCheckNames)
				p, render := stageHistoricalValidation(t, f, b, capture[kind], false)
				fixtureOK(requireAbsent(p.directory(), draftReviewFile))
				// A fresh review of an unreviewed preparation must issue
				// today's eligibility terms. Compare every other field to the
				// capture, including the unchanged scope and round policy.
				want := render("review.json")
				if kind == "draft" {
					var old reviewProposal
					fixtureOK(json.Unmarshal([]byte(want), &old))
					if *old.PreDraft != p.legacyPreDraftPolicy() || old.DraftReviewSHA256 != p.preDraftReviewDigest(old.Binding, *old.PreDraft) {
						t.Fatal("cannot reconstruct captured historical review")
					}
					current := p.roundsDraftReviewDigest(old.Binding)
					want = strings.NewReplacer(old.PreDraft.Eligibility, p.preDraftPolicy().Eligibility, old.DraftReviewSHA256, current).Replace(want)
					pin := strings.Replace(render(draftReviewFile), old.DraftReviewSHA256, current, 1)
					if got := historicalValidationPlan(t, p, "review", nil); got != want ||
						contents(t, filepath.Join(p.directory(), draftReviewFile)) != pin+"\n" {
						t.Fatalf("wrong fresh draft review or pin: %s", got)
					}
				} else if got := historicalValidationPlan(t, p, "review", nil); got != want {
					t.Fatalf("review of historical preparation changed the captured proposal: %s", got)
				}
			})
		})
	}
}

func replayHistoricalValidationApproval(t *testing.T, f fixture, b planningBrief, records historicalValidationRecords, draft bool) approvedPlan {
	t.Helper()
	p, render := stageHistoricalValidation(t, f, b, records, true)
	return sealHistoricalValidation(t, p, render, draft, true)
}

func stageHistoricalValidation(t *testing.T, f fixture, b planningBrief, records historicalValidationRecords, reviewed bool) (preparedPlan, func(string) string) {
	t.Helper()
	// Build the filesystem and Git inputs for the captured preparation.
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

	quoted := func(s string) string { return string(fixtureValue(json.Marshal(s))) }
	slots := []string{
		quoted("@checkout@"), quoted(checkout),
		quoted("@source@"), quoted(b.Source),
		quoted("@job@"), quoted(filepath.Base(dir)),
		quoted("@base@"), quoted(b.BaseID),
		quoted("@config@"), quoted(config),
		quoted("@copy@"), quoted(copyPath),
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
	if _, draft := records[draftPreparationFile]; draft {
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
	if reviewed {
		write(t, copyPath, validationFixtureSpec, 0600)
	}
	// The reviewed draft starts with the pin written by the historical CLI.
	for _, name := range []string{"prepared.json", draftPreparationFile, draftReviewFile} {
		if name == draftReviewFile && !reviewed {
			continue
		}
		if _, ok := records[name]; ok {
			write(t, filepath.Join(dir, name), render(name)+"\n", 0600)
		}
	}
	p := fixtureValue(readJobPreparation(dir))
	if preparedDigest(p) != preparedHash || p.Limits.ValidationRepairs != "" {
		t.Fatal("the candidate changed historical preparation identity or allowance")
	}
	return p, render
}

func historicalValidationPlan(t *testing.T, p preparedPlan, command string, input []byte) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	c := cli{in: bytes.NewReader(input), out: &stdout, err: &stderr}
	if c.run([]string{"plan", command, p.JobID}) != 0 || stderr.Len() != 0 {
		t.Fatalf("historical plan %s failed: %s", command, stderr.String())
	}
	return strings.TrimSpace(stdout.String())
}

func sealHistoricalValidation(t *testing.T, p preparedPlan, render func(string) string, draft, replay bool) approvedPlan {
	t.Helper()
	dir, g := p.directory(), p.git()
	handoffFor := func(commit string) string {
		return strings.ReplaceAll(render(handoffFile), `"@commit@"`, fmt.Sprintf("%q", commit))
	}
	decisionFor := func(handoff string) string {
		return strings.ReplaceAll(render(draftDecisionFile), `"@handoff@"`, fmt.Sprintf("%q", historicalValidationSHA256(handoff)))
	}
	var capturedReview struct {
		Binding     json.RawMessage
		DraftSHA256 string `json:"draft_review_sha256"`
	}
	var capturedSeal struct{ Approval json.RawMessage }
	fixtureOK(json.Unmarshal([]byte(render("review.json")), &capturedReview))
	// Extract the submitted approval even when the handoff itself does not exist.
	fixtureOK(json.Unmarshal([]byte(render(handoffFile)), &capturedSeal))

	var priorCommit string
	if replay {
		fixtureValue(g.output("add", "--", p.SpecPath))
		tree := strings.TrimSpace(fixtureValue(g.output("write-tree")))
		priorCommit = strings.TrimSpace(fixtureValue(g.input("", p.GitIdentity.environment(),
			"commit-tree", tree, "-p", p.BaseID, "--no-gpg-sign", "-m", "Historical validation fixture")))
		fixtureValue(g.output("update-ref", p.branchRef(), priorCommit, p.BaseID))
		handoff := handoffFor(priorCommit)
		write(t, filepath.Join(dir, handoffFile), handoff+"\n", 0600)
		if draft {
			write(t, filepath.Join(dir, draftDecisionFile), decisionFor(handoff)+"\n", 0600)
		}
	} else {
		fixtureOK(requireAbsent(dir, handoffFile))
		fixtureOK(requireAbsent(dir, pendingSeal))
		fixtureOK(requireAbsent(dir, draftDecisionFile))
		if head := fixtureValue(g.output("rev-parse", "HEAD")); head != p.BaseID+"\n" {
			t.Fatalf("historical checkout must start at base %s, got %s", p.BaseID, head)
		}
		if status := fixtureValue(g.output("status", "--porcelain=v1", "-z", "--untracked-files=all")); status != "?? "+p.SpecPath+"\x00" {
			t.Fatalf("historical spec must start untracked, got status %q", status)
		}
	}

	got := historicalValidationPlan(t, p, "seal", capturedSeal.Approval)
	a := fixtureValue(readSealedJob(dir))
	commit := strings.TrimSpace(fixtureValue(g.output("rev-parse", "HEAD")))
	if replay && commit != priorCommit {
		t.Fatal("seal replay changed the historical commit")
	}
	handoff := handoffFor(commit)
	if got != handoff || handoffDigest(a) != historicalValidationSHA256(handoff) ||
		!bytes.Equal(fixtureValue(json.Marshal(a.Approval.Binding)), capturedReview.Binding) ||
		string(a.Approval.DraftReviewSHA256) != capturedReview.DraftSHA256 ||
		a.Limits.ValidationRepairs != "" || a.Approval.Binding.ValidationRepairs != "" {
		t.Fatal("the candidate changed historical approval identity or allowance")
	}
	fixtureOK(requireAbsent(dir, pendingSeal))
	fixtureOK(a.checkSealedCheckout())

	for _, allowance := range []validationAllowance{"0", "1"} {
		changed := a.Approval
		changed.Binding.ValidationRepairs = allowance
		planFails(t, changed, "approval binding", "seal", a.JobID)
	}

	if contents(t, filepath.Join(dir, handoffFile)) != handoff+"\n" {
		t.Fatal("seal did not preserve the expected historical handoff")
	}
	execution := jobExecution{Setup: a.Setup, Limits: a.Limits, Implementation: &implementationExecution{}}
	if execution.canRepairValidation() {
		t.Fatal("historical omission granted a validation repair writer")
	}
	if _, allowed := a.draftAuthority(); allowed != draft || a.hasPreDraftGrant() != draft || a.hasDraftRounds() != draft {
		t.Fatal("historical draft authority changed")
	}
	if draft {
		fixtureOK(a.checkFreshDraftReview(a.Approval, true))
		fixtureOK(modernDraftGrant(dir, a, draftInitialPush, draftCreate, draftFastForward, draftStopSummary))
		if contents(t, filepath.Join(dir, draftDecisionFile)) != decisionFor(handoff)+"\n" {
			t.Fatal("historical draft decision identity changed")
		}
	} else {
		fixtureOK(requireAbsent(dir, draftDecisionFile))
	}
	decision := continuationDecision{ValidationRepairs: "1", AutomaticReviewRepair: draft}
	if draft {
		decision.Rounds = &roundPrepareInput{Ordinal: 1}
	}
	if a.continuationAllowance(decision, !draft) != "0" {
		t.Fatal("historical omission granted continuation validation repair")
	}
	unchanged := []string{"prepared.json"}
	if draft {
		unchanged = append(unchanged, draftReviewFile)
		if replay {
			unchanged = append(unchanged, draftPreparationFile)
			assertAbsent(t, filepath.Join(dir, sealBindingFile))
		} else {
			if !fixtureValue(p.draftPreparationSealed(dir)) || contents(t, filepath.Join(dir, sealBindingFile)) != string(a.sealBinding()) {
				t.Fatal("first seal did not durably bind the original approval")
			}
		}
	}
	for _, name := range unchanged {
		if contents(t, filepath.Join(dir, name)) != render(name)+"\n" {
			t.Fatalf("seal rewrote %s", name)
		}
	}
	return a
}
