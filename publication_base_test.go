package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Advance a bare fixture ref without checking out or importing the candidate.
func advanceFixtureBase(t *testing.T, dir, ref, path string) string {
	t.Helper()
	g := planningGit{dir: dir, bare: true, index: filepath.Join(t.TempDir(), "index")}
	parent := strings.TrimSpace(fixtureValue(g.output("rev-parse", ref)))
	fixtureValue(g.output("read-tree", parent))
	blob := strings.TrimSpace(fixtureValue(g.input("advance from "+parent+"\n", nil, "hash-object", "-w", "--stdin")))
	fixtureValue(g.output("update-index", "--add", "--cacheinfo", "100644", blob, path))
	tree := strings.TrimSpace(fixtureValue(g.output("write-tree")))
	identity := planningIdentity{"Base", "base@fixture.invalid", "Base", "base@fixture.invalid"}
	oid := strings.TrimSpace(fixtureValue(g.input("advance base\n", identity.environment(), "commit-tree", tree, "-p", parent)))
	fixtureValue(g.output("update-ref", ref, oid, parent))
	return oid
}

func (r *fixtureContinuationRemote) advance(t *testing.T, path string) string {
	t.Helper()
	r.observation.Base = advanceFixtureBase(t, r.endpoint, r.observation.BaseRef, path)
	return r.observation.Base
}

func (r *fixtureContinuationRemote) resetBase(t *testing.T, oid string) {
	t.Helper()
	git(t, r.endpoint, "update-ref", r.observation.BaseRef, oid)
	r.observation.Base = oid
}

type movingDraftRemote struct {
	*fixtureContinuationRemote
	initial   func(*publicationObservation)
	response  func(*publicationPull) error
	fetched   func()
	pushError error
}

func (r *movingDraftRemote) observeInitial(ctx context.Context, i publicationIntent) (publicationObservation, error) {
	o, err := r.fixtureContinuationRemote.observeInitial(ctx, i)
	if r.initial != nil {
		r.initial(&o)
	}
	return o, err
}

func (r *movingDraftRemote) create(ctx context.Context, i publicationIntent, body string) (publicationPull, error) {
	p, err := r.fixtureContinuationRemote.create(ctx, i, body)
	if r.response != nil {
		err = errors.Join(err, r.response(&p))
	}
	return p, err
}

func (r *movingDraftRemote) fetchBase(ctx context.Context, g planningGit, d draftIntent) error {
	err := r.fixtureContinuationRemote.fetchBase(ctx, g, d)
	if r.fetched != nil {
		r.fetched()
	}
	return err
}

func (r *movingDraftRemote) push(ctx context.Context, d draftIntent, g planningGit, old, next string) error {
	return errors.Join(r.fixtureContinuationRemote.push(ctx, d, g, old, next), r.pushError)
}

func TestManagedDraftForwardBase(t *testing.T) {
	t.Run("sha256 scratch", func(t *testing.T) {
		f := newLeadDeliveryFixture(t, true)
		d := draftIntent{BaseRef: "refs/heads/main", PushEndpoint: f.remote, Transport: "file"}
		live := advanceFixtureBase(t, f.remote, d.BaseRef, "independent.txt")
		ctx := t.Context()
		fixtureOK(withBaseObjects(ctx, planningGit{dir: f.store, bare: true}, hostContinuationRemote{}, d, live, func(dir string) error {
			tree, err := cleanForwardBase(ctx, dir, f.oid["B"], f.oid["B"], live, f.oid["C"])
			if err == nil && len(tree) != 64 {
				t.Fatal("wrong result object format")
			}
			return err
		}))
	})
	origin := runContinuationOrigin(t, t, "", fixtureSpec, "")
	p, out := origin.plan, origin.out
	delivery := fixtureValue(collectJob(t.Context(), p.JobID, collectOptions{}))
	store, dir := delivery.DeliveryGitDir, p.directory()
	refs := func(dir string) string { return git(t, dir, "for-each-ref", "--format=%(objectname) %(refname)") }
	source, local := refs(origin.f.root), refs(store)
	saved := map[string]string{}
	for _, file := range []string{filepath.Join(dir, handoffFile), filepath.Join(dir, draftDecisionFile), filepath.Join(store, continuationCollectionFile), filepath.Join(store, "config"), filepath.Join(dir, "execution.json")} {
		saved[file] = contents(t, file)
	}
	for _, tc := range []struct {
		name            string
		pushes, creates int
		outcome         string
	}{
		{"six commits", 1, 1, "confirmed"},
		{"moving", 1, 1, "confirmed"},
		{"equality", 1, 1, "confirmed"},
		{"missing", 0, 0, ""},
		{"malformed", 0, 0, ""},
		{"unrelated", 0, 0, ""},
		{"conflict", 0, 0, ""},
		{"repository", 0, 0, ""},
		{"default", 0, 0, ""},
		{"malformed default", 0, 0, ""},
		{"ref", 0, 0, ""},
		{"existing topic", 0, 0, ""},
		{"existing PR", 0, 0, ""},
		{"candidate", 0, 0, ""},
		{"fetch mismatch", 0, 0, ""},
		{"during acquisition", 0, 0, ""},
		{"lease", 1, 0, "unresolved"},
		{"uncertain push", 1, 0, "unresolved"},
		{"rollback", 1, 0, "unresolved"},
		{"duplicate", 1, 0, "confirmed"},
		{"pre-create conflict", 1, 0, "confirmed"},
		{"confirmation conflict", 1, 1, "unresolved"},
		{"default changed", 1, 0, "confirmed"},
		{"uncertain create", 1, 1, "unresolved"},
		{"missing identity", 1, 1, "unresolved"},
		{"wrong response", 1, 1, "unresolved"},
		{"disagreement", 1, 1, "unresolved"},
		{"changed body", 1, 1, "unresolved"},
		{"changed appendix", 1, 1, "unresolved"},
		{"wrong intermediate", 1, 1, "unresolved"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, input := initialDraftFixture(t, origin.f, p, out, store)
			r := &movingDraftRemote{fixtureContinuationRemote: raw}
			path := filepath.Join(dir, publicationFile)
			t.Cleanup(func() {
				if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
			})
			step := func() string { return r.advance(t, "base-only.txt") }
			initial, post, before, response := p.BaseID, "", "", ""
			switch tc.name {
			case "six commits":
				for range 6 {
					initial = step()
				}
				if _, err := (planningGit{dir: store}).output("cat-file", "-e", initial); err == nil {
					t.Fatal("base already installed")
				}
			case "moving":
				initial = step()
				r.beforePush = func(planningGit) { post = step() }
				r.initial = func(*publicationObservation) {
					if r.probes == 4 {
						before = step()
					}
				}
				r.response = func(p *publicationPull) error { response = step(); p.Base.SHA = response; step(); return nil }
			case "candidate":
				input.Candidate = p.CommitID
			case "missing":
				git(t, r.endpoint, "update-ref", "-d", p.DraftIntent.BaseRef)
			case "malformed":
				r.initial = func(o *publicationObservation) { o.Refs.GitBase = "123" }
			case "repository":
				r.observation.Repository += "x"
			case "default":
				r.observation.DefaultRef = p.branchRef()
			case "malformed default":
				r.observation.DefaultRef = "refs/heads/bad name"
			case "ref":
				r.observation.BaseRef = "refs/heads/other"
			case "existing PR":
				r.created = true
			case "existing topic":
				git(t, r.endpoint, "update-ref", p.branchRef(), p.CommitID)
			case "unrelated":
				g := planningGit{dir: r.endpoint}
				tree := strings.TrimSpace(fixtureValue(g.output("rev-parse", p.BaseID+"^{tree}")))
				r.resetBase(t, strings.TrimSpace(fixtureValue(g.input("unrelated", p.GitIdentity.environment(), "commit-tree", tree))))
			case "conflict":
				r.advance(t, p.SpecPath)
			case "fetch mismatch":
				step()
				r.initial = func(*publicationObservation) { step() }
			case "during acquisition":
				step()
				r.fetched = func() { step() }
			case "lease":
				r.beforePush = func(g planningGit) { fixtureValue(g.output("update-ref", p.branchRef(), p.CommitID)) }
			case "uncertain push":
				r.pushError = errors.New("lost push response")
			case "rollback":
				old := step()
				step()
				r.beforePush = func(planningGit) { r.resetBase(t, old) }
			case "pre-create conflict":
				r.initial = func(*publicationObservation) {
					if r.probes == 2 {
						r.advance(t, p.SpecPath)
					}
				}
			case "confirmation conflict":
				r.response = func(*publicationPull) error { r.advance(t, p.SpecPath); return nil }
			case "duplicate":
				r.initial = func(o *publicationObservation) {
					if r.probes == 3 {
						o.MatchingPRs = new(1)
					}
				}
			case "default changed":
				r.initial = func(o *publicationObservation) {
					if r.probes == 3 {
						o.Refs.DefaultRef = "refs/heads/other"
					}
				}
			case "disagreement":
				initial = step()
				r.drift = func(o *publicationObservation) { o.Refs.Base = p.BaseID }
			case "changed body":
				step()
				r.drift = func(o *publicationObservation) { o.BodySHA256 = "" }
			case "changed appendix":
				step()
				r.drift = func(o *publicationObservation) { o.AppendixSHA256 = "" }
			case "missing identity":
				r.response = func(p *publicationPull) error { p.NodeID = ""; return nil }
			case "wrong response":
				r.response = func(p *publicationPull) error { p.Head.Ref = "other"; return nil }
			case "wrong intermediate":
				step()
				r.response = func(pr *publicationPull) error { pr.Base.SHA = p.BaseID; step(); return nil }
			case "uncertain create":
				r.response = func(*publicationPull) error { return errors.New("timeout") }
			}
			got, err := openManagedDraft(t.Context(), p.JobID, input, r)
			success := tc.creates == 1 && tc.outcome == "confirmed"
			if (err == nil) != success || r.pushes != tc.pushes || r.creationCount != tc.creates {
				t.Fatalf("pushes %d creates %d err %v", r.pushes, r.creationCount, err)
			}
			if tc.pushes == 0 {
				assertAbsent(t, path)
				if tc.name == "candidate" && r.probes != 0 {
					t.Fatal("invalid local evidence contacted remote")
				}
				return
			}
			if r.oldValues[0] != "" {
				t.Fatal("missing absence lease")
			}
			head := strings.TrimSpace(git(t, r.endpoint, "rev-parse", p.branchRef()))
			if tc.name == "lease" && head != p.CommitID || tc.name != "lease" && head != out.Candidate {
				t.Fatal("wrong remote topic")
			}
			var j publicationJournal
			fixtureOK(readJobJSON(dir, publicationFile, &j))
			if len(j.Effects) != tc.pushes+tc.creates || j.Effects[len(j.Effects)-1].Disposition.Outcome != tc.outcome {
				t.Fatalf("unexpected journal %+v", j)
			}
			if tc.name == "disagreement" {
				push, create := j.Effects[0], j.Effects[1]
				after := create.Disposition.After
				if push.Disposition.Outcome != "confirmed" || create.Intent.Kind != "create" || after.Proof != nil ||
					after.Refs.Base != p.BaseID || after.Refs.GitBase != initial ||
					!strings.Contains(create.Disposition.Reason, "Git and GitHub must agree") {
					t.Fatalf("base disagreement did not fence the creation disposition: %+v", create.Disposition)
				}
			}
			probes := r.probes
			if _, err := openManagedDraft(t.Context(), p.JobID, input, r); err == nil || r.probes != probes || r.pushes != 1 || r.creationCount != tc.creates {
				t.Fatal("repeated a publication")
			}
			if !success {
				return
			}
			_, _, _, err = readOriginalDraft(dir, p, out.Candidate)
			fixtureOK(err)
			if got.After.Refs.Base != r.observation.Base || got.After.Refs.GitTopic != out.Candidate || got.After.Title != input.Title || r.body != fixtureValue(input.inspectedBody(t.Context(), p, out, store)) || got.After.AppendixSHA256 != p.Approval.Binding.SHA256 || r.probes != probes {
				t.Fatal("draft binding changed")
			}
			push, create := j.Effects[0], j.Effects[1]
			if push.Intent.Base != p.BaseID || create.Intent.Base != p.BaseID || push.Intent.Before.Refs.GitBase != initial || push.Disposition.Outcome != "confirmed" {
				t.Fatal("lost tested or initial base")
			}
			if tc.name == "moving" && (push.Disposition.After.Refs.GitBase != post || create.Intent.Before.Refs.GitBase != before || got.After.Proof.Response != response || got.After.Proof.ResponseTree == "") {
				t.Fatal("missing intermediate proof")
			}
			if tc.name == "equality" {
				if strings.Contains(contents(t, path), "base_proof") {
					t.Fatal("historical wire changed")
				}
				// An ordinary historical pair pinned the default only across
				// the boundary from the confirmed push to the create intent.
				push.Intent.Before.Refs.DefaultRef = "refs/heads/old-default"
				push.Disposition.IntentSHA256 = continuationDigest(push.Intent)
				create.Disposition.After.Refs.DefaultRef = "refs/heads/new-default"
				j.Effects[0], j.Effects[1] = push, create
				if _, _, _, err := j.confirmedPair(p, out.Candidate, ""); err != nil {
					t.Fatalf("historical equality pair rejected: %v", err)
				}
			}
			if tc.name == "six commits" {
				var contradictory publicationJournal
				fixtureOK(readJobJSON(dir, publicationFile, &contradictory))
				e := &contradictory.Effects[1]
				e.Intent.Before.Proof.Previous = p.BaseID
				e.Intent.Before.Proof.Digest = e.Intent.baseDigest(e.Intent.Before)
				e.Disposition.IntentSHA256 = continuationDigest(e.Intent)
				fixtureOK(contradictory.Effects[0].verify())
				fixtureOK(e.verify())
				if _, _, _, err := contradictory.confirmedPair(p, out.Candidate, ""); err == nil {
					t.Fatal("accepted broken link between individually valid effects")
				}
				for _, change := range []func(*publicationJournal){
					func(j *publicationJournal) { j.Effects[1].Disposition.After.Proof = nil },
					func(j *publicationJournal) { j.Effects[1].Disposition.After.Proof.Tree = p.BaseID },
					func(j *publicationJournal) { j.Effects[1].Intent.Before.Proof.Previous = p.BaseID },
					func(j *publicationJournal) {
						for n := range j.Effects {
							e := &j.Effects[n]
							e.Intent.Before.Proof = nil
							e.Disposition.After.Proof = nil
							e.Disposition.IntentSHA256 = continuationDigest(e.Intent)
						}
					},
				} {
					var bad publicationJournal
					fixtureOK(readJobJSON(dir, publicationFile, &bad))
					change(&bad)
					if _, _, _, err := bad.confirmedPair(p, out.Candidate, ""); err == nil {
						t.Fatal("accepted corrupt forward journal")
					}
				}
			}
			if refs(origin.f.root) != source || refs(store) != local {
				t.Fatal("delivery or source refs changed")
			}
			for file, original := range saved {
				if contents(t, file) != original {
					t.Fatalf("%s changed", file)
				}
			}
		})
	}
}

func testForwardCleanup(t *testing.T, f fixture, p approvedPlan, out jobOutcome, store string, input draftPublicationInput, log, rawTranscript string) {
	var transcript map[string][]leadTranscriptEvent
	fixtureOK(decodeJobJSON([]byte(rawTranscript), &transcript))
	for _, scenario := range []string{"clean", "conflict", "rewind", "after conflict", "after rewind", "after disagreement", "uncertain"} {
		t.Run(scenario, func(t *testing.T) {
			raw, _ := initialDraftFixture(t, f, p, out, store)
			r := &movingDraftRemote{fixtureContinuationRemote: raw}
			t.Setenv("WRANGLR_TEST_PRIVATE_DRAFT_ENDPOINT", r.endpoint)
			t.Setenv("WRANGLR_TEST_PRIVATE_DRAFT_BASE", p.DraftIntent.BaseRef)
			dir, ctx := p.directory(), t.Context()
			t.Cleanup(func() {
				for _, path := range []string{publicationFile, repairedRequestFile} {
					fixtureOK(os.Remove(filepath.Join(dir, path)))
				}
				git(t, store, "update-ref", p.branchRef(), out.Candidate)
				checkLocalRemoteTripwire(t, scenario, log)
			})
			next := func() string { return r.advance(t, "other.txt") }
			opened := next()
			created := fixtureValue(openManagedDraft(ctx, p.JobID, input, r))
			if created.After.Refs.Base != opened {
				t.Fatal("wrong creation base")
			}
			pre := next()
			var confirmed string
			switch scenario {
			case "conflict":
				r.advance(t, "application.txt")
			case "rewind":
				r.resetBase(t, p.BaseID)
			case "uncertain":
				r.pushError = errors.New("lost response")
			}
			r.beforePush = func(planningGit) {
				switch scenario {
				case "after conflict":
					r.advance(t, "application.txt")
				case "after rewind":
					r.resetBase(t, opened)
				case "after disagreement":
					next()
					r.observation.Base = pre
				default:
					confirmed = next()
				}
			}
			result, err := finalizeManagedDraft(ctx, p.JobID, r)
			history := func() publicationJournal {
				var j publicationJournal
				fixtureOK(readJobJSON(dir, publicationFile, &j))
				fixtureOK(j.verifyCleanupRecord())
				return j
			}
			j := history()
			if j.Effects[1].Disposition.After.Refs.GitBase != opened || j.Effects[0].Intent.Base != p.BaseID {
				t.Fatal("historical base changed")
			}
			if scenario == "conflict" || scenario == "rewind" {
				if err == nil || len(j.Effects) != 2 || r.pushes != 1 {
					t.Fatal("invalid advance reached cleanup push")
				}
				return
			}
			if r.pushes != 2 || r.oldValues[1] != out.Candidate || len(j.Effects) != 3 || j.Effects[2].Intent.Before.Proof.Tip != result.Final || j.Effects[2].Intent.Before.Proof.Previous != opened || j.Effects[2].Intent.Before.Refs.GitBase != pre {
				t.Fatal("wrong cleanup intent or lease")
			}
			if scenario != "clean" {
				if err == nil || result.Effect.Outcome != "unresolved" {
					t.Fatal("unverified cleanup confirmed")
				}
				if _, err := finalizeDraft(ctx, p.JobID, r, true); err == nil {
					t.Fatal("handoff after unresolved effect")
				}
				if scenario != "uncertain" {
					return
				}
				r.resetBase(t, pre)
				var tampered publicationJournal
				fixtureOK(readJobJSON(dir, publicationFile, &tampered))
				d := tampered.Effects[2].Disposition
				d.After.Proof = nil
				d.CleanupReadSHA256 = d.cleanupReadDigest()
				writeJobRecord(t, dir, publicationFile, tampered)
				probes := r.probes
				if _, err := finalizeManagedDraft(ctx, p.JobID, r); err == nil || r.probes != probes || r.pushes != 2 {
					t.Fatalf("a removed proof reached reconciliation: %v", err)
				}
				writeJobRecord(t, dir, publicationFile, j)
				if _, err := finalizeManagedDraft(ctx, p.JobID, r); err == nil {
					t.Fatal("reconciled behind verified observation")
				}
				r.resetBase(t, confirmed)
				confirmed = next()
				result, err = finalizeManagedDraft(ctx, p.JobID, r)
				if continuationDigest(j.Effects) != continuationDigest(history().Effects) {
					t.Fatal("replaced original intent or disposition")
				}
			}
			fixtureOK(err)
			if result.Base != confirmed || result.Effect.After.Refs.Base != confirmed || result.Effect.After.Proof.Tip != result.Final || result.Effect.Outcome != "confirmed" {
				t.Fatal("wrong cleanup receipt")
			}
			snap := history()
			runHandoff := func(base, disposition string, failed bool) bool {
				g := planningGit{dir: r.endpoint, bare: true}
				merge := strings.TrimSpace(fixtureValue(g.input("CI checkout", p.GitIdentity.environment(), "commit-tree", result.Final+"^{tree}", "-p", base, "-p", result.Final)))
				sim := rawCIFixture(t, ciDelivery{
					Destination: *p.DraftIntent, Store: store, PR: result.Draft, Draft: new(true),
					Original: p.BaseID, Base: base, Head: result.Final,
				}, merge)
				if failed {
					sim.fail(4)
				}
				o := result.Effect.After
				o.Refs.Base, o.Refs.GitBase, o.Proof = base, base, nil
				h := draftHandoff{Policy: sim.Policy, Initial: result, Observation: o, Appendix: result.Appendix, Source: result.Final, Disposition: disposition}
				var output, diag strings.Builder
				command := cli{ciReads: &sim.ciReads, in: strings.NewReader(string(fixtureValue(json.Marshal(h)))), out: &output, err: &diag, finalRemote: r}
				code := command.run([]string{"job", "verify-managed-draft-handoff", p.JobID})
				var decision struct{ Eligible bool }
				fixtureOK(json.Unmarshal([]byte(output.String()), &decision))
				if decision.Eligible != (code == 0) {
					t.Fatal("handoff result differs from exit status")
				}
				if decision.Eligible || failed {
					var ci ciResult
					fixtureOK(json.NewDecoder(strings.NewReader(diag.String())).Decode(&ci))
					if ci.OriginalBase != p.BaseID || ci.AcceptedBase != base || ci.Source != result.Final ||
						(failed && ci.Disposition != "failed") || (!failed && ci.Disposition != "green") {
						t.Fatalf("unexpected observer binding or outcome: %s %s %s", ci.OriginalBase, ci.AcceptedBase, ci.Disposition)
					}
				}
				return decision.Eligible
			}
			handoff := func(base, disposition string) bool {
				return runHandoff(base, disposition, false)
			}
			if scenario == "clean" {
				pr := leadTranscriptPR{Number: int(result.Draft.Number), BaseRef: p.DraftIntent.BaseRef, HeadRef: p.branchRef()}
				checkForwardRuns(t, *transcript["final head"][0].CI, r.endpoint, map[string]string{"B": p.BaseID, "T_open": opened, "T": confirmed, "F": result.Final}, pr, int(result.Draft.RepositoryID), func(_ string, state string) bool { return handoff(confirmed, state) })
			} else if !handoff(confirmed, "passed") {
				t.Fatal("confirmed base rejected")
			}
			live := next()
			if live == confirmed || confirmed == p.BaseID || live == p.BaseID {
				t.Fatal("expected distinct original, cleanup and live bases")
			}
			if runHandoff(live, "passed", true) {
				t.Fatal("legacy disposition overrode failed CI")
			}
			if handoff(confirmed, "passed") || handoff(live, "pending") || !handoff(live, "") {
				t.Fatal("handoff ignored current base or pending status")
			}
			if got := fixtureValue(finalizeManagedDraft(ctx, p.JobID, r)); continuationDigest(got) != continuationDigest(result) {
				t.Fatal("live observation changed original result")
			}
			if scenario == "clean" {
				pr := leadTranscriptPR{Number: int(result.Draft.Number), BaseRef: p.DraftIntent.BaseRef, HeadRef: p.branchRef()}
				checkForwardRuns(t, *transcript["final head"][0].CI, r.endpoint, map[string]string{"B": p.BaseID, "T_open": opened, "T": confirmed, "L": live, "F": result.Final}, pr, int(result.Draft.RepositoryID), func(_ string, state string) bool { return handoff(live, state) })
			}
			prior := history()
			if len(prior.Live) != 1 || prior.Live[0].Observation.Refs.Base != live || continuationDigest(prior.Effects) != continuationDigest(snap.Effects) || continuationDigest(prior.Reconciliations) != continuationDigest(snap.Reconciliations) {
				t.Fatal("missing separate checkpoint")
			}
			truncated := prior
			truncated.Live = nil
			if truncated.verifyCleanupRecord() == nil {
				t.Fatal("accepted missing live checkpoint")
			}
			prior.Live[0].Observation.Proof.Previous = p.BaseID
			if prior.verifyCleanupRecord() == nil {
				t.Fatal("accepted altered checkpoint")
			}
			if scenario == "clean" {
				start := r.probes
				r.afterObserve = func() {
					if r.probes == start+2 {
						next()
					}
				}
				if handoff(live, "passed") || len(history().Live) != 2 {
					t.Fatal("stale immediate handoff")
				}
				r.afterObserve = nil
				latest := r.observation.Base
				r.resetBase(t, live)
				if handoff(live, "passed") {
					t.Fatal("rewound live checkpoint")
				}
				r.resetBase(t, latest)
				r.observation.Topic = out.Candidate
				if handoff(latest, "passed") {
					t.Fatal("changed PR head")
				}
				r.observation.Topic = result.Final
				if handoff(r.advance(t, "application.txt"), "passed") {
					t.Fatal("live conflict")
				}
			}
			if r.pushes != 2 || r.creationCount != 1 || r.body != input.Body+"\n\n"+approvedDraftLink(*p.DraftIntent, out.Candidate, p.SpecPath) {
				t.Fatal("repeated or changed publication")
			}
		})
	}
}
