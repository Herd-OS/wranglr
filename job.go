package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"time"
)

const jobUsage = `Usage: wranglr job run JOB_ID [--checkpoint | --implement]
       wranglr job accept-terminal-candidate JOB_ID --correction-bundle FILE --decision FILE [--retry]
       wranglr job accept-terminal-candidate JOB_ID --triage FILE
       wranglr job status JOB_ID
       wranglr job resume JOB_ID
       wranglr job stop JOB_ID [--preserve]
       wranglr job collect JOB_ID [--owner-acceptance FILE | --for-draft]
       wranglr job collect JOB_ID --nonblocking-triage FILE
       wranglr job repair-before-draft ORIGINAL_JOB < decision.json
       wranglr job open-managed-draft JOB_ID < draft.json
       wranglr job finalize-managed-draft ORIGINAL_JOB
       wranglr job observe-draft-ci (draft | follow-up) < ci.json
       wranglr job verify-managed-draft-handoff ORIGINAL_JOB < handoff.json
       wranglr job close-reviewed-continuation JOB_ID [--inspect]
       wranglr job update-reviewed-draft < inspection.json
       wranglr job refresh-managed-draft-stop-summary < stop-summary.json

Run sandbox readiness, a resumable read-only checkpoint, or approved implementation.
Results are JSON on stdout.
`

func (c cli) job(args []string) int {
	if len(args) == 0 || (len(args) == 1 && (args[0] == "--help" || args[0] == "-h")) {
		fmt.Fprint(c.out, jobUsage)
		return 0
	}
	switch args[0] {
	case "status", "run", "resume", "stop":
		// Job execution reports failures through its structured outcome.
	default:
		restore, err := exportScratch()
		if err != nil {
			return c.report(err)
		}
		defer restore()
	}
	switch {
	case args[0] == "accept-terminal-candidate":
		return c.acceptTerminal(args[1:])
	case len(args) == 2 && args[0] == "repair-before-draft":
		run := c.preDraftWriter
		if run == nil {
			run = executeJobMode
		}
		return c.repairBeforeDraft(args[1], run)
	case len(args) == 2 && args[0] == "observe-draft-ci" && (args[1] == "draft" || args[1] == "follow-up"):
		return c.observeDraftCI(args[1])
	case len(args) == 2 && args[0] == "verify-managed-draft-handoff":
		return c.verifyManagedDraftHandoff(args[1])
	case len(args) == 2 && args[0] == "finalize-managed-draft":
		ctx, cancel := metadataContext(context.Background())
		defer cancel()
		if c.finalRemote == nil {
			c.finalRemote = hostContinuationRemote{}
		}
		result, err := finalizeDraft(ctx, args[1], c.finalRemote, c.liveDraft != nil)
		if err == nil && c.liveDraft != nil {
			*c.liveDraft = result.live
		}
		return c.report(errors.Join(err, json.NewEncoder(c.out).Encode(result)))
	case len(args) == 2 && args[0] == "open-managed-draft":
		return c.openManagedDraft(args[1], hostContinuationRemote{})
	case len(args) == 2 && args[0] == "close-reviewed-continuation",
		len(args) == 3 && args[0] == "close-reviewed-continuation" && args[2] == "--inspect":
		var inspection *roundInspection
		var raw bytes.Buffer
		if len(args) == 3 {
			inspection = new(roundInspection)
			if err := decodePlanningInput(io.TeeReader(c.in, &raw), inspection); err != nil {
				return c.report(err)
			}
		}
		ctx, cancel := metadataContext(context.Background())
		defer cancel()
		result, err := closeContinuationInput(ctx, args[1], inspection, raw.Bytes())
		return c.planResult(result, err)
	case len(args) == 1 && args[0] == "refresh-managed-draft-stop-summary":
		var input managedDraftStopInput
		if err := decodePlanningInput(c.in, &input); err != nil {
			return c.report(err)
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		ctx, limit := metadataContext(ctx)
		defer limit()
		result, err := refreshManagedDraftStopSummary(ctx, input)
		return c.planResult(result, err)
	case len(args) == 1 && args[0] == "update-reviewed-draft":
		var inspection continuationInspection
		if err := decodePlanningInput(c.in, &inspection); err != nil {
			return c.report(err)
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		ctx, limit := metadataContext(ctx)
		defer limit()
		result, err := publishContinuation(ctx, inspection, hostContinuationRemote{})
		return c.planResult(result, err)
	case len(args) == 2 && args[0] == "collect",
		len(args) == 3 && args[0] == "collect" && args[2] == "--for-draft",
		len(args) == 4 && args[0] == "collect" && (args[2] == "--owner-acceptance" || args[2] == "--nonblocking-triage") && args[3] != "":
		if strings.HasPrefix(args[1], "-") ||
			(len(args) == 4 && (args[3] == "--for-draft" || strings.HasPrefix(args[3], "--for-draft=") ||
				args[3] == "--nonblocking-triage" || args[3] == "--owner-acceptance")) {
			break
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		options := collectOptions{forDraft: len(args) == 3}
		if len(args) == 4 && args[2] == "--nonblocking-triage" {
			options.triageFile = args[3]
		} else if len(args) == 4 {
			options.acceptanceFile = args[3]
		}
		result, err := collectJob(ctx, args[1], options)
		if err != nil {
			return c.report(err)
		}
		accepted := result.OwnerAcceptanceReceipt != ""
		if accepted {
			err = ctx.Err()
		}
		if err == nil {
			err = json.NewEncoder(c.out).Encode(result)
		}
		if accepted && err != nil {
			err = ownerAcceptanceReconciliationError(result.DeliveryGitDir, err)
		}
		return c.report(err)
	case len(args) == 2 && (args[0] == "run" || args[0] == "status" || args[0] == "resume" || args[0] == "stop"),
		len(args) == 3 && args[0] == "run" && (args[2] == "--checkpoint" || args[2] == "--implement"),
		len(args) == 3 && args[0] == "stop" && args[2] == "--preserve":
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		var mode string
		if len(args) == 3 {
			mode = args[2]
		}
		outcome, err := executeJobMode(ctx, args[0], args[1], mode)
		if err != nil && outcome.Reason == "" {
			outcome.Reason = err.Error()
		}
		if outcome.NextAction == "" {
			outcome.NextAction = "inspect job status and the recorded evidence"
		}
		if err != nil && outcome.EvidenceDir != "" {
			err = fmt.Errorf("job %s at %s: %w", outcome.JobID, outcome.EvidenceDir, err)
		}
		return c.report(errors.Join(err, json.NewEncoder(c.out).Encode(outcome)))
	}
	fmt.Fprint(c.err, jobUsage)
	return 2
}

func (c cli) openManagedDraft(id string, remote initialDraftRemote) int {
	data, err := io.ReadAll(io.LimitReader(c.in, smallFileLimit+1))
	if err != nil {
		return c.report(fmt.Errorf("read draft JSON: %w", err))
	}
	if len(data) > smallFileLimit {
		return c.report(errors.New("draft input must be at most 1 MiB"))
	}
	var input draftPublicationInput
	if err := decodeJobJSONWithKeys(data, &input, true); err != nil {
		return c.report(fmt.Errorf("read draft JSON: %w", err))
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	ctx, limit := metadataContext(ctx)
	defer limit()
	result, err := openManagedDraft(ctx, id, input, remote)
	return c.planResult(result, err)
}

func executeJobMode(ctx context.Context, command, id, mode string) (jobOutcome, error) {
	outcome := jobOutcome{jobRecordedOutcome: jobRecordedOutcome{JobID: id, Outcome: "refused"}}
	if command != "status" {
		restore, err := exportScratch()
		if err != nil {
			return outcome, err
		}
		defer restore()
	}
	dir, unlock, err := lockJob(id)
	if err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			outcome.Outcome, outcome.NextAction = "busy", "retry after the host job lock is released"
		}
		return outcome, err
	}
	defer unlock()
	if command != "run" {
		dir = selectedExecution(dir)
	}
	outcome.EvidenceDir = filepath.Join(dir, jobAttemptDir)
	if command == "stop" && mode != "--preserve" {
		if err := stopFinalChecker(ctx, dir); err != nil {
			return outcome, err
		}
	}
	if command == "stop" && mode == "--preserve" {
		return preserveRecordedJob(ctx, dir, outcome)
	}
	if command != "run" {
		out, err := recoverJob(ctx, dir, outcome, command)
		if err == nil && command == "status" {
			err = reportFinalStatus(ctx, dir, &out)
		}
		return out, err
	}
	if err := checkPreviousJob(dir, &outcome); err != nil {
		if outcome.Kind != "implementation" && outcome.PriorOutcome == "pending" && outcome.NativeSessionID == "" {
			outcome.NativeSessionID, _ = readNativeEvents(filepath.Join(outcome.EvidenceDir, "turn"), true)
		}
		return outcome, err
	}
	gitVersion, err := checkGit()
	if err != nil {
		return outcome, err
	}
	approved, book, err := admitJob(dir)
	if err != nil {
		return outcome, err
	}
	if approved.Stages != nil && mode != "--implement" {
		return outcome, errors.New("staged validation requires implementation mode")
	}
	if approved.Repair != nil && mode != "--implement" {
		return outcome, errors.New("a linked repair handoff admits only implementation")
	}
	if mode == "--checkpoint" && !book.Config.checkpointEnabled() {
		return outcome, errors.New("checkpoint requires a verified cookbook with checkpoint_resume enabled")
	}
	if mode == "--implement" {
		return startImplementation(ctx, dir, outcome, approved, book, gitVersion)
	}
	if err := os.Mkdir(outcome.EvidenceDir, 0700); err != nil {
		return outcome, err
	}
	inputs, err := preflightJob(ctx, dir, outcome.EvidenceDir, approved, book)
	if err != nil {
		return outcome, errors.Join(err, os.RemoveAll(outcome.EvidenceDir))
	}

	execution := newJobExecution(outcome, approved, inputs, gitVersion)
	execution.Outcome, execution.Stage, execution.CleanupPending = "pending", "prepare", true
	if mode == "--checkpoint" {
		return execution.startCheckpoint(ctx, dir, approved, inputs)
	}
	if err := execution.save(dir); err != nil {
		return execution.summary(nil), fmt.Errorf("persist prepare intent before sandbox effects: %w", err)
	}
	return execution.run(ctx, dir, approved, inputs)
}

func preflightJob(ctx context.Context, dir, evidence string, approved approvedPlan, book cookbook) (jobInputs, error) {
	inputs, err := stageJobInputs(ctx, evidence, approved, book)
	if err != nil {
		return inputs, err
	}
	if err := checkJobReadiness(ctx, dir, evidence, approved, inputs); err != nil {
		return inputs, err
	}
	if err := syncEvidence(evidence); err != nil {
		return inputs, fmt.Errorf("persist staged job inputs: %w", err)
	}
	return inputs, ctx.Err()
}

func checkJobReadiness(ctx context.Context, dir, evidence string, approved approvedPlan, inputs jobInputs) error {
	if err := inputs.Book.checkApprovedReadiness(ctx, approved); err != nil {
		return err
	}
	current, _, err := admitJob(dir)
	if err != nil {
		return fmt.Errorf("recheck the sealed handoff and source setup after readiness: %w", err)
	}
	if !reflect.DeepEqual(current, approved) {
		return errors.New("approved handoff changed during readiness")
	}
	if err := inputs.verify(evidence); err != nil {
		return err
	}
	return ctx.Err()
}

func (b cookbook) checkApprovedReadiness(ctx context.Context, approved approvedPlan) error {
	codex, err := b.checkReadiness(ctx, approved.Source, true)
	if err != nil {
		return fmt.Errorf("frozen cookbook readiness: %w", err)
	}
	if codex != approved.Setup.Proof.ResolutionCodex {
		return errors.New("review resolution runtime differs from the approved setup")
	}
	return nil
}

func (r *jobExecution) run(ctx context.Context, dir string, approved approvedPlan, inputs jobInputs) (jobOutcome, error) {
	request := jobRequest{Version: jobAgreement, jobBinding: r.Binding, EvidenceDir: r.EvidenceDir}
	step, runErr := r.perform(ctx, dir, request, approved, inputs)
	stopErr := r.destroyJob(context.Background(), dir, inputs.Book, "stop", nil)
	r.CleanupPending = stopErr != nil
	if stopErr != nil {
		stopErr = fmt.Errorf("cleanup unconfirmed; %s: %w", r.inspectBoundary("job execution and resources"), stopErr)
		if step == "" {
			step = "stop"
		}
	}
	if stopErr == nil && errors.Is(runErr, contradictoryEvidence) {
		runErr = fmt.Errorf("%w; %s", runErr, r.inspectBoundary(step+" evidence"))
	}
	failure := errors.Join(runErr, stopErr)
	r.Stage, r.FailedStep = "finished", step
	switch {
	case stopErr != nil || errors.Is(runErr, contradictoryEvidence):
		r.Outcome = "ambiguous"
	case failure != nil:
		r.Outcome = "failed"
	default:
		r.Outcome = "ready"
	}
	if failure != nil {
		r.Diagnostic = failure.Error()
	}
	if err := r.publish(dir); err != nil {
		return r.recordFailure(failure, err)
	}
	cleanup, err := r.readCleanup(dir)
	return r.summary(cleanup), errors.Join(failure, err)
}

func (r *jobExecution) recordFailure(failure, recordErr error) (jobOutcome, error) {
	outcome := r.summary(nil)
	outcome.Outcome, outcome.CleanupPending = "ambiguous", true
	outcome.BoundaryState = "unknown"
	if outcome.FailedStep == "" {
		outcome.FailedStep = "record"
	}
	return outcome, errors.Join(failure, fmt.Errorf("final evidence could not be persisted; inspect prior intent and boundary %q: %w", r.Setup.Boundary, recordErr))
}

func (r *jobExecution) perform(ctx context.Context, dir string, request jobRequest, approved approvedPlan, inputs jobInputs) (string, error) {
	book := inputs.Book
	prepare := request
	prepare.Bundle, prepare.SkillDir, prepare.Skill = inputs.Bundle, inputs.SkillDir, &inputs.Skill
	preparedDir, _, err := book.jobOperation(ctx, recipeOperation{"prepare", book.Config.Prepare}, operationTimeout, prepare)
	if err != nil {
		return "prepare", fmt.Errorf("prepare invocation: %w", err)
	}
	prepared, err := checkJobPrepared(preparedDir, request, approved, inputs)
	if prepared.Codex != "" {
		r.Prepared = &prepared
	}
	if err != nil {
		return "prepare", fmt.Errorf("prepare evidence: %w", err)
	}
	if err := errors.Join(inputs.verifySkill(r.EvidenceDir), ctx.Err()); err != nil {
		return "turn", err
	}
	r.TurnLimitSeconds = min(int64(operationTimeout/time.Second), approved.remainingSeconds())
	r.Stage, r.ConsumptionUnreconciled = "turn", true
	if err := r.save(dir); err != nil {
		return "turn", fmt.Errorf("persist turn intent before native start: %w", err)
	}
	turn := request
	turn.Checkout, turn.Codex, turn.Skill, turn.Seconds = prepared.Checkout, prepared.Codex, &inputs.Skill, r.TurnLimitSeconds
	turnDir, status, runErr := book.jobOperation(ctx, recipeOperation{"turn", book.Config.Turn}, time.Duration(turn.Seconds)*time.Second, turn)
	root, eventErr := readNativeEvents(turnDir, true)
	r.NativeSessionID = root
	// On transport loss or a host deadline, wrapper exit cannot account for
	// how long the native process ran inside the boundary.
	var timingErr error
	if status.persisted && !status.TimedOut && !status.Interrupted && status.Exit != nil {
		timingErr = checkJobTurn(turnDir, prepared, status, r)
	}
	expected := jobResult{true, r.Binding.SpecSHA256, inputs.Marker}
	if err := errors.Join(runErr, eventErr, timingErr, checkJobResult(turnDir, expected)); err != nil {
		return "turn", fmt.Errorf("native readiness turn: %w", err)
	}

	collect := request
	collect.Checkout = prepared.Checkout
	collectDir, _, err := book.jobOperation(ctx, recipeOperation{"collect", book.Config.Collect}, operationTimeout, collect)
	if err == nil {
		err = checkJobCollected(collectDir, prepared, expected)
	}
	if err != nil {
		return "collect", fmt.Errorf("collect evidence: %w", err)
	}
	return "", nil
}

func syncEvidence(dir string) error {
	// Sync directories after their descendants so an effect record never points
	// at snapshots or final evidence whose directory entries were not synced.
	var directories []string
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			directories = append(directories, path)
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("unexpected evidence file type at %s", path)
		}
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		return errors.Join(file.Sync(), file.Close())
	})
	if err != nil {
		return err
	}
	for i := len(directories) - 1; i >= 0; i-- {
		if err := syncDirectory(directories[i]); err != nil {
			return err
		}
	}
	return nil
}
