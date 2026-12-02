package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const checkpointResultSchema = `{"type":"object","properties":{"ready":{"type":"boolean","enum":[true]},"spec_sha256":{"type":"string","pattern":"^[0-9a-f]{64}$"},"skill_marker":{"type":"string"},"checkpoint_token":{"type":"string","pattern":"^[0-9a-f]{24}$"}},"required":["ready","spec_sha256","skill_marker","checkpoint_token"],"additionalProperties":false}`

type jobContext struct {
	Boundary string `json:"boundary_instance"`
	Checkout string `json:"checkout_identity"`
	Private  string `json:"private_state_identity"`
	Workdir  string `json:"working_directory"`
	Policy   string `json:"sandbox_policy"`
}

func (c jobContext) valid() bool {
	return c.validIdentities() && c.Policy == "read-only"
}

func (c jobContext) validIdentities() bool {
	for _, value := range []string{c.Boundary, c.Checkout, c.Private, c.Workdir} {
		if strings.TrimSpace(value) == "" {
			return false
		}
	}
	return true
}

type checkpointPrepared struct {
	jobPrepared
	Attempt int        `json:"attempt"`
	Mode    string     `json:"mode"`
	Context jobContext `json:"context"`
}

type checkpointTurn struct {
	jobTurnEvidence
	Attempt   int        `json:"attempt"`
	Mode      string     `json:"mode"`
	Context   jobContext `json:"context"`
	Integrity string     `json:"context_integrity,omitempty"`
}

type checkpointCollected struct {
	jobObservation
	Attempt int              `json:"attempt"`
	Mode    string           `json:"mode"`
	Context jobContext       `json:"context"`
	Result  checkpointResult `json:"result"`
}

type checkpointResult struct {
	Ready      bool   `json:"ready"`
	SpecSHA256 string `json:"spec_sha256"`
	Marker     string `json:"skill_marker"`
	Token      string `json:"checkpoint_token"`
}

func (r *checkpointResult) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if len(fields) != 4 || fields["ready"] == nil || fields["spec_sha256"] == nil ||
		fields["skill_marker"] == nil || fields["checkpoint_token"] == nil {
		return errors.New("checkpoint result requires exactly the readiness fields and checkpoint_token")
	}
	type result checkpointResult
	return json.Unmarshal(data, (*result)(r))
}

type checkpointDestroyed struct {
	jobStopped
	Mode    string `json:"mode"`
	Attempt int    `json:"attempt"`
}

type checkpointRetained struct {
	JobID         string      `json:"job_id"`
	Mode          string      `json:"mode"`
	Attempt       int         `json:"attempt"`
	Quiescent     bool        `json:"quiescent"`
	Removed       *bool       `json:"job_resources_removed"`
	Context       *jobContext `json:"context"`
	Integrity     string      `json:"context_integrity"`
	SessionID     string      `json:"session_id"`
	ClosedThrough int         `json:"closed_through"`
	ServicesGone  bool        `json:"owned_services_stopped"`
	AuthGone      bool        `json:"copied_auth_removed"`
}

type checkpointAttempt struct {
	Kind            string `json:"kind"`
	Ordinal         int    `json:"ordinal"`
	ReservedSeconds int64  `json:"reserved_seconds,omitempty"`
	ElapsedSeconds  *int64 `json:"elapsed_seconds,omitempty"`
	TimingSHA256    string `json:"timing_sha256,omitempty"`
	EvidenceSHA256  string `json:"evidence_sha256,omitempty"`
}

type checkpointExecution struct {
	HandoffSHA256       string              `json:"handoff_sha256"`
	Challenge           string              `json:"challenge"`
	Context             jobContext          `json:"context"`
	Integrity           string              `json:"context_integrity,omitempty"`
	RetainReceipt       string              `json:"retain_receipt,omitempty"`
	ResumeRetainReceipt string              `json:"resume_retain_receipt,omitempty"`
	Attempts            []checkpointAttempt `json:"attempts"`
}

func handoffDigest(approved approvedPlan) string {
	data, _ := json.Marshal(approved)
	return digestBytes(data)
}

func (r *jobExecution) startCheckpoint(ctx context.Context, dir string, approved approvedPlan, inputs jobInputs) (jobOutcome, error) {
	var challenge [12]byte
	rand.Read(challenge[:])
	r.Version = 2
	r.Checkpoint = &checkpointExecution{
		HandoffSHA256: handoffDigest(approved), Challenge: hex.EncodeToString(challenge[:]),
		Attempts: []checkpointAttempt{{Kind: "checkpoint", Ordinal: 1}},
	}
	if err := r.save(dir); err != nil {
		return r.recordFailure(nil, fmt.Errorf("persist prepare intent: %w", err))
	}
	step, err := r.prepareCheckpoint(ctx, dir, approved, inputs)
	if err == nil {
		step, err = r.probeTurn(ctx, dir, inputs, false)
	}
	if err != nil {
		return r.finishCheckpoint(ctx, dir, inputs.Book, step, err)
	}

	if r.remainingCheckpointSeconds() <= 0 {
		return r.finishCheckpoint(ctx, dir, inputs.Book, "budget", errors.New("no approved active time remains for continuation"))
	}
	if err := ctx.Err(); err != nil {
		return r.finishCheckpoint(ctx, dir, inputs.Book, "retain", err)
	}
	r.Stage = "retain"
	if err := r.save(dir); err != nil {
		return r.finishCheckpoint(ctx, dir, inputs.Book, "retain", err)
	}
	receipt, integrity, err := r.retainCheckpoint(ctx, inputs.Book)
	if err != nil {
		return r.finishCheckpoint(ctx, dir, inputs.Book, "retain", err)
	}
	if err := ctx.Err(); err != nil {
		return r.finishCheckpoint(ctx, dir, inputs.Book, "retain", err)
	}
	r.Checkpoint.RetainReceipt, r.Checkpoint.Integrity = receipt, integrity
	r.Stage, r.Outcome = "finished", "paused"
	if err := r.publish(dir); err != nil {
		return r.finishCheckpoint(ctx, dir, inputs.Book, "record", err)
	}
	return r.summary(nil), nil
}

func (r *jobExecution) prepareCheckpoint(ctx context.Context, dir string, approved approvedPlan, inputs jobInputs) (string, error) {
	req := r.checkpointRequest()
	req.Bundle, req.SkillDir, req.Skill = inputs.Bundle, inputs.SkillDir, &inputs.Skill
	evidence, status, err := r.checkpointOperation(ctx, inputs.Book, recipeOperation{"prepare", inputs.Book.Config.Prepare}, operationTimeout, req)
	if err != nil {
		return "prepare", invocationFailure(status, err)
	}
	var facts checkpointPrepared
	if err := readJobJSON(evidence, "prepared.json", &facts); err != nil {
		return "prepare", corruptEvidence(err)
	}
	if facts.Mode != req.Mode || facts.Attempt != req.Attempt || !facts.Context.valid() {
		return "prepare", fmt.Errorf("%w: prepare did not identify the read-only private context", contradictoryEvidence)
	}
	if err := facts.jobPrepared.check(req.jobBinding, approved, inputs); err != nil {
		return "prepare", err
	}
	r.Prepared, r.Checkpoint.Context = &facts.jobPrepared, facts.Context
	return "", inputs.verify(r.EvidenceDir)
}

func (r *jobExecution) checkpointRequest() jobRequest {
	attempt := r.Checkpoint.Attempts[len(r.Checkpoint.Attempts)-1]
	return jobRequest{Version: jobAgreement, jobBinding: r.Binding, EvidenceDir: r.EvidenceDir,
		Mode: attempt.Kind, Attempt: attempt.Ordinal}
}

func (r *jobExecution) checkpointOperation(ctx context.Context, book cookbook, operation recipeOperation, timeout time.Duration, request jobRequest) (string, jobProcessStatus, error) {
	return book.invokeJobOperation(ctx, operation, timeout, request, filepath.Join(r.attemptPath(request.Attempt), operation.name))
}

func (r *jobExecution) attemptPath(ordinal int) string {
	return filepath.Join(r.EvidenceDir, fmt.Sprintf("attempt-%d", ordinal))
}

func (r *jobExecution) probeTurn(ctx context.Context, dir string, inputs jobInputs, resume bool) (string, error) {
	if err := ctx.Err(); err != nil {
		return "turn", err
	}
	req := r.checkpointRequest()
	if resume {
		req.Mode, req.Attempt = "resume", 2
	}
	req.Seconds = min(int64(operationTimeout/time.Second), r.remainingCheckpointSeconds())
	req.Checkout, req.Codex, req.Skill = r.Prepared.Checkout, r.Prepared.Codex, &inputs.Skill
	req.Context = &r.Checkpoint.Context
	req.Prompt = fmt.Sprintf("$wranglr-execution\nRun the read-only sandbox checkpoint check for the committed spec at %q.", r.Binding.SpecPath)
	if req.Attempt == 1 {
		req.Prompt += " Start the checkpoint. Acknowledge and remember this challenge as checkpoint_token: " + r.Checkpoint.Challenge
	} else {
		req.SessionID, req.Integrity = r.NativeSessionID, r.Checkpoint.Integrity
		req.Prompt += " Continue the checkpoint. Return the previous challenge as checkpoint_token."
	}
	if req.Seconds <= 0 {
		return "budget", errors.New("no approved active time remains")
	}
	if err := ctx.Err(); err != nil {
		return "turn", err
	}
	if resume {
		r.Checkpoint.Attempts = append(r.Checkpoint.Attempts, checkpointAttempt{Kind: "resume", Ordinal: 2})
	}
	attempt := &r.Checkpoint.Attempts[req.Attempt-1]
	attempt.ReservedSeconds = req.Seconds
	r.Stage, r.Outcome = "turn", "pending"
	if err := r.save(dir); err != nil {
		return "turn", fmt.Errorf("persist turn reservation: %w", err)
	}
	evidence, status, invokeErr := r.checkpointOperation(ctx, inputs.Book, recipeOperation{"turn", inputs.Book.Config.Turn}, time.Duration(req.Seconds)*time.Second, req)
	root, eventErr := checkProbeRoot(evidence, req.SessionID)
	if req.Attempt == 1 {
		r.NativeSessionID = root
	}

	timingErr := r.accountProbe(evidence, req, status, attempt)
	if invokeErr != nil && status.persisted && !status.TimedOut && !status.Interrupted && status.Exit != nil && *status.Exit != 0 {
		if blocker := checkpointBlocker(evidence, req); blocker != nil {
			return "turn", blocker
		}
	}
	if invokeErr != nil && (status.TimedOut || status.Interrupted || !status.Started || status.Exit == nil || timingErr != nil) {
		return "turn", errors.Join(invocationFailure(status, invokeErr), timingErr)
	}
	result, resultErr := r.readProbeResult(evidence, inputs.Marker)
	if err := errors.Join(eventErr, timingErr, resultErr, invokeErr); err != nil {
		return "turn", err
	}
	if ctx.Err() != nil {
		return "collect", ctx.Err()
	}

	r.Stage = "collect"
	if err := r.save(dir); err != nil {
		return "collect", err
	}
	collect := r.checkpointRequest()
	collect.Checkout, collect.Context = req.Checkout, req.Context
	evidence, status, err := r.checkpointOperation(ctx, inputs.Book, recipeOperation{"collect", inputs.Book.Config.Collect}, operationTimeout, collect)
	if err != nil {
		return "collect", invocationFailure(status, err)
	}
	if err := r.checkProbeCollection(evidence, req, result); err != nil {
		return "collect", err
	}
	digest, err := digestEvidence(r.attemptPath(req.Attempt))
	attempt.EvidenceSHA256 = digest
	return "collect", err
}

func (r *jobExecution) accountProbe(dir string, req jobRequest, status jobProcessStatus, attempt *checkpointAttempt) error {
	if !status.persisted || status.TimedOut || status.Interrupted || !status.Started || status.Exit == nil {
		return nil
	}
	elapsed, err := r.readProbeTiming(dir, req, status, attempt.ReservedSeconds)
	if err != nil {
		return err
	}
	digest, err := digestTurnTiming(dir)
	if err != nil {
		return corruptEvidence(err)
	}
	attempt.ElapsedSeconds, attempt.TimingSHA256 = &elapsed, digest
	return nil
}

func digestTurnTiming(dir string) (string, error) {
	turn, turnErr := readJobBytes(dir, "turn.json")
	wrapper, wrapperErr := readJobBytes(dir, "exit.json")
	return digestBytes([]byte(digestBytes(turn) + digestBytes(wrapper))), errors.Join(turnErr, wrapperErr)
}

func (r *jobExecution) readProbeTiming(dir string, req jobRequest, status jobProcessStatus, limit int64) (int64, error) {
	var fact checkpointTurn
	if err := readJobJSON(dir, "turn.json", &fact); err != nil {
		if errors.Is(err, os.ErrNotExist) && status.Exit != nil && *status.Exit != 0 {
			return 0, fmt.Errorf("native exit and time were lost: %w", err)
		}
		return 0, corruptEvidence(err)
	}
	if fact.Attempt != req.Attempt || fact.Mode != req.Mode || fact.Context != r.Checkpoint.Context || fact.Integrity != req.Integrity {
		return 0, fmt.Errorf("%w: turn context or attempt mismatch", contradictoryEvidence)
	}
	return fact.jobTurnEvidence.activeSeconds(*r.Prepared, status, limit)
}

func checkProbeRoot(dir, expected string) (string, error) {
	root, err := readNativeEvents(dir, true)
	if expected != "" && root != expected {
		err = errors.Join(err, errors.New("native turn did not identify the exact saved root"))
	}
	return root, corruptEvidence(err)
}

func (r *jobExecution) readProbeResult(dir, marker string) (checkpointResult, error) {
	var result checkpointResult
	if err := readJobJSON(dir, "result.json", &result); err != nil {
		return result, corruptEvidence(err)
	}
	if !result.Ready || result.SpecSHA256 != r.Binding.SpecSHA256 || result.Token != r.Checkpoint.Challenge ||
		result.Marker == "" || marker != "" && result.Marker != marker {
		return result, fmt.Errorf("%w: checkpoint result differs from the committed spec, skill or saved challenge", contradictoryEvidence)
	}
	return result, nil
}

func (r *jobExecution) checkProbeCollection(dir string, req jobRequest, result checkpointResult) error {
	var facts checkpointCollected
	if err := readJobJSON(dir, "collected.json", &facts); err != nil {
		return corruptEvidence(err)
	}
	if facts != (checkpointCollected{r.Prepared.jobObservation, req.Attempt, req.Mode, r.Checkpoint.Context, result}) {
		return fmt.Errorf("%w: collection differed from the saved result or checkout context", contradictoryEvidence)
	}
	return nil
}

func checkpointBlocker(dir string, req jobRequest) error {
	var blocker struct {
		JobID   string `json:"job_id"`
		Mode    string `json:"mode"`
		Attempt int    `json:"attempt"`
		Reason  string `json:"reason"`
	}
	if err := readJobJSON(dir, "blocked.json", &blocker); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return corruptEvidence(err)
	}
	if blocker.JobID != req.JobID || blocker.Mode != req.Mode || blocker.Attempt != req.Attempt || blocker.Reason != "authentication" {
		return fmt.Errorf("%w: invalid native launch blocker", contradictoryEvidence)
	}
	return errors.New("the cookbook could not provision the approved sandbox authentication; inspect the approved auth in the recorded boundary")
}

func corruptEvidence(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w: %v", contradictoryEvidence, err)
}

func invocationFailure(status jobProcessStatus, err error) error {
	switch {
	case status.TimedOut:
		return fmt.Errorf("wrapper deadline expired: %w", err)
	case status.Interrupted:
		return fmt.Errorf("wrapper interrupted: %w", err)
	case !status.Started:
		return fmt.Errorf("wrapper could not start or persist invocation: %w", err)
	default:
		return fmt.Errorf("wrapper failed; boundary transport or execution may have been lost: %w", err)
	}
}

func validCheckpointToken(token string) bool {
	decoded, err := hex.DecodeString(token)
	return err == nil && len(decoded) == 12 && token == strings.ToLower(token)
}
