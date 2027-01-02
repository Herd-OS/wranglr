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
	builtInChecks bool
	steps         []string
	aggregate     bool
	parent        string
	Workflow      int64  `json:"workflow_id"`
	Path          string `json:"path"`
	Digest        string `json:"sha256"`
	Pin           string `json:"checkout_pin"`
	Direct        bool   `json:"direct_head"`
	Project       string `json:"project_step"`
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
	checksDigest = "639c72922761ada911e8ee7e745f9e5065ec6537c5015efd4ba0305a60f7a9be"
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
		for _, name := range []string{linuxGate, macGate, "plugin-check", "linux-0", "linux-1", "macos-0", "macos-1"} {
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
	if input.Route != route || d.Draft == nil || input.Confirmation.Outcome != "confirmed" || input.Confirmation.After.Refs.checkOpenPR(d.PR, d.Destination, input.Confirmation.After.Refs.GitBase, d.Head, *d.Draft) != nil {
		return c.report(errors.New("missing confirmed final delivery for this route"))
	}
	var remote baseReader
	if c.ciReads == nil {
		remote = hostContinuationRemote{}
	}
	if err := d.checkAuthorityWithBase(route, input.Confirmation, remote); err != nil {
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

const ciUnverified = "Could not verify what CI tested"

func (c cli) pollCI(d ciDelivery, follow bool) ciResult {
	r := c.observeCI(d, follow)
	// Add the public explanation once, after polling. Keep the individual
	// causes intact across transient reads and deadline retries.
	gap := r.Disposition == "unverified"
	for i := range r.Gates {
		e := &r.Gates[i]
		if e.Kind == "unverified" {
			e.Reason = ciUnverified + ": " + e.Reason
			gap = true
		}
	}
	if gap {
		r.Next = ciUnverified + ". " + r.Next
	}
	return r
}

func (c cli) observeCI(d ciDelivery, follow bool) ciResult {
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
	return d.checkAuthorityWithBase(route, confirmation, nil)
}

func (d ciDelivery) checkAuthorityWithBase(route string, confirmation publicationDisposition, remote baseReader) error {
	dir, release, err := lockJob(d.Job)
	if err != nil {
		return err
	}
	defer release()
	p, err := readSealedJob(dir)
	if err != nil || p.JobID != d.Job || !nonblank(d.Decision) || p.BaseID != d.Original || p.Repair != nil || d.Destination.validate(p.planningBrief) != nil {
		return errors.New("delivery differs from sealed draft decision")
	}
	if err := errors.Join(checkContinuationTemps(dir), checkLocalDraftTemps(dir), requireAbsent(dir, managedDraftStopSummaryFile), requireAbsent(dir, publicationBlockerFile)); err != nil {
		return err
	}
	data, err := readBoundedJobFile(dir, publicationFile, true)
	var j publicationJournal
	if err != nil || decodeJobJSONWithKeys(data, &j, true) != nil || len(j.Effects) < 3 || j.Effects[0].Intent.Decision != d.Decision || j.Prepared != nil || len(j.Reconciliations) != 0 {
		return errors.New("missing final publication history")
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	if err := d.observationGrant(dir, p); err != nil {
		return err
	}
	return d.verifyPublication(ctx, dir, p, j, route, confirmation, remote)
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
	if !authorized || intent != nil && (*intent != d.Destination || p.Approval.Decision != d.Decision) {
		return errors.New("missing original draft grant")
	}
	if intent == nil {
		// Only the established owner-grant locators name files, even when
		// missing. All other historical decision references are opaque.
		file := draftDecisionFile
		if d.Decision == "owner-grant" || d.Decision == "owner-grant.json" {
			file = d.Decision
		}
		raw, err := readBoundedJobFile(dir, file, true)
		var owner legacyDraftOwnerGrant
		var saved legacyDraftAuthorization
		dest := d.Destination
		want := legacyDraftOwnerGrant{Job: p.JobID, Base: p.BaseID, Spec: p.CommitID, Scope: "host delivery", Repository: dest.Repository, Endpoint: dest.PushEndpoint, BaseRef: dest.BaseRef, TopicRef: dest.TopicRef, Draft: true, Update: true}
		standalone := decodeJobJSONWithKeys(raw, &owner, true) == nil && owner == want
		if err != nil || !standalone && (decodeJobJSONWithKeys(raw, &saved, true) != nil || !saved.matches(want)) {
			return errors.New("missing original pre-seal publication grant")
		}
	}
	if p.Approval.DraftOwnerResponse != "" || p.requiresDraftReviewPin() {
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
