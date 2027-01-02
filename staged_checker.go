package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
)

const finalMode = "final_checks"

// The offline prepare operation only imports Git. It installs no skill,
// native credentials, author identity, model session or review capability.
func (g *composeGuestRun) prepareFinal(ctx context.Context) error {
	req := g.req.Job
	if req.Implementation == nil || !revisionPattern.MatchString(req.Implementation.Head) || req.Version != jobAgreement || req.Review != nil {
		return errors.New("invalid final checkout request")
	}
	head := req.Implementation.Head
	dir := g.checkout()
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	ref := "refs/heads/" + req.Branch
	if err := importComposeBundle(ctx, dir, filepath.Join(g.in, "approved.bundle"), composeObjectFormat(head), head+" "+ref+"\n"); err != nil {
		return err
	}
	if err := composeConfigureGit(ctx, dir, nil); err != nil {
		return err
	}
	if err := checkoutComposeRevision(ctx, dir, ref, head); err != nil {
		return err
	}
	if err := composeGitRun(ctx, dir, io.Discard, "merge-base", "--is-ancestor", req.executionStart(), head); err != nil {
		return err
	}
	if err := composeGitRun(ctx, dir, io.Discard, "fsck", "--full", "--strict"); err != nil {
		return err
	}
	config, err := os.ReadFile(filepath.Join(dir, ".git", "config"))
	if err != nil {
		return err
	}
	g.state = composeGuestState{Owner: g.req.Owner, Candidate: head, GitConfig: digestBytes(config), Prepared: jobPrepared{jobObservation: jobObservation{jobBinding: req.jobBinding}}}
	if g.req.Terminal != "" {
		if !proposalDigest.MatchString(g.req.Terminal) || req.Implementation.Identity == nil || len(g.req.TerminalPlan) == 0 || validateImplementationChecks(g.req.TerminalPlan) != nil {
			return errors.New("unbound terminal seed")
		}
		g.state.Terminal = g.req.Terminal
		g.state.TerminalPlan = g.req.TerminalPlan
		g.state.Identity = req.Implementation.Identity
		g.state.SpecEntry, err = composeSpecEntry(ctx, dir, req.jobBinding, req.Commit)
		if err != nil {
			return err
		}
		if err := g.verifyCandidate(ctx, head); err != nil {
			return err
		}
	}
	if err := g.verifyCheckout(ctx, dir, head, true); err != nil {
		return err
	}
	if err := g.save(); err != nil {
		return err
	}
	return saveJSON(g.out, "prepared.json", head)
}

type finalChecksReceipt struct {
	Intent  string                       `json:"intent_sha256"`
	Owner   string                       `json:"owner_sha256"`
	Checks  []implementationCheckReceipt `json:"checks"`
	Elapsed int64                        `json:"elapsed_ms"`
}

func (c composeRecipe) managedFinal(ctx context.Context, settings composeSettings, req jobRequest) (err error) {
	dir := filepath.Dir(req.EvidenceDir)
	var intent finalIntent
	if err := readJobJSON(dir, "intent.json", &intent); err != nil {
		return err
	}
	jobDir := filepath.Dir(filepath.Dir(dir))
	p, err := readSealedJob(jobDir)
	if err != nil {
		return err
	}
	if p.Stages == nil || p.JobID != req.JobID || p.stageDigest() != intent.Stages || handoffDigest(p) != intent.Handoff || dir != p.finalDir(intent.Cleanup) || !reflect.DeepEqual(intent.request(p), req) {
		return errors.New("unbound final checker request")
	}
	if err := errors.Join(requireAbsent(jobDir, finalStageName(intent.Cleanup)+".settled"), requireAbsent(dir, "result.json"), requireAbsent(req.ArtifactDir, "collected.json")); err != nil {
		return err
	}
	if err := intent.verify(ctx, p); err != nil {
		return err
	}
	if p.isLocalReviewRepair() && p.RepairProof.PreDraft {
		if err := intent.admitPending(ctx, p); err != nil {
			return err
		}
	}
	checks, err := composeConfig(settings).resolveImplementationChecks(p.FinalChecks)
	if err != nil || !reflect.DeepEqual(checks, p.Stages.Final) {
		return errors.New("frozen final commands changed")
	}
	e, release, err := c.lockOwner(req.EvidenceDir, req.JobID, settings, false)
	if err != nil {
		return err
	}
	defer release()
	if err := e.bindDaemon(ctx); err != nil {
		return err
	}
	if err := e.claim(finalMode); err != nil {
		return err
	}
	defer func() {
		clean, cancel := context.WithTimeout(context.Background(), operationTimeout)
		defer cancel()
		err = errors.Join(err, e.stopBoundary(clean, false, false))
		if err == nil {
			var receipt finalChecksReceipt
			if err = readJSON(req.ArtifactDir, "collected.json", &receipt); err == nil {
				receipt.Owner = continuationDigest(e.owner)
				err = saveJSON(req.ArtifactDir, "collected.json", receipt)
			}
		}
	}()
	if err := e.readiness(ctx); err != nil {
		return err
	}
	scratch, err := os.MkdirTemp(e.dir, "seed-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	wire := composeGuestRequest{Version: jobAgreement, Job: jobRequest{Version: jobAgreement, Mode: finalMode, jobBinding: req.jobBinding, Implementation: &implementationDispatch{Head: intent.Revision}}}
	if err := e.exchange(ctx, "prepare", wire, map[string]composeTransferFile{"approved.bundle": composeLocalFile(req.Bundle)}, scratch, map[string]int64{"prepared.json": smallFileLimit}); err != nil {
		return err
	}
	var prepared string
	if err := readJSON(scratch, "prepared.json", &prepared); err != nil || prepared != intent.Revision {
		return errors.New("checker imported a different head")
	}
	budget, err := composeEvidenceBudget(req.ArtifactDir, composeTransferLimit, smallFileLimit)
	if err != nil {
		return err
	}
	receipt := finalChecksReceipt{Intent: continuationDigest(intent)}
	for i, check := range checks {
		if err := intent.checkLaunch(p); err != nil {
			return err
		}
		wire.Position, wire.Check, wire.BudgetMS = i, check, intent.Seconds*1000-receipt.Elapsed
		if wire.BudgetMS <= 0 {
			return errors.New("final check time exhausted")
		}
		tmp, err := os.MkdirTemp(scratch, "check-")
		if err != nil {
			return err
		}
		r, elapsed, err := e.runCheck(ctx, wire, tmp, req.ArtifactDir, &budget)
		if err != nil {
			return err
		}
		if elapsed < 0 || elapsed > wire.BudgetMS {
			return errors.New("invalid final check timing")
		}
		receipt.Elapsed += elapsed
		receipt.Checks = append(receipt.Checks, r)
		code, err := r.normalExit()
		if err != nil {
			return err
		}
		if r.Status != "exit" || code == nil || *code != 0 {
			break
		}
	}
	return saveJSON(req.ArtifactDir, "collected.json", receipt)
}
