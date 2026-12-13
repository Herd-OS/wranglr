package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestManagedReviewBriefVersions(t *testing.T) {
	binding := jobBinding{Branch: "topic", Commit: strings.Repeat("a", 40), Parent: strings.Repeat("b", 40), SpecPath: "docs/spec.md"}
	dispatch := reviewDispatch{reviewIdentity: reviewIdentity{Pass: "tests", Candidate: strings.Repeat("c", 40)}}
	brief := composeManagedReviewBrief(binding, dispatch)
	const legacyDigest = "62c4df6fbb835a4d581588ee9411d0dff35afe11b9849abaf9ad422d42ec1650"
	if digestBytes([]byte(brief)) != legacyDigest {
		t.Fatal("legacy brief bytes changed")
	}
	dispatch.Protocol = reviewProtocol{Version: managedReviewVersion, Ordinal: 1}
	current := composeManagedReviewBrief(binding, dispatch)
	for _, rule := range []string{
		"without a checkout/ prefix", `position: ""`, "No check location is valid.", "Deferred Lead validation",
		"Complete requires gaps: [].",
	} {
		if !strings.Contains(current, rule) {
			t.Fatalf("managed brief omitted %q", rule)
		}
	}
}

func TestManagedReviewReportValidation(t *testing.T) {
	store := t.TempDir()
	git(t, store, "init", "-q", "--template=")
	write(t, filepath.Join(store, "source.txt"), "base", 0600)
	fixtureOK(os.Mkdir(filepath.Join(store, "folder"), 0700))
	write(t, filepath.Join(store, "folder", "source.txt"), "nested", 0600)
	git(t, store, "add", ".")
	git(t, store, "commit", "-qm", "base")
	base := strings.TrimSpace(git(t, store, "rev-parse", "HEAD"))
	write(t, filepath.Join(store, "approved.md"), "spec", 0600)
	git(t, store, "add", ".")
	git(t, store, "commit", "-qm", "approval")
	approved := strings.TrimSpace(git(t, store, "rev-parse", "HEAD"))
	write(t, filepath.Join(store, "source.txt"), "candidate", 0600)
	git(t, store, "add", ".")
	git(t, store, "commit", "-qm", "candidate")
	candidate := strings.TrimSpace(git(t, store, "rev-parse", "HEAD"))
	req := jobRequest{jobBinding: jobBinding{Commit: approved, Parent: base, SpecPath: "approved.md"},
		Review: &reviewDispatch{reviewIdentity: reviewIdentity{Pass: "tests", Candidate: candidate},
			Protocol: reviewProtocol{Version: managedReviewVersion, Ordinal: 1}}}
	position, empty := "1", ""
	good := func() reviewResult {
		return reviewResult{Pass: "tests", Candidate: candidate, Coverage: "complete", Scope: "full scope",
			Gaps: []reviewGap{}, Findings: []reviewFinding{
				{reviewLocation{"source", &candidate, "source.txt", &position}, "Observation", "Impact", "Suggestion"},
				{reviewLocation{"source", &base, "folder/source.txt", &position}, "Observation", "Impact", "Suggestion"},
				{reviewLocation{"requirement", &approved, "approved.md", &position}, "Observation", "Impact", "Suggestion"},
				{reviewLocation{"check", &candidate, "Exact Name", &empty}, "Observation", "Impact", "Suggestion"},
			}}
	}
	checks := []implementationCheck{{Name: "Exact Name"}}
	raw := fixtureValue(json.Marshal(good()))
	if got, err := validateReviewResult(t.Context(), raw, store, req, checks); err != nil || len(got.Findings) != 4 {
		t.Fatalf("valid source, requirement and named checks rejected: %+v %v", got, err)
	}

	for _, tc := range []struct {
		name   string
		change func(*reviewResult)
		want   reviewRejection
	}{
		{"shape", func(r *reviewResult) { r.Gaps = nil }, reviewShape.diagnostic(-1)},
		{"pass before candidate", func(r *reviewResult) { r.Pass, r.Candidate = "wrong", "wrong" }, reviewPassField.diagnostic(-1)},
		{"candidate before scope", func(r *reviewResult) { r.Candidate, r.Scope = "wrong", "" }, reviewCandidateField.diagnostic(-1)},
		{"scope", func(r *reviewResult) { r.Scope = " " }, reviewScope.diagnostic(-1)},
		{"coverage", func(r *reviewResult) { r.Coverage = "incomplete" }, reviewCoverage.diagnostic(-1)},
		{"gap reason", func(r *reviewResult) { r.Coverage, r.Gaps = "incomplete", []reviewGap{{"unread scope", ""}} }, reviewGapReason.diagnostic(0)},
		{"empty finding", func(r *reviewResult) { r.Findings[0].Observation = "" }, reviewObservationField.diagnostic(0)},
		{"unknown kind", func(r *reviewResult) { r.Findings[0].Location.Kind = "other" }, reviewKind.diagnostic(0)},
		{"abbreviated revision", func(r *reviewResult) { short := candidate[:12]; r.Findings[0].Location.Revision = &short }, reviewRevision.diagnostic(0)},
		{"missing position", func(r *reviewResult) { r.Findings[0].Location.Position = nil }, reviewPosition.diagnostic(0)},
		{"absent source", func(r *reviewResult) { r.Findings[0].Location.Reference = "checkout/source.txt" }, reviewSource.diagnostic(0)},
		{"non-blob source", func(r *reviewResult) { r.Findings[0].Location.Reference = "folder" }, reviewSource.diagnostic(0)},
		{"requirement path", func(r *reviewResult) { r.Findings[2].Location.Reference = "spec.md" }, reviewRequirement.diagnostic(2)},
		{"manifest is not a check", func(r *reviewResult) { r.Findings[3].Location.Reference = "checks/manifest.json" }, reviewCheck.diagnostic(3)},
		{"check case", func(r *reviewResult) { r.Findings[3].Location.Reference = "exact name" }, reviewCheck.diagnostic(3)},
		{"check position", func(r *reviewResult) { r.Findings[3].Location.Position = &position }, reviewPosition.diagnostic(3)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := good()
			tc.change(&report)
			_, err := validateReviewResult(t.Context(), fixtureValue(json.Marshal(report)), store, req, checks)
			if err != tc.want || !tc.want.valid() {
				t.Fatalf("want %v, got %v", tc.want, err)
			}
		})
	}
	for _, input := range []struct {
		data string
		want reviewRejection
	}{
		{`{"pass":`, reviewSyntax.diagnostic(-1)},
		{`{"pass":"tests","pass":"tests"}`, reviewShape.diagnostic(-1)},
		{`{"pass":"tests","unknown":"field"}`, reviewShape.diagnostic(-1)},
	} {
		if _, err := validateReviewResult(t.Context(), []byte(input.data), store, req, checks); err != input.want {
			t.Fatalf("shape/syntax %q: want %v, got %v", input.data, input.want, err)
		}
	}
	if _, err := validateReviewResult(t.Context(), raw, store, req, nil); err != reviewCheck.diagnostic(3) {
		t.Fatalf("empty manifest allowed a check reference: %v", err)
	}
	var rejection reviewRejection
	if _, err := validateReviewResult(t.Context(), raw, t.TempDir(), req, checks); err == nil || errors.As(err, &rejection) {
		t.Fatalf("failed Git inspection was treated as report content: %v", err)
	}
	report := good()
	report.Coverage, report.Gaps = "incomplete", []reviewGap{{"actual unreviewed scope", "reason"}}
	got, err := validateReviewResult(t.Context(), fixtureValue(json.Marshal(report)), store, req, checks)
	if err != nil || got.Gaps[0] != report.Gaps[0] || len(got.Findings) != 4 {
		t.Fatalf("coverage and findings were not preserved: %+v %v", got, err)
	}
}

func TestManagedReviewReplayRejectsTampering(t *testing.T) {
	requireLinuxAMD64ReviewFixture(t)
	_, a := newManagedReviewFixture(t, "recover-report", "final", 60)
	output, diagnostic, code := callManagedCLI("job", "run", a.JobID, "--implement")
	var result jobOutcome
	fixtureOK(json.Unmarshal([]byte(output), &result))
	if code != 0 || result.Outcome != ownerFindingsOutcome {
		t.Fatalf("wanted recovered findings, got %d %s %s", code, output, diagnostic)
	}
	owner := filepath.Join(a.directory(), "compose-owner")
	trace := contents(t, filepath.Join(owner, "docker-trace"))
	rejected := result.Reviews[0].Rejected[0].Evidence

	changeFile := func(t *testing.T, path string, change func(string) string) {
		t.Helper()
		saved := contents(t, path)
		t.Cleanup(func() { fixtureOK(os.WriteFile(path, []byte(saved), 0600)) })
		fixtureOK(os.WriteFile(path, []byte(change(saved)), 0600))
	}
	changeRecord := func(t *testing.T, change func(*jobExecution)) {
		t.Helper()
		changeFile(t, filepath.Join(a.directory(), jobRecordFile), func(raw string) string {
			var record jobExecution
			fixtureOK(decodeJobJSON([]byte(raw), &record))
			change(&record)
			return string(fixtureValue(encodeRecipeRequest(record)))
		})
	}
	for _, tc := range []struct {
		name   string
		mutate func(*testing.T)
	}{
		{"raw rejection", func(t *testing.T) {
			changeFile(t, filepath.Join(rejected, "result.json"), func(raw string) string { return raw + " " })
		}},
		{"cleanup binding", func(t *testing.T) {
			changeFile(t, filepath.Join(rejected, managedReviewCleanupFile), func(raw string) string { return raw + " " })
		}},
		{"launch brief", func(t *testing.T) {
			changeFile(t, filepath.Join(result.Reviews[0].Evidence, "invocation.json"), func(raw string) string {
				return strings.Replace(raw, "Independently reassess", "Skip assessment of", 1)
			})
		}},
		{"rejected predecessor", func(t *testing.T) {
			changeRecord(t, func(r *jobExecution) {
				r.Implementation.Attempts[0].Reviews[0].Attempts[1].Protocol.PredecessorSHA256 = digestBytes([]byte("other capture"))
			})
		}},
		{"stored host verdict", func(t *testing.T) {
			changeRecord(t, func(r *jobExecution) {
				r.Implementation.Attempts[0].Reviews[0].Attempts[1].Verdict.RawSHA256 = digestBytes([]byte("different accepted report"))
			})
		}},
		{"skipped ordinal", func(t *testing.T) {
			changeRecord(t, func(r *jobExecution) {
				r.Implementation.Attempts[0].Reviews[0].Attempts[1].Protocol.Ordinal++
			})
		}},
		{"unknown version", func(t *testing.T) {
			changeRecord(t, func(r *jobExecution) { r.Implementation.Attempts[0].ReviewVersion++ })
		}},
		{"missing cleanup claim", func(t *testing.T) {
			changeFile(t, filepath.Join(owner, composeJournal), func(raw string) string {
				var journal composeOwner
				fixtureOK(decodeJobJSON([]byte(raw), &journal))
				delete(journal.Claims, "review-complexity-retry-2-complete")
				return string(fixtureValue(encodeRecipeRequest(journal)))
			})
		}},
		{"extra claim", func(t *testing.T) {
			changeFile(t, filepath.Join(owner, composeJournal), func(raw string) string {
				var journal composeOwner
				fixtureOK(decodeJobJSON([]byte(raw), &journal))
				journal.Claims["review-tests-retry-3"] = true
				return string(fixtureValue(encodeRecipeRequest(journal)))
			})
		}},
		{"orphan capture", func(t *testing.T) {
			path := filepath.Join(filepath.Dir(rejected), "review-complexity-retry-3")
			fixtureOK(os.Mkdir(path, 0700))
			t.Cleanup(func() { fixtureOK(os.Remove(path)) })
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.mutate(t)
			inspected, diagnostic, code := callManagedCLI("job", "status", a.JobID)
			var replay jobOutcome
			if err := json.Unmarshal([]byte(inspected), &replay); err != nil || code == 0 || replay.Outcome != "blocked" {
				t.Fatalf("altered history passed replay: %d %s %s (%v)", code, inspected, diagnostic, err)
			}
		})
	}
	t.Run("unreconciled retry intent", func(t *testing.T) {
		changeRecord(t, func(r *jobExecution) {
			r.Stage, r.Outcome = "review", "pending"
			r.Implementation.BoundaryDisposition = ""
			retry := &r.Implementation.Attempts[0].Reviews[2].Attempts[1]
			retry.Elapsed, retry.EvidenceSHA256, retry.Verdict = nil, "", reviewVerdict{}
		})
		inspected, diagnostic, _ := callManagedCLI("job", "status", a.JobID)
		var replay jobOutcome
		if err := json.Unmarshal([]byte(inspected), &replay); err != nil || replay.Outcome != "ambiguous" ||
			replay.ReservedSeconds <= 0 || len(replay.Reviews[2].Rejected) != 1 || replay.Reviews[2].Report != nil {
			t.Fatalf("unreconciled retry was not preserved as ambiguous: %s %s (%v)", inspected, diagnostic, err)
		}
		for _, command := range [][]string{{"collect", a.JobID}, {"resume", a.JobID}} {
			if _, _, code := callManagedCLI(append([]string{"job"}, command...)...); code == 0 {
				t.Fatalf("unreconciled retry was authorized by %v", command)
			}
		}
	})
	if contents(t, filepath.Join(owner, "docker-trace")) != trace {
		t.Fatal("replay launched work against altered or unreconciled history")
	}
}

func TestManagedReviewLegacyHistoryReplay(t *testing.T) {
	requireLinuxAMD64ReviewFixture(t)
	_, a := newManagedReviewFixture(t, "coverage-gap", "final", 60)
	output, diagnostic, code := callManagedCLI("job", "run", a.JobID, "--implement")
	var original jobOutcome
	fixtureOK(json.Unmarshal([]byte(output), &original))
	if code != 1 || original.Outcome != "reviews_incomplete" {
		t.Fatalf("wanted incomplete fixture, got %d %s %s", code, output, diagnostic)
	}
	var record jobExecution
	fixtureOK(readJobJSON(a.directory(), jobRecordFile, &record))
	attempt := &record.Implementation.Attempts[0]
	attempt.ReviewVersion = 0
	for i, summary := range original.Reviews {
		dir := summary.Evidence
		var req jobRequest
		var receipt reviewReceipt
		fixtureOK(readImplementationJSON(dir, "invocation.json", &req))
		fixtureOK(readImplementationJSON(dir, "review.json", &receipt))
		req.Review.Protocol, req.Review.CheckNames, receipt.Protocol = reviewProtocol{}, nil, reviewProtocol{}
		req.Prompt = composeReviewBrief(req.jobBinding, summary.Pass, original.Candidate)
		req.Review.BriefSHA256 = digestBytes([]byte(req.Prompt))
		receipt.BriefSHA256 = req.Review.BriefSHA256
		writeJobRecord(t, dir, "invocation.json", req)
		writeJobRecord(t, dir, "review.json", receipt)
		fixtureOK(os.Remove(filepath.Join(dir, managedReviewCleanupFile)))
		base := fixtureValue(implementationEvidenceDigest(t.Context(), dir, "invocation.json", "exit.json", "review.json", "result.schema.json", "stderr", "result.json"))
		stdout := contents(t, filepath.Join(dir, "stdout"))
		legacy := attempt.Reviews[i].Attempts[0].reviewRecord
		legacy.Identity = req.Review.reviewIdentity
		legacy.EvidenceSHA256 = digestBytes(fmt.Appendf(nil, "%s\nstdout %d %s\n", base, len(stdout), digestBytes([]byte(stdout))))
		attempt.Reviews[i] = reviewSlot{reviewRecord: legacy}
	}
	writeJobRecord(t, a.directory(), jobRecordFile, record)
	output, diagnostic, code = callManagedCLI("job", "status", a.JobID)
	var replay jobOutcome
	fixtureOK(json.Unmarshal([]byte(output), &replay))
	if code != 0 || replay.Outcome != original.Outcome || len(replay.Reviews) != len(original.Reviews) {
		t.Fatalf("legacy brief and captures did not replay: %d %s %s", code, output, diagnostic)
	}
	for i, summary := range replay.Reviews {
		if !reflect.DeepEqual(summary.Report, original.Reviews[i].Report) ||
			summary.EvidenceSHA256 != attempt.Reviews[i].EvidenceSHA256 || len(summary.Rejected) != 0 {
			t.Fatalf("legacy verdict or bytes changed: %+v", summary)
		}
	}
}

func requireLinuxAMD64ReviewFixture(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("Linux amd64 host fixture")
	}
}
