package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
)

const (
	continuationCollectionFile   = "managed-collection.json"
	nonblockingCollectionPinFile = "managed-collection-pin.json"
	collectionModeMarker         = "# wranglr.collection-mode"
	nonblockingCollectionMode    = "\n" + collectionModeMarker + "=ordinary-nonblocking\n"
)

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
	return o.checkOpenPR(draft, dest, base, head, true)
}

func (o continuationObservation) checkOpenPR(draft continuationDraft, dest draftIntent, base, head string, wantDraft bool) error {
	if draft.RepositoryID <= 0 || draft.Number <= 0 || !nonblank(draft.NodeID) ||
		draft.URL != fmt.Sprintf("https://%s/pull/%d", dest.Repository, draft.Number) ||
		o.Draft != draft || o.Repository != dest.Repository || o.BaseRepositoryID != draft.RepositoryID ||
		o.TopicRepositoryID != draft.RepositoryID || o.BaseRef != dest.BaseRef || o.TopicRef != dest.TopicRef ||
		!strings.HasPrefix(o.DefaultRef, "refs/heads/") || o.DefaultRef == "refs/heads/" ||
		o.DefaultRef == dest.TopicRef || dest.BaseRef == dest.TopicRef || o.State != "open" || o.IsDraft != wantDraft ||
		o.Base != base || o.GitBase != base || o.Topic != head || o.GitTopic != head {
		return errors.New("Git and GitHub must agree on the pinned open draft, repository, exact base and topic")
	}
	return nil
}

type continuationCollection struct {
	RepairSHA256  string              `json:"pre_draft_repair_sha256,omitempty"`
	Nonblocking   *nonblockingReceipt `json:"nonblocking,omitempty"`
	Mode          string              `json:"mode"`
	Result        deliveryResult      `json:"result"`
	StoreIdentity string              `json:"store_identity"`
}

type nonblockingCollectionPin struct {
	Mode          string `json:"mode"`
	ReceiptSHA256 string `json:"receipt_sha256"`
}

type continuationPushIntent struct {
	ReservationSHA256      string                 `json:"reservation_sha256"`
	NewJob                 string                 `json:"new_job"`
	NewHandoffSHA256       string                 `json:"new_handoff_sha256"`
	OriginalTerminalSHA256 string                 `json:"original_terminal_sha256"`
	NewTerminalSHA256      string                 `json:"new_terminal_sha256"`
	OriginalCollection     continuationCollection `json:"original_collection"`
	NewCollection          continuationCollection `json:"new_collection"`
	Inspection             continuationInspection `json:"lead_inspection"`
	RoundTip               string                 `json:"round_tip_sha256,omitempty"`
	RoundCollectionSHA256  string                 `json:"round_collection_sha256,omitempty"`
	RoundInspection        *roundInspection       `json:"round_inspection,omitempty"`
}

// Production calls use the exact approved endpoint. Fixtures can provide a local
// Git endpoint and simulated PR service through an internal adapter.
type continuationRemote interface {
	observe(context.Context, draftIntent, continuationDraft) (continuationObservation, error)
	push(context.Context, draftIntent, planningGit, string, string) error
	observeCandidateAppendix(context.Context, publicationIntent) (string, error)
}

type hostContinuationRemote struct{}

func (hostContinuationRemote) observe(ctx context.Context, dest draftIntent, draft continuationDraft) (continuationObservation, error) {
	observed, _, err := observePublicationDraft(ctx, dest, draft)
	return observed, err
}

func (hostContinuationRemote) observeCandidateAppendix(ctx context.Context, intent publicationIntent) (string, error) {
	intent.SpecCommit = intent.New
	return observePublishedAppendix(ctx, intent, continuationAPI, true)
}

func observePublicationDraft(ctx context.Context, dest draftIntent, draft continuationDraft) (continuationObservation, publicationPull, error) {
	return readPublicationDraft(ctx, dest, draft, continuationAPI, false)
}

type publicationRead func(context.Context, string, string, any) error

func readPublicationDraft(ctx context.Context, dest draftIntent, draft continuationDraft, read publicationRead, retainRepository bool) (continuationObservation, publicationPull, error) {
	o, pr, err := readPublicationIdentity(ctx, dest, draft, read, retainRepository)
	if err == nil {
		err = observeContinuationGit(ctx, dest, &o)
	}
	return o, pr, err
}

func readPublicationIdentity(ctx context.Context, dest draftIntent, draft continuationDraft, read publicationRead, retainRepository bool) (continuationObservation, publicationPull, error) {
	var o continuationObservation
	var pr publicationPull
	host, repo, _ := strings.Cut(dest.Repository, "/")
	var repository struct {
		ID            int64  `json:"id"`
		FullName      string `json:"full_name"`
		DefaultBranch string `json:"default_branch"`
	}
	if err := read(ctx, host, "repos/"+repo, &repository); err != nil {
		return o, pr, err
	}
	if err := read(ctx, host, fmt.Sprintf("repos/%s/pulls/%d", repo, draft.Number), &pr); err != nil {
		if retainRepository {
			o.Draft.RepositoryID = repository.ID
			if repository.FullName != "" {
				o.Repository = host + "/" + repository.FullName
			}
			if repository.DefaultBranch != "" {
				o.DefaultRef = "refs/heads/" + repository.DefaultBranch
			}
			return o, publicationPull{}, err
		}
		return o, pr, err
	}
	o = continuationObservation{
		Draft:      continuationDraft{repository.ID, pr.Number, pr.NodeID, pr.URL},
		Repository: host + "/" + repository.FullName, State: pr.State, IsDraft: pr.Draft,
		BaseRepositoryID: pr.Base.Repo.ID, TopicRepositoryID: pr.Head.Repo.ID,
		BaseRef: "refs/heads/" + pr.Base.Ref, TopicRef: "refs/heads/" + pr.Head.Ref,
		DefaultRef: "refs/heads/" + repository.DefaultBranch, Base: pr.Base.SHA, Topic: pr.Head.SHA,
	}
	if pr.Base.Repo.FullName != repo || pr.Head.Repo.FullName != repo || repository.FullName != repo {
		return o, pr, errors.New("GitHub base and head must belong to the pinned repository")
	}
	return o, pr, nil
}

func observeContinuationGit(ctx context.Context, dest draftIntent, o *continuationObservation) error {
	dir, cleanup, err := hostTempDir("wranglr-remote-refs-")
	if err != nil {
		return err
	}
	defer cleanup()
	data, err := continuationGit(ctx, planningGit{dir: dir}, dest, "ls-remote", "--refs", "--exit-code", "--",
		dest.PushEndpoint, dest.BaseRef, dest.TopicRef)
	if err != nil {
		return err
	}
	return parseContinuationRefs(data, dest, o)
}

func parseContinuationRefs(data []byte, dest draftIntent, o *continuationObservation) error {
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
	if !store.bare {
		env = append(env, "GIT_CEILING_DIRECTORIES="+filepath.Dir(store.dir))
	}
	if dest.Transport == "https" {
		host, err := publicationGitHTTPSHost(dest)
		if err != nil {
			return nil, err
		}
		token, err := publicationHostToken(ctx, host)
		if err != nil {
			return nil, err
		}
		env = append(env, publicationGitHTTPSEnv(dest.PushEndpoint, token)...)
		args = append([]string{"-c", "http.proxy=", "-c", "http.sslVerify=true"}, args...)
	}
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

func writeContinuationCollection(store string, opts collectOptions, result deliveryResult, decision *nonblockingReceipt) error {
	mode := "ordinary"
	if opts.forDraft {
		mode = "for-draft"
	}
	if decision != nil {
		// The config digest binds this marker. Git ignores the comment, so
		// private store configuration and behavior are unchanged.
		config, err := os.OpenFile(filepath.Join(store, "config"), os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			return err
		}
		_, err = io.WriteString(config, nonblockingCollectionMode)
		if err := errors.Join(err, config.Close()); err != nil {
			return err
		}
	}
	identity, err := continuationStoreIdentity(store, result.DeliveryGitDir)
	if err != nil {
		return err
	}
	receipt := continuationCollection{Mode: mode, Result: result, StoreIdentity: identity, Nonblocking: decision}
	if decision != nil {
		decision.BindingSHA256 = receipt.nonblockingBinding()
	}
	if err := replaceJSON(store, continuationCollectionFile, ".continuation-collection-", receipt, true); err != nil {
		return err
	}
	if decision == nil {
		return nil
	}
	// The pin and receipt are staged and installed together with the store.
	// Verification checks the pin even when a receipt omits the decision.
	data, err := readBoundedJobFile(store, continuationCollectionFile, true)
	if err != nil {
		return err
	}
	pin := nonblockingCollectionPin{Mode: mode, ReceiptSHA256: digestBytes(data)}
	return replaceJSON(store, nonblockingCollectionPinFile, ".continuation-collection-pin-", pin, true)
}

func verifyNonblockingCollectionPin(store string, receipt continuationCollection, digest string) error {
	data, err := readBoundedJobFile(store, nonblockingCollectionPinFile, true)
	if errors.Is(err, os.ErrNotExist) && receipt.Nonblocking == nil {
		return nil // Historical collection receipts have no pin.
	}
	if err != nil {
		return fmt.Errorf("read nonblocking collection pin: %w", err)
	}
	var pin nonblockingCollectionPin
	if err := decodeJobJSONWithKeys(data, &pin, true); err != nil {
		return fmt.Errorf("decode nonblocking collection pin: %w", err)
	}
	if receipt.Nonblocking == nil || pin.Mode != receipt.Mode || pin.ReceiptSHA256 != digest {
		return errors.New("collection receipt differs from the installed nonblocking collection pin")
	}
	return nil
}

func continuationStoreIdentity(path, destination string) (string, error) {
	data, err := readJobBytes(path, "config")
	if err != nil {
		return "", err
	}
	return continuationStoreIdentityWithConfig(path, destination, data)
}

func continuationStoreIdentityWithConfig(path, destination string, config []byte) (string, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		return "", errors.New("private delivery directory is missing")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", errors.New("private delivery identity is unavailable")
	}
	return continuationDigest([]string{destination, fmt.Sprint(stat.Dev), fmt.Sprint(stat.Ino), digestBytes(config)}), nil
}

func verifyContinuationCollection(dir string, p approvedPlan, out jobOutcome) (continuationCollection, string, error) {
	return verifyCollectionReceipt(dir, p, out, false)
}

func verifyCollectionReceipt(dir string, p approvedPlan, out jobOutcome, initialDraft bool) (continuationCollection, string, error) {
	var receipt continuationCollection
	store := filepath.Join(dir, "delivery.git")
	if err := checkContinuationTemps(store); err != nil {
		return receipt, "", err
	}
	data, err := readBoundedJobFile(store, continuationCollectionFile, true)
	if err != nil {
		return receipt, "", fmt.Errorf("read exact collection receipt: %w", err)
	}
	if err := decodeJobJSONWithKeys(data, &receipt, true); err != nil {
		return receipt, "", fmt.Errorf("decode exact collection receipt: %w", err)
	}
	digest := digestBytes(data)
	if err := verifyNonblockingCollectionPin(store, receipt, digest); err != nil {
		return receipt, "", err
	}
	config, err := readJobBytes(store, "config")
	if err != nil {
		return receipt, "", err
	}
	markers := bytes.Count(config, []byte(collectionModeMarker))
	installedNonblocking := markers == 1 && bytes.HasSuffix(config, []byte(nonblockingCollectionMode))
	if (markers != 0 && !installedNonblocking) || installedNonblocking != (receipt.Nonblocking != nil) {
		return receipt, "", errors.New("collection receipt differs from the installed collection mode")
	}
	mode := "ordinary"
	if receipt.Nonblocking != nil {
		if !initialDraft || out.LastAttempt != 1 || out.Outcome != ownerFindingsOutcome || receipt.Nonblocking.BindingSHA256 != receipt.nonblockingBinding() {
			return receipt, "", errors.New("invalid nonblocking collection for this operation")
		}
		if err := requireAbsent(store, ownerAcceptanceReceiptFile); err != nil {
			return receipt, "", err
		}
	} else if out.Outcome == ownerFindingsOutcome {
		mode = "for-draft"
	}
	r := receipt.Result
	identity, err := continuationStoreIdentityWithConfig(store, store, config)
	if err != nil || receipt.RepairSHA256 != "" || receipt.Mode != mode || identity != receipt.StoreIdentity ||
		r.JobID != p.JobID || r.DeliveryGitDir != store ||
		r.TopicRef != p.branchRef() || r.Candidate != out.Candidate || r.Outcome != out.Outcome ||
		r.BaseID != p.BaseID || r.SpecCommit != p.CommitID || r.SpecPath != p.SpecPath ||
		r.SpecSHA256 != p.Approval.Binding.SHA256 || r.Validation != out.Validation ||
		r.EvidenceDir != out.EvidenceDir || r.CollectionDir != filepath.Join(out.EvidenceDir, fmt.Sprintf("implementation-%d", out.LastAttempt), "collect") ||
		r.OwnerAcceptanceReceipt != "" || r.Focused != out.Focused || r.Final != out.Final {
		return receipt, "", errors.Join(err, errors.New("collection receipt does not bind the original evidence and delivery store"))
	}
	return receipt, digest, nil
}

type continuationInspection struct {
	RoundTip           string                           `json:"round_tip_sha256,omitempty"`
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

func publishContinuation(ctx context.Context, i continuationInspection, remote continuationRemote) (publicationDisposition, error) {
	var result publicationDisposition
	if i.NewJob == i.OriginalJob {
		return result, errors.New("continuation requires a distinct linked job")
	}
	newDir, release, err := lockJob(i.NewJob)
	if err != nil {
		return result, err
	}
	defer release()
	dir, unlock, err := lockJob(i.OriginalJob)
	if err != nil {
		return result, err
	}
	defer unlock()
	if err := errors.Join(checkContinuationTemps(dir), requireAbsent(dir, managedDraftStopSummaryFile)); err != nil {
		return result, err
	}
	original, err := readSealedJob(dir)
	if err != nil {
		return result, err
	}
	if i.RoundTip != "" {
		return publishContinuationRound(ctx, dir, newDir, original, i, remote)
	}
	selected, err := selectOneOffUpdate(ctx, dir, newDir, original, i)
	if err != nil {
		return result, err
	}
	return selected.publish(ctx, dir, remote)
}

func selectOneOffUpdate(ctx context.Context, dir, newDir string, original approvedPlan, i continuationInspection) (reviewedUpdate, error) {
	var result reviewedUpdate
	publication, draft, pubSHA, err := readOriginalDraft(dir, original, i.Old)
	if err != nil {
		return result, err
	}
	r, err := readLegacyContinuation(dir)
	if err != nil {
		return result, err
	}
	if r.Version != 1 || r.OriginalHandoff != handoffDigest(original) || r.PublicationSHA256 != pubSHA ||
		r.Decision.OriginalJob != i.OriginalJob || r.Job != i.NewJob || r.Decision.Candidate != i.Old ||
		!proposalDigest.MatchString(r.Claim) || r.Closed == nil {
		return result, errors.New("publication requires the exact original reservation and spent continuation claim")
	}
	original, err = selectedPlan(original)
	if err != nil {
		return result, err
	}
	out, err := verifiedContinuationTerminal(ctx, original.executionDir(), original, i.Old)
	if err != nil || continuationDigest(out) != r.TerminalSHA256 {
		return result, errors.Join(err, errors.New("original terminal evidence changed"))
	}
	originalCollection, collectionSHA, err := verifyContinuationCollection(original.executionDir(), original, out)
	if err != nil || collectionSHA != r.CollectionSHA256 {
		return result, errors.Join(err, errors.New("original collection evidence changed"))
	}
	if err := r.Decision.verifyFinding(ctx, dir, original, out); err != nil {
		return result, err
	}
	originalStore := planningGit{dir: filepath.Join(original.executionDir(), "delivery.git"), bare: true}
	entry, err := verifyContinuationDelivery(ctx, originalStore, original, i.Old)
	if err != nil || entry != r.SpecEntry {
		return result, errors.Join(err, errors.New("original approved delivery entry changed"))
	}
	if err := publication.checkDelivery(ctx, originalCollection, entry); err != nil {
		return result, err
	}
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
	if original.Stages != nil {
		if err := p.verifyOneOffSeed(dir, r); err != nil {
			return result, err
		}
	}
	next, err := verifiedContinuationTerminal(ctx, newDir, p, i.New)
	if err != nil || next.Outcome != "reviews_complete_no_findings" ||
		r.Closed.TerminalSHA256 != continuationDigest(next) || r.Closed.HandoffSHA256 != handoffDigest(p) ||
		!reflect.DeepEqual(r.Closed.Consumption, *next.Consumption) ||
		r.Closed.Outcome != next.Outcome || r.Closed.Boundary != next.BoundaryState {
		return result, errors.Join(err, errors.New("continued candidate requires passing checks and complete finding-free reviews"))
	}
	if original.Stages != nil {
		closed, err := continuationClosureForOutcome(p, next)
		if err != nil || !reflect.DeepEqual(closed, *r.Closed) {
			return result, errors.New("continued closure changed")
		}
	}
	collected, _, err := verifyContinuationCollection(newDir, p, next)
	if err != nil {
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
	if original.stageDigest() != p.stageDigest() {
		return result, errors.New("continuation changed staged validation")
	}
	intent := originalPublicationIntent(original, originalCollection, entry)
	intent.Kind, intent.Old, intent.New = "push", i.Old, i.New
	intent.Continuation = &continuationPushIntent{
		ReservationSHA256: r.digest(), NewJob: p.JobID, NewHandoffSHA256: handoffDigest(p),
		OriginalTerminalSHA256: r.TerminalSHA256, NewTerminalSHA256: continuationDigest(next),
		OriginalCollection: originalCollection, NewCollection: collected, Inspection: i,
	}
	return reviewedUpdate{publication, draft, intent, p, next, newStore}, nil
}

// Selection is read-only so the intent gate can repeat it under the same
// job locks after the remote observation, without rerunning any checks.
type reviewedUpdate struct {
	journal  publicationJournal
	draft    continuationDraft
	intent   publicationIntent
	plan     approvedPlan
	terminal jobOutcome
	store    planningGit
}

func (u reviewedUpdate) publish(ctx context.Context, dir string, remote continuationRemote) (publicationDisposition, error) {
	var result publicationDisposition
	intent, p, next := u.intent, u.plan, u.terminal
	c := intent.Continuation
	var pass string
	var err error
	if p.Stages != nil {
		if next.RemainingSeconds == nil {
			return result, errors.New("missing final budget")
		}
		seconds, selection := *next.RemainingSeconds, continuationDigest(c.NewCollection)
		if c.RoundInspection != nil {
			if c.RoundInspection.PlanningSeconds == nil {
				return result, errors.New("missing round inspection time")
			}
			seconds -= *c.RoundInspection.PlanningSeconds
			selection = roundFinalSelection(c.NewCollection, c.RoundInspection)
		}
		if pass, err = ensureFinal(ctx, p, u.store.dir, next.Candidate, continuationDigest(next), selection, seconds, false, true); err != nil {
			return result, err
		}
		fresh, stop := metadataContext(checkerParent(ctx))
		defer stop()
		ctx = fresh
	}
	before, observeErr := remote.observe(ctx, intent.Destination, u.draft)
	if err := errors.Join(observeErr, before.check(u.draft, intent.Destination, intent.Base, intent.Old)); err != nil {
		return result, errors.Join(err, savePublicationBlocker(dir, before, err))
	}
	intent.Before = publicationObservation{Refs: before}
	return u.journal.perform(dir, intent, pass, func() (publicationObservation, error) {
		pushErr := remote.push(ctx, intent.Destination, u.store, intent.Old, intent.New)
		after, observeErr := remote.observe(ctx, intent.Destination, u.draft)
		afterEntry, specErr := verifyContinuationDelivery(ctx, u.store, p, intent.New)
		if specErr == nil && afterEntry != intent.SpecEntry {
			specErr = errors.New("continued spec entry changed after the topic effect")
		}
		var appendix string
		var appendixErr error
		if c.RoundTip != "" && observeErr == nil && after.check(u.draft, intent.Destination, intent.Base, intent.New) == nil {
			appendix, appendixErr = remote.observeCandidateAppendix(ctx, intent)
		}
		return publicationObservation{Refs: after, AppendixSHA256: appendix}, errors.Join(pushErr, observeErr, specErr, appendixErr)
	})
}
