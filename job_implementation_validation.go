package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
)

func (r jobExecution) readImplementationCollection(ctx context.Context, dir string, req jobRequest, status jobProcessStatus) (implementationCollection, string, error) {
	var result implementationCollection
	if err := requireAbsent(dir, "blocked.json"); err != nil {
		return result, "", err
	}
	result, err := readCollectionReceipt(dir)
	if err != nil {
		return result, "", err
	}
	limit := *req.Implementation.CheckSeconds
	if !status.successful() || result.jobObservation != r.Implementation.Prepared.jobObservation ||
		result.Attempt != req.Attempt || result.Mode != req.Mode || result.Root != req.SessionID ||
		result.Context != *req.Implementation.Context || result.Candidate != req.Implementation.Head || result.ResolutionSHA256 != resolutionDispatchDigest(req.Resolution) ||
		!result.Fenced || !result.WriterQuiescent || !result.Quiescent || result.ElapsedMS == nil ||
		*result.ElapsedMS < 0 || *result.ElapsedMS > status.WallMilliseconds {
		return result, "", errors.New("collection did not verify the exact implementation dispatch, Git, fence, quiescence and timing")
	}
	if r.Implementation.AutomaticRepair {
		boundary := result.ManagedBoundary
		owner, err := readManagedOwner(r.EvidenceDir, r.JobID, result.Context.Boundary)
		claim := managedAttemptClaim("collect", req.Attempt) + "-complete"
		if err != nil || boundary == nil || !owner.Claims[claim] || boundary.Claim != claim ||
			boundary.Daemon != owner.Daemon || boundary.Image != owner.Image ||
			boundary.VolumeName != owner.Name+"-volume" || boundary.VolumeID == "" ||
			owner.Volume != (composeClaim{}) && owner.Volume != (composeClaim{Name: boundary.VolumeName, ID: boundary.VolumeID}) {
			return result, "", errors.New("collection lacks matching managed boundary evidence")
		}
	} else if result.ManagedBoundary != nil {
		return result, "", errors.New("unexpected managed validation boundary evidence")
	}
	if result.Checks == nil || result.Unrun == nil {
		return result, "", errors.New("check receipt must explicitly list completed and unrun checks")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return result, "", err
	}
	defer root.Close()
	bundle, err := implementationFile(ctx, root, "candidate.bundle")
	if err != nil || bundle.SHA256 != result.BundleSHA256 || *bundle.Bytes == 0 {
		return result, "", fmt.Errorf("candidate bundle receipt does not match the transferred file: %v", err)
	}
	plan := r.Implementation.Checks
	if len(plan) == 0 && len(result.Checks) == 0 && len(result.Unrun) == 0 && *result.ElapsedMS == 0 {
		return result, "no_checks_required", nil
	}
	if len(result.Checks) == 0 || len(result.Checks) > len(plan) ||
		len(result.Unrun) != len(plan)-len(result.Checks) || *result.ElapsedMS <= 0 || limit <= 0 {
		return result, "", errors.New("check receipt does not account for the approved check sequence")
	}
	validation := "passed"
	for i, receipt := range result.Checks {
		check := plan[i]
		if validation != "passed" || receipt.Name != check.Name || !reflect.DeepEqual(receipt.Argv, check.Argv) ||
			receipt.Revision != result.Candidate || !receipt.InputsVerified {
			return result, "", fmt.Errorf("invalid check %d order, argv, revision or tracked input observation", i+1)
		}
		validation, err = verifyImplementationCheck(ctx, root, i, check, receipt)
		if err != nil {
			return result, "", err
		}
	}
	for i, name := range result.Unrun {
		if name != plan[len(result.Checks)+i].Name || validation == "passed" {
			return result, "", errors.New("invalid unrun check suffix")
		}
	}
	if validation != "timeout" && *result.ElapsedMS > limit*1000 {
		return result, "", errors.New("observed checks exceeded the authorized execution deadline")
	}
	return result, validation, nil
}

func verifyImplementationCheck(ctx context.Context, root *os.Root, i int, check implementationCheck, receipt implementationCheckReceipt) (string, error) {
	for _, stream := range []struct {
		name string
		want implementationStream
	}{{"stdout", receipt.Stdout}, {"stderr", receipt.Stderr}} {
		name := implementationLog(i, stream.name)
		actual, err := implementationFile(ctx, root, name)
		if err != nil {
			return "", err
		}
		if !reflect.DeepEqual(actual, stream.want) {
			return "", fmt.Errorf("%s does not match the recorded byte count and digest", name)
		}
	}

	exit, err := receipt.normalExit()
	if err != nil {
		return "", fmt.Errorf("check %d has invalid exit evidence: %w", i+1, err)
	}
	switch {
	case receipt.Status == "exit" && exit != nil:
		if *exit == 0 {
			return "passed", nil
		}
		if slices.Contains(check.FailureExits, *exit) {
			return "check_failed", nil
		}
		return fmt.Sprintf("unclassified_exit_%d", *exit), nil
	case exit == nil && slices.Contains([]string{"launch", "signal", "timeout"}, receipt.Status):
		return receipt.Status, nil
	default:
		return "", fmt.Errorf("check %d has an invalid process status or numeric exit", i+1)
	}
}

func readCollectionReceipt(dir string) (implementationCollection, error) {
	var result implementationCollection
	data, err := readJobBytes(dir, "collected.json")
	if err != nil {
		return result, err
	}
	if err := decodeJobJSONWithKeys(data, &result, true); err != nil {
		return result, fmt.Errorf("invalid collected.json: %w", err)
	}
	result.rawReceipt = data
	return result, nil
}

func (c implementationCollection) digest(ctx context.Context, dir string) (string, error) {
	// The verified receipt binds the raw bundle and streams by digest. Hash
	// the bytes actually decoded alongside the remaining collection evidence.
	var evidence bytes.Buffer
	fmt.Fprintf(&evidence, "collected.json %d %s\n", len(c.rawReceipt), digestBytes(c.rawReceipt))
	if err := appendImplementationEvidence(ctx, dir, &evidence, "invocation.json", "exit.json", "candidate.diff"); err != nil {
		return "", err
	}
	return digestBytes(evidence.Bytes()), nil
}
