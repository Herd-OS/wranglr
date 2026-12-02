package main

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

const reviewFixtureRoot = "00000002-1111-2222-3333-bbbbbbbbbbbb"

type reviewRunCapture struct {
	receipt   reviewReceipt
	report    string
	eventRoot string
	completed bool
}

func TestReviewRunRejectsContradictoryEvidence(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	writer := jobContext{Boundary: "boundary", Checkout: "writer-checkout", Private: "writer-home", Workdir: filepath.Join(dir, "writer")}
	r := jobExecution{
		jobRecordedOutcome: jobRecordedOutcome{NativeSessionID: fixtureID},
		Implementation: &implementationExecution{
			Prepared: &implementationPrepared{Context: implementationContext{jobContext: writer}},
		},
	}
	binding := jobBinding{
		JobID: "plan-fixture", Branch: "fixture", Commit: strings.Repeat("a", 40), Parent: strings.Repeat("b", 40),
		SpecPath: "spec.md", SpecSHA256: digestBytes([]byte("approved spec")),
	}
	identity := reviewIdentity{
		Pass: "correctness", Candidate: strings.Repeat("c", 40), SpecMode: "100644",
		CollectionSHA256: digestBytes([]byte("collection")), ManifestSHA256: digestBytes([]byte("manifest")),
		Role:        fileDigest{"agents/wranglr-review-correctness.toml", digestBytes([]byte("role"))},
		Skill:       fileDigest{"skills/wranglr-review/SKILL.md", digestBytes([]byte("skill"))},
		BriefSHA256: digestBytes([]byte("brief")), SchemaSHA256: digestBytes([]byte(reviewResultSchema)),
	}
	req := jobRequest{Version: jobAgreement, jobBinding: binding, Mode: "review", Attempt: 1, Codex: fixtureJobCodex,
		Seconds: 10, Review: &reviewDispatch{reviewIdentity: identity}}
	view := jobContext{Boundary: writer.Boundary, Checkout: "review-checkout", Private: "current-home",
		Workdir: filepath.Join(dir, "reader"), Policy: "read-only"}
	git := reviewGit{
		Checkout: writer.Checkout, Workdir: writer.Workdir, Ref: "refs/heads/fixture", Candidate: identity.Candidate,
		Commit: binding.Commit, Parent: binding.Parent, SpecSHA256: binding.SpecSHA256, SpecMode: identity.SpecMode,
		VerifiedHistory: true, CleanIndex: true, CleanWorktree: true, SelfContainedGit: true,
	}
	observed := reviewObservation{
		Boundary: writer.Boundary, Authority: git, View: git, WriterFenced: true, Quiescent: true,
		ReadOnlyTree: true, ReadOnlyGit: true, ReadOnlyChecks: true, ManifestSHA256: identity.ManifestSHA256,
	}
	observed.View.Checkout, observed.View.Workdir = view.Checkout, view.Workdir
	ms, exit := int64(1), 0
	good := reviewRunCapture{
		receipt: reviewReceipt{
			jobBinding: binding, reviewIdentity: identity, Attempt: req.Attempt, Mode: req.Mode, Codex: req.Codex,
			Root: reviewFixtureRoot, ElapsedMS: &ms, NativeExit: json.RawMessage("0"), NativeStatus: "exit",
			Pre: observed, Post: observed, Context: view, ApprovalPolicy: "never", FreshHome: true, IsolatedInputs: true,
			ResolvedRole: identity.Role, ResolvedSkill: identity.Skill,
			InvokedRole: "wranglr_review_correctness", Assignments: 1, Route: "native_no_history",
		},
		report: string(fixtureValue(encodeRecipeRequest(reviewResult{
			Pass: identity.Pass, Candidate: identity.Candidate, Coverage: "complete", Scope: "candidate and check evidence",
			Gaps: []reviewGap{}, Findings: []reviewFinding{},
		}))),
		eventRoot: reviewFixtureRoot, completed: true,
	}
	status := jobProcessStatus{Started: true, Exit: &exit, WallMilliseconds: 10}
	const (
		sealed     = "review receipt differs from the sealed assignment"
		isolation  = "review isolation, native policy or private home could not be verified"
		facts      = "review checkout, fence or staged check evidence disagrees with the validated candidate"
		root       = "native events do not establish a distinct review root"
		delegation = "review did not establish the native delegation route"
	)
	for _, tc := range []struct {
		name, want string
		edit       func(*reviewRunCapture)
	}{
		{"valid", "", func(*reviewRunCapture) {}},
		{"wrong-role", sealed, func(c *reviewRunCapture) { c.receipt.ResolvedRole = fileDigest{} }},
		{"wrong-policy", isolation, func(c *reviewRunCapture) { c.receipt.ApprovalPolicy = "on-request" }},
		{"reused-writer-home", isolation, func(c *reviewRunCapture) { c.receipt.Context.Private = writer.Private }},
		{"wrong-workdir", isolation, func(c *reviewRunCapture) { c.receipt.Context.Workdir = writer.Workdir }},
		{"wrong-ref", facts, func(c *reviewRunCapture) { c.receipt.Pre.View.Ref = "refs/heads/other" }},
		{"wrong-spec", facts, func(c *reviewRunCapture) { c.receipt.Pre.View.SpecMode = "100755" }},
		{"wrong-check-manifest", facts, func(c *reviewRunCapture) { c.receipt.Pre.ManifestSHA256 = digestBytes(nil) }},
		{"not-quiescent", facts, func(c *reviewRunCapture) { c.receipt.Pre.Quiescent = false }},
		{"writable-git", facts, func(c *reviewRunCapture) { c.receipt.Pre.ReadOnlyGit = false }},
		{"wrong-candidate", facts, func(c *reviewRunCapture) { c.receipt.Pre.Authority.Candidate = binding.Commit }},
		{"wrong-session", root, func(c *reviewRunCapture) { c.receipt.Root = fixtureID }},
		{"reused-writer-root", root, func(c *reviewRunCapture) { c.receipt.Root, c.eventRoot = fixtureID, fixtureID }},
		{"truncated-events", "missing completed Codex turn", func(c *reviewRunCapture) { c.completed = false }},
		{"wrong-exit", "native review exit contradicts wrapper status", func(c *reviewRunCapture) { c.receipt.NativeExit = json.RawMessage("3") }},
		{"wrong-route", delegation, func(c *reviewRunCapture) { c.receipt.Route = "unverified" }},
		{"wrong-child", delegation, func(c *reviewRunCapture) { c.receipt.InvokedRole = "wranglr_review_tests" }},
		{"extra-child", delegation, func(c *reviewRunCapture) { c.receipt.Assignments = 2 }},
		{"duplicate-key", "duplicate JSON key", func(c *reviewRunCapture) {
			c.report = strings.Replace(c.report, `"coverage":"complete"`, `"coverage":"complete","coverage":"complete"`, 1)
		}},
		{"malformed-report", "unexpected EOF", func(c *reviewRunCapture) { c.report = "{" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			capture := good
			tc.edit(&capture)
			// Stable wrong observations must fail the bound fact check even
			// when the pre/post equality check passes.
			capture.receipt.Post = capture.receipt.Pre
			capture.receipt.ReportSHA256 = digestBytes([]byte(capture.report))
			evidence := t.TempDir()
			events := fmt.Sprintf("{\"type\":\"thread.started\",\"thread_id\":%q}\n", capture.eventRoot) + "{\"type\":\"turn.started\"}\n"
			if capture.completed {
				events += "{\"type\":\"turn.completed\"}\n"
			}
			for name, data := range map[string]string{
				"stdout": events, "stderr": "", "result.json": capture.report, "result.schema.json": reviewResultSchema,
			} {
				write(t, filepath.Join(evidence, name), data, 0600)
			}
			fixtureOK(saveJSON(evidence, "invocation.json", req))
			fixtureOK(saveJSON(evidence, "exit.json", status))
			fixtureOK(saveJSON(evidence, "review.json", capture.receipt))
			roots, homes := r.reviewIdentities()
			run, err := r.readReviewRun(ctx, evidence, "", req, status, roots, homes)
			if tc.want == "" {
				if err != nil || run.Summary.Report == nil || run.Summary.State != "complete" || run.Summary.EvidenceSHA256 == "" {
					t.Fatalf("valid capture did not verify: %+v, %v", run, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) || run.Summary.Report != nil {
				t.Fatalf("capture did not fail at %q: %+v, %v", tc.want, run, err)
			}
		})
	}
}
