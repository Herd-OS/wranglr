package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// Select the checks in the reverse of registration order.
var readmeCheckNames = []string{"readme-example", "readme-title"}
var readmeRunnerChecks = []implementationCheck{
	{"readme-title", []string{"/bin/sh", "-c", `grep -qx '# Guide' README.md || exit 7`}, []int{7}},
	{"readme-example", []string{"/bin/sh", "-c", `grep -qF "$1" README.md || exit 9`, "check", "Run: guide "}, []int{9, 11}},
}
var readmeFixes = []struct{ id, before, after, requirement, impact string }{
	{"run", "Run: guide boot", "Run: guide start", "Document guide start.", "The boot command does not exist."},
	{"port", "Port: 8000", "Port: 8080", "Use port 8080.", "Readers connect to the wrong service."},
}

const readmeSpec = "# README quick start\nDocument guide start. Use port 8080.\n"
const readmeBefore = "# Guide\nRun: guide boot\nPort: 8000\n"
const readmeAfter = "# Guide\nRun: guide start\nPort: 8080\n"

func readmeDecision(t *testing.T, p approvedPlan, out jobOutcome) preDraftDecision {
	t.Helper()
	var d preDraftDecision
	d.preDraftBinding = preDraftBinding{handoffDigest(p), ownerFixtureDigests(out)}
	d.continuationDecision = continuationDecision{
		OriginalJob: p.JobID, Candidate: out.Candidate, Decision: "Fix both README errors",
		PlanningSeconds: new(int64(2)), ScopeReason: "Both corrections are required by the approved quick start.",
		Requirement: "Document guide start. Use port 8080.",
	}
	d.Assignment = d.Requirement
	for _, review := range out.Reviews {
		for i, f := range review.Report.Findings {
			fix := readmeFixes[i]
			entry := continuationSelection{review.Pass, review.EvidenceSHA256, i, f.Location}
			d.Findings = append(d.Findings, entry)
			d.Groups = append(d.Groups, roundFindingGroup{
				ID: fix.id, Requirement: fix.requirement, Disposition: "blocker", Evidence: f.Observation,
				RepairPaths: []string{"README.md"}, Entries: []continuationSelection{entry},
				Triage: &roundTriage{Priority: "P2", Relation: "new"},
			})
		}
	}
	if len(d.Findings) != 2 {
		t.Fatal("expected two README blockers")
	}
	return d
}

func assertReadmePlan(t *testing.T, p approvedPlan, out jobOutcome, want []implementationCheck) {
	t.Helper()
	assertPrivateChecks(t, p, out)
	var record jobExecution
	fixtureOK(readJobJSON(p.directory(), jobRecordFile, &record))
	dir := filepath.Join(out.EvidenceDir, "implementation-1", "collect")
	receipt := fixtureValue(readCollectionReceipt(dir))
	trace := contents(t, filepath.Join(p.directory(), "compose-owner", "docker-trace"))
	if !reflect.DeepEqual(record.Implementation.Checks, want) || receipt.Checks == nil || receipt.Unrun == nil || len(receipt.Unrun) != 0 ||
		strings.Count(trace, "launch check\n") != len(want) || strings.Count(trace, "launch collect\n") != 1 ||
		fixtureValue(receipt.digest(t.Context(), dir)) != record.Implementation.Attempts[0].CollectionSHA256 {
		t.Fatal("incorrect project checks or collection ledger")
	}
	for i, c := range receipt.Checks {
		if !reflect.DeepEqual(c.Argv, want[i].Argv) || !c.InputsVerified || c.Status != "exit" {
			t.Fatal("wrong project command or inputs")
		}
	}
	for _, r := range out.Reviews {
		if strings.Count(trace, "review fixture "+r.Pass+" "+out.Candidate+" ") != 1 || !proposalDigest.MatchString(r.EvidenceSHA256) {
			t.Fatal("missing independent candidate review")
		}
	}
}

func TestManagedPreDraftProjectChecks(t *testing.T) {
	requireOwnerFixtureHost(t)
	for _, tc := range []struct {
		name                      string
		empty, failed, historical bool
	}{{name: "empty", empty: true}, {name: "ordered"}, {name: "failed", failed: true}, {name: "historical empty", empty: true, historical: true}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			gitPath := fixtureValue(exec.LookPath("git"))
			f, b := managedPlanningFixtureWithReviews(t, true, readmeCheckNames)
			want := []implementationCheck{readmeRunnerChecks[1], readmeRunnerChecks[0]}
			if tc.empty {
				b.RequiredChecks = []string{}
				want = []implementationCheck{}
			}
			log := installLocalRemoteTripwires(t, filepath.Join(f.base, "bin"), gitPath)
			b.DraftIntent = fixtureDraftIntent(b)
			b.Limits = planningLimits{new(int64(0)), new(int64(600)), grantRepair}
			var prepared preparedPlan
			planSuccess(t, b, &prepared, "prepare")
			writeDraft(t, prepared, readmeSpec)
			var review reviewProposal
			planSuccess(t, nil, &review, "review", prepared.JobID)
			if review.PreDraft == nil || review.PreDraftLimitation != "" || review.PreDraft.Slots != 1 {
				t.Fatalf("missing offer: %+v", review)
			}
			approval := planningApproval{
				Binding: review.Binding, Decision: "Owner approved quick start",
				Consumption:        planningConsumption{new(int64(0)), new(int64(2))},
				DraftOwnerResponse: "1", DraftReviewSHA256: draftReviewHash(review.DraftReviewSHA256),
			}
			if tc.historical {
				// Reproduce an already sealed all-blocker review. It remains
				// verifiable, but could never execute an empty private plan.
				old := prepared.preDraftReviewDigest(review.Binding, prepared.legacyPreDraftPolicy())
				approval.DraftReviewSHA256 = draftReviewHash(old)
				fixtureOK(replaceJSON(prepared.directory(), draftReviewFile, ".draft-reviewed-", reviewedDraft{review.Binding, old}, true))
				planFails(t, approval, "historical private repair requires the four frozen checks", "seal", prepared.JobID)
				fixtureValue(prepared.sealReviewed(approval, []byte(contents(t, review.Copy))))
			}
			var p approvedPlan
			planSuccess(t, approval, &p, "seal", prepared.JobID)
			dir := p.directory()
			write(t, filepath.Join(dir, "fixture-candidate"), readmeBefore, 0600)
			write(t, filepath.Join(dir, "fixture-review-fault"), "rounds-readme-original", 0600)
			if !tc.failed && !tc.historical {
				testPreDraftPrerequisites(t, p, func(t *testing.T, diagnostic string) {
					out, err := executeJobMode(ctx, "run", p.JobID, "--implement")
					if err == nil || !strings.Contains(err.Error(), diagnostic) || out.Outcome != "refused" {
						t.Fatalf("expected refusal %q, got %+v, %v", diagnostic, out, err)
					}
					for _, name := range []string{jobAttemptDir, jobRecordFile, "compose-owner"} {
						assertAbsent(t, filepath.Join(dir, name))
					}
					fixtureOK(unusedPrivateSlot(dir))
					assertNoReadmeDelivery(t, dir, log)
				})
			}
			requireJobState(t, f, p.JobID, "run", 0, ownerFindingsOutcome, "removed", "--implement")
			prior := requireJobState(t, f, p.JobID, "status", 0, ownerFindingsOutcome, "removed")
			assertReadmePlan(t, p, prior, want)
			d := readmeDecision(t, p, prior)
			if tc.historical {
				fixtureOK(p.verifyRoundGrant(dir))
				refusedPrivateWriter(t, p, d, "historical private repair requires the four frozen checks")
				assertNoReadmeDelivery(t, dir, log)
				return
			}
			requireDraftCollectRefusal(t, f, p, "the pre-draft grant forbids unresolved findings and alternate repair collection modes")
			assertNoReadmeDelivery(t, dir, log)
			blocked := new(fixtureContinuationRemote)
			if _, err := openManagedDraft(ctx, p.JobID, draftPublicationInput{Candidate: prior.Candidate, Title: "Guide", Body: "README update", Creator: "fixture"}, blocked); err == nil || blocked.probes+blocked.pushes+blocked.creationCount != 0 {
				t.Fatal("blocked original reached publication")
			}
			assertNoReadmeDelivery(t, dir, log)
			if !tc.failed {
				testPreDraftPrerequisites(t, p, func(t *testing.T, diagnostic string) {
					refusedPrivateWriter(t, p, d, diagnostic)
					assertNoReadmeDelivery(t, dir, log)
				})
			}
			settings := filepath.Join(p.Setup.Cookbook, composeSettingsFile)
			raw := contents(t, settings)
			write(t, settings, raw+"\n", 0600)
			refusedPrivateWriter(t, p, d, "verified")
			write(t, settings, raw, 0600)
			if !tc.empty && !tc.failed {
				testReadmePlanDrift(t, p, d)
			}
			var stdout, stderr bytes.Buffer
			writers := 0
			var child approvedPlan
			var terminal jobOutcome
			cmd := cli{in: bytes.NewReader(fixtureValue(json.Marshal(d))), out: &stdout, err: &stderr, preDraftWriter: func(ctx context.Context, op, id, mode string) (jobOutcome, error) {
				writers++
				child = fixtureValue(readSealedJob(filepath.Join(filepath.Dir(dir), id)))
				if child.Approval.Decision != approval.Decision || child.DraftIntent != nil || child.Limits.ValidationRepairs != "" || !child.RepairProof.PreDraft || !reflect.DeepEqual(p.RequiredChecks, child.RequiredChecks) {
					t.Fatal("child authority or selection changed")
				}
				after := readmeAfter
				if tc.failed {
					after = strings.Replace(after, "# Guide", "# Quick start", 1)
				}
				for k, v := range map[string]string{"candidate": after, "review-fault": "rounds-readme-final", "expected-baseline": prior.Candidate, "expected-start": prior.Candidate, "expected-assignment": d.writerAssignment()} {
					write(t, filepath.Join(child.directory(), "fixture-"+k), v, 0600)
				}
				var err error
				terminal, err = executeJobMode(ctx, op, id, mode)
				return terminal, err
			}}
			code := cmd.run([]string{"job", "repair-before-draft", p.JobID})
			if writers != 1 {
				t.Fatalf("repair writer count %d: %s", writers, stderr.String())
			}
			if tc.failed {
				if code == 0 || terminal.Validation != "check_failed" || terminal.LastAttempt != 1 || localFixtureCLI(f, nil, nil, "collect", p.JobID) == nil {
					t.Fatalf("failed correction escaped gate: %+v %s", terminal, stderr.String())
				}
				var closed continuationClosure
				fixtureOK(localFixtureCLI(f, nil, &closed, "close-reviewed-continuation", child.JobID))
				claim := fixtureValue(child.readOneOffClaim(dir))
				assertPrivateClaim(t, child, claim, d.localContinuationDecision)
				request := roundInspection{Ordinal: 1, Claim: claim.Claim, Closure: closed.Local.Closure,
					Predecessor: prior.Candidate, Candidate: terminal.Candidate, PlanningSeconds: new(int64(1)), Decision: roundAccept}
				if err := localFixtureCLI(f, request, nil, "close-reviewed-continuation", child.JobID, "--inspect"); err == nil ||
					!strings.Contains(err.Error(), "ineligible local terminal requires a bound stop") {
					t.Fatalf("failed check did not refuse acceptance at inspection: %v", err)
				}
				assertAbsent(t, filepath.Join(dir, localInspectionPin))
				assertNoReadmeDelivery(t, dir, log)
				request.Decision, request.Reason = roundStop, "ineligible_terminal"
				fixtureOK(localFixtureCLI(f, request, &closed, "close-reviewed-continuation", child.JobID, "--inspect"))
				if closed.Local.Disposition != roundStop || closed.Local.Reason != request.Reason ||
					localFixtureCLI(f, nil, nil, "collect", p.JobID) == nil {
					t.Fatal("failed correction did not remain stopped")
				}
				assertNoReadmeDelivery(t, dir, log)
				assertNoReadmeDelivery(t, child.directory(), log)
				return
			}
			if code != 0 {
				t.Fatal(stderr.String())
			}
			assertNoReadmeDelivery(t, dir, log)
			// Replay the frozen terminal, inspection and publication after logout.
			auth := fixtureValue(fixtureValue(p.currentCookbook()).boundComposeSettings()).AuthFile
			fixtureOK(os.Rename(auth, auth+".held"))
			defer func() { fixtureOK(os.Rename(auth+".held", auth)) }()
			requireJobState(t, f, p.JobID, "status", 0, ownerFindingsOutcome, "removed")
			var result preDraftResult
			fixtureOK(json.Unmarshal(stdout.Bytes(), &result))
			out, view := result.Terminal, result.Closure.Local
			assertReadmePlan(t, child, out, want)
			for i, r := range out.Reviews {
				if len(r.Report.Findings) != 0 || r.EvidenceSHA256 == prior.Reviews[i].EvidenceSHA256 {
					t.Fatal("stale or unresolved review")
				}
			}
			claim := fixtureValue(child.readOneOffClaim(dir))
			assertPrivateClaim(t, child, claim, d.localContinuationDecision)
			inspection := roundInspection{
				Ordinal: 1, Claim: claim.Claim, Closure: view.Closure, Predecessor: prior.Candidate,
				Candidate: out.Candidate, Patches: view.Patches, Scope: true, Exposure: true, Checks: true,
				Decision: roundAccept, PlanningSeconds: new(int64(1)),
			}
			_, _, err := localClosure(ctx, child, claim, func(_ jobOutcome, imported inspectedDelivery) error {
				store := imported.store
				if fixtureValue(implementationGitOutput(ctx, store, "show", out.Candidate+":README.md")) != readmeAfter || fixtureValue(implementationGitOutput(ctx, store, "diff", "--name-only", p.CommitID, out.Candidate, "--")) != "README.md\n" {
					t.Fatal("unexpected README or non-documentation change")
				}
				inspection.PreDraft = &preDraftAcceptance{Net: fixtureValue(preDraftNet(ctx, store, p.BaseID, out.Candidate)), Downstream: "Only the quick start instructions change.", Required: []string{}, Additional: []acceptanceCheck{}}
				entry := func(head string) string {
					return fixtureValue(implementationGitOutput(ctx, store, "ls-tree", "-z", head, "--", "README.md"))
				}
				for _, fix := range readmeFixes {
					inspection.Fixes = append(inspection.Fixes, roundFixEvidence{
						ID: fix.id, Disposition: "fixed", GroupSHA256: view.GroupDigests[fix.id], Path: "README.md",
						BeforeEntry: entry(prior.Candidate), AfterEntry: entry(out.Candidate),
						BeforeCode: fix.before, AfterCode: fix.after, Behavior: fix.requirement,
					})
				}
				return nil
			})
			fixtureOK(err)
			receipt := filepath.Join(out.EvidenceDir, "implementation-1", "collect", "collected.json")
			saved := contents(t, receipt)
			if tc.empty {
				if out.Validation != "no_checks_required" || !strings.Contains(review.PreDraft.Eligibility, out.Validation) {
					t.Fatal("empty plan status differs from the reviewed policy")
				}
				fixtureOK(os.Remove(receipt))
				if localFixtureCLI(f, inspection, nil, "close-reviewed-continuation", child.JobID, "--inspect") == nil {
					t.Fatal("accepted missing empty collection")
				}
				assertAbsent(t, filepath.Join(dir, localInspectionPin))
				write(t, receipt, saved, 0600)
			}
			var closed continuationClosure
			fixtureOK(localFixtureCLI(f, inspection, &closed, "close-reviewed-continuation", child.JobID, "--inspect"))
			if closed.Local.Disposition != roundAccept {
				t.Fatal("not accepted")
			}
			assertAbsent(t, filepath.Join(dir, publicationFile))
			assertAbsent(t, filepath.Join(dir, publicationBlockerFile))
			checkLocalRemoteTripwire(t, "inspection", log)
			var delivery deliveryResult
			fixtureOK(localFixtureCLI(f, nil, &delivery, "collect", p.JobID))
			if delivery.Candidate != out.Candidate || delivery.Validation != out.Validation || delivery.JobID != p.JobID {
				t.Fatal("wrong collected revision")
			}
			checkLocalRemoteTripwire(t, "through collection", log)
			remote, input := initialDraftFixture(t, f, p, out, delivery.DeliveryGitDir)
			body := input.Body + "\n\n" + approvedDraftLink(*p.DraftIntent, out.Candidate, p.SpecPath)
			input.Payload = &draftPayloadInspection{digestBytes([]byte(input.Title)), digestBytes([]byte(body))}
			t.Setenv("WRANGLR_TEST_PRIVATE_DRAFT_ENDPOINT", remote.endpoint)
			write(t, receipt, strings.ReplaceAll(saved, out.Candidate, prior.Candidate), 0600)
			if _, err := openManagedDraft(ctx, p.JobID, input, remote); err == nil || remote.probes != 0 {
				t.Fatal("stale collection reached publication")
			}
			write(t, receipt, saved, 0600)
			opened := fixtureValue(openManagedDraft(ctx, p.JobID, input, remote))
			if _, err := openManagedDraft(ctx, p.JobID, input, remote); err == nil || opened.After.Refs.GitTopic != out.Candidate || remote.pushes != 1 || remote.creationCount != 1 || remote.body != body {
				t.Fatal("wrong draft or repeated publication")
			}
		})
	}
}

func TestPreDraftReviewEligibility(t *testing.T) {
	requireOwnerFixtureHost(t)
	_, b := managedPlanningFixtureWithReviews(t, true, readmeCheckNames)
	b.DraftIntent = fixtureDraftIntent(b)
	b.Limits = planningLimits{new(int64(0)), new(int64(600)), grantRepair}
	for _, tc := range []struct {
		name       string
		selection  any
		diagnostic string
	}{
		{"omitted", nil, "required_checks"}, {"null", nil, "required_checks"}, {"invalid", "readme-title", "required_checks"},
		{"unresolved", []string{"unregistered"}, "unregistered"}, {"duplicate", []string{"readme-example", "readme-example"}, "distinct"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var input map[string]any
			fixtureOK(json.Unmarshal(fixtureValue(json.Marshal(b)), &input))
			if tc.name == "omitted" {
				delete(input, "required_checks")
			} else {
				input["required_checks"] = tc.selection
			}
			planFails(t, input, tc.diagnostic, "prepare")
		})
	}
	b.RequiredChecks = []string{}
	var p preparedPlan
	planSuccess(t, b, &p, "prepare")
	writeDraft(t, p, readmeSpec)
	book := fixtureValue((approvedPlan{preparedPlan: p}).currentCookbook())
	book.Config.ImplementationChecks[0].Argv = []string{"changed"}
	if err := p.checkPreDraftRunner(book, []implementationCheck{}); err == nil || !strings.Contains(err.Error(), "authenticated managed runner") {
		t.Fatalf("empty selection ignored conflicting runner settings: %v", err)
	}
	approval := reviewDraft(t, p)
	approval.DraftOwnerResponse = "1"
	forEachInvalidLogin(t, book, func(t *testing.T, diagnostic string) {
		planFails(t, approval, diagnostic, "seal", p.JobID)
		assertAbsent(t, filepath.Join(p.directory(), handoffFile))
		fixtureOK(unusedPrivateSlot(p.directory()))
		var review reviewProposal
		planSuccess(t, nil, &review, "review", p.JobID)
		if review.PreDraft != nil || !strings.Contains(review.PreDraftLimitation, diagnostic) ||
			review.RoundPolicy == nil || review.DraftReviewSHA256 != p.fallbackDraftReviewDigest(review.Binding) {
			t.Fatalf("login limitation or post-draft authority changed: %+v", review)
		}
		planFails(t, approval, "exact recorded draft review", "seal", p.JobID)
		// The fixture restores the login before cleanup. Only a fresh
		// production review may restore the original offer.
		t.Cleanup(func() {
			if reviewDraft(t, p).DraftReviewSHA256 != approval.DraftReviewSHA256 {
				t.Fatal("restored login did not restore the reviewed offer")
			}
		})
	})
	settings := filepath.Join(p.Setup.Cookbook, composeSettingsFile)
	raw := contents(t, settings)
	fixtureOK(os.Remove(settings))
	var unavailable reviewProposal
	planSuccess(t, nil, &unavailable, "review", p.JobID)
	if unavailable.PreDraft != nil || !strings.Contains(unavailable.PreDraftLimitation, composeSettingsFile) || unavailable.DraftReviewSHA256 == string(approval.DraftReviewSHA256) {
		t.Fatalf("runner limitation missing: %+v", unavailable)
	}
	planFails(t, approval, composeSettingsFile, "seal", p.JobID)
	write(t, settings, raw, 0600)
	planFails(t, approval, "exact recorded draft review", "seal", p.JobID)
	assertAbsent(t, filepath.Join(p.directory(), handoffFile))
	fixtureOK(unusedPrivateSlot(p.directory()))
}

func TestReviewedOrdinaryDraftFallback(t *testing.T) {
	requireOwnerFixtureHost(t)
	f, b := managedPlanningFixtureWithReviews(t, true, readmeCheckNames)
	log := installLocalRemoteTripwires(t, filepath.Join(f.base, "bin"), fixtureValue(exec.LookPath("git")))
	b.DraftIntent = fixtureDraftIntent(b)
	b.Limits = planningLimits{new(int64(0)), new(int64(600)), grantRepair}
	prepare := func(t *testing.T, historical bool) (preparedPlan, planningApproval) {
		t.Helper()
		var p preparedPlan
		planSuccess(t, b, &p, "prepare")
		if historical {
			p.Version = 1
			fixtureOK(saveJSON(p.directory(), "prepared.json", p))
			fixtureOK(saveJSON(p.directory(), draftPreparationFile, preparedDigest(p)))
		}
		writeDraft(t, p, readmeSpec)
		book := fixtureValue((approvedPlan{preparedPlan: p}).currentCookbook())
		auth := fixtureValue(book.boundComposeSettings()).AuthFile
		fixtureOK(os.Rename(auth, auth+".held"))
		defer func() { fixtureOK(os.Rename(auth+".held", auth)) }()
		var review reviewProposal
		planSuccess(t, nil, &review, "review", p.JobID)
		if review.PreDraft != nil || review.RoundPolicy == nil || *review.RoundPolicy != p.roundPolicy() ||
			!strings.Contains(review.PreDraftLimitation, "isolated native login file is missing") ||
			review.DraftReviewSHA256 == p.legacyRoundsDigest(review.Binding) {
			t.Fatalf("unexpected fallback review: %+v", review)
		}
		return p, planningApproval{
			Binding: review.Binding, Decision: "Owner approved quick start",
			Consumption:       planningConsumption{new(int64(0)), new(int64(2))},
			DraftReviewSHA256: draftReviewHash(review.DraftReviewSHA256),
		}
	}
	t.Run("local choice", func(t *testing.T) {
		p, approval := prepare(t, false)
		approval.DraftReviewSHA256 = ""
		var local approvedPlan
		planSuccess(t, approval, &local, "seal", p.JobID)
		planSuccess(t, approval, nil, "seal", p.JobID)
		_, _, err := admitJob(p.directory())
		fixtureOK(err)
		if _, allowed := local.draftAuthority(); allowed {
			t.Fatal("local choice granted draft authority")
		}
		assertAbsent(t, filepath.Join(p.directory(), draftDecisionFile))
	})
	t.Run("historical digest-only replay", func(t *testing.T) {
		p, approval := prepare(t, true)
		approval.DraftReviewSHA256 = draftReviewHash(p.legacyRoundsDigest(approval.Binding))
		seedHistoricalDraftSeal(t, p, approval)
		dir := p.directory()
		saved := contents(t, filepath.Join(dir, handoffFile))
		var old approvedPlan
		planSuccess(t, approval, &old, "seal", p.JobID)
		_, _, err := admitJob(dir)
		fixtureOK(err)
		delivery := ciDelivery{Destination: *p.DraftIntent, Decision: approval.Decision}
		fixtureOK(delivery.observationGrant(dir, old))
		if !old.hasDraftRounds() || contents(t, filepath.Join(dir, handoffFile)) != saved {
			t.Fatal("historical seal replay changed its policy or handoff")
		}
		assertAbsent(t, filepath.Join(dir, draftDecisionFile))
		assertAbsent(t, filepath.Join(dir, draftReviewFile))
	})

	p, ordinary := prepare(t, false)
	dir := p.directory()
	planFails(t, ordinary, "draft_owner_response", "seal", p.JobID)
	downgrade := ordinary
	downgrade.DraftReviewSHA256 = draftReviewHash(p.legacyRoundsDigest(ordinary.Binding))
	planFails(t, downgrade, "exact recorded draft review", "seal", p.JobID)
	ordinary.DraftOwnerResponse = "Open a draft PR"
	pin := filepath.Join(dir, draftReviewFile)
	savedPin := contents(t, pin)
	fixtureOK(os.Remove(pin))
	planFails(t, ordinary, "exact recorded draft review", "seal", p.JobID)
	write(t, pin, savedPin, 0600)
	decisionPath := filepath.Join(dir, draftDecisionFile)
	write(t, decisionPath, "{}", 0600)
	planFails(t, ordinary, "unsealed job has draft decision evidence", "seal", p.JobID)
	fixtureOK(os.Remove(decisionPath))
	bindingPath := filepath.Join(dir, sealBindingFile)
	write(t, bindingPath, "partial", 0600)
	planFails(t, ordinary, "unsealed job has private seal binding evidence", "seal", p.JobID)
	fixtureOK(os.Remove(bindingPath))
	assertAbsent(t, filepath.Join(dir, handoffFile))
	assertAbsent(t, filepath.Join(dir, draftDecisionFile))
	var sealed approvedPlan
	planSuccess(t, ordinary, &sealed, "seal", p.JobID)
	if got := fixtureValue(p.git().output("log", "-1", "--format=%s%n%b", sealed.CommitID)); got != "docs: add approved spec for "+strconv.Quote(p.PhaseID)+"\n\n" {
		t.Fatalf("unexpected public spec commit message: %q", got)
	}
	if sealed.hasPreDraftGrant() || sealed.draftDecisionEvidence().PreDraft != nil ||
		sealed.Approval.DraftOwnerResponse != ordinary.DraftOwnerResponse {
		t.Fatal("fallback seal changed the selected response or gained a private slot")
	}
	delivery := ciDelivery{Destination: *p.DraftIntent, Decision: ordinary.Decision}
	refuse := func(t *testing.T, diagnostic string) {
		t.Helper()
		out, err := executeJobMode(t.Context(), "run", p.JobID, "--implement")
		if err == nil || !strings.Contains(err.Error(), diagnostic) || out.Outcome != "refused" {
			t.Fatalf("expected refusal %q, got %+v, %v", diagnostic, out, err)
		}
		for _, name := range []string{jobAttemptDir, jobRecordFile, "compose-owner"} {
			assertAbsent(t, filepath.Join(dir, name))
		}
		assertNoReadmeDelivery(t, dir, log)
	}
	const sealMismatch = "private seal binding does not match the exact sealed approval"
	for _, tc := range []struct {
		name   string
		digest draftReviewHash
		unpin  bool
	}{
		{"handoff downgrade", downgrade.DraftReviewSHA256, false},
		{"historical impersonation without evidence", downgrade.DraftReviewSHA256, true},
		{"local impersonation with only a review pin", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, handoffFile)
			saved := contents(t, path)
			defer write(t, path, saved, 0600)
			if tc.unpin {
				fixtureOK(os.Remove(pin))
				defer write(t, pin, savedPin, 0600)
			}
			decision := contents(t, decisionPath)
			fixtureOK(os.Remove(decisionPath))
			defer write(t, decisionPath, decision, 0600)
			changed := sealed
			changed.Approval.DraftReviewSHA256 = tc.digest
			changed.Approval.DraftOwnerResponse = ""
			write(t, path, string(fixtureValue(json.Marshal(changed))), 0600)
			refuse(t, sealMismatch)
			planFails(t, changed.Approval, sealMismatch, "seal", p.JobID)
		})
	}
	t.Run("local impersonation with rewritten preparation", func(t *testing.T) {
		changed := sealed
		changed.Version = 1
		changed.DraftIntent = nil
		changed.Approval.DraftReviewSHA256 = ""
		changed.Approval.DraftOwnerResponse = ""
		for _, name := range []string{"prepared.json", handoffFile, draftPreparationFile} {
			path := filepath.Join(dir, name)
			defer write(t, path, contents(t, path), 0600)
		}
		fixtureOK(saveJSON(dir, "prepared.json", changed.preparedPlan))
		fixtureOK(saveJSON(dir, handoffFile, changed))
		fixtureOK(os.Remove(filepath.Join(dir, draftPreparationFile)))
		diagnostic := sealBindingFile + " already exists"
		refuse(t, diagnostic)
		planFails(t, changed.Approval, diagnostic, "seal", p.JobID)
	})
	for _, tc := range []struct{ name, binding string }{
		{"missing seal binding", ""},
		{"altered seal binding", digestBytes([]byte("different handoff")) + "\n"},
		{"torn seal binding", strings.TrimSuffix(contents(t, bindingPath), "\n")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saved := contents(t, bindingPath)
			defer write(t, bindingPath, saved, 0600)
			if tc.binding == "" {
				fixtureOK(os.Remove(bindingPath))
			} else {
				write(t, bindingPath, tc.binding, 0600)
			}
			refuse(t, sealMismatch)
			planFails(t, ordinary, sealMismatch, "seal", p.JobID)
		})
	}
	t.Run("interrupted seal", func(t *testing.T) {
		pending := filepath.Join(dir, pendingSeal)
		write(t, pending, contents(t, filepath.Join(dir, handoffFile)), 0600)
		defer func() { fixtureOK(os.Remove(pending)) }()
		refuse(t, "seal is incomplete")
		planFails(t, ordinary, "pending seal and approved handoff coexist", "seal", p.JobID)
	})
	t.Run("missing sealed owner response", func(t *testing.T) {
		path := filepath.Join(dir, handoffFile)
		saved := contents(t, path)
		defer write(t, path, saved, 0600)
		missing := sealed
		missing.Approval.DraftOwnerResponse = ""
		write(t, path, string(fixtureValue(json.Marshal(missing))), 0600)
		refuse(t, "draft_owner_response")
	})
	testDraftEvidencePrerequisites(t, sealed, func(t *testing.T, diagnostic string) {
		refuse(t, diagnostic)
		planFails(t, ordinary, diagnostic, "seal", p.JobID)
		if err := delivery.observationGrant(dir, sealed); err == nil || !strings.Contains(err.Error(), diagnostic) {
			t.Fatalf("delivery should refuse %q, got %v", diagnostic, err)
		}
	})
	planSuccess(t, ordinary, nil, "seal", p.JobID)
	fixtureOK(sealed.verifyRoundGrant(dir))
	fixtureOK(delivery.observationGrant(dir, sealed))
	write(t, filepath.Join(dir, "fixture-candidate"), readmeBefore, 0600)
	write(t, filepath.Join(dir, "fixture-review-fault"), "rounds-readme-original", 0600)
	out := requireJobState(t, f, p.JobID, "run", 0, ownerFindingsOutcome, "removed", "--implement")
	fixtureOK(unusedPrivateSlot(dir))
	assertNoReadmeDelivery(t, dir, log)
	t.Run("collection requires the original seal binding", func(t *testing.T) {
		saved := contents(t, bindingPath)
		defer write(t, bindingPath, saved, 0600)
		fixtureOK(os.Remove(bindingPath))
		for _, state := range []string{"missing", "altered"} {
			if state == "altered" {
				write(t, bindingPath, digestBytes([]byte("different handoff"))+"\n", 0600)
			}
			got, err := collectJob(t.Context(), p.JobID, collectOptions{forDraft: true})
			if err == nil || !strings.Contains(err.Error(), sealMismatch) || got != (deliveryResult{}) {
				t.Fatalf("collection with %s seal binding returned %+v, %v", state, got, err)
			}
			assertNoReadmeDelivery(t, dir, log)
		}
	})
	fixtureOK(os.Remove(pin))
	if _, err := collectJob(t.Context(), p.JobID, collectOptions{forDraft: true}); err == nil || !strings.Contains(err.Error(), "exact recorded draft review") {
		t.Fatalf("draft collection accepted a missing review: %v", err)
	}
	assertNoReadmeDelivery(t, dir, log)
	write(t, pin, savedPin, 0600)
	result := fixtureValue(collectJob(t.Context(), p.JobID, collectOptions{forDraft: true}))
	if result.Candidate != out.Candidate {
		t.Fatal("draft collection returned a different candidate")
	}
	assertAbsent(t, filepath.Join(dir, publicationFile))
	checkLocalRemoteTripwire(t, "authorized draft collection", log)
}

func testReadmePlanDrift(t *testing.T, p approvedPlan, d preDraftDecision) {
	t.Helper()
	path := filepath.Join(p.directory(), jobRecordFile)
	saved := contents(t, path)
	defer write(t, path, saved, 0600)
	for name, edit := range map[string]func([]implementationCheck){
		"order":         func(c []implementationCheck) { c[0], c[1] = c[1], c[0] },
		"argv":          func(c []implementationCheck) { c[0].Argv[0] = "/bin/false" },
		"failure exits": func(c []implementationCheck) { c[0].FailureExits = []int{3} },
	} {
		t.Run(name, func(t *testing.T) {
			var r jobExecution
			fixtureOK(json.Unmarshal([]byte(saved), &r))
			edit(r.Implementation.Checks)
			write(t, path, string(fixtureValue(json.Marshal(r))), 0600)
			refusedPrivateWriter(t, p, d, "frozen validation plan")
		})
	}
}

func assertNoReadmeDelivery(t *testing.T, dir, log string) {
	t.Helper()
	for _, name := range []string{"delivery.git", preDraftCollectionPin, publicationFile, publicationBlockerFile, managedDraftStopSummaryFile} {
		assertAbsent(t, filepath.Join(dir, name))
	}
	checkLocalRemoteTripwire(t, "refused or private operation", log)
}

func forEachInvalidLogin(t *testing.T, book cookbook, check func(*testing.T, string)) {
	t.Helper()
	auth := fixtureValue(book.boundComposeSettings()).AuthFile
	t.Run("missing login", func(t *testing.T) {
		fixtureOK(os.Rename(auth, auth+".held"))
		defer func() { fixtureOK(os.Rename(auth+".held", auth)) }()
		check(t, "isolated native login file is missing")
	})
	t.Run("unsafe login", func(t *testing.T) {
		fixtureOK(os.Chmod(auth, 0644))
		defer func() { fixtureOK(os.Chmod(auth, 0600)) }()
		check(t, "isolated native login file is unsafe")
	})
}

func testPreDraftPrerequisites(t *testing.T, p approvedPlan, refuse func(*testing.T, string)) {
	t.Helper()
	forEachInvalidLogin(t, fixtureValue(p.currentCookbook()), refuse)
	testDraftEvidencePrerequisites(t, p, refuse)
}

func testDraftEvidencePrerequisites(t *testing.T, p approvedPlan, refuse func(*testing.T, string)) {
	t.Helper()
	for _, tc := range []struct {
		name, file, diagnostic string
		change                 func(string) string
	}{
		{"missing decision", draftDecisionFile, "read sealed draft decision evidence", nil},
		{"changed decision", draftDecisionFile, "sealed draft decision evidence differs", func(raw string) string {
			return strings.Replace(raw, p.Approval.Decision, "a different owner decision", 1)
		}},
		{"missing review", draftReviewFile, "exact recorded draft review", nil},
		{"changed review binding", draftReviewFile, "exact recorded draft review", func(raw string) string {
			return strings.Replace(raw, p.Approval.Binding.SHA256, digestBytes([]byte("different spec")), 1)
		}},
		{"changed review digest", draftReviewFile, "exact recorded draft review", func(raw string) string {
			return strings.Replace(raw, string(p.Approval.DraftReviewSHA256), p.legacyRoundsDigest(p.Approval.Binding), 1)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(p.directory(), tc.file)
			raw := contents(t, path)
			defer write(t, path, raw, 0600)
			if tc.change == nil {
				fixtureOK(os.Remove(path))
			} else {
				write(t, path, tc.change(raw), 0600)
			}
			refuse(t, tc.diagnostic)
		})
	}
}
