package main

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
)

type roundTriage struct {
	Priority string       `json:"priority"`
	Reopen   *roundReopen `json:"reopen,omitempty"`
}

type roundReopen struct {
	PriorSHA256 string                 `json:"prior_group_sha256"`
	Evidence    *roundFixEvidence      `json:"evidence,omitempty"`
	NewEntry    *continuationSelection `json:"new_entry,omitempty"`
	Reason      string                 `json:"reason,omitempty"`
}

func (g roundFindingGroup) blocks() bool {
	return g.Disposition == "blocker" || g.Disposition == "actionable"
}

func (g roundFindingGroup) nonblocking() bool {
	return g.Disposition == "deferred" || g.Disposition == "dismissed" || g.Disposition == "nonblocking"
}

func (g roundFindingGroup) validDisposition() bool {
	if g.Triage == nil {
		return g.Disposition == "actionable" || g.Disposition == "nonblocking" ||
			g.Disposition == "out_of_scope" || g.Disposition == "uncertain"
	}
	switch g.Triage.Priority {
	case "P1", "P2":
		return g.Disposition == "blocker" || g.Disposition == "deferred" || g.Disposition == "dismissed" ||
			g.Disposition == "out_of_scope" || g.Disposition == "uncertain"
	case "P3":
		return g.Disposition == "deferred" || g.Disposition == "dismissed"
	default:
		return false
	}
}

func usesRoundTriage(groups []roundFindingGroup) bool {
	for _, group := range groups {
		if group.Triage != nil {
			return true
		}
	}
	return false
}

func verifyInitialRoundTriage(groups []roundFindingGroup) error {
	if !usesRoundTriage(groups) {
		return nil // Existing reservations replay their original disposition format.
	}
	for _, group := range groups {
		if group.Triage == nil || group.Triage.Reopen != nil {
			return errors.New("initial triage requires a disposition for every group and no reopening evidence")
		}
	}
	return nil
}

func verifyRoundTriage(ctx context.Context, store string, a roundAttempt, prior []roundAttempt, i roundInspection) error {
	typed := usesRoundTriage(a.reserved.Groups)
	type closedConcern struct {
		group    roundFindingGroup
		revision string
	}
	closed := make(map[string]closedConcern)
	record := func(groups []roundFindingGroup, revision string) {
		for _, g := range groups {
			if g.nonblocking() {
				closed[g.ID] = closedConcern{g, revision}
			} else {
				delete(closed, g.ID)
			}
		}
	}
	for _, previous := range prior {
		record(previous.reserved.Groups, previous.reserved.Decision.Candidate)
	}
	record(a.reserved.Groups, i.Predecessor)
	for _, g := range i.Groups {
		if (g.Triage != nil) != typed {
			return errors.New("follow-up must retain the original triage format")
		}
		if !typed {
			continue
		}
		earlier, wasClosed := closed[g.ID]
		if g.blocks() && !wasClosed {
			for _, concern := range closed {
				if sharesConcernAnchor(g, concern.group) {
					return errors.New("a blocker at a closed concern's evidence anchor must retain its original identity")
				}
			}
		}
		reopen := g.Triage.Reopen
		if reopen == nil {
			if wasClosed && g.Disposition != earlier.group.Disposition {
				return errors.New("closed concern requires verified reopening evidence before its disposition changes")
			}
			continue
		}
		if !wasClosed || reopen.PriorSHA256 != continuationDigest(earlier.group) {
			return errors.New("reopening must bind the same concern and exact prior disposition evidence")
		}
		if reopen.NewEntry != nil {
			entry := *reopen.NewEntry
			if reopen.Evidence != nil || !nonblank(reopen.Reason) ||
				(entry.Location.Kind != "requirement" && entry.Location.Kind != "check") ||
				!slices.ContainsFunc(g.Entries, func(current continuationSelection) bool {
					return reflect.DeepEqual(current, entry)
				}) || slices.ContainsFunc(earlier.group.Entries, func(previous continuationSelection) bool {
				return previous.Location.Kind == entry.Location.Kind &&
					previous.Location.Reference == entry.Location.Reference &&
					reflect.DeepEqual(previous.Location.Position, entry.Location.Position)
			}) {
				return errors.New("reopening needs a newly verified requirement or check anchor and a reason")
			}
			continue
		}
		if reopen.Evidence == nil || reopen.Evidence.ID != g.ID || reopen.Evidence.GroupSHA256 != reopen.PriorSHA256 {
			return errors.New("reopening needs exact evidence bound to the closed concern")
		}
		f := *reopen.Evidence
		usesPath := func(entry continuationSelection) bool {
			return entry.Location.Kind == "source" && entry.Location.Reference == f.Path
		}
		wasAnchored := slices.ContainsFunc(earlier.group.Entries, usesPath)
		citedAt := func(revision string) bool {
			return slices.ContainsFunc(g.Entries, func(entry continuationSelection) bool {
				return usesPath(entry) && entry.Location.Revision != nil && *entry.Location.Revision == revision
			})
		}
		switch f.Disposition {
		case "recurred":
			if !wasAnchored || (!citedAt(i.Candidate) && !(f.AfterEntry == "" && citedAt(i.Predecessor))) {
				return errors.New("changed reopening evidence must use a prior evidence path cited by the current report")
			}
		case "new_source":
			// Previously unseen source can invalidate a decision even when its
			// blob did not change. Bind it to a current verified report entry.
			if f.AfterEntry == "" || f.BeforeEntry != f.AfterEntry || f.BeforeCode != f.AfterCode ||
				wasAnchored || slices.Contains(earlier.group.RepairPaths, f.Path) || !citedAt(i.Candidate) {
				return errors.New("new source evidence must add an exact current source anchor absent from the closed evidence")
			}
		default:
			return errors.New("reopening needs a changed relevant excerpt or a new verified source anchor")
		}
		if err := verifyRoundFix(ctx, store, earlier.revision, i.Candidate, f); err != nil {
			return err
		}
	}
	return nil
}

// Report hashes, revisions, pass labels and source line labels can change
// without a new concern. Overlapping verified evidence needs Lead resolution
// before it can advance under a fresh blocker identity.
func sharesConcernAnchor(current, closed roundFindingGroup) bool {
	for _, entry := range current.Entries {
		location := entry.Location
		if slices.ContainsFunc(closed.Entries, func(previous continuationSelection) bool {
			other := previous.Location
			if location.Kind != other.Kind || location.Reference != other.Reference {
				return false
			}
			return location.Kind == "source" || (location.Kind == "requirement" && current.Requirement == closed.Requirement) ||
				reflect.DeepEqual(location.Position, other.Position)
		}) {
			return true
		}
	}
	return false
}

// The reservation and its prefix bind these dispositions to exact reviewed
// entries. Use current dispositions and the latest omitted closures on paths
// implicated by this assignment, without replaying the full findings history.
func roundReviewTriage(groups []roundFindingGroup, prior []roundAttempt) string {
	if !usesRoundTriage(groups) {
		return ""
	}
	type disposition struct {
		ID          string `json:"id"`
		Disposition string `json:"disposition"`
		Reason      string `json:"reason"`
	}
	context := make(map[string][]disposition)
	add := func(group roundFindingGroup) {
		seen := make(map[string]bool)
		for _, entry := range group.Entries {
			if !seen[entry.Pass] {
				context[entry.Pass] = append(context[entry.Pass], disposition{group.ID, group.Disposition, group.Evidence})
				seen[entry.Pass] = true
			}
		}
	}
	covered := make(map[string]bool)
	paths, requirements := make(map[string]bool), make(map[string]bool)
	for _, group := range groups {
		covered[group.ID] = true
		if group.blocks() {
			requirements[group.Requirement] = true
			for _, path := range group.RepairPaths {
				paths[path] = true
			}
		}
	}
	relatedPath := func(group roundFindingGroup) bool {
		return slices.ContainsFunc(group.RepairPaths, func(path string) bool { return paths[path] }) ||
			slices.ContainsFunc(group.Entries, func(entry continuationSelection) bool {
				return entry.Location.Kind == "source" && paths[entry.Location.Reference]
			})
	}
	for _, group := range groups {
		if group.blocks() || requirements[group.Requirement] || relatedPath(group) {
			add(group)
		}
	}
	for n := len(prior) - 1; n >= 0; n-- {
		for _, group := range prior[n].reserved.Groups {
			if covered[group.ID] {
				continue
			}
			covered[group.ID] = true
			if group.nonblocking() && relatedPath(group) {
				add(group)
			}
		}
	}
	encoded, _ := json.Marshal(context)
	return string(encoded)
}
