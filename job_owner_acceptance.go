package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	ownerFindingsOutcome       = "reviews_complete_with_findings"
	ownerAcceptanceReceiptFile = "wranglr-owner-acceptance.json"
)

type ownerAcceptance struct {
	Version   int               `json:"version"`
	Decision  string            `json:"decision"`
	JobID     string            `json:"job_id"`
	Candidate string            `json:"candidate"`
	Reviews   map[string]string `json:"reviews"`
	Rationale string            `json:"rationale"`
}

func readOwnerAcceptance(path string) (*ownerAcceptance, error) {
	var decision ownerAcceptance
	dir, name := filepath.Split(path)
	if path == "-" || name == "" || name == "." || name == ".." {
		return nil, errors.New("owner acceptance requires a private regular JSON file")
	}
	if dir == "" {
		dir = "."
	}
	raw, err := readBoundedJobFile(dir, name, true)
	if err != nil {
		return nil, fmt.Errorf("read owner acceptance: %w", err)
	}
	// Keep decoder diagnostics private. An invalid input may put its rationale
	// in a token that the decoder would quote.
	if err := json.Unmarshal(raw, &decision, json.RejectUnknownMembers(true)); err != nil {
		return nil, errors.New("invalid owner acceptance JSON; expected one object with exact, unique keys and field types")
	}
	switch {
	case decision.Version != 1:
		return nil, errors.New("owner acceptance requires version 1")
	case decision.Decision != "accept_unresolved_findings":
		return nil, errors.New("owner acceptance requires decision accept_unresolved_findings")
	case decision.JobID == "":
		return nil, errors.New("owner acceptance requires a job_id")
	case !revisionPattern.MatchString(decision.Candidate):
		return nil, errors.New("owner acceptance candidate must be a full lowercase Git object ID")
	}
	for _, pass := range reviewPasses {
		if !proposalDigest.MatchString(decision.Reviews[pass]) {
			return nil, fmt.Errorf("owner acceptance requires a lowercase SHA-256 digest for review %s", pass)
		}
	}
	if len(decision.Reviews) != len(reviewPasses) {
		return nil, errors.New("owner acceptance contains an unknown review pass")
	}
	if strings.TrimSpace(decision.Rationale) == "" {
		decision.Rationale = ""
	}
	return &decision, nil
}

func checkFindingsCollectionEligibility(record jobExecution, approved approvedPlan, config cookbookConfig, action string) error {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" ||
		!approved.Setup.hasBoundManagedRunner() || config.Runner != composeRunner {
		return fmt.Errorf("%s requires a verified personal Managed Compose job on Linux amd64", action)
	}
	body := record.Implementation
	if (len(body.Attempts) != 1 && !(record.canRepairValidation() && len(body.Attempts) == 2)) || *approved.Limits.CorrectionsPerCategory != 0 ||
		approved.Repair != nil || approved.RepairProof != nil || body.RepairIntentSHA256 != "" ||
		body.ResolutionEnabled || body.Attempts[len(body.Attempts)-1].Resolution != nil {
		return fmt.Errorf("%s requires an initial implementation with zero allowed corrections and no repair or resolution", action)
	}
	attempt := body.Attempts[len(body.Attempts)-1]
	if attempt.RetainSHA256 != "" || attempt.RecheckSHA256 != "" {
		return fmt.Errorf("%s refuses validation repair dispatch evidence", action)
	}
	return nil
}

type ownerAcceptanceReceipt struct {
	Version          int             `json:"version"`
	Decision         ownerAcceptance `json:"decision"`
	Attempt          int             `json:"attempt"`
	HandoffSHA256    string          `json:"handoff_sha256"`
	ManifestSHA256   string          `json:"review_manifest_sha256"`
	CollectionSHA256 string          `json:"collection_sha256"`
	RecordedAt       time.Time       `json:"recorded_at"`
}

func bindOwnerAcceptance(decision ownerAcceptance, record jobExecution, selected inspectedDelivery) (*ownerAcceptanceReceipt, error) {
	attempt := record.Implementation.Attempts[len(record.Implementation.Attempts)-1]
	if decision.JobID != record.JobID {
		return nil, errors.New("owner acceptance job_id does not match the verified job")
	}
	if decision.Candidate != selected.candidate || decision.Candidate != attempt.Candidate {
		return nil, errors.New("owner acceptance candidate does not match the verified candidate")
	}
	// verifyReviews already checked the pass order, completeness and recomputed
	// outcome. Bind each supplied digest to the replayed summary.
	for _, summary := range record.reviewSummaries {
		if summary.Report.Candidate != decision.Candidate || decision.Reviews[summary.Pass] != summary.EvidenceSHA256 {
			return nil, fmt.Errorf("owner acceptance does not match verified review %s", summary.Pass)
		}
	}
	return &ownerAcceptanceReceipt{
		Version: 1, Decision: decision, Attempt: len(record.Implementation.Attempts), HandoffSHA256: record.Implementation.HandoffSHA256,
		ManifestSHA256: attempt.ReviewManifestSHA256, CollectionSHA256: attempt.CollectionSHA256,
	}, nil
}

type ownerAcceptanceStorage struct {
	now              func() time.Time
	writeReceipt     func(string, []byte) error
	syncJobDirectory func(string) error
}

var hostOwnerAcceptanceStorage = ownerAcceptanceStorage{time.Now, writeSyncedFile, syncDirectory}

func ownerAcceptanceReconciliationError(destination string, err error) error {
	return fmt.Errorf("delivery installation at %s is uncertain; inspect the existing store and owner acceptance receipt: %w", destination, err)
}

func (s ownerAcceptanceStorage) stage(ctx context.Context, store string, receipt ownerAcceptanceReceipt) error {
	receipt.RecordedAt = s.now().UTC()
	data, err := json.Marshal(receipt)
	if err != nil {
		return fmt.Errorf("encode owner acceptance receipt: %w", err)
	}
	path := filepath.Join(store, ownerAcceptanceReceiptFile)
	if err := s.writeReceipt(path, append(data, '\n')); err != nil {
		return fmt.Errorf("write and sync owner acceptance receipt: %w", err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		return fmt.Errorf("set private owner acceptance receipt mode: %w", err)
	}
	if err := syncDeliveryTree(ctx, store); err != nil {
		return fmt.Errorf("sync owner acceptance delivery store: %w", err)
	}
	if err := syncDirectory(filepath.Dir(store)); err != nil {
		return fmt.Errorf("sync owner acceptance scratch directory: %w", err)
	}
	return nil
}

// Flush the new refs and imported objects before making the store visible.
func syncDeliveryTree(ctx context.Context, dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		path := filepath.Join(dir, entry.Name())
		switch {
		case entry.IsDir():
			if err := syncDeliveryTree(ctx, path); err != nil {
				return err
			}
		case entry.Type().IsRegular():
			file, err := os.Open(path)
			if err != nil {
				return err
			}
			if err := errors.Join(file.Sync(), file.Close()); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unexpected nonregular delivery entry %s", path)
		}
	}
	return syncDirectory(dir)
}
