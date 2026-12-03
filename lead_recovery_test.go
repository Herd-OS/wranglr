package main

import (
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
	Incomplete bool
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
		got := fixtureValue((planningGit{dir: f.store}).input("", []string{"GIT_ALLOW_PROTOCOL=file"},
			"ls-remote", "--refs", intent.Endpoint, baseRef, topicRef))
		want := intent.Base + "\t" + baseRef + "\n" + intent.Desired + "\t" + topicRef + "\n"
		return got == want
	}
	initial := observe(before)
	final := observe(after)
	if !initial || !final || !slices.Equal(before.Rows, after.Rows) {
		return "unknown", calls
	}
	if intent.Operation == "push" {
		if _, err := (planningGit{dir: f.store}).output("merge-base", "--is-ancestor", intent.Before, intent.Desired); err != nil ||
			intent.Before == intent.Desired || bareTopic(t, f.store) != intent.Desired {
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

func TestLeadPublicationRecoveryTranscript(t *testing.T) {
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
	for _, tc := range []struct {
		name, operation, remote, want string
		rows                          []recoveryFixturePR
		adopt                         recoveryFixturePR
		incomplete, withdraw          bool
	}{
		{name: "without grant", operation: "push", remote: "F", want: "withheld", withdraw: true},
		{name: "desired push", operation: "push", remote: "F", want: "observed", rows: []recoveryFixturePR{pr}},
		{name: "old head", operation: "push", remote: "C", want: "unknown", rows: []recoveryFixturePR{lagging}},
		{name: "foreign head", operation: "push", remote: "P", want: "unknown", rows: []recoveryFixturePR{pr}},
		{name: "lagging API", operation: "push", remote: "F", want: "unknown", rows: []recoveryFixturePR{lagging}},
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
			// Setup is the external fixture actor. Reconciliation may only read.
			setup("F")
			if tc.remote != "F" {
				leadFixtureGit(t, f.remote, "update-ref", ref, f.oid[tc.remote])
			}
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
			view := recoveryFixtureView{tc.rows, tc.incomplete}
			got, calls := replayPublicationRecovery(t, f, !tc.withdraw, resumed, tc.adopt, view, view)
			wantCalls := []string{"read exact Git refs", "read approved repo and PR pages", "read exact Git refs", "read approved repo and PR pages"}
			if tc.withdraw {
				wantCalls = nil
			}
			if tc.want == "observed" && tc.operation != "push" {
				wantCalls = append(wantCalls, "read exact appendix")
			}
			if got != tc.want || !slices.Equal(calls, wantCalls) || bareTopic(t, f.remote) != f.oid[tc.remote] {
				t.Fatalf("recovery %s, calls %v, remote %s", got, calls, bareTopic(t, f.remote))
			}
		})
	}

	setup("F")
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
				calls = append(calls, opaque)
				if notifier != "interrupted" {
					fixtureOK(replaceJSON(dir, "notification-result.json", ".wait-", notifier, true))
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
			if _, err := os.Stat(filepath.Join(dir, "wait.json")); err != nil {
				t.Fatal(err)
			}
		})
	}
}
