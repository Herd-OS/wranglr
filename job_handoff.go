package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
)

// Legacy negative dispositions remain a veto. A positive one proves nothing.
type draftHandoff struct {
	Policy      ciPolicy               `json:"policy"`
	Initial     finalizationResult     `json:"initial"`
	Observation publicationObservation `json:"observation"`
	Appendix    string                 `json:"appendix"`
	Source      string                 `json:"source"`
	Disposition string                 `json:"disposition"`
}

func (h draftHandoff) verifyCI(live publicationObservation) error {
	f := h.Initial
	// The immutable receipt carries its own proof. Only the host observation
	// supplies the current base. Every other field remains pinned.
	if f.Effect == nil || f.Effect.After.Refs.Base != f.Base || live.Refs.Base == "" || live.Refs.Base != live.Refs.GitBase {
		return errors.New("missing verified cleanup or live base")
	}
	if proof := h.Observation.Proof; proof != nil && (live.Proof == nil || *proof != *live.Proof) &&
		(f.Effect.After.Proof == nil || *proof != *f.Effect.After.Proof || proof.Observed != live.Refs.Base) {
		return errors.New("CI observation contains a contradictory base proof")
	}
	want := f.Effect.After
	want.Refs.Base, want.Refs.GitBase = live.Refs.Base, live.Refs.GitBase
	want.Proof, live.Proof, h.Observation.Proof = nil, nil, nil
	if h.Source != f.Final || f.Stage != "ci_pending" || !f.Absent || f.Effect.Outcome != "confirmed" ||
		continuationDigest(h.Observation) != continuationDigest(live) || continuationDigest(live) != continuationDigest(want) || h.Appendix != f.Appendix ||
		h.Observation.Refs.Draft != f.Draft || h.Observation.Refs.Topic != f.Final ||
		h.Observation.AppendixSHA256 != f.Digest {
		return errors.New("CI observation differs from the confirmed draft or appendix")
	}
	if h.Disposition != "" && h.Disposition != "passed" {
		return fmt.Errorf("Lead CI disposition %q cannot permit handoff", h.Disposition)
	}
	return nil
}

func (c cli) confirmDraft(id string, initial finalizationResult) error {
	var out, diagnostic bytes.Buffer
	if c.liveDraft == nil {
		c.liveDraft = new(publicationObservation)
	}
	c.out, c.err = &out, &diagnostic
	if c.run([]string{"job", "finalize-managed-draft", id}) != 0 {
		return fmt.Errorf("confirmed finalization failed: %s", diagnostic.String())
	}
	var current finalizationResult
	if err := decodeJobJSON(out.Bytes(), &current); err != nil || continuationDigest(current) != continuationDigest(initial) {
		return errors.New("confirmed draft changed since the initial observation")
	}
	return nil
}

func (c cli) repairedCI(id string, h draftHandoff) error {
	dir, release, err := lockJob(id)
	if err != nil {
		return err
	}
	p, err := readSealedJob(dir)
	release()
	if err != nil || p.DraftIntent == nil || p.JobID != id || p.CommitID != h.Initial.Spec || p.Approval.Binding.SHA256 != h.Initial.Digest {
		return errors.New("missing sealed repair binding")
	}
	// Confirmed replay binds the sealed base B to cleanup T. Poll at the
	// independently verified live base L, which may have advanced again.
	if c.liveDraft == nil || c.liveDraft.Refs.GitBase == "" {
		return errors.New("missing verified live draft")
	}
	draft := true
	d := ciDelivery{Job: id, Decision: p.Approval.Decision, Destination: *p.DraftIntent, Store: filepath.Join(dir, "delivery.git"), PR: h.Initial.Draft, Draft: &draft, Original: p.BaseID, Base: c.liveDraft.Refs.GitBase, Head: h.Initial.Final, Policy: h.Policy}
	r := c.pollCI(d, false)
	if err := json.NewEncoder(c.err).Encode(r); err != nil {
		return err
	}
	return r.problem()
}

func (c cli) verifyManagedDraftHandoff(id string) int {
	var h draftHandoff
	c.liveDraft = new(publicationObservation)
	err := decodePlanningInput(c.in, &h)
	if err == nil {
		if err = c.confirmDraft(id, h.Initial); err != nil {
			err = fmt.Errorf("post-CI observation: %w", err)
		}
	}
	if err == nil {
		err = h.verifyCI(*c.liveDraft)
	}
	if err == nil {
		err = c.repairedCI(id, h)
	}
	if err == nil {
		if err = c.confirmDraft(id, h.Initial); err != nil {
			err = fmt.Errorf("immediate handoff observation: %w", err)
		} else if err = h.verifyCI(*c.liveDraft); err != nil {
			err = fmt.Errorf("immediate handoff observation: %w", err)
		}
	}
	return c.report(errors.Join(err, json.NewEncoder(c.out).Encode(struct {
		Eligible bool `json:"eligible"`
	}{err == nil})))
}
