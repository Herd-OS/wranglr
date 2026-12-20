# One private repair before the first Managed Compose draft

Deliver issue 63 as one independently reviewable PR in Herd-OS/wranglr on
`fix/issue-63-private-pre-draft-repair`. Pin the base to main at the PR 77
merge, `1ed3848bb4b09f5b877de6c479e44c52771bc425`, throughout approval,
implementation and first publication. Prerequisites are deterministic
validation repair (issue 61, PR 73), verified nonblocking initial delivery
(issue 62, PR 75), and PR 77's lean-test guidance and shared fixtures. The
three fixture regressions from issue 74 motivate the multi-blocker case.
Scope ends at the first draft. Manual terminal recovery (issue 68), post-draft
continuation (issue 64), unrelated compatibility work and publication of
unresolved blockers are out of scope.

## Authority and admission

Show one conditional private review-repair slot in the exact original
`wranglr plan review` choice to run and open the draft. Bind eligibility,
scope, slot and time limits into the reviewed draft digest, seal and durable
decision evidence alongside the exact spec, pinned base, topic, destination,
runner, ordered checks and initial push/create grant. Require that exact
owner choice. Older seals, local-only choices, reviewer output and publication
records confer no such grant. The original choice authorizes the repair and
first draft without another approval. Changed authority or scope requires a
fresh owner decision outside this path.

Require the exact first candidate from a personal Managed Compose v2 job on
Linux amd64 with implementation and independent correctness, complexity and
test reviews enabled, review resolution off and zero generic corrections.
Require passing receipts for every ordered check, complete applicable review
coverage with findings, reconciled active usage and confirmed boundary
removal. Verify the original grant and local evidence, an unused slot and the
local absence of any prior or outstanding publication effect or draft.
Admission, repair and acceptance operate entirely on local evidence, with no
GitHub availability check or remote topic or PR query.

The Lead verifies each finding against exact source, the approved requirement
or an authoritative check. Group duplicates by behavior and preserve each
entry's pass, report digest, finding index and exact location. Bind the
decision and assignment to the original handoff, exact candidate and bundle,
check and cleanup evidence, and all three reports and their coverage,
including empty passes. Select one representative per verified material
blocker, one to three total, covering every blocker. Use the existing bounded
writer assignment format and its 4096-byte limit, including requirement text
and scope rationale. Keep all groups and reasons private. An out-of-scope
blocker, unresolved uncertainty or blockers that cannot fit stop admission.

## Host workflow and acceptance

Extend `plugins/wranglr/skills/wranglr-lead/references/delivery.md` and the
plan review and seal workflow. After verified `wranglr job status`, the Lead
uses `wranglr job repair-before-draft ORIGINAL_JOB` with the private
head-bound triage and assignment on stdin. Reuse the private seed, linked
writer, claim and closure primitives in `continuation_local.go` and
`plan_continuation.go` with a distinct pre-draft purpose. Run one linked
private child through the existing Managed Compose implementation path. Its
handoff derives from the verified original grant and claim and carries zero
publication authority. Existing local-only repair still requires a separate
owner decision.

Under the original job's lock, persist a single claim before writer dispatch.
Revalidate exact evidence at admission, dispatch and acceptance. Carry forward
verified usage under the original cumulative active-time limit and charge
Lead triage and inspection, child execution, checks and reviews under
existing accounting. Duplicate invocation, interruption or uncertain claim
cannot open another slot. Retain both candidates and their evidence privately.
The child starts at the exact predecessor, strictly advances it, preserves the
approved appendix and uses the frozen runner and ordered checks.

Run every required check in order at the corrected head in the separate
credential-free offline checkout. After checks pass, run all three applicable
focused follow-ups read-only at that same head, anchored to initial verified
coverage and the predecessor. Record the verified terminal result and Lead
decision using existing closure and inspection primitives. Require confirmed
cleanup, complete applicable rerun coverage and direct before-and-after
evidence of a material fix for every assigned blocker. Apply existing Lead
acceptance checks. Verified blockers, disputed findings and incomplete evidence
stop publication. Apply an existing nonblocking disposition only when the
candidate and exact evidence satisfy all its current gates, including the
one-attempt requirement for verified nonblocking initial delivery. Otherwise
retain the findings privately and stop. Inspect every outgoing commit and the
net changes for scope, exposure, approved spec integrity, downstream impact
and preserved checks and tests. Bind acceptance to the exact repair, outgoing
history and corrected-head evidence. Any additional required acceptance check
must pass at that head in the approved environment.

Use `wranglr job collect ORIGINAL_JOB` to install the exact accepted child
head privately through existing collection machinery. Bind the installed store
and receipt to the original grant, claim, child closure, acceptance and
corrected candidate. Extend `wranglr job open-managed-draft ORIGINAL_JOB` to
replay that chain and verify the inspected title, rendered body and approved
spec permalink against the exact payload digests before using the existing
initial publication journal and remote adapter. The Lead proceeds automatically
under the original grant. Apply the existing read-only repository, base, topic
and PR absence checks before any write. Push the exact accepted OID to the
authorized topic under the absence lease and create one draft at that head.
Verify repository, refs, head and appendix through the existing effect checks.
Keep review evidence and triage out of outgoing commits and public text.
Before exact corrected-head acceptance, there are zero remote writes, including
pushes, draft creation and body edits. For the new grant, collection and draft
entry points must refuse `--for-draft` for blockers and prevent bypass via
another mode. A private import cannot satisfy acceptance.

The pre-draft slot confers no post-draft authority. Deterministic required-check
repair retains its separate sealed trigger and allowance. A required-check
failure on the first candidate does not enter this review-repair path. A
corrected check failure ends it without another writer. Finding-free initial
delivery and verified all-nonblocking
initial collection and draft creation retain their existing gates.

## Terminal outcomes

- **Draft confirmed.** Report the accepted head and verified draft identity.
  Re-entry creates no additional effect.
- **Stopped privately.** Retain the last verified candidate, any corrected
  candidate and their evidence. Report the blocker and next action. Reconcile
  missing, stale, mismatched, incomplete or uncertain evidence. Changed scope
  or authority requires fresh review. Exhausted time or allowance, no material
  progress or failed acceptance ends the workflow for owner disposition, with
  no fallback publication.
- **Publication interrupted or uncertain after acceptance.** Retain the exact
  journal and report the pending effect and existing reconciliation step.
  Reconciliation follows existing behavior. A failed or unknown push or create,
  including a confirmed push with no create intent, cannot be blindly replayed
  or bypassed.

For Lead dogfood, use the installed workflow. If unsupported, report the
concrete blocker and next action. No release installation, terminal or host
workaround, delegated push or PR, or synthetic receipt.

## Validation

The job implementing this spec uses the verified personal version 2
`compose-v2` runner on the local Linux amd64 Managed Compose Docker boundary.
Native turns have owner-approved network access. Candidate checks run in a
separate credential-free offline checkout. Use `implementation=true`,
`implementation_reviews=true` (three independent read-only passes),
`implementation_review_resolution=false`, `limits.validation_repairs = 1`,
`corrections_per_category = 0` and `active_seconds = 14400`.

For this implementation job, issue 61's existing allowance authorizes one
fresh in-scope writer only after the first eligible verified deterministic
required-check failure, within the original active-time limit. Rerun all
required checks in order. This allowance confers no pre-draft review-repair
authority on the installed release. The product's separate review-repair slot
comes from the original draft grant and requires passing checks and verified
review blockers.

| Check | Literal argv | `failure_exits` |
| --- | --- | --- |
| `offline-go` | `["/usr/local/bin/wranglr-go-check", "probe"]` | `[]` |
| `status-collection` | `["/usr/local/bin/wranglr-go-check", "status-collection"]` | `[]` |
| `plugin-check` | `["/usr/local/bin/wranglr-plugin-check"]` | `[1]` |
| `check-cli` | `["./scripts/check-cli-offline"]` | `[1]` |

Run the four checks in the listed order. Offline `check-cli` invokes
`scripts/check-cli` from the repository root, whose `go test -timeout 20m ./...`
includes the new root-package `TestManagedPrivatePreDraftRepair`. Both
regression cases must run without skips in this existing offline suite on
Linux amd64. For focused selection from the repository root on the approved
offline runner, use `go test -count=1 -run '^TestManagedPrivatePreDraftRepair$' .`.
The four listed checks are the complete required sequence.

Call the production host orchestration in-process. Assert that the documented
Lead and CLI path reaches it, using command-dispatch coverage without a second
CLI subprocess round-trip. Follow PR 77's shared reviewed-origin setup,
phase-specific tripwires and injectable remote adapter where they suffice.
Use a compact fixture with a tiny private Git store for predecessor and
corrected commits and real seal, claim, evidence, acceptance, collection and
publication decision wiring where the workflow relies on it. Simulate owner
approval, writer, check and review evidence, and publication at the adapter.
Keep Compose, native models and live network outside the fixture.

Use one success case with three distinct blockers. Assert exact-head initial
checks and reviews, one private writer under the original approval, ordered
corrected-head checks and focused reviews, verified fixes for all three and
acceptance before any publication-side read or write. Assert one absence-leased
push and one first draft at the accepted head, with no extra write on re-entry.
Use one cheap refusal at the production spent-slot gate, reusing the compact
fixture with a claimed slot and no acceptance. Assert private retention, no
second writer and zero remote writes.
Reuse existing task checks and journal/replay coverage. Keep real filesystem
and Git boundaries only where behavior depends on them. Follow the pinned
README for any materially expensive addition by reporting uncached timing,
the failure caught and why a cheaper fixture would miss it. This deterministic
fixture establishes host workflow behavior. Live API interoperability requires
separate evidence.
