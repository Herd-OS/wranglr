package main

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
)

// Replay the immutable opening pair at B. Later effects have their own
// accepted base and may use a different, independently collected store.
func (d ciDelivery) verifyPublication(ctx context.Context, dir string, p approvedPlan, j publicationJournal, route string, confirmation publicationDisposition, remote baseReader) error {
	opening := publicationJournal{Effects: j.Effects[:2]}
	first := opening.Effects[0].Intent
	_, pr, _, err := opening.matchOpening(p, d.Destination, d.Decision, first.New, "")
	if err != nil || pr != d.PR || first.Finalization != nil || opening.Effects[1].Intent.Finalization != nil {
		return errors.New("publication differs from original draft")
	}
	selected, err := selectedPlan(p)
	if err != nil {
		return err
	}
	store := filepath.Join(selected.executionDir(), "delivery.git")
	out, err := verifiedRepairUsage(ctx, selected.executionDir(), selected.JobID)
	if err != nil || out.Candidate != first.New || out.BoundaryState != "removed" || (out.Outcome != "reviews_complete_no_findings" && out.Outcome != resolutionDone && out.Outcome != ownerFindingsOutcome) {
		return errors.Join(err, errors.New("unverified original published candidate"))
	}
	if selected.Setup.hasBoundManagedRunner() {
		receipt, _, err := verifyCollectionReceipt(selected.executionDir(), selected, out, true)
		if err != nil || receipt.StoreIdentity != first.StoreIdentity {
			return errors.Join(err, errors.New("unverified original collection"))
		}
		if selected.hasPreDraftGrant() && out.Outcome == ownerFindingsOutcome && receipt.Nonblocking == nil {
			return errors.New("unverified original finding disposition")
		}
		if receipt.Nonblocking != nil {
			if err := receipt.replayNonblocking(ctx, selected.executionDir(), selected, out); err != nil {
				return err
			}
		}
	}
	entry, err := implementationGitOutput(ctx, p.Checkout, "ls-tree", "-z", p.CommitID, "--", p.SpecPath)
	if err != nil || entry != first.SpecEntry {
		return errors.New("publication differs from approved spec entry")
	}
	if err := verifyCIPush(ctx, store, first); err != nil {
		return err
	}

	last := j.Effects[1]
	created := last.Disposition.After
	body := created.BodySHA256
	// Only the first ordinary cleanup and its optional description edit
	// may carry the opening base forward without a linked assignment.
	cleanup := j.Effects[2].Intent
	ordinary := route == "draft" && p.DraftIntent != nil && cleanup.Kind == "push" && cleanup.Continuation == nil &&
		(len(j.Effects) == 3 || len(j.Effects) == 4 && j.Effects[3].Intent.Kind == "edit")
	if !ordinary && (len(j.Live) != 0 || j.LiveTip != "") {
		return errors.New("unexpected ordinary base checkpoints")
	}
	var record repairRecord
	var linked int
	for n, e := range j.Effects[2:] {
		i, result := e.Intent, e.Disposition
		if result == nil || i.BindCleanupRead || result.AdmittedCleanupBase != "" || result.CleanupReadSHA256 != "" {
			return errors.New("missing or contradictory publication disposition")
		}
		beforeBase, afterBase := i.Base, i.Base
		if ordinary {
			beforeBase, afterBase = i.Before.Refs.GitBase, result.After.Refs.GitBase
		} else if i.Before.Proof != nil || result.After.Proof != nil {
			return errors.New("unexpected publication base proof")
		}
		if result.Outcome != "confirmed" || result.Reason != "" || result.IntentSHA256 != continuationDigest(i) ||
			i.JobID != first.JobID || i.HandoffSHA256 != first.HandoffSHA256 || i.Decision != first.Decision || i.DraftReviewSHA256 != first.DraftReviewSHA256 ||
			i.Destination != first.Destination || i.SpecCommit != first.SpecCommit || i.SpecPath != first.SpecPath ||
			i.Finalization != nil || !revisionPattern.MatchString(i.Old) || !revisionPattern.MatchString(i.Base) || !revisionPattern.MatchString(i.New) ||
			i.Before.Refs.checkOpenPR(d.PR, d.Destination, beforeBase, i.Old, i.Before.Refs.IsDraft) != nil ||
			result.After.Refs.checkOpenPR(d.PR, d.Destination, afterBase, i.New, i.Before.Refs.IsDraft) != nil || result.After.Refs.DefaultRef != i.Before.Refs.DefaultRef {
			return errors.New("unverified publication update")
		}
		linkedPush := i.Kind == "push" && i.Continuation != nil && i.Continuation.NewCollection.StoreIdentity == ""
		if !linkedPush && (i.Old != last.Intent.New || i.SpecSHA256 != last.Intent.SpecSHA256 || i.SpecEntry != last.Intent.SpecEntry) {
			return errors.New("unassigned topic or appendix change")
		}
		if !i.Before.matchesPublishedMetadata(created, body) {
			return errors.New("publication metadata differs from the previous observation")
		}
		if i.Kind == "edit" {
			// observationGrant verified the original unrestricted draft choice
			// and its exact decision evidence when a response was retained.
			// Neither a branch-only grant nor a stop summary covers this edit.
			if p.DraftIntent == nil || !exactDraftSelection(p.Approval.DraftOwnerResponse, p.DraftIntent.Repository) ||
				i.Base != last.Intent.Base || !i.Before.Refs.IsDraft ||
				last.Intent.Kind != "push" || !e.confirmedBodyEdit(last, body, ordinary) {
				return errors.New("unverified publication body edit")
			}
			body = result.After.BodySHA256
			continue
		}
		created.AppendixSHA256 = i.SpecSHA256
		if !result.After.matchesPublishedMetadata(created, body) {
			return errors.New("push changed the published metadata")
		}
		// Managed reviewed pushes retain the original store in the outer
		// intent and bind the selected child store in the collection receipt.
		if c := i.Continuation; c != nil && c.NewCollection.StoreIdentity != "" {
			if n != 0 || i.Kind != "push" || i.Base != p.BaseID || i.StoreIdentity != first.StoreIdentity || i.Outgoing != nil || e.verify() != nil {
				return errors.New("invalid reviewed continuation push")
			}
			selected, out, err = verifiedCIContinuation(ctx, dir, selected, opening, out, e)
			if err != nil {
				return err
			}
			store = filepath.Join(selected.executionDir(), "delivery.git")
			last = e
			continue
		}
		if i.Kind != "push" || i.Create != nil || i.New == i.Old || result.After.AppendixSHA256 != i.SpecSHA256 {
			return errors.New("missing confirmed push and appendix")
		}
		if i.Continuation != nil {
			if linked == 0 {
				raw, readErr := readBoundedJobFile(dir, repairRecordFile, true)
				if readErr != nil || decodeJobJSONWithKeys(raw, &record, true) != nil || record.check(p) != nil || record.Repository != d.Destination.Repository || record.Publication != d.Decision || (continuationDraft{record.RepositoryID, record.PRNumber, record.PRID, record.PRURL}) != d.PR {
					return errors.New("follow-up is not bound to the recorded PR")
				}
				if _, err := record.verifySpending(ctx, dir, p); err != nil {
					return err
				}
			}
			// The sealed intent digest includes all preceding closures, including
			// reconciled reservations that never produced a publication effect.
			for linked < len(record.Attempts) && record.Attempts[linked].Job != i.Continuation.NewJob {
				linked++
			}
			if linked >= len(record.Attempts) || record.Attempts[linked].Category != "follow_up" && !last.Disposition.After.Refs.IsDraft {
				return errors.New("missing linked publication assignment")
			}
			a := record.Attempts[linked]
			stateChanged := i.Before.Refs.IsDraft != last.Disposition.After.Refs.IsDraft
			if !a.matchesCIState(dir, i.Before.Refs, stateChanged) {
				return errors.New("missing recorded owner approval for changed PR state")
			}
			selected, out, err = verifiedCILinkedPush(ctx, p, record, linked, i)
			if err != nil {
				return err
			}
			linked++
			store = filepath.Join(selected.executionDir(), "delivery.git")
			if _, err := implementationGitOutput(ctx, store, "merge-base", "--is-ancestor", last.Intent.New, i.Old); err != nil {
				return errors.New("assigned head does not descend from the previous published tip")
			}
			if _, err := implementationGitOutput(ctx, store, "merge-base", "--is-ancestor", last.Intent.Base, i.Base); err != nil {
				return errors.New("accepted base does not descend from the previous base")
			}
		} else if i.Base != last.Intent.Base || !i.Before.Refs.IsDraft || !last.Disposition.After.Refs.IsDraft {
			return errors.New("unapproved base or draft state change")
		}
		if err := verifyCIPush(ctx, store, i); err != nil {
			return err
		}
		if err := verifyCICleanup(ctx, selected, store, out.Candidate, e); err != nil {
			return err
		}
		last = e
	}
	if !selected.isContinuation() && requireAbsent(dir, continuationFile) != nil {
		return errors.New("unmatched continuation history")
	}
	if linked == 0 && requireAbsent(dir, repairRecordFile) != nil {
		return errors.New("unmatched repair history")
	}
	i := last.Intent
	if i.New == out.Candidate {
		return errors.New("missing final appendix deletion")
	}
	if i.Kind != "push" || last.Disposition.After.AppendixSHA256 != i.SpecSHA256 || continuationDigest(last.Disposition) != continuationDigest(confirmation) || i.New != d.Head || !ordinary && i.Base != d.Base || i.Before.Refs.IsDraft != *d.Draft || store != d.Store || linked != len(record.Attempts) {
		return errors.New("confirmation differs from the final recorded push")
	}
	follow := linked > 0 && record.Attempts[linked-1].Category == "follow_up"
	if follow && (route != "follow-up" || i.Continuation == nil) || !follow && (route != "draft" || !*d.Draft) {
		return errors.New("unexpected final delivery route")
	}
	if ordinary {
		if err := d.verifyOrdinaryBases(ctx, j, remote); err != nil {
			return err
		}
	}
	return d.checkLocalTopic(ctx)
}

// The confirmation always identifies the cleanup push. Replay subsequent
// observations without replacing any part of that receipt or the tested base.
func (d ciDelivery) verifyOrdinaryBases(ctx context.Context, j publicationJournal, remote baseReader) error {
	push := j.Effects[2]
	created := j.Effects[1].Disposition.After
	previous := d.Original
	var proofs []publicationBaseProof
	check := func(i publicationIntent, o publicationObservation, stage string) error {
		if i.Base != d.Original || o.Refs.DefaultRef != created.Refs.DefaultRef {
			return errors.New("ordinary publication base or default branch changed")
		}
		if err := i.checkBaseProof(o, previous, stage); err != nil {
			return err
		}
		if o.Proof != nil {
			proofs = append(proofs, *o.Proof)
		}
		previous = o.Refs.GitBase
		return nil
	}
	for n, stage := range []string{"push", "create", "cleanup"} {
		e := j.Effects[n]
		if err := check(e.Intent, e.Intent.Before, stage+"-before"); err != nil {
			return err
		}
		if err := check(e.Intent, e.Disposition.After, stage+"-after"); err != nil {
			return err
		}
	}
	if push.Intent.Before.Refs.GitBase != d.Original || push.Disposition.After.Refs.GitBase != d.Original {
		parent, err := implementationGitOutput(ctx, d.Store, "rev-parse", "--verify", d.Head+"^")
		if err != nil || parent != push.Intent.Old+"\n" {
			return errors.New("forward cleanup requires a direct child of the reviewed candidate")
		}
	}

	binding := continuationDigest(push.Disposition)
	live := j.Live
	replayLive := func(body string) error {
		for len(live) > 0 && live[0].Observation.BodySHA256 == body {
			entry := live[0]
			o := entry.Observation
			if entry.Binding != liveBinding(binding, o) || o.Refs.GitBase == previous ||
				o.Refs.checkOpenPR(d.PR, d.Destination, o.Refs.GitBase, d.Head, true) != nil ||
				!o.matchesPublishedMetadata(created, body) || o.AppendixSHA256 != push.Intent.SpecSHA256 {
				return errors.New("invalid ordinary live checkpoint")
			}
			if err := check(push.Intent, o, "live"); err != nil {
				return err
			}
			binding = entry.Binding
			live = live[1:]
		}
		return nil
	}
	if err := replayLive(created.BodySHA256); err != nil {
		return err
	}
	if len(j.Effects) == 4 {
		edit := j.Effects[3]
		if err := check(edit.Intent, edit.Intent.Before, "edit-before"); err != nil {
			return err
		}
		if err := check(edit.Intent, edit.Disposition.After, "edit-after"); err != nil {
			return err
		}
		if len(live) > 0 {
			// Bind the preceding chain and the confirmed edit, including its
			// intent digest and exact after-base. The edit alone is not a live tip.
			binding = continuationDigest([]any{binding, edit.Disposition})
			if err := replayLive(edit.Disposition.After.BodySHA256); err != nil {
				return err
			}
		}
	}
	if len(live) != 0 || len(j.Live) == 0 && j.LiveTip != "" || len(j.Live) != 0 && j.LiveTip != binding {
		return errors.New("ordinary checkpoint chain differs from its tip")
	}
	if previous != d.Base {
		return errors.New("CI base differs from the latest verified observation")
	}
	if len(proofs) == 0 {
		return nil
	}
	// Acquire only the pinned final base, whose history must contain every
	// predecessor. Merge probes write exclusively to the private scratch store.
	return withBaseObjects(ctx, planningGit{dir: d.Store, bare: true}, remote, d.Destination, previous, func(dir string) error {
		for _, proof := range proofs {
			from := proof.Previous
			if proof.ResponseTree != "" {
				tree, err := cleanForwardBase(ctx, dir, d.Original, from, proof.Response, proof.Tip)
				if err != nil || tree != proof.ResponseTree {
					return errors.New("invalid creation response merge")
				}
				from = proof.Response
			}
			tree, err := cleanForwardBase(ctx, dir, d.Original, from, proof.Observed, proof.Tip)
			if err != nil || tree != proof.Tree {
				return errors.New("invalid ordinary forward merge")
			}
		}
		return nil
	})
}

// Numbered-PR reads may report refs alone. Any additional observations
// must agree with the creation and subsequent confirmed body edits.
func (o publicationObservation) matchesPublishedMetadata(created publicationObservation, body string) bool {
	return (o.MatchingPRs == nil || *o.MatchingPRs == 1) && (o.Title == "" || o.Title == created.Title) &&
		(o.Creator == "" || o.Creator == created.Creator) && (o.Created.IsZero() || o.Created.Equal(created.Created)) &&
		(o.AppendixSHA256 == "" || o.AppendixSHA256 == created.AppendixSHA256) && (o.BodySHA256 == "" || o.BodySHA256 == body)
}

func (e publicationEffect) confirmedBodyEdit(push publicationEffect, body string, ordinary bool) bool {
	i, after := e.Intent, e.Disposition.After
	refs := push.Disposition.After.Refs
	if ordinary {
		// Base transitions are checked separately against the proof chain.
		refs.Base, refs.GitBase = i.Before.Refs.Base, i.Before.Refs.GitBase
	}
	if i.New != i.Old || i.StoreIdentity != push.Intent.StoreIdentity || i.Before.Refs != refs || i.Before.AppendixSHA256 != i.SpecSHA256 ||
		i.Outgoing != nil || i.Continuation != nil || e.Final != "" || i.Create == nil || *i.Create != (draftCreation{BodySHA256: after.BodySHA256}) ||
		!proposalDigest.MatchString(after.BodySHA256) || after.BodySHA256 == body || i.Before.BodySHA256 != body {
		return false
	}
	want := i.Before
	want.BodySHA256 = after.BodySHA256
	if ordinary {
		want.Refs.Base, want.Refs.GitBase, want.Proof = after.Refs.Base, after.Refs.GitBase, after.Proof
	}
	return continuationDigest(want) == continuationDigest(after)
}

func verifyCIPush(ctx context.Context, store string, i publicationIntent) error {
	id, err := continuationStoreIdentity(store, store)
	if err != nil || id != i.StoreIdentity {
		return errors.New("delivery store differs from publication")
	}
	if err := (planningGit{dir: store, bare: true}).checkPrivateObjectStore(composeObjectFormat(i.New)); err != nil {
		return err
	}
	parent := i.Old
	if parent == "" {
		parent = i.SpecCommit
	}
	if _, err := implementationGitOutput(ctx, store, "merge-base", "--is-ancestor", parent, i.New); err != nil {
		return errors.New("published history is not a fast-forward")
	}
	diff, err := continuationPatchDigest(ctx, store, i.Base, i.New)
	if o := i.Outgoing; err != nil || o == nil || o.Candidate != i.New || o.DiffSHA256 != diff || !o.ScopeVerified || !o.ExposureVerified || !nonblank(o.InspectionDecision) {
		return errors.New("unverified outgoing delivery")
	}
	return nil
}

// The outgoing inspection binds the complete diff. Replay each Lead commit
// separately so a temporary implementation or spec change cannot disappear
// in the net diff at the appendix parent.
func verifyCICleanup(ctx context.Context, p approvedPlan, store, candidate string, e publicationEffect) error {
	get := func(args ...string) (string, error) { return implementationGitOutput(ctx, store, args...) }
	ids := p.GitIdentity.identities()
	i := e.Intent
	if i.New == candidate {
		return errors.New("missing final appendix deletion")
	}
	for tip := i.New; tip != candidate; {
		record, err := get("log", "-1", "--format=%P%n%an <%ae>%n%cn <%ce>", tip)
		parent, identities, ok := strings.Cut(record, "\n")
		if err != nil || !ok || !revisionPattern.MatchString(parent) || identities != ids[0]+"\n"+ids[1]+"\n" {
			return errors.New("expected a single parent and recorded Lead identities")
		}
		diff, err := get("diff-tree", "--raw", "--no-abbrev", "--no-renames", "--no-commit-id", "-r", "-z", parent, tip)
		if err != nil || diff == "" {
			return errors.New("missing Lead commit changes")
		}
		if tip == i.New {
			entry, err := get("ls-tree", "-z", parent, "--", i.SpecPath)
			fields := strings.Fields(entry)
			if err != nil || entry != i.SpecEntry || len(fields) < 3 || diff != ":"+fields[0]+" 000000 "+fields[2]+" "+strings.Repeat("0", len(tip))+" D\x00"+i.SpecPath+"\x00" {
				return errors.New("final tip differs from reviewed appendix deletion")
			}
		} else if !ciDownstreamDocs(diff, i.SpecPath) {
			return errors.New("unverified change outside downstream plans or designs")
		}
		tip = parent
	}
	return verifyCIValidation(ctx, p, candidate, e)
}

func ciDownstreamDocs(diff, spec string) bool {
	for diff != "" {
		header, rest, _ := strings.Cut(diff, "\x00")
		path, tail, ok := strings.Cut(rest, "\x00")
		fields := strings.Fields(header)
		if !ok || len(fields) != 5 || (fields[0] != ":100644" && fields[0] != ":000000") || fields[1] != "100644" ||
			path == spec || !ciDocumentationPath(path) {
			return false
		}
		diff = tail
	}
	return true
}

// The outgoing inspection establishes scope, without prescribing a layout
// for plans. Exclude Markdown consumed as instructions or tool configuration.
func ciDocumentationPath(path string) bool {
	path = strings.ToLower(path)
	if !strings.HasSuffix(path, ".md") {
		return false
	}
	switch filepath.Base(path) {
	case "agents.md", "agents.override.md", "skill.md", "claude.md", "gemini.md", "copilot-instructions.md":
		return false
	}
	if strings.HasPrefix(path, "plugins/") && (strings.Contains(path, "/skills/") || strings.Contains(path, "/agents/") || strings.Contains(path, "/commands/")) {
		return false
	}
	return !strings.HasSuffix(path, ".instructions.md") && path != "compose_assets/cookbook.md" &&
		!strings.HasPrefix(path, ".github/workflows/") && !strings.HasPrefix(path, ".github/prompts/") &&
		!strings.HasPrefix(path, ".codex/") && !strings.HasPrefix(path, ".claude/")
}

func verifyCIValidation(ctx context.Context, p approvedPlan, candidate string, e publicationEffect) error {
	if p.Stages == nil {
		if e.Final != "" {
			return errors.New("unexpected validation receipt")
		}
		return nil
	}
	f, result, err := readFinal(ctx, p, false)
	if err != nil || f.Revision != candidate || e.Final != continuationDigest(result) {
		return errors.New("missing final validation at the reviewed candidate")
	}
	return nil
}

// The sealed repair intent binds the decision and evidence filename. For
// a state transition that name must commit to the exact observation bytes.
// A plain filename can corroborate an unchanged state only.
func (a repairAttempt) matchesCIState(dir string, want continuationObservation, changed bool) bool {
	if a.Category != "follow_up" || !filepath.IsLocal(a.Evidence) || filepath.Base(a.Evidence) != a.Evidence {
		return !changed
	}
	digest := strings.TrimSuffix(a.Evidence, ".json")
	bound := proposalDigest.MatchString(digest)
	if changed && !bound {
		return false
	}
	if !bound && digest == a.Evidence && requireAbsent(dir, a.Evidence) == nil {
		return true
	}
	raw, err := readBoundedJobFile(dir, a.Evidence, true)
	if err != nil || bound && digest != digestBytes(raw) {
		return false
	}
	var observed continuationObservation
	var flag struct {
		Draft *bool `json:"is_draft"`
	}
	return decodeJobJSONWithKeys(raw, &observed, true) == nil && json.Unmarshal(raw, &flag) == nil && flag.Draft != nil && observed == want
}

func verifiedCILinkedPush(ctx context.Context, p approvedPlan, r repairRecord, n int, i publicationIntent) (approvedPlan, jobOutcome, error) {
	var out jobOutcome
	a, c := r.Attempts[n], i.Continuation
	expected := continuationPushIntent{ReservationSHA256: r.intentDigest(n), NewJob: a.Job, NewHandoffSHA256: a.Claim}
	if a.Category != "follow_up" && !i.Before.Refs.IsDraft || a.Closed == nil || a.Claim == "" || a.Head != i.Old || a.Base != i.Base || continuationDigest(c) != continuationDigest(expected) {
		return p, out, errors.New("missing closed assignment for update")
	}
	if err := verifyClosedRepair(ctx, a, p.JobID, r.intentDigest(n)); err != nil {
		return p, out, err
	}
	dir := filepath.Join(filepath.Dir(p.directory()), a.Job)
	child, err := readSealedJob(dir)
	if err != nil || child.Repair == nil || *child.Repair != a.Input || child.BaseID != a.Seed ||
		child.Approval.Decision != a.Decision || child.RepairProof == nil || child.RepairProof.Appendix != a.Appendix ||
		child.RepairProof.SpecSHA256 != a.SpecSHA256 || child.RepairProof.SpecMode != a.SpecMode || a.SpecSHA256 != i.SpecSHA256 ||
		child.Approval.Binding.SHA256 != i.SpecSHA256 || child.SpecPath != i.SpecPath || child.stageDigest() != p.stageDigest() || handoffDigest(child) != a.Claim {
		return p, out, errors.New("linked approval differs from assignment")
	}
	store := planningGit{dir: filepath.Join(dir, "delivery.git"), bare: true}
	if err := store.checkPrivateObjectStore(composeObjectFormat(i.New)); err != nil {
		return p, out, err
	}
	if a.Category == "integration" {
		if _, err := implementationGitOutput(ctx, store.dir, "merge-base", "--is-ancestor", a.Base, a.Seed); err != nil {
			return p, out, errors.New("integration did not retain the approved base")
		}
	}
	if err := verifyRepairAppendix(store, p, a, *child.RepairProof); err != nil {
		return p, out, err
	}
	entry, err := implementationGitOutput(ctx, store.dir, "ls-tree", "-z", a.Appendix, "--", i.SpecPath)
	if err != nil || entry != i.SpecEntry {
		return p, out, errors.New("linked appendix differs from its approved entry")
	}
	out, err = verifiedRepairUsage(ctx, dir, a.Job)
	if err != nil || out.BoundaryState != "removed" || (out.Outcome != "reviews_complete_no_findings" && out.Outcome != resolutionDone) || !revisionPattern.MatchString(out.Candidate) {
		return p, out, errors.Join(err, errors.New("unverified linked delivery"))
	}
	if _, err := implementationGitOutput(ctx, store.dir, "merge-base", "--is-ancestor", child.CommitID, out.Candidate); err != nil {
		return p, out, err
	}
	return child, out, nil
}

// Replay a managed update against the opening pair as it was encoded by
// replaceJSON. Never truncate the installed publication record to do so.
func verifiedCIContinuation(ctx context.Context, dir string, p approvedPlan, opening publicationJournal, prior jobOutcome, e publicationEffect) (approvedPlan, jobOutcome, error) {
	i, c := e.Intent, e.Intent.Continuation
	inspection := c.Inspection
	invalid := errors.New("unverified reviewed continuation")
	if modernDraftGrant(dir, p, draftInitialPush, draftCreate, draftFastForward) != nil ||
		inspection.OriginalJob != p.JobID || inspection.NewJob != c.NewJob || inspection.Old != i.Old || inspection.New != i.New ||
		!inspection.ScopeVerified || !inspection.ExposureVerified || !inspection.ChecksPreserved || inspection.RemainingBlocker ||
		c.OriginalTerminalSHA256 != continuationDigest(prior) || c.RoundTip != inspection.RoundTip {
		return p, prior, invalid
	}
	original, sha, err := verifyContinuationCollection(p.executionDir(), p, prior)
	if err != nil || continuationDigest(original) != continuationDigest(c.OriginalCollection) {
		return p, prior, invalid
	}
	childDir, release, err := lockJob(c.NewJob)
	if err != nil {
		return p, prior, err
	}
	defer release()
	child, err := readSealedJob(selectedExecution(childDir))
	if err != nil || !child.isContinuation() || child.Repair.OriginalJob != p.JobID || child.RepairProof == nil ||
		child.CommitID != p.CommitID || child.Approval.Decision != p.Approval.Decision || child.stageDigest() != p.stageDigest() ||
		handoffDigest(child) != c.NewHandoffSHA256 {
		return p, prior, invalid
	}
	next, err := verifiedContinuationTerminal(ctx, child.executionDir(), child, i.New)
	if err != nil || next.Outcome != "reviews_complete_no_findings" || continuationDigest(next) != c.NewTerminalSHA256 {
		return p, prior, errors.Join(err, invalid)
	}
	receipt, receiptSHA, err := verifyContinuationCollection(child.executionDir(), child, next)
	if err != nil || continuationDigest(receipt) != continuationDigest(c.NewCollection) {
		return p, prior, invalid
	}
	store := receipt.Result.DeliveryGitDir
	if err := (planningGit{dir: store, bare: true}).checkPrivateObjectStore(composeObjectFormat(i.New)); err != nil {
		return p, prior, err
	}
	get := func(args ...string) (string, error) { return implementationGitOutput(ctx, store, args...) }
	if err := verifyContinuationSpecHistory(get, i.Old, i.New, p.SpecPath, i.SpecEntry); err != nil {
		return p, prior, err
	}
	raw, err := json.Marshal(opening)
	if err != nil {
		return p, prior, err
	}
	published := digestBytes(append(raw, '\n'))
	if c.RoundTip == "" {
		r, err := readLegacyContinuation(dir)
		closed, closeErr := continuationClosureForOutcome(child, next)
		if err != nil || closeErr != nil || r.OriginalHandoff != handoffDigest(p) || r.PublicationSHA256 != published || r.CollectionSHA256 != sha ||
			r.SpecEntry != i.SpecEntry || r.TerminalSHA256 != c.OriginalTerminalSHA256 || r.digest() != c.ReservationSHA256 ||
			r.Claim != c.NewHandoffSHA256 || continuationDigest(r.Closed) != continuationDigest(closed) || c.RoundInspection != nil || c.RoundCollectionSHA256 != "" ||
			r.Decision.verifyFinding(ctx, dir, p, prior) != nil || inspection.check(ctx, store, r) != nil {
			return p, prior, invalid
		}
	} else {
		chain, attempts, err := readContinuationRounds(dir)
		if err != nil || len(attempts) == 0 || chain.tip() != c.RoundTip || p.verifyRoundGrant(dir) != nil || prior.Outcome != ownerFindingsOutcome {
			return p, prior, invalid
		}
		spec, _, err := readPlanningFile(dir, filepath.Base(p.proposalPath(p.Approval.Binding.SHA256)))
		if err != nil {
			return p, prior, err
		}
		origin := roundOrigin{p.JobID, handoffDigest(p), continuationDigest(p.draftDecisionEvidence()), published, sha, continuationDigest(prior), i.Before.Refs.Draft, i.Old, i.SpecEntry}
		v := verifiedRoundOrigin{p, opening, origin, prior, original, string(spec)}
		a := attempts[len(attempts)-1]
		replay, err := v.replay(ctx, dir, chain, attempts)
		if err == nil && child.successor {
			_, a, replay, err = correctedRound(ctx, child, v, chain, attempts, nil, false)
		}
		patches, patchErr := roundPatches(ctx, store, child, i.Old, i.New)
		if err != nil || patchErr != nil || !a.binds(child, origin) || a.reservation != c.ReservationSHA256 || a.inspection == nil ||
			a.inspection.Decision != roundAccept || a.inspection.Patches == nil || patches != *a.inspection.Patches || inspection.RepairDiffSHA256 != patches.Predecessor ||
			inspection.OutgoingDiffSHA256 != patches.Outgoing || len(inspection.Dispositions) != 0 || continuationDigest(a.inspection) != continuationDigest(c.RoundInspection) ||
			continuationDigest(replay) != c.NewTerminalSHA256 || receiptSHA != c.RoundCollectionSHA256 {
			return p, prior, invalid
		}
	}
	return child, next, verifyCIValidation(ctx, child, next.Candidate, e)
}
