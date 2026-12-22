package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

// The Lead admits the workflow, performs the API joins and verifies checkout
// logs and Git parents. This command consumes that result, never raw logs.
type draftHandoff struct {
	Initial     finalizationResult     `json:"initial"`
	Observation publicationObservation `json:"observation"`
	Appendix    string                 `json:"appendix"`
	Source      string                 `json:"source"`
	Disposition string                 `json:"disposition"`
}

func (h draftHandoff) verifyCI() error {
	f := h.Initial
	if h.Source != f.Final || f.Stage != "ci_pending" || !f.Absent || f.Effect == nil || f.Effect.Outcome != "confirmed" ||
		continuationDigest(h.Observation) != continuationDigest(f.Effect.After) || h.Appendix != f.Appendix ||
		h.Observation.Refs.Draft != f.Draft || h.Observation.Refs.Base != f.Base || h.Observation.Refs.Topic != f.Final ||
		h.Observation.AppendixSHA256 != f.Digest {
		return errors.New("CI observation differs from the confirmed draft or appendix")
	}
	if h.Disposition != "passed" {
		return fmt.Errorf("Lead CI disposition %q cannot permit handoff", h.Disposition)
	}
	return nil
}

func (c cli) confirmDraft(id string, initial finalizationResult) error {
	var out, diagnostic bytes.Buffer
	c.confirmedOnly, c.out, c.err = true, &out, &diagnostic
	if c.run([]string{"job", "finalize-managed-draft", id}) != 0 {
		return fmt.Errorf("confirmed finalization failed: %s", diagnostic.String())
	}
	var current finalizationResult
	if err := decodeJobJSON(out.Bytes(), &current); err != nil || continuationDigest(current) != continuationDigest(initial) {
		return errors.New("confirmed draft changed since the initial observation")
	}
	return nil
}

func (c cli) verifyManagedDraftHandoff(id string) int {
	var h draftHandoff
	err := decodePlanningInput(c.in, &h)
	if err == nil {
		if err = c.confirmDraft(id, h.Initial); err != nil {
			err = fmt.Errorf("post-CI observation: %w", err)
		}
	}
	if err == nil {
		err = h.verifyCI()
	}
	if err == nil {
		if err = c.confirmDraft(id, h.Initial); err != nil {
			err = fmt.Errorf("immediate handoff observation: %w", err)
		}
	}
	return c.report(errors.Join(err, json.NewEncoder(c.out).Encode(struct {
		Eligible bool `json:"eligible"`
	}{err == nil})))
}
