package main

import (
	"bytes"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func leadDraftReferences() string {
	if packaged := os.Getenv("WRANGLR_DRAFT_SMOKE_REFERENCES"); packaged != "" {
		return packaged
	}
	return "plugins/wranglr/skills/wranglr-lead/references"
}

func TestLeadApprovalPrompt(t *testing.T) {
	planning := contents(t, filepath.Join(leadDraftReferences(), "planning.md"))
	_, example, opened := strings.Cut(planning, "\n```markdown\n")
	example, _, closed := strings.Cut(example, "\n```\n")
	if !opened || !closed {
		t.Fatal("missing fenced Markdown example for draft approval")
	}
	title, _, _ := strings.Cut(example, "\n")
	if title != "**Keep search filters when reopening results**" {
		t.Fatalf("expected a short change-specific title, got %q", title)
	}
	prompt := strings.Join(strings.Fields(example), " ")
	const destination = "github.example.invalid/team/project"
	for _, phrase := range []string{
		"Reopening results will restore the filters you last used.",
		"The focused check will verify that your filters survive reopening and that clearing them resets the results.",
		"The draft would go to `" + destination + "`, targeting the release branch.",
		"pushing the scoped changes, opening the draft PR and ordinary in-scope updates to its branch and description",
		"up to three total automatic repair attempts",
		"address in-scope review findings privately",
		"one final fast-forward of the same draft",
		"one body-only update on a safe stop",
	} {
		if !strings.Contains(prompt, phrase) {
			t.Errorf("draft example is missing %q", phrase)
		}
	}
	if !strings.Contains(example, "[Read the exact spec under review](/absolute/path/to/returned-review-copy.md)") {
		t.Fatal("draft example is missing the exact-copy placeholder link")
	}
	const actions = "1. Run the job and open a draft PR (in " + destination + ")\n" +
		"2. Run the job locally without pushing\n3. Cancel"
	_, choices, found := strings.Cut(example, "\nWhat would you like to do?\n\n")
	if !found || choices != actions {
		t.Fatalf("unexpected draft choices or order: %q", choices)
	}
	for _, internal := range []string{
		"sha256", "digest", "job id", "job_id", "runner", "compose-v2", "readiness", "settings",
		"argv", "failure_exits", "required_checks", "wranglr ", "git@", ".git",
		"endpoint", "transport", "refs/", "pinned base",
	} {
		if strings.Contains(strings.ToLower(example), internal) {
			t.Errorf("draft example exposes private review detail %q", internal)
		}
	}
	_, localGuidance, found := strings.Cut(planning, "Without reviewed draft intent, offer no draft action.")
	localGuidance, _, ended := strings.Cut(localGuidance, "\nA number or clear plain-language answer")
	if !found || !ended || strings.Contains(strings.ToLower(localGuidance), "draft pr") {
		t.Fatal("expected a local-only approval section with no draft PR choice")
	}
	assertLeadPlanningContract(t, localGuidance, []string{
		"do you approve this exact spec for local implementation?",
		"do you approve sealing this exact spec locally?",
		"finishes at the local seal without running a job",
	})
	assertLeadPlanningContract(t, planning, []string{
		"before requesting owner approval, review the exact tracked copy returned as `copy` for publishability and completeness, even for local work",
		"resolve it through the revision flow below before asking for approval, sealing or committing",
		"bind the publishability decision and supporting evidence to the exact spec sha-256",
		"present the full reviewed contract through the exact-copy link for every approval",
		"commit the exact approved contract before implementation begins",
		"in the owner-facing prompt, render the markdown with a clickable link to the exact returned review copy",
		"use the snapshot itself, never the live draft or a mutable branch",
		"a number or clear plain-language answer that selects one action on the current review is sufficient",
		"do not reconfirm a clear choice",
		"a bare `yes` does not select an action on the three-choice prompt",
		"authorizes no seal, dispatch or publication",
		"a draft choice on a review that omits the destination grants no publication authority",
		"literal argv and `failure_exits`", "identify gaps",
		"an older review, disclose its recorded effects and attempt limit",
	})
}

func TestLeadApprovalClarification(t *testing.T) {
	planning := contents(t, filepath.Join(leadDraftReferences(), "planning.md"))
	assertLeadPlanningContract(t, planning, []string{
		"repeat the publishability review and evidence binding and obtain exact owner authorization for the new bytes before sealing or committing them",
		"before sealing or committing, verify that the tracked bytes still match the reviewed and owner-authorized digest",
		"when local records establish the default base and a supported focused check covers the change, proceed without a preliminary question",
		"ask which repository or base to use if the approved sources conflict",
		"if a required check has no approved execution route, name the gap and ask for the missing decision or authorization",
		"group independent blockers in one targeted message when possible, such as asking which of two destinations to use and how to run the required check",
		"pause affected work until resolved",
		"resolve missing details before asking for or acting on approval",
		"an unresolved blocker prevents sealing, dispatch and publication probes",
		"block when a required route is unavailable",
		"run zero publication-side network, git, github or credential probes through seal",
	})
}

func assertLeadPlanningContract(t *testing.T, planning string, phrases []string) {
	t.Helper()
	normalized := strings.ToLower(strings.Join(strings.Fields(planning), " "))
	for _, phrase := range phrases {
		if !strings.Contains(normalized, phrase) {
			t.Errorf("planning guidance is missing %q", phrase)
		}
	}
}

func TestLeadDoctorDraftRetry(t *testing.T) {
	reference := leadDraftReferences()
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
	for file, checks := range map[string][]string{
		"delivery.md": {"Before any publication-side probe", "`approval.decision`", "`approval.draft_review_sha256`", "transport"},
		"recovery.md": {"sealed handoff digest and `S`", "before any probe"},
	} {
		for _, check := range checks {
			if !strings.Contains(contents(t, filepath.Join(reference, file)), check) {
				t.Fatalf("%s guidance is missing %q", file, check)
			}
		}
	}
	for _, tc := range []struct {
		name, response           string
		drift                    func(*draftIntent, *string)
		omitDestination, unbound bool
		seal, dispatch           bool
		events                   []string
	}{
		{name: "numbered draft choice", response: "1", seal: true, dispatch: true,
			events: []string{"probe", "push", "create draft", "verify draft"}},
		{name: "plain language draft choice", response: "Run it and open the draft", seal: true, dispatch: true,
			events: []string{"probe", "push", "create draft", "verify draft"}},
		{name: "numbered local choice", response: "2", seal: true, dispatch: true},
		{name: "plain language local choice", response: "Keep it local", seal: true, dispatch: true},
		{name: "numbered cancel", response: "3"},
		{name: "plain language decline", response: "No, cancel it"},
		{name: "silence"},
		{name: "ambiguous", response: "maybe"},
		{name: "conflicting", response: "1 and 2"},
		{name: "bare yes", response: "yes"},
		{name: "choice without a named destination", response: "1", omitDestination: true},
		{name: "choice on a different review", response: "1", unbound: true},
		{name: "endpoint drift", response: "1", seal: true, dispatch: true,
			drift: func(d *draftIntent, _ *string) { d.PushEndpoint += "/other" }},
		{name: "transport drift", response: "1", seal: true, dispatch: true,
			drift: func(d *draftIntent, _ *string) { d.Transport = "ssh" }},
		{name: "base ref drift", response: "1", seal: true, dispatch: true,
			drift: func(d *draftIntent, _ *string) { d.BaseRef = "refs/heads/other" }},
		{name: "repository drift", response: "1", seal: true, dispatch: true,
			drift: func(d *draftIntent, _ *string) { d.Repository = "fixture.invalid/owner/other" }},
		{name: "owner decision drift", response: "1", seal: true, dispatch: true,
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

			// Verify the private evidence separately from the owner's link and
			// repository name. No private binding or endpoint is shown.
			if review.Binding.JobID != job.JobID || review.Binding.BaseID != brief.BaseID ||
				review.Binding.SpecPath != job.SpecPath || !proposalDigest.MatchString(review.DraftReviewSHA256) ||
				digestBytes([]byte(contents(t, review.Copy))) != review.Binding.SHA256 ||
				job.DraftIntent == nil || *job.DraftIntent != *brief.DraftIntent ||
				!slices.Equal(job.RequiredChecks, brief.RequiredChecks) {
				t.Fatal("private review record does not match the prepared job and exact copy")
			}

			// Script the sole owner turn. These are fixture responses for the
			// documented contract, with no runtime reply parser.
			prompts, decisions := 0, 0
			repository := brief.DraftIntent.Repository
			if tc.omitDestination {
				repository = ""
			}
			copyLink := url.URL{Scheme: "file", Path: review.Copy}
			ownerReview := func(link url.URL, shownRepository string) string {
				prompts++
				if link.Scheme != "file" || link.Path != review.Copy ||
					(!tc.omitDestination && shownRepository != brief.DraftIntent.Repository) {
					t.Fatal("owner did not receive the exact review copy link and destination name")
				}
				if tc.response != "" {
					decisions++
				}
				return tc.response
			}
			response := ownerReview(copyLink, repository)
			var draftChoice, localChoice bool
			if repository == brief.DraftIntent.Repository && !tc.unbound {
				switch response {
				case "1", "Run it and open the draft":
					draftChoice = true
				case "2", "Keep it local":
					localChoice = true
				}
			}
			var effects []string
			var sealed, dispatched bool
			if draftChoice || localChoice {
				approval := planningApproval{
					Binding: review.Binding, Decision: "simulated owner message 1",
					Consumption: planningConsumption{new(int64(0)), new(int64(17))},
				}
				if draftChoice {
					approval.DraftReviewSHA256 = draftReviewHash(review.DraftReviewSHA256)
				}
				runPlan(t, approval, nil, "seal", job.JobID)
				handoff := fixtureValue(readSealedJob(job.directory()))
				sealed = handoff.JobID == job.JobID && handoff.BaseID == brief.BaseID &&
					handoff.CommitID != brief.BaseID && handoff.Approval.Binding == review.Binding &&
					handoff.Approval.Decision == approval.Decision &&
					handoff.Approval.DraftReviewSHA256 == approval.DraftReviewSHA256
				if !sealed {
					t.Fatal("dispatch did not have the seal on the reviewed job and decision")
				}
				intent, hasDraftAuthority := handoff.draftAuthority()
				if hasDraftAuthority != draftChoice {
					t.Fatal("sealed draft authority does not match the owner choice")
				}
				dispatched = true // qualified implementation dispatch is simulated
				destination, decision := *brief.DraftIntent, approval.Decision
				if tc.drift != nil {
					tc.drift(&destination, &decision)
				}
				if hasDraftAuthority && intent != nil && *intent == destination &&
					handoff.Approval.Decision == decision && string(handoff.Approval.DraftReviewSHA256) == review.DraftReviewSHA256 {
					effects = append(effects, "probe", "push", "create draft", "verify draft")
				}
			} else {
				assertAbsent(t, filepath.Join(job.directory(), handoffFile))
				assertAbsent(t, filepath.Join(job.directory(), pendingSeal))
				if digestBytes([]byte(contents(t, review.Copy))) != review.Binding.SHA256 ||
					digestBytes([]byte(contents(t, filepath.Join(job.Checkout, job.SpecPath)))) != review.Binding.SHA256 {
					t.Fatal("unsealed review did not preserve the draft and exact review copy")
				}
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
