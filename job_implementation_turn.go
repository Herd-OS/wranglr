package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
)

type implementationTurnReport struct {
	Root        string
	Elapsed     int64
	Digest      string
	Result      implementationResult
	Assessment  *resolutionAssessment
	OutputError error
	Outcome     string
	Reason      string
}

func (r jobExecution) readImplementationTurn(ctx context.Context, dir string, req jobRequest, status jobProcessStatus) (implementationTurnReport, error) {
	var report implementationTurnReport
	var facts implementationTurn
	if err := readImplementationJSON(dir, "turn.json", &facts); err != nil {
		return report, err
	}
	nativeExit, err := implementationExit(facts.NativeExit)
	if err != nil {
		return report, err
	}
	if req.Mode != resolutionAssess && facts.Followup != nil {
		return report, errors.New("unexpected writer continuation evidence")
	}
	if err := requireAbsent(dir, "blocked.json"); err != nil {
		return report, err
	}
	if !status.Started || status.Exit == nil || status.TimedOut || status.Interrupted ||
		facts.ElapsedMS == nil || *facts.ElapsedMS <= 0 || *facts.ElapsedMS > status.WallMilliseconds || facts.Head != req.Implementation.Head ||
		facts.ValidationProof != req.Implementation.validationProof() || facts.Integrity != req.Integrity || facts.Mode != req.Mode || facts.Attempt != req.Attempt ||
		(facts.NativeStatus != "timeout" && *facts.ElapsedMS > req.Seconds*1000) ||
		!reflect.DeepEqual(facts.jobPrepared, r.Implementation.Prepared.jobPrepared) ||
		facts.Context != *req.Implementation.Context {
		return report, errors.New("native timing, exit or pre-turn implementation facts contradict the dispatch")
	}
	report.Elapsed = implementationCharge(*facts.ElapsedMS, req.Seconds)
	root, err := os.OpenRoot(dir)
	if err != nil {
		return report, err
	}
	defer root.Close()
	names := []string{"invocation.json", "exit.json", "turn.json", "stderr"}
	var stdout implementationStream
	switch {
	case facts.NativeStatus == "exit" && nativeExit != nil && *nativeExit == *status.Exit && status.successful():
		report.Root, stdout, err = implementationNativeEvents(ctx, root)
		if err != nil || report.Root != facts.Root || req.Mode == validationRepairMode && report.Root == r.NativeSessionID || req.SessionID != "" && req.SessionID != report.Root {
			return report, fmt.Errorf("native events do not establish the exact implementation root: %v", err)
		}
		if req.Mode == resolutionAssess {
			d := req.Resolution
			if !facts.Followup.matches(d, d.WriterAssociation, "wranglr_implementer", "original") {
				return report, errors.New("correction did not establish original writer delegation")
			}
			report.Assessment = new(resolutionAssessment)
			report.OutputError = readImplementationJSON(dir, "result.json", report.Assessment)
		} else {
			report.Result, err = checkImplementationResult(dir, facts.Head)
			if err != nil {
				return report, err
			}
		}
		if blocker := report.Result.Blocker; blocker != nil {
			report.Outcome, report.Reason = "blocked", fmt.Sprintf("%s: %s", blocker.Kind, blocker.Reason)
		}
		if req.Mode != resolutionAssess || !errors.Is(report.OutputError, os.ErrNotExist) {
			names = append(names, "result.json")
		}
	case *status.Exit != 0:
		switch {
		case facts.NativeStatus == "exit" && nativeExit != nil && *nativeExit == *status.Exit:
			report.Outcome, report.Reason = "blocked", fmt.Sprintf("native implementation exited with status %d", *nativeExit)
		case facts.NativeStatus == "timeout" && nativeExit == nil:
			report.Outcome, report.Reason = "timeout", "sandbox native turn exceeded its execution deadline"
		case (facts.NativeStatus == "signal" || facts.NativeStatus == "canceled") && nativeExit == nil:
			report.Outcome, report.Reason = "interrupted", "sandbox native turn was interrupted"
		default:
			return report, errors.New("native failure status contradicts the wrapper exit")
		}
		if req.Mode == resolutionAssess && requireAbsent(dir, "result.json") != nil {
			names = append(names, "result.json")
		}
		stdout, err = implementationFile(ctx, root, "stdout")
		if err != nil {
			return report, err
		}
	default:
		return report, errors.New("missing matching native exit and wrapper status")
	}
	if req.Mode == resolutionAssess {
		schema, err := readJobBytes(dir, "result.schema.json")
		if err != nil || string(schema) != resolutionAssessmentSchema {
			return report, errors.New("correction schema changed")
		}
		names = append(names, "result.schema.json")
	}
	hash, err := implementationEvidenceDigest(ctx, dir, names...)
	if err != nil {
		return report, err
	}
	report.Digest = digestBytes(fmt.Appendf(nil, "%s\nstdout %d %s\n", hash, *stdout.Bytes, stdout.SHA256))
	return report, nil
}

func implementationNativeEvents(ctx context.Context, root *os.Root) (string, implementationStream, error) {
	file, size, err := openImplementationFile(root, "stdout")
	if err != nil {
		return "", implementationStream{}, err
	}
	defer file.Close()
	limit := &io.LimitedReader{R: contextReader{ctx, file}, N: size + 1}
	hash := sha256.New()
	id, err := nativeEvents(io.TeeReader(limit, hash), true)
	if err != nil || limit.N != 1 {
		return id, implementationStream{}, errors.Join(err, io.ErrUnexpectedEOF)
	}
	return id, implementationStream{&size, fmt.Sprintf("%x", hash.Sum(nil))}, nil
}
