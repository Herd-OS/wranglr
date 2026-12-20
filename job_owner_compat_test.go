package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

const ownerFixtureRationale = "The fixed value is intentional for this fixture; accepting the unexercised alternate for local collection."

func ownerFixtureSupported() bool {
	return runtime.GOOS == "linux" && runtime.GOARCH == "amd64"
}

func requireOwnerFixtureHost(t *testing.T) {
	t.Helper()
	if !ownerFixtureSupported() {
		t.Skip("Linux amd64 host fixture")
	}
}

func ownerFixtureDigests(status jobOutcome) map[string]string {
	digests := make(map[string]string, len(status.Reviews))
	for _, review := range status.Reviews {
		digests[review.Pass] = review.EvidenceSHA256
	}
	return digests
}

func assertOwnerFixtureStatus(t *testing.T, status jobOutcome) {
	t.Helper()
	if !revisionPattern.MatchString(status.Candidate) || status.CurrentStage != "finished" || status.LastAttempt != 1 ||
		status.CleanupPending || status.BoundaryState != "removed" ||
		(status.Validation != "passed" && status.Validation != "no_checks_required") || len(status.Reviews) != len(reviewPasses) {
		t.Fatalf("unexpected findings fixture status: %+v", status)
	}
	for i, summary := range status.Reviews {
		report := summary.Report
		if summary.Pass != reviewPasses[i] || summary.State != "complete" ||
			!proposalDigest.MatchString(summary.EvidenceSHA256) || report == nil || report.Pass != summary.Pass ||
			report.Candidate != status.Candidate || report.Coverage != "complete" || len(report.Gaps) != 0 {
			t.Fatalf("fixture pass %d was not verified: %+v", i, summary)
		}
		var findings []reviewFinding
		if summary.Pass == "correctness" {
			position := "1"
			findings = []reviewFinding{{
				Location:    reviewLocation{Kind: "source", Revision: &status.Candidate, Reference: "application.txt", Position: &position},
				Observation: "The fixture uses one fixed value.",
				Impact:      "An alternate value is not exercised.",
				Suggestion:  "Add an alternate-value case.",
			}}
		}
		if len(report.Findings) != len(findings) || (len(findings) == 1 && !reflect.DeepEqual(report.Findings, findings)) {
			t.Fatalf("wrong fixture findings for %s: %+v", summary.Pass, report.Findings)
		}
	}
}

func assertOwnerFixtureEvidenceUnchanged(t *testing.T, a approvedPlan) {
	t.Helper()
	// Include the sealed handoff, ledger, frozen kit, complete captures and
	// synthetic runner journal. Ignore the new delivery and its scratch namespace.
	snapshot := func() map[string]struct {
		Mode   os.FileMode
		Digest string
	} {
		t.Helper()
		files := make(map[string]struct {
			Mode   os.FileMode
			Digest string
		})
		dir := a.directory()
		fixtureOK(filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if filepath.Dir(path) == dir && (entry.Name() == "checkout" || entry.Name() == "delivery.git" ||
				strings.HasPrefix(entry.Name(), ".delivery-")) {
				return fs.SkipDir
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			file := files[path]
			file.Mode = info.Mode()
			if info.Mode().IsRegular() {
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				file.Digest = digestBytes(data)
			} else if info.Mode()&os.ModeSymlink != 0 {
				file.Digest, err = os.Readlink(path)
				if err != nil {
					return err
				}
			}
			files[path] = file
			return nil
		}))
		return files
	}
	before := snapshot()
	t.Cleanup(func() {
		after := snapshot()
		for path, want := range before {
			if after[path] != want {
				t.Errorf("owner acceptance changed fixture evidence %s", path)
			}
			delete(after, path)
		}
		for path := range after {
			t.Errorf("owner acceptance added fixture evidence %s", path)
		}
	})
}

// Reproduce after committing the candidate, from the candidate checkout:
//
//	dir=$(mktemp -d)
//	mkdir "$dir/baseline" "$dir/variant"
//	git archive 028f1e959402b669d02cc76000e93a0de7f5c3ba | tar -x -C "$dir/baseline"
//	git archive HEAD | tar -x -C "$dir/variant"
//	cp compose_managed_test.go compose_review_test.go job_owner_compat_test.go "$dir/baseline/"
//	sed -i 's/composeEntry, composeRunner, operation}/composeEntry, composeRunner, operation + "-fixture-incompatible"}/' "$dir/variant/compose_setup.go"
//	export GOPROXY=off GOTOOLCHAIN=local
//	go -C "$dir/baseline" test -c -o "$dir/baseline.test" .
//	go build -buildvcs=false -o "$dir/candidate" .
//	go -C "$dir/variant" build -buildvcs=false -o "$dir/incompatible" .
//	WRANGLR_OWNER_FIXTURE_CANDIDATE="$dir/candidate" WRANGLR_OWNER_FIXTURE_INCOMPATIBLE="$dir/incompatible" \
//	  "$dir/baseline.test" -test.v -test.run '^TestOwnerAcceptanceOfflineBaselineCompatibility$'
//
// Only synthetic test sources are overlaid on the baseline.
func TestOwnerAcceptanceOfflineBaselineCompatibility(t *testing.T) {
	candidate := os.Getenv("WRANGLR_OWNER_FIXTURE_CANDIDATE")
	incompatible := os.Getenv("WRANGLR_OWNER_FIXTURE_INCOMPATIBLE")
	if candidate == "" && incompatible == "" {
		t.Skip("requires locally built candidate and incompatible verifiers")
	}
	if !filepath.IsAbs(candidate) || !filepath.IsAbs(incompatible) {
		t.Fatal("compatibility verifiers must both have absolute paths")
	}
	requireOwnerFixtureHost(t)
	f, a := newManagedReviewFixture(t, "owner-findings", "final", 60)
	requireJobState(t, f, a.JobID, "run", 0, "reviews_complete_with_findings", "removed", "--implement")

	// Remove all access to the current kit and give the verifiers a Git-only PATH.
	fixtureOK(os.Rename(a.Setup.Cookbook, filepath.Join(f.base, "unavailable-cookbook")))
	fixtureOK(os.Remove(filepath.Join(f.p.state, "verified.json")))
	fixtureOK(os.Remove(filepath.Join(f.base, "isolated-native-login.json")))
	gitPath := fixtureValue(exec.LookPath("git"))
	bin := t.TempDir()
	fixtureOK(os.Symlink(gitPath, filepath.Join(bin, "git")))
	t.Setenv("PATH", bin)
	assertCollectIsolation(t, f, a)
	assertOwnerFixtureEvidenceUnchanged(t, a)

	status := requireJobState(t, f, a.JobID, "status", 0, "reviews_complete_with_findings", "removed")
	assertOwnerFixtureStatus(t, status)
	if status.Validation != "passed" {
		t.Fatalf("baseline validation is %q", status.Validation)
	}
	requireCollectRefusal(t, f, a, "has no deliverable reviewed candidate")
	store := filepath.Join(a.directory(), "delivery.git")
	assertAbsent(t, store)

	path := filepath.Join(f.base, "synthetic owner decision.json")
	decision := map[string]any{"version": 1, "decision": "accept_unresolved_findings",
		"job_id": a.JobID, "candidate": status.Candidate, "reviews": ownerFixtureDigests(status), "rationale": ownerFixtureRationale}
	write(t, path, string(fixtureValue(json.Marshal(decision))), 0600)
	collectArgs := []string{"job", "collect", a.JobID, "--owner-acceptance", path}
	var diag bytes.Buffer
	cmd := exec.CommandContext(t.Context(), incompatible, collectArgs...)
	cmd.Stderr = &diag
	if out, err := cmd.Output(); err == nil || len(out) != 0 ||
		!strings.Contains(diag.String(), "shipped versioned literal entry points") {
		t.Fatalf("incompatible verifier: stdout %q, stderr %q, error %v", out, &diag, err)
	}
	assertAbsent(t, store)

	data := fixtureValue(exec.CommandContext(t.Context(), candidate, "job", "status", a.JobID).Output())
	var replayed jobOutcome
	fixtureOK(decodeJobJSON(data, &replayed))
	if !reflect.DeepEqual(replayed, status) {
		t.Fatalf("candidate status differs from baseline: %+v vs %+v", replayed, status)
	}
	collect := exec.CommandContext(t.Context(), candidate, collectArgs...)
	data, err := collect.CombinedOutput()
	if err != nil {
		t.Fatalf("candidate collect: %v: %s", err, data)
	}
	var result struct {
		deliveryResult
		Receipt string `json:"owner_acceptance_receipt"`
	}
	fixtureOK(decodeJobJSON(data, &result))
	if result.Candidate != status.Candidate || result.DeliveryGitDir != store || result.Validation != status.Validation ||
		result.Outcome != status.Outcome || result.Receipt != filepath.Join(store, "wranglr-owner-acceptance.json") {
		t.Fatalf("wrong baseline delivery: %+v", result)
	}
	assertDeliveryGit(t, result.deliveryResult, a)
	var audit struct {
		Version          int             `json:"version"`
		Decision         json.RawMessage `json:"decision"`
		Attempt          int             `json:"attempt"`
		HandoffSHA256    string          `json:"handoff_sha256"`
		ManifestSHA256   string          `json:"review_manifest_sha256"`
		CollectionSHA256 string          `json:"collection_sha256"`
		RecordedAt       time.Time       `json:"recorded_at"`
	}
	fixtureOK(readJobJSON(store, filepath.Base(result.Receipt), &audit))
	var record jobExecution
	fixtureOK(readJobJSON(a.directory(), jobRecordFile, &record))
	attempt := record.Implementation.Attempts[0]
	info := fixtureValue(os.Lstat(result.Receipt))
	var actual, supplied map[string]any
	fixtureOK(json.Unmarshal(audit.Decision, &actual))
	fixtureOK(json.Unmarshal([]byte(contents(t, path)), &supplied))
	if audit.Version != 1 || audit.Attempt != 1 || audit.HandoffSHA256 != handoffDigest(a) ||
		audit.ManifestSHA256 != attempt.ReviewManifestSHA256 || audit.CollectionSHA256 != attempt.CollectionSHA256 ||
		audit.RecordedAt.IsZero() || audit.RecordedAt.Location() != time.UTC || info.Mode() != 0600 ||
		!reflect.DeepEqual(actual, supplied) {
		t.Fatalf("wrong receipt for replayed baseline: %+v", audit)
	}
	t.Logf("replayed baseline job %s, candidate %s, reviews %v", a.JobID, result.Candidate, ownerFixtureDigests(status))
}
