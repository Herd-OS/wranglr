package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
)

var stagedFixtureChecks = []string{"offline-go", "status-collection", "plugin-check", "check-cli-focused"}

func focusedFixtureWriter(dir, prompt string, repair bool) implementationResult {
	git := func(args ...string) string {
		return strings.TrimSpace(fixtureValue(composeGitOutput(context.Background(), dir, args...)))
	}
	name := "TestRegression"
	if repair {
		if !strings.Contains(prompt, "TestRegression") || !strings.Contains(prompt, "check-cli-focused") || !strings.Contains(prompt, git("rev-parse", "HEAD")) {
			panic("repair did not receive actual focused failure")
		}
		name = "TestRenamedRegression"
		fixtureOK(os.WriteFile(filepath.Join(dir, "value.go"), []byte("package main\nconst value = true\n"), 0600))
	}
	fixtureOK(os.WriteFile(filepath.Join(dir, "new_test.go"), []byte("package main\nimport \"testing\"\nfunc "+name+"(t *testing.T){if !value {t.Fatal(\"regression\")}}\n"), 0600))
	git("add", "--all")
	git("commit", "-qm", name)
	return implementationResult{Candidate: new(git("rev-parse", "HEAD"))}
}

func TestStagedFocusedReceipts(t *testing.T) {
	requireOwnerFixtureHost(t)
	adapter := contents(t, "scripts/check-cli-offline")
	selector := contents(t, "scripts/focused/main.go")
	f, b := managedPlanningFixtureWithOwner(t, t, true, stagedFixtureChecks)
	seedPrivateCheckInputs(t, f, &b)
	git(t, f.root, "switch", "-q", "release")
	// Substitute the image-only prerequisites. Run the production dispatch
	// and selector in each supervisor checkout with an offline test module.

	_, dispatch, found := strings.Cut(adapter, "if [ \"$#\" -eq 0 ]; then")
	if !found {
		t.Fatal("adapter missing no-argument dispatch")
	}
	offline := fmt.Sprintf(`#!/bin/sh
set -eu
fail(){ exit 2; }
export PATH=%q/bin:$PATH GOTOOLCHAIN=local GOPROXY=off GOENV=off GOWORK=off
scratch=$(mktemp -d "$HOME/selector.XXXXXXXX")
export GOCACHE=%q
if [ "$#" -eq 0 ]; then`, runtime.GOROOT(), filepath.Join(t.TempDir(), "build")) + dispatch
	for path, data := range map[string]string{
		"go.mod":                    "module example.invalid/fixture\n\ngo 1.23\n",
		"value.go":                  "package main\nconst value=false\n",
		"value_test.go":             "package main\nimport \"testing\"\nfunc TestSibling(t *testing.T){}\n",
		"scripts/check-cli-offline": offline, "scripts/focused/main.go": selector,
		"scripts/check-cli-full": "#!/bin/sh\ntest -z \"$WRANGLR_CHECK_BASE_OID\" || exit 2\necho full-suite\n",
	} {
		file := filepath.Join(f.root, path)
		fixtureOK(os.MkdirAll(filepath.Dir(file), 0700))
		write(t, file, data, 0700)
	}
	commitPlanningFixture(t, f.root, "focused adapter", ".")
	b.BaseID = strings.TrimSpace(git(t, f.root, "rev-parse", "HEAD"))
	git(t, f.root, "switch", "-q", "main")
	b.DraftIntent = fixtureDraftIntent(b)
	b.FinalChecks = finalSelection{"check-cli"}
	b.Limits = planningLimits{new(int64(0)), new(int64(600)), grantRepair}
	var prepared preparedPlan
	planSuccess(t, b, &prepared, "prepare")
	writeDraft(t, prepared, fixtureSpec)
	var review reviewProposal
	planSuccess(t, nil, &review, "review", prepared.JobID)
	want := validationStages{continuationDigest(prepared.Setup), slices.Concat(repairCheckPlan[:3], []implementationCheck{{"check-cli-focused", []string{"./scripts/check-cli-offline", "--focused"}, []int{1}}}), repairCheckPlan[3:]}
	if !reflect.DeepEqual(review.Stages, &want) || review.Binding.StagesSHA256 != continuationDigest(want) {
		t.Fatal("incomplete reviewed mappings")
	}
	book := composeConfig(managedTestSettings(""))
	book.ImplementationReviews = true
	book.ImplementationChecks = slices.Concat(want.Focused, want.Final)
	fixtureOK(prepared.preDraftChecks(book, want.Focused))
	for _, mutate := range []func(*preparedPlan){
		func(q *preparedPlan) { q.Stages = nil },
		func(q *preparedPlan) { q.FinalChecks = nil },
		func(q *preparedPlan) { q.Stages.Final[0].FailureExits = []int{17} },
		func(q *preparedPlan) { q.Stages.Focused[0].Argv = []string{"changed"} },
		func(q *preparedPlan) {
			q.RequiredChecks[1], q.RequiredChecks[0] = q.RequiredChecks[0], q.RequiredChecks[1]
		},
		func(q *preparedPlan) { q.Setup.Runner = "other" },
		func(q *preparedPlan) { q.Stages.Cookbook = digestBytes(nil) },
	} {
		var changed preparedPlan
		fixtureOK(json.Unmarshal(fixtureValue(json.Marshal(prepared)), &changed))
		mutate(&changed)
		if changed.checkStages(book) == nil || changed.preDraftChecks(book, want.Focused) == nil {
			t.Fatal("changed stage admitted")
		}
	}
	approval := reviewDraft(t, prepared)
	approval.DraftOwnerResponse = "1"
	// Reorder the actual preparation, including its mappings, after review.
	path := filepath.Join(prepared.directory(), "prepared.json")
	original := contents(t, path)
	var drift preparedPlan
	fixtureOK(readJobJSON(prepared.directory(), "prepared.json", &drift))
	drift.RequiredChecks[0], drift.RequiredChecks[1] = drift.RequiredChecks[1], drift.RequiredChecks[0]
	drift.Stages.Focused[0], drift.Stages.Focused[1] = drift.Stages.Focused[1], drift.Stages.Focused[0]
	fixtureOK(saveJSON(prepared.directory(), "prepared.json", drift))
	planFails(t, approval, "draft preparation changed", "seal", prepared.JobID)
	assertAbsent(t, filepath.Join(prepared.directory(), handoffFile))
	write(t, path, original, 0600)
	var p approvedPlan
	planSuccess(t, approval, &p, "seal", prepared.JobID)
	rejectDrift := func(command string, args ...string) {
		var changed approvedPlan
		fixtureOK(readJobJSON(p.directory(), handoffFile, &changed))
		changed.Stages.Final[0].FailureExits = []int{17}
		handoff := filepath.Join(p.directory(), handoffFile)
		saved := contents(t, handoff)
		fixtureOK(saveJSON(p.directory(), handoffFile, changed))
		if _, code, _ := runSandboxCLI(t, f, p.JobID, command, args...); code == 0 {
			t.Fatal("accepted changed final mapping", command)
		}
		write(t, handoff, saved, 0600)
	}
	rejectDrift("run", "--implement")
	assertAbsent(t, filepath.Join(p.directory(), jobRecordFile))
	write(t, filepath.Join(p.directory(), "fixture-focused"), "yes", 0600)
	out := requireJobState(t, f, p.JobID, "run", 0, "reviews_complete_no_findings", "removed", "--implement")
	if out.LastAttempt != 2 || !out.ValidationRepairAttempted {
		t.Fatal("missing focused repair")
	}
	for ordinal, names := range [][]string{{"TestRegression"}, {"TestRenamedRegression", "TestSibling"}} {
		dir := filepath.Join(out.EvidenceDir, fmt.Sprintf("implementation-%d", ordinal+1), "collect")
		c := fixtureValue(readCollectionReceipt(dir))
		if len(c.Checks) != 4 || !slices.Equal(c.Checks[3].Argv, p.Stages.Focused[3].Argv) {
			t.Fatal("changed focused mapping")
		}
		root := fixtureValue(os.OpenRoot(dir))
		defer root.Close()
		result := fixtureValue(verifyImplementationCheck(t.Context(), root, 3, p.Stages.Focused[3], c.Checks[3]))
		if result != []string{"check_failed", "passed"}[ordinal] {
			t.Fatal(result)
		}
		var report struct {
			Candidate, Comparison string
			Names                 []string
			Events                []struct{ Test, Action string }
		}
		fixtureOK(json.Unmarshal([]byte(contents(t, filepath.Join(dir, implementationLog(3, "stdout")))), &report))
		if report.Comparison != p.CommitID || report.Candidate != c.Candidate || !slices.Equal(report.Names, names) {
			t.Fatal("incorrect comparison or selection")
		}
		for _, name := range names {
			var actions []string
			for _, e := range report.Events {
				if e.Test == name && e.Action != "output" {
					actions = append(actions, e.Action)
				}
			}
			if !slices.Equal(actions, []string{"run", []string{"fail", "pass"}[ordinal]}) {
				t.Fatal(actions)
			}
		}
	}
	delivery := fixtureValue(collectJob(t.Context(), p.JobID, collectOptions{}))
	remote, input := initialDraftFixture(t, f, p, out, delivery.DeliveryGitDir)
	if _, err := openManagedDraft(t.Context(), p.JobID, input, remote); err != nil {
		t.Fatal(err)
	}
	rejectDrift("status")
	if contents(t, filepath.Join(p.finalDir(false), "evidence", "collect", implementationLog(0, "stdout"))) != "full-suite\n" {
		t.Fatal("missing final suite")
	}
}
