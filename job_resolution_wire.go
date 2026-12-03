package main

import (
	"errors"
	"fmt"
	"slices"
)

const (
	resolutionAssess  = "review_assess"
	resolutionVerify  = "review_verify"
	resolutionDone    = "reviews_resolved"
	resolutionBlocked = "review_resolution_blocked"
)

const findingIDSchema = `{"type":"object","properties":{
"pass":{"type":"string","enum":["complexity","correctness","tests"]},
"report_sha256":{"type":"string"},"ordinal":{"type":"integer"}},
"required":["pass","report_sha256","ordinal"],"additionalProperties":false}`

const resolutionAssessmentSchema = `{"type":"object","properties":{
"outcome":{"type":"string","enum":["assessment_complete","lead_blocker"]},
"result":{"type":"string"},
"responses":{"type":"array","items":{"type":"object","properties":{
"id":` + findingIDSchema + `,
"disposition":{"type":"string","enum":["fixed","disagreed","escalate","deferred"]},
"reason":{"type":"string"},"evidence":{"type":"string"},"revision":{"type":"string"},"lead_decision":{"type":"string"}},
"required":["id","disposition","reason","evidence","revision","lead_decision"],"additionalProperties":false}}},
"required":["outcome","result","responses"],"additionalProperties":false}`

const resolutionVerificationSchema = `{"type":"object","properties":{
"pass":{"type":"string","enum":["complexity","correctness","tests"]},
"baseline":{"type":"string"},"result":{"type":"string"},
"dispositions":{"type":"array","items":{"type":"object","properties":{
"id":` + findingIDSchema + `,
"disposition":{"type":"string","enum":["fix_verified","disagreement_accepted","unresolved"]},
"reason":{"type":"string"}},"required":["id","disposition","reason"],"additionalProperties":false}},
"unaffected":{"type":"string"},"reverified":{"type":"string"},
"uncertain":{"type":"string","description":"Use the exact empty string when gaps is empty. Never give prose stating there is no uncertainty. If material uncertainty remains, provide a nonempty description of it and list the specific scoped gaps."},
"gaps":{"type":"array","description":"Use an empty array when there are no coverage gaps and set uncertain to the empty string. For material uncertainty, list the specific gaps in the assigned scope with a reason for each and provide a nonempty uncertain description.","items":{"type":"object","properties":{"scope":{"type":"string"},"reason":{"type":"string"}},
"required":["scope","reason"],"additionalProperties":false}},
"regressions":{"type":"array","items":{"type":"string"}}},
"required":["pass","baseline","result","dispositions","unaffected","reverified","uncertain","gaps","regressions"],
"additionalProperties":false}`

type findingID struct {
	Pass         string `json:"pass"`
	ReportSHA256 string `json:"report_sha256"`
	Ordinal      int    `json:"ordinal"`
}

type identifiedFinding struct {
	ID            findingID     `json:"id"`
	CaptureSHA256 string        `json:"capture_sha256"`
	Finding       reviewFinding `json:"finding"`
}

type findingResponse struct {
	ID           findingID `json:"id"`
	Disposition  string    `json:"disposition"`
	Reason       string    `json:"reason"`
	Evidence     string    `json:"evidence"`
	Revision     string    `json:"revision"`
	LeadDecision *string   `json:"lead_decision"`
}

type resolutionAssessment struct {
	Outcome   string            `json:"outcome"`
	Result    string            `json:"result"`
	Responses []findingResponse `json:"responses"`
}

type findingDisposition struct {
	ID          findingID `json:"id"`
	Disposition string    `json:"disposition"`
	Reason      string    `json:"reason"`
}

type resolutionVerification struct {
	Pass         string               `json:"pass"`
	Baseline     string               `json:"baseline"`
	Result       string               `json:"result"`
	Dispositions []findingDisposition `json:"dispositions"`
	Unaffected   *string              `json:"unaffected"`
	Reverified   *string              `json:"reverified"`
	Uncertain    *string              `json:"uncertain"`
	Gaps         []reviewGap          `json:"gaps"`
	Regressions  []string             `json:"regressions"`
}

type resolutionPacket struct {
	CaptureSHA256  string              `json:"capture_sha256,omitempty"`
	Baseline       string              `json:"baseline"`
	Result         string              `json:"result,omitempty"`
	ManifestSHA256 string              `json:"manifest_sha256"`
	Pass           string              `json:"pass,omitempty"`
	ReportSHA256   string              `json:"report_sha256,omitempty"`
	PriorScope     string              `json:"prior_scope,omitempty"`
	Route          string              `json:"route,omitempty"`
	RouteReason    string              `json:"route_reason,omitempty"`
	Findings       []identifiedFinding `json:"findings"`
	Responses      []findingResponse   `json:"responses,omitempty"`
}

// Associations are opaque, boundary-observed identities of the native
// delegation, kept separate from transport and model-supplied last messages.
type savedReviewer struct {
	Root        string     `json:"native_root_id"`
	Context     jobContext `json:"context"`
	Integrity   string     `json:"context_integrity"`
	Association string     `json:"association"`
}

func (s savedReviewer) valid() bool {
	return sessionPattern.MatchString(s.Root) && s.Context.valid() &&
		proposalDigest.MatchString(s.Integrity) && proposalDigest.MatchString(s.Association)
}

type resolutionDispatch struct {
	Digest            string         `json:"sha256,omitempty"`
	Claim             string         `json:"claim"`
	Baseline          string         `json:"baseline"`
	ManifestSHA256    string         `json:"manifest_sha256"`
	CheckDir          string         `json:"check_directory,omitempty"`
	Pass              string         `json:"pass,omitempty"`
	ReportSHA256      string         `json:"report_sha256,omitempty"`
	Packet            *fileDigest    `json:"packet,omitempty"`
	Reviewer          *savedReviewer `json:"reviewer,omitempty"`
	WriterAssociation string         `json:"writer_association,omitempty"`
	Route             string         `json:"route,omitempty"`
	RouteReason       string         `json:"route_reason,omitempty"`
}

type resolutionObservation struct {
	ReviewerIntegrity     string `json:"reviewer_context_integrity,omitempty"`
	DispatchSHA256        string `json:"dispatch_sha256"`
	ReviewsFenced         bool   `json:"initial_reviews_fenced"`
	WriterAssociation     string `json:"writer_association,omitempty"`
	Pass                  string `json:"pass,omitempty"`
	Route                 string `json:"route,omitempty"`
	Reason                string `json:"reason,omitempty"`
	NoVerificationStarted bool   `json:"no_verification_started,omitempty"`
}

type resolutionProof struct {
	PreIntegrity   string `json:"observed_context_integrity,omitempty"`
	PacketSHA256   string `json:"staged_packet_sha256"`
	DispatchSHA256 string `json:"dispatch_sha256"`
	Association    string `json:"association"`
	Role           string `json:"role"`
	Assignments    int    `json:"assignments"`
	Route          string `json:"route"`
	AuthRemoved    bool   `json:"copied_auth_removed"`
}

func resolutionDispatchDigest(d *resolutionDispatch) string {
	if d == nil {
		return ""
	}
	return d.Digest
}

func (d *resolutionDispatch) bind() {
	d.Digest = ""
	data, _ := encodeRecipeRequest(d)
	d.Digest = digestBytes(data)
}

func (proof *resolutionProof) matches(d *resolutionDispatch, association, role, route string) bool {
	return proof != nil && proof.DispatchSHA256 == resolutionDispatchDigest(d) &&
		proof.PacketSHA256 == d.Packet.SHA256 && proposalDigest.MatchString(proof.Association) && (association == "" || proof.Association == association) &&
		proof.Role == role && proof.Assignments == 1 && proof.Route == route && proof.AuthRemoved
}

func (p resolutionPacket) checkAssessment(a resolutionAssessment) error {
	if !revisionPattern.MatchString(a.Result) || len(a.Result) != len(p.Baseline) ||
		a.Responses == nil || len(a.Responses) != len(p.Findings) {
		return errors.New("assessment has an invalid result OID or incomplete responses")
	}
	expected := make(map[findingID]bool, len(p.Findings))
	for _, finding := range p.Findings {
		expected[finding.ID] = true
	}
	fixed, escalated := false, false
	for _, row := range a.Responses {
		if !expected[row.ID] || !nonblank(row.Reason) || !nonblank(row.Evidence) || row.LeadDecision == nil {
			return fmt.Errorf("assessment response has an unknown or duplicate ID or missing evidence: %v", row.ID)
		}
		delete(expected, row.ID)
		switch {
		case row.Disposition == "fixed" && a.Outcome == "assessment_complete" && a.Result != p.Baseline && row.Revision == a.Result && *row.LeadDecision == "":
			fixed = true
		case row.Disposition == "escalate" && a.Outcome == "lead_blocker" && row.Revision == p.Baseline && nonblank(*row.LeadDecision):
			escalated = true
		case row.Disposition == "disagreed" && (row.Revision == p.Baseline || row.Revision == a.Result) && *row.LeadDecision == "":
		case row.Disposition == "deferred" && a.Outcome == "lead_blocker" && row.Revision == p.Baseline && *row.LeadDecision == "":
		default:
			return fmt.Errorf("assessment disposition conflicts with the batch outcome or revision: %v", row.ID)
		}
	}
	if a.Outcome == "assessment_complete" && fixed == (a.Result != p.Baseline) ||
		a.Outcome == "lead_blocker" && escalated && a.Result == p.Baseline {
		return nil
	}
	return errors.New("assessment outcome conflicts with the result OID or dispositions")
}

func (p resolutionPacket) checkVerification(v resolutionVerification) (bool, error) {
	if v.Pass != p.Pass || v.Baseline != p.Baseline || v.Result != p.Result ||
		v.Dispositions == nil || v.Gaps == nil || v.Regressions == nil ||
		v.Unaffected == nil || v.Reverified == nil || v.Uncertain == nil ||
		!nonblank(*v.Unaffected) || !nonblank(*v.Reverified) ||
		nonblank(*v.Uncertain) != (len(v.Gaps) != 0) ||
		len(v.Dispositions) != len(p.Responses) {
		return false, errors.New("verification has inconsistent scope, revisions or disposition coverage")
	}
	expected := make(map[findingID]string, len(p.Responses))
	for _, response := range p.Responses {
		expected[response.ID] = "disagreement_accepted"
		if response.Disposition == "fixed" {
			expected[response.ID] = "fix_verified"
		}
	}
	clean := len(v.Gaps) == 0 && len(v.Regressions) == 0
	for _, row := range v.Dispositions {
		want, ok := expected[row.ID]
		if !ok || !nonblank(row.Reason) || row.Disposition != want && row.Disposition != "unresolved" {
			return false, fmt.Errorf("verification disposition contradicts the assignment: %v", row.ID)
		}
		delete(expected, row.ID)
		clean = clean && row.Disposition != "unresolved"
	}
	if slices.ContainsFunc(v.Gaps, func(g reviewGap) bool { return !nonblank(g.Scope) || !nonblank(g.Reason) }) ||
		slices.ContainsFunc(v.Regressions, func(g string) bool { return !nonblank(g) }) {
		return false, errors.New("verification reported an unexplained gap or regression")
	}
	return clean, nil
}
