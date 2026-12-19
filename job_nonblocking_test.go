package main

import (
	"encoding/json"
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

func TestJobCollectNonblocking(t *testing.T) {
	requireOwnerFixtureHost(t)
	f, brief := managedPlanningFixtureWithReviews(t, true, []string{"verify", "literal"})
	brief.DraftIntent = fixtureDraftIntent(brief)
	brief.Limits = planningLimits{new(int64(0)), new(int64(142))}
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
	localFailure := func(t *testing.T, i draftPublicationInput) {
		t.Helper()
		if _, err := openManagedDraft(t.Context(), p.JobID, i, remote); err == nil || remote.probes != 0 || remote.pushes != 0 || remote.created {
			t.Fatalf("local failure crossed publication boundary: %v %+v", err, remote)
		}
		assertAbsent(t, filepath.Join(dir, publicationFile))
	}
	for name, change := range map[string]func(*draftPublicationInput){
		"unexpected public findings": func(i *draftPublicationInput) { i.Findings = public },
		"stale title":                func(i *draftPublicationInput) { i.Title += " Private reason" },
		"stale body":                 func(i *draftPublicationInput) { i.Body += " Private note" },
		"wrong candidate":            func(i *draftPublicationInput) { i.Candidate = p.CommitID },
		"missing inspection":         func(i *draftPublicationInput) { i.Payload = nil },
	} {
		t.Run(name, func(t *testing.T) { bad := input; change(&bad); localFailure(t, bad) })
	}
	receiptPath := filepath.Join(store, continuationCollectionFile)
	raw := contents(t, receiptPath)
	fixtureOK(os.Remove(receiptPath))
	localFailure(t, input)
	write(t, receiptPath, strings.Replace(raw, "Private reason", "changed rationale", 1), 0600)
	localFailure(t, input)
	write(t, receiptPath, raw, 0600)
	ownerPath := filepath.Join(store, ownerAcceptanceReceiptFile)
	write(t, ownerPath, "{}", 0600)
	localFailure(t, input)
	fixtureOK(os.Remove(ownerPath))
	grant := filepath.Join(dir, draftDecisionFile)
	originalGrant := contents(t, grant)
	fixtureOK(os.Remove(grant))
	localFailure(t, input)
	write(t, grant, originalGrant, 0600)
	handoff := filepath.Join(dir, handoffFile)
	original := contents(t, handoff)
	wrong := *p.DraftIntent
	wrong.TopicRef = "refs/heads/other"
	changed := p
	changed.DraftIntent = &wrong
	write(t, handoff, string(fixtureValue(json.Marshal(changed))), 0600)
	localFailure(t, input)
	write(t, handoff, original, 0600)
	git(t, remote.endpoint, "update-ref", p.DraftIntent.BaseRef, p.CommitID)
	if _, err := openManagedDraft(t.Context(), p.JobID, input, remote); err == nil || remote.probes == 0 || remote.pushes != 0 || remote.created {
		t.Fatalf("remote drift: %v %+v", err, remote)
	}
	git(t, remote.endpoint, "update-ref", p.DraftIntent.BaseRef, p.BaseID)
	opened, err := openManagedDraft(t.Context(), p.JobID, input, remote)
	if err != nil || opened.After.Refs.Topic != out.Candidate || remote.pushes != 1 || remote.creationCount != 1 || remote.body != body || opened.After.Title != input.Title {
		t.Fatalf("draft: %v %+v %q", err, opened, remote.body)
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
