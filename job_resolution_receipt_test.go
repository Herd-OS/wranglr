package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeResolutionCapture(t *testing.T, parent string, req jobRequest, schema, stdout string, files map[string]any) (string, jobProcessStatus) {
	t.Helper()
	dir := filepath.Join(parent, req.Resolution.Claim)
	mkdir(t, dir)
	req.ArtifactDir = dir
	if schema != "" {
		req.Schema = filepath.Join(dir, "result.schema.json")
		write(t, req.Schema, schema, 0600)
	}
	zero := 0
	status := jobProcessStatus{Started: true, Exit: &zero, WallMilliseconds: 100}
	write(t, filepath.Join(dir, "stdout"), stdout, 0600)
	write(t, filepath.Join(dir, "stderr"), "", 0600)
	writeJobRecord(t, dir, "invocation.json", req)
	writeJobRecord(t, dir, "exit.json", status)
	for name, value := range files {
		writeJobRecord(t, dir, name, value)
	}
	return dir, status
}

func fixtureResolutionBaseline(t *testing.T) (resolutionRun, resolutionPacket) {
	t.Helper()
	dir := canonicalTempDir(t)
	r, req, capture, _ := fixtureReviewRun(dir)
	r.EvidenceDir, r.Binding = dir, req.jobBinding
	r.Implementation.Prepared.Codex = fixtureJobCodex
	fixtureOK(stageReviewAssets(dir, true))
	r.Implementation.ReviewsEnabled, r.Implementation.ResolutionEnabled = true, true
	r.Implementation.Checks = []implementationCheck{}
	base := req.Review.Candidate
	r.Implementation.Attempts = []implementationAttempt{{Candidate: base, CollectionSHA256: req.Review.CollectionSHA256,
		ReviewManifestSHA256: req.Review.ManifestSHA256, Resolution: &reviewResolution{}}}
	line := "1"
	finding := reviewFinding{reviewLocation{"requirement", &req.Commit, req.SpecPath, &line}, "issue", "impact", "suggestion"}
	for i, pass := range reviewPasses {
		context := capture.receipt.Context
		context.Private += pass
		identity := digestBytes([]byte(pass))
		saved := &savedReviewer{fmt.Sprintf("%08d-1111-2222-3333-bbbbbbbbbbbb", i+2), context, identity, identity}
		report := &reviewResult{Pass: pass, Candidate: base, Coverage: "complete", Scope: "full prior scope", Gaps: []reviewGap{}, Findings: []reviewFinding{}}
		if pass == "correctness" {
			report.Findings = append(report.Findings, finding)
		}
		r.reviewSummaries = append(r.reviewSummaries, reviewSummary{Pass: pass, State: "complete", Report: report,
			EvidenceSHA256: digestBytes([]byte("capture " + pass)), rawSHA256: digestBytes([]byte("raw " + pass)), saved: saved})
	}
	w := resolutionRun{job: &r, parent: filepath.Join(dir, "resolution"), ordinal: 1, mode: "100644"}
	packet := fixtureValue(r.assessmentPacket())
	return w, packet
}

func TestResolutionReceiptFixtureWithAliasedTempDir(t *testing.T) {
	base := canonicalTempDir(t)
	target, alias := filepath.Join(base, "real"), filepath.Join(base, "alias")
	mkdir(t, target)
	if err := os.Symlink(target, alias); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", alias)
	t.Run("stage review assets", func(t *testing.T) {
		w, _ := fixtureResolutionBaseline(t)
		if !within(target, w.job.EvidenceDir) {
			t.Fatalf("fixture evidence %q is outside canonical temp directory %q", w.job.EvidenceDir, target)
		}
	})
}

func writeResolutionObservation(t *testing.T, w resolutionRun, req jobRequest, edit func(*resolutionObservation)) (implementationRetained, string, error) {
	t.Helper()
	req.Resolution.bind()
	no := false
	d := req.Resolution
	prepared := w.job.Implementation.Prepared
	obs := &resolutionObservation{DispatchSHA256: d.Digest, ReviewsFenced: true, WriterAssociation: digestBytes([]byte("writer"))}
	if d.Pass != "" {
		obs.WriterAssociation, obs.Pass, obs.Route = "", d.Pass, "original"
		obs.NoVerificationStarted, obs.ReviewerIntegrity = true, d.Reviewer.Integrity
	}
	if edit != nil {
		edit(obs)
	}
	retained := implementationRetained{JobID: req.JobID, Mode: req.Mode, Attempt: 1, ClosedThrough: 1,
		Quiescent: true, Removed: &no, AuthGone: true, ServicesGone: true, SandboxWork: &no, PermanentlyFenced: &no,
		Observation: &prepared.jobObservation, Context: &prepared.Context, Root: req.SessionID, Candidate: req.Implementation.Head,
		Codex: req.Codex, Skill: req.Skill, Integrity: digestBytes([]byte("retained")), Resolution: obs}
	dir, _ := writeResolutionCapture(t, w.parent, req, "", "", map[string]any{"stopped.json": retained})
	return w.job.readResolutionObservation(context.Background(), dir, req)
}

func TestResolutionUnchangedHistory(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		structural, dispute, later bool
	}{
		{"all-disagree", false, false, false}, {"structural", true, false, false}, {"dispute", false, true, false},
		{"structural-with-successor", true, false, true}, {"dispute-with-successor", false, true, true},
		{"malformed-assessment", false, false, false}, {"missing-disposition", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			w, packet := fixtureResolutionBaseline(t)
			r := w.job
			batch := r.Implementation.Attempts[0].Resolution
			fakeRetain := func(req jobRequest) (implementationRetained, string) {
				facts, hash, err := writeResolutionObservation(t, w, req, nil)
				if err != nil {
					t.Fatal(err)
				}
				return facts, hash
			}
			path := filepath.Join(w.parent, resolutionPacketFile)
			batch.PacketSHA256 = fixtureValue(writeResolutionPacket(path, packet, true))
			retain := r.resolutionRequest(1, "resolution-retain")
			retain.Mode, retain.Resolution.Packet = "implementation_retain", &fileDigest{path, batch.PacketSHA256}
			retained, hash := fakeRetain(retain)
			batch.RetainSHA256 = hash
			assess := r.assessmentRequest(1, path, batch.PacketSHA256, retained, 10)
			assess.Resolution.bind()
			empty, one := "", int64(1)
			response := findingResponse{packet.Findings[0].ID, "disagreed", "finding asks for broader scope", "sealed requirement", packet.Baseline, &empty}
			outcome := "assessment_complete"
			if tc.structural {
				decision := "approve split delivery"
				response.Disposition, response.LeadDecision, outcome = "escalate", &decision, "lead_blocker"
			}
			result := resolutionAssessment{outcome, packet.Baseline, []findingResponse{response}}
			proof := &resolutionProof{DispatchSHA256: assess.Resolution.Digest, PacketSHA256: batch.PacketSHA256, Association: retained.Resolution.WriterAssociation,
				Role: "wranglr_implementer", Assignments: 1, Route: "original", AuthRemoved: true}
			turn := implementationTurn{implementationPrepared: *r.Implementation.Prepared, Followup: proof, Head: packet.Baseline,
				Root: r.NativeSessionID, Integrity: retained.Integrity, NativeStatus: "exit", NativeExit: json.RawMessage("0"), ElapsedMS: &one}
			turn.Mode, turn.Attempt = assess.Mode, assess.Attempt
			events := func(root string) string {
				return fmt.Sprintf("{\"type\":\"thread.started\",\"thread_id\":%q}\n{\"type\":\"turn.started\"}\n{\"type\":\"turn.completed\"}\n", root)
			}
			dir, status := writeResolutionCapture(t, w.parent, assess, resolutionAssessmentSchema, events(assess.SessionID),
				map[string]any{"turn.json": turn, "result.json": result})
			lastMessage := filepath.Join(dir, "result.json")
			if tc.name == "malformed-assessment" {
				write(t, lastMessage, "{", 0600)
			} else if tc.name == "missing-disposition" {
				write(t, lastMessage, strings.Replace(contents(t, lastMessage), `"disposition":"disagreed",`, "", 1), 0600)
			}
			observed, err := r.readImplementationTurn(ctx, dir, assess, status)
			if err != nil || observed.Digest == "" || observed.Elapsed != 1 {
				t.Fatalf("lost observed writer capture or time: %+v, %v", observed, err)
			}
			batch.Assessment = &resolutionEffect{Seconds: 10, Elapsed: &one, EvidenceSHA256: observed.Digest}
			if tc.name == "malformed-assessment" || tc.name == "missing-disposition" {
				err := w.run(ctx)
				var stopped resolutionStopped
				if !errors.As(err, &stopped) || len(r.resolutionPasses) != 0 {
					t.Fatalf("malformed writer response did not preserve a verified terminal blocker: %v", err)
				}
				return
			}
			unchanged := r.resolutionRequest(1, "resolution-unchanged")
			unchanged.Mode, unchanged.Resolution.Packet = "implementation_recheck", retain.Resolution.Packet
			unchanged.Resolution.WriterAssociation = retained.Resolution.WriterAssociation
			_, batch.UnchangedSHA256 = fakeRetain(unchanged)
			batch.UnchangedIntent = true
			if !tc.structural {
				pass := r.reviewSummaries[1]
				route := r.verificationObservationRequest(1, 1, result.Result, packet.ManifestSHA256)
				_, hash := fakeRetain(route)
				slot := resolutionSlot{Pass: pass.Pass, Route: "original", ObservationSHA256: hash}
				scope := packet.scope(pass, result, packet.ManifestSHA256, slot)
				slot.PacketSHA256 = fixtureValue(stageResolutionPacket(filepath.Join(w.parent, pass.Pass+".json"), scope))
				req := fixtureValue(r.verifierRequest(context.Background(), 1, 1, 9, w.mode, w.parent, result.Result,
					r.Implementation.Attempts[0].CollectionSHA256, w.baseline, w.baseline, slot, w.approved.Repair))
				req.Resolution.bind()
				_, _, example, _ := fixtureReviewRun(r.EvidenceDir)
				report := example.receipt
				report.reviewIdentity, report.Mode, report.Context, report.Root = req.Review.reviewIdentity, req.Mode, pass.saved.Context, pass.saved.Root
				report.Route, report.FreshHome = "native_original_child", false
				report.Pre.View.Workdir, report.Pre.View.Checkout = report.Context.Workdir, report.Context.Checkout
				report.Pre.Baseline, report.Pre.PacketSHA256 = packet.Baseline, slot.PacketSHA256
				report.Post = report.Pre
				report.ResolvedRole, report.ResolvedSkill = req.Review.Role, req.Review.Skill
				report.Followup = &resolutionProof{DispatchSHA256: req.Resolution.Digest, PacketSHA256: slot.PacketSHA256, Association: pass.saved.Association,
					Role: report.InvokedRole, Assignments: 1, Route: "original", AuthRemoved: true, PreIntegrity: req.Integrity}
				verdict := "disagreement_accepted"
				if tc.dispute {
					verdict = "unresolved"
				}
				covered := "prior coverage unchanged"
				v := resolutionVerification{Pass: pass.Pass, Baseline: packet.Baseline, Result: result.Result,
					Dispositions: []findingDisposition{{response.ID, verdict, "verified against the approved requirement"}},
					Unaffected:   &covered, Reverified: &covered, Uncertain: &empty, Gaps: []reviewGap{}, Regressions: []string{}}
				report.ReportSHA256 = digestBytes(fixtureValue(encodeRecipeRequest(v)))
				dir, status := writeResolutionCapture(t, w.parent, req, resolutionVerificationSchema, events(req.SessionID),
					map[string]any{"review.json": report, "result.json": v})
				run, err := r.readReviewRun(ctx, dir, "", req, status, r.resolutionReviewerIdentities(retained.Resolution.WriterAssociation))
				if err != nil {
					t.Fatalf("invalid fixture verification: %v", err)
				}
				slot.Turn = &resolutionEffect{Seconds: 9, Elapsed: &one, EvidenceSHA256: run.Summary.EvidenceSHA256}
				batch.Verification = []resolutionSlot{slot}
			}
			if tc.later {
				batch.Verification = append(batch.Verification, resolutionSlot{Pass: "tests"})
			}
			err = w.run(ctx)
			switch {
			case tc.later && (err == nil || !strings.Contains(err.Error(), "followed")):
				t.Fatalf("accepted a successor after a blocker: %v", err)
			case !tc.later && tc.structural && (err == nil || !strings.Contains(err.Error(), "escalated")):
				t.Fatalf("did not hand off structural issue: %v", err)
			case !tc.later && tc.dispute && (err == nil || !strings.Contains(err.Error(), "unresolved dispositions")):
				t.Fatalf("did not hand off disputed finding: %v", err)
			case !tc.later && !tc.dispute && !tc.structural:
				if err != nil || len(r.resolutionPasses) != 1 || r.resolutionPasses[0].Pass != "correctness" || r.resolutionCollected != nil {
					t.Fatalf("unchanged candidate did not reuse checks and verify just the originating pass: %v, %+v", err, r.resolutionPasses)
				}
			}
		})
	}
}

func TestResolutionCollectionReceipts(t *testing.T) {
	for _, tc := range []struct {
		name, validation string
		edit             func(*implementationCollection)
	}{
		{"passed", "passed", nil},
		{"stale-dispatch", "", func(c *implementationCollection) { c.ResolutionSHA256 = digestBytes(nil) }},
		{"stale-candidate", "", func(c *implementationCollection) { c.Candidate = strings.Repeat("c", 40) }},
		{"stale-check", "", func(c *implementationCollection) { c.Checks[0].Revision = strings.Repeat("c", 40) }},
		{"unrun-after-passing-check", "", func(c *implementationCollection) {
			c.Checks, c.Unrun = c.Checks[:1], []string{"second"}
		}},
		{"missing-tail", "", func(c *implementationCollection) { c.Checks = c.Checks[:1] }},
		{"failed-exit", "check_failed", func(c *implementationCollection) {
			c.Checks, c.Unrun = c.Checks[:1], []string{"second"}
			c.Checks[0].Exit = json.RawMessage("1")
		}},
		{"abnormal-with-numeric-exit", "", func(c *implementationCollection) { c.Checks[0].Status = "timeout" }},
		{"confirmed-timeout", "timeout", func(c *implementationCollection) {
			c.Checks, c.Unrun = c.Checks[:1], []string{"second"}
			c.Checks[0].Status, c.Checks[0].Exit = "timeout", json.RawMessage("null")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, packet := fixtureResolutionBaseline(t)
			r := w.job
			mkdir(t, w.parent)
			r.Implementation.Checks = []implementationCheck{{"first", []string{"check", "--literal ;"}, []int{1}}, {"second", []string{"second"}, []int{}}}
			candidate := strings.Repeat("d", 40)
			assessment := r.resolutionRequest(1, "resolution-assess")
			assessment.Resolution.Packet = &fileDigest{"findings.json", digestBytes(nil)}
			req := r.correctionCollectionRequest(assessment, candidate, 1)
			req.Resolution.bind()
			bundle := "opaque bundle bytes; Git ancestry is covered by the workflow test"
			empty := ""
			zero, elapsed := int64(0), int64(10)
			checks := []implementationCheckReceipt{}
			for _, check := range r.Implementation.Checks {
				stream := implementationStream{&zero, digestBytes([]byte(empty))}
				checks = append(checks, implementationCheckReceipt{Name: check.Name, Argv: check.Argv, Revision: candidate,
					Status: "exit", Exit: json.RawMessage("0"), InputsVerified: true, Stdout: stream, Stderr: stream})
			}
			prepared := r.Implementation.Prepared
			c := implementationCollection{jobObservation: prepared.jobObservation, Mode: req.Mode, Attempt: req.Attempt,
				Context: prepared.Context, Root: req.SessionID, Candidate: candidate, ResolutionSHA256: req.Resolution.Digest,
				Fenced: true, WriterQuiescent: true, Quiescent: true, ElapsedMS: &elapsed, Checks: checks, Unrun: []string{}, BundleSHA256: digestBytes([]byte(bundle))}
			if tc.edit != nil {
				tc.edit(&c)
			}
			dir, status := writeResolutionCapture(t, w.parent, req, "", "", map[string]any{"collected.json": c})
			write(t, filepath.Join(dir, "candidate.bundle"), bundle, 0600)
			for i := range c.Checks {
				write(t, filepath.Join(dir, implementationLog(i, "stdout")), empty, 0600)
				write(t, filepath.Join(dir, implementationLog(i, "stderr")), empty, 0600)
			}
			if req.Resolution.Baseline != packet.Baseline {
				t.Fatal("request did not use fixture baseline")
			}
			_, validation, err := r.readImplementationCollection(context.Background(), dir, req, status)
			if (err == nil) != (tc.validation != "") || validation != tc.validation {
				t.Fatalf("collection validation %q, err %v; want %q", validation, err, tc.validation)
			}
		})
	}
}

func TestResolutionCollectionRefusalReceipts(t *testing.T) {
	for _, tc := range []struct {
		name, conflictingFile string
		valid                 bool
	}{
		{"bound", "", true},
		{"wrong-claim-digest", "", false},
		{"emitted-check-stream", implementationLog(0, "stderr"), false},
		{"emitted-candidate", "candidate.bundle", false},
		{"emitted-result", "collected.json", false},
		{"emitted-process-output", "stdout", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, _ := fixtureResolutionBaseline(t)
			r := w.job
			mkdir(t, w.parent)
			r.Implementation.Checks = []implementationCheck{{"literal", []string{"check"}, []int{1}}}
			req := r.correctionCollectionRequest(r.resolutionRequest(1, "resolution-assess"), strings.Repeat("d", 40), 10)
			req.Resolution.bind()
			hash := req.Resolution.Digest
			if tc.name == "wrong-claim-digest" {
				hash = digestBytes(nil)
			}
			blocker := map[string]any{"job_id": req.JobID, "attempt": req.Attempt, "mode": req.Mode, "kind": "isolation",
				"reason": "fixture refused", "no_work_started": true, "review_resolution_sha256": hash}
			dir, status := writeResolutionCapture(t, w.parent, req, "", "", map[string]any{"blocked.json": blocker})
			*status.Exit = 3
			writeJobRecord(t, dir, "exit.json", status)
			if tc.conflictingFile != "" {
				write(t, filepath.Join(dir, tc.conflictingFile), "unexpected effect", 0600)
			}
			_, digest, err := readImplementationRefusal(context.Background(), dir, req, status)
			if (digest != "") != tc.valid || err == nil {
				t.Fatalf("expected verified refusal=%v, got digest=%q and %v", tc.valid, digest, err)
			}
		})
	}
}

func TestResolutionTrustedRouteSelection(t *testing.T) {
	replacement := func(reason string) func(*resolutionObservation) {
		return func(o *resolutionObservation) { o.Route, o.Reason, o.ReviewerIntegrity = "replacement", reason, "" }
	}
	for _, tc := range []struct {
		name  string
		edit  func(*resolutionObservation)
		valid bool
	}{
		{"original", nil, true},
		{"missing", replacement("saved_context_missing"), true},
		{"unavailable", replacement("saved_context_unavailable"), true},
		{"unsafe-policy", replacement("policy_changed"), false},
		{"prior-effect", func(o *resolutionObservation) { o.NoVerificationStarted = false }, false},
		{"wrong-integrity", func(o *resolutionObservation) { o.ReviewerIntegrity = digestBytes(nil) }, false},
		{"wrong-digest", func(o *resolutionObservation) { o.DispatchSHA256 = digestBytes(nil) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, packet := fixtureResolutionBaseline(t)
			mkdir(t, w.parent)
			req := w.job.verificationObservationRequest(1, 1, packet.Baseline, packet.ManifestSHA256)
			_, digest, err := writeResolutionObservation(t, w, req, tc.edit)
			if (err == nil) != tc.valid || (digest != "") != tc.valid {
				t.Fatalf("route accepted=%v; want %v (%v)", digest != "", tc.valid, err)
			}
		})
	}
}
