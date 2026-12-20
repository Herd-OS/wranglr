package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestManagedPrivatePreDraftRepair(t *testing.T) {
	requireOwnerFixtureHost(t)
	guide := contents(t, filepath.Join(leadDraftReferences(), "delivery.md"))
	if !strings.Contains(guide, "wranglr job repair-before-draft ORIGINAL_JOB") {
		t.Fatal("Lead command missing")
	}
	origin := runContinuationOrigin(t, t, "rounds-private-original", "# Application behavior\n\nVerify each approved application input.\n", grantRepair)
	f, p, prior := origin.f, origin.plan, origin.out
	ctx, dir := t.Context(), p.directory()
	log := origin.remoteLog
	checkLocalRemoteTripwire(t, "original candidate", log)
	assertReviewed := func(t *testing.T, out jobOutcome) {
		t.Helper()
		receipt := fixtureValue(readCollectionReceipt(filepath.Join(out.EvidenceDir, "implementation-1", "collect")))
		if out.LastAttempt != 1 || out.Validation != "passed" || out.BoundaryState != "removed" || receipt.Candidate != out.Candidate ||
			len(receipt.Checks) != len(p.RequiredChecks) || len(out.Reviews) != len(reviewPasses) {
			t.Fatal("missing checked and reviewed attempt")
		}
		for n, check := range receipt.Checks {
			if check.Revision != out.Candidate || check.Name != p.RequiredChecks[n] || string(check.Exit) != "0" {
				t.Fatal("wrong check order or head")
			}
		}
		for n, review := range out.Reviews {
			if review.Pass != reviewPasses[n] || review.Report.Candidate != out.Candidate || review.Report.Coverage != "complete" {
				t.Fatal("wrong review or head")
			}
		}
	}
	assertReviewed(t, prior)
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
			"candidate": "final", "review-fault": "rounds-private-final", "expected-start": prior.Candidate,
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
	assertReviewed(t, out)
	trace := filepath.Join(child.directory(), "compose-owner", "docker-trace")
	writerTrace := contents(t, trace)
	if writers != 1 || claim.Claim != handoffDigest(child) || claim.Local.Inspection != nil || view == nil || len(view.GroupDigests) != 3 || out.Candidate == prior.Candidate {
		t.Fatal("missing claimed child and closure")
	}
	if strings.Count(writerTrace, "native turn\n") != 1 {
		t.Fatalf("expected one native writer launch: %s", writerTrace)
	}
	unacceptedRemote := new(fixtureContinuationRemote)
	unacceptedInput := draftPublicationInput{
		Candidate: out.Candidate, Title: "Fixture draft", Body: "Fixture implementation summary.", Creator: "fixture",
	}
	assertUnpublished := func(t *testing.T) {
		t.Helper()
		if _, err := openManagedDraft(ctx, p.JobID, unacceptedInput, unacceptedRemote); err == nil ||
			!strings.Contains(err.Error(), "spent without acceptance") {
			t.Fatalf("first draft did not refuse the unaccepted claim: %v", err)
		}
		if unacceptedRemote.probes != 0 || unacceptedRemote.pushes != 0 || unacceptedRemote.creationCount != 0 {
			t.Fatal("unaccepted claim reached publication")
		}
		assertAbsent(t, filepath.Join(dir, publicationFile))
		assertAbsent(t, filepath.Join(dir, "delivery.git"))
		assertAbsent(t, filepath.Join(dir, preDraftCollectionPin))
		checkLocalRemoteTripwire(t, t.Name(), log)
	}
	t.Run("spent slot", func(t *testing.T) {
		stderr.Reset()
		command.in = bytes.NewReader(raw)
		if command.run(repair) != 1 || !strings.Contains(stderr.String(), "slot spent") {
			t.Fatalf("dispatch missed spent slot: %s", stderr.String())
		}
		after := fixtureValue(child.readOneOffClaim(dir))
		if continuationDigest(after) != continuationDigest(claim) || writers != 1 || contents(t, trace) != writerTrace {
			t.Fatal("changed retained claim or launched another writer")
		}
		for _, candidate := range []jobOutcome{prior, out} {
			if _, err := os.Stat(filepath.Join(candidate.EvidenceDir, "implementation-1", "collect", "candidate.bundle")); err != nil {
				t.Fatal(err)
			}
		}
		for _, options := range []collectOptions{{}, {forDraft: true}, {acceptanceFile: "unused"}, {triageFile: "unused"}} {
			want := "alternate repair collection modes"
			if options == (collectOptions{}) {
				want = "spent without acceptance"
			}
			if _, err := collectJob(ctx, p.JobID, options); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("unaccepted collection with %+v: %v", options, err)
			}
		}
		assertUnpublished(t)
	})
	t.Run("three fixes and one draft", func(t *testing.T) {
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
			t.Run("incomplete acceptance inputs", func(t *testing.T) {
				for _, scenario := range []struct {
					name   string
					remove func(*preDraftAcceptance)
				}{
					{"missing requirements", func(a *preDraftAcceptance) { a.Required = nil }},
					{"missing requirement name", func(a *preDraftAcceptance) { a.Required = []string{" "} }},
					{"missing receipts", func(a *preDraftAcceptance) { a.Additional = nil }},
					{"missing net digest", func(a *preDraftAcceptance) { a.Net = "" }},
					{"missing downstream impact", func(a *preDraftAcceptance) { a.Downstream = " " }},
					{"missing check name", func(a *preDraftAcceptance) { a.Additional[0].Name = "" }},
					{"missing revision and digest", func(a *preDraftAcceptance) {
						a.Additional[0].Revision, a.Additional[0].Evidence = " ", ""
					}},
					{"omitted digest", func(a *preDraftAcceptance) { a.Additional[0].Evidence = "" }},
				} {
					evidence := *inspection.PreDraft
					evidence.Additional = slices.Clone(evidence.Additional)
					scenario.remove(&evidence)
					if reason, err := evidence.verify(ctx, child, imported); err != nil || reason != "acceptance_check" {
						t.Errorf("%s: stop reason %q, error %v", scenario.name, reason, err)
					}
				}
			})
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
		stream := filepath.Join(out.EvidenceDir, "implementation-1", "collect", implementationLog(0, "stdout"))
		savedStream := contents(t, stream)
		t.Run("required acceptance evidence", func(t *testing.T) {
			journal := filepath.Join(dir, continuationFile)
			pin := filepath.Join(dir, localInspectionPin)
			saved := contents(t, journal)
			request, evidence := inspection, *inspection.PreDraft
			request.PreDraft = &evidence
			evidence.Additional = slices.Clone(evidence.Additional)
			originalReceipt := fixtureValue(readCollectionReceipt(filepath.Join(prior.EvidenceDir, "implementation-1", "collect")))
			evidence.Additional[0].Evidence = digestBytes(originalReceipt.rawReceipt)
			if _, err := closeContinuationWithInspection(ctx, result.Child, &request); err == nil ||
				!strings.Contains(err.Error(), "verified corrected-head receipt") {
				t.Fatalf("previous head's receipt was accepted: %v", err)
			}
			evidence.Additional[0] = inspection.PreDraft.Additional[0]
			evidence.Additional[0].Revision = prior.Candidate
			if _, err := closeContinuationWithInspection(ctx, result.Child, &request); err == nil ||
				!strings.Contains(err.Error(), "verified corrected-head receipt") {
				t.Fatalf("previous head was accepted with the corrected receipt digest: %v", err)
			}
			evidence.Additional[0] = inspection.PreDraft.Additional[0]
			evidence.Additional[0].Name = "unapproved-check"
			evidence.Required = []string{evidence.Additional[0].Name}
			if _, err := closeContinuationWithInspection(ctx, result.Child, &request); err == nil ||
				!strings.Contains(err.Error(), "verified corrected-head receipt") {
				t.Fatalf("unapproved check was accepted with the corrected receipt digest: %v", err)
			}
			write(t, stream, savedStream+"changed check output", 0600)
			_, err := closeContinuationWithInspection(ctx, result.Child, &inspection)
			write(t, stream, savedStream, 0600)
			if err == nil || !strings.Contains(err.Error(), "does not match the recorded byte count and digest") {
				t.Fatalf("acceptance failed to refuse a changed check stream: %v", err)
			}
			receiptPath := filepath.Join(filepath.Dir(stream), "collected.json")
			mode := fixtureValue(os.Stat(receiptPath)).Mode().Perm()
			fixtureOK(os.Chmod(receiptPath, mode|0040))
			_, err = closeContinuationWithInspection(ctx, result.Child, &inspection)
			fixtureOK(os.Chmod(receiptPath, mode))
			if err == nil || !strings.Contains(err.Error(), "collected.json must be private") {
				t.Fatalf("acceptance failed to refuse a nonprivate receipt: %v", err)
			}
			settingsPath := filepath.Join(out.EvidenceDir, "cookbook", composeSettingsFile)
			settings := contents(t, settingsPath)
			changed := strings.Replace(settings, "literal ; $argument with spaces", "changed check argument", 1)
			if changed == settings {
				t.Fatal("fixture lacks the frozen literal check input")
			}
			write(t, settingsPath, changed, 0600)
			_, err = closeContinuationWithInspection(ctx, result.Child, &inspection)
			write(t, settingsPath, settings, 0600)
			if err == nil || !strings.Contains(err.Error(), `cookbook input "compose.toml" changed`) {
				t.Fatalf("acceptance failed to refuse a changed frozen check argument: %v", err)
			}
			assertAbsent(t, pin)
			if contents(t, journal) != saved {
				t.Fatal("conflicting evidence changed the inspection journal")
			}

			for _, scenario := range []string{
				"missing decision", "explicit failure", "empty additional checks", "missing retained receipt", "missing required stderr",
			} {
				t.Run(scenario, func(t *testing.T) {
					request, evidence := inspection, *inspection.PreDraft
					request.PreDraft = &evidence
					wantReason := "acceptance_check"
					var restoreReceipt func()
					switch scenario {
					case "missing decision":
						request.PreDraft = nil
					case "explicit failure":
						evidence.Additional = slices.Clone(evidence.Additional)
						evidence.Additional[0].Passed = false
					case "empty additional checks":
						evidence.Additional = []acceptanceCheck{}
						request.Decision, request.Reason = roundStop, "acceptance_check"
					case "missing retained receipt", "missing required stderr":
						wantReason = missingPrivateReceiptReason
						artifact := receiptPath
						stale := request
						if scenario == "missing required stderr" {
							artifact = filepath.Join(filepath.Dir(stream), implementationLog(0, "stderr"))
							request.Decision, request.Reason = roundStop, "acceptance_check"
							stale = request
							stale.Candidate = prior.Candidate
						} else {
							stale.Closure = digestBytes([]byte("different closure"))
						}
						backup := filepath.Join(t.TempDir(), filepath.Base(artifact))
						fixtureOK(os.Rename(artifact, backup))
						restoreReceipt = func() { fixtureOK(os.Rename(backup, artifact)) }
						defer func() {
							if restoreReceipt != nil {
								restoreReceipt()
							}
						}()
						if _, err := closeContinuationWithInspection(ctx, result.Child, &stale); err == nil ||
							!strings.Contains(err.Error(), "exact local claim, closure, revisions and known usage") {
							t.Fatalf("missing artifact consumed a stale inspection: %v", err)
						}
						assertAbsent(t, pin)
						if contents(t, journal) != saved {
							t.Fatal("stale inspection changed the journal")
						}
						conflicts := []string{"candidate.bundle", "candidate.diff", implementationLog(1, "stdout")}
						if scenario == "missing required stderr" {
							conflicts = []string{implementationLog(1, "stdout")}
						}
						for _, name := range conflicts {
							conflict := filepath.Join(filepath.Dir(stream), name)
							exact := contents(t, conflict)
							write(t, conflict, exact+"changed retained evidence", 0600)
							_, err := closeContinuationWithInspection(ctx, result.Child, &request)
							write(t, conflict, exact, 0600)
							if err == nil || scenario == "missing required stderr" &&
								!strings.Contains(err.Error(), "does not match the recorded byte count and digest") {
								t.Fatalf("missing artifact masked conflicting evidence in %s: %v", name, err)
							}
							assertAbsent(t, pin)
							if contents(t, journal) != saved {
								t.Fatal("conflicting evidence changed the journal")
							}
						}
					}
					// Reset only the mutable inspection state between cases.
					t.Cleanup(func() {
						if err := os.Remove(pin); err != nil && !os.IsNotExist(err) {
							t.Error(err)
						}
						write(t, journal, saved, 0600)
					})
					stopped := fixtureValue(closeContinuationWithInspection(ctx, result.Child, &request))
					retained := fixtureValue(child.readOneOffClaim(dir))
					i := retained.Local.Inspection
					if stopped.Local.Disposition != roundStop || stopped.Local.Reason != wantReason ||
						i == nil || i.Decision != roundStop || i.Reason != wantReason ||
						*i.PlanningSeconds != *request.PlanningSeconds || !reflect.DeepEqual(retained.Closed, claim.Closed) ||
						!reflect.DeepEqual(retained.Local.Candidate, claim.Local.Candidate) {
						t.Fatal("missing durable stop, charge or required check evidence")
					}
					if restoreReceipt != nil {
						if i.PreDraft != nil || i.Patches != nil || stopped.Local.Patches != nil {
							t.Fatal("stop certified inspection evidence despite the missing artifact")
						}
						replayed := fixtureValue(closeContinuationWithInspection(ctx, result.Child, nil))
						if replayed.Local.Disposition != roundStop || replayed.Local.Reason != wantReason {
							t.Fatal("replay lost the stop while the artifact was missing")
						}
						restoreReceipt()
						restoreReceipt = nil
					} else if !reflect.DeepEqual(i.PreDraft, request.PreDraft) {
						t.Fatal("stop lost the supplied evidence")
					}
					if _, err := closeContinuationWithInspection(ctx, result.Child, &inspection); err == nil ||
						!strings.Contains(err.Error(), "cannot be replaced") {
						t.Fatalf("later acceptance replaced the stop: %v", err)
					}
					if _, err := collectJob(ctx, p.JobID, collectOptions{}); err == nil || !strings.Contains(err.Error(), "spent without acceptance") {
						t.Fatalf("stopped repair was collectable: %v", err)
					}
					assertUnpublished(t)
				})
			}
		})
		accepted := fixtureValue(closeContinuationWithInspection(ctx, result.Child, &inspection))
		if accepted.Local.Disposition != roundAccept || len(inspection.Fixes) != 3 {
			t.Fatal("missing acceptance")
		}
		delivery := fixtureValue(collectJob(ctx, p.JobID, collectOptions{}))
		if delivery.Candidate != out.Candidate || delivery.JobID != p.JobID {
			t.Fatal("collected wrong candidate")
		}
		checkLocalRemoteTripwire(t, "through acceptance and collection", log)
		remote, input := initialDraftFixture(t, f, p, out, delivery.DeliveryGitDir)
		if _, err := openManagedDraft(ctx, p.JobID, input, remote); err == nil ||
			!strings.Contains(err.Error(), "requires the exact inspected payload") ||
			remote.probes != 0 || remote.pushes != 0 || remote.creationCount != 0 {
			t.Fatalf("first draft failed to refuse missing payload inspection before publication: %v", err)
		}
		assertAbsent(t, filepath.Join(dir, publicationFile))
		body := input.Body + "\n\n" + approvedDraftLink(*p.DraftIntent, p.CommitID, p.SpecPath)
		input.Payload = &draftPayloadInspection{digestBytes([]byte(input.Title)), digestBytes([]byte(body))}
		for _, mismatch := range []struct {
			part    string
			payload draftPayloadInspection
		}{
			{"title", draftPayloadInspection{digestBytes([]byte(input.Title + " changed")), input.Payload.BodySHA256}},
			{"body", draftPayloadInspection{input.Payload.TitleSHA256, digestBytes([]byte(body + " changed"))}},
		} {
			attempt := input
			attempt.Payload = &mismatch.payload
			if _, err := openManagedDraft(ctx, p.JobID, attempt, remote); err == nil ||
				!strings.Contains(err.Error(), "differs from the inspected public payload") ||
				remote.probes != 0 || remote.pushes != 0 || remote.creationCount != 0 {
				t.Fatalf("first draft failed to refuse changed %s evidence: %v", mismatch.part, err)
			}
			assertAbsent(t, filepath.Join(dir, publicationFile))
		}
		write(t, stream, savedStream+"changed check output", 0600)
		_, err = openManagedDraft(ctx, p.JobID, input, remote)
		write(t, stream, savedStream, 0600)
		if err == nil || !strings.Contains(err.Error(), "does not match the recorded byte count and digest") ||
			remote.probes != 0 || remote.pushes != 0 || remote.creationCount != 0 {
			t.Fatalf("first draft failed to reverify the check evidence before publication: %v", err)
		}
		assertAbsent(t, filepath.Join(dir, publicationFile))
		t.Setenv("WRANGLR_TEST_PRIVATE_DRAFT_ENDPOINT", remote.endpoint)
		opened := fixtureValue(openManagedDraft(ctx, p.JobID, input, remote))
		probes := remote.probes
		if _, err := openManagedDraft(ctx, p.JobID, input, remote); err == nil || opened.After.Refs.GitTopic != out.Candidate || opened.After.Refs.Draft != remote.observation.Draft ||
			probes == 0 || remote.probes != probes || remote.pushes != 1 || remote.creationCount != 1 ||
			!slices.Equal(remote.oldValues, []string{""}) || remote.body != body {
			t.Fatal("wrong publication or replay")
		}
		checkLocalRemoteTripwire(t, "publication and re-entry", log)
		if writers != 1 || contents(t, trace) != writerTrace {
			t.Fatal("acceptance and publication changed the native writer trace")
		}
	})
}
