package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"runtime"
	"syscall"
)

// The Lead identifies all passes, including those without a selected finding.
// The host adds the verified bundles, receipts and usage to the reservation.
type preDraftBinding struct {
	Handoff string            `json:"handoff_sha256"`
	Reviews map[string]string `json:"reviews"`
}

type preDraftDecision struct {
	localContinuationDecision
	preDraftBinding
}

func (d *preDraftDecision) UnmarshalJSON(data []byte) error {
	type wire preDraftDecision
	return decodeExactTriage(data, (*wire)(d))
}

const preDraftCollectionPin = "managed-pre-draft-collection.json"
const missingPrivateReceiptReason = "missing_check_receipt"

// Only a missing required check artifact from terminal replay permits using the
// previously pinned closure. Changed evidence still needs reconciliation.
func missingPrivateCheckArtifact(ctx context.Context, p approvedPlan, r continuationReservation, replayErr error) bool {
	var missing *missingRequiredCheckArtifact
	if !p.RepairProof.PreDraft || len(p.RequiredChecks) == 0 || r.Closed == nil || r.Local.Candidate == nil ||
		r.Claim != handoffDigest(p) || r.Closed.HandoffSHA256 != r.Claim ||
		r.Closed.TerminalSHA256 != r.Local.Candidate.Terminal || r.Closed.Boundary != "removed" ||
		r.Closed.Outcome != "reviews_complete_no_findings" ||
		!errors.As(replayErr, &missing) {
		return false
	}
	dir := p.directory()
	raw, err := readBoundedJobFile(dir, jobRecordFile, true)
	var record jobExecution
	if err != nil || digestBytes(raw) != r.Local.Candidate.Execution || decodeJobJSON(raw, &record) != nil {
		return false
	}
	if record.Implementation == nil || len(record.Implementation.Attempts) != 1 ||
		record.Implementation.Attempts[0].Candidate != r.Closed.Revision ||
		record.Implementation.Attempts[0].Validation != "passed" {
		return false
	}
	cleanup, err := record.readCleanup(dir)
	if err != nil || cleanup == nil || !cleanup.Confirmed {
		return false
	}
	raw, err = readBoundedJobFile(dir, jobCleanupFile, true)
	if err != nil || digestBytes(raw) != r.Local.Candidate.Cleanup {
		return false
	}
	attempt, err := record.openImplementationAttempt(1)
	if err != nil {
		return false
	}
	collect, err := jobEvidenceDirectory(attempt, "collect")
	if err != nil || collect != missing.dir || requireAbsent(collect, missing.name) != nil {
		return false
	}
	root, err := os.OpenRoot(collect)
	if err != nil {
		return false
	}
	defer root.Close()
	bundle, err := implementationFile(ctx, root, "candidate.bundle")
	if err != nil || bundle.SHA256 != r.Local.Candidate.CandidateBundle {
		return false
	}
	if missing.name == "collected.json" {
		return true
	}
	raw, err = readBoundedJobFile(collect, "collected.json", true)
	return err == nil && digestBytes(raw) == r.Local.Candidate.Collection
}

func unusedPrivateSlot(dir string) error {
	return errors.Join(requireAbsent(dir, continuationFile), requireAbsent(dir, preDraftCollectionPin), requireAbsent(dir, localReservationPin),
		requireAbsent(dir, localPreparedPin), requireAbsent(dir, localClaimPin),
		requireAbsent(dir, localClosurePin), requireAbsent(dir, localInspectionPin))
}

func (b preDraftBinding) verify(dir string, p approvedPlan, d localContinuationDecision, out jobOutcome, book cookbook) error {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" || book.Config.Version != jobAgreement ||
		!p.hasPreDraftGrant() || p.JobID != d.OriginalJob || b.Handoff != handoffDigest(p) ||
		d.ValidationRepairs != "" || out.Validation != "passed" || out.LastAttempt != 1 || len(b.Reviews) != len(reviewPasses) {
		return errors.New("private pre-draft repair requires the original draft choice, first candidate and complete verified review set")
	}
	for _, r := range out.Reviews {
		if b.Reviews[r.Pass] != r.EvidenceSHA256 {
			return errors.New("private pre-draft review binding changed")
		}
	}
	return errors.Join(modernDraftGrant(dir, p, draftInitialPush, draftCreate), checkLocalDraftTemps(dir),
		checkContinuationTemps(dir), checkRoundEventPins(dir, nil), requireAbsent(dir, repairRecordFile),
		requireAbsent(dir, publicationFile), requireAbsent(dir, publicationBlockerFile),
		requireAbsent(dir, managedDraftStopSummaryFile), requireAbsent(dir, filepath.Join(jobAttemptDir, jobPreservationDir)))
}

type preDraftResult struct {
	Child    string              `json:"child_job"`
	Terminal jobOutcome          `json:"terminal"`
	Closure  continuationClosure `json:"closure"`
}

func (c cli) repairBeforeDraft(id string, run func(context.Context, string, string, string) (jobOutcome, error)) int {
	var d preDraftDecision
	if err := decodePlanningInput(c.in, &d); err != nil {
		return c.report(err)
	}
	if id != d.OriginalJob {
		return c.report(errors.New("repair decision differs from original job"))
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	prepared, err := preparePrivateContinuation(ctx, d.localContinuationDecision, &d.preDraftBinding)
	if err != nil {
		return c.report(err)
	}
	result, err := runPrivateRepair(ctx, prepared, run)
	if err != nil {
		return c.report(fmt.Errorf("private repair stopped, inspect job status and reconcile the retained claim before owner disposition: %w", err))
	}
	return c.planResult(result, nil)
}

func runPrivateRepair(ctx context.Context, prepared preparedPlan, run func(context.Context, string, string, string) (jobOutcome, error)) (preDraftResult, error) {
	result := preDraftResult{Child: prepared.JobID}
	if err := sealPrivateRepair(prepared.JobID); err != nil {
		return result, err
	}
	// The ordinary implementation path claims the slot under the original
	// lock before staging the writer. Even a failed run may have a terminal.
	out, runErr := run(ctx, "run", prepared.JobID, "--implement")
	result.Terminal = out
	closure, err := closeContinuation(ctx, prepared.JobID)
	result.Closure = closure
	return result, errors.Join(runErr, err)
}

func sealPrivateRepair(id string) error {
	p, release, err := loadPlan(id)
	if err != nil {
		return err
	}
	defer release()
	if !p.isLocalReviewRepair() || !p.RepairProof.PreDraft {
		return errors.New("expected a private pre-draft child")
	}
	review, err := p.review()
	if err != nil {
		return err
	}
	_, err = p.seal(planningApproval{Binding: review.Binding, Decision: p.RepairProof.Decision, Consumption: p.RepairProof.Carried})
	return err
}

// The existing patch digests cover every commit. Bind the Lead's net review
// and the additional acceptance decision to the same immutable head too.
type preDraftAcceptance struct {
	Net               string            `json:"net_sha256"`
	Downstream        string            `json:"downstream_impact"`
	DownstreamBlocker string            `json:"downstream_blocker,omitempty"`
	Required          []string          `json:"required_additional_checks"`
	Additional        []acceptanceCheck `json:"additional_checks"`
}

type preDraftAcceptanceStop string

func (s preDraftAcceptanceStop) Error() string { return string(s) }

type acceptanceCheck struct {
	Name     string `json:"name"`
	Revision string `json:"revision"`
	Passed   bool   `json:"passed"`
	Evidence string `json:"evidence_sha256"`
}

func preDraftNet(ctx context.Context, store, base, candidate string) (string, error) {
	h := sha256.New()
	limit := &diffLimit{Writer: h, remaining: implementationByteLimit}
	err := boundedImplementationGit(ctx, store, limit, "diff", "--binary", "--no-ext-diff", "--no-textconv", "--no-color", base, candidate, "--")
	return fmt.Sprintf("%x", h.Sum(nil)), err
}

func (a *preDraftAcceptance) verify(ctx context.Context, p approvedPlan, imported inspectedDelivery) (string, error) {
	if a == nil {
		return "acceptance_check", nil
	}
	if a.DownstreamBlocker != "" && !nonblank(a.DownstreamBlocker) {
		return "", errors.New("invalid downstream acceptance evidence")
	}
	completeDecision := a.Required != nil
	required := make(map[string]bool, len(a.Required))
	for _, name := range a.Required {
		if !nonblank(name) {
			completeDecision = false
			continue
		}
		if required[name] {
			return "", errors.New("required acceptance checks must have distinct names")
		}
		required[name] = true
	}
	hasNet := nonblank(a.Net)
	missing := !completeDecision || a.Additional == nil || !hasNet || !nonblank(a.Downstream)
	// The import replay verifies the frozen runner and ordered checks, including
	// the approved command, exact candidate, exit and retained streams. Only
	// receipts from that replay can satisfy an acceptance requirement.
	collection := imported.collection
	passing := make(map[string]bool, len(collection.Checks))
	if imported.validation != "passed" || collection.Candidate != imported.candidate ||
		len(collection.Checks) != len(p.RequiredChecks) || len(collection.rawReceipt) == 0 {
		return "", errors.New("corrected candidate lacks its verified ordered check receipt")
	}
	for i, check := range collection.Checks {
		if check.Name != p.RequiredChecks[i] || check.Revision != imported.candidate {
			return "", errors.New("ordered check receipt differs from the approved checks or corrected head")
		}
		passing[check.Name] = true
	}
	digest := digestBytes(collection.rawReceipt)
	seen := make(map[string]bool, len(a.Additional))
	for _, check := range a.Additional {
		hasName, hasRevision, hasDigest := nonblank(check.Name), nonblank(check.Revision), nonblank(check.Evidence)
		// Verify each supplied claim even when another field is missing.
		if hasName && (seen[check.Name] || completeDecision && !required[check.Name]) ||
			hasRevision && check.Revision != imported.candidate ||
			hasDigest && (check.Evidence != digest || hasName && !passing[check.Name]) {
			return "", errors.New("acceptance check differs from the required decision or verified corrected-head receipt")
		}
		if hasName {
			seen[check.Name] = true
		}
		if !hasName || !hasRevision || !hasDigest || !check.Passed {
			missing = true
			continue
		}
		delete(required, check.Name)
	}
	if hasNet {
		net, err := preDraftNet(ctx, imported.store, p.BaseID, imported.candidate)
		if err != nil || net != a.Net {
			return "", errors.Join(err, errors.New("pre-draft acceptance differs from the outgoing net changes"))
		}
	}
	if missing || len(required) != 0 {
		return "acceptance_check", nil
	}
	if a.DownstreamBlocker != "" {
		return "downstream_blocker", nil
	}
	return "", nil
}

// A torn reservation must fence every other collection and publication mode,
// including an attempt to substitute a nonblocking disposition.
func preDraftPending(dir string, p approvedPlan) (bool, error) {
	if !p.hasPreDraftGrant() {
		return false, requireAbsent(dir, continuationFile)
	}
	if err := errors.Join(checkContinuationTemps(dir), checkRoundEventPins(dir, nil), checkLocalDraftTemps(dir),
		requireAbsent(dir, publicationFile), requireAbsent(dir, publicationBlockerFile), requireAbsent(dir, managedDraftStopSummaryFile)); err != nil {
		return false, err
	}
	return unusedPrivateSlot(dir) != nil, nil
}

// Called with the original job locked. Re-import from the same verified bytes
// for collection and publication. A private Git store alone is never evidence
// of the Lead's decision.
func replayPrivateRepair(ctx context.Context, dir string, original approvedPlan, install bool) (jobOutcome, continuationCollection, error) {
	var out jobOutcome
	var receipt continuationCollection
	r, err := readOneOffContinuation(dir)
	if err != nil {
		return out, receipt, err
	}
	if r.Local == nil || r.Local.PreDraft == nil || r.Decision.OriginalJob != original.JobID ||
		r.OriginalHandoff != handoffDigest(original) || r.Closed == nil || r.Local.Candidate == nil ||
		r.Local.Inspection == nil || r.Local.Inspection.Decision != roundAccept {
		return out, receipt, errors.New("private repair slot spent without acceptance, inspect the retained evidence for owner disposition")
	}
	childDir, release, err := lockJob(r.Job)
	if err != nil {
		return out, receipt, err
	}
	defer release()
	p, err := readSealedJob(childDir)
	if err != nil {
		return out, receipt, err
	}
	if !p.isLocalReviewRepair() || !p.RepairProof.PreDraft || p.Repair.OriginalJob != original.JobID || r.Claim != handoffDigest(p) {
		return out, receipt, errors.New("private repair does not match claimed handoff")
	}
	pinned, err := p.readOneOffClaim(dir)
	if err != nil || !reflect.DeepEqual(pinned, r) {
		return out, receipt, errors.Join(err, errors.New("private repair reservation changed"))
	}
	if err := errors.Join(checkContinuationTemps(childDir), requireAbsent(childDir, "delivery.git"), p.verifyLocalOriginBinding(ctx, dir, r)); err != nil {
		return out, receipt, err
	}
	ctx, err = pinDeliveryGit(ctx)
	if err != nil {
		return out, receipt, err
	}
	_, _, err = localClosure(ctx, p, r, func(terminal jobOutcome, imported inspectedDelivery) error {
		out = terminal
		if err := verifyLocalInspection(ctx, p, r, out, imported, *r.Local.Inspection); err != nil {
			return err
		}
		store := imported.store
		destination := filepath.Join(dir, "delivery.git")
		result := deliveryResult{JobID: original.JobID, DeliveryGitDir: destination, TopicRef: original.branchRef(), BaseID: original.BaseID,
			SpecCommit: original.CommitID, SpecPath: original.SpecPath, SpecSHA256: original.Approval.Binding.SHA256,
			Candidate: out.Candidate, Validation: out.Validation, Outcome: out.Outcome, EvidenceDir: out.EvidenceDir,
			CollectionDir: filepath.Join(out.EvidenceDir, "implementation-1", "collect")}
		if !install {
			store = destination
		}
		identity, err := continuationStoreIdentity(store, destination)
		if err != nil {
			return err
		}
		receipt = continuationCollection{Mode: "pre-draft", Result: result, StoreIdentity: identity, RepairSHA256: continuationDigest(r)}
		if install {
			if err := requireAbsent(dir, preDraftCollectionPin); err != nil {
				return fmt.Errorf("reconcile prior private installation: %w", err)
			}
			if err := replaceJSON(store, continuationCollectionFile, ".continuation-collection-", receipt, true); err != nil {
				return err
			}
			// Pin the exact staged receipt outside the store before installation.
			// A torn rename or later store substitution cannot authorize a push.
			if err := replaceJSON(dir, preDraftCollectionPin, ".continuation-", continuationDigest(receipt), true); err != nil {
				return err
			}
			selected := inspectedDelivery{candidate: out.Candidate, collectionDir: result.CollectionDir, bundleSHA256: r.Local.Candidate.CandidateBundle, store: store, validation: out.Validation}
			return publishDeliveryStore(ctx, selected, result.TopicRef, destination, nil, hostOwnerAcceptanceStorage, true)
		}
		if err := errors.Join(verifyLocalPin(dir, preDraftCollectionPin, continuationDigest(receipt), true),
			checkContinuationTemps(store), requireAbsent(store, ownerAcceptanceReceiptFile), requireAbsent(store, nonblockingCollectionPinFile)); err != nil {
			return err
		}
		raw, err := readBoundedJobFile(store, continuationCollectionFile, true)
		if err != nil {
			return err
		}
		var saved continuationCollection
		if err := decodeJobJSONWithKeys(raw, &saved, true); err != nil || saved != receipt {
			return errors.Join(err, errors.New("collection differs from accepted private repair and installed store"))
		}
		return nil
	})
	return out, receipt, err
}
