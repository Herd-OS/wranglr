package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
)

const managedReviewCleanupFile = "review-cleanup.json"

// Written by the host wrapper only after offline clear and project container
// absence, with the same owner lock held from claim through capture.
type managedReviewCleanup struct {
	Job              string `json:"job_id"`
	Owner            string `json:"owner"`
	Daemon           string `json:"daemon"`
	Operation        string `json:"operation"`
	InvocationSHA256 string `json:"invocation_sha256"`
	ReceiptSHA256    string `json:"receipt_sha256"`
}

func managedReviewCleanupBinding(dir string, owner composeOwner, operation string) (managedReviewCleanup, error) {
	return managedReviewCleanupFor(dir, owner, operation, "review.json")
}

func managedReviewCleanupFor(dir string, owner composeOwner, operation, evidence string) (managedReviewCleanup, error) {
	invocation, err := readJobBytes(dir, "invocation.json")
	if err != nil {
		return managedReviewCleanup{}, err
	}
	receipt, err := readJobBytes(dir, evidence)
	if err != nil {
		return managedReviewCleanup{}, err
	}
	return managedReviewCleanup{
		Job: owner.Binding, Owner: owner.Name, Daemon: owner.Daemon, Operation: operation,
		InvocationSHA256: digestBytes(invocation), ReceiptSHA256: digestBytes(receipt),
	}, nil
}

func writeManagedReviewCleanup(req jobRequest, owner composeOwner, operation string) error {
	return writeManagedReviewCleanupFor(req, owner, operation, "review.json")
}

func writeManagedReviewCleanupFor(req jobRequest, owner composeOwner, operation, evidence string) error {
	proof, err := managedReviewCleanupFor(req.ArtifactDir, owner, operation, evidence)
	if err != nil {
		return err
	}
	data, err := encodeRecipeRequest(proof)
	if err != nil {
		return err
	}
	return errors.Join(writeSyncedFile(filepath.Join(req.ArtifactDir, managedReviewCleanupFile), data), syncDirectory(req.ArtifactDir))
}

func readManagedReviewOwner(evidence, id, boundary string) (composeOwner, error) {
	var owner composeOwner
	dir, err := jobEvidenceDirectory(filepath.Dir(evidence), "compose-owner")
	if err != nil {
		return owner, err
	}
	if err := checkComposeOwnerReplacement(dir); err != nil {
		return owner, err
	}
	if err := readJobJSON(dir, composeJournal, &owner); err != nil {
		return owner, err
	}
	if owner.Binding != id || owner.Name != boundary || owner.Name != composeOwnerName(evidence, owner.Nonce) ||
		owner.Nonce == "" || owner.Daemon == "" || !owner.Claims["collect"] {
		return owner, errors.New("managed review owner or validated collection claim changed")
	}
	return owner, nil
}

func checkComposeOwnerReplacement(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".owner-") {
			return errors.New("managed review owner has an unresolved record replacement")
		}
	}
	return nil
}

func readReviewRetentionOwner(dir string, owner *composeOwner) error {
	data, err := readBoundedJobFile(dir, composeJournal, true)
	if err != nil {
		return err
	}
	if err := decodeJobJSONWithKeyFold(data, owner, false, foldJSONFieldName); err != nil {
		return fmt.Errorf("invalid %s: %w", composeJournal, err)
	}
	return nil
}

// The caller holds the owner lock and has persisted the permanent fence.
func (e *composeEngine) reapReviewRetentionContainer(ctx context.Context, retainedVolumeRoot func() (string, error)) error {
	claim := &e.owner.Container
	if *claim == (composeClaim{}) {
		return nil
	}
	action, named := strings.CutPrefix(claim.Name, e.owner.Name+"-")
	if !named || !composeNonReviewAction(action) || claim.ReviewOperation != "" ||
		claim.ReviewInspectionConflict || !filepath.IsAbs(claim.ExecutableSource) {
		if err := e.markReviewUncertain(); err != nil {
			return err
		}
	}
	if claim.ID == "" {
		return errors.Join(errors.New("cannot reconcile unacknowledged container creation"), e.markReviewUncertain())
	}
	if !dockerID.MatchString(claim.ID) {
		return errors.Join(errors.New("cannot reconcile malformed acknowledged container ID"), e.markReviewUncertain())
	}
	present, err := e.registeredPresent(ctx, "container", *claim)
	if err != nil {
		return errors.Join(err, e.markReviewUncertain())
	}
	if !present {
		if !claim.RetentionIdentityVerified || e.owner.RetentionVolumeRoot == "" {
			if err := e.markReviewUncertain(); err != nil {
				return err
			}
		}
		return e.verifyRetainedContainerNameAbsence(ctx)
	}
	if claim.Name == "" {
		return errors.New("registered container ID has no acknowledged name")
	}
	r, err := e.inspectResource(ctx, "container", *claim)
	if err != nil {
		return errors.Join(err, e.markReviewUncertain())
	}
	volumeRoot, volumeErr := retainedVolumeRoot()
	if err := e.classifyRetainedContainer(r, volumeRoot); err != nil {
		return err
	}
	if !composeContainerQuiescent(r) {
		after, err := e.stopContainer(ctx, *claim)
		if err != nil {
			return errors.Join(err, e.markReviewUncertain())
		}
		if err := e.classifyRetainedContainer(after, volumeRoot); err != nil {
			return err
		}
	}
	if claim.ReviewInspectionConflict {
		return errors.Join(errors.New("managed review container inspection evidence remains unresolved"), volumeErr)
	}
	// Only a quiescent, verified non-review launch can establish identity
	// for a later absence check. Save the proof before removal can erase it.
	if !e.owner.ReviewUncertain && !claim.RetentionIdentityVerified {
		claim.RetentionIdentityVerified = true
		if err := e.save(); err != nil {
			return err
		}
	}
	if err := e.removeObservedResource(ctx, "container", *claim); err != nil {
		return err
	}
	return e.verifyRetainedContainerNameAbsence(ctx)
}

func (e *composeEngine) verifyReviewRetentionContainerAbsence(ctx context.Context) error {
	survivor, err := e.scanProjectResources(ctx, "container")
	if survivor != "" {
		err = fmt.Errorf("observed surviving %s containers after reaping", survivor)
	}
	if err != nil {
		return errors.Join(err, e.markReviewUncertain())
	}
	return nil
}

// Container uncertainty does not prevent reaping an independently verified
// detached bridge, provided the journal still records the permanent fence.
func (e *composeEngine) reapReviewRetentionBridge(ctx context.Context) error {
	if err := checkComposeOwnerReplacement(e.dir); err != nil {
		return err
	}
	var saved composeOwner
	if err := readReviewRetentionOwner(e.dir, &saved); err != nil {
		return err
	}
	if !saved.Permanent || !reflect.DeepEqual(saved, e.owner) {
		return errors.New("cannot verify the persisted owner fence and cleanup journal")
	}
	if err := e.bindDaemon(ctx); err != nil {
		return err
	}
	claim := e.owner.Network
	if claim == (composeClaim{}) {
		return nil
	}
	if claim.Name != e.owner.Name+"-network" || !dockerID.MatchString(claim.ID) {
		return errors.New("cannot verify an acknowledged owner bridge claim")
	}
	present, err := e.registeredPresent(ctx, "network", claim)
	if err != nil || !present {
		return err
	}
	bridge, err := e.inspectResource(ctx, "network", claim)
	if err != nil {
		return err
	}
	if bridge.Name != claim.Name || bridge.Containers == nil || len(bridge.Containers) != 0 {
		return errors.New("cannot verify an exact detached owner bridge")
	}
	if err := e.removeObservedResource(ctx, "network", claim); err != nil {
		return err
	}
	e.owner.Network = composeClaim{}
	return e.save()
}

func (e *composeEngine) verifyRetainedContainerNameAbsence(ctx context.Context) error {
	if name := e.owner.Container.Name; name != "" {
		present, err := e.exists(ctx, "container", name)
		if err != nil {
			return errors.Join(err, e.markReviewUncertain())
		}
		if present {
			return errors.Join(errors.New("registered container name survived without its acknowledged identity"), e.markReviewUncertain())
		}
	}
	return nil
}

func composeNonReviewAction(action string) bool {
	switch action {
	case "prepare", "turn", "collect", "check", composeReadOnlyProbe, composeReadOnlyTurn, "proof-validate", "proof-collect":
		return true
	}
	return false
}

// Ownership inspection establishes whether the container can be reaped.
// Only a recognized non-review launch can support the separate claim that
// no reviewer view was prepared by this container.
func (e *composeEngine) classifyRetainedContainer(r composeResource, volumeRoot string) error {
	claim := &e.owner.Container
	action, named := strings.CutPrefix(claim.Name, e.owner.Name+"-")
	nonReview := composeNonReviewAction(action) && claim.ReviewOperation == ""
	reviewer := composeReviewerAction(action) && e.hasActiveReviewClaim(claim.ReviewOperation)
	if named && (nonReview || reviewer) && strings.TrimPrefix(r.Name, "/") == claim.Name &&
		e.verifyContainerLaunch(r, action, true, volumeRoot) == nil && r.verifyRetentionMountConfiguration() {
		// Bind the corroborated root before stopping or removing this container.
		if !claim.ReviewInspectionConflict && e.owner.RetentionVolumeRoot == "" {
			e.owner.RetentionVolumeRoot = volumeRoot
			if err := e.save(); err != nil {
				return err
			}
		}
		if nonReview {
			return nil
		}
		return e.markReviewUncertain()
	}
	if claim.ReviewInspectionConflict {
		return nil
	}
	// Keep the stopped container's observed command, name and mounts inspectable.
	claim.ReviewInspectionConflict = true
	e.owner.ReviewUncertain = true
	return e.save()
}

func (e composeEngine) hasActiveReviewClaim(operation string) bool {
	return validManagedReviewOperation(operation) && e.owner.Claims["collect"] &&
		e.owner.Claims[operation] && !e.owner.Claims[operation+"-complete"]
}

func (r composeResource) verifyRetentionMountConfiguration() bool {
	if len(r.HostConfig.Tmpfs) != 1 || r.HostConfig.Tmpfs["/tmp"] != composeTmpfsOptions {
		return false
	}
	seen := make(map[string]bool)
	for _, mount := range r.HostConfig.Mounts {
		if seen[mount.Target] || !r.hasConfiguredMount(mount) {
			return false
		}
		seen[mount.Target] = true
	}
	for _, bind := range r.HostConfig.Binds {
		source, rest, ok := strings.Cut(bind, ":")
		target, options, _ := strings.Cut(rest, ":")
		if !ok || seen[target] || !r.hasLegacyMount(source, target, options) {
			return false
		}
		seen[target] = true
	}
	for _, mount := range r.Mounts {
		if mount.Type != "tmpfs" && !seen[mount.Destination] {
			return false
		}
	}
	return true
}

// The runtime mounts have already passed the launch layout check.
func (r composeResource) hasConfiguredMount(spec composeVolumeMount) bool {
	for _, actual := range r.Mounts {
		if actual.Destination != spec.Target || actual.Type != spec.Type || actual.RW == spec.ReadOnly {
			continue
		}
		switch spec.Type {
		case "bind":
			return spec.Source == actual.Source && spec.VolumeOptions.Subpath == ""
		case "volume":
			subpath := ""
			if spec.Target != composeWork {
				subpath = filepath.Base(spec.Target)
			}
			return spec.Source == actual.Name && spec.VolumeOptions.Subpath == subpath
		}
	}
	return false
}

func (r composeResource) hasLegacyMount(source, target, options string) bool {
	// Legacy entries cannot describe the required checkout and state subpaths.
	switch target {
	case composeGuestBinary, composeGuestAuth:
		if options != "ro" && options != "ro,rprivate" && options != "rprivate,ro" {
			return false
		}
		return r.hasConfiguredMount(composeVolumeMount{Type: "bind", Source: source, Target: target, ReadOnly: true})
	case composeWork:
		switch options {
		case "", "rw", "nocopy", "rw,nocopy", "nocopy,rw":
			return r.hasConfiguredMount(composeVolumeMount{Type: "volume", Source: source, Target: target})
		}
	}
	return false
}

func (e *composeEngine) markReviewUncertain() error {
	if e.owner.ReviewUncertain {
		return nil
	}
	e.owner.ReviewUncertain = true
	return e.save()
}

func verifyRetainedManagedReviews(evidence string, owner composeOwner) error {
	if owner.ReviewUncertain {
		return errors.New("managed review container identity or cleanup remains unresolved")
	}
	// Review preparation can only follow a durable launch claim. Without
	// one, no review artifacts or host ledger are needed to prove absence.
	run := jobExecution{EvidenceDir: evidence}
	for claim, present := range owner.Claims {
		if !strings.HasPrefix(claim, "review-") {
			continue
		}
		operation := strings.TrimSuffix(claim, "-complete")
		if !present || !owner.Claims["collect"] || !validManagedReviewOperation(operation) ||
			!owner.Claims[operation] || !owner.Claims[operation+"-complete"] {
			return fmt.Errorf("unresolved retained managed review claim %q", claim)
		}
		if claim != operation {
			continue
		}
		ordinal := 1
		if owner.Claims["validation-collect"] {
			ordinal = 2
		}
		parent, err := run.openImplementationAttempt(ordinal)
		if err != nil {
			return err
		}
		dir, err := jobEvidenceDirectory(parent, operation)
		if err != nil {
			return err
		}
		if err := verifyManagedReviewPhase(dir, owner, operation); err != nil {
			return err
		}
	}
	return nil
}

func validManagedReviewOperation(operation string) bool {
	pass, suffix, retry := strings.Cut(operation, "-retry-")
	for _, name := range reviewPasses {
		if pass == reviewOperation(name) {
			if !retry {
				return true
			}
			ordinal, err := strconv.Atoi(suffix)
			return err == nil && ordinal > 1 && operation == reviewAttemptOperation(name, ordinal)
		}
	}
	return false
}

func verifyManagedReviewCleanup(dir string, req jobRequest, receipt reviewReceipt) error {
	owner, err := readManagedReviewOwner(req.EvidenceDir, req.JobID, receipt.Context.Boundary)
	if err != nil {
		return err
	}
	return verifyManagedReviewPhase(dir, owner, reviewAttemptOperation(req.Review.Pass, req.Review.Protocol.Ordinal))
}

func verifyManagedReviewPhase(dir string, owner composeOwner, operation string) error {
	want, err := managedReviewCleanupBinding(dir, owner, operation)
	if err != nil {
		return errors.Join(err, errors.New("managed review lacks the exact completed phase and cleanup proof"))
	}
	return checkManagedReviewPhase(dir, owner, operation, want)
}

func checkManagedReviewPhase(dir string, owner composeOwner, operation string, want managedReviewCleanup) error {
	var saved managedReviewCleanup
	if err := readImplementationJSON(dir, managedReviewCleanupFile, &saved); err != nil {
		return err
	}
	if saved != want || !owner.Claims[operation] || !owner.Claims[operation+"-complete"] {
		return errors.New("managed review lacks the exact completed phase and cleanup proof")
	}
	return nil
}

func checkManagedReviewClaims(parent string, owner composeOwner, entries []reviewEntry) error {
	allowed := make(map[string]bool)
	for _, entry := range entries {
		name := entry.operation()
		launched, complete := owner.Claims[name], owner.Claims[name+"-complete"]
		switch {
		case entry.record.Elapsed != nil:
			if !launched || !complete {
				return fmt.Errorf("missing launch or cleanup claim for %s", name)
			}
		case entry.record.RefusalSHA256 != "":
			if !launched || complete {
				return fmt.Errorf("contradictory claims for failed %s", name)
			}
		case complete:
			// A controller can stop after exchange completion and before its
			// verdict. Verify the phase without classifying the pending report.
			if err := verifyManagedReviewPhase(filepath.Join(parent, name), owner, name); err != nil {
				return err
			}
		}
		allowed[name], allowed[name+"-complete"] = true, true
	}
	for name, claimed := range owner.Claims {
		if strings.HasPrefix(name, "review-") && (!allowed[name] || !claimed) {
			return fmt.Errorf("unexpected managed review claim %q", name)
		}
	}
	return nil
}

func (e *composeEngine) claimManagedReview(ctx context.Context, req jobRequest) error {
	dir := filepath.Dir(req.EvidenceDir)
	var record jobExecution
	if err := readJobJSON(dir, jobRecordFile, &record); err != nil {
		return err
	}
	if !record.managedDirectReview() || record.Stage != "review" || record.JobID != req.JobID ||
		record.EvidenceDir != req.EvidenceDir || record.Binding != req.jobBinding {
		return errors.New("managed review has no matching active host record")
	}
	if err := record.checkImplementationLedger(); err != nil {
		return err
	}
	if err := errors.Join(checkRecordTemps(dir), requireAbsent(dir, jobCleanupFile)); err != nil {
		return err
	}
	verify, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	approved, _, err := record.recordedImplementationInputs(dir, boundedInputs(verify))
	if err != nil {
		return err
	}
	ordinal := len(record.Implementation.Attempts)
	if req.Attempt != ordinal || e.owner.Claims["validation-collect"] != (ordinal == 2) || e.owner.Claims["validation-turn"] != (ordinal == 2) {
		return errors.New("review attempt differs from final managed writer")
	}
	if ordinal == 2 {
		if err := record.validateFailedCandidate(verify, approved); err != nil {
			return err
		}
	}
	a := record.Implementation.Attempts[ordinal-1]
	if a.ReviewVersion != managedReviewVersion ||
		record.Implementation.Prepared == nil || record.Implementation.Prepared.Context.Boundary != e.owner.Name ||
		e.owner.Permanent || e.owner.Container != (composeClaim{}) || e.owner.Volume.Name == "" {
		return errors.New("managed review does not match the owned writer attempt")
	}
	entries := reviewRecords(a.Reviews)
	if len(entries) == 0 {
		return errors.New("managed review has no durable intent")
	}
	current := entries[len(entries)-1]
	name := current.operation()
	if current.record.Elapsed != nil || current.record.RefusalSHA256 != "" || current.protocol() != req.Review.Protocol ||
		req.ArtifactDir != filepath.Join(record.implementationAttemptDir(ordinal), name) ||
		e.owner.Claims[name] || e.owner.Claims[name+"-complete"] {
		return errors.New("managed review does not match a fresh reserved intent")
	}
	owner, err := readManagedReviewOwner(req.EvidenceDir, req.JobID, e.owner.Name)
	if err != nil || !reflect.DeepEqual(owner, e.owner) {
		return errors.Join(err, errors.New("managed review owner changed during launch qualification"))
	}
	if err := record.checkReviewOrphans(); err != nil {
		return err
	}
	if err := e.verifyNoProjectResources(ctx, "container"); err != nil {
		return err
	}
	parent, err := record.openImplementationAttempt(ordinal)
	if err != nil {
		return err
	}
	capture, err := jobEvidenceDirectory(parent, name)
	if err != nil {
		return err
	}
	collect, err := jobEvidenceDirectory(parent, "collect")
	if err != nil {
		return err
	}
	collection, err := readCollectionReceipt(collect)
	if err != nil {
		return err
	}
	if err := record.verifyReviewInputs(verify, ordinal, collection); err != nil {
		return err
	}
	if err := record.verifyImplementationAttempt(verify, ordinal, "", true, approved.Repair); err != nil {
		return err
	}
	previous := record.implementationRequest(ordinal).Implementation.Head
	err = inspectImplementationBundle(verify, req.EvidenceDir, collect, approved, previous, collection.Candidate, func(store, mode string) error {
		if err := record.verifyReviewRecords(verify, store, mode, parent, ordinal, collection, entries[:len(entries)-1], record.reviewIdentities(), approved.Repair); err != nil {
			return err
		}
		expected, err := record.reviewRequest(verify, ordinal, current.index, current.record.Seconds, mode, collection, approved.Repair, current.protocol())
		if err != nil {
			return err
		}
		expected.ArtifactDir, expected.Schema = capture, filepath.Join(capture, "result.schema.json")
		var saved jobRequest
		if err := readImplementationJSON(capture, "invocation.json", &saved); err != nil {
			return err
		}
		if current.record.Identity != expected.Review.reviewIdentity || !reflect.DeepEqual(req, expected) || !reflect.DeepEqual(saved, expected) {
			return errors.New("managed review launch request differs from the sealed host intent")
		}
		for _, name := range []string{"review.json", "result.json", "blocked.json", managedReviewCleanupFile} {
			if err := requireAbsent(capture, name); err != nil {
				return err
			}
		}
		return syncImplementationInventory(capture, "turn", req, false)
	})
	if err != nil {
		return err
	}
	if err := e.claim(name); err != nil {
		return err
	}
	e.reviewOperation = name
	return nil
}
