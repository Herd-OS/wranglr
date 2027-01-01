package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const (
	deliverySpecPath        = "docs/specs/review #%.md"
	deliveryPlanPath        = "plans/affected.md"
	deliveryInitialContract = "# Approved fixture\r\nRaw bytes"
)

func leadFixtureGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := (planningGit{dir: dir}).output(args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

type leadDeliveryFixture struct {
	store, remote, sidecar string
	oid                    map[string]string
	approvedBytes          string
}

func newLeadDeliveryFixture(t *testing.T, amended bool) leadDeliveryFixture {
	t.Helper()
	return buildLeadDeliveryFixture(t, amended, "")
}

func buildLeadDeliveryFixture(t *testing.T, amended bool, exposeAt string) leadDeliveryFixture {
	t.Helper()
	sidecar := filepath.Join(t.TempDir(), "evidence")
	write(t, sidecar, "synthetic-private-evidence-marker", 0600)
	source := t.TempDir()
	store := t.TempDir()
	remote := t.TempDir()
	format := "sha1"
	if amended {
		format = "sha256"
	}
	leadFixtureGit(t, source, "init", "--initial-branch=topic", "--object-format="+format, "--template=")
	for _, d := range []string{"docs", "docs/specs", "plans"} {
		mkdir(t, filepath.Join(source, d))
	}
	for path, data := range map[string]string{
		deliveryPlanPath:      "downstream has an older prerequisite\n",
		"plans/stale-spec.md": "approved older assumptions\n",
		"plans/unrelated.md":  "separate plan\n",
		"docs/design.md":      "approved design\n",
		"docs/specs/other.md": "another approved spec\n",
	} {
		write(t, filepath.Join(source, path), data, 0600)
	}
	identity := planningIdentity{AuthorName: "Fixture Lead", AuthorEmail: "lead@fixture.invalid",
		CommitterName: "Fixture Lead", CommitterEmail: "lead@fixture.invalid"}
	identityEnv := append(identity.environment(), "GIT_AUTHOR_DATE=2000-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2000-01-01T00:00:00Z")
	commit := func(message string) string {
		leadFixtureGit(t, source, "add", "--all")
		fixtureValue((planningGit{dir: source}).input("", identityEnv, "commit", "--no-gpg-sign", "-qm", message))
		return strings.TrimSpace(leadFixtureGit(t, source, "rev-parse", "HEAD"))
	}
	oids := map[string]string{"B": commit("Base")}
	approved := deliveryInitialContract
	write(t, filepath.Join(source, deliverySpecPath), approved, 0600)
	oids["S"] = commit("Add approved spec")
	if exposeAt == "C" {
		write(t, filepath.Join(source, "application.txt"), contents(t, sidecar)+"\n", 0600)
		commit("Include temporary evidence")
	}
	write(t, filepath.Join(source, "application.txt"), "fixture behavior\n", 0600)
	oids["C"] = commit("Implement fixture")
	if exposeAt == "F" {
		write(t, filepath.Join(source, deliveryPlanPath), contents(t, sidecar)+"\n", 0600)
		commit("Record temporary plan notes")
	}
	if amended {
		approved = "# Independently approved amendment\r\nNew raw bytes"
		write(t, filepath.Join(source, deliverySpecPath), approved, 0600)
		commit("Record the synthetic approved amendment")
	}
	write(t, filepath.Join(source, deliveryPlanPath), "downstream requires a verified delivery store\n", 0600)
	oids["P"] = commit("Reconcile the affected plan")
	leadFixtureGit(t, source, "update-ref", "refs/heads/main", oids["B"])
	leadFixtureGit(t, store, "init", "--bare", "--template=", "--object-format="+format)
	leadFixtureGit(t, remote, "init", "--bare", "--template=", "--object-format="+format)
	local := func(dir string, args ...string) string {
		return fixtureValue((planningGit{dir: dir}).input("", []string{"GIT_ALLOW_PROTOCOL=file"}, args...))
	}
	local(source, "push", store, oids["P"]+":refs/heads/topic")
	local(source, "push", remote, oids["B"]+":refs/heads/main")
	leadFixtureGit(t, store, "symbolic-ref", "HEAD", "refs/heads/topic")
	leadFixtureGit(t, store, "update-ref", "refs/heads/topic", oids["C"], oids["P"])
	leadFixtureGit(t, remote, "symbolic-ref", "HEAD", "refs/heads/main")

	// Prepare the appendix object's history from the exact approved fixture
	// bytes. The replay controls when the local and remote refs advance.
	approvalDigest := digestBytes([]byte(approved))
	raw := leadFixtureGit(t, store, "cat-file", "blob", oids["P"]+":"+deliverySpecPath)
	if digestBytes([]byte(raw)) != approvalDigest {
		t.Fatal("fixture parent does not contain the approved raw bytes")
	}
	oids["F"] = fixtureRepairDeletion(t, store, oids["P"], deliverySpecPath, identityEnv)
	return leadDeliveryFixture{store, remote, sidecar, oids, approved}
}

func TestLeadBareAppendix(t *testing.T) {
	t.Setenv("GIT_DIR", filepath.Join(t.TempDir(), "ignored-git-dir"))
	t.Setenv("GIT_WORK_TREE", filepath.Join(t.TempDir(), "ignored-work-tree"))
	for _, amended := range []bool{false, true} {
		t.Run(fmt.Sprintf("amended=%t", amended), func(t *testing.T) {
			f := newLeadDeliveryFixture(t, amended)
			oids := f.oid
			parent := strings.TrimSpace(leadFixtureGit(t, f.store, "rev-parse", oids["F"]+"^"))
			if parent != oids["P"] || leadFixtureGit(t, f.store, "rev-list", "--parents", "-1", oids["F"]) != oids["F"]+" "+parent+"\n" {
				t.Fatal("cleanup is not one commit with the exact appendix parent")
			}
			if got := leadFixtureGit(t, f.store, "diff-tree", "-r", "--raw", "--no-renames", "--no-abbrev", "--no-commit-id", "-z", parent, oids["F"]); !regexp.MustCompile(`^:100644 000000 [a-f0-9]+ 0+ D\x00` + regexp.QuoteMeta(deliverySpecPath) + `\x00$`).MatchString(got) {
				t.Fatalf("cleanup delta: %q", got)
			}
			raw := leadFixtureGit(t, f.store, "cat-file", "blob", oids["F"]+"^:"+deliverySpecPath)
			sealed := leadFixtureGit(t, f.store, "cat-file", "blob", oids["S"]+":"+deliverySpecPath)
			if sealed != deliveryInitialContract || raw != f.approvedBytes || amended == (raw == sealed) {
				t.Fatal("appendix did not select the exact approval at the cleanup parent")
			}
			leadFixtureGit(t, f.store, "merge-base", "--is-ancestor", oids["S"], oids["C"])
			leadFixtureGit(t, f.store, "merge-base", "--is-ancestor", oids["C"], oids["F"])
			if leadFixtureGit(t, f.store, "ls-tree", oids["F"], "--", deliverySpecPath) != "" {
				t.Fatal("final tree retains the spec")
			}
			got := leadFixtureGit(t, f.store, "diff-tree", "-r", "--no-renames", "--no-commit-id", "--name-only", "-z", oids["C"], oids["F"])
			if got != deliverySpecPath+"\x00"+deliveryPlanPath+"\x00" {
				t.Fatalf("changed unrelated paths: %q", got)
			}
			assertAbsent(t, filepath.Join(f.store, "index"))
			if leadFixtureGit(t, f.store, "rev-parse", "--is-bare-repository") != "true\n" {
				t.Fatal("appendix did not use a bare store")
			}
		})
	}
}

type leadTranscriptEvent struct {
	Event         string                       `json:"event"`
	Revision      string                       `json:"revision,omitempty"`
	Detail        string                       `json:"detail,omitempty"`
	Lease         string                       `json:"lease,omitempty"`
	Body          string                       `json:"body,omitempty"`
	Link          string                       `json:"link,omitempty"`
	Topic         string                       `json:"topic,omitempty"`
	Authorization *leadTranscriptAuthorization `json:"authorization,omitempty"`
	PR            *leadTranscriptPR            `json:"pr,omitempty"`
	CI            *leadCIObservation           `json:"ci,omitempty"`
}

const fixtureGitHubRepo = "fixture.invalid/owner/repo"

type leadTranscriptAuthorization struct {
	Sealed bool                      `json:"sealed"`
	Owner  *leadTranscriptOwnerGrant `json:"owner,omitempty"`
}

type leadTranscriptOwnerGrant struct {
	Job        string `json:"job"`
	Base       string `json:"base"`
	Spec       string `json:"spec"`
	Scope      string `json:"scope"`
	Repository string `json:"repository"`
	Endpoint   string `json:"endpoint"`
	BaseRef    string `json:"base_ref"`
	TopicRef   string `json:"topic_ref"`
	Draft      bool   `json:"draft"`
	Update     bool   `json:"update"`
}

type leadTranscriptPR struct {
	Number         int    `json:"number"`
	URL            string `json:"url"`
	Draft          bool   `json:"draft"`
	BaseRepository string `json:"base_repository"`
	HeadRepository string `json:"head_repository"`
	BaseRef        string `json:"base_ref"`
	HeadRef        string `json:"head_ref"`
	Base           string `json:"base"`
	Head           string `json:"head"`
	BodyAppendix   string `json:"body_appendix"`
}

var leadListMarker = regexp.MustCompile(`(?m)^([0-9]+[.)]|[-*+])\s`)

// Check each effect within its own choice, allowing Markdown line wrapping.
func assertLeadChoices(t *testing.T, message string, choices ...[]string) {
	t.Helper()
	items := leadListMarker.FindAllStringIndex(message, -1)
	if len(items) != len(choices) {
		t.Fatalf("expected %d choices in %q", len(choices), message)
	}
	first, _, _ := strings.Cut(message, "\n")
	if len(choices) == 0 {
		if strings.Contains(message, "?") || strings.Contains(strings.ToLower(message), "reply") || !strings.HasSuffix(message, "No action needed.") {
			t.Fatalf("expected informational status only: %s", message)
		}
		return
	}
	if !strings.HasSuffix(first, "?**") || strings.Count(message, "?") != 1 {
		t.Fatalf("expected one question first: %s", message)
	}
	for i, choice := range choices {
		end := len(message)
		if i+1 < len(items) {
			end = items[i+1][0]
		}
		line, _, _ := strings.Cut(message[items[i][0]:end], "\n\n")
		line = strings.Join(strings.Fields(line), " ")
		if !strings.HasPrefix(line, fmt.Sprintf("%d. **%s** — ", i+1, choice[0])) {
			t.Fatalf("unexpected choice %d: %s", i+1, line)
		}
		for _, effect := range choice[1:] {
			if !strings.Contains(line, effect) {
				t.Errorf("choice %q missing %q", choice[0], effect)
			}
		}
	}
}

func TestLeadDeliveryTranscript(t *testing.T) {
	skill := contents(t, "plugins/wranglr/skills/wranglr-lead/SKILL.md")
	if !strings.Contains(skill, "(references/delivery.md)") || strings.Contains(skill, "gh pr create") {
		t.Fatal("Lead skill must delegate the delivery workflow to its reference")
	}
	_, owner, _ := strings.Cut(skill, "## Owner messages")
	owner, _, _ = strings.Cut(owner, "## Sandbox implementation")
	examples := leadQuotedMessages(owner)
	if len(examples) == 0 || examples[0] != "Wranglr is ready. What would you like to work on?" {
		t.Fatal("expected a plain startup question")
	}
	planner := contents(t, "plugins/wranglr/skills/wranglr-lead/templates/planner.md")
	assertLeadPlanningContract(t, planner, []string{
		"write the complete public implementation contract, even for local work",
		"use portable repository-relative paths and commands",
		"exclude them from the tracked spec, commit messages and pr description",
	})
	guide := contents(t, "plugins/wranglr/skills/wranglr-lead/references/delivery.md")
	_, repair, _ := strings.Cut(guide, "### One private repair before the first draft")
	repair, _, _ = strings.Cut(repair, "### Collect for a preauthorized draft")
	authorized := leadQuotedMessages(repair)
	if len(authorized) != 1 || !strings.HasPrefix(authorized[0], "**I’ll add the two missing tests before opening the draft.**") {
		t.Fatal("expected the authorized repair next, without another approval")
	}
	assertLeadChoices(t, authorized[0])
	assertLeadPlanningContract(t, authorized[0], []string{
		"add tests for reopening saved filters and clearing the search", "rerun checks and reviews privately",
		"local checks passed", "all three reviews finished", "the test review found both gaps",
		"cleanup was confirmed", "nothing was pushed", "draft creation and pr ci have not started",
	})
	_, local, _ := strings.Cut(guide, "### Collect with explicit local acceptance")
	local, _, _ = strings.Cut(local, "### Inspect the private delivery")
	messages := leadQuotedMessages(local)
	if len(messages) != 3 {
		t.Fatal("expected local acceptance and repair examples")
	}
	assertLeadChoices(t, messages[0],
		[]string{"Import locally", "Reply `I accept`", "issue open", "Nothing will be pushed"},
		[]string{"Hold", "Request changes", "Leave the changes in place"})
	assertLeadChoices(t, messages[1],
		[]string{"Fix the help link", "Correct the link", "rerun checks and reviews privately", "Nothing will be pushed", "no PR will be opened"},
		[]string{"Stop here", "Keep the evidence", "skip repair"})
	assertLeadPlanningContract(t, messages[1], []string{"should i fix the help link?", "the help link opens the wrong page", "[exact spec](reviewed-spec.md)", "[candidate and bounded repair review](local-repair-review.md)"})
	assertLeadChoices(t, messages[2])
	assertLeadPlanningContract(t, messages[2], []string{"i’ll fix the help link and rerun checks and reviews privately", "nothing will be pushed and no pr will be opened"})
	assertLeadPlanningContract(t, local, []string{"if repair is unavailable, omit the menu and report the applicable stop"})
	checkLeadPrivateDecisions(t, messages)
	_, before, _ := strings.Cut(guide, "### Describe a repair decision before a draft")
	before, _, _ = strings.Cut(before, "### One private repair before the first draft")
	prompts := leadQuotedMessages(before)
	if len(prompts) != 3 || !strings.HasPrefix(prompts[0], "**Should I fix the three review findings and continue toward the draft?**") || strings.Count(prompts[0], "?") != 1 {
		t.Fatal("expected one repair decision")
	}
	assertLeadPlanningContract(t, prompts[0], []string{"private repair only", "require existing publication approval and passing delivery checks", "against `release`", "github.example.invalid/team/project"})
	for _, prompt := range prompts[:2] {
		assertLeadPlanningContract(t, prompt, []string{"local checks passed", "restore saved filters", "clear the old filter on reset", "add a test for reopening results", "repeat checks and reviews", "privately", "pr ci hasn’t started"})
	}
	assertLeadChoices(t, prompts[1])
	assertLeadChoices(t, prompts[2])
	assertLeadPlanningContract(t, prompts[2], []string{"draft is on hold until access to the approved repository is restored", "repository administrator can restore access"})
	checkLeadRepairChoices(t, messages, prompts)
	reference := strings.Join(strings.Fields(guide), " ")
	for _, step := range []string{
		"wranglr job collect JOB_ID", "git diff --no-ext-diff --no-textconv B C",
		"every introduced commit's patch and message",
		"For each proposed tip and destination, repeat the outgoing object inspection",
		"first spec addition through the proposed tip, including content later deleted or reverted",
		"Before any remote effect, inspect the exact rendered public payload",
		"renderer cannot exclude private findings, keep publication blocked",
		"If a sealed spec contains private material, stop before publication",
		"Preserve the original seal, bytes and history intact",
		"Ask the owner whether to replace it with a separately reviewed publishable contract and publish only history free of the old private material",
		"Await that specific decision without amending or rebasing",
		"sealed authority and owner decision", "skip all publication-side Git operations",
		"approved endpoint", "URL rewrites", "topic ref is absent", "no existing PR",
		`--force-with-lease="$topic_ref:"`, "gh pr create --repo HOST/OWNER/REPO --draft --base BASE --head TOPIC",
		"before full Lead", "preserve the open intent", "P:<spec_path>", "git update-index -z --index-info",
		"renewed explicit approval", "handoff only", "Keep unaffected plans",
		`--force-with-lease="$topic_ref:$candidate"`, "same draft", "appendix permalink derived from `F`'s parent",
		"topic differs from the base and the current default branch", "same draft still has the approved repositories, refs and pinned base",
		"Report checks at `C` and `F` separately", "readiness, review requests and merging to the owner",
		"original explicit pre-seal grant", "wranglr job collect JOB_ID --for-draft",
		"without a separate chat acceptance or rationale", "reverify terminal status against that record",
		"missing behavior and the regression it could miss", "carry forward still-open findings and their reviewed revision",
	} {
		if !strings.Contains(reference, step) {
			t.Errorf("delivery reference missing transcript checklist item %q", step)
		}
	}
	for _, name := range []string{"final-head.md", "recovery.md"} {
		if !strings.Contains(contents(t, "plugins/wranglr/skills/wranglr-lead/references/"+name), "(delivery.md#unresolved-review-findings)") {
			t.Errorf("%s does not link to the open findings guidance", name)
		}
	}
	if t.Failed() {
		t.FailNow()
	}
	var transcript map[string][]leadTranscriptEvent
	fixtureOK(decodeJobJSON([]byte(contents(t, "testdata/lead-delivery-transcript.json")), &transcript))
	for _, scenario := range []string{"forward", "documentation parent", "lost edit", "wrong edit", "changed identity"} {
		t.Run(scenario, func(t *testing.T) { forwardLeadDelivery(t, transcript["preauthorized findings"], scenario) })
	}
	t.Run("removed private evidence", func(t *testing.T) {
		f := buildLeadDeliveryFixture(t, false, "C")
		for _, tip := range []string{"C", "F"} {
			assertLeadCleanTip(t, f, f.store, f.oid[tip])
		}
		effects, blocker := replayLeadDeliveryTranscript(t, f, transcript["published"], true)
		if blocker != "private outgoing history" || len(effects) != 0 || bareTopic(t, f.remote) != "" {
			t.Fatalf("expected history blocker before discovery, got %q and %v", blocker, effects)
		}
	})
	t.Run("removed private evidence after C", func(t *testing.T) {
		f := buildLeadDeliveryFixture(t, false, "F")
		assertLeadCleanTip(t, f, f.store, f.oid["F"])
		effects, blocker := replayLeadDeliveryTranscript(t, f, transcript["published"], true)
		if blocker != "private outgoing history" || bareTopic(t, f.remote) != f.oid["C"] ||
			!slices.Equal(effects, []string{"discover", "push C", "gh create", "gh view", "gh view"}) {
			t.Fatalf("expected blocked final update at verified C, got %q and %v", blocker, effects)
		}
	})
	for _, tc := range []struct {
		name, remote, effects, terminal string
	}{
		{"unpublished", "", "", "handoff"},
		{"unavailable", "", "", "blocker"},
		{"published", "F", "discover,push C,gh create,gh view,gh view,discover,push F,gh view,gh edit,gh view", "handoff"},
		{"preauthorized findings", "F", "discover,push C,gh create,gh view,gh view,discover,push F,gh view,gh edit,gh view", "handoff"},
		{"uncertain push", "C", "discover,push C", "blocker"},
		{"ambiguous create", "C", "discover,push C,gh create", "blocker"},
		{"ambiguous edit", "F", "discover,push C,gh create,gh view,gh view,discover,push F,gh view,gh edit", "blocker"},
		{"unexpected head", "P", "discover,push C,gh create,gh view,gh view", "blocker"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLeadDeliveryFixture(t, false)
			events := transcript[tc.name]
			if len(events) == 0 || events[len(events)-1].Event != tc.terminal {
				t.Fatal("transcript has the wrong handoff or blocker")
			}
			effects, blocker := replayLeadDeliveryTranscript(t, f, events, tc.name != "unpublished")
			if blocker != "" {
				t.Fatal(blocker)
			}
			if strings.Join(effects, ",") != tc.effects {
				t.Fatalf("unexpected publication calls %v", effects)
			}
			if f.oid[tc.remote] != bareTopic(t, f.remote) ||
				leadFixtureGit(t, f.remote, "rev-parse", "refs/heads/main") != f.oid["B"]+"\n" {
				t.Fatal("remote refs disagree with the recorded effects")
			}
			if tc.name == "uncertain push" {
				stop := events[len(events)-1]
				recovery := contents(t, filepath.Join(leadDraftReferences(), "recovery.md"))
				_, example, found := strings.Cut(recovery, "## Forced stop")
				example, _, ended := strings.Cut(example, "## Publication record")
				if !found || !ended || stop.Revision != "C" || stop.Link == "" || !strings.Contains(example, "[Push evidence]("+stop.Link+")") || !strings.HasSuffix(strings.TrimSpace(example), "No action needed.") {
					t.Fatal("forced stop lacks the operation link or owner next step")
				}
				assertLeadPlanningContract(t, example, []string{"cleanup was confirmed", "branch may be on github", "draft creation never started", "pr ci was not observed"})
			}
			if tc.name == "unpublished" {
				for _, text := range []string{"update plans/affected.md", "handoff only: planning/roadmap.md", "needs the new collection prerequisite", "plans/stale-spec.md requires revised contents and renewed approval"} {
					if !slices.ContainsFunc(events, func(row leadTranscriptEvent) bool {
						return row.Event == "reconcile" && strings.Contains(row.Detail, text)
					}) {
						t.Errorf("reconciliation record missing %q", text)
					}
				}
				if bareTopic(t, f.store) != f.oid["F"] {
					t.Fatal("unpublished handoff lost the final local ref")
				}
			}
			if tc.name == "unavailable" && !strings.Contains(events[len(events)-1].Detail, "identities differ") {
				t.Fatal("unavailable publication lacks a specific blocker")
			}
			if tc.name == "preauthorized findings" {
				want := "Unresolved review findings at {C}\n\nTests cover one fixed value in application.txt. Without an alternate-value case, an implementation that always returns the fixed value could pass."
				var bodies []string
				for _, row := range events {
					if row.Event == "draft-body" {
						_, findings, _ := strings.Cut(row.Detail, "\n\n")
						bodies = append(bodies, findings)
					}
				}
				if !slices.Equal(bodies, []string{want, want}) {
					t.Fatalf("initial and edited bodies must show the same substantive open finding at C: %q", bodies)
				}
			}
		})
	}
}

// Check discovery and the location of the contract markers, not how a Lead
// model interprets the instructions.
func checkLeadRepairGuidance(t *testing.T) {
	t.Helper()
	const skillRoot = "plugins/wranglr/skills/wranglr-lead"
	const deliveryRef = "references/delivery.md"
	skill := contents(t, path.Join(skillRoot, "SKILL.md"))
	delivery := contents(t, path.Join(skillRoot, deliveryRef))
	continuation := contents(t, path.Join(skillRoot, "references/reviewed-continuation.md"))
	draft := strings.Index(delivery, "## Push and verify the draft")
	triage := strings.Index(delivery, "## Automatic Lead-directed review repair")
	accept := strings.Index(delivery, "## Accept the implementation and reconcile plans")
	if draft < 0 || triage <= draft || accept <= triage {
		t.Fatal("Lead review triage must run after draft confirmation and before acceptance")
	}
	finalize := strings.Index(delivery, "## Finalize and hand off")
	if !strings.Contains(skill, "("+deliveryRef+")") ||
		!strings.Contains(skill, "("+deliveryRef+"#automatic-lead-directed-review-repair)") ||
		!strings.Contains(delivery[triage:accept], "(#accept-the-implementation-and-reconcile-plans)") ||
		finalize <= accept || !strings.Contains(delivery[accept:finalize], "(reviewed-continuation.md)") {
		t.Fatal("Lead package must link to delivery, automatic repair, and the ordinary acceptance path")
	}
	prepare := strings.Index(continuation, "## Prepare, seal and run")
	update := strings.Index(continuation, "## Inspect and update the same draft")
	if prepare < 0 || update <= prepare {
		t.Fatal("continuation reference is missing the prepare or update section")
	}
	for _, marker := range []string{"1 to 3", "`plan prepare`", "substantive blocker"} {
		if !strings.Contains(delivery[triage:accept], marker) {
			t.Errorf("triage section lacks %q", marker)
		}
	}
	for _, marker := range []string{"`assignment`", "`Approved requirement:`", "`Bounded repair:`", "`Scope rationale:`", "`requirement`", "`scope_reason`"} {
		if !strings.Contains(continuation[prepare:update], marker) {
			t.Errorf("prepare section lacks %q", marker)
		}
	}
}

// The owner, writer, reviewers, PR service and Lead decisions are simulated.
// These controls verify mechanics, not what the host Lead decides to do.
func TestLeadAutomaticReviewRepair(t *testing.T) {
	checkLeadRepairGuidance(t)
	continuation := contents(t, filepath.Join(leadDraftReferences(), "reviewed-continuation.md"))
	assertLeadPlanningContract(t, continuation, []string{
		"`rounds.previous_sha256` from the verified advance closure",
		"the latest checked private candidate as `candidate`",
		"each independent reviewer performs a targeted",
		"the exact predecessor and candidate",
		"a rejected report ends the attempt",
		"for a safe no-push stop follow the",
	})
	assignRepair := func(d *continuationDecision, requirement, repair, scopeReason string) {
		d.Requirement, d.ScopeReason = requirement, scopeReason
		d.Assignment = fmt.Sprintf("Approved requirement: %s\nBounded repair: %s\nScope rationale: %s",
			requirement, repair, scopeReason)
	}
	t.Run("selection-contract", func(t *testing.T) {
		const spec = "# Regression coverage\n\nCover alternate, empty and uppercase inputs. Whitespace coverage is optional.\n"
		_, original, prior, decision, _, remote := setupContinuationFixtureWithSpec(t, "draft-findings-limit", spec)
		if len(decision.Findings) != 4 {
			t.Fatalf("expected four real report entries, got %d", len(decision.Findings))
		}
		expectRejected := func(d continuationDecision, want string) {
			t.Helper()
			probes := remote.probes
			_, err := prepareContinuation(t.Context(), d, remote)
			if err == nil || !strings.Contains(err.Error(), want) || remote.probes != probes {
				t.Fatalf("invalid selection reached a remote probe or returned the wrong error: %v", err)
			}
			assertAbsent(t, filepath.Join(original.directory(), continuationFile))
		}
		expectRejected(decision, "select one to three")

		// The CLI validates exact selections, not whether the missing
		// finding is substantive. This separate caller scenario defers the
		// fourth finding; it cannot prove the host Lead would do so.
		decision.Decision = "Repair the three required coverage gaps; leave optional whitespace coverage open."
		assignRepair(&decision, "Cover alternate, empty and uppercase inputs.",
			"Add regression cases for those three inputs without changing application behavior or required checks.",
			"All three are required by the approved spec; whitespace coverage is expressly optional.")
		decision.Findings = slices.Clone(decision.Findings[:3])
		decision.Findings[2].Finding = 4
		expectRejected(decision, "does not match the exact verified review")
		decision.Findings[2].Finding = 2
		prepared := fixtureValue(prepareContinuation(t.Context(), decision, remote))
		var got continuationReservation
		fixtureOK(readJobJSON(original.directory(), continuationFile, &got))
		if got.Job != prepared.JobID || !reflect.DeepEqual(got.Decision.Findings, decision.Findings) ||
			got.Claim != "" || remote.pushes != 0 || remote.observation.Topic != prior.Candidate {
			t.Fatal("three verified selections must prepare one undispatched reservation without moving the draft")
		}
	})

	for _, tc := range []struct {
		name, rationale, fault, outcome string
	}{
		{name: "nonblocking-only", rationale: "The approved behavior covers the fixed input; an alternate assertion is optional."},
		{name: "out-of-scope", rationale: "Supporting alternate input requires widening the owner's approved fixed-input behavior."},
		{name: "nonprogress", fault: "continuation-nonprogress", outcome: "reviews_complete_no_findings"},
		{name: "c1-review-gate", fault: "continuation-nonblocking", outcome: ownerFindingsOutcome},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := "# Application behavior\n\nAdd a regression assertion for the alternate input.\n"
			if tc.fault == "" {
				spec = "# Application behavior\n\nSupport and verify only the fixed input.\n"
			}
			originalFault := "automatic-draft-findings"
			if tc.fault == "" {
				originalFault = "draft-findings"
			}
			f, original, prior, decision, _, remote := setupContinuationFixtureWithSpec(t, originalFault, spec)
			dir := original.directory()
			report := filepath.Join(prior.Reviews[2].Evidence, "result.json")
			before := contents(t, report)
			journal := filepath.Join(dir, publicationFile)
			originalJournal := contents(t, journal)
			t.Cleanup(func() {
				if contents(t, report) != before || contents(t, journal) != originalJournal {
					t.Error("control changed original findings or publication history")
				}
				if remote.pushes != 0 || remote.observation.Topic != prior.Candidate ||
					strings.TrimSpace(git(t, remote.endpoint, "rev-parse", original.branchRef())) != prior.Candidate {
					t.Error("control moved Git or simulated PR away from C0")
				}
			})

			if tc.fault == "" {
				type triageRecord struct {
					Candidate   string                `json:"candidate"`
					Finding     continuationSelection `json:"finding"`
					Disposition string                `json:"disposition"`
					Rationale   string                `json:"rationale"`
				}
				record := triageRecord{prior.Candidate, decision.Findings[0], tc.name, tc.rationale}
				path := filepath.Join(dir, "fixture-lead-triage.json")
				write(t, path, string(fixtureValue(json.Marshal(record))), 0600)
				var got triageRecord
				fixtureOK(readJobJSON(dir, filepath.Base(path), &got))
				if !reflect.DeepEqual(got, record) || got.Finding.ReportSHA256 != prior.Reviews[2].EvidenceSHA256 {
					t.Fatal("private disposition lost the exact finding or rationale")
				}
				assertAbsent(t, filepath.Join(dir, continuationFile))
				return
			}

			assignRepair(&decision, "Add a regression assertion for the alternate input.",
				"Add only the missing alternate input assertion; leave application behavior and required checks unchanged.",
				"The tracked spec already requires alternate input coverage.")
			prepared := fixtureValue(prepareContinuation(t.Context(), decision, remote))
			write(t, filepath.Join(prepared.directory(), "fixture-expected-assignment"), decision.Assignment, 0600)
			p := runContinuationFixture(t, prepared, f, "final", tc.fault, tc.outcome, 0)
			out := requireJobState(t, f, p.JobID, "status", 0, tc.outcome, "removed")
			if out.Candidate == prior.Candidate || out.Validation != "passed" || out.LastAttempt != 1 {
				t.Fatalf("incorrect continuation evidence: %+v", out)
			}
			closed := fixtureValue(closeContinuation(t.Context(), p.JobID))
			var reservation continuationReservation
			fixtureOK(readJobJSON(dir, continuationFile, &reservation))
			if reservation.Job != p.JobID || reservation.Claim != handoffDigest(p) ||
				!reflect.DeepEqual(reservation.Closed, &closed) || !reflect.DeepEqual(reservation.Decision, decision) {
				t.Fatal("rejected continuation lost its private decision, claim or terminal closure")
			}
			originalStore := filepath.Join(dir, "delivery.git")
			if entry := git(t, originalStore, "ls-tree", prior.Candidate, "--", "alternate-test.txt"); entry != "" {
				t.Fatal("C0 already asserts the alternate input")
			}
			_, diag, code := runCollectCLI(t, f, p.JobID)
			if tc.name == "nonprogress" {
				if code != 0 {
					t.Fatalf("nonprogress control requires a collectable candidate: %s", diag)
				}
				store := filepath.Join(p.directory(), "delivery.git")
				if got := git(t, store, "show", out.Candidate+":alternate-test.txt"); got != "# alternate input is still untested\n" {
					t.Fatalf("expected a changed file without an alternate assertion, got %q", got)
				}
				for _, review := range out.Reviews {
					if len(review.Report.Findings) != 0 {
						t.Fatal("nonprogress control requires green checks and empty reports")
					}
				}
				receipt, receiptSHA, err := verifyContinuationCollection(p.directory(), p, out)
				fixtureOK(err)
				type rejection struct {
					Original, Candidate, CollectionSHA256 string
					Finding                               continuationSelection
					Reason                                string
				}
				record := rejection{prior.Candidate, out.Candidate, receiptSHA, reservation.Decision.Findings[0],
					"The new file is only a comment; the selected alternate input still has no regression assertion."}
				write(t, filepath.Join(p.directory(), "fixture-lead-rejection.json"), string(fixtureValue(json.Marshal(record))), 0600)
				var got rejection
				fixtureOK(readJobJSON(p.directory(), "fixture-lead-rejection.json", &got))
				if !reflect.DeepEqual(got, record) || got.Candidate != receipt.Result.Candidate ||
					got.Original != reservation.Decision.Candidate || !reflect.DeepEqual(got.Finding, decision.Findings[0]) {
					t.Fatal("simulated rejection is not bound to the verified collection and original finding")
				}
				return
			}
			if code == 0 || !strings.Contains(diag, "findings are not collectable") {
				t.Fatalf("ordinary collection did not reject C1 for its findings: %s", diag)
			}
			assertAbsent(t, filepath.Join(p.directory(), "delivery.git"))
			// Inspect and execute the exact candidate's regression in a scratch
			// checkout, without creating an ordinary delivery store.
			store := t.TempDir()
			fixtureValue((planningGit{dir: store}).input("", []string{"GIT_ALLOW_PROTOCOL=file"},
				"clone", "--quiet", "--no-hardlinks", originalStore, "."))
			bundle := filepath.Join(out.EvidenceDir, "implementation-1", "collect", "candidate.bundle")
			if refs := git(t, store, "bundle", "unbundle", bundle); refs != out.Candidate+" "+p.branchRef()+"\n" {
				t.Fatalf("unexpected repair bundle: %q", refs)
			}
			git(t, store, "checkout", "--quiet", "--detach", out.Candidate)
			if git(t, store, "show", prior.Candidate+":fixture-behavior.sh") != git(t, store, "show", out.Candidate+":fixture-behavior.sh") {
				t.Fatal("repair changed fixture behavior instead of adding coverage")
			}
			runAssertion := func() ([]byte, error) {
				run := exec.CommandContext(t.Context(), "sh", "-eu", "alternate-test.txt")
				run.Dir = store
				return run.CombinedOutput()
			}
			if output, err := runAssertion(); err != nil {
				t.Fatalf("candidate regression assertion failed: %v: %s", err, output)
			}
			// Prove the assertion detects a broken alternate input, not just
			// the presence of a file that exits successfully.
			write(t, filepath.Join(store, "fixture-behavior.sh"), "case \"$1\" in final) echo accepted;; *) echo rejected;; esac\n", 0600)
			output, err := runAssertion()
			if failed, ok := err.(*exec.ExitError); !ok || failed.ExitCode() != 1 {
				t.Fatalf("alternate assertion did not catch the fixture regression: %v: %s", err, output)
			}
			tests := out.Reviews[2]
			var receipt reviewReceipt
			fixtureOK(readJobJSON(tests.Evidence, "review.json", &receipt))
			if len(tests.Report.Findings) != 1 || tests.Report.Findings[0].Location.Reference != "alternate-test.txt" ||
				tests.Report.Findings[0].Location.Revision == nil || *tests.Report.Findings[0].Location.Revision != out.Candidate ||
				tests.Report.Findings[0].Observation != "The new assertion could have a more descriptive name." ||
				digestBytes([]byte(contents(t, filepath.Join(tests.Evidence, "result.json")))) != receipt.ReportSHA256 {
				t.Fatal("linked review did not preserve the new nonblocking finding")
			}
			probes := remote.probes
			inspection := continuationInspection{
				OriginalJob: original.JobID, NewJob: p.JobID, Old: prior.Candidate, New: out.Candidate,
				RepairDiffSHA256:   fixtureValue(continuationPatchDigest(t.Context(), store, prior.Candidate, out.Candidate)),
				OutgoingDiffSHA256: fixtureValue(continuationPatchDigest(t.Context(), store, original.BaseID, out.Candidate)),
				ScopeVerified:      true, ExposureVerified: true, ChecksPreserved: true,
				Dispositions: []continuationFindingDisposition{{Selection: &decision.Findings[0],
					Evidence: "C0 has no alternate regression test; C1's committed assertion runs against unchanged fixture behavior."}},
			}
			fixtureOK(inspection.check(t.Context(), store, reservation))
			_, err = publishContinuation(t.Context(), inspection, remote)
			if err == nil || !strings.Contains(err.Error(), "complete finding-free reviews") || remote.probes != probes {
				t.Fatalf("finding-bearing C1 did not stop at the review gate: %v", err)
			}
		})
	}
}

func bareTopic(t *testing.T, repository string) string {
	t.Helper()
	got := leadFixtureGit(t, repository, "for-each-ref", "--format=%(objectname)", "refs/heads/topic")
	return strings.TrimSpace(got)
}

func assertLeadCleanTip(t *testing.T, f leadDeliveryFixture, repo, tip string) {
	t.Helper()
	marker := contents(t, f.sidecar)
	paths := leadFixtureGit(t, repo, "ls-tree", "-r", "-z", "--name-only", tip)
	for _, name := range strings.Split(strings.TrimSuffix(paths, "\x00"), "\x00") {
		if strings.Contains(leadFixtureGit(t, repo, "cat-file", "blob", tip+":"+name), marker) {
			t.Fatal("private evidence remains in the proposed tree")
		}
	}
}

type leadFixtureProposal struct {
	tip, appendix, body, link string
}

// Simulate the Lead's exposure check using only the fixture marker.
func inspectLeadProposal(t *testing.T, f leadDeliveryFixture, repo, tip, appendix, summary, link string) (leadFixtureProposal, string) {
	t.Helper()
	marker := contents(t, f.sidecar)
	body := summary + "\n\n[Implementation spec](" + link + ")"
	_, target, found := strings.Cut(body, "\n\n[Implementation spec](")
	renderedLink, closed := strings.CutSuffix(target, ")")
	if summary == "" || !found || !closed || renderedLink != link || strings.Contains(body, marker) {
		t.Fatal("invalid or private proposed public body")
	}
	seal, candidate := f.oid["S"], f.oid["C"]
	leadFixtureGit(t, repo, "merge-base", "--is-ancestor", seal, candidate)
	leadFixtureGit(t, repo, "merge-base", "--is-ancestor", candidate, tip)
	if seal == candidate || leadFixtureGit(t, repo, "cat-file", "blob", seal+":"+deliverySpecPath) != deliveryInitialContract {
		t.Fatal("missing original approved contract before implementation")
	}
	if tip == candidate {
		if appendix != seal {
			t.Fatal("initial appendix must name the seal")
		}
	} else if leadFixtureGit(t, repo, "rev-list", "--parents", "-1", tip) != tip+" "+appendix+"\n" ||
		leadFixtureGit(t, repo, "ls-tree", tip, "--", deliverySpecPath) != "" {
		t.Fatal("final tip must remove the spec from its sole appendix parent")
	}
	assertFixturePermalinkAt(t, f, repo, renderedLink, appendix)
	history := leadFixtureGit(t, repo, "log", "--reverse", "--format=fuller", "--patch", "--binary", "-m",
		"--no-ext-diff", "--no-textconv", "--no-color", f.oid["B"]+".."+tip, "--")
	if !strings.Contains(history, "commit "+tip) || !strings.Contains(history, "commit "+seal) ||
		!strings.Contains(history, "Add approved spec") || !strings.Contains(history, "+# Approved fixture") {
		t.Fatal("outgoing inspection missed the proposed tip or original spec commit, message or patch")
	}
	if strings.Contains(history, marker) {
		return leadFixtureProposal{}, "private outgoing history"
	}
	return leadFixtureProposal{tip, appendix, body, link}, ""
}

// Replay recorded calls against local Git without invoking gh or the network.
func replayLeadDeliveryTranscript(t *testing.T, f leadDeliveryFixture, events []leadTranscriptEvent, expectAuthorization bool) ([]string, string) {
	t.Helper()
	var effects []string
	var lastView *leadTranscriptPR
	var inspected, decided, authorized, accepted, preauthorized bool
	var draftCollected bool
	var bodyAppendix, publishedAppendix string
	var proposal, pushed leadFixtureProposal
	for _, row := range events {
		revision := f.oid[row.Revision]
		if slices.Contains([]string{"preflight", "push", "gh", "draft-body"}, row.Event) && !authorized {
			t.Fatalf("publication call %s precedes matching authorization", row.Event)
		}
		switch row.Event {
		case "collect", "inspect":
			if row.Revision != "C" || bareTopic(t, f.store) != revision {
				t.Fatal("preflight used the wrong local candidate")
			}
			if row.Event == "collect" && row.Detail == "wranglr job collect fixture-job --for-draft" {
				if !preauthorized || !authorized || draftCollected {
					t.Fatal("draft collection requires a single explicit invocation after the exact prior grant")
				}
				draftCollected = true
			}
			if row.Event == "inspect" && preauthorized && !draftCollected {
				t.Fatal("existing store does not establish successful draft collection")
			}
			inspected = row.Event == "inspect"
		case "decision", "verify pre-seal grant":
			preauthorized = row.Event == "verify pre-seal grant"
			if inspected == preauthorized || decided || row.Authorization == nil {
				t.Fatal("missing or misplaced separate owner decision")
			}
			decided = true
			want := leadTranscriptOwnerGrant{
				Job: "fixture-job", Base: "B", Spec: "S", Scope: "host delivery",
				Repository: fixtureGitHubRepo, Endpoint: "{fixture-remote}",
				BaseRef: "refs/heads/main", TopicRef: "refs/heads/topic", Draft: true, Update: true,
			}
			got := row.Authorization
			authorized = got.Sealed && got.Owner != nil && *got.Owner == want
			if authorized != expectAuthorization {
				t.Fatalf("transcript authorization differs from the simulated owner decision: %+v", got)
			}
		case "preflight":
			if (!accepted && bodyAppendix != "S") || (accepted && bodyAppendix != "P") {
				t.Fatal("discovery before inspecting the proposed body")
			}
			got := fixtureValue((planningGit{dir: f.store}).input("", []string{"GIT_ALLOW_PROTOCOL=file"},
				"ls-remote", "--refs", f.remote, "refs/heads/main", "refs/heads/topic"))
			want := f.oid["B"] + "\trefs/heads/main\n"
			if row.Topic != "" {
				want += f.oid[row.Topic] + "\trefs/heads/topic\n"
			}
			if got != want || row.Revision != "B" {
				t.Fatalf("remote discovery = %q, want %q", got, want)
			}
			if preauthorized && accepted {
				if lastView == nil || lastView.Number != 17 || !lastView.Draft || lastView.Head != "C" || !draftCollected || row.Topic != "C" {
					t.Fatal("update requires the same verified open draft at C")
				}
				notice := leadRecoveryNotices(t)[2]
				assertLeadChoices(t, notice)
				assertLeadPlanningContract(t, notice, []string{"push `topic`", fixtureGitHubRepo, "update draft pr 17", "edit its description", "stay in draft", "won’t request review"})
				t.Log(notice)
			}
			effects = append(effects, "discover")
		case "push":
			if (row.Revision == "C" && bodyAppendix != "S") || (row.Revision == "F" && bodyAppendix != "P") {
				t.Fatal("draft body must be inspected before each push")
			}
			if (row.Revision != "C" || accepted || row.Lease != "") &&
				(row.Revision != "F" || !accepted || row.Lease != "C") {
				t.Fatalf("invalid push timing or lease: %+v", row)
			}
			if bareTopic(t, f.store) != revision || proposal.tip != revision || proposal.appendix != f.oid[bodyAppendix] {
				t.Fatalf("local topic did not name recorded push %s", row.Revision)
			}
			ref := "refs/heads/topic"
			fixtureValue((planningGit{dir: f.store}).input("", []string{"GIT_ALLOW_PROTOCOL=file"}, "push",
				"--no-follow-tags", "--recurse-submodules=no", "--force-with-lease="+ref+":"+f.oid[row.Lease], f.remote, revision+":"+ref))
			pushed = proposal
			effects = append(effects, "push "+row.Revision)
			if bareTopic(t, f.remote) != revision {
				t.Fatalf("push did not set exact remote revision %s", row.Revision)
			}
		case "gh":
			if !strings.Contains(row.Detail, "--repo "+fixtureGitHubRepo) || bareTopic(t, f.remote) != revision {
				t.Fatalf("recorded GitHub call lacks expected repository/head: %+v", row)
			}
			switch {
			case strings.HasPrefix(row.Detail, "pr create "):
				if pushed != proposal || pushed.tip != revision || accepted || row.Revision != "C" || bodyAppendix != "S" || !strings.Contains(row.Detail, "--draft --base main --head topic") ||
					!strings.Contains(row.Detail, "--title \"Ship fixture changes\" --body-file draft-body") {
					t.Fatalf("invalid initial draft call: %+v", row)
				}
				assertFixturePermalink(t, f, pushed.link, f.oid["S"])
				publishedAppendix = bodyAppendix
				effects = append(effects, "gh create")
			case row.Detail == "pr view 17 --repo fixture.invalid/owner/repo":
				pr := row.PR
				if pr == nil || pr.Number != 17 || pr.URL != "https://"+fixtureGitHubRepo+"/pull/17" ||
					!pr.Draft || pr.BaseRepository != fixtureGitHubRepo ||
					pr.HeadRepository != fixtureGitHubRepo || pr.BaseRef != "refs/heads/main" || pr.HeadRef != "refs/heads/topic" ||
					pr.Base != "B" || pr.Head != row.Revision || publishedAppendix == "" || pr.BodyAppendix != publishedAppendix {
					t.Fatalf("recorded view did not verify the same draft, refs, head and body: %+v", pr)
				}
				lastView = pr
				effects = append(effects, "gh view")
			case row.Detail == "pr edit 17 --repo fixture.invalid/owner/repo --body-file final-body" && row.Revision == "F":
				if pushed != proposal || pushed.tip != revision || lastView == nil || lastView.Head != "F" || lastView.BodyAppendix != "S" || bodyAppendix != "P" {
					t.Fatal("the same draft was not verified at F before editing")
				}
				parent := strings.TrimSpace(leadFixtureGit(t, f.remote, "rev-parse", revision+"^"))
				assertFixturePermalink(t, f, pushed.link, parent)
				publishedAppendix = bodyAppendix
				effects = append(effects, "gh edit")
			default:
				t.Fatalf("unexpected GitHub effect: %+v", row)
			}
		case "draft-body":
			if !inspected {
				t.Fatal("draft body requires an inspected candidate")
			}
			render := strings.NewReplacer("{S}", f.oid["S"], "{P}", f.oid["P"], "{C}", f.oid["C"])
			tip := f.oid["C"]
			if accepted {
				tip = f.oid["F"]
			}
			if bareTopic(t, f.store) != tip {
				t.Fatal("body inspection used the wrong proposed tip")
			}
			var blocker string
			proposal, blocker = inspectLeadProposal(t, f, f.store, tip, revision, render.Replace(row.Detail), render.Replace(row.Link))
			if blocker != "" {
				return effects, blocker
			}
			if (!accepted && row.Revision != "S") || (accepted && row.Revision != "P") ||
				!strings.Contains(row.Detail, "Add application.txt") || !strings.Contains(row.Detail, "passed at C") ||
				!strings.Contains(row.Detail, "pending") || strings.Contains(row.Detail, "passed at F") {
				t.Fatalf("body has wrong appendix, summary or check evidence: %+v", row)
			}
			bodyAppendix = row.Revision
		case "accept":
			accepted = row.Revision == "C" && bareTopic(t, f.store) == revision
			if !accepted {
				t.Fatal("acceptance was not at C")
			}
		case "cleanup":
			if !accepted || row.Revision != "F" {
				t.Fatal("cleanup before Lead acceptance")
			}
			leadFixtureGit(t, f.store, "update-ref", "--no-deref", "refs/heads/topic", f.oid["P"], f.oid["C"])
			leadFixtureGit(t, f.store, "update-ref", "--no-deref", "refs/heads/topic", revision, f.oid["P"])
		case "external-fixture":
			// The test fixture inserts another actor's unexpected head.
			fixtureValue((planningGit{dir: f.store}).input("", []string{"GIT_ALLOW_PROTOCOL=file"},
				"push", f.remote, revision+":refs/heads/topic"))
		case "reconcile", "blocker":
		case "handoff":
			if row.Revision != "F" || !strings.Contains(row.Detail, "passed at C") || !strings.Contains(row.Detail, "final-head gates pending") {
				t.Fatal("handoff does not distinguish exact checked and final revisions")
			}
			if authorized && (lastView == nil || lastView.Head != "F" || lastView.BodyAppendix != "P") {
				t.Fatal("published handoff lacks confirmation of the final draft and appendix")
			}
		default:
			t.Fatalf("unrecognized transcript event %+v", row)
		}
	}
	if !decided {
		t.Fatal("transcript lacks a publication decision")
	}
	return effects, ""
}

func assertFixturePermalink(t *testing.T, f leadDeliveryFixture, link, expectedOID string) {
	t.Helper()
	assertFixturePermalinkAt(t, f, f.remote, link, expectedOID)
}

func assertFixturePermalinkAt(t *testing.T, f leadDeliveryFixture, repo, link, expectedOID string) {
	t.Helper()
	if link != "https://"+fixtureGitHubRepo+"/blob/"+expectedOID+"/docs/specs/review%20%23%25.md" {
		t.Fatal("unexpected fixture permalink")
	}
	u := fixtureValue(url.Parse(link))
	if u.Scheme != "https" || u.Host != "fixture.invalid" || !strings.HasPrefix(u.Path, "/owner/repo/blob/") ||
		!strings.HasSuffix(u.EscapedPath(), "/docs/specs/review%20%23%25.md") {
		t.Fatalf("spec permalink path was not encoded: %s", link)
	}
	oid, path, found := strings.Cut(strings.TrimPrefix(u.Path, "/owner/repo/blob/"), "/")
	if !found || oid != expectedOID || path != deliverySpecPath {
		t.Fatalf("bad commit permalink %s", link)
	}
	got := leadFixtureGit(t, repo, "cat-file", "blob", oid+":"+path)
	if got != f.approvedBytes || strings.Contains(got, contents(t, f.sidecar)) {
		t.Fatal("fixture permalink resolves to different spec bytes")
	}
}

// The standalone procedure is a simulated project prerequisite. The only
// publication entry exercised here is the existing managed draft command.
func checkLeadCompletedLocal(t *testing.T, a approvedPlan, delivery deliveryResult, remote *fixtureContinuationRemote, input draftPublicationInput, guide string) {
	t.Helper()
	_, section, found := strings.Cut(guide, "### Completed local delivery")
	messages := leadQuotedMessages(section)
	if !found || len(messages) != 3 {
		t.Fatal("expected no route, review only and separately authorized publication examples")
	}
	assertLeadPlanningContract(t, section, []string{
		"only after verifying", "existing, available standalone", "this exact candidate", "independent authorization",
		"unchanged candidate", "outbound tip", "scope, effects", "repository, transport, endpoint", "full base and topic refs",
		"before publication probes", "without replay", "separate explicit authority",
		"full history and public payload", "permalink against the approved bytes", "exact outbound tip",
	})
	assertLeadChoices(t, messages[0])
	for _, decision := range messages[1:] {
		if strings.Contains(decision, "No action needed") {
			t.Fatalf("completed local work needs an owner decision: %s", decision)
		}
	}
	const request = "Prepare a draft PR for approval"
	if strings.Contains(messages[1], "Request a draft") {
		t.Fatal("review-only selection must not require a fixed reply")
	}
	assertLeadChoices(t, messages[1],
		[]string{request, "review only", "Nothing will be pushed yet", "push or PR needs separate approval"},
		[]string{"Keep it private", "local", "skip review", "No push or PR"})
	assertLeadChoices(t, messages[2],
		[]string{"Open a draft PR", "one push", "`search-filter`", "`github.example.invalid/team/project`", "one draft against `release`"},
		[]string{"Keep it private", "local", "No push or PR"})
	assertLeadPlanningContract(t, messages[2], []string{"[outbound review](outbound-review.md)", "[exact spec](reviewed-spec.md)"})
	const denial = "modern sealed draft decision"
	requireLeadDraftRefusal(t, a.preparedPlan, input, remote, denial)
	seal := contents(t, filepath.Join(a.directory(), handoffFile))
	for _, tc := range []struct {
		name, verifiedCandidate string
		available, wantOffer    bool
	}{
		{name: "no procedure"},
		{name: "unavailable", verifiedCandidate: delivery.Candidate},
		{name: "different candidate", verifiedCandidate: a.CommitID, available: true},
		{name: "verified separate review", verifiedCandidate: delivery.Candidate, available: true, wantOffer: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			message := messages[0]
			if tc.available && tc.verifiedCandidate == delivery.Candidate {
				message = messages[1]
			}
			if strings.Contains(message, "Open a draft PR") ||
				strings.Contains(message, request) != tc.wantOffer {
				t.Fatalf("unexpected completed-local offer: %s", message)
			}
			assertLeadPlanningContract(t, message, []string{
				"local checks passed", "all three reviews", "no open issues", "cleanup was confirmed",
				"nothing was pushed", "pr ci was not observed", "[local delivery and checks](local-delivery.md)",
				"[exact spec](reviewed-spec.md)",
			})
			if !tc.wantOffer {
				if !strings.HasPrefix(message, "**Local changes are ready.") ||
					!strings.Contains(strings.Join(strings.Fields(message), " "), "no verified separate procedure") {
					t.Fatal("missing publication prerequisite or owner next step")
				}
				return
			}
			// Only the review procedure is available for these scripted replies.
			for _, turn := range []struct {
				reply, want string
				start       bool
			}{
				{"1", "review only", true}, {"Please prepare the draft for my review", "review only", true},
				{"2", "keep private", false}, {"Keep it private", "keep private", false}, {"yes", "clarify", false},
			} {
				action := "clarify"
				started := filepath.Join(t.TempDir(), "outbound-review.json")
				switch turn.reply {
				case "1", "Please prepare the draft for my review":
					action = "review only"
					spec := leadFixtureGit(t, delivery.DeliveryGitDir, "cat-file", "blob", delivery.Candidate+":"+delivery.SpecPath)
					patch := fixtureValue(continuationPatchDigest(t.Context(), delivery.DeliveryGitDir, a.BaseID, delivery.Candidate))
					if digestBytes([]byte(spec)) != delivery.SpecSHA256 || input.Outgoing.Candidate != tc.verifiedCandidate || patch != input.Outgoing.DiffSHA256 {
						t.Fatal("review does not cover the unchanged implementation and approved spec")
					}
					write(t, started, string(fixtureValue(json.Marshal(input.Outgoing))), 0600)
				case "2", "Keep it private":
					action = "keep private"
				}
				t.Log(message, turn.reply, action)
				if action != turn.want {
					t.Fatalf("expected %s, got %s", turn.want, action)
				}
				if turn.start {
					var review draftInspection
					fixtureOK(json.Unmarshal([]byte(contents(t, started)), &review))
					if review.Candidate != delivery.Candidate || review.DiffSHA256 == "" {
						t.Fatal("missing candidate review")
					}
				} else {
					assertAbsent(t, started)
				}
				requireLeadDraftRefusal(t, a.preparedPlan, input, remote, denial)
			}
			// Even with the original draft review digest, this reply cannot
			// authorize a draft or replace the completed local handoff.
			upgrade := a.Approval
			upgrade.DraftReviewSHA256 = draftReviewHash(a.roundsDraftReviewDigest(upgrade.Binding))
			for _, reply := range []string{"Review a draft", "Request a draft", "Please prepare the draft for my review"} {
				upgrade.DraftOwnerResponse = reply
				planFails(t, upgrade, "exact unrestricted standard draft choice", "seal", a.JobID)
			}
			upgrade.DraftOwnerResponse = "1"
			planFails(t, upgrade, "existing handoff is inconsistent", "seal", a.JobID)
			requireLeadDraftRefusal(t, a.preparedPlan, input, remote, denial)
			assertAbsent(t, filepath.Join(a.directory(), draftDecisionFile))
			if contents(t, filepath.Join(a.directory(), handoffFile)) != seal ||
				leadFixtureGit(t, delivery.DeliveryGitDir, "rev-parse", delivery.TopicRef) != delivery.Candidate+"\n" {
				t.Fatal("request changed the local seal or delivered candidate")
			}
		})
	}
}

func leadPrivateReviewLinks(t *testing.T, prompt, spec, target, path string) string {
	t.Helper()
	for placeholder, file := range map[string]string{"reviewed-spec.md": spec, target: path} {
		if contents(t, file) == "" || !strings.Contains(prompt, "("+placeholder+")") {
			t.Fatal("missing private review or link")
		}
		prompt = strings.ReplaceAll(prompt, placeholder, (&url.URL{Scheme: "file", Path: file}).String())
	}
	return strings.NewReplacer("`[", "[", ")`", ")").Replace(prompt)
}

// Exercise scripted owner turns against the same private job and review
// fixtures used for collection and local repair. Keep the chat evidence
// separate from the decision sent to each CLI entry point.
func checkLeadPrivateDecisions(t *testing.T, messages []string) {
	t.Helper()
	for _, reply := range []string{"1", "Import it locally", "I accept"} {
		t.Run("findings "+reply, func(t *testing.T) {
			f, a, status, input := newOwnerFindingsJob(t, "owner-findings")
			finding := status.Reviews[1].Report.Findings[0]
			prompt := strings.Replace(messages[0], "Clearing the search still leaves the old filter active.", finding.Observation+" "+finding.Impact, 1)
			path := filepath.Join(f.base, "candidate-review.md")
			write(t, path, string(fixtureValue(json.Marshal(status))), 0600)
			prompt = leadPrivateReviewLinks(t, prompt, a.proposalPath(a.Approval.Binding.SHA256), "candidate-review.md", path)
			write(t, filepath.Join(f.base, "owner-message"), prompt+"\n"+reply, 0600)
			t.Log(prompt, reply)
			if reply != "I accept" {
				requireCollectRefusal(t, f, a, "without exact owner acceptance")
				assertAbsent(t, filepath.Join(a.directory(), "delivery.git"))
				return
			}
			requireDraftCollectRefusal(t, f, a, "requires sealed draft authority")
			input.Rationale = ""
			raw, diag, code := runCollectCLI(t, f, a.JobID, "--owner-acceptance", saveOwnerFixtureDecision(t, f, input))
			if code != 0 {
				t.Fatal(diag)
			}
			var result deliveryResult
			fixtureOK(json.Unmarshal(raw, &result))
			assertOwnerFixtureDelivery(t, result, a, status, input)
			assertAbsent(t, filepath.Join(a.directory(), publicationFile))
		})
	}
}

func checkLeadRepairChoices(t *testing.T, messages, prompts []string) {
	t.Helper()
	for _, tc := range []struct {
		name, reply          string
		link, granted, start bool
	}{
		{"link fix", "1", true, false, true},
		{"link stop", "Stop here", true, false, false},
		{"link unclear", "yes", true, false, false},
		{"repair choice", "Yes", false, false, true},
		{"declined repair", "No", false, false, false},
		{"already covered", "", false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireOwnerFixtureHost(t)
			gitPath := fixtureValue(exec.LookPath("git"))
			f, brief := managedPlanningFixtureWithReviews(t, true, repairCheckNames)
			seedPrivateCheckInputs(t, f, &brief)
			// The four managed review cases are specified before sealing. The
			// last two exercise the same reopen test with and without filters.
			requirements := []string{"Restore saved filters (case-1).", "Clear the old filter on reset (case-2).", "Test reopening results with saved filters (case-3) and without them (case-4)."}
			before, after := "restore=off reset=keep", "restore=on reset=clear"
			if tc.link {
				requirements = []string{"Help must open /help/search from empty (case-1), filtered (case-2), reset (case-3) and reopened (case-4) results."}
				before, after = "help=/help/account", "help=/help/search"
			}
			requirement := strings.Join(requirements, " ")
			// Check the sample application's configuration syntax in both
			// revisions. Behavioral defects are found during focused review.
			git(t, f.root, "switch", "-q", "release")
			script := filepath.Join(f.root, "scripts/check-cli")
			write(t, script, strings.Replace(contents(t, script), "final)", "final|help=/help/[a-z]*|'restore=off reset=keep'|'restore=on reset=clear')", 1), 0700)
			commitPlanningFixture(t, f.root, "Check search settings syntax", "scripts/check-cli")
			brief.BaseID = strings.TrimSpace(git(t, f.root, "rev-parse", "HEAD"))
			git(t, f.root, "switch", "-q", "main")
			log := installLocalRemoteTripwires(t, filepath.Join(f.base, "bin"), gitPath)
			defer checkLocalRemoteTripwire(t, tc.name, log)
			brief.Limits = planningLimits{new(int64(0)), new(int64(14400)), grantRepair}
			if tc.granted {
				brief.DraftIntent = fixtureDraftIntent(brief)
			}
			var prepared preparedPlan
			planSuccess(t, brief, &prepared, "prepare")
			writeDraft(t, prepared, "# Search settings\n"+requirement+"\n")
			approval := reviewDraft(t, prepared)
			if tc.granted {
				approval.DraftOwnerResponse = "1"
			}
			var original approvedPlan
			planSuccess(t, approval, &original, "seal", prepared.JobID)
			dir := original.directory()
			write(t, filepath.Join(dir, "fixture-candidate"), before, 0600)
			write(t, filepath.Join(dir, "fixture-review-fault"), "rounds-private-original", 0600)
			requireJobState(t, f, original.JobID, "run", 0, ownerFindingsOutcome, "removed", "--implement")
			prior := requireJobState(t, f, original.JobID, "status", 0, ownerFindingsOutcome, "removed")
			assertPrivateChecks(t, original, prior)
			checkSettings := func(p approvedPlan, out jobOutcome, want string) {
				t.Helper()
				store, _, err := importVerifiedContinuationCandidate(fixtureValue(pinDeliveryGit(t.Context())), t.TempDir(), p, out)
				fixtureOK(err)
				for i := 1; i <= 4; i++ {
					id := fmt.Sprintf("case-%d", i)
					entry := leadFixtureGit(t, store.store, "ls-tree", out.Candidate, "--", id+".txt")
					if (entry == "") != (want == before) {
						t.Fatalf("wrong regression coverage for %s at %s", id, out.Candidate)
					}
				}
				if got := leadFixtureGit(t, store.store, "show", out.Candidate+":application.txt"); got != want {
					t.Fatalf("settings at %s: %q, want %q", out.Candidate, got, want)
				}
			}
			checkSettings(original, prior, before)
			d := localContinuationDecision{continuationDecision: continuationDecision{
				OriginalJob: original.JobID, Candidate: prior.Candidate, Decision: "Correct the reviewed search settings and cover the missing cases.",
				Requirement: requirement, Assignment: requirement, ScopeReason: "Only the approved settings and their regression tests change.",
				PlanningSeconds: new(int64(3)),
			}}
			for i, req := range requirements {
				group := roundFindingGroup{ID: fmt.Sprintf("search-%d", i+1), Requirement: req, Evidence: "application.txt contains " + before + " and the required assertions are absent.",
					Disposition: "blocker", Triage: &roundTriage{Priority: "P2", Relation: roundConcernNew}, RepairPaths: []string{"application.txt"}}
				for _, pass := range prior.Reviews {
					if !tc.link && pass.Pass != prior.Reviews[i].Pass {
						continue
					}
					for j, finding := range pass.Report.Findings {
						id := strings.TrimPrefix(finding.Observation, "Missing assertion for ")
						if !strings.Contains(req, "("+id+")") || finding.Location.Revision == nil || *finding.Location.Revision != prior.Candidate || finding.Location.Reference != "application.txt" {
							t.Fatal("wrong review evidence")
						}
						group.Entries = append(group.Entries, continuationSelection{pass.Pass, pass.EvidenceSHA256, j, finding.Location})
						group.RepairPaths = append(group.RepairPaths, id+".txt")
					}
				}
				if len(group.Entries) == 0 {
					t.Fatal("missing finding for", req)
				}
				d.Groups = append(d.Groups, group)
				d.Findings = append(d.Findings, group.Entries[0])
			}
			var child preparedPlan
			if original.hasPreDraftGrant() {
				assertLeadChoices(t, prompts[1])
				t.Log(prompts[1])
				expected := privateOriginExpectations{handoff: handoffDigest(original), reviews: ownerFixtureDigests(prior)}
				child = fixtureValue(preparePrivateContinuation(t.Context(), d, &expected))
				fixtureOK(sealPrivateRepair(child.JobID))
			} else {
				requireLeadDraftRefusal(t, original.preparedPlan, draftPublicationInput{}, &fixtureContinuationRemote{}, "modern sealed draft decision")
				planSuccess(t, d, &child, "prepare", "--managed-local-review-repair")
				var review reviewProposal
				planSuccess(t, nil, &review, "review", child.JobID)
				if review.LocalRepair == nil || !review.LocalRepair.LocalOnly || review.LocalRepair.Start != prior.Candidate || review.LocalRepair.SpecCommit != original.CommitID || review.Binding.SHA256 != original.Approval.Binding.SHA256 || !reflect.DeepEqual(review.LocalRepair.Groups, d.Groups) {
					t.Fatal("wrong repair review")
				}
				prompt, target, consent := prompts[0], "candidate-review.md", "Yes"
				if tc.link {
					prompt, target, consent = messages[1], "local-repair-review.md", "1"
				}
				path := filepath.Join(f.base, target)
				write(t, path, string(fixtureValue(json.Marshal(review))), 0600)
				record := leadPrivateReviewLinks(t, prompt, review.Copy, target, path) + "\n" + tc.reply
				write(t, filepath.Join(f.base, "owner-message"), record, 0600)
				t.Log(record)
				if tc.reply != consent {
					assertAbsent(t, filepath.Join(child.directory(), handoffFile))
					assertAbsent(t, filepath.Join(child.directory(), jobRecordFile))
					assertAbsent(t, filepath.Join(dir, localClaimPin))
					if tc.start || contents(t, path) == "" || contents(t, review.Copy) == "" {
						t.Fatal("missing repair or retained review")
					}
					return
				}
				approval = planningApproval{
					Binding: review.Binding, Decision: "owner message " + digestBytes([]byte(record)),
					LocalRepairSHA256: review.LocalRepair.Digest,
					Consumption:       planningConsumption{prior.Consumption.Corrections, new(*child.RepairProof.Carried.ActiveSeconds + 1)},
				}
				var sealed approvedPlan
				planSuccess(t, approval, &sealed, "seal", child.JobID)
				if tc.link {
					t.Log(messages[2])
				}
			}
			sealed := fixtureValue(readSealedJob(child.directory()))
			if _, granted := sealed.draftAuthority(); granted || sealed.Approval.Decision != approval.Decision || !tc.start || sealed.RepairProof.PreDraft != tc.granted {
				t.Fatal("wrong private repair authority")
			}
			for name, value := range map[string]string{
				"fixture-candidate": after, "fixture-review-fault": "rounds-private-final",
				"fixture-expected-baseline": prior.Candidate, "fixture-expected-start": prior.Candidate,
				"fixture-expected-assignment": d.writerAssignment(),
			} {
				write(t, filepath.Join(child.directory(), name), value, 0600)
			}
			out := requireJobState(t, f, child.JobID, "run", 0, "reviews_complete_no_findings", "removed", "--implement")
			assertPrivateChecks(t, sealed, out)
			checkSettings(sealed, out, after)
			assertPrivateClaim(t, sealed, fixtureValue(readOneOffContinuation(dir)), d)
			if tc.link {
				planFails(t, d, "private repair slot spent", "prepare", "--managed-local-review-repair")
				stop := "The private repair slot is spent. I’ll keep the evidence and stop. No action needed."
				assertLeadChoices(t, stop)
				t.Log(stop)
				assertPrivateClaim(t, sealed, fixtureValue(readOneOffContinuation(dir)), d)
			}
		})
	}
}

// Replay the existing authorized opening, then exercise the ordinary Lead
// procedure with independent base movement around each remaining write.
func forwardLeadDelivery(t *testing.T, events []leadTranscriptEvent, scenario string) (leadDeliveryFixture, leadTranscriptPR) {
	t.Helper()
	f := newLeadDeliveryFixture(t, false)
	prefix, blocker := replayLeadDeliveryTranscript(t, f, events[:9], true)
	if blocker != "" || strings.Join(prefix, ",") != "discover,push C,gh create,gh view" || !events[0].Authorization.Owner.Update {
		t.Fatal("missing authorized opening")
	}
	pr := *events[7].PR
	if !fixtureDraftAt(t, f, "B", "C", pr) {
		t.Fatal("missing exact numbered draft")
	}
	id := planningIdentity{"Lead", "lead@fixture.invalid", "Lead", "lead@fixture.invalid"}
	if scenario != "documentation parent" {
		f.oid["P"] = f.oid["C"]
		f.oid["F"] = fixtureRepairDeletion(t, f.store, f.oid["P"], deliverySpecPath, id.environment())
	}
	c, parent, final := f.oid["C"], f.oid["P"], f.oid["F"]
	if leadFixtureGit(t, f.store, "rev-list", "-1", "--parents", final) != final+" "+parent+"\n" ||
		leadFixtureGit(t, f.store, "diff-tree", "--no-renames", "--no-commit-id", "-r", "--name-status", "-z", parent, final) != "D\x00"+deliverySpecPath+"\x00" {
		t.Fatal("wrong cleanup")
	}
	render := strings.NewReplacer("{C}", c, "{S}", f.oid["S"], "{P}", parent)
	proposal := func(row leadTranscriptEvent, tip string) leadFixtureProposal {
		p, hold := inspectLeadProposal(t, f, f.store, tip, f.oid[row.Revision], render.Replace(strings.Replace(row.Detail, " and reconcile plans/affected.md", "", 1)), render.Replace(row.Link))
		if hold != "" || !strings.Contains(p.body, "Unresolved review findings at "+c) {
			t.Fatal("lost findings")
		}
		return p
	}
	old, next := proposal(events[3], c), proposal(events[12], final)
	body := old.body
	g := planningGit{dir: f.store, bare: true}
	d := draftIntent{Repository: fixtureGitHubRepo, PushEndpoint: f.remote, Transport: "file", BaseRef: pr.BaseRef, TopicRef: pr.HeadRef}
	leadFixtureGit(t, f.store, "update-ref", "--no-deref", d.TopicRef, parent, c)
	leadFixtureGit(t, f.store, "update-ref", "--no-deref", d.TopicRef, final, parent)
	intent := publicationIntent{Destination: d, Base: f.oid["B"], Old: c, New: final}
	previous := intent.Base
	advance := func(label string) {
		f.oid[label] = advanceFixtureBase(t, f.remote, d.BaseRef, "other.txt")
		pr.Base = label
	}
	observe := func(stage, head string, payload leadFixtureProposal) (publicationObservation, error) {
		if parent != c && f.oid[pr.Base] != intent.Base {
			return publicationObservation{}, fmt.Errorf("documentation cleanup needs pinned base")
		}
		o, err := intent.observeBase(t.Context(), g, hostContinuationRemote{}, previous, stage, "", func() (publicationObservation, error) {
			if !fixtureDraftAt(t, f, pr.Base, head, pr) || bareTopic(t, f.store) != final || body != payload.body {
				return publicationObservation{}, fmt.Errorf("numbered draft changed")
			}
			assertFixturePermalink(t, f, payload.link, payload.appendix)
			base := f.oid[pr.Base]
			return publicationObservation{Refs: continuationObservation{Draft: continuationDraft{99, int64(pr.Number), "node", pr.URL}, Repository: d.Repository, BaseRef: d.BaseRef, TopicRef: d.TopicRef, Base: base, GitBase: base, Topic: f.oid[head], GitTopic: f.oid[head]}, BodySHA256: digestBytes([]byte(body))}, nil
		})
		if err == nil {
			fixtureOK(intent.checkBaseProof(o, previous, stage))
			previous = o.Refs.GitBase
		}
		return o, err
	}
	advance("pre")
	before, err := observe("cleanup-before", "C", old)
	if scenario == "documentation parent" {
		if err == nil || bareTopic(t, f.remote) != c {
			t.Fatal("forward exception extended to documentation")
		}
		return f, pr
	}
	fixtureOK(err)
	if before.Proof.Tip != final || before.Proof.Previous != intent.Base || events[14].Lease != "C" {
		t.Fatal("wrong cleanup lease or proof")
	}
	fixtureOK((hostContinuationRemote{}).push(t.Context(), d, g, c, final))
	pr.Head = "F"
	advance("T")
	cleanup := fixtureValue(observe("cleanup-after", "F", old))
	live := "T"
	if scenario != "cleanup base current" {
		advance("edit")
		live = "L"
	}
	edit := fixtureValue(observe("edit-before", "F", old))
	if edit.Proof.Previous != cleanup.Refs.GitBase || edit.BodySHA256 != digestBytes([]byte(old.body)) || !strings.HasPrefix(events[16].Detail, "pr edit 17 ") {
		t.Fatal("unbound edit intent")
	}
	type ordinaryEditRecord struct {
		Cleanup, Before, After publicationObservation
		ExpectedBody, Response string
		Confirmed              bool
	}
	editRecord := ordinaryEditRecord{Cleanup: cleanup, Before: edit, ExpectedBody: digestBytes([]byte(next.body))}
	dir := t.TempDir()
	writeJobRecord(t, dir, "edit.json", editRecord)
	edits := 0
	sendEdit := func() error {
		edits++
		body = next.body
		pr.BodyAppendix = "P"
		if scenario == "lost edit" {
			return fmt.Errorf("edit response lost")
		}
		return nil
	}
	editErr := sendEdit()
	if editErr != nil {
		editRecord.Response = editErr.Error()
	}
	if live == "L" {
		advance(live)
	}
	switch scenario {
	case "wrong edit":
		body = old.body
	case "changed identity":
		pr.Number++
	}
	after, readErr := observe("edit-after", "F", next)
	editRecord.After, editRecord.Confirmed = after, editErr == nil && readErr == nil
	writeJobRecord(t, dir, "edit.json", editRecord)
	var resumed ordinaryEditRecord
	fixtureOK(readJobJSON(dir, "edit.json", &resumed))
	if edits != 1 || resumed.Confirmed != (scenario == "forward" || scenario == "cleanup base current") {
		t.Fatal("incorrect edit fence")
	}
	if continuationDigest(resumed.Cleanup) != continuationDigest(cleanup) {
		t.Fatal("edit changed the confirmed cleanup receipt")
	}
	if !resumed.Confirmed {
		if resumed.ExpectedBody != digestBytes([]byte(next.body)) || resumed.Before.Refs.GitBase != f.oid["edit"] {
			t.Fatal("unresolved edit lost its cleanup receipt or exact intent")
		}
		if scenario == "lost edit" {
			if resumed.Response == "" || readErr != nil {
				t.Fatal("missing uncertain response with independent desired-state observation")
			}
			previous = resumed.After.Refs.GitBase
			reconciled := fixtureValue(observe("edit-reconcile", "F", next))
			if reconciled.Proof.Previous != resumed.After.Refs.GitBase || reconciled.Refs.GitBase != f.oid["L"] || reconciled.Refs.Topic != final ||
				reconciled.BodySHA256 != resumed.ExpectedBody || edits != 1 {
				t.Fatal("observation-only edit reconciliation lost the exact binding")
			}
		}
		return f, pr
	}
	if resumed.After.Proof.Previous != edit.Refs.GitBase || resumed.After.Refs.GitBase != f.oid[live] ||
		cleanup.Refs.GitBase != f.oid["T"] || resumed.After.BodySHA256 != resumed.ExpectedBody || bareTopic(t, f.remote) != final {
		t.Fatal("edit lost live binding")
	}
	return f, pr
}
