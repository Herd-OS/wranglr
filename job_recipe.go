package main

import (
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
	Version int `json:"version"`
	jobBinding
	EvidenceDir string    `json:"evidence_dir"`
	ArtifactDir string    `json:"artifact_dir"`
	Bundle      string    `json:"bundle,omitempty"`
	SkillDir    string    `json:"skill_dir,omitempty"`
	Skill       *jobSkill `json:"skill,omitempty"`
	Checkout    string    `json:"checkout,omitempty"`
	Codex       string    `json:"codex_version,omitempty"`
	Schema      string    `json:"result_schema,omitempty"`
	Seconds     int64     `json:"turn_seconds,omitempty"`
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
	if err := result.jobObservation.check(request.jobBinding); err != nil {
		return result, err
	}
	if result.Checkout == approved.Source || result.Checkout == approved.Checkout || !result.Independent || !result.PrivateState {
		return result, fmt.Errorf("%w: prepare did not confirm an independent boundary checkout and private Codex state", contradictoryEvidence)
	}
	if !reflect.DeepEqual(result.Skill, inputs.Skill) {
		return result, fmt.Errorf("%w: prepare did not confirm the pinned execution skill", contradictoryEvidence)
	}
	return result, requireToolVersion("sandbox Codex", "codex-cli ", result.Codex, minimumCodex)
}

func checkJobTurn(dir string, prepared jobPrepared, status jobProcessStatus, execution *jobExecution) error {
	var evidence jobTurnEvidence
	if err := readJobJSON(dir, "turn.json", &evidence); err != nil {
		return fmt.Errorf("read native turn timing and binding: %w", err)
	}
	if !reflect.DeepEqual(evidence.jobPrepared, prepared) || evidence.NativeExit == nil || status.Exit == nil ||
		*evidence.NativeExit != *status.Exit || evidence.ElapsedMS == nil ||
		*evidence.ElapsedMS <= 0 || *evidence.ElapsedMS > execution.TurnLimitSeconds*1000 ||
		*evidence.ElapsedMS > status.WallMilliseconds {
		return fmt.Errorf("%w: turn facts, process status or active time do not match the prepared execution", contradictoryEvidence)
	}
	elapsed := (*evidence.ElapsedMS + 999) / 1000
	execution.ElapsedActiveSeconds = &elapsed
	execution.ConsumptionUnreconciled = false
	return nil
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
}

func (b cookbook) jobOperation(ctx context.Context, operation recipeOperation, timeout time.Duration, request jobRequest) (dir string, status jobProcessStatus, err error) {
	dir = filepath.Join(request.EvidenceDir, operation.name)
	if err := os.Mkdir(dir, 0700); err != nil {
		return dir, status, err
	}
	request.ArtifactDir = dir
	if operation.name == "turn" {
		request.Schema = filepath.Join(dir, "result.schema.json")
		if err := writeSyncedFile(request.Schema, []byte(jobResultSchema)); err != nil {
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
	if err := errors.Join(syncDirectory(dir), syncDirectory(request.EvidenceDir)); err != nil {
		return dir, status, err
	}
	defer func() { err = errors.Join(err, saveJSON(dir, "exit.json", status)) }()

	process := b.invokeRecipe(ctx, operation, timeout, invocation, dir)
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
