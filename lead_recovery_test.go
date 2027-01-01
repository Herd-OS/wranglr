package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// These transcripts exercise the Lead procedure with a local Git endpoint and
// synthetic GitHub observations. They do not run a model or contact an API.
type recoveryFixturePR struct {
	Number, RepositoryID                     int
	Node, URL, State, Title, Body, Appendix  string
	Head, Base, HeadRef, BaseRef, Repository string
	Creator, Created                         string
	Draft                                    bool
}

type recoveryFixtureIntent struct {
	Operation, Endpoint, Repository, Base, Before, Desired string
	PR                                                     recoveryFixturePR
}

type recoveryFixtureView struct {
	Rows       []recoveryFixturePR
	GitRefs    string
	Incomplete bool
}

func readRecoveryGit(t *testing.T, f leadDeliveryFixture) string {
	t.Helper()
	return fixtureValue((planningGit{dir: f.store}).input("", []string{"GIT_ALLOW_PROTOCOL=file"},
		"ls-remote", "--refs", f.remote, "refs/heads/main", "refs/heads/topic"))
}

func replayPublicationRecovery(t *testing.T, f leadDeliveryFixture, grant bool, intent recoveryFixtureIntent,
	adopt recoveryFixturePR, before, after recoveryFixtureView) (string, []string) {
	t.Helper()
	if !grant {
		return "withheld", nil
	}
	var calls []string
	const baseRef, topicRef = "refs/heads/main", "refs/heads/topic"
	observe := func(view recoveryFixtureView) bool {
		calls = append(calls, "read exact Git refs", "read approved repo and PR pages")
		if intent.Endpoint != f.remote || intent.Repository != fixtureGitHubRepo || view.Incomplete {
			return false
		}
		want := intent.Base + "\t" + baseRef + "\n" + intent.Desired + "\t" + topicRef + "\n"
		return view.GitRefs == want
	}
	initial := observe(before)
	final := observe(after)
	if !initial || !final || !slices.Equal(before.Rows, after.Rows) {
		return "unknown", calls
	}
	if intent.Operation == "push" {
		predecessor := intent.Before
		if predecessor == "" {
			predecessor = intent.Base
		}
		if _, err := (planningGit{dir: f.store}).output("merge-base", "--is-ancestor", predecessor, intent.Desired); err != nil ||
			predecessor == intent.Desired || bareTopic(t, f.store) != intent.Desired {
			return "unknown", calls
		}
		if intent.PR.Number == 0 && len(before.Rows) == 0 {
			return "observed", calls
		}
	}
	if len(before.Rows) != 1 {
		return "unknown", calls
	}
	pr := before.Rows[0]
	if pr.State != "open" || pr.RepositoryID != 99 || pr.Repository != intent.Repository ||
		pr.Base != intent.Base || pr.Head != intent.Desired || pr.BaseRef != baseRef || pr.HeadRef != topicRef {
		return "unknown", calls
	}
	if intent.Operation == "create" {
		want := intent.PR
		want.Number, want.Node, want.URL = pr.Number, pr.Node, pr.URL
		if !pr.Draft || pr != want || pr.Number <= 0 || pr.Node == "" || !strings.HasPrefix(pr.URL, "https://"+intent.Repository+"/pull/") {
			return "unknown", calls
		}
		if adopt.Number != pr.Number || adopt.Node != pr.Node || adopt.RepositoryID != pr.RepositoryID || adopt.URL != pr.URL {
			return "adoption required", calls
		}
	} else if pr != intent.PR {
		return "unknown", calls
	}
	if intent.Operation == "create" || intent.Operation == "edit" {
		calls = append(calls, "read exact appendix")
		assertFixturePermalink(t, f, pr.Appendix, map[string]string{"create": f.oid["S"], "edit": f.oid["P"]}[intent.Operation])
	}
	return "observed", calls
}

func leadRecoveryNotices(t *testing.T) []string {
	t.Helper()
	recovery := contents(t, filepath.Join(leadDraftReferences(), "recovery.md"))
	_, section, _ := strings.Cut(recovery, "### Describe the next verified effect")
	section, _, _ = strings.Cut(section, "### First draft after private repair")
	notices := leadQuotedMessages(strings.ReplaceAll(section, "github.example.invalid/team/project", fixtureGitHubRepo))
	if len(notices) != 4 {
		t.Fatal("missing recovery scenarios")
	}
	return notices
}

func TestLeadPublicationRecoveryTranscript(t *testing.T) {
	recovery := contents(t, filepath.Join(leadDraftReferences(), "recovery.md"))
	_, create, _ := strings.Cut(recovery, "- **Create.**")
	create, _, _ = strings.Cut(create, "- **Edit.**")
	messages := leadQuotedMessages(create)
	if len(messages) != 1 {
		t.Fatal("expected one draft adoption example")
	}
	assertLeadChoices(t, messages[0],
		[]string{"Use this draft", "Reply `Adopt PR 17`", "only this draft", "recheck"},
		[]string{"Hold", "Reply `Hold`", "keep delivery paused"})
	assertLeadPlanningContract(t, recovery, []string{
		"derive spent attempts from claims after restart",
		"a claim spends its ordinal even if launch fails",
		"a missing reply, unlocked job, wrapper exit, stale remote head or missing event cannot settle an effect",
		"an outstanding body edit also fences later effects",
	})
	notices := leadRecoveryNotices(t)
	var transcript map[string][]leadTranscriptEvent
	fixtureOK(decodeJobJSON([]byte(contents(t, "testdata/lead-delivery-transcript.json")), &transcript))
	events := transcript["preauthorized findings"]
	firstView := slices.IndexFunc(events, func(row leadTranscriptEvent) bool { return row.PR != nil })
	if firstView < 0 || events[0].Event != "verify pre-seal grant" || events[0].Authorization == nil {
		t.Fatal("expected original grant and initial draft view")
	}
	events = events[:firstView+1]
	for _, tc := range []struct {
		name, pushState, want string
	}{
		{"recovered before initial effects", "never attempted", "published"},
		{"missing push record", "", "missing evidence"},
		{"outstanding push intent", "intent recorded", "hold"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLeadDeliveryFixture(t, false)
			// Bind both retained operation records to the grant and exact
			// proposed effects. An unused remote topic proves neither state.
			type operationRecord struct {
				Operation, State, Endpoint, Base, Candidate, TranscriptSHA256 string
			}
			job := t.TempDir()
			digest := digestBytes(fixtureValue(json.Marshal(events)))
			for op, state := range map[string]string{"push": tc.pushState, "create": "never attempted"} {
				if state != "" {
					record := operationRecord{op, state, f.remote, f.oid["B"], f.oid["C"], digest}
					fixtureOK(replaceJSON(job, op+".json", ".publication-", record, true))
				}
			}

			var effects []string
			dispatches := 0
			publish := func() {
				dispatches++ // Count entry even if discovery or a write fails.
				if bareTopic(t, f.remote) != "" {
					t.Fatal("expected an unused destination")
				}
				calls, blocker := replayLeadDeliveryTranscript(t, f, events, true)
				effects = append(effects, calls...)
				if blocker != "" {
					t.Fatalf("recovered draft blocked: %s", blocker)
				}
			}
			resume := func() string {
				candidate := bareTopic(t, f.store)
				if candidate != f.oid["C"] {
					return "hold"
				}
				currentDigest := digestBytes(fixtureValue(json.Marshal(events)))
				for _, op := range []string{"push", "create"} {
					var saved operationRecord
					if err := readJobJSON(job, op+".json", &saved); os.IsNotExist(err) {
						return "missing evidence"
					} else if err != nil {
						t.Fatal(err)
					}
					if saved != (operationRecord{op, "never attempted", f.remote, f.oid["B"], candidate, currentDigest}) {
						return "hold"
					}
				}
				assertLeadChoices(t, notices[0])
				assertLeadPlanningContract(t, notices[0], []string{"push `topic`", fixtureGitHubRepo, "open one draft against `main`", "stay in draft", "won’t request review"})
				publish()
				return "published"
			}
			got := resume()
			if got != tc.want {
				t.Fatalf("initial recovery = %q, want %q", got, tc.want)
			}
			if got != "published" {
				if dispatches != 0 || len(effects) != 0 {
					t.Fatalf("local hold reached publication: %d dispatches, %v", dispatches, effects)
				}
				if got == "missing evidence" {
					assertLeadChoices(t, notices[1])
					assertLeadPlanningContract(t, notices[1], []string{"on hold", "original push record is missing", "check the retained operation evidence"})
					t.Log(notices[1])
				}
				return
			}
			if dispatches != 1 || !slices.Equal(effects, []string{"discover", "push C", "gh create", "gh view"}) || bareTopic(t, f.remote) != f.oid["C"] {
				t.Fatalf("recovered draft: %d dispatches, %v", dispatches, effects)
			}
			t.Log(notices[0], effects)
		})
	}
	f := newLeadDeliveryFixture(t, false)
	const ref = "refs/heads/topic"
	setup := func(head string) {
		t.Helper()
		leadFixtureGit(t, f.store, "update-ref", ref, f.oid[head])
		fixtureValue((planningGit{dir: f.store}).input("", []string{"GIT_ALLOW_PROTOCOL=file"}, "push", f.remote, "+"+f.oid[head]+":"+ref))
	}
	permalink := func(revision string) string {
		return "https://" + fixtureGitHubRepo + "/blob/" + f.oid[revision] + "/docs/specs/review%20%23%25.md"
	}
	pr := recoveryFixturePR{
		Number: 17, RepositoryID: 99, Node: "node-17", URL: "https://" + fixtureGitHubRepo + "/pull/17",
		State: "open", Title: "Approved fixture", Body: "Final exact body\r\n", Appendix: permalink("P"),
		Head: f.oid["F"], Base: f.oid["B"], HeadRef: ref, BaseRef: "refs/heads/main", Repository: fixtureGitHubRepo,
		Creator: "fixture-owner", Created: "within intent interval", Draft: true,
	}
	created := pr
	created.Head, created.Body, created.Appendix = f.oid["C"], "Initial exact body", permalink("S")
	createIntent := created
	createIntent.Number, createIntent.Node, createIntent.URL = 0, "", ""
	closed := created
	closed.State = "closed"
	multiple := created
	multiple.Number, multiple.Node, multiple.URL = 18, "node-18", "https://"+fixtureGitHubRepo+"/pull/18"
	stale, conflicting, lagging, ready, unexplained := pr, pr, pr, created, created
	stale.Body, stale.Appendix = "Initial exact body", permalink("S")
	conflicting.Body = "Body changed by another actor"
	lagging.Head = f.oid["C"]
	ready.Draft = false
	unexplained.Creator = "another actor"
	setup("F")
	refs := map[string]string{}
	for _, head := range []string{"F", "C", "P"} {
		leadFixtureGit(t, f.remote, "update-ref", ref, f.oid[head])
		refs[head] = readRecoveryGit(t, f)
	}
	leadFixtureGit(t, f.remote, "update-ref", ref, f.oid["F"])
	for _, tc := range []struct {
		name, operation, remote, want string
		rows                          []recoveryFixturePR
		adopt                         recoveryFixturePR
		incomplete, withdraw, changed bool
	}{
		{name: "without grant", operation: "push", remote: "F", want: "withheld", withdraw: true},
		{name: "desired push", operation: "push", remote: "F", want: "observed", rows: []recoveryFixturePR{pr}},
		{name: "old head", operation: "push", remote: "C", want: "unknown", rows: []recoveryFixturePR{lagging}},
		{name: "foreign head", operation: "push", remote: "P", want: "unknown", rows: []recoveryFixturePR{pr}},
		{name: "lagging API", operation: "push", remote: "F", want: "unknown", rows: []recoveryFixturePR{lagging}},
		{name: "state moved after observation", operation: "edit", remote: "F", want: "unknown", rows: []recoveryFixturePR{pr}, changed: true},
		{name: "inaccessible pages", operation: "create", remote: "C", want: "unknown", incomplete: true},
		{name: "lost create zero matches", operation: "create", remote: "C", want: "unknown"},
		{name: "lost create exact but unadopted", operation: "create", remote: "C", want: "adoption required", rows: []recoveryFixturePR{created}},
		{name: "exact adoption", operation: "create", remote: "C", want: "observed", rows: []recoveryFixturePR{created}, adopt: created},
		{name: "wrong adoption", operation: "create", remote: "C", want: "adoption required", rows: []recoveryFixturePR{created}, adopt: multiple},
		{name: "multiple matches", operation: "create", remote: "C", want: "unknown", rows: []recoveryFixturePR{created, multiple}, adopt: created},
		{name: "closed match", operation: "create", remote: "C", want: "unknown", rows: []recoveryFixturePR{closed}, adopt: created},
		{name: "ready match", operation: "create", remote: "C", want: "unknown", rows: []recoveryFixturePR{ready}, adopt: created},
		{name: "unexpected metadata", operation: "create", remote: "C", want: "unknown", rows: []recoveryFixturePR{unexplained}, adopt: created},
		{name: "exact edit", operation: "edit", remote: "F", want: "observed", rows: []recoveryFixturePR{pr}},
		{name: "old body", operation: "edit", remote: "F", want: "unknown", rows: []recoveryFixturePR{stale}},
		{name: "conflicting body", operation: "edit", remote: "F", want: "unknown", rows: []recoveryFixturePR{conflicting}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			intent := recoveryFixtureIntent{tc.operation, f.remote, fixtureGitHubRepo, f.oid["B"], f.oid["C"], f.oid["F"], pr}
			if tc.operation == "create" {
				intent.Desired, intent.PR = f.oid["C"], createIntent
			}

			// Model an interruption with a saved intent and no published
			// disposition. The live Git reads decide whether recovery can
			// observe the desired state after reopening the same record.
			job := t.TempDir()
			fixtureOK(replaceJSON(job, "intent.json", ".publication-", intent, true))
			var resumed recoveryFixtureIntent
			fixtureOK(readJobJSON(job, "intent.json", &resumed))
			before := recoveryFixtureView{tc.rows, refs[tc.remote], tc.incomplete}
			after := before
			if tc.changed {
				after.Rows = []recoveryFixturePR{conflicting}
			}
			got, calls := replayPublicationRecovery(t, f, !tc.withdraw, resumed, tc.adopt, before, after)
			wantCalls := []string{"read exact Git refs", "read approved repo and PR pages", "read exact Git refs", "read approved repo and PR pages"}
			if tc.withdraw {
				wantCalls = nil
			}
			if tc.want == "observed" && tc.operation != "push" {
				wantCalls = append(wantCalls, "read exact appendix")
			}
			if got != tc.want || !slices.Equal(calls, wantCalls) {
				t.Fatalf("recovery %s, calls %v", got, calls)
			}
		})
	}

	t.Run("description only", func(t *testing.T) {
		assertLeadPlanningContract(t, notices[3], []string{"should i update the description of draft pr 17?", "[reviewed description](description-review.md)", "only the description will change", "stay in draft", "won’t request review"})
		old := pr
		old.Body = "Previous description"
		intent := recoveryFixtureIntent{"edit", f.remote, fixtureGitHubRepo, f.oid["B"], pr.Head, pr.Head, pr}
		_, link, found := strings.Cut(notices[3], "[Reviewed description](")
		target, _, closed := strings.Cut(link, ")")
		if !found || !closed || target != "description-review.md" {
			t.Fatal("missing exact description review link")
		}
		type review struct {
			Question, Path, Body string
			Effect               recoveryFixtureIntent
		}
		type answer struct {
			Review review
			Reply  string
		}
		for _, tc := range []struct {
			name, reply string
			change      bool
			wantEdits   int
		}{
			{"absent approval", "", false, 0},
			{"declined", "No", false, 0},
			{"approved", "Yes", false, 1},
			{"description changed after approval", "Yes", true, 0},
		} {
			t.Run(tc.name, func(t *testing.T) {
				current := old
				view := recoveryFixtureView{Rows: []recoveryFixturePR{current}, GitRefs: readRecoveryGit(t, f)}
				pin := intent
				pin.Operation, pin.PR = "push", old
				pin.Before = f.oid["C"]
				// The original branch grant allows checking the push, independently
				// of the owner's answer about this description.
				grant := events[0].Authorization
				branchGrant := grant.Sealed && grant.Owner != nil && grant.Owner.Update &&
					grant.Owner.Repository == current.Repository && grant.Owner.TopicRef == current.HeadRef &&
					grant.Owner.BaseRef == current.BaseRef && f.oid[grant.Owner.Base] == current.Base
				if state, _ := replayPublicationRecovery(t, f, branchGrant, pin, recoveryFixturePR{}, view, view); state != "observed" {
					t.Fatal("missing verified draft and branch update")
				}

				dir := t.TempDir()
				write(t, filepath.Join(dir, "description-review.md"), pr.Body, 0600)
				resolve := func() review {
					path := filepath.Join(dir, target)
					return review{notices[3], path, contents(t, path), intent}
				}
				shown := resolve()
				if shown.Body != pr.Body || shown.Effect.PR.Number != 17 || shown.Effect.Operation != "edit" {
					t.Fatal("review does not show the proposed description for draft 17")
				}
				if tc.reply != "" {
					fixtureOK(replaceJSON(dir, "answer.json", ".answer-", answer{shown, tc.reply}, true))
				}
				if tc.change {
					write(t, shown.Path, strings.ReplaceAll(shown.Body, "\r\n", "\n"), 0600)
				}

				var edits []string
				edit := func(body string) {
					edits = append(edits, body)
					current.Body = body
				}
				var owner answer
				if err := readJobJSON(dir, "answer.json", &owner); err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
				pending := resolve()
				if tc.change && (owner != (answer{shown, "Yes"}) || pending.Body == shown.Body) {
					t.Fatal("expected an approved review followed by changed bytes")
				}
				approved := owner.Reply == "Yes" && owner.Review == pending && pending.Body == intent.PR.Body
				if approved && current == old {
					edit(pending.Body)
				}
				t.Log(notices[3], tc.reply, edits)
				if len(edits) != tc.wantEdits || readRecoveryGit(t, f) != view.GitRefs {
					t.Fatalf("unexpected edits or branch change: %q", edits)
				}
				if tc.wantEdits == 0 {
					if current != old {
						t.Fatal("unapproved edit changed the draft")
					}
					return
				}
				view = recoveryFixtureView{Rows: []recoveryFixturePR{current}, GitRefs: readRecoveryGit(t, f)}
				state, calls := replayPublicationRecovery(t, f, approved, intent, recoveryFixturePR{}, view, view)
				if state != "observed" || !slices.Equal(edits, []string{pr.Body}) || !slices.Contains(calls, "read exact appendix") {
					t.Fatalf("description update lost its binding: %s %v", state, calls)
				}
			})
		}
	})

	t.Run("durable effects and lost receipts", func(t *testing.T) {
		leadFixtureGit(t, f.remote, "update-ref", "-d", ref)
		leadFixtureGit(t, f.store, "update-ref", ref, f.oid["C"])
		job := t.TempDir()
		var writes []string
		type disposition struct {
			Intent        recoveryFixtureIntent
			Before, After recoveryFixtureView
		}
		attempt := func(i recoveryFixtureIntent, effect func()) bool {
			if requireAbsent(job, "open-intent.json") != nil ||
				requireAbsent(job, i.Operation+"-disposition.json") != nil {
				return false
			}
			fixtureOK(replaceJSON(job, "open-intent.json", ".publication-", i, true))
			writes = append(writes, i.Operation)
			effect()
			return true
		}
		recover := func(want string, adopt recoveryFixturePR, api []recoveryFixturePR, publish bool) {
			t.Helper()
			var claimed recoveryFixtureIntent
			fixtureOK(readJobJSON(job, "open-intent.json", &claimed))
			before := recoveryFixtureView{Rows: slices.Clone(api), GitRefs: readRecoveryGit(t, f)}
			after := recoveryFixtureView{Rows: slices.Clone(api), GitRefs: readRecoveryGit(t, f)}
			got, calls := replayPublicationRecovery(t, f, true, claimed, adopt, before, after)
			if got != want || len(calls) < 4 || calls[0] != "read exact Git refs" || calls[3] != "read approved repo and PR pages" {
				t.Fatalf("recovery of %s: %s, calls %v", claimed.Operation, got, calls)
			}
			if publish {
				if got != "observed" {
					t.Fatal("unknown effect reached a durable disposition")
				}
				fixtureOK(publishJobJSON(job, claimed.Operation+"-disposition.json", ".publication-", disposition{claimed, before, after}))
				fixtureOK(os.Remove(filepath.Join(job, "open-intent.json")))
			}
		}
		push := recoveryFixtureIntent{"push", f.remote, fixtureGitHubRepo, f.oid["B"], "", f.oid["C"], recoveryFixturePR{}}
		if !attempt(push, func() {}) {
			t.Fatal("first push intent was refused")
		}
		assertAbsent(t, filepath.Join(job, "push-disposition.json"))
		// Separately authorized read-only reconciliation of a retained intent.
		recover("unknown", recoveryFixturePR{}, nil, false) // crash before the effect
		if attempt(push, func() { t.Fatal("open push was replayed") }) {
			t.Fatal("old head cleared the intent")
		}
		if attempt(recoveryFixtureIntent{Operation: "create"}, func() { t.Fatal("draft creation ran while the push was uncertain") }) {
			t.Fatal("an unresolved push must hold later effects")
		}
		// The original, delayed push executes with its exact lease.
		fixtureValue((planningGit{dir: f.store}).input("", []string{"GIT_ALLOW_PROTOCOL=file"}, "push", "--force-with-lease="+ref+":"+push.Before, f.remote, push.Desired+":"+ref))
		recover("observed", recoveryFixturePR{}, nil, false) // crash after observation, before receipt
		if attempt(push, func() { t.Fatal("unpublished push observation authorized a retry") }) {
			t.Fatal("attempt was reopened after loss of disposition")
		}
		recover("observed", recoveryFixturePR{}, nil, true)

		// The API fixture can return the actual created draft despite the
		// lost acknowledgment. The preceding push was durably reconciled.
		var api []recoveryFixturePR
		create := recoveryFixtureIntent{"create", f.remote, fixtureGitHubRepo, f.oid["B"], f.oid["C"], f.oid["C"], createIntent}
		if !attempt(create, func() { api = append(api, created) }) {
			t.Fatal("first draft create intent was refused")
		}
		recover("adoption required", recoveryFixturePR{}, api, false)
		if attempt(create, func() { api = append(api, multiple) }) {
			t.Fatal("lost create ran a second time")
		}
		recover("observed", created, api, true)
		var saved disposition
		fixtureOK(readJobJSON(job, "create-disposition.json", &saved))
		if saved.Intent != create || !slices.Equal(saved.After.Rows, []recoveryFixturePR{created}) ||
			saved.Before.GitRefs != saved.After.GitRefs {
			t.Fatal("durable adoption lost its original intent or observed identity")
		}
		if attempt(create, func() { api = append(api, multiple) }) || len(api) != 1 ||
			!slices.Equal(writes, []string{"push", "create"}) {
			t.Fatalf("publication receipt reopened a write: %v, rows %v", writes, api)
		}
	})

	leadFixtureGit(t, f.remote, "update-ref", ref, f.oid["C"])
	if readRecoveryGit(t, f) != refs["C"] {
		t.Fatal("failed to pin the exact old ref for the lease race")
	}
	leadFixtureGit(t, f.remote, "update-ref", ref, f.oid["P"])
	// P arrives after a precondition read of C. F is still a fast-forward
	// of C, but the real exact old-value lease must protect P.
	_, err := (planningGit{dir: f.store}).input("", []string{"GIT_ALLOW_PROTOCOL=file"}, "push",
		"--no-follow-tags", "--recurse-submodules=no", "--force-with-lease="+ref+":"+f.oid["C"], f.remote, f.oid["F"]+":"+ref)
	if !gitExited(err, 1) || bareTopic(t, f.remote) != f.oid["P"] {
		t.Fatalf("stale lease changed an external head: %v", err)
	}
}

type fixtureWait struct {
	Job, Question, Head, Effect string
	Quiescent                   bool
	Reserved                    int
}

type fixtureAnswer struct {
	Question, Head, Decision string
}

func TestLeadWaitTranscript(t *testing.T) {
	for _, notifier := range []string{"absent", "failed", "interrupted", "invoked"} {
		t.Run(notifier, func(t *testing.T) {
			dir := t.TempDir()
			wait := fixtureWait{"fixture-job", "question-1", strings.Repeat("a", 40), "first draft creation", true, 0}
			fixtureOK(replaceJSON(dir, "wait.json", ".wait-", wait, true))
			const opaque = "fixture-job"
			var calls []string
			stub := func(reference string) string {
				calls = append(calls, reference)
				return notifier
			}
			notify := func() {
				if requireAbsent(dir, "notification-intent.json") != nil {
					return
				}
				fixtureOK(replaceJSON(dir, "notification-intent.json", ".wait-", opaque, true))
				if notifier == "absent" {
					fixtureOK(replaceJSON(dir, "notification-result.json", ".wait-", notifier, true))
					return
				}
				var saved fixtureWait
				fixtureOK(readJobJSON(dir, "wait.json", &saved))
				if saved != wait {
					t.Fatal("notifier ran without the durable question")
				}
				result := stub(opaque)
				if result != "interrupted" {
					fixtureOK(replaceJSON(dir, "notification-result.json", ".wait-", result, true))
				}
			}
			canProceed := func(current fixtureWait, granted, attempted bool) bool {
				var answer fixtureAnswer
				return readJobJSON(dir, "answer.json", &answer) == nil && current == wait && current.Quiescent &&
					current.Reserved == 0 && granted && !attempted && answer == (fixtureAnswer{current.Question, current.Head, "create"})
			}
			notify()
			notify() // reopening the wait cannot replay the notifier
			if (notifier == "absent" && len(calls) != 0) || (notifier != "absent" && !slices.Equal(calls, []string{opaque})) {
				t.Fatalf("unexpected notifier invocations %v", calls)
			}
			var disposition string
			err := readJobJSON(dir, "notification-result.json", &disposition)
			if notifier == "interrupted" {
				if !os.IsNotExist(err) || requireAbsent(dir, "notification-intent.json") == nil {
					t.Fatal("lost notification acknowledgment was recorded as a disposition")
				}
			} else if err != nil || disposition != notifier {
				t.Fatalf("notification disposition after reopen = %q, %v", disposition, err)
			}
			if canProceed(wait, true, false) {
				t.Fatal("notification or waiting intent authorized an effect")
			}
			fixtureOK(replaceJSON(dir, "answer.json", ".wait-", fixtureAnswer{wait.Question, "stale", "create"}, true))
			if canProceed(wait, true, false) {
				t.Fatal("stale answer authorized an effect")
			}
			fixtureOK(replaceJSON(dir, "answer.json", ".wait-", fixtureAnswer{wait.Question, wait.Head, "create"}, true))
			unknown := wait
			unknown.Quiescent, unknown.Reserved = false, 30
			if !canProceed(wait, true, false) || canProceed(unknown, true, false) || canProceed(wait, false, false) || canProceed(wait, true, true) {
				t.Fatal("answer failed to preserve the independent authorization, fence and one-effect gates")
			}
			var effects []string
			release := func() {
				if canProceed(wait, true, requireAbsent(dir, "create-intent.json") != nil) {
					fixtureOK(replaceJSON(dir, "create-intent.json", ".publication-", wait, true))
					effects = append(effects, "create")
				}
			}
			release()
			release()
			if !slices.Equal(effects, []string{"create"}) || requireAbsent(dir, "wait.json") == nil {
				t.Fatalf("answer release replayed or removed the recorded question: %v", effects)
			}
		})
	}
}
