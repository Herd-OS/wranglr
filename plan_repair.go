package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"unicode"
)

const repairRecordFile = "repair.json"

func (p preparedPlan) isContinuation() bool { return p.Repair != nil && p.Repair.ReviewedContinuation }

func (p preparedPlan) executionStart() string {
	if p.isContinuation() {
		return p.RepairProof.Start
	}
	return p.BaseID
}

func (p preparedPlan) revalidationOnly() bool { return p.Repair != nil && p.Repair.RevalidateOnly }

type repairInput struct {
	OriginalJob          string `json:"original_job"`
	Reservation          string `json:"reservation"`
	GitDir               string `json:"git_dir"`
	Ref                  string `json:"ref"`
	Diagnostic           string `json:"diagnostic"`
	RevalidateOnly       bool   `json:"revalidate_only"`
	ReviewedContinuation bool   `json:"managed_reviewed_continuation,omitempty"`
}

func (r repairInput) validate(publication bool) error {
	if publication || r.ReviewedContinuation && r.RevalidateOnly || !proposalDigest.MatchString(r.Reservation) || !filepath.IsAbs(r.GitDir) ||
		!strings.HasPrefix(r.Ref, "refs/heads/") || len(r.Diagnostic) > 4096 || strings.TrimSpace(r.Diagnostic) == "" ||
		strings.ContainsFunc(r.Diagnostic, func(c rune) bool {
			return c != '\n' && c != '\t' && (unicode.IsControl(c) || unicode.Is(unicode.Cf, c))
		}) {
		return errors.New("repair needs a reservation, private Git seed, bounded diagnostic and no independent publication authority")
	}
	return nil
}

type repairProof struct {
	PreDraft          bool                `json:"pre_draft_repair,omitempty"`
	LocalReviewRepair bool                `json:"local_review_repair,omitempty"`
	IntentSHA256      string              `json:"intent_sha256"`
	SpecPath          string              `json:"spec_path"`
	SpecSHA256        string              `json:"spec_sha256"`
	SpecMode          string              `json:"spec_mode"`
	Appendix          string              `json:"appendix"`
	Decision          string              `json:"decision"`
	Carried           planningConsumption `json:"carried"`
	Start             string              `json:"start,omitempty"`
	ReviewBaseline    string              `json:"review_baseline,omitempty"`
	ReviewTriage      string              `json:"review_triage,omitempty"`
}

func (p repairProof) valid(path string) bool {
	return p.SpecPath == path && proposalDigest.MatchString(p.IntentSHA256) && proposalDigest.MatchString(p.SpecSHA256) &&
		(p.SpecMode == "100644" || p.SpecMode == "100755") && revisionPattern.MatchString(p.Appendix) && strings.TrimSpace(p.Decision) != "" &&
		p.Carried.ActiveSeconds != nil && *p.Carried.ActiveSeconds >= 0 &&
		p.Carried.Corrections != nil && *p.Carried.Corrections >= 0
}

type repairRecord struct {
	Version       int             `json:"version"`
	HandoffSHA256 string          `json:"handoff_sha256"`
	Repository    string          `json:"repository"`
	RepositoryID  int64           `json:"repository_id"`
	PRNumber      int64           `json:"pr_number"`
	PRID          string          `json:"pr_id"`
	PRURL         string          `json:"pr_url"`
	Publication   string          `json:"publication_decision"`
	Attempts      []repairAttempt `json:"attempts"`
}

type repairTrigger struct {
	Head     string `json:"head"`
	Base     string `json:"base"`
	Category string `json:"category"`
}

type repairIntent struct {
	ID string `json:"id"`
	repairTrigger
	Decision            string              `json:"decision"`
	Evidence            string              `json:"evidence"`
	Carried             planningConsumption `json:"carried"`
	ValidationRemaining *int64              `json:"validation_remaining"`
	ReviewRemaining     *int64              `json:"review_remaining"`
	Seed                string              `json:"seed"`
	Input               repairInput         `json:"input"`
	Appendix            string              `json:"appendix"`
	AppendixDecision    string              `json:"appendix_decision"`
	SpecSHA256          string              `json:"spec_sha256"`
	SpecMode            string              `json:"spec_mode"`
}

type repairAttempt struct {
	repairIntent
	Job            string         `json:"job,omitempty"`
	PreparedSHA256 string         `json:"prepared_sha256,omitempty"`
	Claim          string         `json:"claim,omitempty"`
	Closed         *repairClosure `json:"closed,omitempty"`
}

type repairClosure struct {
	Evidence    string              `json:"evidence"`
	Consumption planningConsumption `json:"consumption"`
	Validation  *int64              `json:"validation_corrections"`
	Review      *int64              `json:"review_corrections"`
}

func (r repairRecord) check(original approvedPlan) error {
	intent, authorized := original.draftAuthority()
	if r.Version != 1 || !authorized || original.Repair != nil ||
		r.HandoffSHA256 != handoffDigest(original) || r.Repository == "" || r.RepositoryID <= 0 ||
		r.PRNumber <= 0 || r.PRID == "" || r.PRURL == "" || strings.TrimSpace(r.Publication) == "" || len(r.Attempts) == 0 {
		return errors.New("repair record does not bind an original published delivery and pull request")
	}
	if intent != nil && (r.Repository != intent.Repository || r.Publication != original.Approval.Decision) {
		return errors.New("repair repository and publication decision must match the original draft seal")
	}
	ids := make(map[string]bool)
	triggers := make(map[repairTrigger]bool)
	cap := *original.Limits.CorrectionsPerCategory
	ci, validation, review := cap, cap, cap
	active, planning := *original.Approval.Consumption.ActiveSeconds, *original.Approval.Consumption.Corrections
	for i, a := range r.Attempts {
		switch a.Category {
		case "ci":
			ci--
		case "integration":
			validation--
		case "revalidate":
		case "follow_up":
			if a.Input.RevalidateOnly || a.Seed != a.Head {
				return errors.New("follow-up requires an implementation assignment seeded at the exact observed topic")
			}
		default:
			return errors.New("unknown repair correction category")
		}
		if ids[a.ID] || triggers[a.repairTrigger] || !proposalDigest.MatchString(a.ID) {
			return errors.New("duplicate repair reservation or trigger")
		}
		ids[a.ID], triggers[a.repairTrigger] = true, true
		if ci < 0 || validation < 0 || (a.Closed == nil && i != len(r.Attempts)-1) ||
			!revisionPattern.MatchString(a.Head) || !revisionPattern.MatchString(a.Base) ||
			len(a.Head) != len(original.BaseID) || len(a.Base) != len(original.BaseID) ||
			strings.TrimSpace(a.Decision) == "" || strings.TrimSpace(a.Evidence) == "" ||
			a.ValidationRemaining == nil || *a.ValidationRemaining < 0 || *a.ValidationRemaining > validation ||
			a.ReviewRemaining == nil || *a.ReviewRemaining < 0 || *a.ReviewRemaining > review ||
			a.Carried.ActiveSeconds == nil || *a.Carried.ActiveSeconds < active ||
			*a.Carried.ActiveSeconds >= *original.Limits.ActiveSeconds ||
			a.Carried.Corrections == nil || *a.Carried.Corrections < planning ||
			*a.Carried.Corrections > min(*a.ValidationRemaining, *a.ReviewRemaining) ||
			(a.Claim != "" && (a.Job == "" || !proposalDigest.MatchString(a.Claim))) ||
			(a.Job != "" && !proposalDigest.MatchString(a.PreparedSHA256)) ||
			(a.Job == "" && a.PreparedSHA256 != "") {
			return errors.New("repair reservation is incomplete, ambiguous or exceeds the original allowance")
		}
		validation, review = *a.ValidationRemaining, *a.ReviewRemaining
		active, planning = *a.Carried.ActiveSeconds, *a.Carried.Corrections
		if closed := a.Closed; closed != nil {
			if strings.TrimSpace(closed.Evidence) == "" ||
				closed.Consumption.ActiveSeconds == nil || *closed.Consumption.ActiveSeconds < active ||
				*closed.Consumption.ActiveSeconds > *original.Limits.ActiveSeconds ||
				closed.Consumption.Corrections == nil || *closed.Consumption.Corrections < planning ||
				*closed.Consumption.Corrections > min(validation, review) ||
				closed.Validation == nil || *closed.Validation < 0 || *closed.Validation > min(validation, review) ||
				closed.Review == nil || *closed.Review < 0 || *closed.Review > min(validation, review) ||
				(a.Claim == "" && (*closed.Validation != 0 || *closed.Review != 0)) {
				return errors.New("closed repair has unknown or excessive consumption")
			}
			active, planning = *closed.Consumption.ActiveSeconds, *closed.Consumption.Corrections
			validation, review = validation-*closed.Validation, review-*closed.Review
		}
	}
	return nil
}

func (r repairRecord) intentDigest(index int) string {
	// Bind the pull request envelope, previous closed reservations and exact current intent.
	r.Attempts = slices.Clone(r.Attempts[:index+1])
	r.Attempts[index] = repairAttempt{repairIntent: r.Attempts[index].repairIntent}
	data, _ := json.Marshal(r)
	return digestBytes(data)
}

func withRepairRecord(id string, use func(string, approvedPlan, repairRecord) error) error {
	dir, unlock, err := lockJob(id)
	if err != nil {
		return err
	}
	defer unlock()
	if err := errors.Join(requireAbsent(dir, continuationFile), checkRoundEventPins(dir, nil)); err != nil {
		return errors.New("an existing Managed Compose continuation requires its own reconciliation")
	}
	original, err := readSealedJob(dir)
	if err != nil {
		return err
	}
	delivery, err := os.Lstat(filepath.Join(dir, "delivery.git"))
	if err != nil || !delivery.IsDir() {
		return errors.New("repair requires the original collected delivery")
	}
	var record repairRecord
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".repair-") {
			return errors.New("unfinished repair record update; preserve the reservation for inspection")
		}
	}
	if err := readJobJSON(dir, repairRecordFile, &record); err != nil {
		return fmt.Errorf("read original repair reservation: %w", err)
	}
	if err := record.check(original); err != nil {
		return err
	}
	return use(dir, original, record)
}

func prepareRepair(dir string, original approvedPlan, record repairRecord, brief planningBrief, setup verification, book cookbook, format string) (planningGit, *repairProof, error) {
	index := len(record.Attempts) - 1
	a := record.Attempts[index]
	if a.Closed != nil || a.ID != brief.Repair.Reservation || a.Job != "" || a.Input != *brief.Repair || a.Seed != brief.BaseID {
		return planningGit{}, nil, errors.New("repair requires the exact unused reservation and bound private seed")
	}
	if (a.Category == "revalidate" && !a.Input.RevalidateOnly) || (a.Category == "ci" && a.Input.RevalidateOnly) {
		return planningGit{}, nil, errors.New("linked repair mode differs from the reserved correction category")
	}
	want := original.planningBrief
	want.BaseID, want.PublicationAuthorized, want.Repair = brief.BaseID, false, brief.Repair
	want.DraftIntent = nil
	want.Limits.CorrectionsPerCategory = new(min(*a.ValidationRemaining, *a.ReviewRemaining))
	if !reflect.DeepEqual(want, brief) || !reflect.DeepEqual(original.Setup, setup) ||
		book.Config.Version != jobAgreement || !book.Config.implementationEnabled() || !book.Config.ImplementationReviews {
		return planningGit{}, nil, errors.New("repair brief or verified setup differs from the original approval and remaining allowance")
	}
	proof := &repairProof{IntentSHA256: record.intentDigest(index), SpecPath: original.SpecPath, SpecSHA256: a.SpecSHA256,
		SpecMode: a.SpecMode, Appendix: a.Appendix, Decision: a.Decision, Carried: a.Carried}
	seed := planningGit{dir: brief.Repair.GitDir, bare: true}
	if err := seed.checkRepairSnapshot(dir, brief, a.Head, format); err != nil {
		return planningGit{}, nil, err
	}
	if err := verifyRepairAppendix(seed, original, a, *proof); err != nil {
		return planningGit{}, nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	candidate, err := record.verifySpending(ctx, dir, original)
	if err != nil {
		return planningGit{}, nil, err
	}
	if _, err := seed.output("merge-base", "--is-ancestor", candidate, a.Head); err != nil {
		return planningGit{}, nil, fmt.Errorf("observed topic does not retain the original reviewed candidate %s: %w", candidate, err)
	}
	return seed, proof, nil
}

func verifyRepairAppendix(seed planningGit, original approvedPlan, a repairAttempt, proof repairProof) error {
	if !proof.valid(original.SpecPath) || len(a.Appendix) != len(a.Head) || strings.TrimSpace(a.AppendixDecision) == "" {
		return errors.New("repair reservation must pin the approved appendix commit, digest, mode and owner decision")
	}
	if _, err := seed.output("merge-base", "--is-ancestor", a.Appendix, a.Head); err != nil {
		return fmt.Errorf("repair appendix must be in the observed topic history: %w", err)
	}
	entry, err := seed.output("ls-tree", "-z", a.Appendix, "--", original.SpecPath)
	if err != nil || !strings.HasPrefix(entry, a.SpecMode+" blob ") {
		return errors.New("repair appendix must contain the approved regular blob mode")
	}
	hash := sha256.New()
	if err := seed.run(nil, hash, nil, "cat-file", "blob", a.Appendix+":"+original.SpecPath); err != nil ||
		fmt.Sprintf("%x", hash.Sum(nil)) != a.SpecSHA256 {
		return errors.New("repair appendix does not contain the approved raw spec bytes")
	}
	delivery := planningGit{dir: filepath.Join(original.directory(), "delivery.git"), bare: true}
	originalEntry, err := delivery.output("ls-tree", "-z", original.CommitID, "--", original.SpecPath)
	if err != nil || (!strings.HasPrefix(originalEntry, "100644 blob ") && !strings.HasPrefix(originalEntry, "100755 blob ")) {
		return errors.New("original delivery does not contain its sealed spec mode")
	}
	if (a.SpecSHA256 != original.Approval.Binding.SHA256 || !strings.HasPrefix(originalEntry, a.SpecMode+" blob ")) &&
		a.AppendixDecision == original.Approval.Decision {
		return errors.New("amended appendix requires a separate exact owner approval")
	}
	return nil
}

func verifiedRepairUsage(ctx context.Context, dir, id string) (jobOutcome, error) {
	expected := jobOutcome{jobRecordedOutcome: jobRecordedOutcome{JobID: id, EvidenceDir: filepath.Join(dir, jobAttemptDir)}}
	out, err := recoverJob(ctx, dir, expected, "status")
	if err != nil {
		return out, err
	}
	if out.Kind != "implementation" || out.CurrentStage != "finished" || out.CleanupPending ||
		(out.BoundaryState != "removed" && out.BoundaryState != "quiescent_retained") || out.ReservedSeconds != 0 ||
		out.Outcome == "ambiguous" || out.Outcome == "repair_pending" ||
		(out.Resolution != nil && out.Resolution.UnresolvedEffect != "") ||
		out.Consumption == nil || out.Consumption.ActiveSeconds == nil || out.Consumption.Corrections == nil ||
		out.ValidationCorrections == nil {
		return out, errors.New("repair requires reconciled native consumption and a known quiescent outcome")
	}
	return out, nil
}

func repairReviewUsage(out jobOutcome) int64 {
	if out.Resolution == nil {
		return 0
	}
	return int64(out.Resolution.Used)
}

func (r repairRecord) verifySpending(ctx context.Context, originalDir string, original approvedPlan) (string, error) {
	out, err := verifiedRepairUsage(ctx, originalDir, original.JobID)
	if err != nil || out.BoundaryState != "removed" || (out.Outcome != "reviews_complete_no_findings" && out.Outcome != resolutionDone) {
		return "", fmt.Errorf("verify original repair consumption and delivery: %w", errors.Join(err, errors.New("reviewed and removed original required")))
	}
	if !revisionPattern.MatchString(out.Candidate) || len(out.Candidate) != len(original.CommitID) {
		return "", errors.New("original reviewed outcome must identify the exact candidate")
	}
	first := r.Attempts[0]
	charge := int64(0)
	if first.Category == "integration" {
		charge = 1
	}
	if *first.Carried.ActiveSeconds < *out.Consumption.ActiveSeconds || *first.Carried.Corrections < *out.Consumption.Corrections ||
		*first.ValidationRemaining > *original.Limits.CorrectionsPerCategory-int64(*out.ValidationCorrections)-charge ||
		*first.ReviewRemaining > *original.Limits.CorrectionsPerCategory-repairReviewUsage(out) {
		return "", errors.New("repair reservation resets verified original consumption")
	}
	for i, prior := range r.Attempts[:len(r.Attempts)-1] {
		if prior.Job == "" {
			continue
		}
		if err := verifyClosedRepair(ctx, prior, original.JobID, r.intentDigest(i)); err != nil {
			return "", err
		}
	}
	return out.Candidate, nil
}

func verifyClosedRepair(ctx context.Context, prior repairAttempt, originalID, intentSHA256 string) error {
	if prior.Job == originalID {
		return errors.New("closed repair job refers to the original delivery")
	}
	dir, unlock, err := lockJob(prior.Job)
	if err != nil {
		return err
	}
	defer unlock()
	prepared, err := readJobPreparation(dir)
	if err != nil || prepared.Repair == nil || prepared.Repair.OriginalJob != originalID ||
		prepared.Repair.Reservation != prior.ID || prepared.RepairProof.IntentSHA256 != intentSHA256 ||
		preparedDigest(prepared) != prior.PreparedSHA256 {
		return errors.New("closed repair intent differs from its original prepared binding")
	}
	if prior.Claim == "" {
		return errors.Join(requireAbsent(dir, jobRecordFile), requireAbsent(dir, jobAttemptDir), checkRecordTemps(dir))
	}
	approved, err := readSealedJob(dir)
	if err != nil || approved.Repair == nil || approved.Repair.OriginalJob != originalID ||
		approved.Repair.Reservation != prior.ID || approved.RepairProof.IntentSHA256 != intentSHA256 ||
		handoffDigest(approved) != prior.Claim {
		return errors.New("closed repair does not match its sealed native claim")
	}
	out, err := verifiedRepairUsage(ctx, dir, prior.Job)
	if err != nil {
		return err
	}
	closed := prior.Closed
	if *closed.Consumption.ActiveSeconds < *out.Consumption.ActiveSeconds ||
		*closed.Consumption.Corrections < *out.Consumption.Corrections ||
		*closed.Validation != int64(*out.ValidationCorrections) || *closed.Review != repairReviewUsage(out) {
		return errors.New("closed repair does not reconcile verified native consumption")
	}
	return nil
}

func (g planningGit) checkRepairSnapshot(originalDir string, brief planningBrief, head, format string) error {
	canonical, err := canonicalPath(g.dir)
	if err != nil || canonical != g.dir || within(brief.Source, g.dir) || within(g.dir, brief.Source) ||
		within(filepath.Join(originalDir, "checkout"), g.dir) || within(filepath.Join(originalDir, "delivery.git"), g.dir) ||
		within(g.dir, originalDir) {
		return errors.New("repair seed must be a canonical independent Git directory")
	}
	if err := g.checkPrivateObjectStore(format); err != nil {
		return err
	}
	ref := brief.Repair.Ref
	if _, err := g.output("check-ref-format", ref); err != nil {
		return err
	}
	if _, err := g.output("symbolic-ref", "-q", "--no-recurse", ref); !gitExited(err, 1) {
		return errors.New("repair seed ref must be direct")
	}
	id, err := g.output("show-ref", "--verify", "--hash", ref)
	commit, commitErr := g.output("rev-parse", "--verify", brief.BaseID+"^{commit}")
	if err != nil || commitErr != nil || id != brief.BaseID+"\n" || commit != id {
		return errors.New("repair seed ref must point to the exact full commit ID")
	}
	if _, err := g.output("merge-base", "--is-ancestor", head, brief.BaseID); err != nil {
		return fmt.Errorf("repair seed does not retain the observed topic: %w", err)
	}
	return nil
}

func (g planningGit) checkPrivateObjectStore(format string) error {
	info, err := os.Lstat(g.dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return errors.New("repair seed Git directory must be private")
	}
	if err := filepath.WalkDir(g.dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && !entry.Type().IsRegular() {
			return fmt.Errorf("repair seed contains nonregular Git metadata at %q", path)
		}
		rel, err := filepath.Rel(g.dir, path)
		if err != nil {
			return err
		}
		switch rel {
		case "commondir", "gitdir", "worktrees", "shallow", "objects/info/alternates", "objects/info/http-alternates":
			return fmt.Errorf("repair seed contains external or incomplete Git metadata at %q", path)
		}
		if strings.HasSuffix(rel, ".promisor") {
			return errors.New("repair seed must contain the full history without a promisor store")
		}
		return nil
	}); err != nil {
		return err
	}
	// Read the file without includes before letting Git use this configuration.
	config, err := (planningGit{dir: g.dir}).output("config", "--file", filepath.Join(g.dir, "config"), "--no-includes", "--null", "--list")
	if err != nil {
		return err
	}
	for entry := range strings.SplitSeq(strings.TrimSuffix(config, "\x00"), "\x00") {
		key, _, _ := strings.Cut(entry, "\n")
		switch key {
		case "core.repositoryformatversion", "core.filemode", "core.bare", "core.logallrefupdates",
			"core.ignorecase", "core.precomposeunicode", "extensions.objectformat", "extensions.refstorage":
		default:
			return fmt.Errorf("repair seed has unsupported local Git configuration %q", key)
		}
	}
	bare, err := g.output("rev-parse", "--is-bare-repository")
	actualFormat, formatErr := g.objectFormat()
	if err != nil || formatErr != nil || bare != "true\n" || format != "" && actualFormat != format {
		return errors.New("repair seed must be bare and match the original Git object format")
	}
	return nil
}

func preparedDigest(p preparedPlan) string {
	data, _ := json.Marshal(p)
	return digestBytes(data)
}

func (p approvedPlan) repairAdmission(claim bool) error {
	if p.Repair == nil {
		return nil
	}
	if p.Repair.OriginalJob == p.JobID {
		return errors.New("repair job cannot reserve itself")
	}
	if p.isContinuation() {
		if claim {
			return p.verifyContinuationBinding(true)
		}
		return p.verifyRecordedContinuationClaim()
	}
	return withRepairRecord(p.Repair.OriginalJob, func(dir string, _ approvedPlan, record repairRecord) error {
		for i := range record.Attempts {
			a := &record.Attempts[i]
			if a.ID != p.Repair.Reservation {
				continue
			}
			if a.Closed != nil || a.Job != p.JobID || a.PreparedSHA256 != preparedDigest(p.preparedPlan) ||
				record.intentDigest(i) != p.RepairProof.IntentSHA256 {
				return errors.New("repair handoff does not match its original reservation and carried consumption")
			}
			digest := handoffDigest(p)
			if !claim && a.Claim == digest {
				return nil
			}
			if !claim || a.Claim != "" {
				return errors.New("repair reservation has no matching native claim or was already claimed")
			}
			a.Claim = digest
			return replaceJSON(dir, repairRecordFile, ".repair-", record, true)
		}
		return errors.New("original repair reservation is missing")
	})
}
