package main

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"path/filepath"
)

// The Lead's decision covers the entire report set, including empty passes.
type nonblockingTriage struct {
	JobID         string              `json:"job_id"`
	HandoffSHA256 string              `json:"handoff_sha256"`
	Attempt       int                 `json:"attempt"`
	Candidate     string              `json:"candidate"`
	Reviews       map[string]string   `json:"reviews"`
	Groups        []roundFindingGroup `json:"groups"`
}

func (t *nonblockingTriage) UnmarshalJSON(raw []byte) error {
	type wire nonblockingTriage
	return decodeExactTriage(raw, (*wire)(t))
}

func decodeExactTriage(raw []byte, value any) error {
	// Require explicit zero indices too. Ordinary Go decoding treats missing
	// and null integer fields as zero. Compare JSON values ignoring key order.
	invalid := errors.New("invalid private triage fields")
	if err := json.Unmarshal(raw, value); err != nil {
		return invalid
	}
	encoded, err := json.Marshal(value)
	input, expected := jsontext.Value(raw).Clone(), jsontext.Value(encoded)
	if err != nil || input.Canonicalize() != nil || expected.Canonicalize() != nil || !bytes.Equal(input, expected) {
		return invalid
	}
	return nil
}

func readNonblockingTriage(path string) (*nonblockingTriage, error) {
	dir, name := filepath.Split(path)
	if dir == "" {
		dir = "."
	}
	data, err := readBoundedJobFile(dir, name, true)
	if err != nil {
		return nil, err
	}
	var t nonblockingTriage
	if err := json.Unmarshal(data, &t); err != nil {
		return nil, errors.New("expected exact private nonblocking triage JSON")
	}
	return &t, nil
}

func (t nonblockingTriage) verify(ctx context.Context, p approvedPlan, out jobOutcome, store string, result deliveryResult) error {
	if err := checkContinuationTerminal(p, out, result.Candidate); err != nil {
		return err
	}
	if t.JobID != p.JobID || t.HandoffSHA256 != handoffDigest(p) || t.Attempt != 1 || out.LastAttempt != 1 ||
		t.Candidate != result.Candidate || out.Outcome != ownerFindingsOutcome || len(t.Reviews) != len(reviewPasses) ||
		result.CollectionDir != filepath.Join(out.EvidenceDir, "implementation-1", "collect") {
		return errors.New("nonblocking triage must bind the exact original job, attempt, candidate and reports")
	}
	for _, r := range out.Reviews {
		if t.Reviews[r.Pass] != r.EvidenceSHA256 {
			return errors.New("nonblocking triage review digest mismatch")
		}
	}
	for _, group := range t.Groups {
		if group.Triage == nil || (group.Disposition != "deferred" && group.Disposition != "dismissed") {
			return errors.New("each verified concern must be deferred or dismissed")
		}
	}
	var spec bytes.Buffer
	limit := &diffLimit{Writer: &spec, remaining: implementationByteLimit}
	err := boundedImplementationGit(ctx, store, limit, "cat-file", "blob", p.CommitID+":"+p.SpecPath)
	if err != nil || digestBytes(spec.Bytes()) != p.binding().SpecSHA256 {
		return errors.New("nonblocking triage requires the exact approved spec")
	}
	return errors.Join(verifyInitialRoundTriage(t.Groups), verifyRoundGroups(out, t.Groups, spec.String()))
}

type nonblockingReceipt struct {
	Triage         nonblockingTriage `json:"triage"`
	TerminalSHA256 string            `json:"terminal_sha256"`
	BindingSHA256  string            `json:"binding_sha256"`
}

func nonblockingTerminalDigest(record jobExecution, cleanup *jobCleanup) string {
	return continuationDigest([]string{continuationDigest(record), continuationDigest(cleanup)})
}

func (c continuationCollection) nonblockingBinding() string {
	return continuationDigest([]string{
		c.Mode, c.StoreIdentity, continuationDigest(c.Result),
		c.Nonblocking.TerminalSHA256, continuationDigest(c.Nonblocking.Triage),
	})
}

// The caller has replayed terminal checks and all independent reviews and
// verified the installed store. Recheck collection-specific restrictions.
func (c continuationCollection) replayNonblocking(ctx context.Context, dir string, p approvedPlan, out jobOutcome) error {
	var record jobExecution
	if err := readJobJSON(dir, jobRecordFile, &record); err != nil {
		return err
	}
	if record.Implementation == nil || record.Implementation.HandoffSHA256 != handoffDigest(p) {
		return errors.New("missing original implementation binding")
	}
	identify := boundedInputs(ctx)
	cleanup, err := checkDeliveryCleanup(dir, record, identify)
	if err != nil {
		return err
	}
	if nonblockingTerminalDigest(record, cleanup) != c.Nonblocking.TerminalSHA256 {
		return errors.New("nonblocking collection terminal evidence changed")
	}
	book, err := record.verifyFrozenCookbook(false, identify)
	if err != nil {
		return err
	}
	if err := checkFindingsCollectionEligibility(record, p, book.Config, "nonblocking draft"); err != nil {
		return err
	}
	return c.Nonblocking.Triage.verify(ctx, p, out, c.Result.DeliveryGitDir, c.Result)
}
