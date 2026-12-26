package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestStagedPrivateInspection(t *testing.T) {
	for _, value := range []string{"final", "intermediate"} {
		t.Run(value, func(t *testing.T) {
			origin := runOriginWithChecks(t, t, "rounds-private-original", "# Application behavior\n\nVerify each approved application input.\n", grantRepair, repairCheckNames[:3], "check-cli")
			f, p, prior := origin.f, origin.plan, origin.out
			ctx, dir := t.Context(), p.directory()
			a := fixtureRoundAssignment("case-1, case-2 and case-3")
			d := preDraftDecision{preDraftBinding: preDraftBinding{handoffDigest(p), ownerFixtureDigests(prior)}}
			d.continuationDecision = continuationDecision{
				OriginalJob: p.JobID, Candidate: prior.Candidate, Decision: a.Decision,
				Assignment: a.Assignment, Requirement: a.Requirement, ScopeReason: a.ScopeReason, PlanningSeconds: new(int64(2)),
			}
			for n, review := range prior.Reviews {
				id := fmt.Sprintf("case-%d", n+1)
				entry := continuationSelection{review.Pass, review.EvidenceSHA256, 0, review.Report.Findings[0].Location}
				d.Groups = append(d.Groups, roundFindingGroup{
					ID: id, Requirement: a.Requirement, Disposition: "blocker", Evidence: "Verified missing assertion for " + id,
					RepairPaths: []string{id + ".txt"}, Triage: &roundTriage{Priority: "P2", Relation: "new"},
					Entries: []continuationSelection{entry},
				})
				d.Findings = append(d.Findings, entry)
			}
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
			close := func() int {
				stdout.Reset()
				stderr.Reset()
				command.in = bytes.NewReader(fixtureValue(json.Marshal(inspection)))
				return command.run([]string{"job", "close-reviewed-continuation", child.JobID, "--inspect"})
			}
			code := close()
			if _, err := os.Stat(filepath.Join(dir, pendingInspectionFile)); err != nil {
				t.Fatalf("missing pending inspection: %s", stderr.String())
			}
			if value != "final" {
				_, failure, err := readFinal(ctx, child, false)
				if err == nil || failure.Outcome != "check_failed" {
					t.Fatalf("missing classified final failure: %v %v", failure, err)
				}
				if code == 0 || close() == 0 {
					t.Fatal("accepted failed final check")
				}
				if _, _, code := runCollectCLI(t, f, p.JobID); code == 0 {
					t.Fatal("collected failed inspection")
				}
				remote := new(fixtureContinuationRemote)
				bad := draftPublicationInput{Candidate: out.Candidate, Title: "fixture", Body: "fixture", Creator: "fixture"}
				if _, err := runInitialDraftFixtureCLI(t, p.JobID, remote, string(fixtureValue(json.Marshal(bad)))); err == nil || remote.pushes != 0 || remote.creationCount != 0 {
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
			claim = fixtureValue(child.readOneOffClaim(dir))
			if claim.Local.Final == nil {
				t.Fatal("missing acceptance join")
			}
			for _, path := range []string{
				filepath.Join(child.finalDir(false), "result.json"),
				filepath.Join(child.finalDir(false), "evidence", "collect", "collected.json"),
				filepath.Join(child.finalDir(false), "evidence", "collect", implementationLog(0, "stdout")),
				filepath.Join(dir, pendingInspectionFile),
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
				bad := draftPublicationInput{Candidate: out.Candidate, Title: "fixture", Body: "fixture", Creator: "fixture"}
				if _, err := runInitialDraftFixtureCLI(t, p.JobID, remote, string(fixtureValue(json.Marshal(bad)))); err == nil || remote.pushes != 0 || remote.creationCount != 0 {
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
			remote, input := initialDraftFixture(t, f, p, out, filepath.Join(dir, "delivery.git"))
			t.Setenv("WRANGLR_TEST_PRIVATE_DRAFT_ENDPOINT", remote.endpoint)
			body := input.Body + "\n\n" + approvedDraftLink(*p.DraftIntent, out.Candidate, p.SpecPath)
			input.Payload = &draftPayloadInspection{digestBytes([]byte(input.Title)), digestBytes([]byte(body))}
			if _, err := runInitialDraftFixtureCLI(t, p.JobID, remote, string(fixtureValue(json.Marshal(input)))); err != nil || remote.pushes != 1 || remote.creationCount != 1 {
				t.Fatalf("publish: %v", err)
			}
			finalized, err := finalizeDraft(ctx, p.JobID, remote, false)
			if err != nil || finalized.Final == "" {
				t.Fatalf("cleanup: %v", err)
			}
			gated, _, err := readFinal(ctx, p, true)
			if err != nil || gated.Revision != finalized.Final {
				t.Fatalf("ungated cleanup: %v", err)
			}
		})
	}
}
