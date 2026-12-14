package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

func (f fakeBoundary) resolutionClaim() bool {
	if requireAbsent(f.base, filepath.Base(f.ownership("destroy-fence"))) != nil {
		return false
	}
	file, err := os.OpenFile(filepath.Join(f.dir, f.req.Resolution.Claim), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return false
	}
	fixtureOK(file.Close())
	return true
}

func (f fakeBoundary) resolutionPacket() resolutionPacket {
	data := fixtureValue(os.ReadFile(f.req.Resolution.Packet.Path))
	if digestBytes(data) != f.req.Resolution.Packet.SHA256 {
		panic("wrong resolution packet digest")
	}
	var packet resolutionPacket
	fixtureOK(decodeJobJSONWithKeys(data, &packet, true))
	return packet
}

func (f fakeBoundary) resolutionProof(association, role, route string) *resolutionProof {
	d := f.req.Resolution
	return &resolutionProof{DispatchSHA256: resolutionDispatchDigest(d), PacketSHA256: d.Packet.SHA256,
		Association: association, Role: role, Assignments: 1, Route: route, AuthRemoved: true}
}

func (f fakeBoundary) assessReviewFindings() int {
	if !f.resolutionClaim() {
		return 9
	}
	req := f.req
	var record jobExecution
	fixtureOK(readJobJSON(filepath.Dir(req.EvidenceDir), jobRecordFile, &record))
	fixtureOK(record.checkImplementationLedger())
	batch := record.Implementation.Attempts[req.Attempt-1].Resolution
	packet := f.resolutionPacket()
	pinned, head := f.implementationFacts(), f.implementationHead()
	if record.Stage != "resolution" || batch.Assessment.Seconds != req.Seconds || batch.Assessment.Elapsed != nil ||
		req.SessionID != fixtureID || req.Integrity != f.implementationIntegrity(head) ||
		req.Implementation.Head != head || packet.Baseline != head || len(packet.Findings) != 2 ||
		req.Resolution.WriterAssociation != digestBytes([]byte("fixture child")) ||
		requireAbsent(f.dir, "original-child") == nil || !f.implementationFenced("retain-fence", req.Attempt) {
		panic("assessment did not use the one reserved assignment in the original context")
	}
	f.verifyContinuationRole()
	f.log("native-assess", head)
	result := head
	if f.fault() != "resolution-unchanged" {
		g := planningGit{dir: f.checkout}
		fixtureOK(os.WriteFile(filepath.Join(f.checkout, "application.txt"), []byte("corrected\n"), 0600))
		fixtureValue(g.output("add", "application.txt"))
		var approved approvedPlan
		fixtureOK(readJobJSON(filepath.Dir(req.EvidenceDir), handoffFile, &approved))
		fixtureValue(g.input("", approved.GitIdentity.environment(), "commit", "--no-gpg-sign", "-qm", "Correct reviewed defect"))
		result = f.implementationHead()
	}
	if f.fault() == "resolution-lost" {
		return 12
	}

	fmt.Printf("{\"type\":\"thread.started\",\"thread_id\":%q}\n", fixtureID)
	fmt.Println(`{"type":"turn.started"}`)
	fmt.Println(`{"type":"turn.completed"}`)
	ms := int64(1)
	f.save("turn.json", implementationTurn{implementationPrepared: pinned, Head: head, Root: fixtureID, Integrity: req.Integrity,
		NativeStatus: "exit", NativeExit: json.RawMessage("0"), ElapsedMS: &ms,
		Followup: f.resolutionProof(req.Resolution.WriterAssociation, "wranglr_implementer", "original")})
	empty := ""
	first := findingResponse{packet.Findings[0].ID, "fixed", "defect confirmed", "application.txt says corrected", result, &empty}
	if result == head {
		first = findingResponse{packet.Findings[0].ID, "disagreed", "the baseline satisfies the narrower requirement", "approved requirement is narrower", head, &empty}
	}
	f.save("result.json", resolutionAssessment{Outcome: "assessment_complete", Result: result, Responses: []findingResponse{
		first,
		{packet.Findings[1].ID, "disagreed", "suggestion exceeded the requirement", "approved requirement is narrower", head, &empty},
	}})
	return 0
}

func (f fakeBoundary) resolutionObservation() *resolutionObservation {
	req, d := f.req, f.req.Resolution
	if !f.resolutionClaim() {
		panic("duplicate resolution observation")
	}
	var record jobExecution
	fixtureOK(readJobJSON(filepath.Dir(req.EvidenceDir), jobRecordFile, &record))
	fixtureOK(record.checkImplementationLedger())
	if record.Stage != "resolution" || !f.implementationFenced("writer-fence", req.Attempt) {
		panic("resolution observation lacked its durable intent and prior fence")
	}
	observed := &resolutionObservation{DispatchSHA256: resolutionDispatchDigest(d), ReviewsFenced: true, Pass: d.Pass}
	if d.Pass == "" {
		observed.WriterAssociation = digestBytes([]byte("fixture child"))
	} else {
		observed.NoVerificationStarted = true
		if d.Pass == "tests" {
			fixtureOK(os.RemoveAll(filepath.Join(f.dir, reviewOperation(d.Pass))))
			observed.Route, observed.Reason = "replacement", "saved_context_missing"
		} else {
			observed.Route = "original"
			observed.ReviewerIntegrity = d.Reviewer.Integrity
		}
	}
	return observed
}

func (f fakeBoundary) checkVerifierIntent(record jobExecution) {
	req, d := f.req, f.req.Resolution
	attempt := record.Implementation.Attempts[req.Attempt-1]
	batch := attempt.Resolution
	slot := batch.Verification[len(batch.Verification)-1]
	manifest := attempt.ReviewManifestSHA256
	if batch.Collection != nil {
		manifest = batch.Collection.ManifestSHA256
	}
	if !f.resolutionClaim() || record.Stage != "resolution" || slot.Pass != req.Review.Pass ||
		slot.Turn.Elapsed != nil || slot.Turn.Seconds != req.Seconds || slot.Route != d.Route ||
		manifest != req.Review.ManifestSHA256 ||
		(slot.Route == "original" && (req.SessionID != d.Reviewer.Root || req.Integrity != d.Reviewer.Integrity)) ||
		(slot.Route == "replacement" && (req.SessionID != "" || req.Integrity != "")) {
		panic("verification dispatched without its scoped claim")
	}
}

func (f fakeBoundary) finishReviewVerification(receipt reviewReceipt) int {
	req, d := f.req, f.req.Resolution
	packet := f.resolutionPacket()
	if packet.Pass != req.Review.Pass || packet.Route != d.Route || packet.RouteReason != d.RouteReason ||
		packet.ManifestSHA256 != req.Review.ManifestSHA256 || packet.Baseline != d.Baseline ||
		packet.ReportSHA256 != d.ReportSHA256 || packet.Result != req.Review.Candidate {
		panic("verification packet differs from its original report or current evidence")
	}
	association := digestBytes([]byte(receipt.Root + " child"))
	if d.Route == "original" {
		receipt.FreshHome = false
		receipt.Route = "native_original_child"
		if receipt.Context != d.Reviewer.Context || association != d.Reviewer.Association {
			panic("original reviewer context changed")
		}
	}
	receipt.Followup = f.resolutionProof(association, receipt.InvokedRole, packet.Route)
	receipt.Followup.PreIntegrity = req.Integrity
	noGap, unaffected, reverified := "", "unrelated baseline scope remains applicable", "correction and check receipt inspected"
	result := resolutionVerification{Pass: packet.Pass, Baseline: packet.Baseline, Result: packet.Result,
		Dispositions: []findingDisposition{}, Unaffected: &unaffected, Reverified: &reverified, Uncertain: &noGap,
		Gaps: []reviewGap{}, Regressions: []string{}}
	for _, finding := range packet.Findings {
		index := slices.IndexFunc(packet.Responses, func(row findingResponse) bool { return row.ID == finding.ID })
		if index < 0 || finding.ID.Pass != packet.Pass {
			panic("verification received missing or foreign responses")
		}
		row := packet.Responses[index]
		disposition := "disagreement_accepted"
		if row.Disposition == "fixed" {
			disposition = "fix_verified"
		}
		result.Dispositions = append(result.Dispositions, findingDisposition{row.ID, disposition, "corroborated against the focused scope"})
	}
	data := fixtureValue(encodeRecipeRequest(result))
	receipt.ReportSHA256 = digestBytes(data)
	fixtureOK(writeSyncedFile(filepath.Join(req.ArtifactDir, "result.json"), data))
	f.save("review.json", receipt)
	return 0
}
