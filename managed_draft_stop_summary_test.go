package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type stopSummaryListener struct {
	connections chan net.Conn
	done        chan struct{}
}

func (l stopSummaryListener) Accept() (net.Conn, error) {
	select {
	case conn := <-l.connections:
		return conn, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l stopSummaryListener) Addr() net.Addr { return &net.UnixAddr{Name: "fixture", Net: "pipe"} }
func (l stopSummaryListener) Close() error   { close(l.done); return nil }

func routeStopSummaryAPI(t *testing.T, host string, handler http.HandlerFunc) {
	t.Helper()
	listener := stopSummaryListener{make(chan net.Conn), make(chan struct{})}
	server := &http.Server{Handler: handler}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("serve publication API: %v", err)
		}
	}()

	old := http.DefaultTransport
	transport := old.(*http.Transport).Clone()
	transport.DialTLSContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if network != "tcp" || address != host+":443" {
			t.Errorf("unexpected publication dial %s %s", network, address)
			return nil, errors.New("unexpected publication dial")
		}
		client, peer := net.Pipe()
		select {
		case listener.connections <- peer:
			return client, nil
		case <-ctx.Done():
			client.Close()
			peer.Close()
			return nil, ctx.Err()
		}
	}
	http.DefaultTransport = transport
	t.Cleanup(func() {
		http.DefaultTransport = old
		server.Close()
		<-done
	})
}

func routeStopSummaryGit(t *testing.T, destination draftIntent, endpoint string) string {
	t.Helper()
	bin := t.TempDir()
	realGit := fixtureValue(exec.LookPath("git"))
	pushLog := filepath.Join(bin, "unexpected-push")
	host, _, _ := strings.Cut(destination.Repository, "/")
	write(t, filepath.Join(bin, "gh"), "#!/bin/sh\n[ \"$*\" = "+shellArg("auth token --hostname "+host)+" ] || exit 1\nprintf '%s\\n' fixture-publication\n", 0700)
	// Dispatch the exact sealed read to real Git on the disposable bare repo.
	write(t, filepath.Join(bin, "git"), `#!/bin/sh
for arg do
	case "$arg" in
	push) : > `+shellArg(pushLog)+`; exit 1 ;;
	ls-remote)
		while [ "$1" != ls-remote ]; do shift; done
		[ "$#" -eq 7 ] && [ "$2 $3 $4" = '--refs --exit-code --' ] &&
		[ "$5" = `+shellArg(destination.PushEndpoint)+` ] &&
		[ "$6" = `+shellArg(destination.BaseRef)+` ] && [ "$7" = `+shellArg(destination.TopicRef)+` ] || exit 1
		GIT_ALLOW_PROTOCOL=file exec `+shellArg(realGit)+` "$1" "$2" "$3" "$4" `+shellArg(endpoint)+` "$6" "$7"
		;;
	`+shellArg(destination.PushEndpoint)+`) exit 1 ;;
	esac
done
exec `+shellArg(realGit)+` "$@"
`, 0700)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return pushLog
}

func checkStopSummaryMarkdown(t *testing.T) {
	t.Helper()
	const link = "[Approved spec](https://fixture.invalid/owner/repo/blob/spec)"
	const original = draftFindingsHeading + "\n\nReviewed revision.\n\n- Open finding."
	binding := managedDraftStopBinding{Original: publicationIntent{New: "published-head"}}
	refreshed := binding.summaryRange("- Open finding.")
	for _, section := range []struct{ heading, alternate, owned string }{
		{draftFindingsHeading, managedDraftStopHeading, original},
		{managedDraftStopHeading, draftFindingsHeading, refreshed},
	} {
		t.Run(section.heading, func(t *testing.T) {
			body := link + "\n\n" + section.owned + "\n\nHuman suffix."
			for _, tc := range []struct{ name, open, close string }{
				{"backtick", "  ````markdown", "```\n\n````"},
				{"tilde", "~~~text", "~~~"},
				{"invalid info then real fence", "```bad`info\n```", "```"},
				{"indented literal then real fence", "    <div>\n\n```\n</div>", "```"},
				{"list fence then real fence", "- List\n  ```\n\n```", "```"},
				{"comment", "<!--", "-->"},
				{"HTML block", "<details open>\n<summary>Folded</summary>", "</details>"},
				{"raw HTML", "<pre />", "</pre>"},
				{"math", "$$", "$$"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					for _, target := range []string{link, section.owned} {
						wrapped := strings.Replace("Human intro.\n\n"+body, target, tc.open+"\n\n"+target+"\n\n"+tc.close, 1)
						if _, err := ownedDraftRange(wrapped, section.heading, section.alternate, section.owned, link); err == nil {
							t.Errorf("accepted wrapped target %q", target)
						}
					}
				})
			}
			for _, prefix := range []string{
				"Human prose.\r\n\r\n",
				"```text\nSample\n  ```\n\n<!-- comment -->\n\n",
				"    <div>\n\n",
				"***\n    <div>\n\n",
				"- - -\n\n    <div>\n\n",
				"123. Maintainer note\n\n    <div>\n\n",
				"Examples: `<details>` and ``<!--``.\r\n\r\n",
				"```bad`info\n\n",
			} {
				start, err := ownedDraftRange(prefix+body, section.heading, section.alternate, section.owned, link)
				if err != nil || start != strings.Index(prefix+body, section.owned) {
					t.Errorf("rejected standalone Markdown after %q: %d, %v", prefix, start, err)
				}
			}
			for _, candidate := range []string{
				"    " + section.alternate + "\n\n" + body,
				body + "\n\n```text\n" + section.heading + "\n" + section.alternate + "\n```",
				"```text\nExample\n```\n" + body,
				"<!-- Maintainer note -->\r\n" + body,
				"Maintainer prose.\n<!-- Maintainer note -->\n" + body,
				"Maintainer prose.\n  <!-- Maintainer note -->\n" + body,
				strings.Replace(body, link+"\n\n", link+"\n", 1),
				strings.Replace(body, link+"\n\n", link+"\nMaintainer prose.\n\n", 1),
				strings.Replace(body, link+"\n\n", link+"\n## Maintainer notes\n\n", 1),
				"Maintainer prose.\n" + body,
				"- - -\n" + body,
				strings.Replace(body, "Human suffix.", "- - -\n\nHuman suffix.", 1),
				strings.Replace(body, "Human suffix.", " ***\n\nHuman suffix.", 1),
				strings.Replace(body, "Human suffix.", " ---\n\nHuman suffix.", 1),
			} {
				if _, err := ownedDraftRange(candidate, section.heading, section.alternate, section.owned, link); err != nil {
					t.Errorf("rejected active targets in %q: %v", candidate, err)
				}
			}
			for _, tail := range []string{
				"\n\n  Human detail in the last item.",
				"\n\n- Human finding.",
				"\n\n  ***\n\nHuman suffix.",
				"\n\n### " + strings.TrimPrefix(section.heading, "## ") + " ##",
				"\n\n" + strings.TrimPrefix(section.alternate, "## ") + "\n---",
				"\n\n<h2>" + strings.TrimPrefix(section.alternate, "## ") + "</h2>",
				"\n\n## **" + strings.TrimPrefix(section.alternate, "## ") + "**",
				"\n\n> " + strings.TrimPrefix(section.alternate, "## ") + "\n> ---",
			} {
				if _, err := ownedDraftRange(link+"\n\n"+section.owned+tail, section.heading, section.alternate, section.owned, link); err == nil {
					t.Errorf("accepted ambiguous or competing suffix %q", tail)
				}
			}
			otherTitle := strings.TrimPrefix(section.alternate, "## ")
			first, last, _ := strings.Cut(otherTitle, " ")
			for _, duplicate := range []string{
				"> ## **" + otherTitle + "**",
				"1. Notes\n\n    " + otherTitle + "\n    ===",
				"123. " + otherTitle + "\n     ---",
				"Maintainer note.\n> " + first + "\n> " + last + "\n> ---",
				"- ## **" + otherTitle + "**",
				first + "\n" + last + "\n---",
				"<!-- Maintainer note -->\n" + otherTitle + "\n---",
			} {
				if _, err := ownedDraftRange(body+"\n\n"+duplicate, section.heading, section.alternate, section.owned, link); err == nil {
					t.Errorf("accepted competing heading %q", duplicate)
				}
			}
			literal := "    " + otherTitle + "\n    ===\n\n"
			if _, err := ownedDraftRange(literal+body, section.heading, section.alternate, section.owned, link); err != nil {
				t.Errorf("rejected literal root code: %v", err)
			}
			if _, err := ownedDraftRange("1. List item\n\n    <div>\n\n"+body, section.heading, section.alternate, section.owned, link); err == nil {
				t.Error("treated ambiguous list continuation as standalone code")
			}
			sameLine := strings.Replace(body, link, link+" continued on the same line", 1)
			if _, err := ownedDraftRange(sameLine, section.heading, section.alternate, section.owned, link); err == nil {
				t.Error("accepted text on the approved spec link line")
			}
			for _, prefix := range []string{"> quote\n", "- list\n", "`code span\n"} {
				if _, err := ownedDraftRange(prefix+body, section.heading, section.alternate, section.owned, link); err == nil {
					t.Errorf("accepted link in a preceding paragraph after %q", prefix)
				}
			}
		})
	}
}

func checkStopSummaryEmptyAppendix(t *testing.T) {
	const emptyBlob = "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391"
	intent := publicationIntent{SpecEntry: "100644 blob " + emptyBlob, SpecSHA256: digestBytes(nil)}
	for _, tc := range []struct {
		name, field string
		present     bool
	}{
		{name: "explicit-empty", field: `,"content":""`, present: true},
		{name: "omitted"},
		{name: "null", field: `,"content":null`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read := func(_ context.Context, _, _ string, result any) error {
				return json.Unmarshal([]byte(`{"sha":"`+emptyBlob+`","type":"file","encoding":"base64"`+tc.field+`}`), result)
			}
			got, err := observePublishedAppendix(t.Context(), intent, read, true)
			if tc.present {
				if err != nil || got != intent.SpecSHA256 {
					t.Fatalf("explicitly empty appendix was not verified: %q, %v", got, err)
				}
			} else if err == nil || got != "" {
				t.Fatalf("unobserved appendix was verified: %q, %v", got, err)
			}
			if got, err := observePublishedAppendix(t.Context(), intent, read, false); err != nil || got != intent.SpecSHA256 {
				t.Fatalf("ordinary publication appendix behavior changed: %q, %v", got, err)
			}
		})
	}
}

func checkStopSummaryUnicode(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		valid     bool
	}{
		{name: "paired-surrogates", raw: `"\uD83D\uDE00"`, valid: true},
		{name: "explicit-replacement", raw: `"\uFFFD"`, valid: true},
		{name: "literal-escaped-backslash", raw: `"\\uD800"`, valid: true},
		{name: "raw-utf8", raw: `"😀 �"`, valid: true},
		{name: "unpaired-high", raw: `"\uD800"`},
		{name: "unpaired-low", raw: `"\uDC00"`},
		{name: "high-then-ordinary", raw: `"\uD800\u0041"`},
		{name: "separate-strings", raw: `["\uD800","\uDC00"]`},
		{name: "invalid-utf8", raw: "\"" + "\xff" + "\""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var raw json.RawMessage
			fixtureOK(json.Unmarshal([]byte(tc.raw), &raw))
			if err := checkStopSummaryJSONText(raw); (err == nil) != tc.valid {
				t.Fatalf("unexpected Unicode validation for %q: %v", tc.raw, err)
			}
		})
	}
}

func TestManagedDraftStopSummary(t *testing.T) {
	checkStopSummaryMarkdown(t)
	t.Run("empty-appendix-content", checkStopSummaryEmptyAppendix)
	t.Run("lossless-json-text", checkStopSummaryUnicode)
	checkLeadRepairGuidance(t)
	refs := leadDraftReferences()
	delivery := contents(t, filepath.Join(refs, "delivery.md"))
	planning := contents(t, filepath.Join(refs, "planning.md"))
	_, automatic, _ := strings.Cut(delivery, "## Automatic Lead-directed review repair")
	triage, handoff, ok := strings.Cut(automatic, "### Managed Draft Stop Summary")
	handoff, _, ended := strings.Cut(handoff, "## Accept the implementation")
	if !ok || !ended || !strings.Contains(planning, "automatic repair stops with a new review finding") {
		t.Fatal("the packaged Lead must disclose and route the Managed Draft Stop Summary")
	}
	triage = strings.Join(strings.Fields(triage), " ")
	if !strings.Contains(triage, "Set `automatic_review_repair` to `true` when preparing this automatic repair.") ||
		!strings.Contains(triage, "close the reconciled linked job and use the [Managed Draft Stop Summary](#managed-draft-stop-summary)") {
		t.Fatal("automatic repair must record its marker and route the closed finding outcome to the refresh")
	}
	const handoffCommand = "wranglr job refresh-managed-draft-stop-summary < stop-summary.json"
	for _, marker := range []string{handoffCommand, "original_job", "repair_job", "reservation", "claim_sha256",
		"candidate", managedDraftStopReason, "original_draft_request", "passing checks", "confirmed cleanup"} {
		if !strings.Contains(handoff, marker) {
			t.Fatalf("missing packaged Lead handoff marker %q", marker)
		}
	}

	const spec = "# Application behavior\n\nAdd a regression assertion for the alternate input.\n"
	f, original, prior, decision, journal, base := setupContinuationFixtureWithSpec(t, "automatic-draft-findings", spec)
	dir := original.directory()
	decision.AutomaticReviewRepair = true
	decision.Requirement = "Add a regression assertion for alternate input."
	decision.ScopeReason = "The approved spec requires coverage of alternate input."
	decision.Assignment = "Approved requirement: " + decision.Requirement +
		"\nBounded repair: Add only the alternate input assertion.\nScope rationale: " + decision.ScopeReason
	prepared := fixtureValue(prepareContinuation(t.Context(), decision, base))
	write(t, filepath.Join(prepared.directory(), "fixture-expected-assignment"), decision.Assignment, 0600)
	p := runContinuationFixture(t, prepared, f, "final", "continuation-nonblocking", ownerFindingsOutcome, 0)
	out := requireJobState(t, f, p.JobID, "status", 0, ownerFindingsOutcome, "removed")
	closed := fixtureValue(closeContinuation(t.Context(), p.JobID))
	if out.Validation != "passed" || out.Candidate == prior.Candidate || !reflect.DeepEqual(closed.Consumption, *out.Consumption) ||
		len(out.Reviews[2].Report.Findings) != 1 {
		t.Fatal("fixture must have a closed, checked repair with a fresh finding")
	}
	var reservation continuationReservation
	fixtureOK(readJobJSON(dir, continuationFile, &reservation))
	request := managedDraftStopInput{
		OriginalJob: original.JobID, RepairJob: p.JobID, Reservation: reservation.ID,
		Claim: reservation.Claim, Candidate: out.Candidate, Reason: managedDraftStopReason, Draft: base.originalInput,
	}
	dispatch := func(args []string, input any) (publicationDisposition, string, int) {
		var stdout, stderr bytes.Buffer
		c := cli{in: bytes.NewReader(fixtureValue(json.Marshal(input))), out: &stdout, err: &stderr}
		code := c.run(args)
		var result publicationDisposition
		if code == 0 {
			fixtureOK(json.Unmarshal(stdout.Bytes(), &result))
		}
		return result, stderr.String(), code
	}
	command := strings.Fields(handoffCommand)[1:3]
	refresh := func(i managedDraftStopInput) (publicationDisposition, string, int) {
		return dispatch(command, map[string]any{
			"original_job": i.OriginalJob, "repair_job": i.RepairJob, "reservation": i.Reservation,
			"claim_sha256": i.Claim, "candidate": i.Candidate, "reason": i.Reason,
			"original_draft_request": i.Draft,
		})
	}
	journalPath := filepath.Join(dir, publicationFile)
	journalBytes := contents(t, journalPath)
	companion := filepath.Join(dir, managedDraftStopSummaryFile)
	decisionPath := filepath.Join(dir, draftDecisionFile)
	decisionBytes := contents(t, decisionPath)
	intent := journal.Effects[1].Intent
	created := journal.Effects[1].Disposition.After.Created
	refsAtCreation := base.observation
	host, repo, _ := strings.Cut(intent.Destination.Repository, "/")
	apiRepo := "/api/v3/repos/" + repo
	apiPR := fmt.Sprintf("%s/pulls/%d", apiRepo, refsAtCreation.Draft.Number)
	pushLog := routeStopSummaryGit(t, intent.Destination, base.endpoint)

	const prefix = "***\n    <div>\n    ## Managed Draft Stop Summary\n\n" +
		"123. Maintainer note\n\n    <details>\n\nHuman examples: `<details>` and `<!--`, with an explicit �.\r\n\r\n"
	const beforeLink = "```text\n## Unresolved review findings\n```\n- - -\nMaintainer prose.\n  <!-- Maintainer note -->\n"
	const afterLink = "\n## Maintainer notes\n\n"
	const suffix = "\n\n ***\n\nHuman edit following it. \t\n"
	const title = "Human-edited title"
	const appendixDrift = "Unexpected appendix bytes.\n"
	const competingProse = "Concurrent human edit.\r\n\r\n"
	link := approvedDraftLink(intent.Destination, intent.SpecCommit, intent.SpecPath)
	humanBody := prefix + strings.Replace(base.body, link+"\n\n", beforeLink+link+afterLink, 1) + suffix
	var bullets []string
	for _, finding := range request.Draft.Findings {
		bullets = append(bullets, "- "+strings.TrimSpace(finding.Summary))
	}
	newRange := "## Managed Draft Stop Summary\n\n" +
		"Automatic repair stopped at the review gate. The published head is unchanged.\n\n" +
		"Verification of the current published head " + prior.Candidate +
		": required checks passed. The complexity, correctness, and test reviews completed with open findings.\n\n" +
		"**Open findings at the current published head**\n\n" + strings.Join(bullets, "\n")
	desired := prefix + request.Draft.Body + "\n\n" + beforeLink + link + afterLink + newRange + suffix
	omit := func(key string) func(map[string]any) {
		return func(fields map[string]any) { delete(fields, key) }
	}

	t.Run("legacy-digest-cannot-grant-refresh", func(t *testing.T) {
		legacy := original
		legacy.Approval.DraftReviewSHA256 = draftReviewHash(legacy.legacyDraftReviewDigest(legacy.Approval.Binding))
		evidence := legacy.draftDecisionEvidence()
		t.Cleanup(func() { write(t, decisionPath, decisionBytes, 0600) })
		fixtureOK(replaceJSON(dir, draftDecisionFile, ".draft-decision-", evidence, true))
		fixtureOK(modernDraftGrant(dir, legacy, draftInitialPush, draftCreate, draftFastForward))
		evidence.Effects = append(evidence.Effects, draftStopSummary)
		fixtureOK(replaceJSON(dir, draftDecisionFile, ".draft-decision-", evidence, true))
		if err := modernDraftGrant(dir, legacy, draftStopSummary); err == nil {
			t.Fatal("legacy review digest accepted the named refresh effect")
		}
	})

	for _, tc := range []struct {
		name              string
		setup             func(*testing.T, *managedDraftStopInput)
		changeBody        func(string) string
		postPR            func(map[string]any)
		wantReason        string
		wantReads         int
		patch             bool
		lostReply         bool
		keepOldBody       bool
		postPRFailure     bool
		postPRBadNumber   bool
		duplicatePR       string
		malformedFirstPR  string
		malformedPostPR   string
		wrongRepository   bool
		wrongAppendix     bool
		preEditDrift      bool
		postEditDrift     bool
		postAppendixDrift bool
		postGitDrift      bool
	}{
		{name: "missing-body-grant", wantReason: "draft", setup: func(t *testing.T, _ *managedDraftStopInput) {
			var evidence draftDecisionEvidence
			fixtureOK(readJobJSON(dir, draftDecisionFile, &evidence))
			evidence.Effects = evidence.Effects[:3]
			fixtureOK(replaceJSON(dir, draftDecisionFile, ".draft-decision-", evidence, true))
			t.Cleanup(func() { write(t, decisionPath, decisionBytes, 0600) })
			fixtureOK(modernDraftGrant(dir, original, draftInitialPush, draftCreate, draftFastForward))
		}},
		{name: "wrong-stop-reason", wantReason: "exact claimed automatic review repair", setup: func(_ *testing.T, input *managedDraftStopInput) {
			input.Reason = "failed_checks"
		}},
		{name: "wrong-sha", wantReason: "linked job differs", setup: func(_ *testing.T, input *managedDraftStopInput) {
			input.Candidate = prior.Candidate
		}},
		{name: "stale-retained-body", wantReason: "does not match the confirmed creation", setup: func(_ *testing.T, input *managedDraftStopInput) {
			input.Draft.Body += " Stale local reconstruction."
		}},
		{name: "uncertain-push", wantReason: "confirmed disposition are missing or contradictory", setup: func(t *testing.T, _ *managedDraftStopInput) {
			changed := publicationJournal{Effects: append([]publicationEffect(nil), journal.Effects...)}
			changed.Effects[0].Disposition = nil
			fixtureOK(replaceJSON(dir, publicationFile, ".publication-", changed, true))
			t.Cleanup(func() { write(t, journalPath, journalBytes, 0600) })
		}},
		{name: "wrong-repository", wantReads: 1, wrongRepository: true, wantReason: "pinned open draft"},
		{name: "wrong-appendix", wantReads: 1, wrongAppendix: true, wantReason: "immutable appendix"},
		{name: "edited-owned-range", wantReads: 1, wantReason: "edited managed section", changeBody: func(body string) string {
			return strings.Replace(body, "Reviewed revision", "Human revision", 1)
		}},
		{name: "indented-human-detail", wantReads: 1, wantReason: "continue the managed findings list", changeBody: func(body string) string {
			return strings.Replace(body, suffix, "\n\n  Human detail."+suffix, 1)
		}},
		{name: "human-list-item", wantReads: 1, wantReason: "continue the managed findings list", changeBody: func(body string) string {
			return strings.Replace(body, suffix, "\n\n- Human finding."+suffix, 1)
		}},
		{name: "fenced-original", wantReads: 1, wantReason: "standalone Markdown", changeBody: func(body string) string {
			sectionStart := draftFindingsHeading + "\n\nReviewed revision"
			return strings.Replace(body, sectionStart, "```bad`info\n```\n\n"+sectionStart, 1) + "\n```"
		}},
		{name: "mixed-heading", wantReads: 1, wantReason: "duplicate or edited managed section", changeBody: func(body string) string {
			return body + "\n### Unresolved Review Findings ##\n"
		}},
		{name: "unexpected-refresh-heading", wantReads: 1, wantReason: "duplicate or edited managed section", changeBody: func(body string) string {
			return body + "\n" + managedDraftStopHeading + "\n"
		}},
		{name: "quoted-formatted-heading", wantReads: 1, wantReason: "standalone Markdown", changeBody: func(body string) string {
			return body + "\n> ## **Managed Draft Stop Summary**\n"
		}},
		{name: "multiline-setext-heading", wantReads: 1, wantReason: "duplicate or edited managed section", changeBody: func(body string) string {
			return body + "\nManaged Draft Stop\nSummary\n---\n"
		}},
		{name: "setext-heading-after-comment", wantReads: 1, wantReason: "duplicate or edited managed section", changeBody: func(body string) string {
			return body + "\n<!-- Maintainer note -->\nManaged Draft Stop Summary\n---\n"
		}},
		{name: "invalid-utf8-before-edit", wantReads: 1, malformedFirstPR: "\xff", wantReason: "invalid UTF-8"},
		{name: "nested-setext-heading", wantReads: 1, wantReason: "standalone Markdown", changeBody: func(body string) string {
			return "1. Notes\n\n    Managed Draft Stop Summary\n    ===\n\n" + body
		}},
		{name: "quote-interrupts-prose", wantReads: 1, wantReason: "standalone Markdown", changeBody: func(body string) string {
			return body + "\nMaintainer note.\n> Managed Draft Stop\n> Summary\n> ---\n"
		}},
		{name: "drift-before-edit", wantReads: 2, preEditDrift: true, wantReason: "pre-edit observation failed: did not observe the exact expected draft body"},
		{name: "lost-response-new-body", wantReads: 3, patch: true, lostReply: true, wantReason: "body PATCH failed"},
		{name: "lost-response-old-body", wantReads: 3, patch: true, lostReply: true, keepOldBody: true, wantReason: "body PATCH failed"},
		{name: "success-then-human-edit", wantReads: 3, patch: true, postEditDrift: true, wantReason: "exact expected draft body"},
		{name: "success-then-wrong-appendix", wantReads: 3, patch: true, postAppendixDrift: true, wantReason: "immutable appendix"},
		{name: "success-stale-body", wantReads: 3, patch: true, keepOldBody: true, wantReason: "exact expected draft body"},
		{name: "success-unreadable-pr", wantReads: 3, patch: true, postPRFailure: true, wantReason: "HTTP 503"},
		{name: "success-wrong-typed-pr", wantReads: 3, patch: true, postPRBadNumber: true, wantReason: "cannot unmarshal string"},
		{name: "success-duplicate-pr-identity", wantReads: 3, patch: true, duplicatePR: `"node_id":"foreign"`, wantReason: "duplicate JSON key"},
		{name: "success-duplicate-pr-body", wantReads: 3, patch: true, duplicatePR: `"BODY":"contradictory body"`, wantReason: "duplicate JSON key"},
		{name: "success-conflicting-unicode-state", wantReads: 3, patch: true, duplicatePR: `"ſtate":"closed"`, wantReason: "duplicate JSON key"},
		{name: "success-unpaired-surrogate", wantReads: 3, patch: true, malformedPostPR: `\uD800`, wantReason: "unpaired UTF-16 surrogate"},
		{name: "success-missing-body", wantReads: 3, patch: true, postPR: omit("body"), wantReason: "missing its body"},
		{name: "success-null-body", wantReads: 3, patch: true, postPR: func(pr map[string]any) { pr["body"] = nil }, wantReason: "missing its body"},
		{name: "success-missing-title", wantReads: 3, patch: true, postPR: omit("title"), wantReason: "required PR metadata"},
		{name: "success-missing-creator", wantReads: 3, patch: true, postPR: omit("user"), wantReason: "required PR metadata"},
		{name: "success-missing-time", wantReads: 3, patch: true, postPR: omit("created_at"), wantReason: "required PR metadata"},
		{name: "success-changed-title", wantReads: 3, patch: true, postPR: func(pr map[string]any) { pr["title"] = "Concurrent title" }, wantReason: "title changed"},
		{name: "success-changed-identity", wantReads: 3, patch: true, postPR: func(pr map[string]any) { pr["node_id"] = "foreign" }, wantReason: "pinned open draft"},
		{name: "success-pr-git-disagreement", wantReads: 3, patch: true, postPR: func(pr map[string]any) {
			head := pr["head"].(publicationPullSide)
			head.SHA = original.BaseID
			pr["head"] = head
		}, wantReason: "pinned open draft"},
		{name: "success-real-git-drift", wantReads: 3, patch: true, postGitDrift: true, wantReason: "pinned open draft"},
		{name: "human-prose-preserved", wantReads: 3, patch: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(func() {
				if contents(t, journalPath) != journalBytes ||
					strings.TrimSpace(git(t, base.endpoint, "rev-parse", original.branchRef())) != prior.Candidate ||
					strings.TrimSpace(git(t, base.endpoint, "rev-parse", original.DraftIntent.BaseRef)) != original.BaseID {
					t.Fatal("summary changed the original journal or published Git refs")
				}
				assertAbsent(t, pushLog)
			})
			t.Cleanup(func() {
				if err := os.Remove(companion); err != nil && !errors.Is(err, os.ErrNotExist) {
					t.Fatal(err)
				}
			})
			input, body := request, humanBody
			if tc.setup != nil {
				tc.setup(t, &input)
			}
			if tc.changeBody != nil {
				body = tc.changeBody(body)
			}
			startingBody := body
			if tc.postGitDrift {
				t.Cleanup(func() { git(t, base.endpoint, "update-ref", original.branchRef(), prior.Candidate) })
			}
			var pendingPatch managedDraftStopRecord
			reads, patches := 0, 0
			routeStopSummaryAPI(t, host, func(w http.ResponseWriter, r *http.Request) {
				if r.Host != host || r.Header.Get("Authorization") != "Bearer fixture-publication" ||
					r.Header.Get("Accept") != "application/vnd.github+json" {
					t.Errorf("unexpected publication request headers for %s %s", r.Method, r.URL)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				encode := func(v any) {
					if err := json.NewEncoder(w).Encode(v); err != nil {
						t.Errorf("encode publication response: %v", err)
					}
				}
				o := refsAtCreation
				switch {
				case r.Method == http.MethodGet && r.URL.RequestURI() == apiRepo:
					reads++
					if tc.preEditDrift && reads == 2 || tc.postEditDrift && reads == 3 {
						body = competingProse + body
					}
					if tc.postGitDrift && patches == 1 && reads == 3 {
						remote := planningGit{dir: base.endpoint, bare: true}
						_, err := remote.input("", nil, "update-ref", original.branchRef(), original.BaseID, prior.Candidate)
						if err != nil {
							t.Errorf("change only the disposable Git topic ref: %v", err)
							w.WriteHeader(http.StatusInternalServerError)
							return
						}
					}
					if tc.wrongRepository {
						o.Draft.RepositoryID++
					}
					repository := map[string]any{"id": o.Draft.RepositoryID, "full_name": repo,
						"default_branch": strings.TrimPrefix(o.DefaultRef, "refs/heads/")}
					if patches != 0 && tc.postPRFailure {
						repository["id"], repository["full_name"], repository["default_branch"] = o.Draft.RepositoryID+1, repo+"-renamed", "changed-default"
					}
					encode(repository)
				case r.Method == http.MethodGet && r.URL.RequestURI() == apiPR:
					pr := map[string]any{"number": o.Draft.Number, "node_id": o.Draft.NodeID, "html_url": o.Draft.URL,
						"state": o.State, "draft": o.IsDraft, "title": title, "created_at": created,
						"user": map[string]string{"login": intent.Create.Creator}, "body": body}
					var baseSide, headSide publicationPullSide
					baseSide.Ref, baseSide.SHA = strings.TrimPrefix(o.BaseRef, "refs/heads/"), o.Base
					headSide.Ref, headSide.SHA = strings.TrimPrefix(o.TopicRef, "refs/heads/"), o.Topic
					baseSide.Repo.ID, baseSide.Repo.FullName = o.BaseRepositoryID, repo
					headSide.Repo.ID, headSide.Repo.FullName = o.TopicRepositoryID, repo
					pr["base"], pr["head"] = baseSide, headSide
					malformed := tc.malformedFirstPR
					if patches != 0 {
						malformed = tc.malformedPostPR
					}
					if malformed != "" {
						data := fixtureValue(json.Marshal(pr))
						fmt.Fprint(w, strings.Replace(string(data), "�", malformed, 1))
						return
					}
					if patches != 0 {
						if tc.postPRFailure {
							w.WriteHeader(http.StatusServiceUnavailable)
							return
						}
						if tc.duplicatePR != "" {
							data := fixtureValue(json.Marshal(pr))
							fmt.Fprint(w, "{"+tc.duplicatePR+","+string(data[1:]))
							return
						}
						if tc.postPRBadNumber {
							pr["number"], pr["node_id"] = "bad", "rejected-pr"
						}
						if tc.postPR != nil {
							tc.postPR(pr)
						}
					}
					encode(pr)
				case r.Method == http.MethodGet && r.URL.Path == apiRepo+"/contents/"+intent.SpecPath &&
					r.URL.RawQuery == "ref="+intent.SpecCommit:
					content := spec
					if tc.wrongAppendix || tc.postAppendixDrift && patches != 0 {
						content += appendixDrift
					}
					encode(map[string]string{"sha": strings.Fields(intent.SpecEntry)[2],
						"type": "file", "encoding": "base64", "content": base64.StdEncoding.EncodeToString([]byte(content))})
				case r.Method == http.MethodPatch && r.URL.RequestURI() == apiPR:
					patches++
					var fields map[string]string
					if err := json.NewDecoder(r.Body).Decode(&fields); err != nil || len(fields) != 1 ||
						fields["body"] != desired || r.Header.Get("Content-Type") != "application/json" {
						t.Errorf("expected exact body-only PATCH, got %q (%v)", fields["body"], err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					var pending managedDraftStopRecord
					if err := readJobJSON(dir, managedDraftStopSummaryFile, &pending); err != nil ||
						pending.Disposition != nil || pending.FailedObservation != nil || pending.Intent.Before.BodySHA256 != digestBytes([]byte(startingBody)) ||
						pending.Intent.DesiredSHA256 != digestBytes([]byte(desired)) {
						t.Errorf("PATCH lacked a durable pending intent: %+v, %v", pending, err)
					}
					pendingPatch = pending
					if !tc.keepOldBody {
						body = fields["body"]
					}
					if tc.lostReply {
						conn, _, err := w.(http.Hijacker).Hijack()
						if err != nil {
							t.Errorf("drop PATCH response: %v", err)
							return
						}
						conn.Close()
						return
					}
					encode(map[string]string{"body": body})
				default:
					t.Errorf("unexpected publication request %s %s", r.Method, r.URL)
					w.WriteHeader(http.StatusBadRequest)
				}
			})

			got, diag, code := refresh(input)
			wantPatches := 0
			if tc.patch {
				wantPatches = 1
			}
			if (code == 0) != (tc.wantReason == "") || reads != tc.wantReads || patches != wantPatches ||
				tc.wantReason != "" && (!strings.Contains(diag, managedDraftStopSummaryName) || !strings.Contains(diag, tc.wantReason)) {
				t.Fatalf("unexpected summary result: %+v, reads %d and patches %d, exit %d, %s", got, reads, patches, code, diag)
			}
			wantBody := startingBody
			if tc.patch && !tc.keepOldBody {
				wantBody = desired
			}
			if tc.preEditDrift || tc.postEditDrift {
				wantBody = competingProse + wantBody
			}
			if body != wantBody {
				t.Fatalf("unexpected body bytes: %q, want %q", body, wantBody)
			}
			if !tc.patch && !tc.preEditDrift {
				assertAbsent(t, companion)
				return
			}
			var recorded managedDraftStopRecord
			fixtureOK(readJobJSON(dir, managedDraftStopSummaryFile, &recorded))
			d := recorded.Disposition
			if d == nil || d.IntentSHA256 != continuationDigest(recorded.Intent) {
				t.Fatal("disposition did not bind the durable intent")
			}
			if tc.wantReason != "" {
				stage := "post-edit observation failed"
				if tc.preEditDrift {
					stage = "pre-edit observation failed"
				}
				wantAfter := recorded.Intent.Before
				if tc.lostReply && !tc.keepOldBody {
					stage = "body PATCH failed"
					wantAfter.BodySHA256 = digestBytes([]byte(desired))
				}
				if d.Outcome != "unresolved" || !strings.Contains(d.Reason, stage) || !strings.Contains(d.Reason, tc.wantReason) ||
					!reflect.DeepEqual(d.After, wantAfter) {
					t.Fatalf("uncertain effect did not preserve its reason and last verified state: %+v", d)
				}
				repositoryOnly := tc.postPRFailure || tc.postPRBadNumber || tc.duplicatePR != "" || tc.malformedPostPR != ""
				if stage != "body PATCH failed" {
					wantDigest := digestBytes([]byte(wantBody))
					if repositoryOnly || tc.name == "success-missing-body" || tc.name == "success-null-body" {
						wantDigest = ""
					}
					if recorded.FailedObservation == nil || recorded.FailedObservation.BodySHA256 != wantDigest {
						t.Fatalf("incorrect evidence for the failed observation: %+v", recorded.FailedObservation)
					}
				}
				if repositoryOnly {
					wantRefs := continuationObservation{Draft: continuationDraft{RepositoryID: refsAtCreation.Draft.RepositoryID},
						Repository: host + "/" + repo, DefaultRef: refsAtCreation.DefaultRef}
					if tc.postPRFailure {
						wantRefs.Draft.RepositoryID++
						wantRefs.Repository += "-renamed"
						wantRefs.DefaultRef = "refs/heads/changed-default"
					}
					if !reflect.DeepEqual(recorded.FailedObservation, &publicationObservation{Refs: wantRefs}) {
						t.Fatalf("did not preserve only the decoded repository facts: %+v", recorded.FailedObservation)
					}
				}
				if tc.postAppendixDrift && recorded.FailedObservation.AppendixSHA256 != digestBytes([]byte(spec+appendixDrift)) {
					t.Fatalf("lost the observed appendix digest: %+v", recorded.FailedObservation)
				}
				if tc.postGitDrift {
					wantFailed := recorded.Intent.Before
					wantFailed.Refs.GitTopic = original.BaseID
					wantFailed.BodySHA256 = digestBytes([]byte(desired))
					if !reflect.DeepEqual(recorded.FailedObservation, &wantFailed) ||
						recorded.Intent.Before.Refs.GitTopic != prior.Candidate || recorded.Intent.Before.Refs.Topic != prior.Candidate {
						t.Fatalf("did not record fresh divergent Git and pinned PR observations: %+v", recorded)
					}
				}
				if _, retry, exit := refresh(input); exit == 0 || !strings.Contains(retry, "reconciliation") ||
					reads != tc.wantReads || patches != wantPatches || body != wantBody {
					t.Fatalf("uncertain edit was replayed or read outside reconciliation: %s", retry)
				}
				if tc.name == "success-missing-title" {
					inspection := continuationInspection{OriginalJob: original.JobID, NewJob: p.JobID, Old: prior.Candidate, New: out.Candidate}
					if _, diag, code := dispatch([]string{"job", "update-reviewed-draft"}, inspection); code == 0 ||
						!strings.Contains(diag, managedDraftStopSummaryFile) || reads != tc.wantReads {
						t.Fatalf("unresolved summary failed to fence continuation publication: %s", diag)
					}
					fixtureOK(replaceJSON(dir, managedDraftStopSummaryFile, ".publication-", pendingPatch, true))
					if _, diag, code := refresh(input); code == 0 || !strings.Contains(diag, "reconciliation") || reads != tc.wantReads {
						t.Fatalf("interrupted intent failed to fence replay: %s", diag)
					}
				}
				return
			}
			if got.Outcome != "confirmed" || !reflect.DeepEqual(*d, got) || d.After.BodySHA256 != digestBytes([]byte(desired)) ||
				d.After.Title != title || recorded.FailedObservation != nil {
				t.Fatalf("durable summary disposition differs from the confirmed edit: %+v", d)
			}
			body += "\nLater human prose.\r\n"
			updated := body
			second, diag, code := refresh(input)
			if code != 0 || second.Outcome != "no_op" || patches != 1 || body != updated ||
				second.After.BodySHA256 != digestBytes([]byte(updated)) {
				t.Fatalf("confirmed refresh failed its no-op: %+v, %s", second, diag)
			}
			for _, changed := range []string{
				strings.Replace(updated, newRange, newRange+"\n\n  Human detail.", 1),
				strings.Replace(updated, newRange, newRange+"\n\n- Human finding.", 1),
				updated + "\n<h2>Unresolved review findings</h2>\n",
				updated + "\n> ## **Unresolved review findings**\n",
				updated + "\nUnresolved review\nfindings\n---\n",
				updated + "\n<!-- Maintainer note -->\nUnresolved review findings\n---\n",
				updated + "\n1. Notes\n\n    Unresolved review findings\n    ===\n",
				updated + "\nMaintainer note.\n> Unresolved review\n> findings\n> ---\n",
				strings.Replace(updated, newRange, "```\n\n"+newRange+"\n\n```", 1),
				strings.Replace(updated, link, "    <div>\n\n```\n</div>\n\n"+link+"\n\n```\n", 1),
				strings.Replace(updated, managedDraftStopMessage, "Changed managed text.", 1),
			} {
				body = changed
				if _, diag, code := refresh(input); code == 0 || patches != 1 || body != changed {
					t.Fatalf("changed confirmed body was accepted or overwritten: %s", diag)
				}
			}
		})
	}
}
