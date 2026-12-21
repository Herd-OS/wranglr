# Finalize the first draft after private pre-draft repair

After Wranglr accepts a private pre-draft repair and confirms the first
draft, finish delivery under the original approval. Open the draft with
the immutable link it will keep. Advance the same topic by one spec-only
deletion commit, verify the same draft and appendix again, and observe PR
CI at the final head. Leave the draft open and in draft state.

The prerequisite is the merged #80 delivery of #69’s Lead guidance, present
in the post-#80 main base `cd58117e6a7b5a8b239709d060490fef490a9861`. Preserve
its plain-language prompts, menus for two or more concrete available
choices, and actionable handoffs. Change only the relevant delivery and
finalization branches in the shipped guidance and their recovery instructions.
Keep the existing startup, approval and repair-hold fixture checks. Leave
#69 and #80 records untouched.

The first PR covers new repaired drafts created with the binding below and
supported resumes of those bound drafts. Ordinary delivery, nonblocking
collection, post-draft repair, CI repair, #64 and #68 are outside scope.
This flow uses one approval and one draft, with no post-creation body write.

## Bind the repaired draft at creation

| Revision | Role |
| --- | --- |
| `B` | Pinned base. |
| `S` | Original sealed spec commit and the ordinary initial draft’s appendix locator. |
| `C0` | Original reviewed candidate that led to private repair. |
| `C` | Accepted repaired implementation, corrected check and review revision, and first draft head. |
| `P` | Last spec-bearing tip and immutable appendix locator. Here `P = C`. |
| `F` | Cleanup commit with sole parent `P`, deleting only the spec. The draft and final-head CI must bind to `F`. |

Use ordinary `wranglr job collect ORIGINAL_JOB` after accepted repair.
Under the original job lock, [`collectLockedJob`](../../job_collect.go)
routes the pending pre-draft repair to
[`replayPrivateRepair`](../../job_pre_draft.go) with installation enabled.
It installs the child’s accepted candidate on the original job’s direct
topic in its private bare delivery store. The collection receipt binds
mode `pre-draft`, the repair digest, candidate and store identity and is
pinned outside the store. The repaired branch of
[`openManagedDraft`](../../publication.go) replays this proof with
installation disabled. Even in this mode the current call chain
`replayPrivateRepair` → `verifyLocalOriginBinding` → `verifyLocalOrigin` →
`preDraftBinding.verify` requires `publicationFile` to be absent on the
original job. It cannot replay unmodified after confirmed creation.
Preserve the original absence checks for pre-publication callers,
including `preDraftPending` and initial open. Keep the ordinary receipt
verifier’s rejection of a private repair digest and the ordinary
continuation’s original-candidate gates.

Before any publication, GitHub or credential probe on the repaired branch,
verify the original sealed spec, exact owner decision and destination with
`modernDraftGrant`. Require `draftInitialPush`, `draftCreate` and
`draftFastForward` from [plan_draft.go](../../plan_draft.go), and original
scope for the destination-scoped observations, including final-head CI.
Missing coverage blocks. The stop-summary grant covers only its named
body-only operation. Finalization adds neither an effect to the approval
nor a new decision, and changes no approval, seal or handoff digest.

Before the first push, derive `P` from verified `C` in the installed store.
Check the direct topic and spec-preserving history through `C` with
`verifyContinuationDelivery` and its history verifier. Use
[`composeSpecEntry`](../../compose_guest.go) to compare the literal
regular-file entry at `P` with `S`, including blob identity, mode and
raw approved digest. In the
[Lead payload inspection](../../plugins/wranglr/skills/wranglr-lead/references/delivery.md#push-and-verify-the-draft),
render the trimmed public summary, two LF bytes and the `approvedDraftLink`
line using the full `P` OID and percent-encoded path segments, with no
trailing newline. Submit the summary and inspected title and body digests
with empty `open_findings` to
`wranglr job open-managed-draft ORIGINAL_JOB < draft.json`. Wranglr derives
the locator itself and verifies the complete rendered body before probing.
Claim candidate checks at `C` and report PR CI as pending. Keep private
findings and proof out of public history and text.

Create an explicit, versioned finalization binding in both initial effect
intents. Bind verified `C`, `P`, the literal spec entry and approved raw
digest, the exact repaired collection and store, the inspected outgoing
diff and payload, and the original decision and destination. Keep `S` as
the original spec binding. Give `inspectedBody` and
`observePublishedAppendix` the verified locator separately. Omit the new
intent field for existing journal records so their digests still verify
and ordinary rendering and raw verification still use `S`.

Journal the initial push at `C` with an absence lease and the separate
creation. After pushing, require the raw published file at `P` before
creating the draft. Confirm exactly one new numbered draft at `C` with
the intended title, exact body digest and creation metadata, and verify
the literal `P` link and raw published file again. Require actual content
and compare its blob identity and digest. Retain the inspected request
privately. The pair of confirmed effects,
including the pinned draft identity and appendix observations, completes
the binding. Preserve both records as history.

## Continue on the same branch and draft

Add the host transition `wranglr job finalize-managed-draft ORIGINAL_JOB`
in [job.go](../../job.go). The Lead calls it automatically after confirmed
bound creation and uses it to resume a supported bound draft. Accept only
the original job ID. Derive authority, revisions, target and draft identity
from verified records. Return structured revisions, draft identity and
effect disposition, or the blocked stage, missing or conflicting evidence
and available next action. A missing command blocks this delivery path.

Under the original job lock, read and locally validate the initial journal
and its versioned first-push/create binding before post-creation replay or
any remote probe or effect. Reuse the confirmed-pair checks from
`readOriginalDraft` for the exact sealed authority, intent digests,
confirmed dispositions, matching binding, inspected title and body digest,
and pinned draft identity. Match the binding’s `C`, receipt digest, repair
digest and store identity to the retained, externally pinned `pre-draft`
receipt and the installed store. Keep the ordinary reader’s two-effect
requirement. The new transition accepts those two effects as history and
permits only its own matching prepared cleanup record and optional cleanup
effect. An unfinished initial push or creation remains subject to existing
publication recovery.

Only that locally authenticated journal and binding can enter the dedicated
post-creation verifier. In this path the authenticated journal satisfies
the original job’s `publicationFile` gate. Preserve all other eligibility
and absence checks, including torn writes, round pins, competing repair or
preservation records, publication blockers, stop summaries and the child’s
local-only authority and lack of an installed delivery store. Reuse the
historical evidence checks in `verifyLocalOriginBinding`, `localClosure`
and `verifyLocalInspection` in [continuation_local.go](../../continuation_local.go).
Independently verify the original decision and claim, closed child, accepted
inspection, ordered passing checks and required additional acceptance
evidence, complete finding-free follow-ups, confirmed removal, rebuilt
receipt and store match. Use `publicationJournal.checkDelivery` to match the
inspected diff and spec entry to the independently verified collection.
The journal establishes publication history. Child acceptance still requires
its own proof. Replay dispatches no writer or reviewer, installs no collection
and uses no ordinary receipt in place of the repaired receipt.

After local advancement, verify historical `C` in an isolated import from
the retained artifacts, with its own direct topic at `C`. Check the installed
store’s historical objects and outgoing diff by exact OID without moving
its topic back. Verify the live direct topic and deletion tree at `F`
separately because the spec-preserving tip verifier requires the file to
remain tracked.

An older v0.2.27 draft that lacks the verified finalization binding remains
unfinished. Upgrading alone cannot finalize it. A locally readable legacy
journal lacking the binding stops with the specific missing-binding reason
before post-creation replay or any publication-side probe or effect.
Record the blocker privately and hand back the existing draft and retained
evidence. Use a plain sentence with the available owner action, for example,
“Decide how to handle this existing draft outside Wranglr’s finalization
workflow using the retained delivery record.” Name the missing binding
and the unfinished delivery before the handoff. This PR provides no legacy
migration, manual fallback, alternative publication, rerun or replacement
draft. A further approval cannot retrofit the binding.

1. Recheck original authority. Reuse the pinned draft observation and
   transport in [continuation_publication.go](../../continuation_publication.go).
   Match Git and GitHub at `B` and `C`, the approved endpoint and transport,
   exact repository ID and name, full refs, same-repository base and head,
   current default branch against the recorded default, and recorded draft
   number, node ID, URL and open draft state. Keep the topic distinct from
   base and default. Verify the
   creation title and body digest, the literal `P` permalink in that body
   and the raw published blob. Drift stops delivery.
2. Follow the object-only procedure in
   [Finalize and hand off](../../plugins/wranglr/skills/wranglr-lead/references/delivery.md#finalize-and-hand-off).
   Use `planningGit`, an isolated temporary index and the recorded Git
   identity. Verify the approved literal regular entry, raw bytes and mode
   at `P`. Create `F` with sole parent `P`. Require the raw NUL-delimited
   no-rename tree diff to contain exactly the spec deletion, the literal
   path to be absent at `F`, and `F` to strictly fast-forward `C`. Persist
   the exact prepared `F` and its binding before advancing the local topic.
   Guard the expected old OID `P` and the direct ref type in the update
   transaction, using the locked no-dereference pattern in
   [plan_git.go](../../plan_git.go). On resume reuse the verified prepared
   object with the topic at the recorded `P` or `F` as the stage permits.
   A moved or symbolic topic or incompatible prepared head blocks.
3. Apply the non-CI validation below. Immediately before the cleanup push
   repeat the exact remote, draft, body and appendix preconditions. Journal
   a separate cleanup intent. Reuse `publicationJournal.perform` with
   cleanup-specific preconditions and disposition validation, and
   `hostContinuationRemote.push` to push only `F:<topic-ref>` with an exact
   lease for `C`. Confirm Git and the same open draft at `F` with base `B`.
   Reverify the creation title and exact body digest, literal `P` link and
   raw approved appendix at `P` before confirming the effect. Skip the
   ordinary body-update and stop-summary paths for this transition.

Follow the [publication record and reconciliation rules](../../plugins/wranglr/skills/wranglr-lead/references/recovery.md#publication-record).
Record original authority, repaired collection and inspected payload, exact
draft, `B/S/C0/C/P/F` as available, expected old and desired refs, and
the title, body digest and appendix proof. Keep separate durable intents
and observations for the initial push, creation and cleanup push. An
interruption with an outstanding effect permits bounded observation under
the same authority and lock to reconcile the exact intended result. An
unknown save, conflicting observation or unresolved intent fences later
effects. Seeing the old head alone never clears an uncertain push. A
confirmed cleanup permits read-only reverification with no duplicate
push or creation. Release the lock before waiting for PR CI.

## Observe final-head CI and hand off

Use the existing
[final-head evidence procedure](../../plugins/wranglr/skills/wranglr-lead/references/final-head.md#bind-the-check-evidence)
on the same pinned draft after cleanup. Bind the approved `Checks`
workflow, current run attempt and every named and required gate to the
draft and source head `F`. Require `go (ubuntu-latest)`,
`go (macos-latest)` and `plugin-check`, plus any additional required
gates. For merge-based `Checks` jobs, verify the revision from the bound
checkout step and its exact ordered parents `B, F`. Record the source
head and tested merge revision separately. Recheck the exact draft, refs,
body and appendix after the reads and at handoff. Pending results remain
pending. Absent, ambiguous, stale or failed evidence and drift block
completion. Candidate receipts and old-head CI cannot satisfy this gate.
This transition authorizes no CI or review repair.

Report the draft, accepted implementation revision, verified appendix
locator and digest, final head, absence of the tracked spec at that head,
and the revision and result of each applicable check. Report completion
only with the same open draft at `F`, the spec absent, the immutable
appendix verified, and all required final-head CI successful. Keep private
evidence in the delivery record. For a block, lead with the hold and the
available next step. Continue automatically when authorized, and use a
plain sentence for a single owner action. Leave readiness, review requests
and merge to the owner.

## Acceptance and validation

Extend the accepted-repair branch of
[`TestManagedPrivatePreDraftRepair`](../../job_pre_draft_test.go) with one
lean positive flow and one table-driven refusal flow. Reuse the same
accepted repair evidence, `initialDraftFixture` and the bare remote in
[continuation_test.go](../../continuation_test.go). Use isolated publication
fixture state for refusal cases. The current remote fixture echoes the
intent digest in initial observations. For these cases have it read actual
blob bytes at the recorded historical locator and return the observed
draft body and metadata. Keep existing ordinary `S`-link fixture checks.
Tests use no live GitHub or additional model runs.

- Positive. Prove `S`, `C0`, `C` and `F` are distinct and that `F`
  is the spec-only child of `P = C`. Keep repaired receipts at `C`.
  Verify the inspected body, immutable link and actual appendix at creation
  and after cleanup. Assert separate records for the absence-lease push,
  one creation and the cleanup push with the exact `C` lease. Assert zero
  post-creation body writes, one draft, and no extra writes or dispatches
  on re-entry. Require bound CI at `F` for completion.
- Refusal. Exercise missing fast-forward coverage, an invalid or mismatched
  journal binding, conflicting repair proof after valid binding, and a valid
  v0.2.27-style `S`-linked creation record without the binding. Assert that
  local validation of the first-push/create pair and binding comes before
  post-creation replay. Use a replay tripwire for the legacy case and assert
  the specific missing-binding blocker, unfinished draft and owner handoff
  with retained proof. Assert each locally decidable refusal makes zero
  remote probes or effects, including credential and remote Git access.
  Exercise draft, body, appendix or old-head drift before
  push, plus an uncertain cleanup push that fences duplicates on re-entry.
  Assert no body writes or second draft and an exact blocker and next
  action. Stale or failed CI must withhold completion.

Keep the existing Lead assertions in
[lead_delivery_test.go](../../lead_delivery_test.go) and
[lead_draft_test.go](../../lead_draft_test.go). Use `TestLeadBareAppendix`,
`TestLeadDeliveryTranscript`,
[`TestLeadFinalHeadTranscript`](../../lead_final_head_test.go) and the
[delivery transcript](../../testdata/lead-delivery-transcript.json) for
offline appendix, guidance and final-head evidence. Preserve the startup
question, plain exact single-approval requests, genuine choice menus and
the repair-hold update that proceeds without asking again.

Use personal Managed Compose v2 with one local Linux amd64 service,
implementation and focused reviews enabled, and review resolution disabled.
Run the exact ordered candidate checks and retain revision-bound receipts.

| Check | Literal argv | Deterministic failure exits |
| --- | --- | --- |
| `offline-go` | `["/usr/local/bin/wranglr-go-check","probe"]` | `[]` |
| `status-collection` | `["/usr/local/bin/wranglr-go-check","status-collection"]` | `[]` |
| `plugin-check` | `["/usr/local/bin/wranglr-plugin-check"]` | `[1]` |
| `check-cli` | `["./scripts/check-cli-offline"]` | `[1]` |

[managed_validation_test.go](../../managed_validation_test.go) pins the
sequence and receipts. [compose_managed_test.go](../../compose_managed_test.go)
simulates the image wrappers for invocation and revision, which does not
establish their actual check scope. Check applicability against documented
scope and tracked inputs. The deletion leaves the Go toolchain, offline
dependencies, module and source inputs, status and collection fixture
specs, and CLI validation and smoke-test inputs intact. Plugin validation
covers packaged Markdown and local references, the root README, metadata
and isolated install. Check those inputs for references to the proposal.
With the verified one-path deletion and no actual dependency, retain the
unaffected receipts at `C` and record why. Verify `F`’s sole parent,
strict fast-forward, exact deletion, path absence and unchanged approved
blob and mode at `P`. Any affected non-CI gate must pass at `F` through
an already approved supported boundary. Stop before the cleanup push if a
gate is unresolved or has no supported route. Provision no extra job or
environment, reopen no removed job, and run no project checks on the host.

Set `validation_repairs: 1` and `corrections_per_category: 0`. Spend the
reserve only on an exact eligible failure exit, verified receipt and
in-scope deterministic cause within the original active time. The first
two checks provide no eligible exit. The reserve permits one minimal
correction followed by the full ordered sequence. Using it on the initial
implementation moves beyond attempt 1, so a later finding cannot use the
first-candidate pre-draft repair slot under `preDraftBinding.verify`.
The private repair child has no validation retry. The reserve grants no
retry of a publication or finalization effect.

The offline fixtures exercise behavior and evidence binding. Real GitHub
propagation, macOS execution and final-head PR CI provenance must be
observed independently on the actual draft during authorized delivery.
