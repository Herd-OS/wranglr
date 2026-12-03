# M3.3: Interruption and publication recovery

Base: `main` at `38157372ee9bb92501eab50b0ccb6caf7ca7a36d` (PR #14).
Proposed branch: `feat/interruption-publication-recovery`.

## Outcome and limits

An owner returning to the same Lead can find the exact preserved work or PR,
understand what is still unknown, and explicitly authorize only the next safe
step. A lost acknowledgment must not produce another writer, reset a budget,
overwrite an external head, or create another PR. This spec does not promise
automatic recovery, exactly-once effects, or salvage when the boundary or the
only copy of the work is gone. Use existing cookbook entry points, native
`exec`/`resume`, host Git and `gh`, and private job files. Reopen the Lead with
native `codex resume` as in the design; add no Lead command, service, app-server,
provider, scheduler, lifecycle hooks, or generic workflow framework. Dirty
same-job resume and new parent workflows are out of scope. No public comments
or branding, PR state changes, merge/review requests, automatic review fixes,
parallel-job qualification, release work, new external permissions, or workflow
changes. Phase labels are planning metadata only.

## Execution interruption: observe, fence, preserve

`executeJobMode` and `collectJob` already use `lockJob` (`plan.go`), a
nonblocking flock on the private job directory. A busy result proves only
that a host command holds the lock; an unlocked directory does not prove remote
quiescence. `invokeJobOperation` (`job_recipe.go`) records the literal invocation
and wrapper status separately from native artifacts. SSH disconnect, timeout
and a failed or killed wrapper are not evidence that the native turn ended.
`readImplementationTurn` requires matching native/wrapper evidence, measured
time, exact pre-turn context and a verified root for successful turns.
`recoverImplementation` reports unresolved stages as ambiguous and only
admits verified `repair_pending` for implementation resume. Keep those gates.

| Observed state | Safe action |
| --- | --- |
| Foreground wrapper still owns the lock | Observe the existing invocation if available or wait. Do not start a second invocation, and do not signal an inferred PID. |
| Transport lost, durable intent without verified completion (including collect, review or resolution), or receipt/record publication incomplete | Report the last claimed operation and unresolved effect. Treat writer and time as unknown unless independently established. Inspect the recorded boundary or explicitly preserve; never redo the pending turn, collect, review or resolution effect. |
| Complete verified delivery or existing private delivery store | Verify the saved result/cleanup and use existing collection rules; if the store already exists, inspect its recorded identity rather than reimporting. A late remote result or a bundle beside an unfinished ledger is not this state. |
| Verified resumable `repair_pending` | Use existing `job resume` only after the Lead rechecks the applicable approval and any pending human decision. The existing recheck verifies the saved root, exact clean candidate, context and boundary before dispatching one bounded correction to the original child. Missing original handle is a blocker, never a prompt to invent or discover another. |
| Verified retained terminal work, or confirmed removal | Retained work is inspectable, not resumable. Removal is terminal and is not evidence that uncollected work survived. A later authorized PR assignment uses the linked path below, not the old job. |

Add one explicit nondestructive option to the existing stop command,
`wranglr job stop JOB_ID --preserve`, for an implementation record with a
verifiable frozen stop binding. `status` stays host-local and read-only. Plain
`stop` still means destruction; do not suggest it as the default remedy for
unknown or sandbox-only work. The Lead says what would be lost before asking
the owner to discard the only copy. For a verified normal resumable wait, use
the existing retain/recheck evidence and do not permanently fence it by
accident. If a resumable retain cannot be verified, block, or take the explicit
terminal-preservation path with that consequence understood.

Reuse root-less `implementation_retain` with no asserted candidate, using the
frozen stop entry point, review fence selection and exact job ownership. It
must permanently reject delayed turn/collect/review/resolution claims, reap or
prove absent all job writers and their tools, stop only job-owned services,
remove copied auth, and keep the checkout, index, Git objects and private
native context in place. Establish the fence before observing the checkout.
Use the implementation retain receipt checks (`closed_through`, permanent
fence, quiescence, services/auth/review cleanup, resources not removed and
`sandbox_only_work: true`). No root ID should be guessed from partial events,
history files or terminal text. Never fetch credentials to inspect saved work.

Under the existing host lock, persist an intent before calling stop in a new
private evidence location; bind it to the record/handoff, exact frozen inputs,
attempt and operation. Publish a separate preservation receipt with the same
strict reads, digest, atomic replacement/fsync and incomplete-publication
guards as execution/cleanup; do not rewrite old attempt evidence or turn an
unfinished ledger into success. `status` reports verified retention separately
from execution disposition, including evidence location, what remains in the
sandbox and unresolved consumption. A repeated preserve may confirm/reobserve
the same fence, with separate evidence, never reopen it. Incomplete preservation
blocks dispatch and collection; no fall back to destroy. Contradictory,
unreachable, changed or unsupported stop bindings are explicit blockers with
the boundary and the exact facts still needed. A confirmed destroy supersedes
an earlier preservation observation, not the historical receipt.

Resurface work only with a locator from an independently verified retained
ownership/checkout observation or a verified prepare receipt corroborated
against the retained boundary. Match the exact job and attempt and confirm
the locator identifies that job's retained checkout; do not infer a path
from a job ID, convention or incomplete prepare artifacts if prepare was
interrupted. If protection succeeds without a readable, verified locator,
report the verified fence and quiescence separately: checkout identity and
contents remain unclear, inspection is blocked and the work is noncollectible.
Give the owner the verified locator and a bounded, read-only inspection
procedure in the verified cookbook: report the direct topic/HEAD, index state
and names of staged, unstaged, untracked and ignored paths after fencing. Permit inspection
of exact selected file/index bytes in place (or the cookbook's existing
approved transfer for explicitly selected material). Never copy the whole
checkout, private context or ignored files by default, print secrets, apply a
patch, run project code, or change the owner's checkout. Inability to read or
locate the retained work is distinct from verified quiescence. The normal
cookbook contract already preserves work on terminal retain; require this
inspection in the setup used for recovery proof instead of building a generic
snapshot/archive protocol. This phase recovers access to dirty work, not a
writer on a dirty checkout. The owner may take the preserved work for manual
reconciliation; only a separately approved clean input can enter normal gates.
Never pass recovered bytes directly to collection or publication as a candidate.

Do not infer native elapsed time from SSH or host wall time. Carry actual
verified timing and correction consumption; expose unresolved reservations if
terminal native timing cannot be bound. Evidence of a fence alone does not
settle time or an unknown invocation. Leave linked dispatch claimed and spent.
Missing evidence which existing verifiers cannot reconcile remains a blocker,
not a reason to close the reservation or make a replacement. Later dispatch
requires known budget, known scope and exact approval as well as quiescence.

## Publication recovery: resume from facts, not commands

Extend the Lead delivery and final-head references, not the Go publication
surface. Keep a small private publication record in the original job directory
using the `repair.json` directory-lock discipline. Use one outstanding effect;
hold the original lock from the final precondition read through the bounded
effect and durable disposition. Apply the same lock to read-only reconciliation
that changes the record. Never hold it across a Wranglr CLI call or a human
wait. Before each push, create or body edit, durably write intent (and verify
no prior unresolved effect); afterward verify and record observations or leave
it unresolved. Record immutable handoff and
decision references, delivery Git identity and full `B/S/C/P/F` or linked
equivalents, approved endpoint and GitHub hostname/repository ID/full name,
full refs and accepted base, operation, exact predecessor and desired values,
and known PR number/node ID/URL. Pin the observed draft/ready state for effects
on a known PR. For creation or edit record the intended
title/body as applicable or their byte digests with private locators, expected
old body for edit, and immutable appendix/digest when applicable. Retain the
intent and disposition; do not retroactively bless a missing or damaged intent.
Related repair intent/claim, approval and consumption stay in their original
records. The Lead must not dispatch another effect merely because the previous
invocation returned zero or a later read found no change.

Recovery is a deliberate Lead action after checking the original sealed
publication flag and exact owner decision, including whether the required
reads and next effect are covered. Otherwise obtain an explicit narrow grant
or stop. With no grant, make no remote, GitHub or credential probes. Reads use
only the approved endpoint (exact base/topic refs), explicit repository API
paths, and the existing authenticated host transport restrictions. Inspect all
relevant bounded pages for same-repo full head/base refs, including closed and
merged matches when identity is not yet known. A failed, truncated, conflicting
or inaccessible read is unknown, not absence. Recheck repository/default branch,
base and topic, PR identity and review state before/after observations and
immediately before a new effect; require fresh agreement between Git and GitHub
when a PR exists. Initial delivery, uncertain creation adoption and autonomous
CI repair remain draft-only. Only an explicitly authorized later follow-up on
the pinned open PR can use its observed ready state. A state mismatch blocks
effects; do not rewrite the intent to make the mismatch disappear. Do not follow
redirects with credentials, execute PR text, or query unrelated repositories.
Keep diagnostics private.

| Uncertain effect | Evidence that permits reconciliation | What follows |
| --- | --- | --- |
| Initial or later push | Exact desired remote OID, intended pinned base, and matching PR state (none before initial create, same open draft for ordinary delivery/CI repair, or the same open PR at its pinned draft/ready state for an authorized follow-up). Verify outgoing ancestry and exact locally reviewed objects. | Record observed desired state, not inferred causality. Continue only to a distinct authorized next effect not already attempted. Old value or absence alone cannot disprove a delayed push. Any other head, base movement, lease rejection or disagreement blocks recovery of this intent. |
| Draft creation | Exactly one matching open draft under the approved repo/base/head/commit binding and intended title/body/appendix; check the available creation metadata against intent. If identity was never durably captured, require the owner explicitly to adopt that exact number, node ID, repo ID and URL after inspection. Recheck before binding. | Pin once and continue on that draft only. Zero matches (even after bounded observation), multiple, closed/merged, nondraft, mismatched or unexplained metadata block. Never replay uncertain create or substitute a different draft. |
| Body edit | Same pinned open PR at its authorized review state and intended base/head, with the exact desired body and a verified immutable appendix when applicable. Ordinary delivery and CI repair require draft. | Record observed match. An old body, unknown body or conflicting edit is not a receipt; no replay or overwrite to repair the ambiguity. Explain that GitHub body edits lack the Git ref lease; only issue a distinct edit on a freshly verified expected body when the owner controls body edits for that interval. When that precondition cannot be established, leave the body alone. |

If an effect is still unknown, leave its intent open and return exact evidence,
the action being withheld and what the owner can reconcile. Don't convert
unknown into a clean baseline for follow-up. No reset/delete/force-overwrite,
second PR, or retry of an uncertain write. A later authorized push must still be
a strict fast-forward of the observed head with the exact old-value lease (or
the existing absence lease for an initial push never attempted); the lease
protects the race after the final observation. Adoption of external history is
the separate, existing explicit review/approval path in `final-head.md`, not
proof of the missing operation. Keep candidate and final-head CI separate; run
the existing exact-head CI observation after recovery, not from saved green
summaries. Do not weaken any test/workflow/log binding to speed up recovery.

## Human wait and later PR follow-up

At a decision boundary the foreground Lead records a private question before
returning: job and stable question identity, exact approval/candidate or
publication identifiers, known disposition and evidence, decision requested
and authorized options, budget/reservation and the effect on hold. Job turns
must exit, not wait for someone inside a native process. Use an existing typed
implementation blocker for a writer-side decision request and terminal retain
if it has uncollected work; a blocker string alone neither proves quiescence
nor grants same-job resume. Wait is verified only after the existing retained
or removed evidence, including stopping owned services, checks out. Otherwise
record a question with an independent boundary-unknown blocker. Passive wait
has neither a response deadline nor automatic resumption, and does not add
active job time. Record the explicit answer separately against that question
and exact inputs. Recheck scope, approval, head, boundary and remaining time
when applying it. For example, an answer can release a not-yet-attempted draft
creation after rechecking the publication grant, or release a verified retained
correction under the existing resume gate. It cannot reopen a terminal writer
or resolve an uncertain effect by assertion. Silence, a notification, stale or
partial answers, and PR approval are not authority. A spec deviation still needs
exact amended approval.

After recording a new wait, the Lead may make one bounded foreground attempt
using the owner's already configured desktop notifier, with an opaque job
reference and no spec, paths, diagnostic, tokens or PR contents. Record the
attempt before invoking, and its success/failure/unknown separately; don't
resend automatically after interruption. Missing client, failure or unknown
delivery leaves the durable question available in the Lead; even successful
invocation is not proof the owner saw it. No default notifier installation,
arbitrary commands from evidence, remote notification service or detached loop.

A later owner-requested follow-up stays within the latest exact approved spec
and on the same open, same-repository PR, whether draft or human-marked ready.
Require a new explicit bounded assignment naming the original job, pinned PR
identity and observed draft/ready state, exact remote `H/T` (topic/base), exact
task, approved appendix path/raw digest/mode and decision, verified setup,
checks and remaining limits, plus separate authority for any downstream push
and body edit not already covered by the original decision. A PR message is
input, not authorization. Stop on merge/close, changed identity, or unresolved
publication/writer/repair effects. If draft/ready state changes, stop before
further effects. Only an explicit new owner decision binding the same still-open
PR, its newly observed state and exact head/base may authorize remaining work;
it cannot rewrite earlier observations, settle an uncertain effect by itself,
or allow a second reservation/dispatch for the same trigger. If base or head
moved, use existing explicit external-history inspection and approvals before
pinning `H/T`. A material spec change or work outside the approved appendix
stops this path and needs separate planning, not a correction in disguise.

Use the original `repair.json` (not a new budget or ledger). Add one narrow
`follow_up` reservation category, deduped by the existing PR/head/base/category
trigger and exact bound decision/diagnostic. It is a new owner assignment, not
a CI failure, integration correction, or no-edit revalidation; it spends active
time, with later native corrections charged under the same existing limits.
Use clean `Q = H`; any required integration is separately handled by the
existing integration/adoption procedure first. Extend `plan_repair.go` narrowly
to admit this category only with non-revalidation input and the exact existing
appendix, verified prior spend and the original setup/brief limits. Record the
owner's exact task in the bounded Lead-authored assignment; preserve exact
restore/prepare/review/seal checks, bind and claim once, and never set independent
publication authority on the linked seal. Do not hold the original lock across
prepare/seal/run. An interrupted reservation with no known outcome stays open;
close only on verified disposition, real consumption and quiescence under the
original lock. No refund, rekey, or second claim for the trigger.

Run one fresh linked private job with one fresh native implementer (only that
job's verified local continuations reuse its child). No old native state or
host credentials enter the new job. Recollect exact reviewed, checked candidate
after confirmed destruction; reaccept delta and complete outgoing history,
reconcile downstream impact and finalize appendix deletion. Reverify the pinned
PR identity, observed review state and exact refs before dispatch, before and
after each granted publication effect (using the intended head after the push),
and at handoff. Push only a fast-forward with the exact lease and update only
that PR under the same body constraints. Review state is an observed precondition,
not a Git lease: if it changes during an effect, preserve the observations and
stop, without undoing the effect or changing PR state. Never convert draft/ready
state, request review, post comments or merge.

Reuse the existing final-head CI identities, evidence joins and tested-revision
checks as read-only verification at the exact follow-up head, substituting only
the follow-up's pinned draft/ready precondition for the draft-only observation
gate. Keep initial delivery and autonomous CI repair draft-only; do not route a
ready PR (or a follow-up CI failure) into automatic repair. Report the exact
bound failure or verification gap to the owner. Local verification and pending
CI are not a published or green result. Report original and linked evidence,
decision and budget in the handoff.

## Verification and implementation footprint

Use the existing stop mode and frozen inputs; add only the preserve command
option, receipt/intent checks and status guidance for implementation records.
Keep old records readable without inventing new evidence for them. Add a
small cookbook recovery/inspection contract and a Lead recovery reference or
equivalent focused edits to delivery, final-head and repair-record references;
no new execution mode or schema is required for human-wait. Add only the
linked follow-up category checks to plan admission and reuse existing seal,
native turn, review, validation, collection and cleanup verifiers. Do not
weaken strict evidence parsing, timing or stop authority to admit a recovery.

Offline acceptance (no model, credentials, SSH or GitHub):

- Extend one existing implementation fixture with exact staged, unstaged and
  untracked bytes (and an ignored sentinel). Simulate a failed wrapper after
  dispatch and an orphaned intent before acknowledgment. Assert host lock
  conflicts have no effect, the preserve request fences late claims before
  observation, byte/index/HEAD identities survive, no second launch or destroy
  occurs, and status/resume/collect do not upgrade an incomplete attempt.
  Table-test missing/mismatched fence/stop receipt, unresolved timing and
  corrupted preservation intent. Interrupt prepare with no verified locator:
  even a valid fence must not produce a checkout path, readable-work claim or
  collectible state. Retain existing destructive stop tests.
- Extend the delivery transcript and reuse a local bare Git fixture: pre/post
  snapshots at exact full OIDs, appendices and IDs; desired/old/foreign heads,
  unavailable and lagging reads, lost create with zero/one/multiple matches,
  exact adoption vs wrong/closed PR, and exact vs stale/conflicting body. Verify
  ordered allowed/forbidden reads and effects, including zero probes without
  grant, no second create, and a real local lease rejection leaving an external
  ref unchanged. Model crash after intent and after observed effect before
  receipt; no mocked success stands in for the observation.
- Extend repair fixtures to check exact follow-up seed/appendix/seal, original
  claim and budget continuity, and refusal with unknown earlier spend or repeated
  trigger. Exercise a ready follow-up on the same open PR with read-only CI
  verification at its exact new head, plus a draft/ready state mismatch refusal
  before dispatch or the next effect. Assert no state mutation, review request,
  comment, merge or automatic repair on failing ready-PR CI; retain draft-only
  cases for initial delivery, creation adoption and CI repair. Exercise the private wait/answer
  record with a simulated owner and stub notifier (absent/failure/unknown as
  well as success); neither intent nor notification may authorize a launch.
  Treat transcript tests as checks of procedure and fixtures, not of real APIs
  or compliance by a native model. Assert outcomes and effects, not just prose.

Reuse fixture setup and table-test pure decisions rather than multiplying
full CLI, Git or native runs. Keep routine tests within existing Linux/macOS
`scripts/check-cli` and plugin gates. No sleeps, polling against external
services, extra macOS jobs, skipped cases or workflow edits to meet runtime;
measure the targeted and full suite on both platforms and report unmeasured
runtime or regressions. Keep the live proof out of routine CI.

The following are operational proof gates, not open product decisions. Before
running them, separately authorize the exact disposable targets, effects,
resource/time bounds and stop conditions:

- One verified SSH cookbook and a disposable repo/private context. Interrupt
  transport while the original writer holds a known uncommitted edit. Observe
  the actual remote process/ownership, restore access, fence delayed execution
  and prove quiescence before inspection; show exact recovered bytes and index,
  no second writer, owned-service cleanup and no copied auth in preserved state.
  Demonstrate both the unreachable blocker and positive preservation. The
  earlier post-commit/restart probe does not prove this case.
- One authorized disposable GitHub draft and bounded reads/effects, using
  existing access only. Withhold acknowledgments at push/create/body boundaries
  against that one draft (do not submit create twice). Verify exact recovery
  and owner identity adoption while draft. Then, after the owner independently
  marks the same PR ready, verify one explicitly authorized isolated native
  follow-up through collect, leased push and read-only exact-head CI. Wranglr
  leaves PR review state and merge authority alone. Exercise one durable wait and explicit answer,
  plus one local desktop notification attempt with owner consent. Distinguish
  notifier invocation from human receipt. Do not test by writing to a real
  delivery PR or changing CI workflow/permissions. Agree on cleanup of any
  disposable assets separately. Report unobservable API or native behavior,
  unavailable required checks, and absent owner authorization as missing live
  proof, never as a substitute pass from offline fixtures.
