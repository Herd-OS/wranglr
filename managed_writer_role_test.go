package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testStagedWriterRole(t *testing.T) {
	t.Helper()
	for _, selection := range []struct {
		name, prior string
		resolution  bool
	}{
		{"ordinary", "096934917a381746b5e4d5643b4cb8b98e4aee4f734d23d244552986507f1a21", false},
		{"resolution", "5d1d66c25989dbf1035b89839b9aa355eed031094e284cc052b0fbb392a3f9cf", true},
	} {
		t.Run(selection.name+" staged role", func(t *testing.T) {
			var brief planningBrief
			if selection.resolution {
				_, brief = sandboxFixture(t, "2", "success", resolutionFixtureConfig)
				brief.RequiredChecks = []string{"inspect value", "literal arguments"}
			} else {
				_, brief = implementationFixture(t)
			}
			a := approveImplementation(t, brief, 600, 2)
			job := a.directory()
			_, book, err := admitJob(job)
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(job, jobAttemptDir)
			mkdir(t, dir)
			checks, err := book.Config.resolveImplementationChecks(a.RequiredChecks)
			if err != nil {
				t.Fatal(err)
			}
			inputs, role, err := stageImplementationInputs(t.Context(), job, dir, a, book, checks)
			if err != nil {
				t.Fatal(err)
			}
			if err := verifyImplementationRole(dir, role, selection.resolution, identifyFile); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "implementation-role.toml")
			current := contents(t, path)
			for _, instruction := range []string{
				"git var GIT_AUTHOR_IDENT", "git var GIT_COMMITTER_IDENT",
				"You may run useful task-local development tests in the writer sandbox.",
				"the host runs the sealed required cookbook check commands during collection in a separate check environment",
				"Do not run those commands, switch UID, or treat their absence in the writer sandbox as a blocker.",
			} {
				if !strings.Contains(current, instruction) {
					t.Fatalf("missing role instruction %q", instruction)
				}
			}
			start := strings.Index(current, "Write only")
			end := strings.Index(current, "Keep the approved spec")
			prior := current[:start] + "Write only in the isolated job checkout. Use the configured approved Git identity and commit a nonempty linear candidate on the job topic branch.\n" + current[end:]
			if digestBytes([]byte(prior)) != selection.prior {
				t.Fatal("fixture differs from the approved prior role")
			}
			write(t, path, prior, 0600)
			frozen := fileDigest{implementerFile, selection.prior}
			record := newJobExecution(jobOutcome{jobRecordedOutcome: jobRecordedOutcome{JobID: a.JobID, EvidenceDir: dir}}, a, inputs, "")
			record.Implementation = &implementationExecution{
				Role: frozen, HandoffSHA256: handoffDigest(a), Checks: checks,
				ReviewsEnabled: book.Config.ImplementationReviews, ResolutionEnabled: selection.resolution,
			}
			identify := boundedInputs(t.Context())
			if _, _, err := record.recordedImplementationInputs(job, identify); err != nil {
				t.Fatalf("historical job refused its archived role: %v", err)
			}
			if step, outcome, err := record.runImplementationAttempt(t.Context(), job, a, inputs, ""); step != "turn" ||
				outcome != "blocked" || err == nil || !strings.Contains(err.Error(), "unsupported frozen native implementer role") {
				t.Fatalf("initial dispatch accepted the archived role: %s %s %v", step, outcome, err)
			}
			if err := verifyStagedImplementationRole(dir, frozen, selection.resolution, true, identify); err != nil {
				t.Fatalf("recorded selection refused: %v", err)
			}
			for _, tc := range []struct {
				role                   fileDigest
				resolution, allowPrior bool
			}{
				{frozen, !selection.resolution, true},
				{frozen, selection.resolution, false},
				{fileDigest{"codex/agents/alias.toml", selection.prior}, selection.resolution, true},
				{role, selection.resolution, true},
			} {
				if err := verifyStagedImplementationRole(dir, tc.role, tc.resolution, tc.allowPrior, identify); err == nil {
					t.Fatalf("admitted different role, selection, initial dispatch, or staged bytes: %+v", tc)
				}
			}

			record.NativeSessionID = fixtureID
			record.Implementation.Attempts = []implementationAttempt{{Candidate: a.CommitID}, {Candidate: a.CommitID}}
			operation, expected := "turn", record.implementationRequest(2)
			if selection.resolution {
				operation = "resolution-assess"
				expected = record.resolutionRequest(2, operation)
				expected.Mode = resolutionAssess
			}
			turn := filepath.Join(dir, operation)
			mkdir(t, turn)
			recorded := expected
			recorded.ArtifactDir, recorded.Schema = turn, filepath.Join(turn, "result.schema.json")
			writeJobRecord(t, turn, "invocation.json", recorded)
			writeJobRecord(t, turn, "exit.json", jobProcessStatus{})
			if _, _, err := verifyImplementationInvocation(dir, operation, expected); err != nil {
				t.Fatalf("recorded role failed exact dispatch replay: %v", err)
			}
			expected.Implementation = &implementationDispatch{Role: role}
			if _, _, err := verifyImplementationInvocation(dir, operation, expected); err == nil {
				t.Fatal("replay accepted a different role")
			}
			write(t, path, prior+"\n", 0600)
			if _, _, err := record.recordedImplementationInputs(job, identify); err == nil {
				t.Fatal("historical job accepted altered archived role bytes")
			}
			if raw, err := os.ReadFile(path); err != nil || !bytes.Equal(raw, []byte(prior+"\n")) {
				t.Fatalf("verification changed archived bytes: %v", err)
			}
		})
	}
}
