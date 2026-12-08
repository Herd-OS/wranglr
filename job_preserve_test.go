package main

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

func TestPreserveInterruptedImplementation(t *testing.T) {
	f, brief := sandboxFixture(t, "2", "success", reviewFixtureConfig)
	brief.RequiredChecks = []string{"inspect value", "literal arguments"}
	a := approveImplementation(t, brief, 30, 2)
	implementationFault(t, f, a, "preserve-dirty-turn")
	initial := requireJobState(t, f, a.JobID, "run", 1, "ambiguous", "unknown", "--implement")
	job, execution := a.directory(), initial.EvidenceDir
	preservation := filepath.Join(execution, jobPreservationDir)
	saved := filepath.Join(preservation, "attempt-2")
	boundary := filepath.Join(f.base, "separate boundary", a.JobID)
	checkout := filepath.Join(boundary, "boundary checkout")
	recordPath := filepath.Join(job, jobRecordFile)

	// Model a host crash with the claimed turn still pending. The failed
	// wrapper's partial native stdout cannot select a root or settle timing.
	var record jobExecution
	fixtureOK(readJobJSON(job, jobRecordFile, &record))
	record.Stage, record.Outcome, record.FailedStep, record.Diagnostic = "turn", "pending", "", ""
	record.Implementation.BoundaryDisposition = ""
	fixtureOK(record.save(job))
	executionBefore := contents(t, recordPath)
	calls := jobCalls(t, f, a.JobID)
	lock := fixtureValue(os.Open(job))
	fixtureOK(syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB))
	requireJobState(t, f, a.JobID, "stop", 1, "busy", "", "--preserve")
	fixtureOK(lock.Close())
	if !slices.Equal(calls, jobCalls(t, f, a.JobID)) || requireAbsent(execution, jobPreservationDir) != nil {
		t.Fatal("busy preserve left an effect or intent")
	}

	index := contents(t, filepath.Join(checkout, ".git", "index"))
	assertWork := func() {
		t.Helper()
		for name, want := range map[string]string{
			".git/index": index, "mixed": "unstaged\x00bytes\n", "untracked": "untracked\x00bytes", "ignored": "ignored\x00sentinel",
		} {
			if got := contents(t, filepath.Join(checkout, name)); got != want {
				t.Fatalf("changed retained %s", name)
			}
		}
		if leadFixtureGit(t, checkout, "rev-parse", "HEAD") != a.CommitID+"\n" ||
			leadFixtureGit(t, checkout, "symbolic-ref", "HEAD") != a.branchRef()+"\n" ||
			leadFixtureGit(t, checkout, "show", ":mixed") != "staged\x00bytes\n" {
			t.Fatal("preservation changed the retained index or HEAD")
		}
	}
	implementationFault(t, f, a, "preserve-unreachable")
	failed := requireJobState(t, f, a.JobID, "stop", 1, "ambiguous", "unknown", "--preserve")
	first := filepath.Join(preservation, "attempt-1")
	failedExit := contents(t, filepath.Join(first, "stop", "exit.json"))
	if failed.Preservation.State != "unresolved" || failed.Preservation.EvidenceDir != first ||
		requireAbsent(first, "receipt.json") != nil {
		t.Fatal("transport failure published a preservation result")
	}
	requireJobState(t, f, a.JobID, "status", 1, "ambiguous", "unknown")
	implementationFault(t, f, a, "preserve-dirty-turn")
	preserved := requireJobState(t, f, a.JobID, "stop", 0, "ambiguous", "quiescent_retained", "--preserve")
	if p := preserved.Preservation; p == nil || p.State != "verified" || !p.Quiescent || !p.PermanentFence ||
		!p.SandboxOnlyWork || p.Checkout != checkout || p.EvidenceDir != saved || p.VerifiedActiveSeconds == nil || *p.VerifiedActiveSeconds != 22 ||
		preserved.ReservedSeconds != 30 || preserved.RemainingSeconds != nil || preserved.NativeSessionID != "" ||
		preserved.CurrentStage != "turn" || preserved.LastAttempt != 1 {
		t.Fatalf("incorrect preservation report %+v, preservation %+v", preserved, p)
	}
	assertWork()
	owned := fakeBoundary{base: f.base, dir: boundary, req: jobRequest{jobBinding: a.binding()}}
	if ordinal := fixtureValue(strconv.Atoi(contents(t, owned.ownership("retain-fence")))); ordinal <= 1 ||
		requireAbsent(boundary, "isolated-auth-placeholder") != nil ||
		requireAbsent(boundary, "owned-service-running") != nil ||
		requireAbsent(boundary, reviewOperation(reviewPasses[0])) != nil ||
		contents(t, filepath.Join(first, "stop", "exit.json")) != failedExit ||
		requireAbsent(f.base, filepath.Base(owned.ownership("destroy-fence"))) != nil {
		t.Fatal("preservation failed to fence or remove copied auth, or destroyed resources")
	}
	calls = append(calls, "stop", "stop")
	if got := jobCalls(t, f, a.JobID); !slices.Equal(got, calls) {
		t.Fatalf("expected one unreachable attempt and one reobservation, got %v", got)
	}
	if !reflect.DeepEqual(preserved, requireJobState(t, f, a.JobID, "status", 0, "ambiguous", "quiescent_retained")) {
		t.Fatal("local status differs from the verified retention observation")
	}
	requireJobState(t, f, a.JobID, "stop", 0, "ambiguous", "quiescent_retained", "--preserve")
	requireJobState(t, f, a.JobID, "resume", 1, "ambiguous", "quiescent_retained")
	if _, err := collectJob(t.Context(), a.JobID, ""); err == nil || !strings.Contains(err.Error(), "preservation evidence") {
		t.Fatalf("retained work reached collection: %v", err)
	}
	for _, tc := range []struct {
		name, path string
		corrupt    func(string) string
	}{
		{"missing intent", "intent.json", nil},
		{"forged intent", "intent.json", func(s string) string { return strings.Replace(s, "implementation_retain", "implementation_destroy", 1) }},
		{"missing wrapper", "stop/exit.json", nil},
		{"missing stop receipt", "stop/stopped.json", nil},
		{"wrong fence", "stop/stopped.json", func(s string) string { return strings.Replace(s, `"closed_through":1`, `"closed_through":2`, 1) }},
		{"review resources retained", "stop/stopped.json", func(s string) string {
			return strings.Replace(s, `"review_resources_removed":true`, `"review_resources_removed":false`, 1)
		}},
		{"nonpermanent fence", "stop/stopped.json", func(s string) string {
			return strings.Replace(s, `"permanently_fenced":true`, `"permanently_fenced":false`, 1)
		}},
		{"missing publication", "receipt.json", nil},
		{"changed digest", "receipt.json", func(string) string { return "{}" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(saved, tc.path)
			if tc.path == "intent.json" {
				path = filepath.Join(preservation, tc.path)
			}
			raw := contents(t, path)
			if tc.corrupt == nil {
				fixtureOK(os.Remove(path))
			} else if changed := tc.corrupt(raw); changed != raw {
				write(t, path, changed, 0600)
			} else {
				t.Fatal("fixture did not modify evidence")
			}
			t.Cleanup(func() { write(t, path, raw, 0600) })
			if tc.path == "stop/stopped.json" && tc.corrupt != nil {
				rebindPreservationFixture(t, saved)
			}
			out := requireJobState(t, f, a.JobID, "status", 1, "ambiguous", "unknown")
			if out.Preservation.State != "unresolved" || out.Preservation.Checkout != "" || out.Preservation.Quiescent {
				t.Fatalf("invalid evidence produced a verified observation: %+v", out.Preservation)
			}
			requireJobState(t, f, a.JobID, "resume", 1, "ambiguous", "unknown")
		})
	}
	t.Run("foreign locator leaves the fence verified", func(t *testing.T) {
		path := filepath.Join(saved, "stop", "stopped.json")
		raw := contents(t, path)
		t.Cleanup(func() { write(t, path, raw, 0600) })
		var stopped implementationRetained
		fixtureOK(readImplementationJSON(filepath.Dir(path), filepath.Base(path), &stopped))
		stopped.CheckoutLocator.JobID = "other-job"
		fixtureOK(replaceJSON(filepath.Dir(path), filepath.Base(path), ".fixture-", stopped, false))
		rebindPreservationFixture(t, saved)
		out := requireJobState(t, f, a.JobID, "status", 0, "ambiguous", "quiescent_retained")
		if !out.Preservation.Quiescent || out.Preservation.Checkout != "" || out.Preservation.Inspection != "blocked_unverified_checkout" {
			t.Fatalf("foreign locator changed fence or checkout verification: %+v", out.Preservation)
		}
	})
	marker := filepath.Join(saved, publicationMarker(preservationTemp))
	write(t, marker, "", 0600)
	requireJobState(t, f, a.JobID, "status", 1, "ambiguous", "unknown")
	fixtureOK(os.Remove(marker))
	if contents(t, recordPath) != executionBefore || !slices.Equal(jobCalls(t, f, a.JobID), calls) {
		t.Fatal("reconciliation modified the ledger or replayed a boundary operation")
	}
	assertWork()

	requireJobState(t, f, a.JobID, "stop", 0, "stopped", "removed")
	removed := requireJobState(t, f, a.JobID, "status", 0, "ambiguous", "removed")
	if removed.Preservation.State != "superseded_by_removal" || removed.Preservation.Checkout != "" ||
		requireAbsent(saved, "receipt.json") == nil {
		t.Fatal("confirmed removal did not supersede the historical observation")
	}
}

func TestPreserveWithoutVerifiedCheckout(t *testing.T) {
	f, brief := implementationFixture(t)
	a := approveImplementation(t, brief, 30, 2)
	implementationFault(t, f, a, "preserve-incomplete-prepare")
	requireJobState(t, f, a.JobID, "run", 1, "ambiguous", "unknown", "--implement")
	out := requireJobState(t, f, a.JobID, "stop", 0, "ambiguous", "quiescent_retained", "--preserve")
	p := out.Preservation
	if p == nil || !p.Quiescent || !p.PermanentFence || p.Checkout != "" || p.Inspection != "blocked_unverified_checkout" {
		t.Fatalf("partial preparation yielded a checkout locator or lost verified fence: %+v", p)
	}
	if _, err := collectJob(t.Context(), a.JobID, ""); err == nil {
		t.Fatal("unlocated retained boundary was collectible")
	}
}

func TestPreserveKeepsVerifiedRepairResumable(t *testing.T) {
	f, brief := implementationFixture(t)
	a := approveImplementation(t, brief, 30, 2)
	requireJobState(t, f, a.JobID, "run", 0, "repair_pending", "quiescent_retained", "--implement")
	before := jobCalls(t, f, a.JobID)
	out := requireJobState(t, f, a.JobID, "stop", 1, "repair_pending", "quiescent_retained", "--preserve")
	if !slices.Equal(before, jobCalls(t, f, a.JobID)) || requireAbsent(out.EvidenceDir, jobPreservationDir) != nil {
		t.Fatal("preserve fenced a verified resumable repair")
	}
}

func rebindPreservationFixture(t *testing.T, attempt string) {
	t.Helper()
	path := filepath.Join(attempt, "receipt.json")
	raw := contents(t, path)
	t.Cleanup(func() { write(t, path, raw, 0600) })
	var receipt jobPreservationReceipt
	fixtureOK(readImplementationJSON(attempt, "receipt.json", &receipt))
	receipt.StopSHA256 = fixtureValue(implementationEvidenceDigest(t.Context(), filepath.Join(attempt, "stop"), "invocation.json", "exit.json", "stopped.json"))
	fixtureOK(replaceJSON(attempt, "receipt.json", ".fixture-", receipt, false))
}

func TestPreserveUnresolvedCollectCarriesOnlyVerifiedTime(t *testing.T) {
	f, brief := implementationFixture(t)
	a := approveImplementation(t, brief, 30, 2)
	implementationFault(t, f, a, "preserve-lost-collect")
	prior := requireJobState(t, f, a.JobID, "run", 1, "ambiguous", "unknown", "--implement")
	var record jobExecution
	fixtureOK(readJobJSON(a.directory(), jobRecordFile, &record))
	record.Stage, record.Outcome, record.FailedStep, record.Diagnostic = "collect", "pending", "", ""
	record.Implementation.BoundaryDisposition = ""
	fixtureOK(record.save(a.directory()))
	known := *record.CarriedConsumption.ActiveSeconds + *record.Implementation.Attempts[0].TurnElapsed
	preserved := requireJobState(t, f, a.JobID, "stop", 0, "ambiguous", "quiescent_retained", "--preserve")
	if preserved.Preservation.VerifiedActiveSeconds == nil || *preserved.Preservation.VerifiedActiveSeconds != known ||
		preserved.ReservedSeconds != prior.ReservedSeconds || preserved.ReservedSeconds <= 0 ||
		preserved.RemainingSeconds != nil || preserved.Consumption.ActiveSeconds != nil || *preserved.ValidationCorrections != 0 {
		t.Fatalf("the verified turn and unresolved collection were conflated: %+v %+v", preserved, preserved.Preservation)
	}
	turn := filepath.Join(prior.EvidenceDir, "implementation-1", "turn", "turn.json")
	fixtureOK(os.Remove(turn))
	unverified := requireJobState(t, f, a.JobID, "status", 0, "ambiguous", "quiescent_retained")
	if unverified.Preservation.VerifiedActiveSeconds != nil || !strings.Contains(unverified.Reason, "recorded consumption could not be verified") {
		t.Fatalf("missing native timing was treated as verified: %+v", unverified)
	}
}
