package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
)

const planUsage = `Usage: wranglr plan prepare < brief.json
       wranglr plan prepare --managed-reviewed-continuation < decision.json
       wranglr plan prepare --managed-local-review-repair < decision.json
       wranglr plan review JOB_ID
       wranglr plan seal JOB_ID < approval.json

  prepare   Pin a private checkout to the approved base.
  review    Copy the proposed spec and return the binding for owner review.
  seal      Commit the exact approved spec and record the local handoff.

Results are JSON on stdout. See the packaged Lead skill's planning reference
for input fields and the owner approval workflow.
`

type planningReference struct {
	Identity string `json:"identity"`
	Revision string `json:"revision"`
}

type planningIdentity struct {
	AuthorName     string `json:"author_name"`
	AuthorEmail    string `json:"author_email"`
	CommitterName  string `json:"committer_name"`
	CommitterEmail string `json:"committer_email"`
}

type planningLimits struct {
	CorrectionsPerCategory *int64              `json:"corrections_per_category"`
	ActiveSeconds          *int64              `json:"active_seconds"`
	ValidationRepairs      validationAllowance `json:"validation_repairs,omitempty"`
}

func (l planningLimits) allowsPlanningCorrections(count *int64, setup verification, initial bool) bool {
	if count == nil || *count < 0 || l.CorrectionsPerCategory == nil || *l.CorrectionsPerCategory < 0 {
		return false
	}
	limit := *l.CorrectionsPerCategory
	// Managed's explicit zero bounds generic runtime corrections, not initial planning revisions.
	if initial && limit == 0 && setup.hasBoundManagedRunner() {
		limit = 2
	}
	return *count <= limit
}

type planningConsumption struct {
	Corrections   *int64 `json:"corrections"`
	ActiveSeconds *int64 `json:"active_seconds"`
}

type planningBrief struct {
	Source                string              `json:"source"`
	PhaseID               string              `json:"phase_id"`
	Design                planningReference   `json:"design"`
	Prerequisites         []planningReference `json:"prerequisites"`
	PRBaseRef             string              `json:"pr_base_ref"`
	BaseID                string              `json:"base_id"`
	DefaultRef            string              `json:"default_ref"`
	TopicBranch           string              `json:"topic_branch"`
	SpecFilename          string              `json:"spec_filename"`
	FinalChecks           finalSelection      `json:"final_checks,omitempty"`
	RequiredChecks        []string            `json:"required_checks"`
	GitIdentity           planningIdentity    `json:"git_identity"`
	Limits                planningLimits      `json:"limits"`
	PublicationAuthorized bool                `json:"publication_authorized"`
	DraftIntent           *draftIntent        `json:"draft_intent,omitempty"`
	Repair                *repairInput        `json:"repair,omitempty"`
}

type preparedPlan struct {
	Stages          *validationStages `json:"validation_stages,omitempty"`
	Version         int               `json:"version"`
	JobID           string            `json:"job_id"`
	Checkout        string            `json:"checkout"`
	SpecPath        string            `json:"spec_path"`
	GitConfigSHA256 string            `json:"git_config_sha256"`
	RepairProof     *repairProof      `json:"repair_proof,omitempty"`
	planningBrief
	Setup verification `json:"setup"`
}

type proposalBinding struct {
	StagesSHA256      string              `json:"validation_stages_sha256,omitempty"`
	JobID             string              `json:"job_id"`
	SpecPath          string              `json:"spec_path"`
	BaseID            string              `json:"base_id"`
	SHA256            string              `json:"sha256"`
	ValidationRepairs validationAllowance `json:"validation_repairs,omitempty"`
}

type reviewProposal struct {
	PreDraftLimitation    string                   `json:"pre_draft_repair_limitation,omitempty"`
	Stages                *validationStages        `json:"validation_stages,omitempty"`
	ValidationRepairScope string                   `json:"validation_repair_scope,omitempty"`
	LocalRepair           *localContinuationReview `json:"local_review_repair,omitempty"`
	Binding               proposalBinding          `json:"binding"`
	Copy                  string                   `json:"copy"`
	DraftReviewSHA256     string                   `json:"draft_review_sha256,omitempty"`
	PreDraft              *preDraftPolicy          `json:"pre_draft_repair,omitempty"`
	RoundPolicy           *draftRoundPolicy        `json:"automatic_repair_policy,omitempty"`
}

type planningApproval struct {
	LocalRepairSHA256  string              `json:"local_review_repair_sha256,omitempty"`
	Binding            proposalBinding     `json:"binding"`
	Decision           string              `json:"decision"`
	Consumption        planningConsumption `json:"consumption"`
	DraftReviewSHA256  draftReviewHash     `json:"draft_review_sha256,omitempty"`
	DraftOwnerResponse string              `json:"draft_owner_response,omitempty"`
}

type approvedPlan struct {
	successor bool
	preparedPlan
	Approval planningApproval `json:"approval"`
	CommitID string           `json:"commit_id"`
}

func (c cli) plan(args []string) int {
	if len(args) == 0 || (len(args) == 1 && (args[0] == "--help" || args[0] == "-h")) {
		fmt.Fprint(c.out, planUsage)
		return 0
	}
	restore, err := exportScratch()
	if err != nil {
		return c.report(err)
	}
	defer restore()
	switch {
	case len(args) == 2 && args[0] == "prepare" && args[1] == "--managed-reviewed-continuation":
		var decision continuationDecision
		if err := decodePlanningInput(c.in, &decision); err != nil {
			return c.report(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
		defer cancel()
		result, err := prepareContinuation(ctx, decision, hostContinuationRemote{})
		return c.planResult(result, err)
	case len(args) == 2 && args[0] == "prepare" && args[1] == "--managed-local-review-repair":
		var decision localContinuationDecision
		if err := decodePlanningInput(c.in, &decision); err != nil {
			return c.report(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
		defer cancel()
		result, err := prepareLocalContinuation(ctx, decision)
		return c.planResult(result, err)
	case len(args) == 1 && args[0] == "prepare":
		var brief planningBrief
		if err := decodePlanningInput(c.in, &brief); err != nil {
			return c.report(err)
		}
		result, err := preparePlan(brief)
		return c.planResult(result, err)
	case len(args) == 2 && (args[0] == "review" || args[0] == "seal"):
		job, closeJob, err := loadPlan(args[1])
		if err != nil {
			return c.report(err)
		}
		defer closeJob()
		if args[0] == "review" {
			result, err := job.review()
			return c.planResult(result, err)
		}
		var approval planningApproval
		if err := decodePlanningInput(c.in, &approval); err != nil {
			return c.report(err)
		}
		result, err := job.seal(approval)
		return c.planResult(result, err)
	default:
		fmt.Fprint(c.err, planUsage)
		return 2
	}
}

func (c cli) planResult(result any, err error) int {
	if err == nil {
		err = json.NewEncoder(c.out).Encode(result)
	}
	return c.report(err)
}

func decodePlanningInput(input io.Reader, value any) error {
	bounded := &io.LimitedReader{R: input, N: smallFileLimit + 1}
	var raw bytes.Buffer
	decoder := json.NewDecoder(io.TeeReader(bounded, &raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return fmt.Errorf("read planning JSON: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF || bounded.N == 0 {
		return errors.New("planning input must be one JSON document of at most 1 MiB")
	}
	if _, private := value.(*localContinuationDecision); private {
		if err := json.Unmarshal(raw.Bytes(), new(privateFindingFields)); err != nil {
			return err
		}
	}
	return validateJSONKeys(json.NewDecoder(&raw), false, foldJSONFieldName)
}

func (b *planningBrief) validate() error {
	if !filepath.IsAbs(b.Source) || !revisionPattern.MatchString(b.BaseID) || strings.TrimSpace(b.PhaseID) == "" {
		return errors.New("provide a canonical source checkout, full base ID, and phase ID")
	}
	for _, ref := range append([]planningReference{b.Design}, b.Prerequisites...) {
		if strings.TrimSpace(ref.Identity) == "" || strings.TrimSpace(ref.Revision) == "" {
			return errors.New("design and prerequisite references require identity and revision or confirmation")
		}
	}
	if b.RequiredChecks == nil {
		return errors.New("provide required_checks as an array, empty if no checks are required")
	}
	for _, check := range b.RequiredChecks {
		if strings.TrimSpace(check) == "" {
			return errors.New("required_checks entries must describe a check")
		}
	}
	for _, value := range []string{b.GitIdentity.AuthorName, b.GitIdentity.AuthorEmail, b.GitIdentity.CommitterName, b.GitIdentity.CommitterEmail} {
		if value == "" || value != strings.TrimSpace(value) || strings.ContainsAny(value, "<>\r\n\x00") {
			return errors.New("provide explicit Git author and committer names and emails")
		}
	}
	if !strings.HasSuffix(b.SpecFilename, ".md") || !filepath.IsLocal(b.SpecFilename) ||
		strings.ContainsAny(b.SpecFilename, "/\\\x00\r\n") {
		return errors.New("spec_filename must be a single new .md filename")
	}
	defaultCorrections, defaultSeconds := int64(2), int64(4*60*60)
	if b.Limits.CorrectionsPerCategory == nil {
		b.Limits.CorrectionsPerCategory = &defaultCorrections
	}
	if b.Limits.ActiveSeconds == nil {
		b.Limits.ActiveSeconds = &defaultSeconds
	}
	if *b.Limits.CorrectionsPerCategory < 0 || *b.Limits.ActiveSeconds <= 0 {
		return errors.New("limits require nonnegative corrections and positive active seconds")
	}
	if b.DraftIntent != nil {
		if b.PublicationAuthorized || b.Repair != nil {
			return errors.New("draft_intent is incompatible with legacy publication authority or linked repair")
		}
		if err := b.DraftIntent.validate(*b); err != nil {
			return err
		}
	}
	if b.Repair != nil {
		return b.Repair.validate(b.PublicationAuthorized)
	}
	return nil
}

func jobsDirectory() (string, error) {
	state, err := xdgPath("XDG_STATE_HOME", ".local/state")
	if err != nil {
		return "", err
	}
	return canonicalPath(filepath.Join(state, "wranglr", "jobs"))
}

func preparePlan(brief planningBrief) (preparedPlan, error) {
	if brief.Repair != nil && brief.Repair.ReviewedContinuation {
		return preparedPlan{}, errors.New("use the dedicated Managed Compose reviewed-continuation preparation mode")
	}
	if brief.PublicationAuthorized {
		return preparedPlan{}, errors.New("new preparations require publication_authorized: false; use draft_intent for draft review")
	}
	if err := brief.validate(); err != nil {
		return preparedPlan{}, err
	}
	source := planningGit{dir: brief.Source}
	var format string
	var err error
	if brief.Repair == nil {
		format, err = source.checkBase(brief)
	} else {
		format, err = source.objectFormat()
	}
	if err != nil {
		return preparedPlan{}, err
	}
	p, err := projectAt(brief.Source)
	if err != nil {
		return preparedPlan{}, err
	}
	setup, book, err := p.verified()
	if err != nil {
		return preparedPlan{}, fmt.Errorf("verify source cookbook: %w", err)
	}
	if err := book.Config.checkManagedPlan(brief); err != nil {
		return preparedPlan{}, err
	}
	jobs, err := jobsDirectory()
	if err != nil {
		return preparedPlan{}, err
	}
	if within(brief.Source, jobs) {
		return preparedPlan{}, errors.New("planning jobs must be outside the source checkout")
	}
	if brief.Repair == nil {
		// verified matched the personal kit and checkManagedPlan resolved the
		// checks. Bind the default only when creating a new initial proposal.
		if brief.Limits.ValidationRepairs == "" && setup.Runner == composeRunner {
			brief.Limits.ValidationRepairs = grantRepair
		}
		return createPlan(jobs, brief, setup, book, source, format, nil)
	}
	var job preparedPlan
	err = withRepairRecord(brief.Repair.OriginalJob, func(dir string, original approvedPlan, record repairRecord) error {
		seed, proof, err := prepareRepair(dir, original, record, brief, setup, book, format)
		if err != nil {
			return err
		}
		job, err = createPlan(jobs, brief, setup, book, seed, format, proof)
		if err != nil {
			return err
		}
		a := &record.Attempts[len(record.Attempts)-1]
		a.Job, a.PreparedSHA256 = job.JobID, preparedDigest(job)
		if err := replaceJSON(dir, repairRecordFile, ".repair-", record, true); err != nil {
			return fmt.Errorf("repair job %s binding is uncertain: %w", job.JobID, err)
		}
		return nil
	})
	return job, err
}

func createPlan(jobs string, brief planningBrief, setup verification, book cookbook, source planningGit, format string, proof *repairProof) (preparedPlan, error) {
	if err := os.MkdirAll(jobs, 0700); err != nil {
		return preparedPlan{}, err
	}
	dir, err := os.MkdirTemp(jobs, "plan-")
	if err != nil {
		return preparedPlan{}, err
	}
	job, err := initializePlan(dir, brief, setup, book, source, format, proof)
	if err != nil {
		return preparedPlan{}, errors.Join(err, os.RemoveAll(dir))
	}
	return job, nil
}

func initializePlan(dir string, brief planningBrief, setup verification, book cookbook, source planningGit, format string, proof *repairProof) (preparedPlan, error) {
	checkout := filepath.Join(dir, "checkout")
	if err := os.Mkdir(checkout, 0700); err != nil {
		return preparedPlan{}, err
	}
	job := preparedPlan{Version: 1, JobID: filepath.Base(dir), Checkout: checkout, planningBrief: brief, Setup: setup, RepairProof: proof}
	if job.DraftIntent != nil {
		job.Version = boundDraftSealVersion
	}
	stages, err := job.resolveStages(book.Config)
	if err != nil {
		return preparedPlan{}, err
	}
	job.Stages = stages
	start := brief
	start.BaseID = job.executionStart()
	if err := job.git().initialize(source, format, start); err != nil {
		return preparedPlan{}, err
	}
	config, _, err := readPlanningFile(checkout, ".git/config")
	if err != nil {
		return preparedPlan{}, err
	}
	job.GitConfigSHA256 = digestBytes(config)
	specDir := defaultSpecDir
	if book.Config.SpecDir != nil {
		specDir = *book.Config.SpecDir
	}
	// Validate the directory before joining so cleaning cannot hide a traversal.
	if err := validateRelativePath(checkout, specDir); err != nil {
		return preparedPlan{}, err
	}
	path, err := resolveSpecPath(checkout, filepath.Join(specDir, brief.SpecFilename))
	if err != nil {
		return preparedPlan{}, err
	}
	if _, err := os.Lstat(filepath.Join(checkout, path)); !job.isContinuation() && !errors.Is(err, os.ErrNotExist) {
		return preparedPlan{}, fmt.Errorf("spec path %q already exists or is inaccessible at the approved base", path)
	}
	job.SpecPath = path
	if proof != nil && path != proof.SpecPath {
		return preparedPlan{}, errors.New("repair spec path differs from the original approval")
	}
	if err := job.checkCheckout(job.executionStart(), ""); err != nil {
		return preparedPlan{}, err
	}
	if job.DraftIntent != nil {
		if err := saveJSON(dir, draftPreparationFile, preparedDigest(job)); err != nil {
			return preparedPlan{}, err
		}
	}
	if err := saveJSON(dir, "prepared.json", job); err != nil {
		return preparedPlan{}, err
	}
	return job, nil
}

func loadPlan(id string) (preparedPlan, func(), error) {
	dir, closeJob, err := lockJob(id)
	if err != nil {
		return preparedPlan{}, nil, err
	}
	job, err := readPreparedPlan(dir)
	if err != nil {
		closeJob()
		return preparedPlan{}, nil, err
	}
	return job, closeJob, nil
}

func lockJob(id string) (string, func(), error) {
	suffix, ok := strings.CutPrefix(id, "plan-")
	if !ok || suffix == "" || !filepath.IsLocal(id) || filepath.Base(id) != id {
		return "", nil, errors.New("invalid planning job ID")
	}
	jobs, err := jobsDirectory()
	if err != nil {
		return "", nil, err
	}
	dir, err := directChild(jobs, id)
	if err != nil {
		return "", nil, err
	}
	// Lock the job directory itself; there is no mutable lock path to replace.
	lock, err := os.Open(dir)
	if err != nil {
		return "", nil, err
	}
	closeJob := func() { lock.Close() }
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		closeJob()
		return "", nil, fmt.Errorf("planning job %s is busy: %w", id, err)
	}
	return dir, closeJob, nil
}

func readPreparedPlan(dir string) (preparedPlan, error) {
	var job preparedPlan
	if err := readJSON(dir, "prepared.json", &job); err != nil {
		return job, err
	}
	if job.isLocalReviewRepair() {
		prepared, err := readJobPreparation(dir)
		if err != nil {
			return preparedPlan{}, err
		}
		if !reflect.DeepEqual(prepared, job) {
			return preparedPlan{}, errors.New("private preparation changed during planning")
		}
		return prepared, nil
	}
	return job, job.validatePreparedPlan(dir)
}

func (p *preparedPlan) validatePreparedPlan(dir string) error {
	if (p.Version != 1 && (p.Version != boundDraftSealVersion || p.DraftIntent == nil)) ||
		p.JobID != filepath.Base(dir) || p.Checkout != filepath.Join(dir, "checkout") {
		return errors.New("preparation record does not match the planning job")
	}
	if p.Limits.CorrectionsPerCategory == nil || p.Limits.ActiveSeconds == nil {
		return errors.New("preparation record is missing persisted planning limits")
	}
	if (p.Repair == nil) != (p.RepairProof == nil) {
		return errors.New("preparation record is missing the repair input or proof")
	}
	if p.RepairProof != nil && !p.RepairProof.valid(p.SpecPath) {
		return errors.New("invalid prepared repair proof")
	}
	if p.isContinuation() && (!p.Setup.hasBoundManagedRunner() || !revisionPattern.MatchString(p.RepairProof.Start) ||
		len(p.RepairProof.Start) != len(p.BaseID) || p.RepairProof.Start == p.RepairProof.Appendix || p.RepairProof.Start == p.BaseID) {
		return errors.New("invalid continuation start or Managed Compose setup")
	}
	if p.RepairProof != nil && p.RepairProof.PreDraft && (!p.isLocalReviewRepair() || p.Limits.ValidationRepairs != "") {
		return errors.New("invalid pre-draft repair purpose or allowance")
	}
	if p.isLocalReviewRepair() && (!p.isContinuation() || p.DraftIntent != nil || p.PublicationAuthorized ||
		p.RepairProof.ReviewBaseline != "" || p.RepairProof.ReviewTriage == "" || *p.Limits.CorrectionsPerCategory != 0) {
		return errors.New("invalid local reviewed repair proof")
	}
	if proof := p.RepairProof; proof != nil && proof.ReviewBaseline != "" &&
		(!p.isContinuation() || !revisionPattern.MatchString(proof.ReviewBaseline) || len(proof.ReviewBaseline) != len(p.BaseID) ||
			proof.ReviewBaseline == p.BaseID || proof.ReviewBaseline == proof.Appendix || *p.Limits.CorrectionsPerCategory != 0) {
		return errors.New("invalid cumulative review baseline")
	}
	if p.RepairProof != nil && !p.isContinuation() && p.RepairProof.Start != "" {
		return errors.New("only a reviewed continuation may bind an execution start")
	}
	if err := p.planningBrief.validate(); err != nil {
		return err
	}
	return errors.Join(p.checkStageRecord(), p.checkDraftPreparation(dir))
}

func (p preparedPlan) directory() string { return filepath.Dir(p.Checkout) }
func (p preparedPlan) branchRef() string { return "refs/heads/" + p.TopicBranch }
func (p preparedPlan) git() planningGit  { return planningGit{dir: p.Checkout} }

func resolveSpecPath(checkout, path string) (string, error) {
	parent, err := confinedPath(checkout, filepath.Dir(path))
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(parent); err == nil && !info.IsDir() {
		return "", fmt.Errorf("spec directory %q must be a directory", parent)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	resolved, err := filepath.Rel(checkout, filepath.Join(parent, filepath.Base(path)))
	if err != nil {
		return "", err
	}
	for _, candidate := range []string{path, resolved} {
		for part := range strings.SplitSeq(candidate, string(filepath.Separator)) {
			if strings.EqualFold(part, ".git") {
				return "", errors.New("spec path enters Git metadata")
			}
		}
	}
	return resolved, nil
}
