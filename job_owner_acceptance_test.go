package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func newOwnerFindingsJob(t *testing.T, fault string) (fixture, approvedPlan, jobOutcome, ownerAcceptance) {
	t.Helper()
	return newOwnerFindingsJobWithOwner(t, t, fault)
}

func newOwnerFindingsJobWithOwner(t, owner *testing.T, fault string) (fixture, approvedPlan, jobOutcome, ownerAcceptance) {
	t.Helper()
	requireOwnerFixtureHost(t)
	f, a := newManagedReviewFixtureWithOwner(t, owner, fault, "final", 60)
	requireJobState(t, f, a.JobID, "run", 0, ownerFindingsOutcome, "removed", "--implement")
	status := requireJobState(t, f, a.JobID, "status", 0, ownerFindingsOutcome, "removed")
	assertOwnerFixtureStatus(t, status)
	wantValidation := "passed"
	if fault == "owner-findings-empty-checks" {
		wantValidation = "no_checks_required"
	}
	if status.Validation != wantValidation {
		t.Fatalf("fixture validation is %q, want %q", status.Validation, wantValidation)
	}
	return f, a, status, ownerAcceptance{
		Version: 1, Decision: "accept_unresolved_findings", JobID: status.JobID, Candidate: status.Candidate,
		Reviews: ownerFixtureDigests(status), Rationale: ownerFixtureRationale,
	}
}

func saveOwnerFixtureDecision(t *testing.T, f fixture, decision ownerAcceptance) string {
	t.Helper()
	path := filepath.Join(f.base, "owner decision.json")
	write(t, path, string(fixtureValue(json.Marshal(decision))), 0600)
	return path
}

func ownerFixtureDecisionJSON(decision ownerAcceptance, rationale string) string {
	fields := map[string]any{
		"version": decision.Version, "decision": decision.Decision, "job_id": decision.JobID,
		"candidate": decision.Candidate, "reviews": decision.Reviews,
	}
	if rationale != "" {
		fields["rationale"] = json.RawMessage(rationale)
	}
	return string(fixtureValue(json.Marshal(fields)))
}

func requireOwnerCollectRefusal(t *testing.T, f fixture, a approvedPlan, path, diagnostic string) {
	t.Helper()
	output, diag, code := runCollectCLI(t, f, a.JobID, "--owner-acceptance", path)
	if code != 1 || len(output) != 0 || !strings.Contains(diag, diagnostic) || strings.Contains(diag, ownerFixtureRationale) {
		t.Fatalf("owner collect wanted refusal containing %q, exit %d stdout %q stderr %q", diagnostic, code, output, diag)
	}
}

func collectOwnerFixtureWithStorage(t *testing.T, a approvedPlan, path string, storage ownerAcceptanceStorage) (deliveryResult, error) {
	t.Helper()
	dir, unlock, err := lockJob(a.JobID)
	fixtureOK(err)
	defer unlock()
	return collectLockedJob(t.Context(), dir, a.JobID, collectOptions{acceptanceFile: path}, storage)
}

func assertOwnerFixtureDelivery(t *testing.T, result deliveryResult, a approvedPlan, status jobOutcome, decision ownerAcceptance) ownerAcceptanceReceipt {
	t.Helper()
	store := filepath.Join(a.directory(), "delivery.git")
	parent := filepath.Join(status.EvidenceDir, "implementation-1")
	path := filepath.Join(store, ownerAcceptanceReceiptFile)
	if result.JobID != a.JobID || result.DeliveryGitDir != store || result.TopicRef != a.branchRef() ||
		result.BaseID != a.BaseID || result.SpecCommit != a.CommitID || result.SpecPath != a.SpecPath ||
		result.SpecSHA256 != a.binding().SpecSHA256 || result.EvidenceDir != status.EvidenceDir ||
		result.CollectionDir != filepath.Join(parent, "collect") || result.Candidate != status.Candidate ||
		result.Validation != status.Validation || result.Outcome != status.Outcome ||
		result.OwnerAcceptanceReceipt != path {
		t.Fatalf("owner delivery result differs from verified status or handoff: %+v", result)
	}
	assertDeliveryGit(t, result, a)
	if got := git(t, store, "cat-file", "blob", result.Candidate+":application.txt"); got != "final" {
		t.Fatalf("candidate contains %q", got)
	}
	var receipt ownerAcceptanceReceipt
	fixtureOK(readJobJSON(store, ownerAcceptanceReceiptFile, &receipt))
	info := fixtureValue(os.Lstat(path))
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		t.Fatalf("receipt mode is %v", info.Mode())
	}
	collection := fixtureValue(readCollectionReceipt(result.CollectionDir))
	if !reflect.DeepEqual(receipt.Decision, decision) || receipt.Version != 1 || receipt.Attempt != 1 ||
		receipt.HandoffSHA256 != handoffDigest(a) ||
		receipt.ManifestSHA256 != digestBytes([]byte(contents(t, filepath.Join(parent, "review-checks", reviewManifestFile)))) ||
		receipt.CollectionSHA256 != fixtureValue(collection.digest(t.Context(), result.CollectionDir)) ||
		receipt.RecordedAt.IsZero() || receipt.RecordedAt.Location() != time.UTC {
		t.Fatalf("wrong audit receipt: %+v", receipt)
	}
	blob := strings.TrimSpace(git(t, store, "hash-object", path))
	for _, object := range []string{blob, decision.Candidate + ":" + ownerAcceptanceReceiptFile} {
		if _, err := (planningGit{dir: store}).output("cat-file", "-t", object); err == nil {
			t.Fatal("owner acceptance became a Git object")
		}
	}
	return receipt
}

func TestOwnerAcceptanceCollect(t *testing.T) {
	t.Run("no response then exact acceptance", func(t *testing.T) {
		f, a, status, decision := newOwnerFindingsJob(t, "owner-findings")
		decision.Rationale = ""
		path := filepath.Join(f.base, "owner decision.json")
		write(t, path, ownerFixtureDecisionJSON(decision, ""), 0600)
		assertCollectIsolation(t, f, a)
		assertOwnerFixtureEvidenceUnchanged(t, a)
		requireCollectRefusal(t, f, a, "without exact owner acceptance")
		requireDraftCollectRefusal(t, f, a, "requires sealed draft authority")
		t.Run("publication authority added after seal", func(t *testing.T) {
			for _, file := range []string{"prepared.json", handoffFile} {
				path := filepath.Join(a.directory(), file)
				original := contents(t, path)
				t.Cleanup(func() { write(t, path, original, 0600) })
			}
			drifted := a
			drifted.PublicationAuthorized = true
			writeJobRecord(t, a.directory(), "prepared.json", drifted.preparedPlan)
			writeJobRecord(t, a.directory(), handoffFile, drifted)
			requireDraftCollectRefusal(t, f, a, "sealed approval differs from the recorded implementation binding")
		})
		again := requireJobState(t, f, a.JobID, "status", 0, ownerFindingsOutcome, "removed")
		if !reflect.DeepEqual(again, status) {
			t.Fatal("plain collection changed findings, digests or status")
		}

		storage := hostOwnerAcceptanceStorage
		frozen := time.Date(2026, 4, 19, 15, 16, 17, 123, time.FixedZone("fixture", -4*3600))
		storage.now = func() time.Time { return frozen }
		result := fixtureValue(collectOwnerFixtureWithStorage(t, a, path, storage))
		receipt := assertOwnerFixtureDelivery(t, result, a, status, decision)
		if receipt.RecordedAt != frozen.UTC() {
			t.Fatalf("receipt time %s, want %s", receipt.RecordedAt, frozen.UTC())
		}
		if got := requireJobState(t, f, a.JobID, "status", 0, ownerFindingsOutcome, "removed"); !reflect.DeepEqual(got, status) {
			t.Fatal("accepted collection changed recorded status")
		}

		before := contents(t, result.OwnerAcceptanceReceipt)
		var audit struct {
			Decision map[string]json.RawMessage `json:"decision"`
		}
		fixtureOK(json.Unmarshal([]byte(before), &audit))
		if got := string(audit.Decision["rationale"]); got != `""` {
			t.Fatalf("receipt decision rationale is %q, want an empty JSON string", got)
		}
		git(t, result.DeliveryGitDir, "update-ref", result.TopicRef, result.SpecCommit, result.Candidate)
		requireOwnerCollectRefusal(t, f, a, path, "delivery destination")
		requireCollectRefusal(t, f, a, "delivery destination")
		if contents(t, result.OwnerAcceptanceReceipt) != before || git(t, result.DeliveryGitDir, "rev-parse", "HEAD") != result.SpecCommit+"\n" {
			t.Fatal("repeat collection changed the installed store or audit after topic movement")
		}
	})
	t.Run("empty checks CLI", func(t *testing.T) {
		f, a, status, decision := newOwnerFindingsJob(t, "owner-findings-empty-checks")
		if status.Validation != "no_checks_required" {
			t.Fatalf("empty plan validation is %q", status.Validation)
		}
		// Check that text surrounding the rationale also survives receipt encoding.
		decision.Rationale = " \t" + decision.Rationale + "\n\u2003"
		path := saveOwnerFixtureDecision(t, f, decision)
		assertCollectIsolation(t, f, a)
		assertOwnerFixtureEvidenceUnchanged(t, a)
		data, diag, code := runCollectCLI(t, f, a.JobID, "--owner-acceptance", path)
		if code != 0 || diag != "" || strings.Contains(string(data), ownerFixtureRationale) {
			t.Fatalf("owner collect exit %d, stdout %q, stderr %q", code, data, diag)
		}
		var result deliveryResult
		fixtureOK(decodeJobJSON(data, &result))
		assertOwnerFixtureDelivery(t, result, a, status, decision)
		collection := fixtureValue(readCollectionReceipt(result.CollectionDir))
		if len(collection.Checks) != 0 || len(collection.Unrun) != 0 {
			t.Fatalf("empty sealed plan has check rows: %+v", collection)
		}
	})
}

func TestOwnerAcceptanceWrongDecision(t *testing.T) {
	owner := t
	var f fixture
	var a approvedPlan
	var valid ownerAcceptance
	var restore func(*testing.T)
	check := func(t *testing.T, diagnostic string, edit func(ownerAcceptance) string) {
		t.Helper()
		requireOwnerFixtureHost(t)
		if restore == nil {
			f, a, _, valid = newOwnerFindingsJobWithOwner(t, owner, "owner-findings")
			restore = f.seedManagedCases(t, owner)
		}
		restore(t)
		decision := valid
		decision.Reviews = maps.Clone(valid.Reviews)
		path := filepath.Join(t.TempDir(), "invalid.json")
		write(t, path, edit(decision), 0600)
		assertCollectIsolation(t, f, a)
		assertOwnerFixtureEvidenceUnchanged(t, a)
		requireOwnerCollectRefusal(t, f, a, path, diagnostic)
		assertAbsent(t, filepath.Join(a.directory(), "delivery.git"))
	}
	for _, tc := range []struct {
		name, diagnostic string
		edit             func(*ownerAcceptance)
	}{
		{"job", "job_id does not match", func(d *ownerAcceptance) { d.JobID += "-other" }},
		{"truncated candidate", "full lowercase Git object ID", func(d *ownerAcceptance) { d.Candidate = d.Candidate[:12] }},
		{"other candidate", "candidate does not match", func(d *ownerAcceptance) {
			d.Candidate = differentOwnerFixtureDigest(d.Candidate)
		}},
		{"swapped passes", "review complexity", func(d *ownerAcceptance) {
			d.Reviews["complexity"], d.Reviews["correctness"] = d.Reviews["correctness"], d.Reviews["complexity"]
		}},
		{"changed clean pass", "review tests", func(d *ownerAcceptance) {
			d.Reviews["tests"] = differentOwnerFixtureDigest(d.Reviews["tests"])
		}},
		{"missing pass", "review correctness", func(d *ownerAcceptance) { delete(d.Reviews, "correctness") }},
		{"extra pass", "unknown review pass", func(d *ownerAcceptance) { d.Reviews["security"] = d.Reviews["correctness"] }},
		{"uppercase digest", "review tests", func(d *ownerAcceptance) {
			d.Reviews["tests"] = "A" + d.Reviews["tests"][1:]
		}},
		{"decline", "decision accept_unresolved_findings", func(d *ownerAcceptance) { d.Decision = "request_changes" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check(t, tc.diagnostic, func(d ownerAcceptance) string {
				tc.edit(&d)
				return string(fixtureValue(json.Marshal(d)))
			})
		})
	}

	for _, tc := range []struct {
		name string
		edit func(string) string
	}{
		{"malformed", func(string) string { return `{"rationale":"` + ownerFixtureRationale }},
		{"duplicate", func(raw string) string { return `{"version":1,` + raw[1:] }},
		{"nested duplicate", func(raw string) string {
			return strings.Replace(raw, `"reviews":{`, `"reviews":{"tests":"repeated",`, 1)
		}},
		{"unknown", func(raw string) string { return fmt.Sprintf("{%q:true,%s", ownerFixtureRationale, raw[1:]) }},
		{"bad key case", func(raw string) string { return strings.Replace(raw, `"job_id"`, `"Job_id"`, 1) }},
		{"type coercion", func(raw string) string { return strings.Replace(raw, `"version":1`, `"version":"1"`, 1) }},
		{"trailing JSON", func(raw string) string { return raw + "{}" }},
		{"invalid Unicode", func(raw string) string {
			return strings.Replace(raw, ownerFixtureRationale, `\ud800`, 1)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check(t, "invalid owner acceptance JSON", func(d ownerAcceptance) string {
				return tc.edit(string(fixtureValue(json.Marshal(d))))
			})
		})
	}
}

func TestOwnerAcceptanceOptionalRationale(t *testing.T) {
	decision := ownerAcceptance{
		Version: 1, Decision: "accept_unresolved_findings", JobID: "fixture-job", Candidate: strings.Repeat("a", 40),
		Reviews: map[string]string{
			"complexity": digestBytes([]byte("complexity")), "correctness": digestBytes([]byte("correctness")),
			"tests": digestBytes([]byte("tests")),
		},
	}
	for _, tc := range []struct {
		name, rationale string
		invalid         bool
	}{
		{"omitted", "", false},
		{"null", `null`, false},
		{"empty", `""`, false},
		{"whitespace", `"\t \u2003\n"`, false},
		{"number", `42`, true},
		{"object", `{"private":"fixture note"}`, true},
		{"array", `["fixture note"]`, true},
		{"boolean", `true`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "decision.json")
			write(t, path, ownerFixtureDecisionJSON(decision, tc.rationale), 0600)
			got, err := readOwnerAcceptance(path)
			if tc.invalid {
				const want = "invalid owner acceptance JSON; expected one object with exact, unique keys and field types"
				if got != nil || err == nil || err.Error() != want {
					t.Fatalf("wanted sanitized refusal %q, got %+v, %v", want, got, err)
				}
				return
			}
			if err != nil || got == nil || !reflect.DeepEqual(*got, decision) {
				t.Fatalf("wanted valid decision with an empty rationale, got %+v, %v", got, err)
			}
		})
	}
}

func differentOwnerFixtureDigest(value string) string {
	if value[0] == 'a' {
		return "b" + value[1:]
	}
	return "a" + value[1:]
}

func TestOwnerAcceptanceRequiresPrivateRegularInput(t *testing.T) {
	f, a, _, decision := newOwnerFindingsJob(t, "owner-findings")
	target := saveOwnerFixtureDecision(t, f, decision)
	link, fifo, tooLarge, public := filepath.Join(f.base, "link"), filepath.Join(f.base, "fifo"),
		filepath.Join(f.base, "large.json"), filepath.Join(f.base, "public.json")
	fixtureOK(os.Symlink(target, link))
	fixtureOK(unix.Mkfifo(fifo, 0600))
	write(t, tooLarge, strings.Repeat(" ", smallFileLimit+1), 0600)
	write(t, public, contents(t, target), 0644)
	fixtureOK(os.Chmod(public, 0644))
	assertCollectIsolation(t, f, a)
	assertOwnerFixtureEvidenceUnchanged(t, a)
	for _, tc := range []struct{ path, diagnostic string }{
		{"-", "private regular JSON file"},
		{f.base, "regular file"},
		{link, "regular file"},
		{fifo, "regular file"},
		{tooLarge, "exceeds 1 MiB"},
		{public, "must be private"},
	} {
		requireOwnerCollectRefusal(t, f, a, tc.path, tc.diagnostic)
		assertAbsent(t, filepath.Join(a.directory(), "delivery.git"))
	}
}

func TestOwnerAcceptanceUsesOneDecisionRead(t *testing.T) {
	f, a, status, decision := newOwnerFindingsJob(t, "owner-findings")
	path := saveOwnerFixtureDecision(t, f, decision)
	assertCollectIsolation(t, f, a)
	assertOwnerFixtureEvidenceUnchanged(t, a)

	// The candidate integrity check runs during evidence replay, after the
	// decision read. Default scratch preflight also invokes Git before the read.
	installPlanGitShim(t, `
case "$*" in
  *" fsck --strict --full --no-reflogs --no-dangling "`+shellArg(a.binding().executionStart()+" "+status.Candidate)+`)
    printf 'replaced during replay' >`+shellArg(path)+` || exit $?
    ;;
esac`)
	unsetTemp(t)
	data, diag, code := runCollectCLI(t, f, a.JobID, "--owner-acceptance", path)
	if code != 0 || diag != "" || contents(t, path) != "replaced during replay" {
		t.Fatalf("did not collect using the single original decision read: %d %s %s", code, data, diag)
	}
	var result deliveryResult
	fixtureOK(decodeJobJSON(data, &result))
	assertOwnerFixtureDelivery(t, result, a, status, decision)
}

func TestOwnerAcceptanceRefusesCorruptedEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, gate string
		damage     func(*testing.T, approvedPlan, jobOutcome)
	}{
		{"corrupt report", "review correctness evidence or timing changed", func(t *testing.T, _ approvedPlan, s jobOutcome) {
			path := filepath.Join(s.Reviews[1].Evidence, "result.json")
			write(t, path, strings.Replace(contents(t, path), "one fixed value", "a new value", 1), 0600)
		}},
		{"stale review root", "native events do not establish a distinct review root", func(t *testing.T, _ approvedPlan, s jobOutcome) {
			dir := s.Reviews[1].Evidence
			var receipt reviewReceipt
			fixtureOK(readImplementationJSON(dir, "review.json", &receipt))
			path := filepath.Join(dir, "stdout")
			write(t, path, strings.ReplaceAll(contents(t, path), receipt.Root, fixtureID), 0600)
			receipt.Root = fixtureID
			writeJobRecord(t, dir, "review.json", receipt)
		}},
		{"pending cleanup", "orphaned job record replacement", func(t *testing.T, a approvedPlan, _ jobOutcome) {
			write(t, filepath.Join(a.directory(), publicationMarker(jobCleanupTemp)), "", 0600)
		}},
		{"missing cleanup", "delivery requires confirmed destructive cleanup", func(t *testing.T, a approvedPlan, _ jobOutcome) {
			fixtureOK(os.Remove(filepath.Join(a.directory(), jobCleanupFile)))
		}},
		{"missing review removal", "did not confirm review resource removal", func(t *testing.T, a approvedPlan, s jobOutcome) {
			var cleanup jobCleanup
			fixtureOK(readJobJSON(a.directory(), jobCleanupFile, &cleanup))
			dir := filepath.Join(s.EvidenceDir, cleanup.Receipt)
			var stopped implementationDestroyed
			fixtureOK(readImplementationJSON(dir, "stopped.json", &stopped))
			stopped.ReviewsRemoved = false
			writeJobRecord(t, dir, "stopped.json", stopped)
		}},
		{"invalid capture inventory", "review tests inventory: unexpected or oversized implementation artifact", func(t *testing.T, _ approvedPlan, s jobOutcome) {
			write(t, filepath.Join(s.Reviews[2].Evidence, "extra"), "unexpected review file", 0600)
		}},
		{"orphaned attempt inventory", "orphaned implementation attempt", func(t *testing.T, _ approvedPlan, s jobOutcome) {
			mkdir(t, filepath.Join(s.EvidenceDir, "implementation-2"))
		}},
		{"preservation", "preservation evidence prevents collection", func(t *testing.T, _ approvedPlan, s jobOutcome) {
			mkdir(t, filepath.Join(s.EvidenceDir, jobPreservationDir))
		}},
		{"required check changed", "check-0001.stdout does not match the recorded byte count and digest", func(t *testing.T, _ approvedPlan, s jobOutcome) {
			write(t, filepath.Join(s.EvidenceDir, "implementation-1", "collect", "check-0001.stdout"), "altered check result", 0600)
		}},
		{"replaced bundle", "candidate bundle receipt does not match the transferred file", func(t *testing.T, _ approvedPlan, s jobOutcome) {
			write(t, filepath.Join(s.EvidenceDir, "implementation-1", "collect", "candidate.bundle"), "replacement bytes", 0600)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, a, status, decision := newOwnerFindingsJob(t, "owner-findings")
			path := saveOwnerFixtureDecision(t, f, decision)
			tc.damage(t, a, status)
			assertCollectIsolation(t, f, a)
			assertOwnerFixtureEvidenceUnchanged(t, a)
			requireOwnerCollectRefusal(t, f, a, path, tc.gate)
			assertAbsent(t, filepath.Join(a.directory(), "delivery.git"))
		})
	}
}

func TestOwnerAcceptanceRefusesIneligibleJobs(t *testing.T) {
	requireOwnerFixtureHost(t)
	for _, tc := range []struct {
		name, fault, value, outcome, gate string
		exit                              int
	}{
		{"coverage gap", "coverage-gap", "final", "reviews_incomplete", "recorded outcome is", 1},
		{"failed required check", "", "intermediate", "validation_failed", "recorded outcome is", 1},
		{"clean", "", "final", "reviews_complete_no_findings", "recorded outcome is", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, a := newManagedReviewFixture(t, tc.fault, tc.value, 60)
			out := requireJobState(t, f, a.JobID, "run", tc.exit, tc.outcome, "removed", "--implement")
			assertIneligibleOwnerFixture(t, f, a, out, tc.gate+` "`+tc.outcome+`"`)
		})
	}
	t.Run("custom cookbook with findings", func(t *testing.T) {
		f, brief := sandboxFixture(t, "2", "success", reviewFixtureConfig)
		brief.RequiredChecks = []string{}
		a := approveImplementation(t, brief, 60, 0)
		implementationFault(t, f, a, "review-corrupt-later")
		requireJobState(t, f, a.JobID, "run", 0, ownerFindingsOutcome, "removed", "--implement")
		status := requireJobState(t, f, a.JobID, "status", 0, ownerFindingsOutcome, "removed")
		assertIneligibleOwnerFixture(t, f, a, status, "verified personal Managed Compose job")
	})
	t.Run("clean evidence mislabeled as findings", func(t *testing.T) {
		f, a := newManagedReviewFixture(t, "", "final", 60)
		requireJobState(t, f, a.JobID, "run", 0, "reviews_complete_no_findings", "removed", "--implement")
		status := requireJobState(t, f, a.JobID, "status", 0, "reviews_complete_no_findings", "removed")
		var record jobExecution
		fixtureOK(readJobJSON(a.directory(), jobRecordFile, &record))
		record.Outcome = ownerFindingsOutcome
		writeJobRecord(t, a.directory(), jobRecordFile, record)
		assertIneligibleOwnerFixture(t, f, a, status, "final review outcome lacks matching verified reports")
	})
	t.Run("resolved", func(t *testing.T) {
		config := strings.Replace(resolutionFixtureConfig, "intermediate) exit 1;; final)", "intermediate|corrected|final)", 1)
		f, brief := sandboxFixture(t, "2", "success", config)
		brief.RequiredChecks = []string{"inspect value"}
		a := approveImplementation(t, brief, 60, 2)
		implementationFault(t, f, a, "resolution-unchanged")
		out := requireJobState(t, f, a.JobID, "run", 0, resolutionDone, "removed", "--implement")
		assertIneligibleOwnerFixture(t, f, a, out, `recorded outcome is "`+resolutionDone+`"`)
	})
}

func assertIneligibleOwnerFixture(t *testing.T, f fixture, a approvedPlan, out jobOutcome, gate string) {
	t.Helper()
	digests := ownerFixtureDigests(out)
	for _, pass := range reviewPasses {
		if !proposalDigest.MatchString(digests[pass]) {
			digests[pass] = digestBytes([]byte(pass))
		}
	}
	oid := out.Candidate
	if !revisionPattern.MatchString(oid) {
		oid = a.CommitID
	}
	path := saveOwnerFixtureDecision(t, f, ownerAcceptance{1, "accept_unresolved_findings", a.JobID, oid, digests, ownerFixtureRationale})
	assertCollectIsolation(t, f, a)
	assertOwnerFixtureEvidenceUnchanged(t, a)
	requireOwnerCollectRefusal(t, f, a, path, gate)
	assertAbsent(t, filepath.Join(a.directory(), "delivery.git"))
}

func TestOwnerAcceptanceRejectsRepairBindings(t *testing.T) {
	_, a, _, _ := newOwnerFindingsJob(t, "owner-findings")
	var record jobExecution
	fixtureOK(readJobJSON(a.directory(), jobRecordFile, &record))
	sealed, inputs, err := record.recordedImplementationInputs(a.directory(), identifyFile)
	fixtureOK(err)
	fixtureOK(checkFindingsCollectionEligibility(record, sealed, inputs.Book.Config, "owner acceptance"))
	for _, tc := range []struct {
		name string
		edit func(*jobExecution, *approvedPlan)
	}{
		{"linked repair", func(_ *jobExecution, a *approvedPlan) { a.Repair = &repairInput{} }},
		{"linked proof", func(_ *jobExecution, a *approvedPlan) { a.RepairProof = &repairProof{} }},
		{"recorded dispatch", func(r *jobExecution, _ *approvedPlan) {
			r.Implementation.RepairIntentSHA256 = digestBytes([]byte("repair"))
		}},
		{"recorded recheck", func(r *jobExecution, _ *approvedPlan) {
			r.Implementation.Attempts[0].RecheckSHA256 = digestBytes([]byte("recheck"))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, a := record, sealed
			body := *record.Implementation
			body.Attempts = append([]implementationAttempt(nil), body.Attempts...)
			r.Implementation = &body
			tc.edit(&r, &a)
			if err := checkFindingsCollectionEligibility(r, a, inputs.Book.Config, "owner acceptance"); err == nil || !strings.Contains(err.Error(), "repair") {
				t.Fatalf("repair binding was not refused at the eligibility gate: %v", err)
			}
		})
	}
}

func TestOwnerAcceptanceStorageFailures(t *testing.T) {
	for _, name := range []string{"receipt sync", "promotion race", "after promotion"} {
		t.Run(name, func(t *testing.T) {
			f, a, status, decision := newOwnerFindingsJob(t, "owner-findings")
			path := saveOwnerFixtureDecision(t, f, decision)
			store := filepath.Join(a.directory(), "delivery.git")
			audit := filepath.Join(store, ownerAcceptanceReceiptFile)
			assertCollectIsolation(t, f, a)
			assertOwnerFixtureEvidenceUnchanged(t, a)
			storage := hostOwnerAcceptanceStorage
			var gate string
			var occupant os.FileInfo
			switch name {
			case "receipt sync":
				storage.writeReceipt = func(path string, data []byte) error {
					assertAbsent(t, store)
					scratch := filepath.Base(filepath.Dir(filepath.Dir(path)))
					if !strings.HasPrefix(scratch, ".delivery-") {
						t.Fatalf("receipt write outside delivery scratch: %s", path)
					}
					// Leave a partially written receipt in scratch before the failed sync.
					fixtureOK(os.WriteFile(path, data[:len(data)/2], 0600))
					return errors.New("synthetic receipt sync error")
				}
				gate = "write and sync owner acceptance receipt"
			case "promotion race":
				storage.writeReceipt = func(path string, data []byte) error {
					fixtureOK(writeSyncedFile(path, data))
					fixtureOK(os.Mkdir(store, 0700))
					occupant = fixtureValue(os.Stat(store))
					return nil
				}
				gate = "install delivery repository"
			case "after promotion":
				storage.syncJobDirectory = func(dir string) error {
					if dir != a.directory() {
						t.Fatalf("synced %q instead of the job directory", dir)
					}
					assertDeliveryGit(t, deliveryResult{DeliveryGitDir: store, Candidate: status.Candidate}, a)
					var installed ownerAcceptanceReceipt
					fixtureOK(readJobJSON(store, ownerAcceptanceReceiptFile, &installed))
					if !reflect.DeepEqual(installed.Decision, decision) {
						t.Fatal("store was installed without its complete audit receipt")
					}
					return errors.New("synthetic job directory sync error")
				}
				gate = "installation at " + store + " is uncertain"
			}
			result, err := collectOwnerFixtureWithStorage(t, a, path, storage)
			if result != (deliveryResult{}) || err == nil || !strings.Contains(err.Error(), gate) {
				t.Fatalf("expected storage refusal %q, got %+v %v", gate, result, err)
			}
			switch name {
			case "receipt sync":
				assertAbsent(t, store)
			case "promotion race":
				if !os.SameFile(occupant, fixtureValue(os.Stat(store))) || len(fixtureValue(os.ReadDir(store))) != 0 {
					t.Fatal("collection changed the competing destination")
				}
				assertAbsent(t, audit)
				requireOwnerCollectRefusal(t, f, a, path, "delivery destination")
			case "after promotion":
				before := contents(t, audit)
				requireOwnerCollectRefusal(t, f, a, path, "delivery destination")
				if contents(t, audit) != before {
					t.Fatal("retry rewrote the receipt after uncertain promotion")
				}
			}
		})
	}
}

type unavailableCollectionOutput struct{}

func (unavailableCollectionOutput) Write([]byte) (int, error) {
	return 0, errors.New("synthetic stdout failure")
}

func TestOwnerAcceptanceLostStdout(t *testing.T) {
	f, a, status, decision := newOwnerFindingsJob(t, "owner-findings")
	path := saveOwnerFixtureDecision(t, f, decision)
	assertCollectIsolation(t, f, a)
	assertOwnerFixtureEvidenceUnchanged(t, a)
	var stderr bytes.Buffer
	code := (cli{out: unavailableCollectionOutput{}, err: &stderr}).run([]string{"job", "collect", a.JobID, "--owner-acceptance", path})
	if code != 1 || !strings.Contains(stderr.String(), "inspect the existing store and owner acceptance receipt") ||
		!strings.Contains(stderr.String(), "synthetic stdout failure") || strings.Contains(stderr.String(), ownerFixtureRationale) {
		t.Fatalf("unreported stdout failure: %d %s", code, &stderr)
	}
	store := filepath.Join(a.directory(), "delivery.git")
	assertDeliveryGit(t, deliveryResult{DeliveryGitDir: store, Candidate: status.Candidate}, a)
	var receipt ownerAcceptanceReceipt
	fixtureOK(readJobJSON(store, ownerAcceptanceReceiptFile, &receipt))
	if !reflect.DeepEqual(receipt.Decision, decision) {
		t.Fatal("lost stdout did not preserve the store and audit as a pair")
	}
	requireOwnerCollectRefusal(t, f, a, path, "delivery destination")
}
