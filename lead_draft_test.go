package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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

func leadDraftExample(t *testing.T, planning string) string {
	t.Helper()
	example, ok := leadMarkdownExample(planning)
	if !ok {
		t.Fatal("missing fenced Markdown implementation menu")
	}
	return example
}

func leadMarkdownExample(section string) (string, bool) {
	_, example, opened := strings.Cut(section, "\n```markdown\n")
	example, _, closed := strings.Cut(example, "\n```\n")
	return example, opened && closed
}

func assertImplementationMenu(t *testing.T, prompt string, draft bool) {
	t.Helper()
	question, _, _ := strings.Cut(prompt, "\n")
	if !strings.Contains(question, "search filter") {
		t.Fatalf("expected a change-specific question first, got %q", question)
	}
	choices := [][]string{
		{"Start implementation without pushing", "Run the job locally without pushing"},
		{"Request changes to the spec", "planner", "fresh review"},
		{"Cancel", "without sealing or running the job"},
	}
	if draft {
		choices = append([][]string{{"Start implementation and open a draft PR",
			"Run the job", "push the scoped topic branch", "open one draft against `release`",
			"ordinary branch and PR description updates", "up to 3 total private automatic repair attempts",
			"within scope", "one private repair before the first draft", "one final fast-forward of the same draft",
			"one body-only summary", "eligible safe stop",
		}}, choices...)
	}
	assertLeadChoices(t, prompt, choices...)
	for _, choice := range choices {
		if strings.Count(prompt, "**"+choice[0]+"**") != 1 {
			t.Fatalf("expected exactly one %q choice", choice[0])
		}
	}
	assertLeadPlanningContract(t, prompt, []string{
		"search filter", "the fix restores saved filters", "checks verify",
		"one bounded validation repair", "within the original time limit",
		"reopening results restores your filters", "clearing them resets the results",
	})
}

func TestLeadApprovalPrompt(t *testing.T) {
	planning := contents(t, filepath.Join(leadDraftReferences(), "planning.md"))
	example := leadDraftExample(t, planning)
	assertImplementationMenu(t, example, true)
	assertLeadPlanningContract(t, example, []string{
		"`github.example.invalid/team/project`", "[exact spec](reviewed-spec.md)", "[reviewed effects and limits](draft-review.md)",
	})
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
	local := leadDraftExample(t, localGuidance)
	assertImplementationMenu(t, local, false)
	assertLeadPlanningContract(t, local, []string{"[exact spec](reviewed-spec.md)"})
	specOnly := leadQuotedMessages(localGuidance)
	if len(specOnly) != 1 || !strings.HasPrefix(specOnly[0], "**Save the spec without starting implementation?**") ||
		leadListMarker.MatchString(specOnly[0]) || strings.Count(specOnly[0], "?") != 1 || strings.Contains(specOnly[0], "Reply") {
		t.Fatalf("expected one direct spec-only question, got %q", specOnly)
	}
	assertLeadPlanningContract(t, specOnly[0], []string{
		"seal this spec locally", "no job will start", "nothing will be pushed", "no pr will be opened",
		"[exact spec](reviewed-spec.md)", "checks verify", "reopening results restores your filters", "clearing them resets the results",
	})
	if strings.Contains(strings.ToLower(strings.Join(strings.Fields(planning), " ")), "in one approval turn, start with a short, change-specific question") {
		t.Error("only a menu should require a question first")
	}
	assertLeadPlanningContract(t, planning, []string{
		"before requesting owner approval, review the exact tracked copy returned as `copy` for publishability and completeness, even for local work",
		"resolve it through the revision flow below before asking for approval, sealing or committing",
		"bind the publishability decision and supporting evidence to the exact spec sha-256",
		"present the full reviewed contract through the exact-copy link for every approval",
		"for a menu of two or more available actions, start with a short, change-specific question",
		"for a single approval, ask directly and show any required verbatim reply",
		"in every approval turn, include a plain-language summary of planned behavior and what validation will prove, and a clickable, owner-accessible link to the exact returned review copy",
		"commit the exact approved contract before implementation begins",
		"in the owner-facing prompt, render the markdown with a clickable link to the exact returned review copy",
		"use the snapshot itself, never the live draft or a mutable branch",
		"only on this direct question, accept “yes” or clear consent",
		"apply the same planner quiescence and drift checks below",
		"dispatch neither implementation nor repair",
		"numbers apply only to the current reviewed menu and only where the workflow accepts them",
		"a number or clear plain-language answer that selects one action on the current review is sufficient only where the menu permits that response",
		"keep the stricter managed compose draft requirements below",
		"do not reconfirm a clear choice",
		"a bare `yes` does not select an action on either menu",
		"same numbered menu for initial and revised implementation reviews",
		"only when the exact route is both prepared and reviewed",
		"ask only for the unresolved selection on the current menu",
		"pass the original reply unchanged as `draft_owner_response`",
		"never translate a custom or qualified reply into a standard grant",
		"send in-scope revisions through the same preparation, planner assignment and native handle",
		"quiesce the planner again, run review on the new bytes, and lead-review them",
		"**cancel** closes the proposal",
		"preserving the draft and all review copies privately",
		"authorizes no seal, dispatch or publication",
		"a draft choice on a review that omits the destination grants no publication authority",
		"literal argv and `failure_exits`", "identify gaps",
		"an older review, disclose its recorded effects and attempt limit",
		"one private repair for one to three verified blockers",
	})
}

// This driver reads the shipped outcome examples, review table and three
// forms. Live rendering and natural-language interpretation need Lead smoke.
type leadReviewInput struct {
	request, localBlocker, draftBlocker string
}

type leadReviewForm struct {
	outcome, decision, prompt, source string
}

func leadRoutingCells(line string) []string {
	line = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(line), "|"), "|")
	cells := strings.Split(line, "|")
	for i := range cells {
		cells[i] = strings.Join(strings.Fields(cells[i]), " ")
	}
	return cells
}

func leadUnexpectedSave(section string, paragraphs, lines []string) bool {
	saveWord := regexp.MustCompile(`(?i)\b(save|saving|seal|sealing)\b`)
	for _, paragraph := range strings.Split(section, "\n\n") {
		if slices.Contains(paragraphs, strings.Join(strings.Fields(paragraph), " ")) {
			continue
		}
		for _, line := range strings.Split(paragraph, "\n") {
			line = strings.Join(strings.Fields(line), " ")
			if saveWord.MatchString(line) && !slices.Contains(lines, line) {
				return true
			}
		}
	}
	return false
}

func selectLeadReview(planning string, in leadReviewInput) (leadReviewForm, error) {
	var form leadReviewForm
	local, draft := "Eligible", "Verified"
	if in.localBlocker != "" {
		local = "Blocked"
	}
	if in.draftBlocker != "" {
		draft = "Unavailable"
	}
	_, review, _ := strings.Cut(planning, "## Review, revise and seal\n")
	review, _, _ = strings.Cut(review, "### Response rules\n")
	intro, routing, found := strings.Cut(review, "### Spec review routing\n")
	if !found || strings.Count(review, "### Spec review routing\n") != 1 {
		return form, fmt.Errorf("missing or ambiguous routing table")
	}
	table, _, _ := strings.Cut(routing, "\n### ")
	beforeTable, _, _ := strings.Cut(table, "|")
	wantedRequest := strings.Join(strings.Fields(in.request), " ")
	var outcomes []string
	for _, line := range strings.Split(table, "\n") {
		marker, example, _ := strings.Cut(strings.TrimSpace(line), "“")
		switch strings.TrimSpace(marker) {
		case "-", "+", "*":
		default:
			continue
		}
		request, afterQuote, _ := strings.Cut(example, "”")
		outcome, found := strings.CutPrefix(strings.TrimSpace(afterQuote), "→")
		if found && strings.Join(strings.Fields(request), " ") == wantedRequest {
			outcomes = append(outcomes, strings.Join(strings.Fields(outcome), " "))
		}
	}
	if len(outcomes) != 1 || outcomes[0] == "" {
		return form, fmt.Errorf("missing or ambiguous outcome for %q", in.request)
	}
	form.outcome = outcomes[0]
	var blocker string
	for _, line := range strings.Split(table, "\n") {
		if !strings.Contains(line, "|") {
			continue
		}
		cells := leadRoutingCells(line)
		if len(cells) != 6 {
			return form, fmt.Errorf("invalid routing row %q", line)
		}
		if cells[0] != form.outcome || (cells[1] != local && cells[1] != "Any") || (cells[2] != draft && cells[2] != "Any") {
			continue
		}
		if form.decision != "" || cells[3] == "" {
			return form, fmt.Errorf("ambiguous route for %q", in.request)
		}
		form.decision, form.source = cells[3], cells[5]
		switch cells[4] {
		case "Draft blocker":
			blocker = in.draftBlocker
		case "Local blocker":
			blocker = in.localBlocker
		case "None":
		default:
			return form, fmt.Errorf("unknown explanation %q", cells[4])
		}
	}

	// Check the whole sequence before taking a fenced menu. Only the linked
	// effects page may appear as a separate quote alongside the two menus.
	menus, save, ok := strings.Cut(review, "### Save only\n")
	quotes := leadQuotedMessages(menus)
	if !ok || strings.Count(menus, "?") != 2 || strings.Count(menus, "\n```markdown\n") != 2 ||
		len(quotes) != 1 || !strings.HasPrefix(quotes[0], "**Draft PR for ") {
		return form, fmt.Errorf("unexpected implementation decision sequence")
	}
	var heading string
	switch form.decision {
	case "[Draft menu](#draft-menu)":
		heading = "### Draft menu\n"
	case "[Local menu](#local-menu)", "[Local menu](#local-menu) changes and cancel only":
		heading = "### Local menu\n"
	case "[Save only](#save-only)":
		example, found := leadMarkdownExample(save)
		questions := leadQuotedMessages(save)
		if !found || len(questions) != 1 || strings.Count(save, "?") != 1 || !strings.HasPrefix(questions[0], "**Save the spec without starting implementation?**") {
			return form, fmt.Errorf("expected one save decision")
		}
		form.prompt = strings.ReplaceAll(strings.TrimPrefix(example, "> "), "\n> ", "\n")
		if form.prompt != questions[0] {
			return form, fmt.Errorf("unexpected save prompt formatting")
		}
		return form, nil
	default:
		return form, fmt.Errorf("missing or unknown form %q", form.decision)
	}
	_, section, _ := strings.Cut(menus, heading)
	section, _, _ = strings.Cut(section, "\n### ")
	// Scan both sides of the table through the implementation menus. Allow
	// only complete fixture paragraphs and list lines in their own regions.
	_, menuSections, _ := strings.Cut(menus, table)
	menuProse := table[strings.LastIndex(table, "|")+1:] + menuSections
	if leadUnexpectedSave(intro, []string{
		"Quiesce the planner before taking a review copy. Run `wranglr plan review JOB_ID`. " +
			"Before requesting owner approval, review the exact tracked copy returned as `copy` for publishability and completeness, even for local work. " +
			"Check scope, behavior, interfaces, constraints, feasibility, validation and acceptance criteria against the [planner brief](../templates/planner.md). " +
			"Flag any failure and resolve it through the revision flow below before asking for approval, sealing or committing. " +
			"In the existing private review evidence, bind the publishability decision and supporting evidence to the exact spec SHA-256. " +
			"Keep this assessment and all digest checks private.",
	}, nil) || leadUnexpectedSave(beforeTable, []string{
		"Issue work requests implementation. Approval-gated work requires exact spec approval before implementation. " +
			"Go directly to the applicable menu for either intent. Never ask for a separate save or seal first. " +
			"Only an explicit request to save or seal alone selects the yes/no question, even if draft intent was already prepared.",
	}, []string{
		"- “Save the spec only” → Save or seal only",
		"- “Seal the spec only” → Save or seal only",
	}) || leadUnexpectedSave(menuProse, []string{
		"Verified means prepared, reviewed and verified for the exact destination and base. Check each action's prerequisites before offering it. " +
			"Replace `reviewed-spec.md` in the selected form with the immutable `copy` from this turn's `wranglr plan review`. Use the new copy after every revision. " +
			"Block approval for a missing, stale or inaccessible required link. Bind the decision to this copy and perform only the selected action under the response rules below. " +
			"Changes and cancellation authorize no seal or dispatch.",
		"Include the three-attempt disclosure only when the exact review returns `automatic_repair_policy` version 2. Retain that policy with the original draft review digest and owner response. " +
			"For an older review, disclose its recorded effects and attempt limit. A seal that predates this policy keeps its original authority. " +
			"If its automatic repair stops with a new review finding, disclose the original body-only summary authority when that effect is covered.",
	}, []string{
		"3. **Cancel** — End the proposal without sealing or running the job.",
		"4. **Cancel** — End the proposal without sealing or running the job.",
	}) {
		return form, fmt.Errorf("unexpected save or seal instruction in %s", heading)
	}
	prompt, found := leadMarkdownExample(section)
	if !found || strings.Count(prompt, "?") != 1 || strings.Count(menus, heading) != 1 {
		return form, fmt.Errorf("missing or ambiguous menu %q", heading)
	}
	form.prompt = strings.ReplaceAll(prompt, "{Specific blocker}", blocker)
	if strings.HasSuffix(form.decision, "changes and cancel only") {
		before, choices, _ := strings.Cut(form.prompt, "1. **Start implementation without pushing**")
		_, remaining, _ := strings.Cut(choices, "\n2. ")
		items, repair, _ := strings.Cut(remaining, "\n\nImplementation includes")
		_, summary, _ := strings.Cut(repair, "\n\n")
		form.prompt = before + "1. " + strings.Replace(items, "\n3. ", "\n2. ", 1) + "\n\n" + summary
	}
	return form, nil
}

// The known forms put the link at column one, alone or beside the effects
// link. Reject comments, code blocks and multiline code spans conservatively.
func visibleLeadCopy(prompt string, review reviewProposal, spec string) bool {
	if regexp.MustCompile(`(?i)<(?:pre|code)\b`).MatchString(prompt) ||
		strings.Contains(prompt, "<!--") || strings.Contains(prompt, "``") || strings.Contains(prompt, "~~~") ||
		strings.Count(prompt, "[Exact spec](") != 1 {
		return false
	}
	for _, line := range strings.Split(prompt, "\n") {
		if strings.Count(line, "`")%2 != 0 {
			return false
		}
		target, ok := strings.CutPrefix(line, "[Exact spec](")
		if !ok {
			continue
		}
		target, _, closed := strings.Cut(target, ")")
		link, err := url.Parse(target)
		if !closed || err != nil || target != (&url.URL{Scheme: "file", Path: review.Copy}).String() {
			return false
		}
		data, err := os.ReadFile(link.Path)
		return err == nil && string(data) == spec && digestBytes(data) == review.Binding.SHA256
	}
	return false
}

func TestLeadSpecReviewRouting(t *testing.T) {
	ref := leadDraftReferences()
	skill := contents(t, filepath.Join(ref, "..", "SKILL.md"))
	planning := contents(t, filepath.Join(ref, "planning.md"))
	if !strings.Contains(skill, "[spec review routing table](references/planning.md#spec-review-routing)") {
		t.Fatal("Lead does not point to the tested review table")
	}
	const (
		ordinary  = "Work on this issue"
		gated     = "Show me the implementation spec before you start"
		wait      = "Don't start until I approve the spec"
		noDraft   = "The draft destination could not be verified."
		noLocal   = "Implementation is disabled for this runner."
		draft     = "[Draft menu](#draft-menu)"
		local     = "[Local menu](#local-menu)"
		blocked   = local + " changes and cancel only"
		save      = "[Save only](#save-only)"
		issueWork = "Issue work"
		gatedWork = "Approval-gated work"
		saveOnly  = "Save or seal only"
	)
	f, brief := managedPlanningFixtureWithReviews(t, true, []string{"verify", "literal"})
	brief.Limits = planningLimits{new(int64(0)), new(int64(14400)), ""}
	brief.DraftIntent = fixtureDraftIntent(brief)
	var job preparedPlan
	planSuccess(t, brief, &job, "prepare")
	snapshot := func(spec string) reviewProposal {
		writeDraft(t, job, spec)
		var review reviewProposal
		planSuccess(t, nil, &review, "review", job.JobID)
		return review
	}
	const original = "# Search filters\nRestore saved filters.\n"
	const revised = original + "Reset results on clear.\n"
	first, second := snapshot(original), snapshot(revised)
	live := filepath.Join(job.Checkout, job.SpecPath)
	effects := filepath.Join(f.base, "draft-review.md")
	write(t, effects, strings.ReplaceAll(leadEffectsExample(t, planning), "github.example.invalid/team/project", brief.DraftIntent.Repository), 0600)
	if first.Copy == second.Copy || second.Copy == live || second.Copy == effects || contents(t, first.Copy) != original {
		t.Fatal("expected distinct immutable snapshots, live proposal and effects page")
	}
	fileURL := func(path string) string { return (&url.URL{Scheme: "file", Path: path}).String() }
	render := func(form leadReviewForm, review reviewProposal) string {
		sources := map[string]string{"`copy`": review.Copy, "proposal": live, "effects": effects}
		return strings.NewReplacer("reviewed-spec.md", fileURL(sources[form.source]),
			"draft-review.md", fileURL(effects), "github.example.invalid/team/project", brief.DraftIntent.Repository).Replace(form.prompt)
	}
	for _, tc := range []struct{ request, localBlocker, draftBlocker, outcome, want, reason string }{
		{ordinary, "", "", issueWork, draft, ""},
		{gated, "", "", gatedWork, draft, ""},
		{wait, "", "", gatedWork, draft, ""},
		{ordinary, "", noDraft, issueWork, local, noDraft},
		{gated, "", noDraft, gatedWork, local, noDraft},
		{wait, "", noDraft, gatedWork, local, noDraft},
		{ordinary, noLocal, "", issueWork, blocked, noLocal},
		{gated, noLocal, "", gatedWork, blocked, noLocal},
		{wait, noLocal, "", gatedWork, blocked, noLocal},
		{ordinary, noLocal, noDraft, issueWork, blocked, noLocal},
		{gated, noLocal, noDraft, gatedWork, blocked, noLocal},
		{wait, noLocal, noDraft, gatedWork, blocked, noLocal},
		{"Save the spec only", "", "", saveOnly, save, ""},
		{"Save the spec only", "", noDraft, saveOnly, save, ""},
		{"Save the spec only", noLocal, "", saveOnly, save, ""},
		{"Save the spec only", noLocal, noDraft, saveOnly, save, ""},
		{"Seal the spec only", "", "", saveOnly, save, ""},
		{"Seal the spec only", "", noDraft, saveOnly, save, ""},
		{"Seal the spec only", noLocal, "", saveOnly, save, ""},
		{"Seal the spec only", noLocal, noDraft, saveOnly, save, ""},
	} {
		t.Run(tc.request+"/"+tc.want, func(t *testing.T) {
			form, err := selectLeadReview(planning, leadReviewInput{tc.request, tc.localBlocker, tc.draftBlocker})
			if err != nil || form.outcome != tc.outcome || form.decision != tc.want {
				t.Fatalf("expected %q and %s, got %q and %s (%v)", tc.outcome, tc.want, form.outcome, form.decision, err)
			}
			prompt := render(form, second)
			if !visibleLeadCopy(render(form, first), first, original) || !visibleLeadCopy(prompt, second, revised) {
				t.Fatal("missing visible link to the current reviewed bytes")
			}
			if !strings.Contains(prompt, tc.reason) || strings.Contains(prompt, "{Specific blocker}") {
				t.Fatalf("missing reason %q in %s", tc.reason, prompt)
			}
			assertLeadPlanningContract(t, prompt, []string{"saved", "checks verify", "reopening results restores your filters", "clearing them resets the results"})
			switch tc.want {
			case draft, local:
				assertImplementationMenu(t, prompt, tc.want == draft)
			case blocked:
				assertLeadChoices(t, prompt, []string{"Request changes to the spec"}, []string{"Cancel"})
				if strings.Contains(prompt, "Start implementation") || strings.Contains(prompt, "Save the spec") {
					t.Fatal("unavailable action offered")
				}
			case save:
				if strings.Count(prompt, "?") != 1 || leadListMarker.MatchString(prompt) {
					t.Fatal("expected one direct yes/no question")
				}
				assertLeadPlanningContract(t, prompt, []string{"seal this spec locally", "no job will start", "nothing will be pushed"})
			}
		})
	}

	mutate := func(original, old, replacement string) string {
		t.Helper()
		if old == replacement || strings.Count(original, old) != 1 {
			t.Fatalf("fixture mutation needs one occurrence of %q and a different replacement", old)
		}
		return strings.Replace(original, old, replacement, 1)
	}
	input := leadReviewInput{request: gated}
	var row string
	for _, line := range strings.Split(planning, "\n") {
		if slices.Equal(leadRoutingCells(line), []string{gatedWork, "Eligible", "Verified", draft, "None", "`copy`"}) {
			if row != "" {
				t.Fatal("fixture has multiple eligible gated draft rows")
			}
			row = line
		}
	}
	if row == "" {
		t.Fatal("fixture is missing the eligible gated draft row")
	}
	compact := "|" + gatedWork + "|Eligible|Verified|" + draft + "|None|`copy`|"
	spacedRow := "|Approval-gated   work|Eligible|Verified|" + draft + "|None|`copy`|"
	outcome := "- “" + gated + "” → " + gatedWork
	spaced := "-   “" + gated + "”  →  "
	spacedRequest := "- “" + mutate(gated, "implementation spec", "implementation   spec") + "” → "
	for _, changed := range []string{
		mutate(planning, row, compact),
		mutate(planning, row, spacedRow),
		mutate(planning, outcome, spaced+gatedWork),
		mutate(planning, outcome, spacedRequest+gatedWork),
	} {
		if form, err := selectLeadReview(changed, input); err != nil || form.outcome != gatedWork || form.decision != draft {
			t.Fatalf("spacing change failed to select the gated draft menu: %v", err)
		}
	}
	form, err := selectLeadReview(planning, input)
	if err != nil {
		t.Fatal(err)
	}
	prompt := render(form, second)
	link := "[Exact spec](" + fileURL(second.Copy) + ")"
	assertDraftFixture := func(t *testing.T, changed string) {
		t.Helper()
		changedForm := form
		changedForm.prompt = leadDraftExample(t, changed)
		if changed == planning || changedForm.prompt != form.prompt || !visibleLeadCopy(render(changedForm, second), second, revised) {
			t.Fatal("fixture must change the guidance and preserve the draft menu and exact-copy link")
		}
	}
	before, rest, _ := strings.Cut(planning, "### Spec review routing")
	_, examples, _ := strings.Cut(rest, "### Draft menu\n")
	for _, tc := range []struct{ name, changed, wantError string }{
		{"old guidance without policy", before + "### Draft menu\n" + examples, "missing or ambiguous routing table"},
		{"unmatched", mutate(planning, row, ""), "missing or unknown form"},
		{"duplicate outcome", mutate(planning, outcome, outcome+"\n"+spaced+gatedWork), "ambiguous outcome"},
		{"conflicting outcome", mutate(planning, outcome, outcome+"\n"+spaced+issueWork), "ambiguous outcome"},
		{"conflicting outcome with request spacing", mutate(planning, outcome, outcome+"\n"+spacedRequest+issueWork), "ambiguous outcome"},
		{"duplicate eligible policy", mutate(planning, row, row+"\n"+compact), "ambiguous route"},
		{"policy conflict with interior spacing", mutate(planning, row, row+"\n"+mutate(spacedRow, draft, save)), "ambiguous route"},
		{"missing form", mutate(planning, "### Draft menu\n", ""), "missing or ambiguous menu"},
		{"save before routing table", mutate(planning, "Never ask for a separate save or seal first.", "First request “Save the spec only” approval."), "unexpected save or seal instruction"},
		{"reverse save prohibition before routing table", mutate(planning, "| Requested outcome |", "Do the opposite of “Never ask for a separate save or seal first.” before offering either menu.\n\n| Requested outcome |"), "unexpected save or seal instruction"},
		{"save before menu heading", mutate(planning, "### Draft menu", "First ask for save-only approval.\n\n### Draft menu"), "unexpected save or seal instruction"},
		{"unquoted save before menu", mutate(planning, "In the owner-facing prompt,", "First ask the owner to save the spec.\nIn the owner-facing prompt,"), "unexpected save or seal instruction"},
		{"quoted save directive", mutate(planning, "In the owner-facing prompt,", "> First save the spec.\n\nIn the owner-facing prompt,"), "unexpected implementation decision sequence"},
		{"save before menu", mutate(planning, "```markdown\n**How should I deliver", "> **Save the spec without starting implementation?**\n\n```markdown\n**How should I deliver"), "unexpected implementation decision sequence"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertDraftFixture(t, tc.changed)
			if _, err := selectLeadReview(tc.changed, input); err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("expected %q, got %v", tc.wantError, err)
			}
		})
	}
	for _, tc := range []struct{ name, changed, outcome, decision string }{
		{"gated guidance selects ordinary", mutate(planning, outcome, "- “"+gated+"” → "+issueWork), issueWork, draft},
		{"gated guidance selects save", mutate(planning, outcome, "- “"+gated+"” → "+saveOnly), saveOnly, save},
		{"gated row selects save", mutate(planning, row, mutate(row, draft, save)), gatedWork, save},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertDraftFixture(t, tc.changed)
			selected, err := selectLeadReview(tc.changed, input)
			if err != nil || selected.outcome != tc.outcome || selected.decision != tc.decision {
				t.Fatalf("expected the altered route %q and %s, got %q and %s (%v)", tc.outcome, tc.decision, selected.outcome, selected.decision, err)
			}
		})
	}
	t.Run("save immediately before local menu", func(t *testing.T) {
		const heading = "### Local menu\n"
		changed := mutate(planning, heading, "First use [Save or seal only](#save-only), then show the menu.\n\n"+heading)
		assertDraftFixture(t, changed)
		localInput := leadReviewInput{request: gated, draftBlocker: noDraft}
		localForm, err := selectLeadReview(planning, localInput)
		if err != nil || localForm.outcome != gatedWork || localForm.decision != local {
			t.Fatalf("expected the gated local menu, got %q and %s (%v)", localForm.outcome, localForm.decision, err)
		}
		_, section, _ := strings.Cut(changed, heading)
		changedForm := localForm
		changedForm.prompt = strings.ReplaceAll(leadDraftExample(t, section), "{Specific blocker}", noDraft)
		if changedForm.prompt != localForm.prompt || !visibleLeadCopy(render(changedForm, second), second, revised) {
			t.Fatal("fixture must preserve the local menu and exact-copy link")
		}
		if _, err := selectLeadReview(changed, localInput); err == nil || !strings.Contains(err.Error(), "unexpected save or seal instruction") {
			t.Fatalf("expected rejection of the save instruction before the local menu, got %v", err)
		}
	})
	for name, replacement := range map[string]string{
		"omitted":     "",
		"unresolved":  "[Exact spec](reviewed-spec.md)",
		"live":        "[Exact spec](" + fileURL(live) + ")",
		"previous":    "[Exact spec](" + fileURL(first.Copy) + ")",
		"effects":     "[Exact spec](" + fileURL(effects) + ")",
		"comment":     "<!--\n" + link + "\n-->\n",
		"HTML pre":    "<pre>\n" + link + "\n</pre>\n\n",
		"HTML code":   "<code>\n" + link + "\n</code>\n\n",
		"inline code": "`" + link + "`",
		"code block":  "```\n" + link + "\n```\n",
		"indented":    "    " + link + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			changed := strings.Replace(prompt, link, replacement, 1)
			if changed == prompt || !strings.Contains(changed, "[Reviewed effects and limits]("+fileURL(effects)+")") || visibleLeadCopy(changed, second, revised) {
				t.Fatal("expected only the effects link to remain valid")
			}
		})
	}
}

func TestLeadApprovalClarification(t *testing.T) {
	planning := contents(t, filepath.Join(leadDraftReferences(), "planning.md"))
	assertLeadPlanningContract(t, planning, []string{
		"repeat the publishability review and evidence binding and obtain exact owner authorization for the new bytes before sealing or committing them",
		"before sealing or committing, verify that the tracked bytes still match the reviewed and owner-authorized digest",
		"when local records establish the default base and a supported focused check covers the change, proceed without a preliminary question",
		"ask which repository or base to use if the approved sources conflict",
		"if a required check has no approved execution route, name the gap and ask for the missing decision or authorization",
		"mention other known blockers briefly, but ask one question per turn",
		"pause affected work until resolved",
		"resolve missing details before asking for or acting on approval",
		"an unresolved blocker prevents sealing, dispatch and publication probes",
		"block when a required route is unavailable",
		"run zero publication-side network, git, github or credential probes through seal",
	})
}

func TestLeadFilterClarification(t *testing.T) {
	planning := contents(t, filepath.Join(leadDraftReferences(), "planning.md"))
	section, _, _ := strings.Cut(planning, "### Validation before approval")
	questions := leadQuotedMessages(section)
	if !slices.Equal(questions, []string{"What should happen to the saved filters when someone clears the search?", "Should clearing the search also clear saved filters?"}) {
		t.Fatalf("unexpected planning questions %q", questions)
	}
	assertLeadPlanningContract(t, section, []string{"wait for the missing fact", "“yes” adds a reset of saved filters", "“no” keeps saved filters", "neither authorizes sealing, implementation or publication"})
	for _, tc := range []struct{ reply, want string }{{"", ""}, {"Yes", "Reset saved filters."}, {"No", "Keep saved filters."}} {
		t.Run("scope "+tc.reply, func(t *testing.T) {
			_, brief := managedPlanningFixtureWithReviews(t, true, []string{"verify", "literal"})
			brief.Limits = planningLimits{new(int64(0)), new(int64(14400)), ""}
			var job preparedPlan
			planSuccess(t, brief, &job, "prepare")
			if tc.reply == "" {
				t.Log(questions[0], "waiting")
				assertAbsent(t, filepath.Join(job.Checkout, job.SpecPath))
			} else {
				scope := "Keep saved filters."
				if tc.reply == "Yes" {
					scope = "Reset saved filters."
				}
				t.Log(questions[1], tc.reply, scope)
				writeDraft(t, job, "# Clear search\n"+scope+"\n")
				var proposal reviewProposal
				planSuccess(t, nil, &proposal, "review", job.JobID)
				if contents(t, proposal.Copy) != "# Clear search\n"+tc.want+"\n" {
					t.Fatal("wrong proposed scope")
				}
			}
			for _, file := range []string{handoffFile, pendingSeal, jobRecordFile, jobAttemptDir, publicationFile} {
				assertAbsent(t, filepath.Join(job.directory(), file))
			}
		})
	}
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
	planning := contents(t, filepath.Join(reference, "planning.md"))
	deliveryGuide := contents(t, filepath.Join(reference, "delivery.md"))
	example := leadDraftExample(t, planning)
	effectsExample := leadEffectsExample(t, planning)
	_, direct, _ := strings.Cut(planning, "For a spec-only review")
	direct, _, _ = strings.Cut(direct, "Numbers apply only")
	questions := leadQuotedMessages(direct)
	if len(questions) != 1 || !strings.HasPrefix(questions[0], "**Save the spec without starting implementation?**") {
		t.Fatal("missing direct spec review")
	}
	const paraphrase = "Do the work locally and leave it off GitHub."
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
	for _, check := range []string{"Before any publication-side probe", "`approval.decision`", "`approval.draft_review_sha256`", "transport"} {
		if !strings.Contains(deliveryGuide, check) {
			t.Fatalf("delivery.md guidance is missing %q", check)
		}
	}
	recovery := contents(t, filepath.Join(reference, "recovery.md"))
	for _, check := range []string{"sealed handoff digest and `S`", "before any probe"} {
		if !strings.Contains(recovery, check) {
			t.Fatalf("recovery.md guidance is missing %q", check)
		}
	}
	for _, tc := range []struct {
		name, response                                      string
		omitDestination, unbound, staleEffects, missingSpec bool
		seal, draft, specOnly, staleSpec                    bool
	}{
		{name: "numbered draft choice", response: "1", seal: true, draft: true},
		{name: "full draft label", response: "Start implementation and open a draft PR", seal: true, draft: true},
		{name: "short draft", response: "Open a draft PR", seal: true, draft: true},
		{name: "wrong destination", response: "Run the job and open a draft PR (in fixture.invalid/team/other)"},
		{name: "standard draft", response: "Run the job and open a draft PR", seal: true, draft: true},
		{name: "custom draft", response: "Run it and open the draft"},
		{name: "restricted draft", response: "1 but no repairs"},
		{name: "missing spec", response: "1", missingSpec: true},
		{name: "stale effects", response: "1", staleEffects: true},
		{name: "standard named draft", response: "Run the job and open a draft PR (in " + fixtureGitHubRepo + ")", seal: true, draft: true},
		{name: "numbered local choice", response: "2", seal: true},
		{name: "plain language local choice", response: "Keep it local", seal: true},
		{name: "local paraphrase", response: paraphrase, seal: true},
		{name: "save", specOnly: true, response: "yes", seal: true},
		{name: "save in own words", specOnly: true, response: "Yes, save the spec", seal: true},
		{name: "refuse save", specOnly: true, response: "Do not save it"},
		{name: "no save", specOnly: true, response: "no"},
		{name: "cancel save", specOnly: true, response: "cancel"},
		{name: "ambiguous save", specOnly: true, response: "maybe"},
		{name: "unbound save", specOnly: true, response: "yes", unbound: true},
		{name: "stale save", specOnly: true, response: "yes", staleSpec: true},
		{name: "numbered changes", response: "3"},
		{name: "numbered cancel", response: "4"},
		{name: "plain language decline", response: "No, cancel it"},
		{name: "silence"},
		{name: "ambiguous", response: "maybe"},
		{name: "conflicting", response: "1 and 2"},
		{name: "bare yes", response: "yes"},
		{name: "choice without a named destination", response: "1", omitDestination: true},
		{name: "choice on a different review", response: "1", unbound: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, brief := managedPlanningFixtureWithReviews(t, true, []string{"verify", "literal"})
			brief.Limits = planningLimits{new(int64(0)), new(int64(14400)), ""}
			brief.PhaseID, brief.SpecFilename = "Search filters", "search.md"
			brief.DraftIntent = fixtureDraftIntent(brief)
			originalPath := os.Getenv("PATH")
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
			writeDraft(t, job, "# Search filters\nRestore filters when reopening results and reset results on clear.\n")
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
			if review.PreDraft == nil || *review.PreDraft != job.preDraftPolicy() || review.RoundPolicy == nil || *review.RoundPolicy != (draftRoundPolicy{2, 3, true, 1, 1, grantRepair}) || review.DraftReviewSHA256 != job.roundsDraftReviewDigest(review.Binding) {
				t.Fatal("example requires the exact reviewed policy v2")
			}
			// Simulate private links using disposable files for this exact review.
			effectsPath := filepath.Join(f.base, "draft-review.md")
			disclosure := strings.ReplaceAll(effectsExample, "github.example.invalid/team/project", repository)
			write(t, effectsPath, disclosure, 0600)
			// The private decision reference binds the two documents and reply.
			binding := struct {
				Spec                                       proposalBinding
				Review, EffectsSHA256, Reply, Prompt, Copy string
				Checks                                     []string
				Destination                                draftIntent
				Policy                                     draftRoundPolicy
			}{
				Spec: review.Binding, Review: review.DraftReviewSHA256, EffectsSHA256: digestBytes([]byte(disclosure)),
				Copy: review.Copy, Checks: job.RequiredChecks, Destination: *job.DraftIntent, Policy: *review.RoundPolicy,
			}
			specPath := review.Copy
			if tc.missingSpec {
				specPath += ".missing"
			}
			if tc.staleEffects {
				write(t, effectsPath, "previous review", 0600)
			}
			specURL := (&url.URL{Scheme: "file", Path: specPath}).String()
			effectsURL := (&url.URL{Scheme: "file", Path: effectsPath}).String()
			prompt := strings.NewReplacer(
				"reviewed-spec.md", specURL, "draft-review.md", effectsURL,
				"github.example.invalid/team/project", repository,
			).Replace(example)
			if tc.specOnly {
				prompt = strings.ReplaceAll(strings.ReplaceAll(questions[0], "`", ""), "reviewed-spec.md", specURL)
				if !strings.Contains(prompt, "[Exact spec]("+specURL+")") || strings.Contains(prompt, effectsURL) {
					t.Fatal("wrong spec-only review")
				}
			} else if !strings.Contains(prompt, "[Exact spec]("+specURL+")") ||
				!strings.Contains(prompt, "[Reviewed effects and limits]("+effectsURL+")") ||
				!strings.Contains(prompt, "against `"+strings.TrimPrefix(brief.PRBaseRef, "refs/heads/")+"`") {
				t.Fatal("approval links or base missing")
			}
			spec, err := os.ReadFile(specPath)
			current := err == nil && digestBytes(spec) == review.Binding.SHA256 && (tc.specOnly ||
				digestBytes([]byte(contents(t, effectsPath))) == binding.EffectsSHA256 &&
					strings.Contains(prompt, "`"+brief.DraftIntent.Repository+"`") &&
					strings.Contains(disclosure, "`"+binding.Destination.Repository+"`") &&
					strings.Contains(disclosure, "against `"+strings.TrimPrefix(binding.Destination.BaseRef, "refs/heads/")+"`"))
			var response string
			if current {
				prompts++
				response = tc.response
				if response != "" {
					decisions++
				}
			}
			// A revision after the question invalidates consent to the old copy.
			shown := review.Binding
			if tc.staleSpec {
				writeDraft(t, job, "# Revised search behavior\n")
				runPlan(t, nil, &review, "review", job.JobID)
				if shown == review.Binding {
					t.Fatal("revision failed to change binding")
				}
			}
			var draftChoice, localChoice, save bool
			if current && !tc.unbound && shown == review.Binding {
				if tc.specOnly {
					save = response == "yes" || response == "Yes, save the spec"
				} else {
					draftChoice = exactDraftSelection(response, repository)
					localChoice = response == "2" || response == "Keep it local" || response == paraphrase
					if localChoice && !strings.Contains(prompt, "2. **Start implementation without pushing**") {
						t.Fatal("wrong local selection")
					}
					if response == "Run it and open the draft" {
						_, clarification, _ := strings.Cut(planning, "If a clear draft reply falls outside")
						ask := leadQuotedMessages(clarification)
						if len(ask) != 1 || ask[0] != "Which number on the current menu should I use?" {
							t.Fatal("clarify only current menu number")
						}
						binding.Prompt, binding.Reply = prompt, response
						write(t, filepath.Join(f.base, "clarification.json"), string(fixtureValue(json.Marshal(binding))), 0600)
						t.Log(prompt, response, ask[0])
					}
				}
			}
			t.Logf("prompt=%s reply=%q draft=%t local=%t save=%t", prompt, response, draftChoice, localChoice, save)
			var sealed bool
			if draftChoice || localChoice || save {
				binding.Prompt, binding.Reply = prompt, response
				record := fixtureValue(json.Marshal(binding))
				privatePath := filepath.Join(f.base, "private-decision.json")
				write(t, privatePath, string(record), 0600)
				var saved struct{ Prompt, Reply string }
				fixtureOK(json.Unmarshal([]byte(contents(t, privatePath)), &saved))
				if saved.Prompt != prompt || saved.Reply != tc.response {
					t.Fatal("private decision lost the exact prompt or simulated owner reply")
				}
				approval := planningApproval{
					Binding: review.Binding, Decision: "simulated owner message " + digestBytes(record),
					Consumption: planningConsumption{new(int64(0)), new(int64(17))},
				}
				if draftChoice {
					approval.DraftReviewSHA256 = draftReviewHash(review.DraftReviewSHA256)
					approval.DraftOwnerResponse = response
				}
				runPlan(t, approval, nil, "seal", job.JobID)
				handoff := fixtureValue(readSealedJob(job.directory()))
				sealed = handoff.JobID == job.JobID && handoff.BaseID == brief.BaseID &&
					handoff.CommitID != brief.BaseID && handoff.Approval.Binding == review.Binding &&
					handoff.Approval.Decision == "simulated owner message "+digestBytes([]byte(contents(t, privatePath))) &&
					handoff.Approval.DraftReviewSHA256 == approval.DraftReviewSHA256 &&
					handoff.Approval.DraftOwnerResponse == approval.DraftOwnerResponse
				if !sealed {
					t.Fatal("seal does not reference the exact private decision")
				}
				intent, hasDraftAuthority := handoff.draftAuthority()
				if hasDraftAuthority != tc.draft || handoff.DraftIntent == nil || *handoff.DraftIntent != binding.Destination ||
					handoff.Approval.Binding != binding.Spec || (tc.draft && (intent == nil || string(handoff.Approval.DraftReviewSHA256) != binding.Review)) {
					t.Fatal("seal differs from the private review and reply")
				}
				if draftChoice {
					if handoff.Approval.DraftOwnerResponse != binding.Reply {
						t.Fatal("seal lost exact simulated reply")
					}
					fixtureOK(handoff.verifyDraftDecisionEvidence(job.directory(), draftInitialPush, draftCreate, draftFastForward, draftStopSummary))
				} else {
					if handoff.Approval.DraftOwnerResponse != "" || handoff.Approval.DraftReviewSHA256 != "" {
						t.Fatal("private seal contains draft fields")
					}
					assertAbsent(t, filepath.Join(job.directory(), draftDecisionFile))
				}
				assertAbsent(t, probeLog)
				// Restore file transport only after the probe-free seal.
				t.Setenv("PATH", originalPath)
				if save {
					requireLeadDraftRefusal(t, job, draftPublicationInput{}, &fixtureContinuationRemote{}, "modern sealed draft decision")
					for _, file := range []string{jobRecordFile, jobAttemptDir, publicationFile} {
						assertAbsent(t, filepath.Join(job.directory(), file))
					}
				} else if response == "1" || response == "2" || response == paraphrase {
					exerciseLeadDelivery(t, f, handoff, tc.draft, deliveryGuide)
				}
			} else {
				assertAbsent(t, filepath.Join(job.directory(), handoffFile))
				assertAbsent(t, filepath.Join(job.directory(), pendingSeal))
				assertAbsent(t, filepath.Join(job.directory(), draftDecisionFile))
				assertAbsent(t, filepath.Join(job.directory(), publicationFile))
				if tc.response == "3" || tc.response == "4" || tc.unbound || tc.response == "yes" || tc.response == "Run it and open the draft" {
					out, code, diag := runSandboxCLI(t, f, job.JobID, "run", "--implement")
					if code != 1 || out.Outcome != "refused" || !strings.Contains(diag, "approved handoff") {
						t.Fatalf("unsealed dispatch: %s, exit %d, %s", out.Outcome, code, diag)
					}
					requireLeadDraftRefusal(t, job, draftPublicationInput{}, &fixtureContinuationRemote{}, "approved handoff")
				}
				assertAbsent(t, filepath.Join(job.directory(), jobRecordFile))
				assertAbsent(t, filepath.Join(job.directory(), jobAttemptDir))
				if digestBytes([]byte(contents(t, review.Copy))) != review.Binding.SHA256 ||
					digestBytes([]byte(contents(t, filepath.Join(job.Checkout, job.SpecPath)))) != review.Binding.SHA256 {
					t.Fatal("unsealed review did not preserve the draft and exact review copy")
				}
			}
			assertAbsent(t, probeLog)
			wantPrompts, wantDecisions := 1, 1
			if tc.missingSpec || tc.staleEffects || tc.omitDestination {
				wantPrompts, wantDecisions = 0, 0
			}
			if tc.response == "" {
				wantDecisions = 0
			}
			if prompts != wantPrompts || decisions != wantDecisions ||
				sealed != tc.seal {
				t.Fatalf("prompts=%d responses=%d seal=%v", prompts, decisions, sealed)
			}
		})
	}
}

// Read the owner examples independently of Markdown wrapping and indentation.
func leadQuotedMessages(section string) []string {
	var messages []string
	var lines []string
	for _, line := range strings.Split(section+"\n", "\n") {
		if body, ok := strings.CutPrefix(strings.TrimSpace(line), ">"); ok {
			lines = append(lines, strings.TrimSpace(body))
		} else if len(lines) > 0 {
			messages = append(messages, strings.Join(lines, "\n"))
			lines = nil
		}
	}
	return messages
}

func leadEffectsExample(t *testing.T, planning string) string {
	t.Helper()
	_, after, _ := strings.Cut(planning, "\n```\n")
	for _, page := range leadQuotedMessages(after) {
		if !strings.HasPrefix(page, "**Draft PR") {
			continue
		}
		assertLeadPlanningContract(t, page, []string{
			"push the topic branch", "`github.example.invalid/team/project`", "one draft against `release`",
			"update the branch and pr description", "one private repair", "all verified blockers within scope", "regardless of count", "at most three selections", "within scope", "stop privately",
			"stop if sharing", "up to 3 automatic repairs in total", "privately and within scope",
			"fast-forward the same draft once", "eligible safe stop", "only the draft description once",
			"marking the pr ready", "requesting reviews", "merging", "separate approval",
		})
		if json.Valid([]byte(page)) || strings.ContainsAny(page, "{}") || len(strings.Fields(page)) > 150 {
			t.Fatal("linked disclosure must be owner-readable Markdown")
		}
		for _, private := range []string{"sha256", "refs/", "endpoint", "transport", "job_id", "decision", ".git", "argv"} {
			if strings.Contains(strings.ToLower(page), private) {
				t.Errorf("linked disclosure exposes %s", private)
			}
		}
		return page
	}
	t.Fatal("missing linked draft effects example")
	return ""
}

func requireLeadDraftRefusal(t *testing.T, job preparedPlan, input draftPublicationInput, remote *fixtureContinuationRemote, reason string) {
	t.Helper()
	_, err := openManagedDraft(t.Context(), job.JobID, input, remote)
	if err == nil || !strings.Contains(err.Error(), reason) || remote.probes != 0 || remote.pushes != 0 || remote.creationCount != 0 {
		t.Fatalf("want refusal for %q before any remote calls, got %v (probes %d, pushes %d, creates %d)",
			reason, err, remote.probes, remote.pushes, remote.creationCount)
	}
	assertAbsent(t, filepath.Join(job.directory(), publicationFile))
}

func exerciseLeadDelivery(t *testing.T, f fixture, a approvedPlan, draft bool, deliveryGuide string) {
	t.Helper()
	requireOwnerFixtureHost(t)
	dir := a.directory()
	write(t, filepath.Join(dir, "fixture-candidate"), "final", 0600)
	state := "reviews_complete_no_findings"
	args := []string{a.JobID}
	if draft {
		write(t, filepath.Join(dir, "fixture-review-fault"), "draft-findings", 0600)
		state = ownerFindingsOutcome

	}
	run := requireJobState(t, f, a.JobID, "run", 0, state, "removed", "--implement")
	out := requireJobState(t, f, a.JobID, "status", 0, state, "removed")
	if run.Kind != "implementation" || run.LastAttempt != 1 || run.Candidate != out.Candidate ||
		!revisionPattern.MatchString(out.Candidate) || out.Candidate == a.CommitID || out.Validation != "passed" || len(out.Reviews) != 3 {
		t.Fatal("missing checked implementation or focused reviews at the dispatched candidate")
	}
	if draft {
		requireDraftCollectRefusal(t, f, a, "pre-draft grant")
		triage := fixtureNonblockingTriage(a, out)
		triage.Groups[0].Requirement = "Restore filters when reopening results and reset results on clear."
		path := filepath.Join(f.base, "private-triage.json")
		write(t, path, string(fixtureValue(json.Marshal(triage))), 0600)
		args = append(args, "--nonblocking-triage", path)
	}
	raw, diag, code := runCollectCLI(t, f, args...)
	if code != 0 {
		t.Fatalf("collection failed: %s", diag)
	}
	var delivery deliveryResult
	fixtureOK(json.Unmarshal(raw, &delivery))
	if delivery.Candidate != out.Candidate || delivery.SpecSHA256 != a.Approval.Binding.SHA256 || delivery.SpecCommit != a.CommitID {
		t.Fatal("collection lost the approved spec or verified candidate")
	}
	remote, input := initialDraftFixture(t, f, a, out, delivery.DeliveryGitDir)
	if !draft {
		checkLeadCompletedLocal(t, a, delivery, remote, input, deliveryGuide)
		return
	}

	// Try the same inspected input with missing and altered private grants.
	path := filepath.Join(dir, draftDecisionFile)
	original := contents(t, path)
	fixtureOK(os.Remove(path))
	requireLeadDraftRefusal(t, a.preparedPlan, input, remote, "read sealed draft decision evidence")
	for name, change := range map[string]func(*draftDecisionEvidence){
		"endpoint":   func(e *draftDecisionEvidence) { e.Destination.PushEndpoint += "/other" },
		"transport":  func(e *draftDecisionEvidence) { e.Destination.Transport = "ssh" },
		"base":       func(e *draftDecisionEvidence) { e.Destination.BaseRef = "refs/heads/other" },
		"topic":      func(e *draftDecisionEvidence) { e.Destination.TopicRef += "-other" },
		"repository": func(e *draftDecisionEvidence) { e.Destination.Repository += "-other" },
		"decision":   func(e *draftDecisionEvidence) { e.Decision = "different message" },
		"review":     func(e *draftDecisionEvidence) { e.ReviewedSHA256 = draftReviewHash(strings.Repeat("a", 64)) },
	} {
		t.Run(name+" drift", func(t *testing.T) {
			var changed draftDecisionEvidence
			fixtureOK(json.Unmarshal([]byte(original), &changed))
			change(&changed)
			write(t, path, string(fixtureValue(json.Marshal(changed))), 0600)
			requireLeadDraftRefusal(t, a.preparedPlan, input, remote, "differs from the exact original owner decision")
		})
	}
	write(t, path, original, 0600)
	if len(input.Findings) != 1 {
		t.Fatal("expected one open test finding")
	}
	private := input.Findings[0].Summary
	input.Findings = nil
	body := input.Body + "\n\n" + approvedDraftLink(*a.DraftIntent, a.CommitID, a.SpecPath)
	input.Payload = &draftPayloadInspection{digestBytes([]byte(input.Title)), digestBytes([]byte(body))}
	t.Run("lost repository access", func(t *testing.T) {
		inaccessible := *remote
		inaccessible.endpoint = filepath.Join(t.TempDir(), "unavailable.git")
		_, err := openManagedDraft(t.Context(), a.JobID, input, &inaccessible)
		if err == nil || inaccessible.probes != 1 || inaccessible.pushes != 0 || inaccessible.creationCount != 0 {
			t.Fatalf("expected a failed discovery before any write: %v", err)
		}
		assertAbsent(t, filepath.Join(dir, publicationFile))
		_, section, _ := strings.Cut(deliveryGuide, "### Describe a repair decision before a draft")
		section, _, _ = strings.Cut(section, "### One private repair before the first draft")
		hold := strings.ReplaceAll(leadQuotedMessages(section)[2], "github.example.invalid/team/project", a.DraftIntent.Repository)
		assertLeadChoices(t, hold)
		assertLeadPlanningContract(t, hold, []string{"on hold", "repository administrator can restore access", a.DraftIntent.Repository})
		t.Log(hold, err)
	})
	opened, err := openManagedDraft(t.Context(), a.JobID, input, remote)
	if err != nil || remote.probes != 4 || remote.pushes != 1 || remote.creationCount != 1 ||
		opened.After.Refs.Draft != remote.observation.Draft || opened.After.Refs.GitTopic != out.Candidate ||
		!strings.Contains(remote.body, approvedDraftLink(*a.DraftIntent, a.CommitID, a.SpecPath)) ||
		remote.body != body || strings.Contains(remote.body, private) ||
		strings.Contains(remote.body, a.Approval.Decision) {
		t.Fatalf("draft delivery: %v, probes %d, pushes %d, creates %d, body %q", err, remote.probes, remote.pushes, remote.creationCount, remote.body)
	}
}

// Simulate Lead and planner turns. The packaged instructions govern revision
// and closure. The CLI supplies the snapshots and enforces the seal boundary.
func TestLeadSpecReviewRevision(t *testing.T) {
	planning := contents(t, filepath.Join(leadDraftReferences(), "planning.md"))
	_, local, _ := strings.Cut(planning, "Without reviewed draft intent, offer no draft action.")
	for _, tc := range []struct {
		name, changes, final string
		draft                bool
	}{
		{"draft menu then cancel", "3", "4", true},
		{"local menu then cancel", "2", "3", false},
		{"local menu then implement", "2", "1", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, brief := managedPlanningFixtureWithReviews(t, true, []string{"verify", "literal"})
			brief.Limits = planningLimits{new(int64(0)), new(int64(14400)), ""}
			example := leadDraftExample(t, local)
			if tc.draft {
				brief.DraftIntent = fixtureDraftIntent(brief)
				example = leadDraftExample(t, planning)
			}
			var job preparedPlan
			planSuccess(t, brief, &job, "prepare")
			unsealed := func() {
				t.Helper()
				for _, file := range []string{pendingSeal, handoffFile, draftDecisionFile, jobRecordFile, jobAttemptDir} {
					assertAbsent(t, filepath.Join(job.directory(), file))
				}
			}
			reviewTurn := func(spec, reply, action string) reviewProposal {
				t.Helper()
				writeDraft(t, job, spec)
				var review reviewProposal
				planSuccess(t, nil, &review, "review", job.JobID)
				link := (&url.URL{Scheme: "file", Path: review.Copy}).String()
				prompt := strings.ReplaceAll(example, "reviewed-spec.md", link)
				if tc.draft {
					if review.DraftReviewSHA256 != job.roundsDraftReviewDigest(review.Binding) {
						t.Fatal("draft menu requires a current reviewed route")
					}
					path := filepath.Join(f.base, review.DraftReviewSHA256+".md")
					effects := strings.ReplaceAll(leadEffectsExample(t, planning), "github.example.invalid/team/project", job.DraftIntent.Repository)
					write(t, path, effects, 0600)
					effectsLink := (&url.URL{Scheme: "file", Path: path}).String()
					prompt = strings.NewReplacer("draft-review.md", effectsLink, "github.example.invalid/team/project", job.DraftIntent.Repository).Replace(prompt)
					if !strings.Contains(prompt, "[Reviewed effects and limits]("+effectsLink+")") || contents(t, path) != effects {
						t.Fatal("missing current effects disclosure")
					}
				} else if review.DraftReviewSHA256 != "" || strings.Contains(prompt, "draft PR") {
					t.Fatal("local menu offered draft delivery")
				}
				assertImplementationMenu(t, prompt, tc.draft)
				if !strings.Contains(prompt, "[Exact spec]("+link+")") || contents(t, review.Copy) != spec ||
					review.Binding.SHA256 != digestBytes([]byte(spec)) || !strings.Contains(prompt, "\n"+reply+". **"+action+"**") {
					t.Fatal("simulated owner selection does not match this menu and snapshot")
				}
				write(t, filepath.Join(f.base, review.Binding.SHA256+".decision"), prompt+"\n"+reply, 0600)
				unsealed()
				return review
			}
			const original = "# Search filters\nRestore saved filters on reopen and reset results on clear.\n"
			first := reviewTurn(original, tc.changes, "Request changes to the spec")
			// Simulate one in-scope planner correction on the same job.
			const revised = original + "Check clearing filters after reopening results.\n"
			action := "Cancel"
			if tc.final == "1" {
				action = "Start implementation without pushing"
			}
			second := reviewTurn(revised, tc.final, action)
			if first.Copy == second.Copy || contents(t, first.Copy) != original || contents(t, second.Copy) != revised {
				t.Fatal("revision must retain both private snapshots")
			}
			if action == "Cancel" {
				// Simulated planner closure ends this proposal with no further assignment.
				out, code, diag := runSandboxCLI(t, f, job.JobID, "run", "--implement")
				if code != 1 || out.Outcome != "refused" || !strings.Contains(diag, "approved handoff") {
					t.Fatalf("cancelled proposal dispatched: %s, exit %d, %s", out.Outcome, code, diag)
				}
				unsealed()
				return
			}
			record := contents(t, filepath.Join(f.base, second.Binding.SHA256+".decision"))
			approval := planningApproval{Binding: second.Binding, Decision: "simulated local choice " + digestBytes([]byte(record)),
				Consumption: planningConsumption{new(int64(1)), new(int64(17))}}
			planSuccess(t, approval, nil, "seal", job.JobID)
			sealed := fixtureValue(readSealedJob(job.directory()))
			if _, granted := sealed.draftAuthority(); granted || sealed.Approval.Binding != second.Binding ||
				sealed.Approval.Decision != approval.Decision || !strings.HasSuffix(record, "\n1") {
				t.Fatal("local seal must bind only the revised review and actual local reply")
			}
		})
	}
}
