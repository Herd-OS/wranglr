package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func fixtureNonblockingTriage(p approvedPlan, out jobOutcome) nonblockingTriage {
	d := nonblockingTriage{JobID: p.JobID, HandoffSHA256: handoffDigest(p), Attempt: 1, Candidate: out.Candidate, Reviews: ownerFixtureDigests(out)}
	for _, r := range out.Reviews {
		for n, f := range r.Report.Findings {
			if len(d.Groups) == n {
				disposition := "deferred"
				if n == 1 {
					disposition = "dismissed"
				}
				d.Groups = append(d.Groups, roundFindingGroup{
					ID: disposition, Requirement: "Readiness only.", Disposition: disposition,
					Evidence: "Private reason for " + disposition, Triage: &roundTriage{Priority: "P3", Relation: "new"},
				})
			}
			d.Groups[n].Entries = append(d.Groups[n].Entries, continuationSelection{r.Pass, r.EvidenceSHA256, n, f.Location})
		}
	}
	return d
}

func runInitialDraftFixtureCLI(t *testing.T, id string, remote initialDraftRemote, raw string) (publicationDisposition, error) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	c := cli{in: strings.NewReader(raw), out: &stdout, err: &stderr}
	var result publicationDisposition
	if code := c.openManagedDraft(id, remote); code != 0 {
		if stdout.Len() != 0 {
			t.Fatalf("refused draft printed output: %s", &stdout)
		}
		return result, errors.New(stderr.String())
	}
	err := json.Unmarshal(stdout.Bytes(), &result)
	return result, err
}

func TestJobCollectNonblocking(t *testing.T) {
	requireOwnerFixtureHost(t)
	f, brief := managedPlanningFixtureWithReviews(t, true, []string{"verify", "literal"})
	brief.DraftIntent = fixtureDraftIntent(brief)
	brief.Limits = planningLimits{CorrectionsPerCategory: new(int64(0)), ActiveSeconds: new(int64(142))}
	var prepared preparedPlan
	planSuccess(t, brief, &prepared, "prepare")
	writeDraft(t, prepared, fixtureSpec)
	approval := reviewDraft(t, prepared)
	approval.DraftOwnerResponse = "1"
	approval.Consumption = planningConsumption{new(int64(1)), new(int64(22))}
	var p approvedPlan
	planSuccess(t, approval, &p, "seal", prepared.JobID)
	dir := p.directory()
	write(t, filepath.Join(dir, "fixture-candidate"), "final", 0600)
	write(t, filepath.Join(dir, "fixture-review-fault"), "nonblocking-findings", 0600)
	requireJobState(t, f, p.JobID, "run", 0, ownerFindingsOutcome, "removed", "--implement")
	out := requireJobState(t, f, p.JobID, "status", 0, ownerFindingsOutcome, "removed")
	decision := fixtureNonblockingTriage(p, out)
	if len(decision.Groups) != 2 || len(decision.Groups[0].Entries) != 2 || out.Validation != "passed" {
		t.Fatal("expected duplicate concern and second finding after passing checks")
	}
	path := filepath.Join(f.base, "triage.json")
	store := filepath.Join(dir, "delivery.git")
	save := func(d nonblockingTriage) { write(t, path, string(fixtureValue(json.Marshal(d))), 0600) }
	refuse := func(t *testing.T) {
		t.Helper()
		data, diag, code := runCollectCLI(t, f, p.JobID, "--nonblocking-triage", path)
		if code != 1 || len(data) != 0 || strings.Contains(diag, "Private reason") {
			t.Fatalf("collection not safely refused: %d %s %s", code, data, diag)
		}
		assertAbsent(t, store)
	}
	for name, change := range map[string]func(*nonblockingTriage){
		"empty pass":             func(d *nonblockingTriage) { delete(d.Reviews, "complexity") },
		"stale attempt":          func(d *nonblockingTriage) { d.Attempt++ },
		"missing entry":          func(d *nonblockingTriage) { d.Groups[0].Entries = d.Groups[0].Entries[:1] },
		"duplicate entry":        func(d *nonblockingTriage) { d.Groups[1].Entries = append(d.Groups[1].Entries, d.Groups[0].Entries[0]) },
		"altered location":       func(d *nonblockingTriage) { d.Groups[0].Entries[0].Location.Position = new("2") },
		"unsupported":            func(d *nonblockingTriage) { d.Groups[0].Disposition = "nonblocking" },
		"blocker":                func(d *nonblockingTriage) { d.Groups[0].Triage.Priority = "P1"; d.Groups[0].Disposition = "blocker" },
		"uncertain":              func(d *nonblockingTriage) { d.Groups[0].Disposition = "uncertain" },
		"unverified requirement": func(d *nonblockingTriage) { d.Groups[0].Requirement = "Unapproved behavior" },
	} {
		t.Run(name, func(t *testing.T) {
			d := fixtureNonblockingTriage(p, out)
			change(&d)
			save(d)
			refuse(t)
		})
	}
	save(decision)
	t.Run("omitted zero index", func(t *testing.T) {
		raw := contents(t, path)
		t.Cleanup(func() { write(t, path, raw, 0600) })
		write(t, path, strings.Replace(raw, `"finding":0,`, "", 1), 0600)
		refuse(t)
	})
	collect := filepath.Join(out.EvidenceDir, "implementation-1", "collect")
	t.Run("failed check", func(t *testing.T) {
		file := filepath.Join(collect, "collected.json")
		raw := contents(t, file)
		t.Cleanup(func() { write(t, file, raw, 0600) })
		receipt := fixtureValue(readCollectionReceipt(collect))
		receipt.Checks[len(receipt.Checks)-1].Exit = json.RawMessage("1")
		writeJobRecord(t, collect, "collected.json", receipt)
		refuse(t)
	})
	t.Run("incomplete coverage", func(t *testing.T) {
		file := filepath.Join(out.Reviews[0].Evidence, "result.json")
		raw := contents(t, file)
		t.Cleanup(func() { write(t, file, raw, 0600) })
		report := *out.Reviews[0].Report
		report.Coverage = "incomplete"
		report.Gaps = []reviewGap{{Scope: "changed path", Reason: "not inspected"}}
		writeJobRecord(t, out.Reviews[0].Evidence, "result.json", report)
		refuse(t)
	})
	for name, file := range map[string]string{
		"cleanup":        filepath.Join(dir, jobCleanupFile),
		"checks":         filepath.Join(collect, "collected.json"),
		"check log":      filepath.Join(collect, implementationLog(0, "stdout")),
		"empty report":   filepath.Join(out.Reviews[0].Evidence, "result.json"),
		"finding report": filepath.Join(out.Reviews[1].Evidence, "result.json"),
	} {
		t.Run(name, func(t *testing.T) {
			raw := contents(t, file)
			t.Cleanup(func() { write(t, file, raw, 0600) })
			if name == "check log" {
				write(t, file, raw+"changed", 0600)
			} else {
				fixtureOK(os.Remove(file))
			}
			refuse(t)
		})
	}
	data, diag, code := runCollectCLI(t, f, p.JobID, "--nonblocking-triage", path)
	if code != 0 || strings.Contains(string(data), "Private") {
		t.Fatalf("collect: %d %s %s", code, data, diag)
	}
	var result deliveryResult
	fixtureOK(json.Unmarshal(data, &result))
	if result.Outcome != ownerFindingsOutcome || result.Candidate != out.Candidate || result.OwnerAcceptanceReceipt != "" {
		t.Fatal(result)
	}
	assertDeliveryGit(t, result, p)
	fixtureOK(os.Remove(path)) // Publication must use the installed private decision.
	after := requireJobState(t, f, p.JobID, "status", 0, ownerFindingsOutcome, "removed")
	if !reflect.DeepEqual(after.Reviews, out.Reviews) {
		t.Fatal("collection changed raw reviews")
	}
	if _, _, err := verifyContinuationCollection(dir, p, out); err == nil {
		t.Fatal("ordinary receipt admitted outside initial draft")
	}
	remote, input := initialDraftFixture(t, f, p, out, store)
	public := input.Findings
	input.Findings = nil
	body := input.Body + "\n\n" + approvedDraftLink(*p.DraftIntent, p.CommitID, p.SpecPath)
	input.Payload = &draftPayloadInspection{digestBytes([]byte(input.Title)), digestBytes([]byte(body))}
	localFailure := func(t *testing.T, raw, reason string) {
		t.Helper()
		if _, err := runInitialDraftFixtureCLI(t, p.JobID, remote, raw); err == nil ||
			!strings.Contains(err.Error(), reason) || remote.probes != 0 || remote.pushes != 0 || remote.created {
			t.Fatalf("local failure crossed publication boundary or missed %q: %v %+v", reason, err, remote)
		}
		assertAbsent(t, filepath.Join(dir, publicationFile))
	}
	draftJSON := func(i draftPublicationInput) string { return string(fixtureValue(json.Marshal(i))) }
	proposal := draftJSON(input)
	for name, test := range map[string]struct{ raw, reason string }{
		"duplicate title":         {strings.Replace(proposal, `"title":`, `"title":"Uninspected title","title":`, 1), "duplicate JSON key"},
		"escaped duplicate title": {strings.Replace(proposal, `"title":`, `"tit\u006ce":"Uninspected title","title":`, 1), "duplicate JSON key"},
		"duplicate inspection":    {strings.Replace(proposal, `"scope_verified":`, `"scope_verified":false,"scope_verified":`, 1), "duplicate JSON key"},
		"aliased title":           {strings.Replace(proposal, `"title":`, `"Title":`, 1), "noncanonical JSON key"},
		"aliased payload digest":  {strings.Replace(proposal, `"body_sha256":`, `"body_\u017fha256":`, 1), "noncanonical JSON key"},
	} {
		t.Run(name, func(t *testing.T) { localFailure(t, test.raw, test.reason) })
	}
	for name, change := range map[string]func(*draftPublicationInput){
		"unexpected public findings": func(i *draftPublicationInput) { i.Findings = public },
		"stale title":                func(i *draftPublicationInput) { i.Title += " Private reason" },
		"stale body":                 func(i *draftPublicationInput) { i.Body += " Private note" },
		"wrong candidate":            func(i *draftPublicationInput) { i.Candidate = p.CommitID },
		"missing inspection":         func(i *draftPublicationInput) { i.Payload = nil },
	} {
		t.Run(name, func(t *testing.T) { bad := input; change(&bad); localFailure(t, draftJSON(bad), "") })
	}
	receiptPath := filepath.Join(store, continuationCollectionFile)
	raw := contents(t, receiptPath)
	fixtureOK(os.Remove(receiptPath))
	localFailure(t, proposal, "read exact collection receipt")
	write(t, receiptPath, strings.Replace(raw, "Private reason", "changed rationale", 1), 0600)
	localFailure(t, proposal, "installed nonblocking collection pin")
	write(t, receiptPath, raw, 0600)
	t.Run("different collection mode", func(t *testing.T) {
		t.Cleanup(func() { write(t, receiptPath, raw, 0600) })
		var receipt continuationCollection
		fixtureOK(readJobJSON(store, continuationCollectionFile, &receipt))
		receipt.Mode, receipt.Nonblocking = "for-draft", nil
		writeJobRecord(t, store, continuationCollectionFile, receipt)
		legacy := input
		legacy.Findings, legacy.Payload = public, nil
		localFailure(t, draftJSON(legacy), "installed nonblocking collection pin")
		if _, _, err := verifyContinuationCollection(dir, p, out); err == nil || !strings.Contains(err.Error(), "installed nonblocking collection pin") {
			t.Fatalf("relabeled receipt admitted by shared verifier: %v", err)
		}
		pin := filepath.Join(store, nonblockingCollectionPinFile)
		originalPin := contents(t, pin)
		t.Cleanup(func() { write(t, pin, originalPin, 0600) })
		fixtureOK(os.Remove(pin))
		localFailure(t, draftJSON(legacy), "installed collection mode")
		if _, _, err := verifyContinuationCollection(dir, p, out); err == nil || !strings.Contains(err.Error(), "installed collection mode") {
			t.Fatalf("relabeled receipt with missing pin admitted by shared verifier: %v", err)
		}
	})
	t.Run("missing or malformed pin", func(t *testing.T) {
		pin := filepath.Join(store, nonblockingCollectionPinFile)
		original := contents(t, pin)
		t.Cleanup(func() { write(t, pin, original, 0600) })
		fixtureOK(os.Remove(pin))
		localFailure(t, proposal, "read nonblocking collection pin")
		write(t, pin, "{", 0600)
		localFailure(t, proposal, "decode nonblocking collection pin")
	})
	t.Run("stale terminal evidence", func(t *testing.T) {
		path := filepath.Join(dir, jobRecordFile)
		original := contents(t, path)
		t.Cleanup(func() { write(t, path, original, 0600) })
		var record jobExecution
		fixtureOK(readJobJSON(dir, jobRecordFile, &record))
		// The installed receipt and pin still agree, and the finished job
		// still passes ordinary status replay. The pinned terminal digest is stale.
		record.Diagnostic += " Changed terminal record."
		writeJobRecord(t, dir, jobRecordFile, record)
		localFailure(t, proposal, "nonblocking collection terminal evidence changed")
	})
	ownerPath := filepath.Join(store, ownerAcceptanceReceiptFile)
	write(t, ownerPath, "{}", 0600)
	localFailure(t, proposal, "")
	fixtureOK(os.Remove(ownerPath))
	grant := filepath.Join(dir, draftDecisionFile)
	originalGrant := contents(t, grant)
	fixtureOK(os.Remove(grant))
	localFailure(t, proposal, "")
	write(t, grant, originalGrant, 0600)
	handoff := filepath.Join(dir, handoffFile)
	original := contents(t, handoff)
	wrong := *p.DraftIntent
	wrong.TopicRef = "refs/heads/other"
	changed := p
	changed.DraftIntent = &wrong
	write(t, handoff, string(fixtureValue(json.Marshal(changed))), 0600)
	localFailure(t, proposal, "")
	write(t, handoff, original, 0600)
	refs := func(dir string) string {
		return git(t, dir, "for-each-ref", "--format=%(objectname) %(refname)")
	}
	sourceRefs, deliveryRefs := refs(f.root), refs(store)
	target := remote.advance(t, "base-only.txt")
	if _, err := (planningGit{dir: store, bare: true}).output("cat-file", "-e", target); err == nil {
		t.Fatal("advanced base is already in the delivery store")
	}
	// Legitimate JSON may omit public findings and escape a canonical field name.
	valid := strings.Replace(proposal, `,"open_findings":null`, "", 1)
	valid = strings.Replace(valid, `"title":`, `"tit\u006ce":`, 1)
	opened, err := runInitialDraftFixtureCLI(t, p.JobID, remote, "\n"+valid+"\n")
	if err != nil || remote.pushes != 1 || !reflect.DeepEqual(remote.oldValues, []string{""}) || remote.creationCount != 1 || remote.body != body {
		t.Fatalf("draft publication: %v, pushes %d, old tips %q, creates %d, body %q", err, remote.pushes, remote.oldValues, remote.creationCount, remote.body)
	}
	dest := *p.DraftIntent
	if git(t, remote.endpoint, "rev-parse", dest.BaseRef, dest.TopicRef) != target+"\n"+out.Candidate+"\n" {
		t.Fatal("remote refs differ from the advanced base and exact candidate")
	}
	if refs(f.root) != sourceRefs || refs(store) != deliveryRefs {
		t.Fatal("publication changed source or delivery refs")
	}
	journal, draft, _, err := readOriginalDraft(dir, p, out.Candidate)
	if err != nil {
		t.Fatalf("read confirmed publication: %v", err)
	}
	push, create := journal.Effects[0], journal.Effects[1]
	if push.Intent.Kind != "push" || push.Intent.Old != "" || push.Intent.Before.Refs.GitTopic != "" ||
		push.Disposition.After.Refs.GitTopic != out.Candidate || create.Intent.Kind != "create" ||
		create.Intent.Old != out.Candidate || create.Intent.Before.Refs.GitTopic != out.Candidate {
		t.Fatal("journal does not record the creation-only push and subsequent draft creation")
	}
	for _, effect := range journal.Effects {
		if effect.Intent.Base != p.BaseID || effect.Intent.Destination != dest || effect.Intent.New != out.Candidate ||
			*effect.Intent.Outgoing != input.Outgoing || effect.Disposition.Outcome != "confirmed" {
			t.Fatalf("changed or unconfirmed publication effect: %+v", effect)
		}
	}
	for _, stage := range []struct {
		name, previous string
		observation    publicationObservation
	}{
		{"push-before", p.BaseID, push.Intent.Before},
		{"push-after", target, push.Disposition.After},
		{"create-before", target, create.Intent.Before},
		{"create-after", target, create.Disposition.After},
	} {
		proof := stage.observation.Proof
		if stage.observation.Refs.GitBase != target || proof == nil || proof.Stage != stage.name ||
			proof.Previous != stage.previous || proof.Observed != target || proof.Tip != out.Candidate ||
			proof.Tree != push.Intent.Before.Proof.Tree {
			t.Fatalf("incorrect proof for %s: %+v", stage.name, proof)
		}
	}
	if !reflect.DeepEqual(opened, *create.Disposition) || draft != remote.observation.Draft ||
		opened.After.Refs.Base != target || opened.After.Refs.Topic != out.Candidate || opened.After.Refs.GitTopic != out.Candidate ||
		opened.After.Proof.Response != target || opened.After.Title != input.Title ||
		opened.After.BodySHA256 != input.Payload.BodySHA256 || opened.After.AppendixSHA256 != p.Approval.Binding.SHA256 {
		t.Fatalf("incorrect confirmed draft: %+v", opened)
	}
}

func TestJobCollectNonblockingWithoutGrant(t *testing.T) {
	f, p, out, _ := newOwnerFindingsJob(t, "owner-findings")
	path := filepath.Join(f.base, "triage.json")
	write(t, path, string(fixtureValue(json.Marshal(fixtureNonblockingTriage(p, out)))), 0600)
	if _, diag, code := runCollectCLI(t, f, p.JobID, "--nonblocking-triage", path); code != 0 {
		t.Fatal(diag)
	}
	remote := new(fixtureContinuationRemote)
	if _, err := openManagedDraft(t.Context(), p.JobID, draftPublicationInput{Candidate: out.Candidate}, remote); err == nil || remote.probes != 0 || remote.pushes != 0 || remote.created {
		t.Fatalf("collection granted publication: %v", err)
	}
}

func TestJobCollectNonblockingRefusesValidationRepair(t *testing.T) {
	requireOwnerFixtureHost(t)
	for _, mode := range []string{"for-draft", "owner-acceptance"} {
		t.Run(mode, func(t *testing.T) {
			f, brief := managedPlanningFixtureWithReviews(t, true, repairCheckNames)
			brief.DraftIntent = fixtureDraftIntent(brief)
			brief.Limits = planningLimits{
				CorrectionsPerCategory: new(int64(0)), ActiveSeconds: new(int64(622)), ValidationRepairs: grantRepair,
			}
			var prepared preparedPlan
			planSuccess(t, brief, &prepared, "prepare")
			writeDraft(t, prepared, validationFixtureSpec)
			approval := reviewDraft(t, prepared)
			// Legacy delivery modes remain available on the prior grant.
			approval.DraftReviewSHA256 = draftReviewHash(prepared.legacyRoundsDigest(approval.Binding))
			approval.DraftOwnerResponse = "1"
			approval.Consumption = planningConsumption{new(int64(1)), new(int64(22))}
			seedHistoricalDraftSeal(t, prepared, approval)
			var p approvedPlan
			planSuccess(t, approval, &p, "seal", prepared.JobID)
			dir := p.directory()
			store := filepath.Join(dir, "delivery.git")
			write(t, filepath.Join(dir, "fixture-validation"), "fixed", 0600)
			write(t, filepath.Join(dir, "fixture-review-fault"), "validation-repair-findings", 0600)
			requireJobState(t, f, p.JobID, "run", 0, ownerFindingsOutcome, "removed", "--implement")
			out := requireJobState(t, f, p.JobID, "status", 0, ownerFindingsOutcome, "removed")
			var record jobExecution
			fixtureOK(readJobJSON(dir, jobRecordFile, &record))
			if out.LastAttempt != 2 || out.Validation != "passed" || len(record.Implementation.Attempts) != 2 ||
				len(out.Reviews) != len(reviewPasses) || len(out.Reviews[2].Report.Findings) != 1 {
				t.Fatalf("expected findings on a passing repair: %+v", out)
			}
			first, final := record.Implementation.Attempts[0], record.Implementation.Attempts[1]
			if first.Validation != "check_failed" || first.Candidate == final.Candidate || final.Candidate != out.Candidate {
				t.Fatalf("expected a distinct failed predecessor before %s", out.Candidate)
			}
			path := filepath.Join(f.base, "triage.json")
			decision := fixtureNonblockingTriage(p, out)
			decision.Groups[0].Requirement = "Preserve the assertion that an interruption during readiness prevents\ninstallation."
			for _, attempt := range []int{1, out.LastAttempt} {
				decision.Attempt = attempt
				write(t, path, string(fixtureValue(json.Marshal(decision))), 0600)
				if data, diag, code := runCollectCLI(t, f, p.JobID, "--nonblocking-triage", path); code != 1 || len(data) != 0 ||
					!strings.Contains(diag, "one-attempt initial candidate") {
					t.Fatalf("nonblocking repair collection accepted attempt %d: %d %s %s", attempt, code, data, diag)
				}
				assertAbsent(t, store)
			}

			options := []string{p.JobID, "--" + mode}
			if mode == "owner-acceptance" {
				decision := ownerAcceptance{
					Version: 1, Decision: "accept_unresolved_findings", JobID: p.JobID, Candidate: out.Candidate, Reviews: ownerFixtureDigests(out),
				}
				options = append(options, saveOwnerFixtureDecision(t, f, decision))
			}
			data, diag, code := runCollectCLI(t, f, options...)
			var result deliveryResult
			wantDir := filepath.Join(record.implementationAttemptDir(out.LastAttempt), "collect")
			if code != 0 || json.Unmarshal(data, &result) != nil || result.CollectionDir != wantDir || result.Candidate != out.Candidate {
				t.Fatalf("%s collection did not use the final candidate: %d %s %s", mode, code, data, diag)
			}
			remote, input := initialDraftFixture(t, f, p, out, store)
			raw := string(fixtureValue(json.Marshal(input)))
			localRefusal := func(t *testing.T, raw, diagnostic string) {
				t.Helper()
				_, err := runInitialDraftFixtureCLI(t, p.JobID, remote, raw)
				if err == nil || !strings.Contains(err.Error(), diagnostic) || remote.probes != 0 || remote.pushes != 0 || remote.created {
					t.Fatalf("expected local refusal containing %q: %v %+v", diagnostic, err, remote)
				}
			}
			if mode == "owner-acceptance" {
				var receipt ownerAcceptanceReceipt
				fixtureOK(readJobJSON(store, ownerAcceptanceReceiptFile, &receipt))
				if receipt.Attempt != out.LastAttempt || receipt.CollectionSHA256 != final.CollectionSHA256 ||
					receipt.ManifestSHA256 != final.ReviewManifestSHA256 || receipt.Decision.Candidate != out.Candidate {
					t.Fatalf("owner acceptance did not bind the final attempt: %+v", receipt)
				}
				localRefusal(t, raw, "read exact collection receipt")
				return
			}
			t.Run("predecessor receipt", func(t *testing.T) {
				path := filepath.Join(store, continuationCollectionFile)
				original := contents(t, path)
				t.Cleanup(func() { write(t, path, original, 0600) })
				var receipt continuationCollection
				fixtureOK(readJobJSON(store, continuationCollectionFile, &receipt))
				receipt.Result.CollectionDir = filepath.Join(record.implementationAttemptDir(1), "collect")
				writeJobRecord(t, store, continuationCollectionFile, receipt)
				localRefusal(t, raw, "collection receipt does not bind")
			})
			t.Run("changed predecessor evidence", func(t *testing.T) {
				path := filepath.Join(record.implementationAttemptDir(1), "collect", implementationLog(3, "stderr"))
				original := contents(t, path)
				t.Cleanup(func() { write(t, path, original, 0600) })
				write(t, path, original+"changed", 0600)
				localRefusal(t, raw, "")
			})
			t.Run("changed final review", func(t *testing.T) {
				path := filepath.Join(out.Reviews[2].Evidence, "result.json")
				original := contents(t, path)
				t.Cleanup(func() { write(t, path, original, 0600) })
				write(t, path, strings.Replace(original, out.Candidate, first.Candidate, 1), 0600)
				localRefusal(t, raw, "")
			})
			t.Run("nonblocking draft request", func(t *testing.T) {
				changed := input
				changed.Findings, changed.Payload = nil, &draftPayloadInspection{}
				localRefusal(t, string(fixtureValue(json.Marshal(changed))), "unexpected nonblocking draft inspection")
			})
			opened, err := runInitialDraftFixtureCLI(t, p.JobID, remote, raw)
			if err != nil || opened.After.Refs.Topic != out.Candidate || remote.pushes != 1 || remote.creationCount != 1 ||
				!strings.Contains(remote.body, draftFindingsHeading) || !strings.Contains(remote.body, input.Findings[0].Summary) {
				t.Fatalf("unresolved draft did not publish the final candidate and its findings: %v %+v %q", err, opened, remote.body)
			}
		})
	}
}
