package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

const historicalSelection = `{"pass":"tests","report_sha256":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc","finding":0,"location":{"kind":"source","revision":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","reference":"application.txt","position":"1"}}`

func TestPrivateFindingWire(t *testing.T) {
	var pick continuationSelection
	fixtureOK(json.Unmarshal([]byte(historicalSelection), &pick))
	if string(fixtureValue(json.Marshal(pick))) != historicalSelection {
		t.Fatal("historical selection bytes changed")
	}
	group := roundFindingGroup{Entries: []continuationSelection{pick}}
	d := localContinuationDecision{continuationDecision: continuationDecision{Findings: []continuationSelection{pick}}, Groups: []roundFindingGroup{group}}
	pre := preDraftDecision{localContinuationDecision: d}
	record := continuationReservation{Decision: d.continuationDecision, Local: &localContinuationRecord{Groups: d.Groups, Inspection: &roundInspection{Groups: d.Groups}}}
	dir := t.TempDir()
	for _, test := range []struct {
		name   string
		input  any
		decode func([]byte) error
		count  int
	}{
		{"local", d, func(b []byte) error { return decodePlanningInput(bytes.NewReader(b), new(localContinuationDecision)) }, 2},
		{"pre-draft", pre, func(b []byte) error { return decodePlanningInput(bytes.NewReader(b), new(preDraftDecision)) }, 2},
		{"reservation", record, func(b []byte) error {
			write(t, filepath.Join(dir, continuationFile), string(b), 0600)
			_, err := readOneOffContinuation(dir)
			return err
		}, 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			raw := fixtureValue(json.Marshal(test.input))
			fixtureOK(test.decode(raw))
			if test.name == "reservation" {
				for _, key := range []string{"findings", "groups", "entries"} {
					alias := strings.TrimSuffix(key, "s") + "ſ"
					bad := strings.ReplaceAll(string(raw), `"`+key+`":`, `"`+alias+`":[],"`+key+`":`)
					if err := test.decode([]byte(bad)); err == nil || !strings.Contains(err.Error(), "duplicate JSON key") {
						t.Fatalf("ambiguous %s replay: %v", key, err)
					}
				}
			}
			parts := bytes.Split(raw, []byte(`"finding":0,`))
			if len(parts) != test.count+1 {
				t.Fatal("fixture lost explicit indices")
			}
			for i := 1; i < len(parts); i++ {
				for _, replace := range []string{"", `"finding":null,`, `"finding":0.5,`, `"finding":0,"finding":0,`} {
					left := bytes.Join(parts[:i], []byte(`"finding":0,`))
					right := bytes.Join(parts[i:], []byte(`"finding":0,`))
					if err := test.decode(append(append(left, replace...), right...)); err == nil {
						t.Fatalf("accepted entry %d with %q", i, replace)
					}
				}
			}
		})
	}
	// A one-off draft submission retains its historical zero-value decoding.
	old := strings.Replace(string(fixtureValue(json.Marshal(d.continuationDecision))), `"finding":0,`, "", 1)
	fixtureOK(decodePlanningInput(strings.NewReader(old), new(continuationDecision)))
}

func TestPrivateFindingCoverage(t *testing.T) {
	var pick continuationSelection
	fixtureOK(json.Unmarshal([]byte(historicalSelection), &pick))
	out := jobOutcome{Reviews: []reviewSummary{{Pass: pick.Pass, EvidenceSHA256: pick.ReportSHA256, Report: &reviewResult{Findings: []reviewFinding{{Location: pick.Location}}}}}}
	const spec = "Verify case-1."
	decision := func() localContinuationDecision {
		return localContinuationDecision{continuationDecision: continuationDecision{Decision: "Fix case-1", ScopeReason: "approved", Requirement: spec, Assignment: spec, Findings: []continuationSelection{pick}},
			Groups: []roundFindingGroup{{ID: "case-1", Requirement: spec, Evidence: "missing assertion", Entries: []continuationSelection{pick}, RepairPaths: []string{"case-1.txt"}, Disposition: "blocker", Triage: &roundTriage{Priority: "P2", Relation: "new"}}}}
	}
	fixtureOK(decision().verifyPrivateGroups(out, spec, true))
	for name, edit := range map[string]func(*localContinuationDecision){
		"negative":              func(d *localContinuationDecision) { d.Findings[0].Finding = -1 },
		"outside":               func(d *localContinuationDecision) { d.Findings[0].Finding = 1 },
		"pass":                  func(d *localContinuationDecision) { d.Findings[0].Pass = "correctness" },
		"stale":                 func(d *localContinuationDecision) { d.Findings[0].ReportSHA256 = strings.Repeat("a", 64) },
		"location":              func(d *localContinuationDecision) { d.Findings[0].Location.Position = new("2") },
		"stale group":           func(d *localContinuationDecision) { d.Groups[0].Entries[0].Location.Revision = new("other") },
		"duplicate group entry": func(d *localContinuationDecision) { d.Groups[0].Entries = append(d.Groups[0].Entries, pick) },
		"duplicate selection":   func(d *localContinuationDecision) { d.Findings = append(d.Findings, pick) },
		"unmatched": func(d *localContinuationDecision) {
			extra := pick
			extra.Pass = "tests-other"
			d.Findings = append(d.Findings, extra)
		},
		"empty":       func(d *localContinuationDecision) { d.Findings = nil },
		"unaccounted": func(d *localContinuationDecision) { d.Groups = nil },
		"excluded":    func(d *localContinuationDecision) { d.Groups[0].Disposition = "deferred" },
		"uncertain":   func(d *localContinuationDecision) { d.Groups[0].Disposition = "uncertain" },
		"acceptance":  func(d *localContinuationDecision) { d.AcceptanceSHA256 = pick.ReportSHA256 },
	} {
		d := decision()
		edit(&d)
		if err := d.verifyPrivateGroups(out, spec, true); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
	d := decision()
	d.Assignment += "é" + strings.Repeat("x", 4096-len(d.writerAssignment())-len("é"))
	writer := d.continuationDecision
	writer.Assignment = d.writerAssignment()
	dir := t.TempDir()
	fixtureOK(writer.verifyAssignment(dir, approvedPlan{}))
	writer.Assignment += "x"
	if writer.verifyAssignment(dir, approvedPlan{}) == nil {
		t.Fatal("accepted 4097 bytes after requirement and scope rationale")
	}
}
