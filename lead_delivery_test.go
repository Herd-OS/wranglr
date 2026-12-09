package main

import (
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const (
	deliverySpecPath = "docs/specs/review #%.md"
	deliveryPlanPath = "plans/affected.md"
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
	store, remote string
	oid           map[string]string
	approvedBytes string
}

func newLeadDeliveryFixture(t *testing.T, amended bool) leadDeliveryFixture {
	t.Helper()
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
	approved := "# Approved fixture\r\nRaw bytes"
	write(t, filepath.Join(source, deliverySpecPath), approved, 0600)
	oids["S"] = commit("Add approved spec")
	write(t, filepath.Join(source, "application.txt"), "fixture behavior\n", 0600)
	oids["C"] = commit("Implement fixture")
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
	return leadDeliveryFixture{store, remote, oids, approved}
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
			if raw != f.approvedBytes || amended == (raw == sealed) {
				t.Fatal("appendix did not select the exact approval at the cleanup parent")
			}
			leadFixtureGit(t, f.store, "merge-base", "--is-ancestor", oids["C"], oids["F"])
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

func TestLeadDeliveryTranscript(t *testing.T) {
	skill := contents(t, "plugins/wranglr/skills/wranglr-lead/SKILL.md")
	if !strings.Contains(skill, "(references/delivery.md)") || strings.Contains(skill, "gh pr create") {
		t.Fatal("Lead skill must delegate the delivery workflow to its reference")
	}
	reference := strings.Join(strings.Fields(contents(t, "plugins/wranglr/skills/wranglr-lead/references/delivery.md")), " ")
	for _, step := range []string{
		"wranglr job collect JOB_ID", "git diff --no-ext-diff --no-textconv B C",
		"every introduced commit's patch and message",
		"sealed `publication_authorized: true`", "skip all publication-side Git operations",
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
	for _, tc := range []struct {
		name, remote, effects, terminal string
	}{
		{"unpublished", "", "", "handoff"},
		{"unavailable", "", "", "blocker"},
		{"published", "F", "discover,push C,gh create,gh view,gh view,discover,push F,gh view,gh edit,gh view", "handoff"},
		{"preauthorized findings", "F", "discover,push C,gh create,gh view,gh view,discover,push F,gh view,gh edit,gh view", "handoff"},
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
			effects := replayLeadDeliveryTranscript(t, f, events, tc.name != "unpublished")
			if strings.Join(effects, ",") != tc.effects {
				t.Fatalf("unexpected publication calls %v", effects)
			}
			if f.oid[tc.remote] != bareTopic(t, f.remote) ||
				leadFixtureGit(t, f.remote, "rev-parse", "refs/heads/main") != f.oid["B"]+"\n" {
				t.Fatal("remote refs disagree with the recorded effects")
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

func bareTopic(t *testing.T, repository string) string {
	t.Helper()
	got := leadFixtureGit(t, repository, "for-each-ref", "--format=%(objectname)", "refs/heads/topic")
	return strings.TrimSpace(got)
}

// Replay only the pre-recorded calls. The fixture never makes a publication
// decision or invokes gh, credentials or network transports.
func replayLeadDeliveryTranscript(t *testing.T, f leadDeliveryFixture, events []leadTranscriptEvent, expectAuthorization bool) []string {
	t.Helper()
	var effects []string
	var lastView *leadTranscriptPR
	var inspected, decided, authorized, accepted, preauthorized bool
	var draftCollected bool
	var bodyAppendix, bodyLink string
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
			got := fixtureValue((planningGit{dir: f.store}).input("", []string{"GIT_ALLOW_PROTOCOL=file"},
				"ls-remote", "--refs", f.remote, "refs/heads/main", "refs/heads/topic"))
			want := f.oid["B"] + "\trefs/heads/main\n"
			if row.Topic != "" {
				want += f.oid[row.Topic] + "\trefs/heads/topic\n"
			}
			if got != want || row.Revision != "B" {
				t.Fatalf("remote discovery = %q, want %q", got, want)
			}
			effects = append(effects, "discover")
		case "push":
			if preauthorized && row.Revision == "C" && bodyAppendix != "S" {
				t.Fatal("draft body must be composed before the first push")
			}
			if (row.Revision != "C" || accepted || row.Lease != "") &&
				(row.Revision != "F" || !accepted || row.Lease != "C") {
				t.Fatalf("invalid push timing or lease: %+v", row)
			}
			if bareTopic(t, f.store) != revision {
				t.Fatalf("local topic did not name recorded push %s", row.Revision)
			}
			ref := "refs/heads/topic"
			fixtureValue((planningGit{dir: f.store}).input("", []string{"GIT_ALLOW_PROTOCOL=file"}, "push",
				"--no-follow-tags", "--recurse-submodules=no", "--force-with-lease="+ref+":"+f.oid[row.Lease], f.remote, revision+":"+ref))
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
				if accepted || row.Revision != "C" || bodyAppendix != "S" || !strings.Contains(row.Detail, "--draft --base main --head topic") ||
					!strings.Contains(row.Detail, "--title \"Ship fixture changes\" --body-file draft-body") {
					t.Fatalf("invalid initial draft call: %+v", row)
				}
				if preauthorized {
					assertFixturePermalink(t, f, bodyLink, f.oid["S"])
				}
				effects = append(effects, "gh create")
			case row.Detail == "pr view 17 --repo fixture.invalid/owner/repo":
				pr := row.PR
				if pr == nil || pr.Number != 17 || pr.URL != "https://"+fixtureGitHubRepo+"/pull/17" ||
					!pr.Draft || pr.BaseRepository != fixtureGitHubRepo ||
					pr.HeadRepository != fixtureGitHubRepo || pr.BaseRef != "refs/heads/main" || pr.HeadRef != "refs/heads/topic" ||
					pr.Base != "B" || pr.Head != row.Revision || bodyAppendix == "" || pr.BodyAppendix != bodyAppendix {
					t.Fatalf("recorded view did not verify the same draft, refs, head and body: %+v", pr)
				}
				lastView = pr
				effects = append(effects, "gh view")
			case row.Detail == "pr edit 17 --repo fixture.invalid/owner/repo --body-file final-body" && row.Revision == "F":
				if lastView == nil || lastView.Head != "F" || lastView.BodyAppendix != "S" || bodyAppendix != "P" {
					t.Fatal("the same draft was not verified at F before editing")
				}
				effects = append(effects, "gh edit")
			default:
				t.Fatalf("unexpected GitHub effect: %+v", row)
			}
		case "draft-body":
			if !inspected {
				t.Fatal("draft body requires an inspected candidate")
			}
			link := strings.NewReplacer("{S}", f.oid["S"], "{P}", f.oid["P"]).Replace(row.Link)
			if preauthorized && row.Revision == "S" {
				if got := leadFixtureGit(t, f.store, "cat-file", "blob", revision+":"+deliverySpecPath); got != f.approvedBytes {
					t.Fatal("local spec bytes differ from the approval")
				}
			} else {
				assertFixturePermalink(t, f, link, revision)
			}
			if (!accepted && row.Revision != "S") || (accepted && row.Revision != "P") ||
				!strings.Contains(row.Detail, "Add application.txt") || !strings.Contains(row.Detail, "passed at C") ||
				!strings.Contains(row.Detail, "pending") || strings.Contains(row.Detail, "passed at F") {
				t.Fatalf("body has wrong appendix, summary or check evidence: %+v", row)
			}
			bodyAppendix, bodyLink = row.Revision, link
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
	return effects
}

func assertFixturePermalink(t *testing.T, f leadDeliveryFixture, link, expectedOID string) {
	t.Helper()
	u := fixtureValue(url.Parse(link))
	if !strings.HasSuffix(u.EscapedPath(), "/docs/specs/review%20%23%25.md") || u.Host != "fixture.invalid" {
		t.Fatalf("spec permalink path was not encoded: %s", link)
	}
	oid, path, found := strings.Cut(strings.TrimPrefix(u.Path, "/owner/repo/blob/"), "/")
	if !found || oid != expectedOID || path != deliverySpecPath {
		t.Fatalf("bad commit permalink %s", link)
	}
	if got := leadFixtureGit(t, f.remote, "cat-file", "blob", oid+":"+path); got != f.approvedBytes {
		t.Fatal("fixture permalink resolves to different spec bytes")
	}
}
