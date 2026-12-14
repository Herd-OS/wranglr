package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const roundStoreName = "round-candidate.git"
const roundReceiptName = "managed-round-seed.json"
const roundEventPrefix = "managed-round-event-"

type roundOrigin struct {
	Job         string            `json:"job"`
	Handoff     string            `json:"handoff_sha256"`
	Grant       string            `json:"grant_sha256"`
	Publication string            `json:"publication_sha256"`
	Collection  string            `json:"collection_sha256"`
	Terminal    string            `json:"terminal_sha256"`
	Draft       continuationDraft `json:"draft"`
	Published   string            `json:"published"`
	SpecEntry   string            `json:"spec_entry"`
}

type roundReservation struct {
	ID       string               `json:"id"`
	Decision continuationDecision `json:"decision"`
	Carried  planningConsumption  `json:"carried"`
	Seed     string               `json:"seed"`
	SeedHash string               `json:"seed_sha256,omitempty"`
	Groups   []roundFindingGroup  `json:"groups,omitempty"`
}

type roundPrepared struct {
	Job    string `json:"job"`
	Digest string `json:"prepared_sha256"`
}

type roundClosed struct {
	Terminal continuationClosure `json:"terminal"`
	Revision string              `json:"revision,omitempty"`
	Seed     *roundSeedReceipt   `json:"seed,omitempty"`
}

type roundSeedReceipt struct {
	Origin          string   `json:"origin_sha256"`
	Ordinal         int      `json:"ordinal"`
	Claim           string   `json:"claim_sha256"`
	Revision        string   `json:"revision"`
	Terminal        string   `json:"terminal_sha256"`
	ApprovalBundle  string   `json:"approval_bundle_sha256"`
	CandidateBundle string   `json:"candidate_bundle_sha256"`
	Reports         []string `json:"report_sha256"`
	Store           string   `json:"store_identity"`
}

type roundEvent struct {
	Ordinal    int               `json:"ordinal"`
	Previous   string            `json:"previous_sha256"`
	Reserved   *roundReservation `json:"reserved,omitempty"`
	Prepared   *roundPrepared    `json:"prepared,omitempty"`
	Claim      string            `json:"claim_sha256,omitempty"`
	Closed     *roundClosed      `json:"closed,omitempty"`
	Inspection *roundInspection  `json:"inspection,omitempty"`
}

type continuationRounds struct {
	Version int          `json:"version"`
	Origin  roundOrigin  `json:"origin"`
	Events  []roundEvent `json:"events"`
}

type roundAttempt struct {
	ordinal     int
	reservation string
	reserved    *roundReservation
	prepared    *roundPrepared
	claim       string
	closed      *roundClosed
	inspection  *roundInspection
}

func (c continuationRounds) tip() string {
	if len(c.Events) == 0 {
		return continuationDigest(c.Origin)
	}
	return continuationDigest(c.Events[len(c.Events)-1])
}

func (c *continuationRounds) append(dir string, event roundEvent) error {
	event.Previous = c.tip()
	c.Events = append(c.Events, event)
	if _, err := c.attempts(); err != nil {
		return err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if len(raw) >= smallFileLimit {
		return errors.New("automatic round evidence exceeds the durable chain record limit")
	}
	// Pin the event before publishing the new prefix. A crash between these
	// writes fences the chain, as does restoring a shorter JSON snapshot.
	pin := fmt.Sprintf("%s%02d", roundEventPrefix, len(c.Events))
	if err := writeSyncedFile(filepath.Join(dir, pin), []byte(c.tip())); err != nil {
		return err
	}
	if err := syncDirectory(dir); err != nil {
		return err
	}
	return replaceJSON(dir, continuationFile, ".continuation-", c, true)
}

func (c continuationRounds) attempts() ([]roundAttempt, error) {
	bad := errors.New("automatic round history is incomplete, divergent or out of order")
	if c.Version != 2 || len(c.Events) == 0 || len(c.Events) > automaticRepairLimit*5 {
		return nil, bad
	}
	previous := continuationDigest(c.Origin)
	var attempts []roundAttempt
	var jobs []string
	for index, event := range c.Events {
		ordinal, stage := index/5+1, index%5
		if event.Ordinal != ordinal || event.Previous != previous {
			return nil, bad
		}
		previous = continuationDigest(event)
		if (event.Reserved != nil) != (stage == 0) || (event.Prepared != nil) != (stage == 1) ||
			(event.Claim != "") != (stage == 2) || (event.Closed != nil) != (stage == 3) ||
			(event.Inspection != nil) != (stage == 4) {
			return nil, bad
		}
		switch stage {
		case 0:
			if ordinal > 1 && attempts[ordinal-2].inspection.Decision != roundAdvance {
				return nil, bad
			}
			if !proposalDigest.MatchString(event.Reserved.ID) || event.Reserved.Decision.OriginalJob != c.Origin.Job ||
				!event.Reserved.Decision.AutomaticReviewRepair || event.Reserved.Decision.Rounds == nil {
				return nil, bad
			}
			r := *event.Reserved
			if ordinal > 1 {
				if len(r.Groups) != 0 {
					return nil, bad
				}
				r.Groups = attempts[ordinal-2].inspection.Groups
			} else if len(r.Groups) == 0 {
				return nil, bad
			}
			attempts = append(attempts, roundAttempt{ordinal: ordinal, reservation: previous, reserved: &r})
		case 1:
			if !validRoundJob(event.Prepared.Job) || event.Prepared.Job == c.Origin.Job ||
				slices.Contains(jobs, event.Prepared.Job) || !proposalDigest.MatchString(event.Prepared.Digest) {
				return nil, bad
			}
			jobs = append(jobs, event.Prepared.Job)
			attempts[ordinal-1].prepared = event.Prepared
		case 2:
			if !proposalDigest.MatchString(event.Claim) {
				return nil, bad
			}
			attempts[ordinal-1].claim = event.Claim
		case 3:
			if event.Closed.Terminal.HandoffSHA256 != attempts[ordinal-1].claim {
				return nil, bad
			}
			attempts[ordinal-1].closed = event.Closed
		case 4:
			attempts[ordinal-1].inspection = event.Inspection
		}
	}
	return attempts, nil
}

func validRoundJob(id string) bool {
	return len(id) > len("plan-") && id[:len("plan-")] == "plan-" && filepath.IsLocal(id) && filepath.Base(id) == id
}

func readContinuationRounds(dir string) (continuationRounds, []roundAttempt, error) {
	var c continuationRounds
	data, err := readBoundedJobFile(dir, continuationFile, true)
	if err != nil {
		return c, nil, err
	}
	if err := decodeJobJSONWithKeys(data, &c, true); err != nil {
		return c, nil, fmt.Errorf("decode automatic round history: %w", err)
	}
	a, err := c.attempts()
	if err != nil {
		return c, nil, err
	}
	return c, a, checkRoundEventPins(dir, c.Events)
}

func checkRoundEventPins(dir string, events []roundEvent) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	markers := make(map[string]string)
	for _, event := range events {
		if event.Reserved != nil {
			markers[roundPrepareMarker(event.Ordinal)] = continuationDigest(event)
		}
	}
	n := 0
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "managed-round-preparation-") {
			raw, err := readBoundedJobFile(dir, entry.Name(), true)
			want, ok := markers[entry.Name()]
			if err != nil || !ok || string(raw) != want {
				return errors.Join(err, errors.New("automatic round history has a divergent or orphaned preparation marker"))
			}
			continue
		}
		if !strings.HasPrefix(entry.Name(), roundEventPrefix) {
			continue
		}
		n++
		if n > len(events) || entry.Name() != fmt.Sprintf("%s%02d", roundEventPrefix, n) {
			return errors.New("automatic round history has a missing or orphaned event")
		}
		raw, err := readBoundedJobFile(dir, entry.Name(), true)
		if err != nil || string(raw) != continuationDigest(events[n-1]) {
			return errors.Join(err, errors.New("automatic round event differs from its durable pin"))
		}
	}
	if n != len(events) {
		return errors.New("automatic round history lacks its durable event pins")
	}
	return nil
}

func (a roundAttempt) binds(p approvedPlan, origin roundOrigin) bool {
	return a.prepared != nil && p.Repair != nil && p.RepairProof != nil &&
		p.Repair.OriginalJob == origin.Job && p.Repair.Reservation == a.reserved.ID &&
		a.prepared.Job == p.JobID && a.prepared.Digest == preparedDigest(p.preparedPlan) &&
		p.RepairProof.IntentSHA256 == a.reservation && p.RepairProof.ReviewBaseline == origin.Published &&
		p.RepairProof.Start == a.reserved.Decision.Candidate && p.Repair.GitDir == a.reserved.Seed &&
		p.Repair.Diagnostic == a.reserved.Decision.Assignment &&
		(a.claim == "" || a.claim == handoffDigest(p))
}
