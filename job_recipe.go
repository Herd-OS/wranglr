package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"
)

type jobRequest struct {
	Resolution     *resolutionDispatch     `json:"review_resolution,omitempty"`
	Review         *reviewDispatch         `json:"review,omitempty"`
	ReviewFence    bool                    `json:"review_fence,omitempty"`
	Implementation *implementationDispatch `json:"implementation,omitempty"`
	Version        int                     `json:"version"`
	jobBinding
	EvidenceDir string      `json:"evidence_dir"`
	ArtifactDir string      `json:"artifact_dir"`
	Bundle      string      `json:"bundle,omitempty"`
	SkillDir    string      `json:"skill_dir,omitempty"`
	Skill       *jobSkill   `json:"skill,omitempty"`
	Checkout    string      `json:"checkout,omitempty"`
	Codex       string      `json:"codex_version,omitempty"`
	Schema      string      `json:"result_schema,omitempty"`
	Seconds     int64       `json:"turn_seconds,omitempty"`
	Mode        string      `json:"mode,omitempty"`
	Attempt     int         `json:"attempt,omitempty"`
	SessionID   string      `json:"session_id,omitempty"`
	Context     *jobContext `json:"context,omitempty"`
	Integrity   string      `json:"context_integrity,omitempty"`
	Prompt      string      `json:"prompt,omitempty"`
}

type jobObservation struct {
	jobBinding
	Checkout      string `json:"checkout"`
	DirectTopic   bool   `json:"direct_topic_ref"`
	CleanIndex    bool   `json:"clean_index"`
	CleanWorktree bool   `json:"clean_worktree"`
}

type jobPrepared struct {
	jobObservation
	Independent  bool     `json:"independent_checkout"`
	PrivateState bool     `json:"private_codex_state"`
	Skill        jobSkill `json:"skill"`
	Codex        string   `json:"codex_version"`
}

type jobTurnEvidence struct {
	jobPrepared
	NativeExit *int   `json:"native_exit"`
	ElapsedMS  *int64 `json:"elapsed_milliseconds"`
}

type jobResult struct {
	Ready      bool   `json:"ready"`
	SpecSHA256 string `json:"spec_sha256"`
	Marker     string `json:"skill_marker"`
}

func (r *jobResult) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	for key := range fields {
		switch key {
		case "ready", "spec_sha256", "skill_marker":
		default:
			return fmt.Errorf("unknown field %q in readiness result", key)
		}
	}
	if len(fields) != 3 {
		return errors.New("readiness result requires ready, spec_sha256 and skill_marker")
	}
	type result jobResult
	return json.Unmarshal(data, (*result)(r))
}

type jobCollected struct {
	jobObservation
	Result jobResult `json:"result"`
}

type jobStopped struct {
	JobID     string `json:"job_id"`
	Quiescent bool   `json:"quiescent"`
	Removed   bool   `json:"job_resources_removed"`
}

const jobResultSchema = `{"type":"object","properties":{"ready":{"type":"boolean","enum":[true]},"spec_sha256":{"type":"string","pattern":"^[0-9a-f]{64}$"},"skill_marker":{"type":"string"}},"required":["ready","spec_sha256","skill_marker"],"additionalProperties":false}`

var contradictoryEvidence = errors.New("contradictory sandbox evidence")

func (o jobObservation) check(binding jobBinding) error {
	if o.jobBinding != binding || strings.TrimSpace(o.Checkout) == "" ||
		!o.DirectTopic || !o.CleanIndex || !o.CleanWorktree {
		return fmt.Errorf("%w: expected the exact approved Git binding, direct topic ref and clean checkout", contradictoryEvidence)
	}
	return nil
}

func checkJobPrepared(dir string, request jobRequest, approved approvedPlan, inputs jobInputs) (jobPrepared, error) {
	var result jobPrepared
	if err := readJobJSON(dir, "prepared.json", &result); err != nil {
		return result, err
	}
	return result, result.check(request.jobBinding, approved, inputs)
}

func (result jobPrepared) check(binding jobBinding, approved approvedPlan, inputs jobInputs) error {
	if err := result.jobObservation.check(binding); err != nil {
		return err
	}
	if result.Checkout == approved.Source || result.Checkout == approved.Checkout || !result.Independent || !result.PrivateState {
		return fmt.Errorf("%w: prepare did not confirm an independent boundary checkout and private Codex state", contradictoryEvidence)
	}
	if !reflect.DeepEqual(result.Skill, inputs.Skill) {
		return fmt.Errorf("%w: prepare did not confirm the pinned execution skill", contradictoryEvidence)
	}
	if approved.Setup.Proof.ResolutionCodex != "" && result.Codex != approved.Setup.Proof.ResolutionCodex {
		return errors.New("sandbox runtime differs from verified review resolution readiness")
	}
	return requireToolVersion("sandbox Codex", "codex-cli ", result.Codex, minimumCodex)
}

func checkJobTurn(dir string, prepared jobPrepared, status jobProcessStatus, execution *jobExecution) error {
	var evidence jobTurnEvidence
	if err := readJobJSON(dir, "turn.json", &evidence); err != nil {
		return fmt.Errorf("read native turn timing and binding: %w", err)
	}
	elapsed, err := evidence.activeSeconds(prepared, status, execution.TurnLimitSeconds)
	if err != nil {
		return err
	}
	execution.ElapsedActiveSeconds = &elapsed
	execution.ConsumptionUnreconciled = false
	return nil
}

func (evidence jobTurnEvidence) activeSeconds(prepared jobPrepared, status jobProcessStatus, limit int64) (int64, error) {
	if !reflect.DeepEqual(evidence.jobPrepared, prepared) || evidence.NativeExit == nil || status.Exit == nil ||
		*evidence.NativeExit != *status.Exit || evidence.ElapsedMS == nil ||
		*evidence.ElapsedMS <= 0 || *evidence.ElapsedMS > limit*1000 ||
		*evidence.ElapsedMS > status.WallMilliseconds {
		return 0, fmt.Errorf("%w: turn facts, process status or active time do not match the prepared execution", contradictoryEvidence)
	}
	return (*evidence.ElapsedMS + 999) / 1000, nil
}

func checkJobResult(dir string, expected jobResult) error {
	var result jobResult
	if err := readJobJSON(dir, "result.json", &result); err != nil {
		return err
	}
	if result != expected {
		return fmt.Errorf("%w: native result does not confirm readiness, the raw spec hash and the pinned skill marker", contradictoryEvidence)
	}
	return nil
}

func checkJobCollected(dir string, prepared jobPrepared, expected jobResult) error {
	var result jobCollected
	if err := readJobJSON(dir, "collected.json", &result); err != nil {
		return err
	}
	if result.jobObservation != prepared.jobObservation || result.Result != expected {
		return fmt.Errorf("%w: collect did not confirm the same checkout, clean Git binding and readiness result", contradictoryEvidence)
	}
	return nil
}

func checkJobStopped(dir, id string) error {
	var result jobStopped
	if err := readJobJSON(dir, "stopped.json", &result); err != nil {
		return err
	}
	if result != (jobStopped{id, true, true}) {
		return errors.New("stop did not confirm quiescence and removal of the exact job's resources in its execution environment")
	}
	return nil
}

type jobProcessStatus struct {
	Started          bool  `json:"started"`
	Exit             *int  `json:"exit"`
	TimedOut         bool  `json:"timed_out"`
	Interrupted      bool  `json:"interrupted"`
	WallMilliseconds int64 `json:"wall_milliseconds,omitempty"`
	persisted        bool
}

func (status jobProcessStatus) successful() bool {
	return status.Started && status.Exit != nil && *status.Exit == 0 && !status.TimedOut && !status.Interrupted && status.WallMilliseconds > 0
}

func (b cookbook) jobOperation(ctx context.Context, operation recipeOperation, timeout time.Duration, request jobRequest) (dir string, status jobProcessStatus, err error) {
	return b.invokeJobOperation(ctx, operation, timeout, request, filepath.Join(request.EvidenceDir, operation.name))
}

func (b cookbook) invokeJobOperation(ctx context.Context, operation recipeOperation, timeout time.Duration, request jobRequest, dir string, files ...*os.File) (_ string, status jobProcessStatus, err error) {
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return dir, status, err
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return dir, status, err
	}
	request.ArtifactDir = dir
	if operation.name == "turn" {
		request.Schema = filepath.Join(dir, "result.schema.json")
		schema := jobResultSchema
		if request.Mode == resolutionAssess {
			schema = resolutionAssessmentSchema
		} else if request.Mode == resolutionVerify {
			schema = resolutionVerificationSchema
		} else if request.Review != nil {
			schema = reviewResultSchema
		} else if request.Implementation != nil {
			schema = implementationResultSchema
		} else if request.Attempt != 0 {
			schema = checkpointResultSchema
		}
		if err := writeSyncedFile(request.Schema, []byte(schema)); err != nil {
			return dir, status, err
		}
	}
	invocation, err := encodeRecipeRequest(request)
	if err != nil {
		return dir, status, err
	}
	if err := writeSyncedFile(filepath.Join(dir, "invocation.json"), invocation); err != nil {
		return dir, status, err
	}
	for path := dir; ; path = filepath.Dir(path) {
		if err := syncDirectory(path); err != nil {
			return dir, status, err
		}
		if path == request.EvidenceDir {
			break
		}
	}
	defer func() {
		var evidenceErr error
		if request.Implementation != nil || request.Review != nil || request.Mode == "implementation_destroy" {
			evidenceErr = syncImplementationArtifacts(dir, operation.name, request)
			saved, readErr := readJobBytes(dir, "invocation.json")
			evidenceErr = errors.Join(evidenceErr, readErr)
			if readErr == nil && !bytes.Equal(saved, invocation) {
				evidenceErr = errors.Join(evidenceErr, errors.New("implementation invocation changed"))
			}
		} else {
			evidenceErr = syncEvidence(dir)
		}
		data, encodeErr := encodeRecipeRequest(status)
		writeErr := errors.Join(encodeErr, writeSyncedFile(filepath.Join(dir, "exit.json"), data), syncDirectory(dir))
		status.persisted = evidenceErr == nil && writeErr == nil
		err = errors.Join(err, evidenceErr, writeErr)
	}()

	process := b.invokeRecipe(ctx, operation, timeout, invocation, dir, files...)
	if cmd := process.command; cmd != nil {
		status.Started = cmd.Process != nil
		status.WallMilliseconds = int64((process.elapsed + time.Millisecond - 1) / time.Millisecond)
		if cmd.ProcessState != nil && cmd.ProcessState.Exited() {
			code := cmd.ProcessState.ExitCode()
			status.Exit = &code
		}
	}
	status.TimedOut = errors.Is(process.contextErr, context.DeadlineExceeded)
	status.Interrupted = errors.Is(process.contextErr, context.Canceled)
	return dir, status, errors.Join(process.err, process.contextErr)
}
