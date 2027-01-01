package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// The Lead copies these pins from the accepted delivery and reviewed policy.
// The live PR is only a comparison target. It cannot advance any of them.
type ciDelivery struct {
	Job         string            `json:"job"`
	Decision    string            `json:"decision"`
	Destination draftIntent       `json:"destination"`
	Store       string            `json:"delivery_git_dir"`
	PR          continuationDraft `json:"pr"`
	Draft       *bool             `json:"draft"`
	Original    string            `json:"original_base"`
	Base        string            `json:"accepted_base"`
	Head        string            `json:"source"`
	Policy      ciPolicy          `json:"policy"`
}
type ciPolicy struct {
	Profile    string            `json:"profile"`
	Checks     int64             `json:"checks_workflow_id"`
	App        int64             `json:"app_id"`
	Additional map[string]ciGate `json:"additional"`
	LogHosts   []string          `json:"log_hosts"`
	Deadline   time.Time         `json:"deadline"`
}
type ciGate struct {
	steps     []string
	aggregate bool
	parent    string
	Workflow  int64  `json:"workflow_id"`
	Path      string `json:"path"`
	Digest    string `json:"sha256"`
	Pin       string `json:"checkout_pin"`
	Direct    bool   `json:"direct_head"`
	Project   string `json:"project_step"`
}
type ciEvidence struct {
	RevisionKind                                                    string
	Gate, Job, Status, Conclusion, Reason, Tested, Kind, Diagnostic string
	Workflow, Run, Attempt, Suite, Check, ID                        int64
	Path, Details                                                   string
}
type ciResult struct {
	Job, Decision, OriginalBase, AcceptedBase string
	App                                       int64
	PR                                        continuationDraft
	Source                                    string
	ReadAt                                    time.Time
	Gates                                     []ciEvidence
	Disposition, Next                         string
}
type ciReads struct {
	now    func() time.Time
	sleep  func(time.Duration)
	api    publicationRead
	refs   func(context.Context, draftIntent, *continuationObservation) error
	rollup func(context.Context, ciDelivery) ([]byte, error)
	log    func(context.Context, ciDelivery, int64) ([]byte, error)
}
type ciObserver struct {
	ciDelivery
	ciReads
	end        time.Time
	requests   int
	host, repo string
	gates      map[string]ciGate
	cache      map[string]json.RawMessage
	known      map[string]bool
}

const (
	linuxGate    = "go (ubuntu-latest)"
	macGate      = "go (macos-latest)"
	checksPath   = ".github/workflows/checks.yml"
	checksDigest = "6f6f3f9d3adf3cb78b5f64de280b0693dd743bb8edc6ee262eeecb4b6b0b3653"
	checkoutPin  = "1af3b93b6815bc44a9784bd300feb67ff0d1eeb3"
)

var workflowPath = regexp.MustCompile(`^\.github/workflows/[A-Za-z0-9_-][A-Za-z0-9_.-]*\.ya?ml$`)

func (o *ciObserver) configure(follow bool) bool {
	d := o.Destination
	o.host, o.repo, _ = strings.Cut(d.Repository, "/")
	if d.validate(planningBrief{TopicBranch: strings.TrimPrefix(d.TopicRef, "refs/heads/")}) != nil || !nonblank(o.Job) || !nonblank(o.Decision) || !filepath.IsAbs(o.Store) ||
		o.PR.Number <= 0 || o.PR.RepositoryID <= 0 || !nonblank(o.PR.NodeID) || o.PR.URL != fmt.Sprintf("https://%s/pull/%d", d.Repository, o.PR.Number) ||
		o.Draft == nil || (!follow && !*o.Draft) || o.Policy.App <= 0 || len(o.Policy.Additional) > 24 {
		return false
	}
	for _, v := range []string{o.Head, o.Base, o.Original} {
		if !revisionPattern.MatchString(v) || len(v) != 40 {
			return false
		}
	}
	o.gates = map[string]ciGate{}
	o.known = map[string]bool{}
	switch o.Policy.Profile {
	case "wranglr":
		if o.Policy.Checks <= 0 {
			return false
		}
		for _, name := range []string{linuxGate, macGate, "plugin-check", "linux-0", "linux-1"} {
			o.gates[name] = checksGate(name, o.Policy.Checks)
		}
	case "generic":
		if o.Policy.Checks != 0 || len(o.Policy.Additional) == 0 {
			return false
		}
	default:
		return false
	}
	for name, g := range o.Policy.Additional {
		if _, exists := o.gates[name]; exists || !nonblank(name) || len(name) > 200 || g.Workflow <= 0 || !workflowPath.MatchString(g.Path) || !proposalDigest.MatchString(g.Digest) || !revisionPattern.MatchString(g.Pin) || len(g.Pin) != 40 {
			return false
		}
		if o.Policy.Profile == "wranglr" && (g.Workflow == o.Policy.Checks || g.Path == checksPath) {
			if g.Workflow != o.Policy.Checks || g.Path != checksPath || g.Digest != checksDigest || g.Pin != checkoutPin || !g.Direct || (name != "release-candidate (ubuntu-latest, linux_amd64)" && name != "release-candidate (macos-latest, darwin_arm64)") {
				return false
			}
			pinned := checksGate(name, o.Policy.Checks)
			if g.Project != "" && g.Project != pinned.Project {
				return false
			}
			g = pinned
		} else if !nonblank(g.Project) {
			return false
		}
		o.gates[name] = g
	}
	return true
}
func (o *ciObserver) read(f func(context.Context) error) error {
	left := o.end.Sub(o.now())
	o.requests++
	if left <= 0 || o.requests > 512 {
		return errors.New("CI read budget exhausted")
	}
	ctx, cancel := context.WithTimeout(context.Background(), min(left, 20*time.Second))
	defer cancel()
	err := f(ctx)
	if ctx.Err() != nil || !o.now().Before(o.end) {
		return errors.New("CI read deadline")
	}
	return err
}
func (o *ciObserver) get(path string, target any) bool {
	// Share pages and run records within one pass only. The verification pass
	// starts with an empty cache, as does every new polling round.
	data, ok := o.cache[path]
	if !ok {
		if o.read(func(ctx context.Context) error { return o.api(ctx, o.host, "repos/"+o.repo+"/"+path, &data) }) != nil {
			return false
		}
		if len(o.cache) < 96 {
			o.cache[path] = data
		}
	}
	return json.Unmarshal(data, target) == nil
}
func (o ciDelivery) checkLocalTopic(ctx context.Context) error {
	d := o.Destination
	for _, ref := range []string{d.BaseRef, d.TopicRef} {
		if _, err := implementationGitOutput(ctx, o.Store, "check-ref-format", ref); err != nil {
			return err
		}
	}
	head, err := implementationGitOutput(ctx, o.Store, "symbolic-ref", "--no-recurse", "HEAD")
	refs, refErr := implementationGitOutput(ctx, o.Store, "for-each-ref", "--format=%(objectname) %(refname) %(symref)", d.TopicRef)
	if err != nil || refErr != nil || head != d.TopicRef+"\n" || refs != o.Head+" "+d.TopicRef+" \n" {
		return errors.New("local topic moved")
	}
	return nil
}

func (o *ciObserver) bound() bool {
	d := o.Destination
	err := o.read(o.checkLocalTopic)
	if err != nil {
		return false
	}
	read := func(_ context.Context, host, path string, v any) error {
		return o.read(func(ctx context.Context) error {
			if pr, ok := v.(*publicationPull); ok {
				var p struct {
					publicationPull
					Flag *bool `json:"draft"`
				}
				if err := o.api(ctx, host, path, &p); err != nil || p.Flag == nil {
					return errors.New("missing PR state")
				}
				*pr = p.publicationPull
				pr.Draft = *p.Flag
				return nil
			}
			return o.api(ctx, host, path, v)
		})
	}
	live, _, err := readPublicationIdentity(context.Background(), d, o.PR, read, false)
	if err != nil || live.IsDraft != *o.Draft || o.read(func(ctx context.Context) error { return o.refs(ctx, d, &live) }) != nil {
		return false
	}
	return live.checkOpenPR(o.PR, d, o.Base, o.Head, *o.Draft) == nil
}
func (c cli) observeDraftCI(route string) int {
	var input struct {
		ciDelivery
		Route        string                 `json:"route"`
		Confirmation publicationDisposition `json:"confirmation"`
	}
	if err := decodePlanningInput(c.in, &input); err != nil {
		return c.report(err)
	}
	d := input.ciDelivery
	if input.Route != route || d.Draft == nil || input.Confirmation.Outcome != "confirmed" || input.Confirmation.After.Refs.checkOpenPR(d.PR, d.Destination, d.Base, d.Head, *d.Draft) != nil {
		return c.report(errors.New("missing confirmed final delivery for this route"))
	}
	if err := d.checkAuthority(route, input.Confirmation); err != nil {
		return c.report(err)
	}
	r := c.pollCI(d, route == "follow-up")
	return c.report(errors.Join(json.NewEncoder(c.out).Encode(r), r.problem()))
}
func (r ciResult) problem() error {
	if r.Disposition != "green" {
		return errors.New("CI incomplete: " + r.Next)
	}
	return nil
}
func (c cli) pollCI(d ciDelivery, follow bool) ciResult {
	reads := ciReads{time.Now, time.Sleep, continuationAPI, observeContinuationGit, readCIRollup, readCILog}
	if c.ciReads != nil {
		reads = *c.ciReads
	}
	o := ciObserver{ciDelivery: d, ciReads: reads, end: reads.now().Add(2 * time.Hour)}
	if limit := d.Policy.Deadline; !limit.IsZero() && limit.Before(o.end) {
		o.end = limit
	}
	r := ciResult{Job: d.Job, Decision: d.Decision, OriginalBase: d.Original, AcceptedBase: d.Base, App: d.Policy.App, PR: d.PR, Source: d.Head, Disposition: "unverified", Next: "Verify the authorized delivery and policy, then resume read-only observation with a fresh binding."}
	if !o.configure(follow) {
		return r
	}
	r.Gates = o.unverified("not observed before deadline")
	for round := 0; round < 241 && o.now().Before(o.end); round++ {
		o.requests = 0
		if !o.bound() {
			if !o.now().Before(o.end) {
				break
			}
			r.Disposition = "binding unavailable or changed"
			return r
		}
		r.Gates = o.batch(r.Gates)
		r.ReadAt = o.now()
		if !o.bound() || !o.bound() {
			for i := range r.Gates {
				if r.Gates[i].Kind != "unverified" && r.Gates[i].Kind != "pending" {
					r.Gates[i].invalidate("binding not rechecked after CI")
				}
			}
			if !o.now().Before(o.end) {
				break
			}
			r.Disposition = "binding unavailable or changed"
			return r
		}
		pending, failed := false, false
		for _, g := range r.Gates {
			if g.Kind == "pending" || g.Kind == "unverified" {
				pending = true
			} else if g.Kind != "success" {
				failed = true
			}
		}
		if failed {
			r.Disposition = "failed"
			r.Next = "Hand back the bound failure and gaps. Do not repair on this observation alone."
			if follow {
				r.Next = "Hand back the bound failure and gaps to the owner. Follow-up CI is read-only."
			} else {
				r.Next += " Apply existing final-head admission rules where eligible."
			}
			return r
		}
		if !pending {
			r.Disposition = "green"
			r.Next = "Report tested revisions separately from local checks."
			return r
		}
		if left := o.end.Sub(o.now()); left > 0 {
			o.sleep(min(left, 30*time.Second))
		}
	}
	r.Disposition = "deadline"
	return r
}

// Match the original decision while holding its lock, then release before polling.
// Neither a confirmation nor a successful read creates publication authority.
func (d ciDelivery) checkAuthority(route string, confirmation publicationDisposition) error {
	dir, release, err := lockJob(d.Job)
	if err != nil {
		return err
	}
	defer release()
	p, err := readSealedJob(dir)
	if err != nil || p.JobID != d.Job || p.Approval.Decision != d.Decision || p.BaseID != d.Original || p.Repair != nil || d.Destination.validate(p.planningBrief) != nil {
		return errors.New("delivery differs from sealed draft decision")
	}
	if err := errors.Join(checkContinuationTemps(dir), checkLocalDraftTemps(dir), d.observationGrant(dir, p)); err != nil {
		return err
	}
	data, err := readBoundedJobFile(dir, publicationFile, true)
	var j publicationJournal
	if err != nil || decodeJobJSONWithKeys(data, &j, true) != nil || len(j.Effects) < 3 || j.Prepared != nil || len(j.Reconciliations) != 0 {
		return errors.New("missing final publication history")
	}
	// The opening pair binds the numbered PR and immutable B. The host
	// fast-forward records its own accepted T before the effect.
	first := j.Effects[0].Intent
	_, pr, _, err := j.confirmedPairAt(p, d.Destination, first.New, digestBytes(data))
	if err != nil || pr != d.PR || first.Finalization != nil || j.Effects[1].Intent.Finalization != nil {
		return errors.New("publication differs from original draft")
	}
	for _, e := range j.Effects[2:] {
		if !d.confirmedUpdate(e, first) {
			return errors.New("unverified publication update")
		}
	}
	e := j.Effects[len(j.Effects)-1]
	i := e.Intent
	if continuationDigest(e.Disposition) != continuationDigest(confirmation) || i.New != d.Head ||
		i.Base != d.Base || i.Before.Refs.IsDraft != *d.Draft {
		return errors.New("confirmation differs from the final recorded update")
	}
	if route == "follow-up" {
		var record repairRecord
		if readJobJSON(dir, repairRecordFile, &record) != nil || record.check(p) != nil || record.Repository != d.Destination.Repository || record.Publication != d.Decision || (continuationDraft{record.RepositoryID, record.PRNumber, record.PRID, record.PRURL}) != d.PR {
			return errors.New("follow-up is not bound to the recorded PR")
		}
		n := len(record.Attempts) - 1
		last, c := record.Attempts[n], i.Continuation
		if last.Category != "follow_up" || last.Closed == nil || last.Claim == "" || last.Base != d.Base || last.Head != i.Old || c == nil || c.NewJob != last.Job || c.NewHandoffSHA256 != last.Claim || c.ReservationSHA256 != record.intentDigest(n) {
			return errors.New("missing closed follow-up assignment for final update")
		}
	} else if route != "draft" || !*d.Draft || i.Continuation != nil || i.StoreIdentity != first.StoreIdentity || i.Old != j.Effects[len(j.Effects)-2].Intent.New {
		return errors.New("not an ordinary draft update")
	}
	store, err := continuationStoreIdentity(d.Store, d.Store)
	if err != nil || store != i.StoreIdentity || !filepath.IsAbs(d.Store) {
		return errors.New("delivery store differs from publication")
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	if err := d.checkLocalTopic(ctx); err != nil {
		return err
	}
	entry, err := implementationGitOutput(ctx, p.Checkout, "ls-tree", "-z", p.CommitID, "--", p.SpecPath)
	if err != nil || entry != first.SpecEntry {
		return errors.New("publication differs from approved spec entry")
	}
	diff, err := continuationPatchDigest(ctx, d.Store, d.Base, d.Head)
	if o := i.Outgoing; err != nil || o == nil || o.Candidate != d.Head || o.DiffSHA256 != diff || !o.ScopeVerified || !o.ExposureVerified || !nonblank(o.InspectionDecision) {
		return errors.New("unverified outgoing delivery")
	}
	return nil
}

// Host updates can target an already-ready PR. Verify both observations
// here without broadening the draft-only publication writer's checks.
func (d ciDelivery) confirmedUpdate(e publicationEffect, original publicationIntent) bool {
	i, result := e.Intent, e.Disposition
	if result == nil || result.Outcome != "confirmed" || result.Reason != "" || result.IntentSHA256 != continuationDigest(i) ||
		i.JobID != original.JobID || i.HandoffSHA256 != original.HandoffSHA256 || i.Decision != original.Decision ||
		i.DraftReviewSHA256 != original.DraftReviewSHA256 || i.Destination != original.Destination ||
		i.SpecCommit != original.SpecCommit || i.SpecPath != original.SpecPath || i.SpecSHA256 != original.SpecSHA256 || i.SpecEntry != original.SpecEntry ||
		i.Kind != "push" || i.Finalization != nil || i.Create != nil || !proposalDigest.MatchString(i.StoreIdentity) ||
		!revisionPattern.MatchString(i.Base) || !revisionPattern.MatchString(i.Old) || !revisionPattern.MatchString(i.New) || i.Old == i.New {
		return false
	}
	before := i.Before.Refs
	return before.checkOpenPR(d.PR, d.Destination, i.Base, i.Old, before.IsDraft) == nil &&
		result.After.Refs.checkOpenPR(d.PR, d.Destination, i.Base, i.New, before.IsDraft) == nil
}

type legacyDraftAuthorization struct {
	Sealed bool                   `json:"sealed"`
	Owner  *legacyDraftOwnerGrant `json:"owner,omitempty"`
}

type legacyDraftOwnerGrant struct {
	Job        string `json:"job"`
	Base       string `json:"base"`
	Spec       string `json:"spec"`
	Scope      string `json:"scope"`
	Repository string `json:"repository"`
	Endpoint   string `json:"endpoint"`
	BaseRef    string `json:"base_ref"`
	TopicRef   string `json:"topic_ref"`
	Draft      bool   `json:"draft"`
	Update     bool   `json:"update"`
}

func (a legacyDraftAuthorization) matches(want legacyDraftOwnerGrant) bool {
	return a.Sealed && a.Owner != nil && *a.Owner == want
}

func (d ciDelivery) observationGrant(dir string, p approvedPlan) error {
	intent, authorized := p.draftAuthority()
	if !authorized || intent != nil && *intent != d.Destination {
		return errors.New("missing original draft grant")
	}
	if intent == nil {
		// A pre-seal owner grant is separate from the publication journal.
		// Require its exact decision reference in the original seal. S is
		// verified below against the bytes approved before it was committed.
		raw, err := readBoundedJobFile(dir, draftDecisionFile, true)
		var grant legacyDraftAuthorization
		dest := d.Destination
		want := legacyDraftOwnerGrant{Job: p.JobID, Base: p.BaseID, Spec: p.Approval.Binding.SHA256, Scope: "host delivery", Repository: dest.Repository, Endpoint: dest.PushEndpoint, BaseRef: dest.BaseRef, TopicRef: dest.TopicRef, Draft: true, Update: true}
		if err != nil || decodeJobJSONWithKeys(raw, &grant, true) != nil || !grant.matches(want) || continuationDigest(grant) != p.Approval.Decision {
			return errors.New("missing original pre-seal publication grant")
		}
	}
	if p.Approval.DraftOwnerResponse != "" {
		return modernDraftGrant(dir, p, draftInitialPush, draftCreate, draftFastForward)
	}
	// Older digest-bound approvals did not persist a separate owner response.
	// readSealedJob checked the original preparation and exact approval digest.
	spec, _, err := readPlanningFile(dir, filepath.Base(p.proposalPath(p.Approval.Binding.SHA256)))
	if err != nil || digestBytes(spec) != p.Approval.Binding.SHA256 {
		return errors.New("missing approved draft review")
	}
	return p.verifySpecCommit(p.CommitID, p.Approval.Binding.SHA256)
}
