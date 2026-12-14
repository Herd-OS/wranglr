package main

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
)

const (
	roundConcernNew      = "new"
	roundConcernSame     = "same"
	roundConcernReopened = "reopened"
)

type roundTriage struct {
	Priority string       `json:"priority"`
	Relation string       `json:"relation"`
	Reopen   *roundReopen `json:"reopen,omitempty"`
}

type roundReopen struct {
	PriorSHA256 string                `json:"prior_group_sha256"`
	Reason      string                `json:"reason"`
	Entry       continuationSelection `json:"entry"`
	Excerpt     string                `json:"excerpt,omitempty"`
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
		if group.Triage == nil || group.Triage.Relation != roundConcernNew || group.Triage.Reopen != nil {
			return errors.New("initial triage must explicitly record each concern as new")
		}
	}
	return nil
}

func verifyRoundTriage(ctx context.Context, store string, p approvedPlan, a roundAttempt, prior []roundAttempt, i roundInspection) error {
	typed := usesRoundTriage(a.reserved.Groups)
	history := make(map[string]roundFindingGroup)
	for _, attempt := range prior {
		for _, group := range attempt.reserved.Groups {
			history[group.ID] = group
		}
	}
	for _, group := range a.reserved.Groups {
		history[group.ID] = group
	}
	for _, group := range i.Groups {
		if (group.Triage != nil) != typed {
			return errors.New("follow-up must retain the original triage format")
		}
		if !typed {
			continue
		}
		earlier, recorded := history[group.ID]
		reopen := group.Triage.Reopen
		// The Lead classifies behavior. Check that the classification agrees
		// with the journal, then verify the provenance of any cited evidence.
		switch group.Triage.Relation {
		case roundConcernNew:
			if recorded || reopen != nil {
				return errors.New("a new concern requires an unused identity and no reopening evidence")
			}
		case roundConcernSame:
			if !recorded || reopen != nil {
				return errors.New("the same concern requires its recorded identity and no reopening evidence")
			}
			if earlier.nonblocking() && group.Disposition != earlier.Disposition {
				return errors.New("closed concern requires a recorded reopening before its disposition changes")
			}
		case roundConcernReopened:
			if !recorded || !earlier.nonblocking() || group.Disposition == earlier.Disposition ||
				reopen == nil || reopen.PriorSHA256 != continuationDigest(earlier) || !nonblank(reopen.Reason) {
				return errors.New("reopening requires the original closed identity, exact prior decision and a rationale for changing its disposition")
			}
			if err := verifyRoundReopenEvidence(ctx, store, p, i, group); err != nil {
				return err
			}
		default:
			return errors.New("follow-up triage must explicitly relate each concern to recorded history")
		}
	}
	return nil
}

// verifyRoundGroups already matched every group entry against the current,
// revision-bound review receipts. An excerpt corroborates an entry against Git.
func verifyRoundReopenEvidence(ctx context.Context, store string, p approvedPlan, i roundInspection, group roundFindingGroup) error {
	reopen := group.Triage.Reopen
	if !slices.ContainsFunc(group.Entries, func(entry continuationSelection) bool {
		return reflect.DeepEqual(entry, reopen.Entry)
	}) {
		return errors.New("reopening must cite an exact verified entry in the current group")
	}
	location := reopen.Entry.Location
	if location.Revision == nil {
		return errors.New("reopening evidence must name an exact revision")
	}
	revision := *location.Revision
	switch location.Kind {
	case "source":
		if revision != i.Candidate && revision != i.Predecessor {
			return errors.New("reopening source evidence must cite the exact candidate or immediate predecessor")
		}
	case "requirement":
		if revision != p.CommitID || location.Reference != p.SpecPath {
			return errors.New("reopening requirement evidence must cite the exact sealed spec")
		}
	case "check":
		if revision != i.Candidate || reopen.Excerpt != "" {
			return errors.New("reopening check evidence must cite the exact candidate's verified check")
		}
		return nil
	default:
		return errors.New("reopening must cite verified source, requirement or check evidence")
	}
	if !nonblank(reopen.Excerpt) {
		return errors.New("reopening source or requirement evidence requires a verbatim excerpt")
	}
	excerpt := roundExcerpt{want: []byte(reopen.Excerpt)}
	limit := &diffLimit{Writer: &excerpt, remaining: implementationByteLimit}
	err := boundedImplementationGit(ctx, store, limit, "cat-file", "blob", revision+":"+location.Reference)
	if err != nil || !excerpt.found {
		return errors.Join(err, errors.New("reopening excerpt does not match the cited revision and path"))
	}
	return nil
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
