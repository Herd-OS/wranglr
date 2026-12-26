package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
)

const (
	roundAdvance = "advance"
	roundAccept  = "accept"
	roundStop    = "stop"
)

type roundPrepareInput struct {
	Ordinal       int                 `json:"ordinal"`
	Previous      string              `json:"previous_sha256,omitempty"`
	InitialGroups []roundFindingGroup `json:"initial_groups,omitempty"`
}

type roundAssignment struct {
	Decision          string              `json:"decision"`
	Requirement       string              `json:"requirement"`
	Assignment        string              `json:"assignment"`
	ScopeReason       string              `json:"scope_reason"`
	ValidationRepairs validationAllowance `json:"validation_repairs,omitempty"`
}

func (d continuationDecision) assignment() roundAssignment {
	return roundAssignment{d.Decision, d.Requirement, d.Assignment, d.ScopeReason, d.ValidationRepairs}
}

type roundFindingGroup struct {
	ID          string                  `json:"id"`
	Requirement string                  `json:"requirement"`
	Disposition string                  `json:"disposition"`
	Evidence    string                  `json:"evidence"`
	Entries     []continuationSelection `json:"entries"`
	RepairPaths []string                `json:"repair_evidence_paths,omitempty"`
	Triage      *roundTriage            `json:"triage,omitempty"`
}

type roundPatchDigests struct {
	Predecessor string `json:"predecessor_sha256"`
	Cumulative  string `json:"cumulative_sha256"`
	Outgoing    string `json:"outgoing_sha256"`
}

type roundFixEvidence struct {
	GroupSHA256 string `json:"group_sha256"`
	BeforeCode  string `json:"before_code"`
	AfterCode   string `json:"after_code"`
	ID          string `json:"id"`
	Disposition string `json:"disposition"`
	Path        string `json:"path"`
	BeforeEntry string `json:"before_entry"`
	AfterEntry  string `json:"after_entry"`
	Behavior    string `json:"behavior"`
}

type roundGateEvidence struct {
	Gate     string `json:"gate"`
	Path     string `json:"path"`
	Before   string `json:"before_entry"`
	After    string `json:"after_entry"`
	Evidence string `json:"evidence"`
}

type roundInspection struct {
	PreDraft        *preDraftAcceptance     `json:"pre_draft_acceptance,omitempty"`
	NextAssignment  *roundAssignment        `json:"next_assignment,omitempty"`
	Ordinal         int                     `json:"ordinal"`
	Claim           string                  `json:"claim_sha256"`
	Closure         string                  `json:"closure_sha256"`
	Predecessor     string                  `json:"predecessor"`
	Candidate       string                  `json:"candidate,omitempty"`
	Patches         *roundPatchDigests      `json:"patches,omitempty"`
	Scope           bool                    `json:"scope_verified"`
	Exposure        bool                    `json:"exposure_verified"`
	Checks          bool                    `json:"checks_preserved"`
	Decision        string                  `json:"decision"`
	Reason          string                  `json:"reason,omitempty"`
	PlanningSeconds *int64                  `json:"planning_seconds"`
	Groups          []roundFindingGroup     `json:"groups,omitempty"`
	Fixes           []roundFixEvidence      `json:"fixes,omitempty"`
	Selections      []continuationSelection `json:"next_selections,omitempty"`
	GateEvidence    []roundGateEvidence     `json:"gate_evidence,omitempty"`
}

func verifyRoundGroups(out jobOutcome, groups []roundFindingGroup, requirements string) error {
	return checkFindingGroups(out, groups, requirements, nil)
}

type findingPosition struct {
	pass  string
	index int
}

// A non-nil selection index requests private coverage verification in the
// same traversal that establishes exact report membership.
func checkFindingGroups(out jobOutcome, groups []roundFindingGroup, requirements string, selected map[findingPosition]continuationSelection) error {
	entries := make(map[findingPosition]continuationSelection)
	for _, review := range out.Reviews {
		for idx, f := range review.Report.Findings {
			entries[findingPosition{review.Pass, idx}] = continuationSelection{review.Pass, review.EvidenceSHA256, idx, f.Location}
		}
	}
	ids := make(map[string]bool)
	for _, group := range groups {
		if !nonblank(group.ID) || ids[group.ID] || !nonblank(group.Requirement) || !strings.Contains(requirements, group.Requirement) || !nonblank(group.Evidence) || len(group.Entries) == 0 ||
			!group.validDisposition() {
			return errors.New("each finding group needs a unique identity, verified entries, requirement and reasoned scope disposition")
		}
		if group.blocks() && len(group.RepairPaths) == 0 {
			return errors.New("actionable finding group needs exact source or assertion paths for direct repair evidence")
		}
		for _, path := range group.RepairPaths {
			if !validRoundEvidencePath(path) {
				return errors.New("invalid repair evidence path")
			}
		}
		ids[group.ID] = true
		picks := 0
		for _, f := range group.Entries {
			key := findingPosition{f.Pass, f.Finding}
			exact, ok := entries[key]
			if !ok || !reflect.DeepEqual(f, exact) {
				return errors.New("finding disposition refers to a stale, altered or duplicate reviewed entry")
			}
			delete(entries, key)
			if pick, ok := selected[key]; ok {
				if !reflect.DeepEqual(pick, exact) {
					return errors.New("selection differs from the exact verified finding")
				}
				picks++
				delete(selected, key)
			}
		}
		if selected != nil && (group.blocks() && picks != 1 || !group.blocks() && picks != 0) {
			return errors.New("select exactly one representative per actionable group and none from excluded groups")
		}
	}
	if len(selected) != 0 {
		return errors.New("unmatched private finding selection")
	}
	if len(entries) != 0 {
		return errors.New("finding dispositions must retain every verified report entry")
	}
	return nil
}

func verifyRoundSelections(groups []roundFindingGroup, selections []continuationSelection) error {
	if len(selections) == 0 || len(selections) > 3 {
		return errors.New("select one to three exact representatives for current substantive blockers")
	}
	selected := 0
	for _, group := range groups {
		count := 0
		for _, pick := range selections {
			if slices.ContainsFunc(group.Entries, func(entry continuationSelection) bool { return reflect.DeepEqual(entry, pick) }) {
				count++
			}
		}
		if group.blocks() && count != 1 || group.nonblocking() && count != 0 ||
			(!group.blocks() && !group.nonblocking()) {
			return errors.New("selections must cover every actionable group within the original scope")
		}
		selected += count
	}
	if selected != len(selections) {
		return errors.New("a representative does not match an exact verified actionable entry")
	}
	return nil
}

func roundPatches(ctx context.Context, store string, p approvedPlan, published, candidate string) (roundPatchDigests, error) {
	var patches roundPatchDigests
	for _, delta := range []struct {
		from string
		hash *string
	}{{p.RepairProof.Start, &patches.Predecessor}, {published, &patches.Cumulative}, {p.BaseID, &patches.Outgoing}} {
		digest, err := continuationPatchDigest(ctx, store, delta.from, candidate)
		if err != nil {
			return patches, err
		}
		*delta.hash = digest
	}
	return patches, nil
}

func roundTree(ctx context.Context, store, revision string) (string, error) {
	return implementationGitOutput(ctx, store, "rev-parse", "--verify", revision+"^{tree}")
}

func validRoundEvidencePath(path string) bool {
	return path != "." && filepath.Clean(path) == path && filepath.IsLocal(path) && !strings.ContainsAny(path, "\x00\r\n")
}

func verifyRoundFix(ctx context.Context, store, old, next string, f roundFixEvidence) error {
	if !nonblank(f.Behavior) || !validRoundEvidencePath(f.Path) {
		return errors.New("finding disposition requires exact repository code and behavior evidence")
	}
	material := f.Disposition == "fixed" || f.Disposition == "partial" || f.Disposition == "recurred"
	excerptChanged := false
	for _, compare := range []struct{ revision, entry, code, otherCode string }{
		{old, f.BeforeEntry, f.BeforeCode, f.AfterCode}, {next, f.AfterEntry, f.AfterCode, f.BeforeCode},
	} {
		raw, err := implementationGitOutput(ctx, store, "ls-tree", "-z", compare.revision, "--", f.Path)
		if err != nil || raw != compare.entry {
			return errors.Join(err, errors.New("direct finding evidence differs from the compared revisions"))
		}
		if raw == "" {
			if compare.code != "" {
				return errors.New("absent repair evidence path cannot contain a code excerpt")
			}
			excerptChanged = excerptChanged || compare.otherCode != ""
			continue
		}
		entry, terminated := strings.CutSuffix(raw, "\x00")
		meta, path, foundPath := strings.Cut(entry, "\t")
		fields := strings.Fields(meta)
		if !terminated || strings.ContainsRune(entry, 0) || !foundPath || path != f.Path ||
			len(fields) != 3 || fields[1] != "blob" || !revisionPattern.MatchString(fields[2]) {
			return errors.New("direct finding evidence must identify one exact tracked blob")
		}
		if f.Disposition == "gate" {
			continue
		}
		if !nonblank(compare.code) {
			return errors.New("a tracked repair evidence path needs its exact code excerpt")
		}
		search := roundExcerpt{want: []byte(compare.code)}
		var writer io.Writer = &search
		var other roundExcerpt
		if material && compare.otherCode != "" {
			other.want = []byte(compare.otherCode)
			writer = io.MultiWriter(&search, &other)
		}
		limit := &diffLimit{Writer: writer, remaining: implementationByteLimit}
		if err := boundedImplementationGit(ctx, store, limit, "cat-file", "blob", fields[2]); err != nil || !search.found {
			return errors.Join(err, errors.New("direct repair excerpt differs from the exact verified blob"))
		}
		excerptChanged = excerptChanged || other.want != nil && !other.found
	}
	if f.BeforeEntry == "" && f.AfterEntry == "" || material && !excerptChanged {
		return errors.New("material improvement requires code evidence changed between the compared revisions")
	}
	return nil
}

// Keep enough trailing bytes to match an excerpt crossing two Git reads.
type roundExcerpt struct {
	want  []byte
	tail  []byte
	found bool
}

func (s *roundExcerpt) Write(data []byte) (int, error) {
	if !s.found {
		s.tail = append(s.tail, data...)
		s.found = bytes.Contains(s.tail, s.want)
		keep := min(len(s.tail), len(s.want)-1)
		copy(s.tail, s.tail[len(s.tail)-keep:])
		s.tail = s.tail[:keep]
	}
	return len(data), nil
}

func checkRoundFixes(ctx context.Context, store string, a roundAttempt, prior []roundAttempt, i roundInspection) (bool, bool, error) {
	assigned := make(map[string]roundFindingGroup)
	for _, group := range a.reserved.Groups {
		if group.blocks() {
			assigned[group.ID] = group
		}
	}
	type previousFix struct{ revision, path, group string }
	fixed := make(map[string]previousFix)
	for _, attempt := range prior {
		for _, f := range attempt.inspection.Fixes {
			if f.Disposition == "fixed" || f.Disposition == "holds" {
				fixed[f.ID] = previousFix{attempt.closed.Revision, f.Path, f.GroupSHA256}
			}
		}
	}
	recurrence, progressing := false, true
	resolved := false
	for _, f := range i.Fixes {
		old := i.Predecessor
		if earlier, ok := fixed[f.ID]; ok {
			if f.GroupSHA256 != earlier.group ||
				f.Disposition != "holds" && f.Disposition != "recurred" ||
				f.Disposition == "holds" && earlier.path != f.Path {
				return false, false, errors.New("previous verified fixes need exact persistence or recurrence evidence")
			}
			recurrence = recurrence || f.Disposition == "recurred"
			old = earlier.revision
			delete(fixed, f.ID)
			// A recurring blocker can also be present in this assignment.
			delete(assigned, f.ID)
		} else {
			group, ok := assigned[f.ID]
			if !ok || f.GroupSHA256 != continuationDigest(group) || !slices.Contains(group.RepairPaths, f.Path) ||
				!slices.Contains([]string{"fixed", "partial", "unresolved"}, f.Disposition) {
				return false, false, errors.New("fix evidence does not match an assigned or previously verified defect")
			}
			progressing = progressing && f.Disposition != "unresolved"
			resolved = resolved || f.Disposition == "fixed"
			delete(assigned, f.ID)
		}
		if err := verifyRoundFix(ctx, store, old, i.Candidate, f); err != nil {
			return false, false, err
		}
		current := slices.IndexFunc(i.Groups, func(g roundFindingGroup) bool { return g.ID == f.ID })
		if current >= 0 && !i.Groups[current].nonblocking() &&
			(f.Disposition == "fixed" || f.Disposition == "holds") {
			return false, false, errors.New("current substantive findings contradict the recorded fix")
		}
		if f.Disposition == "partial" && (current < 0 || !i.Groups[current].blocks()) {
			progressing = false
		}
	}
	if len(assigned) != 0 || len(fixed) != 0 {
		return false, false, errors.New("inspection lacks evidence for assigned or previously fixed defects")
	}
	return progressing && (!usesRoundTriage(a.reserved.Groups) || resolved), recurrence, nil
}

func verifyRoundGates(ctx context.Context, store string, published string, i roundInspection) error {
	failed := map[string]bool{"scope": !i.Scope, "exposure": !i.Exposure, "checks": !i.Checks}
	for _, evidence := range i.GateEvidence {
		if !failed[evidence.Gate] {
			return errors.New("gate evidence does not match an exact failed inspection gate")
		}
		if err := verifyRoundFix(ctx, store, published, i.Candidate, roundFixEvidence{
			Disposition: "gate", Path: evidence.Path, BeforeEntry: evidence.Before, AfterEntry: evidence.After,
			Behavior: evidence.Evidence,
		}); err != nil {
			return err
		}
		delete(failed, evidence.Gate)
	}
	for _, missing := range failed {
		if missing {
			return errors.New("failed inspection gate lacks exact source evidence")
		}
	}
	return nil
}

func verifyRoundInspection(ctx context.Context, store string, p approvedPlan, v verifiedRoundOrigin, a roundAttempt,
	prior []roundAttempt, out jobOutcome, i roundInspection) error {
	if a.closed == nil || i.Ordinal != a.ordinal || i.Claim != a.claim || i.Closure != continuationDigest(*a.closed) ||
		i.Predecessor != a.reserved.Decision.Candidate || i.Candidate != a.closed.Revision || i.PlanningSeconds == nil ||
		*i.PlanningSeconds < 0 || *i.PlanningSeconds > *p.Limits.ActiveSeconds-*out.Consumption.ActiveSeconds {
		return errors.New("inspection does not bind the exact claim, terminal candidate and known remaining allowance")
	}
	if a.closed.Seed == nil {
		if i.Patches != nil || len(i.Groups)+len(i.Fixes)+len(i.Selections)+len(i.GateEvidence) != 0 ||
			i.NextAssignment != nil || i.Scope || i.Exposure || i.Checks || i.Decision != roundStop || i.Reason != "ineligible_terminal" {
			return errors.New("ineligible stop must bind the exact failed terminal and cannot claim candidate inspection")
		}
		return nil
	}
	patches, err := roundPatches(ctx, store, p, v.origin.Published, i.Candidate)
	if err != nil || i.Patches == nil || *i.Patches != patches {
		return errors.Join(err, errors.New("inspection patch digests differ from the exact predecessor, cumulative or outgoing history"))
	}
	if err := verifyRoundGates(ctx, store, v.origin.Published, i); err != nil {
		return err
	}
	if err := verifyRoundGroups(out, i.Groups, v.requirements); err != nil {
		return err
	}
	if err := verifyRoundTriage(ctx, store, p, a, prior, i); err != nil {
		return err
	}
	progressing, recurrence, err := checkRoundFixes(ctx, store, a, prior, i)
	if err != nil {
		return err
	}
	tree, err := roundTree(ctx, store, i.Candidate)
	if err != nil {
		return err
	}
	oldTree, err := roundTree(ctx, store, i.Predecessor)
	if err != nil {
		return err
	}
	repeated := false
	for _, attempt := range prior {
		earlier, err := roundTree(ctx, store, attempt.reserved.Decision.Candidate)
		if err != nil {
			return err
		}
		repeated = repeated || earlier == tree
	}
	want, reason := roundStop, ""
	switch {
	case tree == oldTree:
		reason = "unchanged_tree"
	case repeated:
		reason = "earlier_tree"
	case recurrence:
		reason = "recurrence"
	case !i.Scope || !i.Exposure || !i.Checks:
		reason = "inspection_gate"
	case !progressing:
		reason = "nonprogress"
	case len(i.Groups) == 0:
		want = roundAccept
	case !slices.ContainsFunc(i.Groups, func(g roundFindingGroup) bool { return !g.nonblocking() }):
		reason = "finding_free_gate"
	case slices.ContainsFunc(i.Groups, func(g roundFindingGroup) bool { return !g.nonblocking() && !g.blocks() }):
		reason = "finding_scope"
	case a.ordinal == automaticRepairLimit:
		reason = "attempt_limit"
	case *out.Consumption.ActiveSeconds+*i.PlanningSeconds == *p.Limits.ActiveSeconds:
		reason = "active_limit"
	case p.successor:
		reason = "finding_free_gate"
	default:
		blockers := 0
		for _, g := range i.Groups {
			if g.blocks() {
				blockers++
			}
		}
		if blockers > 3 {
			reason = "selection_limit"
		} else {
			want = roundAdvance
			if err := verifyRoundSelections(i.Groups, i.Selections); err != nil {
				return err
			}
			if err := verifyNextRoundAssignment(ctx, p, out, i); err != nil {
				return err
			}
		}
	}
	if i.Decision != want || i.Reason != reason || want != roundAdvance && (len(i.Selections) != 0 || i.NextAssignment != nil) {
		return fmt.Errorf("recorded inspection decision does not match verified evidence: %s %s", want, reason)
	}
	return nil
}

func verifyNextRoundAssignment(ctx context.Context, p approvedPlan, out jobOutcome, i roundInspection) error {
	a := i.NextAssignment
	if a == nil {
		return errors.New("advance must bind the exact planned next writer assignment")
	}
	d := continuationDecision{AutomaticReviewRepair: true, Candidate: i.Candidate, Decision: a.Decision,
		Requirement: a.Requirement, Assignment: a.Assignment, ScopeReason: a.ScopeReason, ValidationRepairs: a.ValidationRepairs, Findings: i.Selections}
	if err := d.verifyFinding(ctx, p.directory(), p, out); err != nil {
		return err
	}
	return verifyRoundAssignmentRequirements(d, i.Groups)
}
