package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
)

// Only reads of the collection receipt and retained check streams produce this
// error. The collection directory binds the artifact to the exact attempt.
type missingRequiredCheckArtifact struct {
	dir, name string
	cause     error
}

func (e *missingRequiredCheckArtifact) Error() string { return e.cause.Error() }
func (e *missingRequiredCheckArtifact) Unwrap() error { return e.cause }

func requiredCheckReadError(dir, name string, err error) error {
	var path *os.PathError
	if errors.As(err, &path) && errors.Is(path, os.ErrNotExist) &&
		(path.Path == name || path.Path == filepath.Join(dir, name)) && requireAbsent(dir, name) == nil {
		return &missingRequiredCheckArtifact{dir, name, err}
	}
	return err
}

func (r jobExecution) readImplementationCollection(ctx context.Context, dir string, req jobRequest, status jobProcessStatus) (implementationCollection, string, error) {
	var result implementationCollection
	if err := requireAbsent(dir, "blocked.json"); err != nil {
		return result, "", err
	}
	result, err := readCollectionReceipt(dir)
	if err != nil {
		if status.successful() && r.Implementation != nil && len(r.Implementation.Checks) != 0 {
			err = requiredCheckReadError(dir, "collected.json", err)
		}
		return result, "", err
	}
	limit := *req.Implementation.CheckSeconds
	if !status.successful() || result.jobObservation != r.Implementation.Prepared.jobObservation ||
		result.ValidationProof != req.Implementation.validationProof() || result.Attempt != req.Attempt || result.Mode != req.Mode || result.Root != req.SessionID ||
		result.Context != *req.Implementation.Context || result.Candidate != req.Implementation.Head || result.ResolutionSHA256 != resolutionDispatchDigest(req.Resolution) ||
		!result.Fenced || !result.WriterQuiescent || !result.Quiescent || result.ElapsedMS == nil ||
		*result.ElapsedMS < 0 || *result.ElapsedMS > status.WallMilliseconds {
		return result, "", errors.New("collection did not verify the exact implementation dispatch, Git, fence, quiescence and timing")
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
	var missing *missingRequiredCheckArtifact
	for i, receipt := range result.Checks {
		check := plan[i]
		if validation != "passed" || receipt.Name != check.Name || !reflect.DeepEqual(receipt.Argv, check.Argv) ||
			receipt.Revision != result.Candidate || !receipt.InputsVerified {
			return result, "", fmt.Errorf("invalid check %d order, argv, revision or tracked input observation", i+1)
		}
		validation, err = verifyImplementationCheck(ctx, root, i, check, receipt)
		if err != nil {
			if !errors.As(err, &missing) {
				return result, "", err
			}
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
	if missing != nil {
		return result, validation, missing
	}
	return result, validation, nil
}

func verifyImplementationCheck(ctx context.Context, root *os.Root, i int, check implementationCheck, receipt implementationCheckReceipt) (string, error) {
	var missing *missingRequiredCheckArtifact
	for _, stream := range []struct {
		name string
		want implementationStream
	}{{"stdout", receipt.Stdout}, {"stderr", receipt.Stderr}} {
		name := implementationLog(i, stream.name)
		actual, err := implementationFile(ctx, root, name)
		if err != nil {
			err = requiredCheckReadError(root.Name(), name, err)
			if !errors.As(err, &missing) {
				return "", err
			}
			continue
		}
		if !reflect.DeepEqual(actual, stream.want) {
			return "", fmt.Errorf("%s does not match the recorded byte count and digest", name)
		}
	}

	exit, err := receipt.normalExit()
	if err != nil {
		return "", fmt.Errorf("check %d has invalid exit evidence: %w", i+1, err)
	}
	var validation string
	switch {
	case receipt.Status == "exit" && exit != nil:
		switch {
		case *exit == 0:
			validation = "passed"
		case slices.Contains(check.FailureExits, *exit):
			validation = "check_failed"
		default:
			validation = fmt.Sprintf("unclassified_exit_%d", *exit)
		}
	case exit == nil && slices.Contains([]string{"launch", "signal", "timeout"}, receipt.Status):
		validation = receipt.Status
	default:
		return "", fmt.Errorf("check %d has an invalid process status or numeric exit", i+1)
	}
	if missing != nil {
		return validation, missing
	}
	return validation, nil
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

var collectionLedgerFiles = [...]string{"collected.json", "invocation.json", "exit.json", "candidate.diff"}

func (c implementationCollection) ledgerArtifacts(ctx context.Context, dir string) ([]implementationStream, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	// Use the bytes already decoded, so the digest identifies the exact receipt
	// that was verified even if the file changes during replay.
	artifacts := []implementationStream{{new(int64(len(c.rawReceipt))), digestBytes(c.rawReceipt)}}
	for _, name := range collectionLedgerFiles[1:] {
		stream, err := implementationFile(ctx, root, name)
		if err != nil {
			return nil, err
		}
		artifacts = append(artifacts, stream)
	}
	return artifacts, nil
}

func collectionLedgerDigest(artifacts []implementationStream) string {
	var evidence bytes.Buffer
	for i, name := range collectionLedgerFiles {
		fmt.Fprintf(&evidence, "%s %d %s\n", name, *artifacts[i].Bytes, artifacts[i].SHA256)
	}
	return digestBytes(evidence.Bytes())
}

func (c implementationCollection) digest(ctx context.Context, dir string) (string, error) {
	artifacts, err := c.ledgerArtifacts(ctx, dir)
	if err != nil {
		return "", err
	}
	return collectionLedgerDigest(artifacts), nil
}
