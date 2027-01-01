# Accept a clean forward base for the first managed draft

## Scope

Issue #55 covers the first push and draft creation through
`wranglr job open-managed-draft JOB_ID < draft.json`, the one eligible
proposal-deletion fast-forward, and the existing description edit and first
CI handoff after cleanup. A job approved for draft delivery can publish its
exact inspected candidate and finish first delivery on the approved base
branch after that branch advances. In the issue #65 regression, the base
branch advanced six nonoverlapping commits after candidate and draft approval.
The prior equality gate stopped delivery
before any remote write. Reproduce this shape with local Git history and an
offline PR service.

Use the same rule for the existing managed opening paths, including an ordinary
candidate and an accepted private pre-draft repair. Only the eligible
deletion-only cleanup push may use a forward base for the push itself, in
either the managed finalizer or the ordinary authorized Lead procedure. After
confirmed cleanup, apply the rule to the existing authorized description edit
where applicable and the first read-only CI handoff. Existing authorization,
candidate selection, collection, payload and cleanup eligibility apply to each
path. Later post-delivery PR updates, standalone recovery and issue #118
automatic repair are outside this phase.

## Exact inputs

- **Tested base `B`** is the original sealed base SHA used to identify the job's
  validation and outgoing inspection. Keep it in the sealed handoff,
  collection, check and review evidence, and initial effect intents. Preserve
  selected execution and any private repair evidence at their recorded
  revisions.
- **Candidate `C`** is the exact existing selected, collected and inspected
  outbound commit. Keep the outgoing history inspection bound to its original
  base and candidate, and use the exact title, rendered body, creator,
  findings and immutable appendix required by the existing path.
- **Cleanup tip `F`** is the exact tip prepared by the existing procedure for
  the eligible deletion-only push. Its sole parent is the published candidate
  `C`, so the appendix parent `P = C`. The only delta from `C` is deletion of
  the approved spec. An ordinary cleanup with separately approved `C..P`
  documentation commits follows its existing procedure outside this exception.
- **Observed base** is the commit read from the approved base's full ref in
  the approved repository. The last verified observed base starts at `B`.
  **Creation base `T_open`** is the verified base at creation confirmation.
  **Confirmed cleanup base `T`** is the actual verified base at cleanup
  confirmation. Preserve `T` in the cleanup receipt. **Live base `L`** for the
  remainder of first delivery starts at `T` and can advance while the exact
  final head remains `F`. Keep the live observations separate from the original
  validation and cleanup receipts.

Verify the modern sealed grant, exact destination and effect scope, terminal
and collection evidence, staged pass where applicable, and exact payload
before remote access as today. Keep the approval bound to the same repository,
endpoint, transport, full base ref, full topic ref and exact outbound input.
A verified ordinary advance on that base ref can use the existing approval.
Publish `C` and, where authorized, `F` directly. Preserve the original
validation and review receipts and all already required exact-head checks at
`F`. Run no additional approval or validation solely for base movement.
A synthetic merge used by the preflight supplies mergeability evidence only.
Keep it out of the published history and separate from check results.

## Verify an observation

For each stage, verify the approved transport and repository and obtain one
full commit OID for the exact base ref. Use the endpoint and ref protections
already applied to publication. Verify GitHub repository identity and carry
the same repository ID, full name and default ref through the stages. The
topic must differ from both the approved base and the repository's default
ref. Keep the required topic and PR observation for each stage, including
complete matching-PR enumeration when opening and exact numbered draft reads
for cleanup. An absent, malformed, duplicate or unexpected ref observation,
incomplete PR lookup or changed identity is a blocker.

For a live base `L`, check the exact commit identities and require `B` to be
an ancestor of the exact outbound tip for that effect, `C` for opening or `F`
for cleanup. With `L = B` and no later verified base, the existing equality
path needs no new fetch or merge probe. In every forward case require `B` and
the last verified base to be ancestors of `L`, allowing equality with either
predecessor. Verify a conflict-free object-only merge of exact `L` and the
exact outbound tip. Use the Git merge result, such as a successful
`git merge-tree --write-tree` for those two full OIDs with a valid result
tree. Comparing paths or reading a GitHub mergeability summary is
insufficient. A verified result can be reused for the same exact input OIDs
within the operation, with a fresh remote observation at every stage. A
rollback to an earlier clean descendant of `B` still fails the
last-verified-base check.

When the exact objects are missing locally, read only the approved full base
ref through the approved endpoint and transport into a private Git scratch
store. Bind the fetched ref to the observed OID before using its objects and
use the exact `B` and outbound tip from the verified delivery store. Keep the
object proof independent of mutable Git names. Use bounded Git operations with
complete relevant history, no lazy fetch, no replacements or grafts, no
inherited Git config, hooks, filters or custom merge drivers, and no tags or
submodule fetch. Use the existing supported Git object formats and hardened
environment. Preserve the delivery store's refs, configuration and identity,
the source checkout, and all collected evidence. A failed fetch, mismatched
fetched tip, missing or noncommit object, unsupported or failed merge probe,
or conflict blocks the affected stage.

When a stage needs object acquisition or merge verification, re-observe its
repository, refs and matching PR state at the end of the probe. After creation,
also recheck the numbered PR. Use the same verified inputs and required state
for that stage. Conflicting observations during a stage or its proof block
that stage. Each later stage can accept a coherent, further clean forward
move after verification against the previous verified base. Git and GitHub
must agree wherever both report the same ref.

Keep the reusable verifier narrow. It takes the exact tested base, previous
verified base, observed base and outbound commit in a trusted complete
object context, and returns the clean result or a blocker. It has no approval,
journal, remote write or recovery policy. A future issue #68 can reuse this
Git predicate without inheriting the first-draft rules.

## First push and draft creation

Hold the existing job-directory lock across the observations, intent,
single remote effect and disposition. Keep the staged authority and
receipt replay and the existing durable intent before each write.

- Immediately before the initial push, require the approved topic to be absent
  and no matching PR in any state. Verify the live base starting from `B`.
- After the initial push, require the topic to be exactly `C` and no matching
  PR in any state. Verify against the pre-push base.
- Immediately before creation, require the topic to be exactly `C`, no matching
  PR in any state and the immutable appendix to be verified. Verify against the
  confirmed post-push base.
- At creation confirmation, require exactly the created open draft and the
  approved topic at `C`. Verify against the pre-create base, with the numbered
  GitHub PR and Git agreeing on the exact base and head.

Push only `C:TOPIC_REF` with the existing creation-only absence lease
`--force-with-lease=TOPIC_REF:`. Preserve the existing push restrictions,
including no tags and no submodule recursion. A concurrent topic creation
must fail the lease. After observing the immutable published appendix, create
one open draft using the same approved branch names, title and body. Verify
the confirmed draft using the creation response identity, the one matching
PR and the numbered PR read. Keep the existing repository IDs, full refs,
number, node ID, URL, open/draft state, exact title/body, creator, creation
window and raw appendix checks.

GitHub creates by branch name. When the response reports a base between
pre-create and confirmation, it must be an exact eligible intermediate
commit, equal to or descending from the pre-create base and ancestral to
the final observed base. Verify the same approved repository, full refs and
exact head on the creation response and confirmation. Apply the ancestry
and clean merge predicate to any distinct intermediate base that is used
as an observed stage. A coherent newer base can confirm creation. A missing
or contradictory response, an unverified intermediate base, or differing
current PR and Git OIDs leaves the effect unresolved. A base read and a later
remote write are separate operations. Confirmation is required even if
the intended result was observed just before the write.

A pre-push blocker leaves zero remote writes and no push intent. A post-push
blocker fences the push record and prevents creation. A pre-create blocker
preserves the confirmed push and leaves no create intent. A confirmation
blocker leaves the attempted create unresolved. Treat transport errors,
timeouts, lease failures and incomplete dispositions under the existing
uncertain-effect rules, even where a later read looks favorable. Retain the
records for existing reconciliation. No automatic retry, repeated write,
remote rollback or cue to open a second draft follows a partial publication.

## Confirm the existing cleanup push

Start with `T_open` from the authenticated creation disposition. The only
eligible push in this interval is the already authorized fast-forward from `C`
to its direct child `F`, whose sole change is deletion of the approved spec.
Before admitting a forward base, verify exact `F`, its sole parent `C`, the
literal deletion-only delta, existing publishability and exact-head receipts.
Preserve the local expected-old ref update and the immutable approved appendix
evidence. The ordinary eligible path retains its existing separate body edit
and the associated appendix and findings checks. The managed repaired path
retains its existing unchanged body and appendix checks.

Immediately before the cleanup push, the exact numbered draft must still be
open and draft, with the same repository IDs, full refs, identity and required
metadata and payload. Git and GitHub must agree on the base and the old
topic at `C`. Verify that the observed base equals or descends from `T_open`
and every later verified predecessor. Apply the clean merge check to exact
`F`, even when the base stayed at an advanced `T_open` that was previously
checked against `C`. Journal the exact preconditions and push only
`F:TOPIC_REF` using the existing exact-old `--force-with-lease=TOPIC_REF:C`.

For confirmation the same numbered draft must still satisfy the repository,
refs, state and payload checks. Git and GitHub must agree on the new topic
at `F` and the actual base. Accept a further advance during this interval
only after proving it extends the latest verified base and merges cleanly
with exact `F`. Confirm and persist that actual base as `T`. A blocker before
the push leaves no new remote write or cleanup push intent. A blocker after
the push leaves the attempted cleanup unresolved and precludes follow-on
writes and final-head handoff.

Keep the existing observation-only reconciliation for an unresolved cleanup
push. Use the same recorded intent and exact draft, payload, `F` and receipt
checks. Bind any newly verified live base to the last verified predecessor,
including prior verified observations of the outstanding effect. A failed
observation cannot advance that chain. A transport error still leaves the
initial effect unresolved, even if the contemporaneous read matches. Only
the existing reconciliation path can later confirm it, with no second push,
new intent or branch reset. After confirmation, preserve that disposition,
including its exact `T` and `F`, on every replay. The separate live base
observations for first delivery follow the rules below.

## Finish first delivery at the verified live base

After cleanup confirmation, start from the authenticated `T`. Keep the last
verified live base across the existing bounded observation loop and resumed
first-delivery reads. Record the predecessor, admitted base, and Git proof in
the private delivery and CI evidence bound to the exact repository, full refs,
numbered draft, confirmed cleanup and `F`. Never reconstruct the previous
checkpoint from `T` alone when a later verified live base is already recorded.
Require proof that each new live base extends the recorded predecessor on
the approved full base ref and merges cleanly with `F`. Git and GitHub must
agree, the local and remote topic and numbered PR head must remain exactly
`F`, and the authority, unchanged draft identity, repository, state, and
appendix checks still apply. A rewind, a conflict, changed head or contradictory
identity blocks the affected action.

For the ordinary authorized description edit, verify the existing old payload
before editing and the exact authorized new payload after editing. Keep the
existing durable edit intent, exact numbered draft and effect reconciliation.
Use the same live-base predicate before the edit and at its confirmation so
that a coherent further clean move can confirm the same edit. An uncertain
edit still fences follow-on effects until existing reconciliation verifies the
intended result. Preserve the original edit and cleanup receipts. Base movement
or pending CI never authorizes an extra edit, push, approval, local validation
run, or Actions rerun.

For first CI handoff, bracket the existing gate reads with fresh verified
draft observations and recheck again immediately before handoff. Merge-tested
evidence must describe the actual checkout with exactly ordered parents
`L, F` for the verified current `L`. Keep the existing approved direct checkout
rules for `F`, same-repository and PR association checks, workflow and app
identity, current attempt, and all named and required gates. Keep a run's
required jobs together as the existing policy requires. Verify each separate
workflow independently. A direct-head checkout may still qualify under its
existing provenance rules after a fresh coherent observation.

A clean move found during collection or the final recheck advances the live
checkpoint and invalidates older merge evidence. Re-observe under the new
binding within the existing bounded procedure. A legitimately attributed run
for the same PR and `F` with a previous exact base is stale even if every
job passed. If no current matching merge-tested run is available, keep CI
pending. Contradictory run association or identity, or unavailable evidence
that prevents establishing the binding, follows the existing blocker policy.
Keep the observed draft base, source `F` and each tested revision in the CI
evidence. Withhold first delivery completion until the applicable gates pass
under one coherent, current binding and the immediate handoff recheck agrees.

## Journal and current consumers

Update the first-draft effect checks and pair reader in `publication.go` and
eligible cleanup history and reconciliation in `job_finalize.go`.
Retain tested `B` and the verified stage observations separately in the
existing intent/disposition history. Record the prior and admitted base OIDs
(and any distinct verified creation-response base) with the exact stage,
candidate, repository and full refs. Bind the successful ancestry and clean
merge evidence to these OIDs with the existing record integrity checks.
Retain enough private evidence to verify the ordered chain on replay,
including the links from push confirmation to create preconditions, from
creation confirmation to cleanup preconditions, and through cleanup
confirmation or its observation-only reconciliation. Preserve the original
creation disposition. Failed observations cannot supply a verified
predecessor or accepted base.

On replay enforce all existing journal, authority, final receipt, store,
outgoing inspection, payload and draft identity checks. Use the historical
forward chain for base comparisons in the initial push, creation and one
eligible deletion-only cleanup. Preserve equality on the non-base parts
of the two unopened observations between push and creation and all identity
and topic checks at each boundary. A missing forward link, contradictory
stage OID, changed candidate, corrupt evidence or unexpected effect order
fails closed. Keep historical equality journals readable with their existing
integrity checks and wire bindings. Preserve historical serialization and intent and
receipt bindings. A legacy confirmed equality pair establishes `T_open = B`.
A legacy confirmed equality cleanup establishes `T = B`. A legacy record
with differing bases cannot establish a forward chain. Preserve the initial
intent and disposition when appending a reconciliation observation. Reading
an incomplete record cannot itself confirm an effect or grant authority.

For eligible repaired drafts, the successful `job finalize-managed-draft`
result must obtain `T` from the authenticated confirmed cleanup disposition,
including existing reconciliation when used. Keep the result fields and
equality-case semantics. The confirmed-only finalization replay in
`job_finalize.go` still authenticates the same cleanup receipt, pre-draft
grant, repair and cleanup eligibility, and sealed `B`. For first delivery,
verify the current remote draft through a separate live observation. A
successful read with a different verified `L` leaves the historical
finalization result and its `T` intact.

In `job_handoff.go`, `confirmDraft` must still compare the immutable cleanup
result and confirm both post-CI and immediate handoff observations. `verifyCI`
must bind the submitted CI observation to the separately verified live `L`
and exact `F`, instead of equating the whole current observation to the
cleanup observation at `T`. Preserve the existing exact comparisons of the
non-base identity, metadata, head, payload and appendix required by this
adapter. Keep the Lead's existing responsibility for verifying GitHub run
and checkout evidence. A caller-supplied base or pass disposition cannot
replace a verified observation. Limit the changed binding to first delivery
using the existing authority and private delivery records. Later owner or
repair updates keep their own exact bindings and approval rules.

Align managed and ordinary authorized opening, cleanup, description and
first handoff in `plugins/wranglr/skills/wranglr-lead/references/delivery.md`
and `plugins/wranglr/skills/wranglr-lead/references/final-head.md`. Preserve
the existing CI gates. Opening a draft or passing a merge probe does not
qualify CI. Keep the exact local validation revision separate from source
`F` and each GitHub job's tested revision.

## Acceptance

Exercise `openManagedDraft`, its real journal verification and the existing
finalization and handoff consumer where eligible. Use a local bare remote,
real Git objects and the production Git predicate, with offline adapters for
transport and PR responses. Use the existing repository fixture conventions.
An adapter that declares a merge clean without executing the predicate does
not demonstrate this behavior. Include the following cases.

1. **Six-commit advance.** Seal and collect at `B`, inspect exact `C` and
   payload, then advance the approved target by six commits on paths
   disjoint from the candidate. The new target commit starts absent from
   the private delivery object store. Expect one absence-leased push of exact
   `C` and one draft create on the original refs. Assert confirmed stages,
   correct `T_open`, original `B`, exact body/title/appendix and unchanged local
   seals, collection, reviews, check receipts, source and delivery refs. Assert
   there is no additional validation or approval. Replay the confirmed pair
   without contacting GitHub or moving a ref.
2. **Equality and history compatibility.** The existing `L = B` path
   succeeds with existing approvals and effect counts. Read a historical
   equality journal with its existing bindings. Exercise replay of a verified
   forward chain and reject missing, altered and contradictory base evidence,
   including a legacy-shaped journal that claims an advance.
3. **Pre-push blockers.** Cover a divergent or rewound target, a conflicting
   merge on a descendant, malformed or missing refs, fetched-OID mismatch
   or missing objects, repository/ref/default-branch mismatch, an existing
   topic or matching PR, and a candidate or grant/receipt/payload mismatch.
   Assert zero remote writes and no effect intents. Invalid local authority
   or evidence must stop before any remote contact.
4. **Movement across stages.** Verify a further clean advance observed after
   push, before create and at creation confirmation, including a creation
   response at an earlier eligible base. A target rollback to a previously
   accepted ancestor of the latest stage, an incompatible new tip, a
   changing ref during acquisition, or a GitHub/Git disagreement at
   confirmation must never confirm the affected stage. Verify the appropriate
   no-write, push-only or unresolved-create disposition. Keep the draft
   identity, exact topic, body and appendix checks effective when base
   changes are otherwise eligible.
5. **Competing effects.** Race the topic creation lease. Exercise a new
   duplicate PR between push and create, an uncertain push or create
   response, and missing or contradictory confirmation identity. Assert
   the exact write counts and journal contents and refusal to replay on a
   fresh invocation with an existing intent. Preserve any already published
   topic or draft.
6. **Forward cleanup and final-head CI.** Through the eligible pre-draft
   repair fixture, open the draft, then advance the same base by a real
   nonconflicting commit before cleanup. Also cover a further advance
   between the exact-old cleanup push and its confirmation. Verify proofs
   against exact `F`, one cleanup push with lease `C`, the deletion-only
   delta, `T_open` retained in creation, `T` from cleanup confirmation, and
   `B` unchanged in original validation evidence. Assert no new approval or
   revalidation solely for either advance. Preserve any existing checks at
   `F`. When the live base has stayed at `T`, exercise final-head CI and
   handoff bound to `T, F` or a permitted direct checkout of `F`. Reject a
   merge checkout using `B, F` or `T_open, F` when the first parent differs
   from `T`. Exercise the same
   preconditions, exact refspec, ordered observations and `T` handoff in the
   ordinary Lead delivery fixture for the sole-parent `C` deletion-only history,
   with its existing authority and separate body edit. Confirm that a separately
   approved `C..P` documentation commit leaves the existing ordinary cleanup
   behavior outside the forward-base exception. Preserve legacy eligibility.
7. **Cleanup blockers and reconciliation.** Exercise a real conflict with
   `F` and a rewind behind `T_open` or a later verified cleanup observation.
   Before the write, neither can produce a cleanup push intent or a write.
   After the write, a conflict, rewind, inconsistent Git and GitHub base
   or uncertain push leaves the effect unresolved and blocks handoff and
   follow-on writes. Verify that the existing reconciliation can confirm
   only when exact `F` and all evidence match at an eligible verified base,
   with no repeat push. Preserve the confirmed `T` and all journal entries
   when opening separate live observations after either direct or reconciled
   confirmation.
8. **Base advances while first CI is queued.** Confirm cleanup at `T`, then
   advance the approved base by a real clean Git commit to `L` while the
   exact numbered draft and `F` stay fixed. Observe an older green merge run
   with parents `T, F` and assert pending while the current run is queued or
   unavailable. Later verify a matching run with parents `L, F` and one
   coherent eligible attempt and gate set. Assert successful handoff only
   then, with the original `B`, confirmed cleanup receipt at `T`, and
   separate live evidence at `L`. Race another clean move at the final
   recheck and assert no stale handoff. Cover permitted direct checkout at
   `F`. Verify that a real post-cleanup merge conflict with `F`, a
   contradictory association, a rewind behind the last verified live
   checkpoint or a changed PR head blocks handoff. Assert no repeated local
   validation, Actions rerun, push, extra edit or approval on clean movement
   or pending CI.
9. **Ordinary description edit during the advance.** Through the ordinary
   Lead fixture, verify an advance after cleanup and before the authorized
   edit and a further clean advance before its confirmation. Assert exactly
   one edit, expected old and new payload, fixed `F`, immutable cleanup
   receipt at `T`, and the latest verified live base carried into CI. Preserve
   the effect fence when the edit response, payload or identity cannot be
   confirmed, and preserve the separate authorization rules for subsequent
   post-delivery changes.

Run the focused offline fixtures through the full CLI checker within the
verified personal Managed Compose v2 cookbook boundary, with implementation
and focused reviews enabled and automatic review resolution disabled. Cover
first-draft opening and journal replay in `TestManagedDraftForwardBase`, and
cleanup and CI binding in `TestManagedPrivatePreDraftRepair`,
`TestLeadDeliveryTranscript` and `TestLeadFinalHeadTranscript`. If isolation
is needed, use the named Go tests within that same boundary. Use the
following ordered required checks and
literal argument vectors. The absolute executable names below are cookbook
guest paths.

| Check | argv | failure_exits |
| --- | --- | --- |
| `offline-go` | `["/usr/local/bin/wranglr-go-check", "probe"]` | `[]` |
| `status-collection` | `["/usr/local/bin/wranglr-go-check", "status-collection"]` | `[]` |
| `plugin-check` | `["/usr/local/bin/wranglr-plugin-check"]` | `[1]` |
| `check-cli` | `["./scripts/check-cli-offline"]` | `[1]` |

The full CLI checker includes the full Go regression suite. Use full
candidate-bound receipts for the ordered checks. Any live GitHub final-head
verification is a separate delivery gate under the existing policy and
authorization.
