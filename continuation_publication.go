package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
)

const continuationPublicationFile = "publication.json"
const continuationCollectionFile = "managed-collection.json"

type continuationDraft struct {
	RepositoryID int64  `json:"repository_id"`
	Number       int64  `json:"number"`
	NodeID       string `json:"node_id"`
	URL          string `json:"url"`
}

type continuationObservation struct {
	Draft             continuationDraft `json:"draft"`
	Repository        string            `json:"repository"`
	BaseRepositoryID  int64             `json:"base_repository_id"`
	TopicRepositoryID int64             `json:"topic_repository_id"`
	BaseRef           string            `json:"base_ref"`
	TopicRef          string            `json:"topic_ref"`
	DefaultRef        string            `json:"default_ref"`
	Base              string            `json:"base"`
	Topic             string            `json:"topic"`
	GitBase           string            `json:"git_base"`
	GitTopic          string            `json:"git_topic"`
	State             string            `json:"state"`
	IsDraft           bool              `json:"is_draft"`
}

func (o continuationObservation) check(draft continuationDraft, dest draftIntent, base, head string) error {
	if draft.RepositoryID <= 0 || draft.Number <= 0 || !nonblank(draft.NodeID) ||
		draft.URL != fmt.Sprintf("https://%s/pull/%d", dest.Repository, draft.Number) ||
		o.Draft != draft || o.Repository != dest.Repository || o.BaseRepositoryID != draft.RepositoryID ||
		o.TopicRepositoryID != draft.RepositoryID || o.BaseRef != dest.BaseRef || o.TopicRef != dest.TopicRef ||
		!strings.HasPrefix(o.DefaultRef, "refs/heads/") || o.DefaultRef == "refs/heads/" ||
		o.DefaultRef == dest.TopicRef || dest.BaseRef == dest.TopicRef || o.State != "open" || !o.IsDraft ||
		o.Base != base || o.GitBase != base || o.Topic != head || o.GitTopic != head {
		return errors.New("Git and GitHub must agree on the pinned open draft, repository, exact base and topic")
	}
	return nil
}

type continuationCollection struct {
	Mode           string         `json:"mode"`
	Result         deliveryResult `json:"result"`
	StoreIdentity  string         `json:"store_identity"`
	EvidenceSHA256 string         `json:"evidence_sha256,omitempty"`
}

type continuationAuthority struct {
	HandoffSHA256          string          `json:"handoff_sha256"`
	Decision               string          `json:"decision"`
	DraftReviewSHA256      string          `json:"draft_review_sha256"`
	Binding                proposalBinding `json:"binding"`
	OwnerResponse          string          `json:"owner_response"`
	OwnerEvidence          string          `json:"owner_evidence"`
	Destination            draftIntent     `json:"destination"`
	AllowsTopicFastForward bool            `json:"allows_topic_fast_forward"`
	Restricted             bool            `json:"restricted"`
}

type continuationPublication struct {
	Version     int                          `json:"version"`
	Authority   continuationAuthority        `json:"authority"`
	Destination draftIntent                  `json:"destination"`
	Draft       continuationDraft            `json:"draft"`
	Confirmed   continuationObservation      `json:"confirmed_draft"`
	Collection  continuationCollection       `json:"collection"`
	Effects     []continuationOriginalEffect `json:"effects"`
	Outstanding bool                         `json:"outstanding"`
	Attempt     *continuationPushIntent      `json:"reviewed_continuation_intent,omitempty"`
	Disposition *continuationPushDisposition `json:"reviewed_continuation_disposition,omitempty"`
}

type continuationOriginalEffect struct {
	Kind            string                   `json:"kind"`
	Outcome         string                   `json:"outcome"`
	AuthoritySHA256 string                   `json:"authority_sha256"`
	Destination     draftIntent              `json:"destination"`
	Base            string                   `json:"base"`
	SpecCommit      string                   `json:"spec_commit"`
	Old             string                   `json:"old_topic,omitempty"`
	New             string                   `json:"new_topic"`
	Draft           *continuationObservation `json:"draft_observation,omitempty"`
	EvidenceSHA256  string                   `json:"evidence_sha256"`
	Evidence        string                   `json:"evidence"`
}

func (j continuationPublication) verifyOriginalEffects(dir string, p approvedPlan, candidate string) error {
	if len(j.Effects) < 2 {
		return errors.New("original delivery must have a confirmed topic push and draft creation")
	}
	for i, e := range j.Effects {
		kind := "edit"
		if i == 0 {
			kind = "push"
		}
		if i == 1 {
			kind = "create"
		}
		if e.Kind != kind || e.Outcome != "confirmed" || e.AuthoritySHA256 != continuationDigest(j.Authority) ||
			e.Destination != j.Destination || e.Base != p.BaseID || e.SpecCommit != p.CommitID ||
			!proposalDigest.MatchString(e.EvidenceSHA256) || e.New != candidate {
			return errors.New("original publication effect is ambiguous or differs from the original approval and destination")
		}
		if !filepath.IsLocal(e.Evidence) {
			return errors.New("original publication effect requires a private evidence locator")
		}
		data, err := readBoundedJobFile(dir, e.Evidence, true)
		if err != nil || digestBytes(data) != e.EvidenceSHA256 {
			return errors.Join(err, errors.New("original publication effect evidence changed"))
		}
		if e.Kind == "push" {
			if e.Old != "" || e.Draft != nil {
				return errors.New("original topic push must be the verified initial creation")
			}
			continue
		}
		if e.Old != candidate || e.Draft == nil {
			return errors.New("original draft effect must preserve the confirmed exact candidate")
		}
		if err := e.Draft.check(j.Draft, j.Destination, p.BaseID, candidate); err != nil {
			return err
		}
	}
	return nil
}

type continuationPushIntent struct {
	ReservationSHA256      string                  `json:"reservation_sha256"`
	Authority              continuationAuthority   `json:"authority"`
	Destination            draftIntent             `json:"destination"`
	OriginalJob            string                  `json:"original_job"`
	NewJob                 string                  `json:"new_job"`
	NewHandoffSHA256       string                  `json:"new_handoff_sha256"`
	OriginalTerminalSHA256 string                  `json:"original_terminal_sha256"`
	NewTerminalSHA256      string                  `json:"new_terminal_sha256"`
	OriginalCollection     continuationCollection  `json:"original_collection"`
	NewCollection          continuationCollection  `json:"new_collection"`
	Before                 continuationObservation `json:"before"`
	Base                   string                  `json:"base"`
	SpecCommit             string                  `json:"spec_commit"`
	SpecPath               string                  `json:"spec_path"`
	SpecEntry              string                  `json:"spec_entry"`
	SpecSHA256             string                  `json:"spec_sha256"`
	Old                    string                  `json:"old"`
	New                    string                  `json:"new"`
	Lease                  string                  `json:"lease"`
	Inspection             continuationInspection  `json:"lead_inspection"`
}

type continuationPushDisposition struct {
	IntentSHA256 string                  `json:"intent_sha256"`
	After        continuationObservation `json:"after"`
	Outcome      string                  `json:"outcome"`
	Reason       string                  `json:"reason,omitempty"`
}

func readContinuationPublication(dir string, p approvedPlan, candidate string) (continuationPublication, string, error) {
	var journal continuationPublication
	data, err := readBoundedJobFile(dir, continuationPublicationFile, true)
	if err != nil {
		return journal, "", err
	}
	if err := decodePlanningInput(bytes.NewReader(data), &journal); err != nil {
		return journal, "", err
	}
	destination, authorized := p.draftAuthority()
	a := journal.Authority
	if journal.Version != 1 || !authorized || p.Repair != nil || a.HandoffSHA256 != handoffDigest(p) ||
		a.Decision != p.Approval.Decision || a.Binding != p.Approval.Binding || !nonblank(a.OwnerResponse) ||
		a.Destination != journal.Destination || !filepath.IsLocal(a.OwnerEvidence) ||
		a.DraftReviewSHA256 != string(p.Approval.DraftReviewSHA256) ||
		!a.AllowsTopicFastForward || a.Restricted || journal.Outstanding || journal.Attempt != nil || journal.Disposition != nil ||
		len(journal.Effects) == 0 {
		return journal, "", errors.New("original exact draft authority or confirmed quiescent publication is missing")
	}
	response, err := readBoundedJobFile(dir, a.OwnerEvidence, true)
	if err != nil || string(response) != a.OwnerResponse {
		return journal, "", errors.Join(err, errors.New("original exact owner response is missing or changed"))
	}
	if destination != nil && *destination != journal.Destination {
		return journal, "", errors.New("recorded destination differs from the sealed draft intent")
	}
	if err := journal.Destination.validate(p.planningBrief); err != nil {
		return journal, "", err
	}
	if err := journal.Confirmed.check(journal.Draft, journal.Destination, p.BaseID, candidate); err != nil {
		return journal, "", err
	}
	if err := journal.verifyOriginalEffects(dir, p, candidate); err != nil {
		return journal, "", err
	}
	return journal, digestBytes(data), nil
}

// Production calls use the exact approved endpoint. Fixtures can provide a local
// Git endpoint and simulated PR service through an internal adapter.
type continuationRemote interface {
	observe(context.Context, draftIntent, continuationDraft) (continuationObservation, error)
	push(context.Context, draftIntent, planningGit, string, string) error
}

type hostContinuationRemote struct{}

func (hostContinuationRemote) observe(ctx context.Context, dest draftIntent, draft continuationDraft) (continuationObservation, error) {
	var o continuationObservation
	host, repo, _ := strings.Cut(dest.Repository, "/")
	var repository struct {
		ID            int64  `json:"id"`
		FullName      string `json:"full_name"`
		DefaultBranch string `json:"default_branch"`
	}
	if err := continuationAPI(ctx, host, "repos/"+repo, &repository); err != nil {
		return o, err
	}
	type side struct {
		Ref  string `json:"ref"`
		SHA  string `json:"sha"`
		Repo struct {
			ID       int64  `json:"id"`
			FullName string `json:"full_name"`
		} `json:"repo"`
	}
	var pr struct {
		Number int64  `json:"number"`
		NodeID string `json:"node_id"`
		URL    string `json:"html_url"`
		State  string `json:"state"`
		Draft  bool   `json:"draft"`
		Base   side   `json:"base"`
		Head   side   `json:"head"`
	}
	if err := continuationAPI(ctx, host, fmt.Sprintf("repos/%s/pulls/%d", repo, draft.Number), &pr); err != nil {
		return o, err
	}
	o = continuationObservation{
		Draft:      continuationDraft{repository.ID, pr.Number, pr.NodeID, pr.URL},
		Repository: host + "/" + repository.FullName, State: pr.State, IsDraft: pr.Draft,
		BaseRepositoryID: pr.Base.Repo.ID, TopicRepositoryID: pr.Head.Repo.ID,
		BaseRef: "refs/heads/" + pr.Base.Ref, TopicRef: "refs/heads/" + pr.Head.Ref,
		DefaultRef: "refs/heads/" + repository.DefaultBranch, Base: pr.Base.SHA, Topic: pr.Head.SHA,
	}
	if pr.Base.Repo.FullName != repo || pr.Head.Repo.FullName != repo || repository.FullName != repo {
		return o, errors.New("GitHub base and head must belong to the pinned repository")
	}
	err := observeContinuationGit(ctx, dest, &o)
	return o, err
}

func observeContinuationGit(ctx context.Context, dest draftIntent, o *continuationObservation) error {
	data, err := continuationGit(ctx, planningGit{}, dest, "ls-remote", "--refs", "--exit-code", "--",
		dest.PushEndpoint, dest.BaseRef, dest.TopicRef)
	if err != nil {
		return err
	}
	for row := range strings.SplitSeq(strings.TrimSuffix(string(data), "\n"), "\n") {
		oid, ref, ok := strings.Cut(row, "\t")
		if !ok || !revisionPattern.MatchString(oid) {
			return errors.New("remote ref observation is malformed")
		}
		switch {
		case ref == dest.BaseRef && o.GitBase == "":
			o.GitBase = oid
		case ref == dest.TopicRef && o.GitTopic == "":
			o.GitTopic = oid
		default:
			return errors.New("duplicate or unexpected remote ref observation")
		}
	}
	return nil
}

func continuationAPI(ctx context.Context, host, path string, result any) error {
	cmd := boundedCommand(ctx, "", "gh", "api", "--hostname", host, "--method", "GET", path)
	cmd.Env = continuationHostEnv()
	data, err := continuationCommand(cmd)
	if err != nil {
		return fmt.Errorf("observe pinned GitHub identity: %w", err)
	}
	return json.Unmarshal(data, result)
}

func continuationHostEnv() []string {
	var env []string
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "GH_HOST=") && !strings.HasPrefix(v, "GH_REPO=") && !strings.HasPrefix(v, "GH_PROMPT_DISABLED=") {
			env = append(env, v)
		}
	}
	return append(env, "GH_PROMPT_DISABLED=1")
}

func (hostContinuationRemote) push(ctx context.Context, dest draftIntent, store planningGit, old, next string) error {
	_, err := continuationGit(ctx, store, dest, "push", "--porcelain", "--no-follow-tags", "--recurse-submodules=no",
		"--force-with-lease="+dest.TopicRef+":"+old, "--", dest.PushEndpoint, next+":"+dest.TopicRef)
	return err
}

func continuationGit(ctx context.Context, store planningGit, dest draftIntent, args ...string) ([]byte, error) {
	args = append([]string{"-c", "http.followRedirects=false", "-c", "push.followTags=false", "-c", "push.default=nothing"}, args...)
	env := []string{"GIT_ALLOW_PROTOCOL=" + dest.Transport}
	if dest.Transport == "ssh" {
		env = append(env, "GIT_SSH_COMMAND=ssh -F /dev/null -o BatchMode=yes -o StrictHostKeyChecking=yes")
	}
	spec := store.command(env, args...)
	cmd := boundedCommand(ctx, spec.Dir, spec.Path, spec.Args[1:]...)
	cmd.Env, cmd.Dir = spec.Env, spec.Dir
	return continuationCommand(cmd)
}

func continuationCommand(cmd *exec.Cmd) ([]byte, error) {
	var stdout bytes.Buffer
	cmd.Stdout = &diffLimit{Writer: &stdout, remaining: smallFileLimit}
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return stdout.Bytes(), nil
}

func verifyContinuationDelivery(ctx context.Context, store planningGit, p approvedPlan, candidate string) (string, error) {
	canonical, err := canonicalPath(store.dir)
	if err != nil || canonical != store.dir {
		return "", errors.New("delivery store must be canonical and private")
	}
	if err := store.checkPrivateObjectStore(composeObjectFormat(candidate)); err != nil {
		return "", err
	}
	get := func(args ...string) (string, error) { return implementationGitOutput(ctx, store.dir, args...) }
	ref, err := get("for-each-ref", "--format=%(objectname) %(refname) %(symref)")
	head, headErr := get("symbolic-ref", "--no-recurse", "HEAD")
	if err != nil || headErr != nil || ref != candidate+" "+p.branchRef()+" \n" || head != p.branchRef()+"\n" {
		return "", errors.New("delivery store does not point directly to the exact reviewed candidate")
	}
	if err := boundedImplementationGit(ctx, store.dir, io.Discard, "fsck", "--strict", "--full", "--no-reflogs", "--no-dangling", candidate); err != nil {
		return "", err
	}
	parents, err := get("rev-list", "--parents", "-n", "1", p.CommitID)
	diff, diffErr := get("diff-tree", "-r", "--no-commit-id", "--name-status", "-z", p.BaseID, p.CommitID)
	if err != nil || diffErr != nil || parents != p.CommitID+" "+p.BaseID+"\n" || diff != "A\x00"+p.SpecPath+"\x00" {
		return "", errors.New("original approval is not the sole spec change from the pinned base")
	}
	entry, err := composeSpecEntry(ctx, store.dir, p.binding(), p.CommitID)
	if err != nil {
		return "", err
	}
	return entry, verifyContinuationSpecHistory(get, p.CommitID, candidate, p.SpecPath, entry)
}

func writeContinuationCollection(store string, opts collectOptions, result deliveryResult) error {
	mode := "ordinary"
	if opts.forDraft {
		mode = "for-draft"
	}
	identity, err := continuationStoreIdentity(store, result.DeliveryGitDir)
	if err != nil {
		return err
	}
	return replaceJSON(store, continuationCollectionFile, ".continuation-collection-",
		continuationCollection{Mode: mode, Result: result, StoreIdentity: identity}, true)
}

func continuationStoreIdentity(path, destination string) (string, error) {
	data, err := readJobBytes(path, "config")
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		return "", errors.New("private delivery directory is missing")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", errors.New("private delivery identity is unavailable")
	}
	return continuationDigest([]string{destination, fmt.Sprint(stat.Dev), fmt.Sprint(stat.Ino), digestBytes(data)}), nil
}

func verifyContinuationCollection(dir string, p approvedPlan, proof continuationCollection, out jobOutcome) error {
	mode := "ordinary"
	if out.Outcome == ownerFindingsOutcome {
		mode = "for-draft"
	}
	var saved continuationCollection
	store := filepath.Join(dir, "delivery.git")
	if err := checkContinuationTemps(store); err != nil {
		return err
	}
	if err := readJobJSON(store, continuationCollectionFile, &saved); err != nil {
		if p.isContinuation() || !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := verifyOriginalCollectionCapture(dir, p, proof, out, mode); err != nil {
			return err
		}
		saved = proof
	}
	r := proof.Result
	identity, err := continuationStoreIdentity(store, store)
	if err != nil || saved != proof || proof.Mode != mode || identity != proof.StoreIdentity ||
		r.JobID != p.JobID || r.DeliveryGitDir != filepath.Join(dir, "delivery.git") ||
		r.TopicRef != p.branchRef() || r.Candidate != out.Candidate || r.Outcome != out.Outcome ||
		r.BaseID != p.BaseID || r.SpecCommit != p.CommitID || r.SpecPath != p.SpecPath ||
		r.SpecSHA256 != p.Approval.Binding.SHA256 || r.Validation != out.Validation ||
		r.EvidenceDir != out.EvidenceDir || r.CollectionDir != filepath.Join(out.EvidenceDir, "implementation-1", "collect") ||
		r.OwnerAcceptanceReceipt != "" {
		return errors.Join(err, errors.New("collection receipt does not bind the original evidence and delivery store"))
	}
	return nil
}

// Older originals have no automatic collection record. Require the
// contemporaneous private Lead capture and independently verified job evidence.
func verifyOriginalCollectionCapture(dir string, p approvedPlan, proof continuationCollection, out jobOutcome, mode string) error {
	var capture struct {
		Argv           []string       `json:"argv"`
		Exit           *int           `json:"exit"`
		Result         deliveryResult `json:"result"`
		StoreIdentity  string         `json:"store_identity"`
		TerminalSHA256 string         `json:"terminal_sha256"`
	}
	data, err := readBoundedJobFile(dir, "original-collection-evidence.json", true)
	want := []string{"wranglr", "job", "collect", p.JobID}
	if mode == "for-draft" {
		want = append(want, "--for-draft")
	}
	if err != nil || digestBytes(data) != proof.EvidenceSHA256 ||
		decodePlanningInput(bytes.NewReader(data), &capture) != nil || !slices.Equal(capture.Argv, want) ||
		capture.Exit == nil || *capture.Exit != 0 || capture.Result != proof.Result ||
		capture.StoreIdentity != proof.StoreIdentity || capture.TerminalSHA256 != continuationDigest(out) {
		return errors.Join(err, errors.New("older original requires the exact private successful collection capture and verified terminal evidence"))
	}
	return nil
}

type continuationInspection struct {
	OriginalJob        string                           `json:"original_job"`
	NewJob             string                           `json:"new_job"`
	Old                string                           `json:"old"`
	New                string                           `json:"new"`
	RepairDiffSHA256   string                           `json:"repair_diff_sha256"`
	OutgoingDiffSHA256 string                           `json:"outgoing_diff_sha256"`
	ScopeVerified      bool                             `json:"scope_verified"`
	ExposureVerified   bool                             `json:"exposure_verified"`
	ChecksPreserved    bool                             `json:"checks_preserved"`
	RemainingBlocker   bool                             `json:"remaining_blocker"`
	Dispositions       []continuationFindingDisposition `json:"dispositions"`
}

type continuationFindingDisposition struct {
	Selection        *continuationSelection `json:"review_finding,omitempty"`
	AcceptanceSHA256 string                 `json:"acceptance_sha256,omitempty"`
	Evidence         string                 `json:"evidence"`
}

func (i continuationInspection) check(ctx context.Context, store string, r continuationReservation) error {
	if i.OriginalJob != r.Decision.OriginalJob || i.NewJob != r.Job || i.Old != r.Decision.Candidate ||
		!i.ScopeVerified || !i.ExposureVerified || !i.ChecksPreserved || i.RemainingBlocker || len(i.Dispositions) == 0 {
		return errors.New("the Lead must explicitly inspect the exact continuation, outgoing history and finding repair")
	}
	if len(r.Decision.Findings) != 0 && len(i.Dispositions) != len(r.Decision.Findings) ||
		len(r.Decision.Findings) == 0 && len(i.Dispositions) != 1 {
		return errors.New("finding dispositions must cover exactly the assigned findings")
	}
	for n, d := range i.Dispositions {
		if !nonblank(d.Evidence) || d.AcceptanceSHA256 != r.Decision.AcceptanceSHA256 ||
			len(r.Decision.Findings) != 0 && (d.Selection == nil || !reflect.DeepEqual(*d.Selection, r.Decision.Findings[n])) ||
			len(r.Decision.Findings) == 0 && d.Selection != nil {
			return errors.New("Lead disposition lacks direct repair evidence for an assigned finding")
		}
	}
	for _, delta := range []struct{ base, digest string }{{i.Old, i.RepairDiffSHA256}, {r.Base, i.OutgoingDiffSHA256}} {
		hash, err := continuationPatchDigest(ctx, store, delta.base, i.New)
		if err != nil || hash != delta.digest {
			return errors.Join(err, errors.New("inspected commit history or patch changed"))
		}
	}
	return nil
}

func continuationPatchDigest(ctx context.Context, store, base, candidate string) (string, error) {
	data := &strings.Builder{}
	limit := &diffLimit{Writer: data, remaining: implementationByteLimit}
	err := boundedImplementationGit(ctx, store, limit, "log", "--reverse", "--format=fuller", "--patch",
		"--binary", "--no-ext-diff", "--no-textconv", "--no-color", base+".."+candidate, "--")
	return digestBytes([]byte(data.String())), err
}

func publishContinuation(ctx context.Context, i continuationInspection, remote continuationRemote) (continuationPushDisposition, error) {
	var result continuationPushDisposition
	dir, unlock, err := lockJob(i.OriginalJob)
	if err != nil {
		return result, err
	}
	defer unlock()
	if err := checkContinuationTemps(dir); err != nil {
		return result, err
	}
	original, err := readSealedJob(dir)
	if err != nil {
		return result, err
	}
	publication, pubSHA, err := readContinuationPublication(dir, original, i.Old)
	if err != nil {
		return result, err
	}
	var r continuationReservation
	if err := readJobJSON(dir, continuationFile, &r); err != nil {
		return result, err
	}
	if r.Version != 1 || r.OriginalHandoff != handoffDigest(original) || r.PublicationSHA256 != pubSHA ||
		r.Decision.OriginalJob != i.OriginalJob || r.Job != i.NewJob || r.Decision.Candidate != i.Old ||
		!proposalDigest.MatchString(r.Claim) || r.Closed == nil {
		return result, errors.New("publication requires the exact original reservation and spent continuation claim")
	}
	out, err := verifiedContinuationTerminal(ctx, dir, original, i.Old)
	if err != nil || continuationDigest(out) != r.TerminalSHA256 {
		return result, errors.Join(err, errors.New("original terminal evidence changed"))
	}
	if err := errors.Join(r.Decision.verifyFinding(ctx, dir, original, out),
		verifyContinuationCollection(dir, original, publication.Collection, out)); err != nil {
		return result, err
	}
	originalStore := planningGit{dir: filepath.Join(dir, "delivery.git"), bare: true}
	entry, err := verifyContinuationDelivery(ctx, originalStore, original, i.Old)
	if err != nil || entry != r.SpecEntry {
		return result, errors.Join(err, errors.New("original approved delivery entry changed"))
	}
	newDir, release, err := lockJob(i.NewJob)
	if err != nil {
		return result, err
	}
	defer release()
	p, err := readSealedJob(newDir)
	if err != nil {
		return result, err
	}
	if !p.isContinuation() || p.Repair.OriginalJob != i.OriginalJob || p.Repair.Reservation != r.ID ||
		p.RepairProof.IntentSHA256 != r.digest() || preparedDigest(p.preparedPlan) != r.Prepared ||
		handoffDigest(p) != r.Claim || p.BaseID != original.BaseID || p.CommitID != original.CommitID ||
		p.RepairProof.Start != i.Old || p.SpecPath != original.SpecPath ||
		p.Approval.Binding.SHA256 != original.Approval.Binding.SHA256 || p.Approval.Decision != original.Approval.Decision {
		return result, errors.New("new delivery is outside the original approval and continuation claim")
	}
	next, err := verifiedContinuationTerminal(ctx, newDir, p, i.New)
	if err != nil || next.Outcome != "reviews_complete_no_findings" ||
		r.Closed.TerminalSHA256 != continuationDigest(next) || r.Closed.HandoffSHA256 != handoffDigest(p) ||
		!reflect.DeepEqual(r.Closed.Consumption, *next.Consumption) ||
		r.Closed.Outcome != next.Outcome || r.Closed.Boundary != next.BoundaryState {
		return result, errors.Join(err, errors.New("continued candidate requires passing checks and complete finding-free reviews"))
	}
	var collected continuationCollection
	if err := readJobJSON(filepath.Join(newDir, "delivery.git"), continuationCollectionFile, &collected); err != nil {
		return result, err
	}
	if err := verifyContinuationCollection(newDir, p, collected, next); err != nil {
		return result, err
	}
	newStore := planningGit{dir: filepath.Join(newDir, "delivery.git"), bare: true}
	newEntry, err := verifyContinuationDelivery(ctx, newStore, p, i.New)
	if err != nil || newEntry != entry {
		return result, errors.Join(err, errors.New("continued delivery does not preserve the approved spec"))
	}
	get := func(args ...string) (string, error) { return implementationGitOutput(ctx, newStore.dir, args...) }
	if err := verifyContinuationSpecHistory(get, i.Old, i.New, p.SpecPath, entry); err != nil {
		return result, err
	}
	if err := i.check(ctx, newStore.dir, r); err != nil {
		return result, err
	}
	before, err := remote.observe(ctx, publication.Destination, publication.Draft)
	if err != nil {
		return result, err
	}
	if err := before.check(publication.Draft, publication.Destination, original.BaseID, i.Old); err != nil {
		return result, err
	}
	intent := continuationPushIntent{
		ReservationSHA256: r.digest(), Authority: publication.Authority, Destination: publication.Destination,
		OriginalJob: original.JobID, NewJob: p.JobID, NewHandoffSHA256: handoffDigest(p),
		OriginalTerminalSHA256: r.TerminalSHA256, NewTerminalSHA256: continuationDigest(next),
		OriginalCollection: publication.Collection, NewCollection: collected, Before: before,
		Base: r.Base, SpecCommit: r.SpecCommit, SpecPath: r.SpecPath, SpecEntry: entry, SpecSHA256: r.SpecSHA256,
		Old: i.Old, New: i.New, Lease: "--force-with-lease=" + publication.Destination.TopicRef + ":" + i.Old,
		Inspection: i,
	}
	publication.Attempt, publication.Outstanding = &intent, true
	if err := replaceJSON(dir, continuationPublicationFile, ".publication-", publication, true); err != nil {
		return result, fmt.Errorf("continuation push intent is uncertain: %w", err)
	}
	pushErr := remote.push(ctx, publication.Destination, newStore, i.Old, i.New)
	after, observeErr := remote.observe(ctx, publication.Destination, publication.Draft)
	stateErr := after.check(publication.Draft, publication.Destination, original.BaseID, i.New)
	afterEntry, specErr := verifyContinuationDelivery(ctx, newStore, p, i.New)
	if specErr == nil && afterEntry != entry {
		specErr = errors.New("continued spec entry changed after the topic effect")
	}
	result = continuationPushDisposition{IntentSHA256: continuationDigest(intent), After: after, Outcome: "confirmed"}
	if effectErr := errors.Join(pushErr, observeErr, stateErr, specErr); effectErr != nil {
		result.Outcome, result.Reason = "unresolved", effectErr.Error()
	} else {
		publication.Outstanding = false
	}
	publication.Disposition = &result
	saveErr := replaceJSON(dir, continuationPublicationFile, ".publication-", publication, true)
	if saveErr != nil {
		return result, fmt.Errorf("continuation push disposition is uncertain: %w", saveErr)
	}
	if result.Outcome == "unresolved" {
		return result, fmt.Errorf("continuation push is fenced: %s", result.Reason)
	}
	return result, nil
}
