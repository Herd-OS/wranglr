package main

import (
	"bytes"
	"context"
	"encoding/json"

	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestStagedPrivateInspection(t *testing.T) {
	for _, value := range []string{"final", "intermediate", "stop"} {
		t.Run(value, func(t *testing.T) {
			origin := runOriginWithChecks(t, t, "rounds-private-original", privateRepairSpec, grantRepair, []string{"status-collection", "offline-go"}, false, "plugin-check", "check-cli")
			f, p, prior := origin.f, origin.plan, origin.out
			ctx, dir := t.Context(), p.directory()
			d := preDraftDecision{fourBlockerDecision(t, p, prior, false), preDraftBinding{handoffDigest(p), ownerFixtureDigests(prior)}}
			raw := fixtureValue(json.Marshal(d))
			var stdout, stderr bytes.Buffer
			writers := 0
			run := func(ctx context.Context, op, id, mode string) (jobOutcome, error) {
				writers++
				child := filepath.Join(filepath.Dir(dir), id)
				c := fixtureValue(readSealedJob(child))
				if !c.RepairProof.PreDraft || c.Approval.Decision != p.Approval.Decision || c.DraftIntent != nil || c.Limits.ValidationRepairs != "" ||
					*c.Approval.Consumption.ActiveSeconds != *prior.Consumption.ActiveSeconds+2 || !slices.Equal(c.RequiredChecks, p.RequiredChecks) {
					t.Fatal("writer changed approval, usage or checks")
				}
				for name, value := range map[string]string{
					"candidate": value, "review-fault": "rounds-private-final", "expected-start": prior.Candidate,
					"expected-assignment": d.writerAssignment(), "expected-baseline": prior.Candidate,
				} {
					write(t, filepath.Join(child, "fixture-"+name), value, 0600)
				}
				return executeJobMode(ctx, op, id, mode)
			}
			command := cli{in: bytes.NewReader(raw), out: &stdout, err: &stderr, preDraftWriter: run}
			repair := []string{"job", "repair-before-draft", p.JobID}
			if command.run(repair) != 0 {
				t.Fatal(stderr.String())
			}
			var result preDraftResult
			fixtureOK(json.Unmarshal(stdout.Bytes(), &result))
			out, view := result.Terminal, result.Closure.Local
			child := fixtureValue(readSealedJob(filepath.Join(filepath.Dir(dir), result.Child)))
			claim := fixtureValue(child.readOneOffClaim(dir))

			if writers != 1 || claim.Local.Inspection != nil {
				t.Fatal("unexpected private assignment")
			}
			assertAbsent(t, filepath.Dir(child.finalDir(false)))
			inspection := roundInspection{
				Ordinal: 1, Claim: claim.Claim, Closure: view.Closure, Predecessor: prior.Candidate,
				Candidate: out.Candidate, Patches: view.Patches, Scope: true, Exposure: true, Checks: true,
				Decision: roundAccept, PlanningSeconds: new(int64(1)),
			}
			_, _, err := localClosure(ctx, child, claim, func(_ jobOutcome, imported inspectedDelivery) error {
				store := imported.store
				check := imported.collection.Checks[0]
				inspection.PreDraft = &preDraftAcceptance{
					Net:        fixtureValue(preDraftNet(ctx, store, p.BaseID, out.Candidate)),
					Downstream: "The corrected assertions cover the approved application inputs.",
					Required:   []string{check.Name},
					Additional: []acceptanceCheck{{check.Name, check.Revision, true, digestBytes(imported.collection.rawReceipt)}},
				}
				for _, group := range d.Groups {
					path := group.RepairPaths[0]
					entry := fixtureValue(implementationGitOutput(ctx, store, "ls-tree", "-z", out.Candidate, "--", path))
					inspection.Fixes = append(inspection.Fixes, roundFixEvidence{
						ID: group.ID, Disposition: "fixed", GroupSHA256: view.GroupDigests[group.ID],
						Path: path, AfterEntry: entry, AfterCode: "assert expected behavior for " + group.ID,
						Behavior: "Added direct regression assertion for " + group.ID,
					})
				}

				return nil
			})
			fixtureOK(err)
			inspection.PreDraft.Required = append(inspection.PreDraft.Required, "check-cli")
			write(t, filepath.Join(dir, "fixture-inspection"), continuationDigest(inspection), 0600)
			close := func() int {
				stdout.Reset()
				stderr.Reset()
				command.in = bytes.NewReader(fixtureValue(json.Marshal(inspection)))
				return command.run([]string{"job", "close-reviewed-continuation", child.JobID, "--inspect"})
			}
			assertCommands(t, child.directory(), out.Candidate, prior.Candidate, child.Stages.Focused)
			if value == "stop" {
				inspection.PreDraft.DownstreamBlocker = "The downstream assertion is incomplete."
				inspection.Decision, inspection.Reason = roundStop, "downstream_blocker"
				if close() != 0 {
					t.Fatal(stderr.String())
				}
				inspection.Decision, inspection.Reason = roundAccept, ""
				inspection.PreDraft.DownstreamBlocker = ""
				if close() == 0 {
					t.Fatal("replaced stop")
				}
				assertAbsent(t, filepath.Dir(child.finalDir(false)))
				assertAbsent(t, filepath.Join(dir, pendingInspectionFile))
				return
			}
			input := draftPublicationInput{Candidate: out.Candidate, Title: "Fixture draft", Body: "Fixture implementation summary.", Creator: "fixture", Outgoing: draftInspection{Candidate: out.Candidate, ScopeVerified: true, ExposureVerified: true, InspectionDecision: "Lead inspected exact fixture history", DiffSHA256: view.Patches.Outgoing}}
			body := input.Body + "\n\n" + approvedDraftLink(*p.DraftIntent, out.Candidate, p.SpecPath)
			input.Payload = &draftPayloadInspection{digestBytes([]byte(input.Title)), digestBytes([]byte(body))}
			request := string(fixtureValue(json.Marshal(input)))
			unaccepted := contents(t, filepath.Join(dir, continuationFile))
			code := close()
			if _, err := os.Stat(filepath.Join(dir, pendingInspectionFile)); err != nil {
				t.Fatalf("missing pending inspection: %s", stderr.String())
			}
			assertCommands(t, child.finalDir(false), out.Candidate, "", child.Stages.Final)
			if _, _, code := runCollectCLI(t, f, child.JobID); code == 0 {
				t.Fatal("direct delivery of private child")
			}
			if value != "final" {
				_, failure, err := readFinal(ctx, child, false)
				if err == nil || failure.Outcome != "check_failed" {
					t.Fatalf("missing classified final failure: %v %v", failure, err)
				}
				if code == 0 || close() == 0 {
					t.Fatal("accepted failed final check")
				}
				assertCommands(t, child.finalDir(false), out.Candidate, "", child.Stages.Final)
				if contents(t, filepath.Join(dir, continuationFile)) != unaccepted {
					t.Fatal("failed check accepted")
				}
				if _, _, code := runCollectCLI(t, f, p.JobID); code == 0 {
					t.Fatal("collected failed inspection")
				}
				remote := new(fixtureContinuationRemote)
				if _, err := runInitialDraftFixtureCLI(t, p.JobID, remote, request); err == nil || remote.pushes != 0 || remote.creationCount != 0 {
					t.Fatal("published failed final")
				}
				for _, name := range []string{publicationFile, localInspectionPin, "delivery.git", preDraftCollectionPin} {
					assertAbsent(t, filepath.Join(dir, name))
				}
				assertAbsent(t, filepath.Join(child.directory(), successorRoot))
				return
			}
			if code != 0 || close() != 0 {
				t.Fatalf("accept: %s, checker: %s", stderr.String(), contents(t, filepath.Join(child.finalDir(false), "evidence", "collect", "stderr")))
			}
			// Recreate an interruption between the passing result and the join.
			write(t, filepath.Join(dir, continuationFile), unaccepted, 0600)
			fixtureOK(os.Remove(filepath.Join(dir, localInspectionPin)))
			resultFile := filepath.Join(child.finalDir(false), "result.json")
			passed := contents(t, resultFile)
			fixtureOK(os.Remove(resultFile))
			if close() == 0 || contents(t, filepath.Join(dir, continuationFile)) != unaccepted {
				t.Fatal("joined interrupted final")
			}
			write(t, resultFile, passed, 0600)
			inspection.PreDraft.Downstream += " changed"
			if close() == 0 {
				t.Fatal("replaced pending inspection")
			}
			inspection.PreDraft.Downstream = strings.TrimSuffix(inspection.PreDraft.Downstream, " changed")
			if close() != 0 {
				t.Fatalf("could not finish exact join: %s", stderr.String())
			}
			assertCommands(t, child.finalDir(false), out.Candidate, "", child.Stages.Final)
			claim = fixtureValue(child.readOneOffClaim(dir))
			var pending pendingInspection
			fixtureOK(readJobJSON(dir, pendingInspectionFile, &pending))
			intent, pass, err := readFinal(ctx, child, false)
			fixtureOK(err)
			var receipt finalChecksReceipt
			fixtureOK(readImplementationJSON(intent.request(child).ArtifactDir, "collected.json", &receipt))
			if len(receipt.Checks) != 2 {
				t.Fatal("missing named final receipt")
			}
			named := receipt.Checks[1]
			if claim.Local.Final == nil || claim.Local.Final.Pending != continuationDigest(pending) || pending.Inspection != continuationDigest(inspection) || continuationDigest(claim.Local.Inspection) != pending.Inspection || claim.Local.Final.Pass != continuationDigest(pass) || pass.Receipt != continuationDigest(receipt) || receipt.Intent != continuationDigest(intent) || named.Name != "check-cli" || named.Revision != inspection.Candidate || string(named.Exit) != "0" {
				t.Fatal("acceptance did not join submitted inspection and named final receipt")
			}
			for _, path := range []string{
				filepath.Join(child.finalDir(false), "result.json"),
				filepath.Join(child.finalDir(false), "evidence", "collect", "collected.json"),
				filepath.Join(child.finalDir(false), "evidence", "collect", implementationLog(0, "stdout")),
				filepath.Join(dir, pendingInspectionFile), filepath.Join(dir, pendingPin),
			} {
				saved := fixtureValue(os.ReadFile(path))
				fixtureOK(os.Remove(path))
				if filepath.Base(path) != "result.json" {
					write(t, path, "{}", 0600)
				}
				if _, _, code := runCollectCLI(t, f, p.JobID); code == 0 {
					t.Fatal("collected disputed inspection", path)
				}
				remote := new(fixtureContinuationRemote)
				if _, err := runInitialDraftFixtureCLI(t, p.JobID, remote, request); err == nil || remote.pushes != 0 || remote.creationCount != 0 {
					t.Fatal("published disputed inspection", path)
				}
				for _, name := range []string{publicationFile, "delivery.git", preDraftCollectionPin} {
					assertAbsent(t, filepath.Join(dir, name))
				}
				assertAbsent(t, filepath.Join(child.directory(), successorRoot))
				write(t, path, string(saved), 0600)
			}
			if _, diag, code := runCollectCLI(t, f, p.JobID); code != 0 {
				t.Fatalf("collect: %s", diag)
			}
			var installed continuationCollection
			fixtureOK(readJobJSON(filepath.Join(dir, "delivery.git"), continuationCollectionFile, &installed))
			if installed.RepairSHA256 != continuationDigest(claim) || installed.Result.Candidate != inspection.Candidate || installed.Result.Final != "passed" {
				t.Fatal("collection lost joined acceptance")
			}
			fixtureOK(verifyLocalPin(dir, preDraftCollectionPin, continuationDigest(installed), true))
			remote, _ := initialDraftFixture(t, f, p, out, filepath.Join(dir, "delivery.git"))
			t.Setenv("WRANGLR_TEST_PRIVATE_DRAFT_ENDPOINT", remote.endpoint)
			remote.beforePush = assertFinalPush(t, child, out.Candidate)
			for _, path := range []string{filepath.Join(child.finalDir(false), "result.json"), filepath.Join(intent.request(child).ArtifactDir, "collected.json"), filepath.Join(intent.request(child).ArtifactDir, implementationLog(1, "stdout"))} {
				saved := contents(t, path)
				remote.afterObserve = func() { remote.afterObserve = nil; write(t, path, saved+"!", 0600) }
				if _, err := runInitialDraftFixtureCLI(t, p.JobID, remote, request); err == nil || remote.afterObserve != nil || remote.pushes+remote.creationCount != 0 {
					t.Fatalf("stale installed delivery %s: %v", path, err)
				}
				assertAbsent(t, filepath.Join(dir, publicationFile))
				write(t, path, saved, 0600)
			}
			pin := filepath.Join(dir, localInspectionPin)
			savedPin := contents(t, pin)
			remote.afterObserve = func() { remote.afterObserve = nil; fixtureOK(os.Remove(pin)) }
			if _, err := runInitialDraftFixtureCLI(t, p.JobID, remote, request); err == nil || remote.afterObserve != nil || remote.pushes != 0 {
				t.Fatalf("missing inspection pin: %v", err)
			}
			write(t, pin, savedPin, 0600)
			if _, err := runInitialDraftFixtureCLI(t, p.JobID, remote, request); err != nil || remote.pushes != 1 || remote.creationCount != 1 {
				t.Fatalf("publish: %v", err)
			}
			resultPath := filepath.Join(child.finalDir(false), "result.json")
			saved := contents(t, resultPath)
			fixtureOK(os.Remove(resultPath))
			if _, err := finalizeDraft(ctx, p.JobID, remote, false); err == nil || remote.pushes != 1 {
				t.Fatal("cleanup without parent pass")
			}
			write(t, resultPath, saved, 0600)
			// Use the cleanup identity, message and direct parent with one extra deletion.
			store := planningGit{dir: filepath.Join(dir, "delivery.git"), bare: true}
			indexed, remove, err := store.temporaryIndex()
			fixtureOK(err)
			defer remove()
			indexed.bare = true
			fixtureValue(indexed.output("read-tree", out.Candidate))
			deletion := "0 " + strings.Repeat("0", len(out.Candidate)) + "\t"
			fixtureValue(indexed.input(deletion+p.SpecPath+"\x00"+deletion+"application.txt\x00", nil, "update-index", "-z", "--index-info"))
			tree := strings.TrimSpace(fixtureValue(indexed.output("write-tree")))
			extra := strings.TrimSpace(fixtureValue(store.input(cleanupMessage, p.GitIdentity.environment(), "commit-tree", tree, "-p", out.Candidate)))
			var altered publicationJournal
			fixtureOK(readJobJSON(dir, publicationFile, &altered))
			journalPath := filepath.Join(dir, publicationFile)
			originalJournal := contents(t, journalPath)
			altered.Prepared = &preparedCleanup{altered.cleanupBinding(extra), out.Candidate, extra}
			fixtureOK(replaceJSON(dir, publicationFile, ".publication-", altered, true))
			if _, err := finalizeDraft(ctx, p.JobID, remote, false); err == nil || !strings.Contains(err.Error(), "delete only") || remote.pushes != 1 || finalStarted(dir, true) {
				t.Fatalf("extra cleanup change: %v", err)
			}
			write(t, journalPath, originalJournal, 0600)

			// Share the accepted publication, restoring it only after checking
			// that a failed cleanup stays spent on retry.
			stage := filepath.Dir(p.finalDir(true))
			t.Run("failed-cleanup", func(t *testing.T) {
				fail := filepath.Join(dir, "fixture-fail-cleanup")
				write(t, fail, "yes", 0600)
				for range 2 {
					if _, err := finalizeDraft(ctx, p.JobID, remote, false); err == nil || !strings.Contains(err.Error(), "check_failed") || remote.pushes != 1 {
						t.Fatalf("failed cleanup: %v", err)
					}
				}
				gated, _, err := readFinalResult(ctx, p, true)
				fixtureOK(err)
				assertCommands(t, p.finalDir(true), gated.Revision, "", p.Stages.Final)

				fixtureOK(os.Remove(fail))
				fixtureOK(os.RemoveAll(stage))
				fixtureOK(os.Remove(stage + ".launch"))
				fixtureOK(os.Remove(stage + ".settled"))
				git(t, store.dir, "update-ref", p.branchRef(), out.Candidate, gated.Revision)
				write(t, journalPath, originalJournal, 0600)
			})
			// Interrupt after validation but before any cleanup push intent.
			launch := stage + ".launch"
			var launchBytes string
			remote.afterObserve = func() {
				if requireAbsent(dir, "cleanup-validation.launch") != nil {
					remote.afterObserve = nil
					launchBytes = contents(t, launch)
					fixtureOK(os.Remove(launch))
				}
			}
			if _, err := finalizeDraft(ctx, p.JobID, remote, false); err == nil || remote.afterObserve != nil || remote.pushes != 1 {
				t.Fatalf("cleanup without launch: %v", err)
			}
			write(t, launch, launchBytes, 0600)
			exerciseLostFinal(t, f, p, true, func() error { _, err := finalizeDraft(ctx, p.JobID, remote, false); return err })
			if remote.pushes != 1 {
				t.Fatal("repeated cleanup")
			}
			// Each drift must occur on the first cleanup push. Start each
			// case with the same validated head and no cleanup push intent.
			prepared := contents(t, journalPath)
			published := *remote
			checkCleanupPush := func(t *testing.T, topicDrift bool) {
				remote := new(published)
				remote.beforePush = func(planningGit) {
					gated, _, err := readFinal(ctx, p, true)
					if err != nil || gated.Revision == out.Candidate {
						t.Fatalf("missing exact cleanup run: %v", err)
					}
					assertCommands(t, p.finalDir(true), gated.Revision, "", p.Stages.Final)
				}
				remote.drift = func(o *publicationObservation) {
					if remote.pushes == 2 {
						remote.drift = nil
						if topicDrift {
							git(t, store.dir, "update-ref", p.branchRef(), out.Candidate, o.Refs.Topic)
						} else {
							o.AppendixSHA256 = ""
						}
					}
				}
				uncertain, err := finalizeDraft(ctx, p.JobID, remote, false)
				var journal publicationJournal
				fixtureOK(readJobJSON(dir, publicationFile, &journal))
				if remote.drift != nil || len(journal.Effects) != 3 || len(journal.Reconciliations) != 0 {
					t.Fatal("expected exactly one cleanup push observation before reconciliation")
				}
				effect := journal.Effects[2]
				if effect.Disposition == nil || effect.Disposition.Outcome != "unresolved" {
					t.Fatalf("expected unresolved cleanup disposition, got %+v", effect.Disposition)
				}
				if err == nil || uncertain.Effect == nil || uncertain.Effect.Outcome != "unresolved" || remote.pushes != 2 {
					t.Fatalf("missing cleanup uncertainty: %v", err)
				}
				if topicDrift {
					fixtureOK(effect.Intent.checkAfter(effect.Disposition.After))
					git(t, store.dir, "update-ref", p.branchRef(), uncertain.Final, out.Candidate)
				}
				t.Cleanup(func() {
					git(t, remote.endpoint, "update-ref", p.branchRef(), out.Candidate, uncertain.Final)
					write(t, journalPath, prepared, 0600)
				})
				before := contents(t, journalPath)
				remote.afterObserve = func() { remote.afterObserve = nil; fixtureOK(os.Remove(resultPath)) }
				if _, err := finalizeDraft(ctx, p.JobID, remote, false); err == nil || remote.afterObserve != nil || contents(t, journalPath) != before || remote.pushes != 2 {
					t.Fatalf("settled disputed cleanup: %v", err)
				}
				write(t, resultPath, saved, 0600)
				remote.afterObserve = func() {
					remote.afterObserve = nil
					git(t, store.dir, "update-ref", p.branchRef(), out.Candidate, uncertain.Final)
				}
				if _, err := finalizeDraft(ctx, p.JobID, remote, false); err == nil || remote.afterObserve != nil || contents(t, journalPath) != before || remote.pushes != 2 {
					t.Fatalf("settled drifted local topic: %v", err)
				}
				git(t, store.dir, "update-ref", p.branchRef(), uncertain.Final, out.Candidate)
				finalized, err := finalizeDraft(ctx, p.JobID, remote, false)
				if err != nil || finalized.Final == "" || finalized.Final != uncertain.Final || finalized.Effect == nil || finalized.Effect.Outcome != "confirmed" {
					t.Fatalf("cleanup: %v", err)
				}
				gated, _, err := readFinal(ctx, p, true)
				if err != nil || gated.Revision != finalized.Final || remote.pushes != 2 || remote.creationCount != 1 {
					t.Fatalf("ungated cleanup: %v", err)
				}
			}
			t.Run("cleanup-appendix-drift", func(t *testing.T) { checkCleanupPush(t, false) })
			t.Run("cleanup-topic-drift", func(t *testing.T) { checkCleanupPush(t, true) })
		})
	}
}
