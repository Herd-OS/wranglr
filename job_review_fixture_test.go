package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
)

func (f fakeBoundary) reviewTurn() int {
	req, dispatch := f.req, f.req.Review
	index := slices.Index(reviewPasses[:], dispatch.Pass)
	fault := f.fault()
	if requireAbsent(f.base, filepath.Base(f.ownership("destroy-fence"))) != nil ||
		f.implementationFenced("retain-fence", req.Attempt) {
		f.log("review-fenced", dispatch.Pass)
		return 9
	}
	var record jobExecution
	fixtureOK(readJobJSON(filepath.Dir(req.EvidenceDir), jobRecordFile, &record))
	fixtureOK(record.checkImplementationLedger())
	a := record.Implementation.Attempts[req.Attempt-1]
	if index < 0 || record.Stage != "review" || len(a.Reviews) != index+1 || a.Reviews[index].Seconds != req.Seconds ||
		a.Reviews[index].Identity != dispatch.reviewIdentity || a.Reviews[index].Elapsed != nil || !record.Implementation.ReviewsEnabled ||
		req.Mode != "review" || req.SessionID != "" || req.Implementation != nil || req.Integrity != "" ||
		!f.implementationFenced("writer-fence", req.Attempt) {
		panic("review dispatch lacked durable intent or inherited writer context")
	}
	if index == 1 && fault == "review-refusal" {
		return f.refuseImplementation("isolation")
	}
	for _, prior := range reviewPasses[:index] {
		if strings.Contains(req.Prompt, "wranglr_review_"+prior) || strings.Contains(req.Prompt, "fixture finding") {
			panic("earlier reviews leaked into a prompt")
		}
	}
	for _, asset := range []fileDigest{
		{dispatch.RoleFile, dispatch.Role.SHA256}, {dispatch.SkillFile, dispatch.Skill.SHA256},
		{req.Schema, dispatch.SchemaSHA256}, dispatch.ApprovedBundle, dispatch.CandidateBundle,
	} {
		if digestBytes(fixtureValue(os.ReadFile(asset.Path))) != asset.SHA256 {
			panic("changed review transfer source")
		}
	}
	if digestBytes([]byte(req.Prompt)) != dispatch.BriefSHA256 || !strings.Contains(req.Prompt, "wranglr_review_"+dispatch.Pass) {
		panic("wrong review brief")
	}
	for _, instruction := range []string{
		"complete requires gaps exactly []",
		"incomplete requires one or more actual unreviewed parts of the applicable scope, each with a reason",
		"Put out-of-scope observations and curated check limitations that did not leave applicable scope unreviewed in scope_covered or relevant findings",
		"Preserve the child's coverage and gaps",
		"Do not promote it to complete, drop gaps, or retry",
	} {
		if !strings.Contains(req.Prompt, instruction) {
			panic("review brief lacks coverage instruction: " + instruction)
		}
	}

	home := filepath.Join(f.dir, reviewOperation(dispatch.Pass))
	checks, view := filepath.Join(home, "checks"), filepath.Join(home, "source")
	fixtureOK(os.Mkdir(home, 0700))
	fixtureOK(os.Mkdir(checks, 0700))
	fixtureOK(os.Mkdir(view, 0700))
	var collection implementationCollection
	fixtureOK(readImplementationJSON(filepath.Join(filepath.Dir(req.ArtifactDir), "collect"), "collected.json", &collection))
	manifest := reviewManifest{dispatch.Candidate, dispatch.CollectionSHA256, collection.Checks, collection.Unrun}
	entries := fixtureValue(os.ReadDir(dispatch.CheckDir))
	for _, entry := range entries {
		copyFixtureFile(filepath.Join(dispatch.CheckDir, entry.Name()), filepath.Join(checks, entry.Name()))
	}
	g := planningGit{dir: view}
	fixtureValue(g.output("init", "--quiet", "--template=", "--object-format="+fixtureObjectFormat(req.Commit)))
	ref := "refs/heads/" + req.Branch
	for _, file := range []fileDigest{dispatch.ApprovedBundle, dispatch.CandidateBundle} {
		list := strings.Fields(fixtureValue(g.output("bundle", "unbundle", file.Path)))
		if len(list) != 2 || list[1] != ref {
			panic("unexpected review bundle refs")
		}
		fixtureValue(g.output("update-ref", ref, list[0]))
	}
	fixtureValue(g.output("symbolic-ref", "HEAD", ref))
	fixtureOK(os.MkdirAll(filepath.Join(view, ".git", "info"), 0700))
	fixtureOK(os.WriteFile(filepath.Join(view, ".git", "info", "attributes"), []byte(rawCheckoutAttributes), 0600))
	fixtureValue(g.output("read-tree", "--reset", "-u", dispatch.Candidate))
	ctx := f.observeContext()
	ctx.Private, ctx.Workdir, ctx.Checkout = filepath.Base(home), view, view
	observe := func() reviewObservation {
		manifestBytes := fixtureValue(os.ReadFile(filepath.Join(checks, reviewManifestFile)))
		var transferred reviewManifest
		fixtureOK(decodeJobJSON(manifestBytes, &transferred))
		if !reflect.DeepEqual(manifest, transferred) {
			panic("fixture check manifest changed")
		}
		fixtureOK(visitReviewStreams(transferred, func(name string, expected implementationStream) error {
			if !reflect.DeepEqual(fixtureImplementationStream(filepath.Join(checks, name)), expected) {
				panic("fixture check stream changed")
			}
			return nil
		}))
		return reviewObservation{
			Boundary:     ctx.Boundary,
			Authority:    f.reviewGitFacts(f.checkout, f.observeContext().Checkout),
			View:         f.reviewGitFacts(view, ctx.Checkout),
			WriterFenced: f.implementationFenced("writer-fence", req.Attempt), Quiescent: true,
			ReadOnlyTree: true, ReadOnlyGit: true, ReadOnlyChecks: true, ManifestSHA256: digestBytes(manifestBytes),
		}
	}
	pre := observe()
	f.log("native-review-"+dispatch.Pass, dispatch.Candidate)
	if index == 1 {
		switch fault {
		case "review-transport-lost", "review-interrupt", "review-host-loss":
			f.startBoundaryActor("delayed-review")
			f.startBoundaryActor("review-supervisor")
			if !waitForFile(f.ownership("review-worker-registered")) {
				panic("review worker did not acquire the boundary")
			}
			if fault == "review-interrupt" {
				f.awaitRelease("review")
			}
			if fault == "review-host-loss" {
				fixtureOK(os.WriteFile(f.ownership("review-entered"), nil, 0600))
				if !waitForFile(f.ownership("review-stop")) {
					panic("review controller disappeared without a stop fence")
				}
			}
			return 12
		}
	}
	root := fmt.Sprintf("%08d-1111-2222-3333-bbbbbbbbbbbb", index+1)
	if index == 1 {
		switch fault {
		case "review-duplicate-root":
			root = "00000001-1111-2222-3333-bbbbbbbbbbbb"
		case "review-writer-root":
			root = fixtureID
		}
	}
	fmt.Printf("{\"type\":\"thread.started\",\"thread_id\":%q}\n", root)
	fmt.Println(`{"type":"turn.started"}`)
	if fault != "review-truncated-events" || index != 1 {
		fmt.Println(`{"type":"turn.completed"}`)
	}
	report := reviewResult{dispatch.Pass, dispatch.Candidate, "complete", "candidate history, source, and tests", []reviewGap{}, []reviewFinding{}}
	if index == 0 && (fault == "review-findings" || fault == "review-gaps" || fault == "review-corrupt-later" || fault == "review-drift" || fault == "review-host-loss") {
		revision, line := dispatch.Candidate, "1"
		for _, label := range []string{"first", "second", "third"} {
			report.Findings = append(report.Findings, reviewFinding{reviewLocation{"source", &revision, "application.txt", &line},
				"fixture finding " + label, "observed impact", "suggested correction"})
		}
		report.Findings = append(report.Findings, reviewFinding{reviewLocation{"requirement", &req.Commit, req.SpecPath, &line},
			"fixture finding late", "observed impact", "suggested correction"})
	}
	if index == 0 && fault == "review-gaps" {
		report.Coverage, report.Gaps = "incomplete", []reviewGap{{"integration behavior", "integration source was unavailable"}}
	}
	if index == 1 && fault == "review-complete-with-gap" {
		report.Gaps = []reviewGap{{"Runtime behavior evidence", "The curated check verifies file presence only. All applicable review scope was inspected."}}
	}
	if index == 1 && fault == "review-drift" {
		fixtureOK(os.WriteFile(filepath.Join(f.checkout, "uncommitted"), []byte("late change"), 0600))
	}
	ms := int64(1)
	receipt := reviewReceipt{jobBinding: req.jobBinding, reviewIdentity: dispatch.reviewIdentity,
		Attempt: req.Attempt, Mode: req.Mode, Codex: fixtureJobCodex, Root: root, ElapsedMS: &ms,
		NativeExit: json.RawMessage("0"), NativeStatus: "exit", Pre: pre, Post: observe(), Context: ctx,
		ApprovalPolicy: "never", FreshHome: true, IsolatedInputs: true,
		ResolvedRole: dispatch.Role, ResolvedSkill: dispatch.Skill, InvokedRole: "wranglr_review_" + dispatch.Pass, Assignments: 1, Route: "native_no_history",
	}
	data := fixtureValue(encodeRecipeRequest(report))
	if index == 1 {
		switch fault {
		case "review-wrong-role":
			receipt.ResolvedRole = fileDigest{}
		case "review-policy":
			receipt.ApprovalPolicy = "on-request"
		case "review-context":
			receipt.Context.Private = "review-complexity"
		case "review-writer-home":
			receipt.Context.Private = f.observeContext().Private
		case "review-workdir":
			receipt.Context.Workdir = f.checkout
		case "review-wrong-ref":
			receipt.Pre.View.Ref = "refs/heads/other"
			receipt.Post = receipt.Pre
		case "review-wrong-spec":
			receipt.Pre.View.SpecMode = "100755"
			receipt.Post = receipt.Pre
		case "review-evidence":
			receipt.Pre.ManifestSHA256 = digestBytes(nil)
			receipt.Post = receipt.Pre
		case "review-nonquiescent":
			receipt.Pre.Quiescent = false
			receipt.Post = receipt.Pre
		case "review-writable-git":
			receipt.Pre.ReadOnlyGit = false
			receipt.Post = receipt.Pre
		case "review-session":
			receipt.Root = fixtureID
		case "review-exit-mismatch":
			receipt.NativeExit = json.RawMessage("3")
		case "review-route":
			receipt.Route = "unverified"
		case "review-extra-child":
			receipt.Assignments = 2
		case "review-wrong-child":
			receipt.InvokedRole = "wranglr_review_tests"
		case "review-damage-earlier":
			first := filepath.Join(filepath.Dir(req.ArtifactDir), reviewOperation("complexity"))
			fixtureOK(os.WriteFile(filepath.Join(first, "stderr"), []byte("changed earlier evidence"), 0600))
		case "review-orphan":
			fixtureOK(os.Mkdir(filepath.Join(filepath.Dir(req.ArtifactDir), reviewOperation("tests")), 0700))
		case "review-oid":
			receipt.Pre.Authority.Candidate = req.Commit
			receipt.Post = receipt.Pre
		case "review-stage-drift":
			stream := filepath.Join(dispatch.CheckDir, implementationLog(0, "stdout"))
			data := fixtureValue(os.ReadFile(stream))
			data[0] ^= 1
			fixtureOK(os.Chmod(stream, 0600))
			fixtureOK(os.WriteFile(stream, data, 0400))
		case "review-duplicate-json":
			data = bytes.Replace(data, []byte(`"coverage":"complete"`), []byte(`"coverage":"complete","coverage":"complete"`), 1)
		case "review-malformed":
			data = []byte("{")
		case "review-wrong-location":
			revision, line := dispatch.Candidate, "1"
			report.Findings = append(report.Findings, reviewFinding{reviewLocation{"source", &revision, "nonexistent", &line}, "issue", "impact", "suggestion"})
			data = fixtureValue(encodeRecipeRequest(report))
		case "review-timeout":
			receipt.NativeExit, receipt.NativeStatus = json.RawMessage("null"), "timeout"
			f.startBoundaryActor("review-supervisor")
			if !waitForFile(f.ownership("review-worker-registered")) {
				panic("review worker did not acquire the boundary")
			}
			timer := time.NewTimer(time.Duration(req.Seconds) * time.Second)
			<-timer.C
			if !f.reapReviewWorker() {
				panic("timeout did not reap the review worker")
			}
			ms = req.Seconds * 1000
			receipt.Post = observe()
			f.save("review.json", receipt)
			return 12
		}
	}
	receipt.ReportSHA256 = digestBytes(data)
	fixtureOK(writeSyncedFile(filepath.Join(req.ArtifactDir, "result.json"), data))
	f.save("review.json", receipt)
	return 0
}

func (f fakeBoundary) reviewGitFacts(checkout, identity string) reviewGit {
	req := f.req
	other := f
	other.checkout = checkout
	observed := other.observe()
	g := planningGit{dir: checkout}
	entry := fixtureValue(g.output("ls-tree", "HEAD", "--", req.SpecPath))
	mode, _, _ := strings.Cut(entry, " ")
	parents := fixtureValue(g.output("rev-list", "--parents", "-n", "1", req.Commit))
	_, ancestry := g.output("merge-base", "--is-ancestor", req.Commit, "HEAD")
	noRemotes := fixtureValue(g.output("remote")) == ""
	return reviewGit{Checkout: identity, Workdir: checkout, Ref: "refs/heads/" + observed.Branch, Candidate: observed.Commit,
		Commit: req.Commit, Parent: req.Parent, SpecSHA256: observed.SpecSHA256, SpecMode: mode,
		VerifiedHistory: parents == req.Commit+" "+req.Parent+"\n" && ancestry == nil,
		CleanIndex:      observed.CleanIndex, CleanWorktree: observed.CleanWorktree,
		SelfContainedGit: observed.DirectTopic && noRemotes,
	}
}
