package main

import (
	"errors"
	"fmt"
)

func (p reviewProtocol) valid() bool {
	if p.Version == 0 {
		return p == (reviewProtocol{})
	}
	if p.Version != managedReviewVersion {
		return false
	}
	if p.Ordinal == 1 {
		return p.PredecessorSHA256 == "" && p.Feedback == (reviewRejection{})
	}
	return p.Ordinal > 1 && proposalDigest.MatchString(p.PredecessorSHA256) && p.Feedback.valid()
}

func reviewAttemptOperation(pass string, ordinal int) string {
	if ordinal > 1 {
		return fmt.Sprintf("%s-retry-%d", reviewOperation(pass), ordinal)
	}
	return reviewOperation(pass)
}

type reviewEntry struct {
	record  *reviewRecord
	managed *managedReviewAttempt
	index   int
}

func (e reviewEntry) protocol() reviewProtocol {
	if e.managed != nil {
		return e.managed.Protocol
	}
	return reviewProtocol{}
}

func (e reviewEntry) operation() string {
	return reviewAttemptOperation(reviewPasses[e.index], e.protocol().Ordinal)
}

func reviewRecords(slots []reviewSlot) []reviewEntry {
	var entries []reviewEntry
	for i := range slots {
		slot := &slots[i]
		if len(slot.Attempts) == 0 {
			entries = append(entries, reviewEntry{record: &slot.reviewRecord, index: i})
		}
		for j := range slot.Attempts {
			a := &slot.Attempts[j]
			entries = append(entries, reviewEntry{record: &a.reviewRecord, managed: a, index: i})
		}
	}
	return entries
}

func nextManagedReview(attempts []managedReviewAttempt) (reviewProtocol, error) {
	next := reviewProtocol{Version: managedReviewVersion, Ordinal: len(attempts) + 1}
	if len(attempts) == 0 {
		return next, nil
	}
	last := attempts[len(attempts)-1]
	rejection := last.Verdict.Rejection
	if last.Elapsed == nil || !rejection.valid() || !proposalDigest.MatchString(last.EvidenceSHA256) {
		return reviewProtocol{}, errors.New("retry lacks a qualified predecessor")
	}
	for _, earlier := range attempts[:len(attempts)-1] {
		if earlier.Verdict.Rejection.Class == rejection.Class {
			return reviewProtocol{}, fmt.Errorf("managed review made no progress: repeated %w", rejection)
		}
	}
	next.PredecessorSHA256, next.Feedback = last.EvidenceSHA256, rejection
	return next, nil
}

func checkManagedReviewSlots(a implementationAttempt) error {
	for i, slot := range a.Reviews {
		if slot.reviewRecord != (reviewRecord{}) || len(slot.Attempts) == 0 {
			return errors.New("managed review slot has missing or mixed attempt history")
		}
		for j, attempt := range slot.Attempts {
			want, err := nextManagedReview(slot.Attempts[:j])
			if err != nil || want != attempt.Protocol {
				return errors.Join(err, errors.New("managed review ordinal or retry predecessor differs from the recorded history"))
			}
			v := attempt.Verdict
			switch {
			case attempt.Elapsed == nil:
				if v != (reviewVerdict{}) {
					return errors.New("unreconciled managed review has a host verdict")
				}
			case v.RawSHA256 != "":
				if !proposalDigest.MatchString(v.RawSHA256) || v.Outcome != "" ||
					v.Rejection != (reviewRejection{}) && !v.Rejection.valid() {
					return errors.New("invalid managed report verdict")
				}
			case v.Rejection != (reviewRejection{}) || v.Outcome != "blocked" && v.Outcome != "timeout" && v.Outcome != "interrupted":
				return errors.New("managed review lacks a verified report or native failure")
			}
		}
		if i+1 < len(a.Reviews) && !slot.Attempts[len(slot.Attempts)-1].Verdict.accepted() {
			return errors.New("managed review advanced before host acceptance")
		}
	}
	return nil
}

type rejectedReviewSummary struct {
	Ordinal        int             `json:"ordinal"`
	Rejection      reviewRejection `json:"diagnostic"`
	Evidence       string          `json:"evidence"`
	EvidenceSHA256 string          `json:"evidence_sha256"`
	RawSHA256      string          `json:"raw_sha256"`
}

func (r *jobExecution) recordReviewSummary(e reviewEntry, summary reviewSummary, verdict reviewVerdict) {
	if e.index < len(r.reviewSummaries) {
		summary.Rejected = r.reviewSummaries[e.index].Rejected
		r.reviewSummaries = r.reviewSummaries[:e.index]
	}
	if verdict.Rejection.valid() {
		summary.Rejected = append(summary.Rejected, rejectedReviewSummary{
			Ordinal: e.protocol().Ordinal, Rejection: verdict.Rejection, Evidence: summary.Evidence,
			EvidenceSHA256: summary.EvidenceSHA256, RawSHA256: verdict.RawSHA256,
		})
		summary.State = "incomplete"
	}
	r.reviewSummaries = append(r.reviewSummaries, summary)
}
