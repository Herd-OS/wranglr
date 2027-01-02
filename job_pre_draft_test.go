package main

import (
	"bytes"
	"context"
	"encoding/json"

	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestManagedPrivatePreDraftRepair(t *testing.T) {
	runPrivatePreDraftRepair(t, testRepairedDraftCI)
}
func runPrivatePreDraftRepair(t *testing.T, check func(*testing.T, approvedPlan, string, finalizationResult, string, *fixtureContinuationRemote)) {
	plan := repairCheckPlan
	requireOwnerFixtureHost(t)
	transcript := contents(t, "testdata/lead-delivery-transcript.json")
	guide := contents(t, filepath.Join(leadDraftReferences(), "delivery.md"))
	if !strings.Contains(guide, "wranglr job repair-before-draft ORIGINAL_JOB") ||
		!strings.Contains(guide, "wranglr job finalize-managed-draft ORIGINAL_JOB") ||
		!strings.Contains(guide, "[Approved spec](https://HOST/OWNER/REPO/blob/P/PATH)") ||
		!strings.Contains(guide, "final-head.md#bind-the-check-evidence") {
		t.Fatal("Lead command missing")
	}
	_, branch, found := strings.Cut(guide, "### Finish the first draft after private repair")
	branch, _, end := strings.Cut(branch, "### Other delivery paths")
	if !found || !end || !strings.Contains(branch, "wranglr job verify-managed-draft-handoff ORIGINAL_JOB < handoff.json") {
		t.Fatal("missing production handoff command")
	}
	var names []string
	for _, def := range plan {
		names = append(names, def.Name)
	}
	origin := runOriginWithChecks(t, t, "rounds-private-original", privateRepairSpec, grantRepair, names, false)
	f, p, prior := origin.f, origin.plan, origin.out
	ctx, dir := t.Context(), p.directory()
	log := origin.remoteLog
	checkLocalRemoteTripwire(t, "original candidate", log)
	assertPrivateChecks(t, p, prior)
	d := preDraftDecision{fourBlockerDecision(t, p, prior, false), preDraftBinding{handoffDigest(p), ownerFixtureDigests(prior)}}
	if _, err := collectJob(ctx, p.JobID, collectOptions{forDraft: true}); err == nil {
		t.Fatal("collected blocked original")
	}
	remote := new(fixtureContinuationRemote)
	if _, err := openManagedDraft(ctx, p.JobID, draftPublicationInput{Candidate: prior.Candidate, Title: "Fixture", Body: "Original", Creator: "fixture"}, remote); err == nil || remote.probes+remote.pushes+remote.creationCount != 0 {
		t.Fatal("blocked original reached publication")
	}
	assertAbsent(t, filepath.Join(dir, "delivery.git"))
	raw := fixtureValue(json.Marshal(d))
	var stdout, stderr bytes.Buffer
	writers := 0
	setupChild := func(t *testing.T, id string) {
		t.Helper()
		child := filepath.Join(filepath.Dir(dir), id)
		c := fixtureValue(readSealedJob(child))
		if !c.RepairProof.PreDraft || c.Approval.Decision != p.Approval.Decision || c.DraftIntent != nil ||
			p.Limits.ValidationRepairs != grantRepair || c.Limits.ValidationRepairs != "" || c.Approval.Binding.ValidationRepairs != "" ||
			*c.Approval.Consumption.ActiveSeconds != *prior.Consumption.ActiveSeconds+2 || !slices.Equal(c.RequiredChecks, p.RequiredChecks) {
			t.Fatal("writer changed approval, usage or checks")
		}
		for name, value := range map[string]string{
			"candidate": "final", "review-fault": "rounds-private-final", "expected-start": prior.Candidate,
			"expected-assignment": d.writerAssignment(), "expected-baseline": prior.Candidate,
		} {
			write(t, filepath.Join(child, "fixture-"+name), value, 0600)
		}
	}
	run := func(ctx context.Context, op, id, mode string) (jobOutcome, error) {
		writers++
		setupChild(t, id)
		return executeJobMode(ctx, op, id, mode)
	}
	command := cli{in: bytes.NewReader(raw), out: &stdout, err: &stderr, preDraftWriter: run}
	repair := []string{"job", "repair-before-draft", p.JobID}
	for _, tc := range []struct {
		name, diagnostic string
		edit             func(*preDraftDecision)
	}{
		{"missing fourth requirement", "every selected group", func(x *preDraftDecision) { x.Requirement = strings.TrimSuffix(x.Requirement, " Verify case-4.") }},
		{"missing fourth assignment", "every selected group", func(x *preDraftDecision) { x.Assignment = strings.TrimSuffix(x.Assignment, " Verify case-4.") }},
		{"assignment overflow", "bounded diagnostic", func(x *preDraftDecision) {
			x.Assignment += strings.Repeat("x", 4097-len(x.writerAssignment()))
		}},
		{"exhausted allowance", "insufficient remaining", func(x *preDraftDecision) {
			x.PlanningSeconds = new(*p.Limits.ActiveSeconds - *prior.Consumption.ActiveSeconds)
		}},
		{"changed review", "review binding changed", func(x *preDraftDecision) {
			x.Reviews = ownerFixtureDigests(prior)
			x.Reviews["tests"] = x.Reviews["complexity"]
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := d
			tc.edit(&bad)
			refusedPrivateWriter(t, p, bad, tc.diagnostic)
		})
	}
	restore := f.seedManagedCases(t, t)
	t.Run("cleanup without original grant", func(t *testing.T) {
		restore(t)
		docker := filepath.Join(f.base, "bin", "docker")
		shim := contents(t, docker)
		defer write(t, docker, shim, 0700)
		write(t, docker, strings.Replace(shim, "#!/bin/sh\n", `#!/bin/sh
if grep -qx 'native turn' "$HOME/docker-trace" 2>/dev/null; then touch "$HOME/fixture-deny-remove"; fi
`, 1), 0700)
		var child approvedPlan
		var diagnostic bytes.Buffer
		blocked := cli{in: bytes.NewReader(raw), out: &bytes.Buffer{}, err: &diagnostic, preDraftWriter: func(ctx context.Context, op, id, mode string) (jobOutcome, error) {
			setupChild(t, id)
			child = fixtureValue(readSealedJob(filepath.Join(filepath.Dir(dir), id)))
			return executeJobMode(ctx, op, id, mode)
		}}
		if blocked.run(repair) != 1 || child.JobID == "" {
			t.Fatalf("expected interrupted cleanup: %s", diagnostic.String())
		}
		write(t, docker, shim, 0700)
		owner := filepath.Join(child.directory(), "compose-owner")
		fixtureOK(os.Remove(filepath.Join(owner, "fixture-deny-remove")))
		var pending composeOwner
		fixtureOK(readJSON(owner, composeJournal, &pending))
		if pending.Container.Name == "" && pending.Network.Name == "" && pending.Volume.Name == "" {
			t.Fatal("no resources pending removal")
		}
		for kind, resource := range map[string]composeClaim{"container": pending.Container, "network": pending.Network, "volume": pending.Volume} {
			if resource.Name == "" {
				continue
			}
			var object composeDockerObject
			fixtureOK(readJSON(owner, kind+".json", &object))
			if strings.TrimPrefix(object.Name, "/") != resource.Name {
				t.Fatalf("pending %s does not match simulated resource", kind)
			}
		}
		claim := fixtureValue(child.readOneOffClaim(dir))
		assertPrivateClaim(t, child, claim, d.localContinuationDecision)
		if claim.Closed != nil {
			t.Fatal("closed before removal")
		}
		handoff, journal := filepath.Join(child.directory(), handoffFile), filepath.Join(dir, continuationFile)
		savedSeal, savedClaim := contents(t, handoff), contents(t, journal)
		var again approvedPlan
		planSuccess(t, child.Approval, &again, "seal", child.JobID)
		if !reflect.DeepEqual(again, child) || contents(t, handoff) != savedSeal || contents(t, journal) != savedClaim {
			t.Fatal("claimed pre-draft seal replay changed the handoff or reservation")
		}
		fixtureOK(os.Remove(filepath.Join(dir, draftDecisionFile)))
		planFails(t, child.Approval, "sealed draft decision evidence", "seal", child.JobID)
		requireJobState(t, f, child.JobID, "stop", 0, "stopped", "removed")
		var removed composeOwner
		fixtureOK(readJSON(owner, composeJournal, &removed))
		if !removed.Permanent || removed.Container.Name != "" || removed.Network.Name != "" || removed.Volume.Name != "" {
			t.Fatal("stop left owned resources")
		}
		for _, name := range []string{"container.json", "network.json", "volume.json", "fake-volume"} {
			assertAbsent(t, filepath.Join(owner, name))
		}
		assertLocalRunRefused(t, f, child.JobID)
		if _, err := closeContinuation(ctx, child.JobID); err == nil || !strings.Contains(err.Error(), "sealed draft decision evidence") {
			t.Fatalf("closure without grant: %v", err)
		}
		if _, err := openManagedDraft(ctx, p.JobID, draftPublicationInput{Candidate: prior.Candidate, Title: "Fixture", Body: "Original", Creator: "fixture"}, remote); err == nil || remote.probes+remote.pushes+remote.creationCount != 0 {
			t.Fatal("cleanup allowed publication")
		}
		for _, name := range []string{"delivery.git", publicationFile, preDraftCollectionPin} {
			assertAbsent(t, filepath.Join(dir, name))
		}
		if contents(t, journal) != savedClaim || !reflect.DeepEqual(claim, fixtureValue(child.readOneOffClaim(dir))) {
			t.Fatal("cleanup changed spent claim")
		}
		assertPrivateClaim(t, child, claim, d.localContinuationDecision)
		checkLocalRemoteTripwire(t, t.Name(), log)
	})
	restore(t)
	if command.run(repair) != 0 {
		t.Fatal(stderr.String())
	}
	var result preDraftResult
	fixtureOK(json.Unmarshal(stdout.Bytes(), &result))
	out, view := result.Terminal, result.Closure.Local
	child := fixtureValue(readSealedJob(filepath.Join(filepath.Dir(dir), result.Child)))
	claim := fixtureValue(child.readOneOffClaim(dir))
	assertPrivateClaim(t, child, claim, d.localContinuationDecision)
	assertPrivateChecks(t, p, out)
	collectionDir := filepath.Join(out.EvidenceDir, "implementation-1", "collect")
	collected := fixtureValue(readCollectionReceipt(collectionDir))
	assertAbsent(t, filepath.Join(collectionDir, "final.bundle"))
	assertAbsent(t, filepath.Join(collectionDir, implementationLog(len(plan), "stdout")))
	for i, def := range plan {
		check := collected.Checks[i]
		if check.Name != def.Name || check.Revision != out.Candidate || !reflect.DeepEqual(check.Argv, def.Argv) || !check.InputsVerified || check.Status != "exit" || string(check.Exit) != "0" {
			t.Fatal("wrong candidate receipt")
		}
		if !strings.Contains(contents(t, filepath.Join(collectionDir, implementationLog(i, "stdout"))), out.Candidate) {
			t.Fatalf("%q did not observe %s", def.Name, out.Candidate)
		}
	}
	trace := filepath.Join(child.directory(), "compose-owner", "docker-trace")
	writerTrace := contents(t, trace)
	if writers != 1 || claim.Claim != handoffDigest(child) || claim.Local.Inspection != nil || view == nil || len(view.GroupDigests) != 4 || out.Candidate == prior.Candidate {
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
	t.Run("four fixes and one draft", func(t *testing.T) {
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
		t.Run("missing fourth fix", func(t *testing.T) {
			partial := inspection
			partial.Fixes = partial.Fixes[:3]
			if err := localFixtureCLI(f, partial, nil, "close-reviewed-continuation", result.Child, "--inspect"); err == nil || !strings.Contains(err.Error(), "lacks evidence") {
				t.Fatalf("missing fourth fix: %v", err)
			}
			if _, err := collectJob(ctx, p.JobID, collectOptions{}); err == nil {
				t.Fatal("collected partial repair")
			}
			assertUnpublished(t)
			assertAbsent(t, filepath.Join(dir, localInspectionPin))
			if !reflect.DeepEqual(fixtureValue(child.readOneOffClaim(dir)), claim) {
				t.Fatal("failed inspection changed claim")
			}
		})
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
			changed := strings.Replace(settings, "./scripts/check-cli-offline", "changed check argument", 1)
			if changed == settings {
				t.Fatal("fixture lacks the frozen literal check input")
			}
			write(t, settingsPath, changed, 0600)
			_, err = closeContinuationWithInspection(ctx, result.Child, &inspection)
			write(t, settingsPath, settings, 0600)
			if err == nil || !strings.Contains(err.Error(), `cookbook input "compose.toml" changed`) {
				t.Fatalf("acceptance failed to refuse a changed frozen check argument: %v", err)
			}
			for _, name := range []string{"candidate.bundle", implementationLog(len(plan)-1, "stderr")} {
				path := filepath.Join(collectionDir, name)
				before := contents(t, path)
				write(t, path, before+"changed", 0600)
				_, err := closeContinuationWithInspection(ctx, result.Child, &inspection)
				write(t, path, before, 0600)
				if err == nil {
					t.Fatalf("accepted changed %s", name)
				}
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
						conflicts := []string{"candidate.bundle", "candidate.diff", implementationLog(min(1, len(plan)-1), "stdout")}
						if scenario == "missing required stderr" {
							conflicts = []string{implementationLog(min(1, len(plan)-1), "stdout")}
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
		var accepted continuationClosure
		fixtureOK(localFixtureCLI(f, inspection, &accepted, "close-reviewed-continuation", result.Child, "--inspect"))
		if accepted.Local.Disposition != roundAccept || len(inspection.Fixes) != 4 {
			t.Fatal("missing acceptance")
		}
		for _, name := range []string{"prepared.json", handoffFile} {
			withPrivateAlias(t, dir, child.preparedPlan, name, func() {
				if err := localFixtureCLI(f, nil, nil, "collect", p.JobID); err == nil || !strings.Contains(err.Error(), "duplicate JSON key") {
					t.Fatalf("collection with ambiguous %s: %v", name, err)
				}
				assertAbsent(t, filepath.Join(dir, preDraftCollectionPin))
				assertAbsent(t, filepath.Join(dir, "delivery.git"))
			})
		}
		var delivery deliveryResult
		fixtureOK(localFixtureCLI(f, nil, &delivery, "collect", p.JobID))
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
		body := input.Body + "\n\n" + approvedDraftLink(*p.DraftIntent, out.Candidate, p.SpecPath)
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
		t.Run("forward delivery", func(t *testing.T) {
			testForwardCleanup(t, f, p, out, delivery.DeliveryGitDir, input, log, transcript)
		})
		t.Run("refuse unsafe finalization", func(t *testing.T) {
			testFinalizationRefusals(t, f, p, out, delivery.DeliveryGitDir, input, stream, log)
		})
		t.Setenv("WRANGLR_TEST_PRIVATE_DRAFT_ENDPOINT", remote.endpoint)
		var opened publicationDisposition
		var openResult, openError bytes.Buffer
		open := cli{in: bytes.NewReader(fixtureValue(json.Marshal(input))), out: &openResult, err: &openError}
		if open.openManagedDraft(p.JobID, remote) != 0 {
			t.Fatal(openError.String())
		}
		fixtureOK(decodeJobJSON(openResult.Bytes(), &opened))
		probes := remote.probes
		if _, err := openManagedDraft(ctx, p.JobID, input, remote); err == nil || opened.After.Refs.GitTopic != out.Candidate || opened.After.Refs.Draft != remote.observation.Draft ||
			probes == 0 || remote.probes != probes || remote.pushes != 1 || remote.creationCount != 1 ||
			!slices.Equal(remote.oldValues, []string{""}) || remote.body != body {
			t.Fatal("wrong publication or replay")
		}
		checkSeal := func(t *testing.T, refusal string) {
			t.Helper()
			probes, pushes, creations := remote.probes, remote.pushes, remote.creationCount
			files := map[string]string{}
			for _, path := range []string{filepath.Join(child.directory(), "prepared.json"), filepath.Join(child.directory(), handoffFile),
				filepath.Join(dir, continuationFile), filepath.Join(dir, localClaimPin), filepath.Join(dir, localClosurePin),
				filepath.Join(dir, localInspectionPin), filepath.Join(dir, publicationFile), filepath.Join(dir, repairedRequestFile),
				filepath.Join(delivery.DeliveryGitDir, continuationCollectionFile)} {
				files[path] = contents(t, path)
			}
			if refusal != "" {
				planFails(t, child.Approval, refusal, "seal", child.JobID)
			} else {
				var again approvedPlan
				planSuccess(t, child.Approval, &again, "seal", child.JobID)
				if !reflect.DeepEqual(again, child) {
					t.Fatal("repeat seal returned a different child")
				}
			}
			for path, saved := range files {
				if contents(t, path) != saved {
					t.Fatalf("repeat seal changed %s", path)
				}
			}
			assertAbsent(t, filepath.Join(dir, publicationBlockerFile))
			if remote.probes != probes || remote.pushes != pushes || remote.creationCount != creations {
				t.Fatal("repeat seal touched the draft")
			}
		}
		t.Run("published seal", func(t *testing.T) {
			path := filepath.Join(dir, publicationFile)
			raw := contents(t, path)
			defer write(t, path, raw, 0600)
			var changed publicationJournal
			fixtureOK(readJobJSON(dir, publicationFile, &changed))
			for i := range changed.Effects {
				effect := &changed.Effects[i]
				effect.Intent.Finalization.Original = p.CommitID
				effect.Disposition.IntentSHA256 = continuationDigest(effect.Intent)
			}
			fixtureOK(replaceJSON(dir, publicationFile, ".test-", changed, true))
			checkSeal(t, "published draft differs")
			for i := range changed.Effects {
				effect := &changed.Effects[i]
				effect.Intent.Finalization = nil
				effect.Disposition.IntentSHA256 = continuationDigest(effect.Intent)
			}
			fixtureOK(replaceJSON(dir, publicationFile, ".test-", changed, true))
			checkSeal(t, legacyDraftHold)
			write(t, path, raw, 0600)
			checkSeal(t, "")
		})
		saved := contents(t, filepath.Join(dir, publicationFile))
		if err := (cli{finalRemote: remote}).confirmDraft(p.JobID, finalizationResult{}); err == nil || remote.probes != probes || remote.pushes != 1 || contents(t, filepath.Join(dir, publicationFile)) != saved {
			t.Fatal("handoff re-entry started unconfirmed cleanup")
		}
		var final finalizationResult
		var output, diagnostic bytes.Buffer
		dispatch := cli{finalRemote: remote, out: &output, err: &diagnostic}
		if dispatch.run([]string{"job", "finalize-managed-draft", p.JobID}) != 0 {
			t.Fatal(diagnostic.String())
		}
		fixtureOK(decodeJobJSON(output.Bytes(), &final))
		if final.Stage != "ci_pending" || !final.Absent || final.Candidate != out.Candidate || final.Original != prior.Candidate || final.Draft != opened.After.Refs.Draft || final.Effect.Outcome != "confirmed" || final.Effect.After.AppendixSHA256 != p.Approval.Binding.SHA256 || final.Effect.After.BodySHA256 != input.Payload.BodySHA256 {
			t.Fatalf("wrong cleanup: %+v", final)
		}
		t.Run("finalized seal", func(t *testing.T) { checkSeal(t, "") })
		store := delivery.DeliveryGitDir
		if len(map[string]bool{p.CommitID: true, prior.Candidate: true, out.Candidate: true, final.Final: true}) != 4 ||
			leadFixtureGit(t, store, "rev-list", "--parents", "-n", "1", final.Final) != final.Final+" "+out.Candidate+"\n" ||
			leadFixtureGit(t, store, "diff-tree", "-r", "--no-commit-id", "--no-renames", "--name-status", "-z", out.Candidate, final.Final) != "D\x00"+p.SpecPath+"\x00" {
			t.Fatal("cleanup did not advance the repaired candidate by just the spec deletion")
		}
		var journal publicationJournal
		fixtureOK(readJobJSON(dir, publicationFile, &journal))
		if len(journal.Effects) != 3 || journal.Effects[0].Intent.Old != "" || journal.Effects[1].Intent.Kind != "create" || journal.Effects[2].Intent.Old != out.Candidate || journal.Effects[2].Intent.New != final.Final || journal.Prepared.Final != final.Final {
			t.Fatal("wrong cleanup history")
		}
		if journal.Prepared.Parent != out.Candidate || journal.Prepared.Binding != journal.cleanupBinding(final.Final) {
			t.Fatal("prepared cleanup differs from the accepted candidate and confirmed draft")
		}
		for _, e := range journal.Effects {
			fixtureOK(e.verify())
			if e.Intent.SpecCommit != p.CommitID || e.Intent.locator() != out.Candidate {
				t.Fatal("wrong historical locator")
			}
		}
		var retained continuationCollection
		fixtureOK(readJobJSON(store, continuationCollectionFile, &retained))
		if retained.Result.Candidate != out.Candidate || retained.Mode != "pre-draft" || continuationDigest(retained) != journal.Effects[0].Intent.Finalization.Receipt {
			t.Fatal("repaired receipt changed")
		}
		assertPrivateChecks(t, p, out)
		check(t, p, store, final, transcript, remote)
		again := fixtureValue(finalizeManagedDraft(ctx, p.JobID, remote))
		if again.Final != final.Final || remote.creationCount != 1 || !slices.Equal(remote.oldValues, []string{"", out.Candidate}) || remote.body != body {
			t.Fatal("re-entry changed publication")
		}
		checkLocalRemoteTripwire(t, "publication and re-entry", log)
		if writers != 1 || contents(t, trace) != writerTrace {
			t.Fatal("acceptance and publication changed the native writer trace")
		}
	})
}

// Share the expensive closed repair, but give every case its own bare endpoint,
// publication journal, simulated PR and credentials tripwire observations.
func testFinalizationRefusals(t *testing.T, f fixture, p approvedPlan, out jobOutcome, store string, input draftPublicationInput, stream, log string) {
	t.Helper()
	dir := p.directory()
	for _, tc := range []struct {
		name, stage, reason string
		probes              int
	}{
		{"coverage", "authority", "unexpected publication effects", 0},
		{"binding", "publication_history", "initial effects disagree on the repaired draft binding", 0},
		{"legacy", "publication_history", legacyDraftHold, 0},
		{"repair", "repair_evidence", "does not match the recorded byte count and digest", 0},
		{"stale preparation", "publication_history", "prepared cleanup differs", 0},
		{"candidate evidence drift", "cleanup_preconditions", "accepted repair changed before cleanup push", 2},
		{"body", "draft_preconditions", "draft metadata, default branch, body or historical appendix changed", 1},
		{"appendix", "draft_preconditions", "draft metadata, default branch, body or historical appendix changed", 1},
		{"draft", "draft_preconditions", "Git and GitHub must agree", 1},
		{"head", "cleanup_preconditions", "Git and GitHub must agree", 2},
		{"uncertain", "cleanup_push", "publication effect is fenced", 3},
		{"observed later", "cleanup_push", "publication effect is fenced", 3},
		{"local drift", "cleanup_preconditions", "local topic is not at the prepared final head", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			remote, _ := initialDraftFixture(t, f, p, out, store)
			t.Setenv("WRANGLR_TEST_PRIVATE_DRAFT_ENDPOINT", remote.endpoint)
			for _, path := range []string{filepath.Join(dir, draftDecisionFile), filepath.Join(dir, continuationFile), stream} {
				original := contents(t, path)
				t.Cleanup(func() { write(t, path, original, 0600) })
			}
			t.Cleanup(func() {
				for _, name := range []string{publicationFile, publicationBlockerFile, repairedRequestFile} {
					if err := os.Remove(filepath.Join(dir, name)); err != nil && !os.IsNotExist(err) {
						t.Fatal(err)
					}
				}
				if head := strings.TrimSpace(git(t, store, "rev-parse", "HEAD")); head != out.Candidate {
					git(t, store, "update-ref", p.branchRef(), out.Candidate, head)
				}
			})
			if tc.name == "coverage" {
				evidence := p.draftDecisionEvidence()
				evidence.Effects = slices.DeleteFunc(evidence.Effects, func(effect draftEffect) bool { return effect == draftFastForward })
				fixtureOK(replaceJSON(dir, draftDecisionFile, draftDecisionTemp, evidence, true))
				if _, err := openManagedDraft(ctx, p.JobID, input, remote); err == nil || !strings.Contains(err.Error(), tc.reason) || remote.probes+remote.creationCount+remote.pushes != 0 {
					t.Fatalf("published without fast-forward coverage: %v", err)
				}
				checkLocalRemoteTripwire(t, tc.name, log)
				return
			}
			fixtureValue(openManagedDraft(ctx, p.JobID, input, remote))
			before := remote.probes
			var journal publicationJournal
			fixtureOK(readJobJSON(dir, publicationFile, &journal))
			switch tc.name {
			case "legacy", "binding":
				// A malformed reservation makes entry into repair replay observable.
				write(t, filepath.Join(dir, continuationFile), "replay tripwire", 0600)
				if tc.name == "legacy" {
					remote.body = input.Body + "\n\n" + approvedDraftLink(*p.DraftIntent, p.CommitID, p.SpecPath)
					journal.Effects[0].Intent.Finalization = nil
					journal.Effects[1].Intent.Finalization = nil
					digest := digestBytes([]byte(remote.body))
					journal.Effects[1].Intent.Create.BodySHA256 = digest
					journal.Effects[1].Disposition.After.BodySHA256 = digest
					fixtureOK(os.Remove(filepath.Join(dir, repairedRequestFile)))
				} else {
					journal.Effects[1].Intent.Finalization.Locator = p.CommitID
				}
				for _, e := range journal.Effects {
					e.Disposition.IntentSHA256 = continuationDigest(e.Intent)
					fixtureOK(e.verify())
				}
				fixtureOK(replaceJSON(dir, publicationFile, ".publication-", &journal, true))
			case "stale preparation":
				journal.Prepared = &preparedCleanup{journal.cleanupBinding(p.CommitID), out.Candidate, p.BaseID}
				fixtureOK(replaceJSON(dir, publicationFile, ".publication-", journal, true))
			case "candidate evidence drift":
				path := filepath.Join(filepath.Dir(stream), implementationLog(len(repairCheckPlan)-1, "stdout"))
				saved := contents(t, path)
				t.Cleanup(func() { write(t, path, saved, 0600) })
				remote.drift = func(*publicationObservation) {
					if remote.probes == before+2 {
						write(t, path, saved+"changed", 0600)
					}
				}
			case "repair":
				write(t, stream, contents(t, stream)+"changed", 0600)
			case "body":
				remote.body += "changed"
			case "draft":
				remote.observation.IsDraft = false
			case "appendix":
				remote.drift = func(o *publicationObservation) { o.AppendixSHA256 = "" }
			case "head":
				remote.drift = func(o *publicationObservation) {
					if remote.probes == before+2 {
						o.Refs.Topic = p.CommitID
					}
				}
			case "local drift":
				remote.drift = func(*publicationObservation) {
					if remote.probes == before+2 {
						git(t, store, "update-ref", p.branchRef(), p.CommitID, strings.TrimSpace(git(t, store, "rev-parse", "HEAD")))
					}
				}
			case "observed later":
				remote.drift = func(o *publicationObservation) {
					if remote.probes == before+3 || remote.probes == before+4 {
						o.AppendixSHA256 = ""
					}
				}
			case "uncertain":
				remote.beforePush = func(g planningGit) { fixtureValue(g.output("update-ref", p.branchRef(), p.CommitID, out.Candidate)) }
			}
			body := remote.body
			got, err := finalizeManagedDraft(ctx, p.JobID, remote)
			action := reconcileDraft
			if tc.name == "legacy" {
				action = legacyDraftAction
				if got.Draft != remote.observation.Draft || !strings.Contains(contents(t, filepath.Join(dir, publicationBlockerFile)), legacyDraftHold) || !remote.observation.IsDraft {
					t.Fatal("missing legacy draft handoff")
				}
			}
			pushes := 1
			if tc.name == "uncertain" || tc.name == "observed later" {
				pushes++
				action = "Reconcile the recorded cleanup push by observation only. Do not push again."
			}
			if err == nil || got.Stage != tc.stage || !strings.Contains(got.Reason, tc.reason) || got.NextAction != action || remote.probes-before != tc.probes {
				t.Fatalf("unexpected refusal %+v, probes %d", got, remote.probes-before)
			}
			if tc.name == "uncertain" {
				git(t, remote.endpoint, "update-ref", p.branchRef(), out.Candidate, p.CommitID)
				retry, err := finalizeManagedDraft(ctx, p.JobID, remote)
				if err == nil || retry.Stage != "reconcile_cleanup" || retry.NextAction != action || retry.Effect.Outcome != "unresolved" {
					t.Fatalf("old ref cleared uncertainty: %+v", retry)
				}
			}
			if tc.name == "observed later" {
				var original publicationJournal
				fixtureOK(readJobJSON(dir, publicationFile, &original))
				if got.Effect.Outcome != "unresolved" || got.Effect.Reason == "" {
					t.Fatal("missing original uncertainty")
				}
				if retry, err := finalizeManagedDraft(ctx, p.JobID, remote); err == nil || retry.Stage != "reconcile_cleanup" {
					t.Fatalf("conflicting observation confirmed push: %+v", retry)
				}
				for range 2 {
					resumed := fixtureValue(finalizeManagedDraft(ctx, p.JobID, remote))
					if resumed.Stage != "ci_pending" || resumed.Effect.Outcome != "confirmed" || resumed.Final != got.Final {
						t.Fatalf("missing observed recovery: %+v", resumed)
					}
				}
				var saved publicationJournal
				fixtureOK(readJobJSON(dir, publicationFile, &saved))
				if !reflect.DeepEqual(original.Effects, saved.Effects) || len(saved.Reconciliations) != 2 || saved.Reconciliations[0].Result.Reason == "" || saved.Reconciliations[1].Result.Outcome != "confirmed" {
					t.Fatal("lost original intent, uncertainty or observation history")
				}
				fixtureOK(saved.verifyCleanupRecord())
				original.Effects[2].Disposition = nil
				original.Reconciliations = saved.Reconciliations
				if original.verifyCleanupRecord() == nil {
					t.Fatal("transplanted unresolved observations onto interrupted push")
				}
				original.Reconciliations = []cleanupObservation{original.cleanupObservation(0, saved.Reconciliations[1].Result.After, "")}
				fixtureOK(original.verifyCleanupRecord())
				if original.Effects[2].Disposition != nil {
					t.Fatal("interrupted push acquired an original disposition")
				}
				saved.Reconciliations[0], saved.Reconciliations[1] = saved.Reconciliations[1], saved.Reconciliations[0]
				if saved.verifyCleanupRecord() == nil {
					t.Fatal("accepted reordered cleanup observations")
				}
				var legacy publicationJournal
				fixtureOK(readJobJSON(dir, publicationFile, &legacy))
				e := &legacy.Effects[2]
				e.Intent.BindCleanupRead = false
				e.Disposition.CleanupReadSHA256 = ""
				e.Disposition.IntentSHA256 = continuationDigest(e.Intent)
				confirmed := legacy.Reconciliations[1].Result.After
				for _, tc := range []struct {
					defaultRef, reason string
				}{
					{confirmed.Refs.DefaultRef, "Git and GitHub must agree on the pinned open draft, repository, exact base and topic"},
					{"refs/heads/other-default", "default branch changed during publication"},
				} {
					failed := confirmed
					failed.Refs.Base, failed.Refs.GitBase = p.CommitID, p.CommitID
					failed.Refs.DefaultRef = tc.defaultRef
					first := cleanupObservation{Sequence: 1, Previous: continuationDigest(*e), Result: publicationDisposition{
						IntentSHA256: continuationDigest(e.Intent), After: failed, Outcome: "unresolved", Reason: tc.reason,
					}}
					first.Digest = continuationDigest(first)
					second := cleanupObservation{Sequence: 2, Previous: first.Digest, Result: publicationDisposition{
						IntentSHA256: continuationDigest(e.Intent), After: confirmed, Outcome: "confirmed",
					}}
					second.Digest = continuationDigest(second)
					legacy.Reconciliations = []cleanupObservation{first, second}
					writeJobRecord(t, dir, publicationFile, legacy)
					got, err := finalizeDraft(ctx, p.JobID, remote, true)
					if err != nil || got.Base != p.BaseID || got.Effect.Outcome != "confirmed" {
						t.Fatalf("historical cleanup lost equality confirmation after %q: %+v, %v", tc.reason, got, err)
					}
				}
			}
			if remote.pushes != pushes || remote.creationCount != 1 || remote.body != body {
				t.Fatal("unexpected publication effect")
			}
			checkLocalRemoteTripwire(t, tc.name, log)
		})
	}
}

func testRepairedDraftCI(t *testing.T, p approvedPlan, store string, result finalizationResult, raw string, remote *fixtureContinuationRemote) {
	t.Helper()
	var transcript map[string][]leadTranscriptEvent
	fixtureOK(decodeJobJSON([]byte(raw), &transcript))
	rows := transcript["final head"]
	g := planningGit{dir: store, bare: true}
	tree := strings.TrimSpace(fixtureValue(g.output("rev-parse", result.Final+"^{tree}")))
	merge := strings.TrimSpace(fixtureValue(g.input("Test merge\n", p.GitIdentity.environment(), "commit-tree", tree, "-p", p.BaseID, "-p", result.Final)))
	f := leadDeliveryFixture{store: store, oid: map[string]string{"B": p.BaseID, "C": result.Candidate, "F": result.Final, "M": merge}}
	repository := int(result.Draft.RepositoryID)
	pr := leadTranscriptPR{Number: int(result.Draft.Number), BaseRef: p.DraftIntent.BaseRef, HeadRef: p.branchRef()}

	for _, tc := range []struct {
		row          int
		source, want string
		drift        int
		complete     bool
		checkout     string
		wrongSuite   bool
	}{
		{0, "F", "passed", 1, false, "M", false},
		{0, "F", "passed", 2, false, "M", false},
		{0, "C", "unbound", 0, false, "M", false},
		{0, "F", "unbound", 0, false, "C", false},
		{1, "F", "actionable", 0, false, "M", false},
		{0, "F", "passed", 0, true, "M", false},
		{0, "F", "passed", 0, true, "F", false},
		{0, "F", "unbound", 0, false, "M", true},
	} {
		ci := *rows[tc.row].CI
		ci.RepositoryID, ci.Source = repository, tc.source
		ci.Gates = slices.Clone(ci.Gates)
		for n := range ci.Gates {
			ci.Gates[n].Source = tc.source
			ci.Gates[n].Checkout, ci.Gates[n].CheckoutStep.Output = tc.checkout, tc.checkout
		}
		if tc.row == 0 && tc.source == "F" {
			addReleaseGate(&ci, "F")
		}
		if tc.wrongSuite {
			// All gates passed, but one check belongs to another run's suite.
			ci.Gates[0].Suite = rows[1].CI.Suite
		}
		ci.RunPRs = []leadCIAssociation{{pr.Number, repository, repository, pr.BaseRef, pr.HeadRef, "B", tc.source}}
		ci.SuitePRs = slices.Clone(ci.RunPRs)
		start := remote.probes
		remote.drift = func(o *publicationObservation) {
			if remote.probes-start == tc.drift {
				o.Refs.Draft.Number++
			}
		}
		state := fixtureCheckEvidence(t, f, "B", "F", pr, ci, repository)
		sim := rawCIFixture(t, ciDelivery{Destination: *p.DraftIntent, Store: store, PR: result.Draft, Draft: &result.Effect.After.Refs.IsDraft, Original: p.BaseID, Base: p.BaseID, Head: result.Final}, merge)
		// The transcript remains an independent historical assertion. Exercise
		// the actual command with raw reads, never with the transcript verdict.
		if tc.checkout == "C" {
			sim.logs[21] = strings.Replace(sim.logs[21], merge, result.Candidate, 1)
		}
		if tc.row == 1 {
			sim.fail(1)
			sim.step(1, 5, "failure")
			sim.logs[21] += ciFailureLog
		}
		if tc.wrongSuite {
			sim.responses["check-runs/121"].(ciJSON)["check_suite"] = ciJSON{"id": 99}
		}
		h := draftHandoff{Policy: sim.Policy, Initial: result, Observation: result.Effect.After, Appendix: result.Appendix, Source: f.oid[ci.Source]}
		var output, diagnostic bytes.Buffer
		command := cli{ciReads: &sim.ciReads, in: bytes.NewReader(fixtureValue(json.Marshal(h))), out: &output, err: &diagnostic, finalRemote: remote}
		code := command.run([]string{"job", "verify-managed-draft-handoff", p.JobID})
		remote.drift = nil
		var decision struct {
			Eligible bool `json:"eligible"`
		}
		fixtureOK(decodeJobJSON(output.Bytes(), &decision))
		complete := decision.Eligible
		wantReads := 1
		if state == "passed" && tc.drift != 1 {
			wantReads++
		}
		t.Logf("source %s classification %s drift at read %d eligible %t: %s", tc.source, state, tc.drift, complete, diagnostic.String())
		if tc.drift > 0 && !strings.Contains(diagnostic.String(), []string{"", "post-CI observation", "immediate handoff observation"}[tc.drift]) {
			t.Fatal("drift missed its command re-entry", diagnostic.String())
		}
		if tc.complete {
			testBoundHandoffChanges(t, h)
		}
		if complete != (code == 0) {
			t.Fatal("command outcome disagrees with eligibility")
		}
		if state != tc.want || complete != tc.complete || remote.probes-start != wantReads {
			t.Fatalf("draft %d, source %s, drift %d: CI %s, handoff %t", pr.Number, tc.source, tc.drift, state, complete)
		}
	}
}

// Even a positive Lead classification cannot override contradictory fields.
func testBoundHandoffChanges(t *testing.T, valid draftHandoff) {
	t.Helper()
	for name, change := range map[string]func(*draftHandoff){
		"changed PR":   func(h *draftHandoff) { h.Observation.Refs.Draft.Number++ },
		"changed body": func(h *draftHandoff) { h.Observation.BodySHA256 = h.Initial.Digest },
		"changed link": func(h *draftHandoff) { h.Appendix += "changed" },
		"stale source": func(h *draftHandoff) { h.Source = h.Initial.Candidate },
		"unbound":      func(h *draftHandoff) { h.Disposition = "unbound" },
		"failed":       func(h *draftHandoff) { h.Disposition = "failed" },
		"pending":      func(h *draftHandoff) { h.Disposition = "pending" },
	} {
		h := valid
		change(&h)
		if h.verifyCI(valid.Observation) == nil {
			t.Errorf("accepted %s", name)
		}
	}
}

// Use the ordered managed check plan. The image stubs only prove invocation.
// Keep the local application assertion in the executable fixture.
func seedPrivateCheckInputs(t *testing.T, f fixture, brief *planningBrief) {
	t.Helper()
	git(t, f.root, "switch", "-q", "release")
	files := map[string]string{
		"go.mod": "module example.invalid/fixture\n", "go.sum": "",
		"main.go":      "package main\nfunc main() {}\n",
		"main_test.go": "package main\n",
		"README.md":    "[Guide](reviewed-spec.md)\n", "reviewed-spec.md": "# Guide\n",
		"plugins/.agents/plugins/marketplace.json": "{}", "plugins/wranglr/.codex-plugin/plugin.json": "{}",
		"plugins/wranglr/skills/example/SKILL.md": "# Fixture\n",
		"scripts/plugin-check/check.mjs":          "// fixture\n", "scripts/plugin-check/package.json": "{}", "scripts/plugin-check/package-lock.json": "{}",
		"scripts/check-cli-offline": "#!/bin/sh\ngit rev-parse HEAD || exit 19\nexec ./scripts/check-cli\n",
		"scripts/check-cli":         "#!/bin/sh\n" + managedTestSettings("").Checks[0].Argv[2] + "\n",
	}
	var names []string
	for name, data := range files {
		path := filepath.Join(f.root, name)
		fixtureOK(os.MkdirAll(filepath.Dir(path), 0700))
		mode := os.FileMode(0600)
		if strings.HasPrefix(name, "scripts/check-cli") {
			mode = 0700
		}
		write(t, path, data, mode)
		names = append(names, name)
	}
	commitPlanningFixture(t, f.root, "Tracked check inputs", names...)
	brief.BaseID = strings.TrimSpace(git(t, f.root, "rev-parse", "HEAD"))
	git(t, f.root, "switch", "-q", "main")
}
