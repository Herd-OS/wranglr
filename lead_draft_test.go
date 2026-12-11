package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLeadDoctorDraftRetry(t *testing.T) {
	reference := "plugins/wranglr/skills/wranglr-lead/references/"
	if packaged := os.Getenv("WRANGLR_DRAFT_SMOKE_REFERENCES"); packaged != "" {
		reference = packaged + string(filepath.Separator)
	}
	runPlan := planSuccess
	if binary := os.Getenv("WRANGLR_DRAFT_SMOKE_BINARY"); binary != "" {
		runPlan = func(t *testing.T, input, result any, args ...string) {
			t.Helper()
			cmd := exec.CommandContext(t.Context(), binary, append([]string{"plan"}, args...)...)
			if input != nil {
				cmd.Stdin = bytes.NewReader(fixtureValue(json.Marshal(input)))
			}
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			stdout, err := cmd.Output()
			if err != nil || stderr.Len() != 0 {
				t.Fatalf("packaged plan %v: %v: %s", args, err, &stderr)
			}
			if result != nil {
				fixtureOK(json.Unmarshal(stdout, result))
			}
		}
	}
	planning := contents(t, reference+"planning.md")
	for _, phrase := range []string{
		"Approve this exact spec and deliver it as a draft PR?",
		"**Approve draft**, **Approve local only**, or **Decline**",
		"direct, unambiguous yes", "silence or ambiguity leaves the job unsealed and undispatched",
		"literal argv and `failure_exits`", "identify gaps", "zero publication-side",
	} {
		if !strings.Contains(planning, phrase) {
			t.Fatalf("planning guidance is missing %q", phrase)
		}
	}
	for file, checks := range map[string][]string{
		"delivery.md": {"Before any publication-side probe", "`approval.decision`", "`approval.draft_review_sha256`", "transport"},
		"recovery.md": {"sealed handoff digest and `S`", "before any probe"},
	} {
		for _, check := range checks {
			if !strings.Contains(contents(t, reference+file), check) {
				t.Fatalf("%s guidance is missing %q", file, check)
			}
		}
	}
	for _, tc := range []struct {
		name, response string
		drift          func(*draftIntent, *string)
		seal, dispatch bool
		events         []string
	}{
		{name: "draft via direct yes", response: "yes", seal: true, dispatch: true,
			events: []string{"probe", "push", "create draft", "verify draft"}},
		{name: "local only", response: "Approve local only", seal: true, dispatch: true},
		{name: "decline", response: "Decline"},
		{name: "silence"},
		{name: "ambiguous", response: "maybe"},
		{name: "endpoint drift", response: "Approve draft", seal: true, dispatch: true,
			drift: func(d *draftIntent, _ *string) { d.PushEndpoint += "/other" }},
		{name: "transport drift", response: "Approve draft", seal: true, dispatch: true,
			drift: func(d *draftIntent, _ *string) { d.Transport = "ssh" }},
		{name: "base ref drift", response: "Approve draft", seal: true, dispatch: true,
			drift: func(d *draftIntent, _ *string) { d.BaseRef = "refs/heads/other" }},
		{name: "repository drift", response: "Approve draft", seal: true, dispatch: true,
			drift: func(d *draftIntent, _ *string) { d.Repository = "fixture.invalid/owner/other" }},
		{name: "owner decision drift", response: "Approve draft", seal: true, dispatch: true,
			drift: func(_ *draftIntent, decision *string) { *decision = "different message" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, brief := planningFixture(t, "")
			brief.PhaseID, brief.SpecFilename = "Doctor retry", "doctor.md"
			brief.RequiredChecks = []string{"Doctor focused fixture"}
			brief.DraftIntent = fixtureDraftIntent(brief)
			probeLog := filepath.Join(f.base, "unexpected-git-transport")
			installPlanGitShim(t, `
for fixture_arg do
  case "$fixture_arg" in
    clone|fetch|fetch-pack|ls-remote|pull|push|send-pack|credential|submodule)
      printf '%s\n' "$fixture_arg" >> `+shellArg(probeLog)+`
      exit 97
      ;;
  esac
done`)

			var job preparedPlan
			runPlan(t, brief, &job, "prepare")
			writeDraft(t, job, "# Doctor retry\nExercise the Doctor check at the exact candidate.\n")
			var review reviewProposal
			runPlan(t, nil, &review, "review", job.JobID)
			assertAbsent(t, filepath.Join(job.directory(), handoffFile))
			assertAbsent(t, probeLog)

			// Script the sole owner review. The simulated Lead invokes the real
			// planning CLI and sends publication events only to an in-memory recorder.
			prompts, decisions := 0, 0
			ownerReview := func(shown reviewProposal, destination draftIntent) string {
				prompts++
				if shown.Binding.JobID != job.JobID || shown.Binding.BaseID != brief.BaseID ||
					shown.Binding.SpecPath != job.SpecPath || !proposalDigest.MatchString(shown.DraftReviewSHA256) ||
					digestBytes([]byte(contents(t, shown.Copy))) != shown.Binding.SHA256 || destination != *brief.DraftIntent {
					t.Fatal("owner did not receive the exact Doctor review and destination")
				}
				if tc.response != "" {
					decisions++
				}
				return tc.response
			}
			response := ownerReview(review, *brief.DraftIntent)
			var effects []string
			var sealed, dispatched bool
			if response == "yes" || response == "Approve draft" || response == "Approve local only" {
				approval := planningApproval{
					Binding: review.Binding, Decision: "simulated owner message 1",
					Consumption: planningConsumption{new(int64(0)), new(int64(17))},
				}
				if response != "Approve local only" {
					approval.DraftReviewSHA256 = draftReviewHash(review.DraftReviewSHA256)
				}
				runPlan(t, approval, nil, "seal", job.JobID)
				handoff := fixtureValue(readSealedJob(job.directory()))
				sealed = handoff.JobID == job.JobID && handoff.CommitID != brief.BaseID && handoff.Approval.Binding == review.Binding
				if !sealed {
					t.Fatal("Doctor dispatch did not have the seal on the reviewed job")
				}
				dispatched = true // qualified implementation dispatch is simulated
				destination, decision := *brief.DraftIntent, approval.Decision
				if tc.drift != nil {
					tc.drift(&destination, &decision)
				}
				if intent, ok := handoff.draftAuthority(); ok && intent != nil && *intent == destination &&
					handoff.Approval.Decision == decision && string(handoff.Approval.DraftReviewSHA256) == review.DraftReviewSHA256 {
					effects = append(effects, "probe", "push", "create draft", "verify draft")
				}
			} else {
				assertAbsent(t, filepath.Join(job.directory(), handoffFile))
				assertAbsent(t, filepath.Join(job.directory(), pendingSeal))
			}
			assertAbsent(t, probeLog)
			wantDecisions := 1
			if tc.response == "" {
				wantDecisions = 0
			}
			if prompts != 1 || decisions != wantDecisions ||
				sealed != tc.seal || dispatched != tc.dispatch || !slices.Equal(effects, tc.events) {
				t.Fatalf("prompts=%d responses=%d seal=%v dispatch=%v publication=%v", prompts, decisions, sealed, dispatched, effects)
			}
			t.Logf("prompts=%d responses=%d seal=%v simulated dispatch=%v simulated publication=%v", prompts, decisions, sealed, dispatched, effects)
		})
	}
}
