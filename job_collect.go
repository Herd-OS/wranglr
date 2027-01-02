package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

type deliveryResult struct {
	JobID                  string `json:"job_id"`
	DeliveryGitDir         string `json:"delivery_git_dir"`
	TopicRef               string `json:"topic_ref"`
	BaseID                 string `json:"base_id"`
	SpecCommit             string `json:"spec_commit"`
	SpecPath               string `json:"spec_path"`
	SpecSHA256             string `json:"spec_sha256"`
	Candidate              string `json:"candidate"`
	Validation             string `json:"validation"`
	Outcome                string `json:"outcome"`
	EvidenceDir            string `json:"evidence_dir"`
	CollectionDir          string `json:"collection_dir"`
	OwnerAcceptanceReceipt string `json:"owner_acceptance_receipt,omitempty"`
	Focused                string `json:"focused_validation,omitempty"`
	Final                  string `json:"final_validation,omitempty"`
}

type deliveryGitKey struct{}

func pinDeliveryGit(ctx context.Context) (context.Context, error) {
	git, err := exec.LookPath("git")
	if err != nil {
		return ctx, err
	}
	git, err = filepath.EvalSymlinks(git)
	if err != nil {
		return ctx, err
	}
	return context.WithValue(ctx, deliveryGitKey{}, git), nil
}

type deliveryImport struct {
	scratch, approvalBundle string
	selected                inspectedDelivery
}

type inspectedDelivery struct {
	candidate, collectionDir, bundleSHA256 string
	store, validation                      string
	collection                             implementationCollection
}

type collectOptions struct {
	triageFile     string
	acceptanceFile string
	forDraft       bool
}

func collectJob(ctx context.Context, id string, options collectOptions) (deliveryResult, error) {
	dir, unlock, err := lockJob(id)
	if err != nil {
		return deliveryResult{}, err
	}
	defer unlock()
	result, err := collectLockedJob(ctx, selectedExecution(dir), id, options, hostOwnerAcceptanceStorage)
	if err != nil {
		return deliveryResult{}, fmt.Errorf("collect job %s: %w", id, err)
	}
	return result, nil
}

func collectLockedJob(ctx context.Context, dir, id string, options collectOptions, storage ownerAcceptanceStorage) (deliveryResult, error) {
	if err := requireAbsent(dir, filepath.Join(jobAttemptDir, jobPreservationDir)); err != nil {
		return deliveryResult{}, fmt.Errorf("preservation evidence prevents collection; inspect job status: %w", err)
	}
	destination := filepath.Join(dir, "delivery.git")
	if err := requireAbsent(dir, filepath.Base(destination)); err != nil {
		return deliveryResult{}, fmt.Errorf("delivery destination %s must be absent: %w", destination, err)
	}
	evidence := filepath.Join(dir, jobAttemptDir)
	var record jobExecution
	if err := readJobJSON(dir, jobRecordFile, &record); err != nil {
		return deliveryResult{}, err
	}
	expected := jobOutcome{jobRecordedOutcome: jobRecordedOutcome{JobID: id, EvidenceDir: evidence}}
	if record.Version != implementationRecordVersion || !record.validAuthority(expected) {
		return deliveryResult{}, errors.New("a bound implementation job record is required")
	}
	if err := errors.Join(checkRecordTemps(dir), record.checkImplementationLedger()); err != nil {
		return deliveryResult{}, err
	}
	if record.Stage != "finished" || record.CleanupPending || record.Implementation.BoundaryDisposition != "removed" {
		return deliveryResult{}, errors.New("delivery requires a finished implementation with confirmed removal")
	}
	if !record.Implementation.ReviewsEnabled {
		return deliveryResult{}, errors.New("the recorded cookbook must support focused implementation reviews for delivery")
	}
	if record.Implementation.LocalReviewRepair && (options.forDraft || options.acceptanceFile != "") {
		return deliveryResult{}, errors.New("local repair permits only ordinary private collection")
	}
	if record.Outcome == ownerFindingsOutcome {
		original, err := readSealedJob(dir)
		if err != nil {
			return deliveryResult{}, err
		}
		if original.hasPreDraftGrant() {
			pending, err := preDraftPending(dir, original)
			if err != nil {
				return deliveryResult{}, err
			}
			if options.forDraft || options.acceptanceFile != "" || pending && options.triageFile != "" {
				return deliveryResult{}, errors.New("the pre-draft grant forbids unresolved findings and alternate repair collection modes")
			}
			if pending {
				ctx, cancel := context.WithTimeout(ctx, operationTimeout)
				defer cancel()
				_, receipt, err := replayPrivateRepair(ctx, dir, original, true)
				return receipt.Result, err
			}
		}
	}
	var triage *nonblockingTriage
	var acceptance *ownerAcceptance
	switch {
	case options.triageFile != "":
		if options.forDraft || options.acceptanceFile != "" || record.Outcome != ownerFindingsOutcome || len(record.Implementation.Attempts) != 1 {
			return deliveryResult{}, errors.New("nonblocking triage requires ordinary collection of a one-attempt initial candidate with findings")
		}
		var err error
		triage, err = readNonblockingTriage(options.triageFile)
		if err != nil {
			return deliveryResult{}, err
		}
	case options.forDraft:
		if record.Outcome != ownerFindingsOutcome {
			return deliveryResult{}, fmt.Errorf("--for-draft requires %s; recorded outcome is %q", ownerFindingsOutcome, record.Outcome)
		}
	case options.acceptanceFile != "":
		if record.Outcome != ownerFindingsOutcome {
			return deliveryResult{}, fmt.Errorf("owner acceptance requires %s; recorded outcome is %q", ownerFindingsOutcome, record.Outcome)
		}
		var err error
		acceptance, err = readOwnerAcceptance(options.acceptanceFile)
		if err != nil {
			return deliveryResult{}, err
		}
	case record.Outcome == ownerFindingsOutcome:
		return deliveryResult{}, errors.New("findings are not collectable without exact owner acceptance (--owner-acceptance FILE), verified --nonblocking-triage FILE or authorized --for-draft")
	case record.Outcome != "reviews_complete_no_findings" && record.Outcome != resolutionDone:
		return deliveryResult{}, fmt.Errorf("implementation outcome %q has no deliverable reviewed candidate", record.Outcome)
	}
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	identify := boundedInputs(ctx)
	cleanup, err := checkDeliveryCleanup(dir, record, identify)
	if err != nil {
		return deliveryResult{}, err
	}
	approved, inputs, err := record.recordedImplementationInputs(dir, identify)
	if err != nil {
		return deliveryResult{}, err
	}
	if approved.successor {
		// Final repair inherits the original job's draft decision.
		if err := approved.verifySealedDraftApproval(); err != nil {
			return deliveryResult{}, err
		}
	} else if approved.reviewedDraftFallback(approved.Approval) {
		if err := modernDraftGrant(approved.directory(), approved, draftInitialPush, draftCreate); err != nil {
			return deliveryResult{}, err
		}
	}
	if approved.successor && record.Outcome != "reviews_complete_no_findings" {
		return deliveryResult{}, errors.New("a corrected candidate requires finding-free reviews")
	}
	if approved.isLocalReviewRepair() {
		if err := verifyLocalContinuationCollection(ctx, approved, record.Implementation.Attempts[len(record.Implementation.Attempts)-1].Candidate, options); err != nil {
			return deliveryResult{}, err
		}
	}
	if approved.RepairProof != nil && approved.RepairProof.ReviewBaseline != "" {
		if err := verifyRoundCollection(ctx, approved, options); err != nil {
			return deliveryResult{}, err
		}
	}
	ctx, err = pinDeliveryGit(ctx)
	if err != nil {
		return deliveryResult{}, err
	}
	scratch, err := os.MkdirTemp(dir, ".delivery-")
	if err != nil {
		return deliveryResult{}, err
	}
	defer os.RemoveAll(scratch)
	delivery := deliveryImport{scratch: scratch, approvalBundle: filepath.Join(scratch, "approved.bundle")}
	if err := snapshotDeliveryBundle(ctx, evidence, delivery.approvalBundle, record.BundleSHA256); err != nil {
		return deliveryResult{}, err
	}
	if _, authorized := approved.draftAuthority(); options.forDraft && !authorized {
		return deliveryResult{}, errors.New("--for-draft requires sealed draft authority")
	}
	if options.forDraft || acceptance != nil || triage != nil {
		action := "owner acceptance"
		if options.forDraft {
			action = "--for-draft"
		} else if triage != nil {
			action = "--nonblocking-triage"
		}
		if err := checkFindingsCollectionEligibility(record, approved, inputs.Book.Config, action); err != nil {
			return deliveryResult{}, err
		}
	}
	_, historyErr, reviewErr := record.verifyImplementationEvidence(ctx, approved, cleanup, &delivery)
	if err := errors.Join(historyErr, reviewErr); err != nil {
		return deliveryResult{}, err
	}
	selected := delivery.selected
	want := "passed"
	if len(approved.RequiredChecks) == 0 {
		want = "no_checks_required"
	}
	if selected.store == "" || selected.validation != want {
		return deliveryResult{}, errors.New("delivery requires verified validation at the selected revision")
	}
	var receipt *ownerAcceptanceReceipt
	var receiptPath string
	if acceptance != nil {
		receipt, err = bindOwnerAcceptance(*acceptance, record, selected)
		if err != nil {
			return deliveryResult{}, err
		}
		receiptPath = filepath.Join(destination, ownerAcceptanceReceiptFile)
	}
	result := deliveryResult{
		JobID: id, DeliveryGitDir: destination, TopicRef: approved.branchRef(), BaseID: approved.BaseID,
		SpecCommit: approved.CommitID, SpecPath: approved.SpecPath, SpecSHA256: approved.binding().SpecSHA256,
		Candidate: selected.candidate, Validation: selected.validation, Outcome: record.Outcome,
		EvidenceDir: evidence, CollectionDir: selected.collectionDir,
		OwnerAcceptanceReceipt: receiptPath,
	}
	if approved.Stages != nil {
		result.Focused, result.Final = selected.validation, "pending"
	}
	_, draftAuthorized := approved.draftAuthority()
	var decision *nonblockingReceipt
	if triage != nil {
		out := record.implementationSummary(cleanup)
		if err := triage.verify(ctx, approved, out, selected.store, result); err != nil {
			return deliveryResult{}, err
		}
		decision = &nonblockingReceipt{Triage: *triage, TerminalSHA256: nonblockingTerminalDigest(record, cleanup)}
	}
	recordCollection := decision != nil || approved.isContinuation() || approved.Setup.hasBoundManagedRunner() && draftAuthorized && acceptance == nil
	if recordCollection {
		if err := writeContinuationCollection(selected.store, options, result, decision); err != nil {
			return deliveryResult{}, err
		}
	}
	if err := publishDeliveryStore(ctx, selected, approved.branchRef(), destination, receipt, storage, recordCollection); err != nil {
		return deliveryResult{}, err
	}
	return result, nil
}

func checkDeliveryCleanup(dir string, record jobExecution, identify inputIdentifier) (*jobCleanup, error) {
	cleanup, err := record.readCleanupWith(dir, identify)
	if err != nil {
		return nil, err
	}
	if cleanup == nil || !cleanup.Confirmed {
		return nil, errors.New("delivery requires confirmed destructive cleanup")
	}
	req := record.destructionRequest(cleanup.Attempt, record.Implementation.ReviewsEnabled)
	evidence, _, err := verifyImplementationInvocation(record.EvidenceDir, cleanup.Receipt, req)
	if err != nil {
		return nil, fmt.Errorf("verify destructive cleanup invocation: %w", err)
	}
	return cleanup, errors.Join(syncImplementationInventory(evidence, "stop", req, true),
		record.checkDeliveryOrphans(cleanup.Receipt))
}

func (d *deliveryImport) inspect(ctx context.Context, evidence, dir string, approved approvedPlan, previous string,
	collection implementationCollection, validation string, inspect func(store, specMode string) error) error {
	if d == nil {
		return inspectImplementationBundle(ctx, evidence, dir, approved, previous, collection.Candidate, inspect)
	}
	transfer, err := os.MkdirTemp(d.scratch, "transfer-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(transfer)
	if err := snapshotDeliveryBundle(ctx, dir, filepath.Join(transfer, "candidate.bundle"), collection.BundleSHA256); err != nil {
		return err
	}
	store, err := os.MkdirTemp(d.scratch, "store-")
	if err != nil {
		return err
	}
	return inspectImplementationStore(ctx, store, d.approvalBundle, transfer, approved, previous, collection.Candidate, func(store, mode string) error {
		// A verified correction may replace this selection while replaying resolution.
		d.selected = inspectedDelivery{
			candidate: collection.Candidate, collectionDir: dir, bundleSHA256: collection.BundleSHA256,
			store: store, validation: validation, collection: collection,
		}
		return inspect(store, mode)
	})
}

func snapshotDeliveryBundle(ctx context.Context, parent, destination, expectedSHA256 string) error {
	return snapshotNamedBundle(ctx, parent, filepath.Base(destination), destination, expectedSHA256)
}

func snapshotNamedBundle(ctx context.Context, parent, name, destination, expectedSHA256 string) error {
	root, err := os.OpenRoot(parent)
	if err != nil {
		return err
	}
	defer root.Close()
	in, size, err := openImplementationFile(root, name)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, hash), io.LimitReader(contextReader{ctx, in}, size+1))
	if err := errors.Join(err, out.Sync(), out.Close()); err != nil {
		return err
	}
	if n != size || fmt.Sprintf("%x", hash.Sum(nil)) != expectedSHA256 {
		return fmt.Errorf("%s changed before import", name)
	}
	return nil
}

func prepareDeliveryRefs(ctx context.Context, selected inspectedDelivery, ref string) error {
	get := func(args ...string) (string, error) { return implementationGitOutput(ctx, selected.store, args...) }
	if _, err := get("update-ref", "--no-deref", ref, selected.candidate); err != nil {
		return err
	}
	if _, err := get("symbolic-ref", "HEAD", ref); err != nil {
		return err
	}
	refs, err := get("for-each-ref", "--format=%(objectname) %(refname) %(symref)")
	if err != nil || refs != selected.candidate+" "+ref+" \n" {
		return errors.Join(err, errors.New("delivery store must contain only the exact direct topic ref"))
	}
	head, err := get("symbolic-ref", "--no-recurse", "HEAD")
	if err != nil || head != ref+"\n" {
		return errors.Join(err, errors.New("delivery HEAD must point to the verified topic"))
	}
	return nil
}

func publishDeliveryStore(ctx context.Context, selected inspectedDelivery, ref, destination string,
	receipt *ownerAcceptanceReceipt, storage ownerAcceptanceStorage, durableCollection bool) error {
	if err := prepareDeliveryRefs(ctx, selected, ref); err != nil {
		return err
	}
	if receipt != nil {
		if err := storage.stage(ctx, selected.store, *receipt); err != nil {
			return err
		}
	}
	if durableCollection {
		if err := syncEvidence(selected.store); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := renameDeliveryStore(selected.store, destination); err != nil {
		return fmt.Errorf("install delivery repository at %s: %w", destination, err)
	}
	if durableCollection {
		if err := errors.Join(syncDirectory(filepath.Dir(destination)), ctx.Err()); err != nil {
			return fmt.Errorf("installed private collection requires reconciliation: %w", err)
		}
	}
	if receipt != nil {
		if err := errors.Join(storage.syncJobDirectory(filepath.Dir(destination)), ctx.Err()); err != nil {
			return ownerAcceptanceReconciliationError(destination, err)
		}
	}
	return nil
}
