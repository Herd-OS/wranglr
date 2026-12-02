# M1.5: Sandbox Job Recovery

Design: [`docs/designs/wranglr.md`](../designs/wranglr.md), Helpers, Evidence
And Recovery and the agreed M1 breakdown. Prerequisite: merged approved
sandbox readiness (`fdc4025`); pinned base `24905f1650b8efe489c580f0aa2fd586992b111e`.

## Scope

Inspect recorded sandbox jobs, continue one verified saved root once, and
reconcile or remove only the selected job's disposable execution resources.
Exercise the lifecycle before feature dispatch exists with a distinct,
read-only checkpoint run. Do not change what sealed approval authorizes.
No feature implementation or review workflow, repairs, spec amendments,
arbitrary follow-up prompts, scheduler, background service, provider framework,
distributed lock, force option, host Lead resume, App Server job transport, or
publication. Use feature names, not phase identifiers, in shipped code,
comments, diagnostics, help and instructions.

## CLI and states

| Command | Behavior |
| --- | --- |
| `wranglr job run JOB_ID` | Unchanged default, including on capable cookbooks: run one fresh bounded readiness turn and attempt destructive stop. Readiness is successful only with validated evidence and confirmed removal. Its root UUID and sandbox are evidence only, even if cleanup failed and some context still exists. |
| `wranglr job run JOB_ID --checkpoint` | Explicit alternative for an unused sealed job and an opted-in, verified v2 cookbook. Run the read-only checkpoint start below. No automatic fallback in either direction. |
| `wranglr job status JOB_ID` | Local, read-only summary of recorded state, not a remote liveness query. Report job kind, outcome/stage, last attempt, recorded consumption and remaining allowance (or unknown), and whether stop or reconciliation is needed. A paused result means eligible for fresh checks, not that the boundary was just queried. |
| `wranglr job resume JOB_ID` | No session selector or prompt arguments. Only a verified paused checkpoint is eligible. Recheck locally and in-boundary, then attempt exactly one native continuation of its saved root. |
| `wranglr job stop JOB_ID` | Bounded destructive stop/reconciliation using recorded authority. Never starts Codex, re-provisions auth, or makes a job resumable. A previously confirmed removal is a no-op success; an unused job has nothing to stop and remains unused. |

Use the existing job ID validation, directory and nonblocking exclusive lock
on the directory itself. Run, resume and stop hold it from record validation
through their last effect, cleanup and durable write, including cancellation.
Keep sharing it with existing planning operations. Status may take the same
lock for a coherent read; on contention return `busy` without reading mutable
evidence. `busy` means host lock held, not that a remote process is running.
When there is intent but no held lock, report unresolved intent, not idle or
safe to retry. No new lock file, stale-lock override or PID-based takeover.

Keep stdout to one JSON summary for a well-formed command and send diagnostics
to stderr; use the existing usage convention for invalid arguments. Successful
status includes readable states such as `unused`, `paused`, `ready`, `completed`,
`stopped` and known failed/interrupted outcomes; use a nonzero result for busy,
unreadable or inconsistent state. Effects report nonzero on refusal, uncertain
cleanup or other failure. Report a safe evidence location, reason and next
action; do not stream private transcripts or credential material. The summary
must distinguish known removed, verified quiescent but retained, and unknown
boundary state. Root IDs in historical readiness evidence are not selectors.

- `paused` is reachable only from a successfully completed and accounted
  checkpoint start, agreed result/collection, proven quiescence and retained
  verified context, durable evidence and enough time for a continuation. It is
  the **only** resumable state. No idle native process is kept waiting.
- `completed` means exact-root continuation succeeded, post-turn evidence
  agreed and removal was confirmed. Stop on a paused job invalidates the
  checkpoint by persisting stop intent before effects; after removal it is
  `stopped`. Stop reconciliation preserves the original attempt outcome and
  accounting, including unknowns. A later cleanup does not certify a failed
  turn or synthesize a successful completion.
- Pending, interrupted, timed-out, failed, contradictory, unreadable or
  orphaned attempts cannot be promoted to `paused`. After a resume dispatch
  intent there is no second resume, including on lost acknowledgment. A
  locally refused preflight that made no effects may leave a checkpoint
  intact; remote verification that cannot establish the checkpoint blocks
  continuation. A successful repeat of a cleanup command cannot reset the
  duplicate-run guard. If further execution is needed after terminal or
  ambiguous state, do not create a replacement under the same job ID.

## Checkpoint and cookbook contract

Keep the four existing entry points and the v1 setup proof wire format. Add one
optional v2 cookbook config capability, `checkpoint_resume = true` (default
false, invalid for v1). Its config, documentation and scripts are covered by
normal setup selection, verification and sealed handoff. Changing the selection
or adding the capability requires re-verification before admitting a new job.
The capability commits the recipe to the additional modes below; v1 proof
alone is not evidence that the v2 checkpoint or disconnect path worked. Legacy
requests get no new fields or modes. Do not infer capability from versions,
script names, the presence of a UUID, or output of an older proof.
One compatible disposable recipe is sufficient for live proof. Do not ship a
platform-specific provider or generic supervision backend for retained context;
otherwise use the existing cookbook agreement.

For checkpoint requests only, add `mode` and a monotonically ordered
job-scoped `attempt` (1 for start, 2 for resume). Retain always closes through
attempt 1; destroy names the latest possibly dispatched attempt but closes
the entire job. Reuse the v2 job binding and artifact layout. Add these
semantics to the existing operations:

| Operation | Checkpoint behavior |
| --- | --- |
| Prepare (`checkpoint`) | Stage the approved bundle and pinned package as today. Return the same independently observed facts plus a stable private-context identity. Record the actual boundary instance, independent checkout and private Codex state identity, including stable working directory and effective read-only sandbox policy. Identity must distinguish replaced state from the original even at the same path. |
| Turn (`checkpoint` / `resume`) | Run exactly one native `codex exec` / `codex exec resume` with JSONL, output schema and last-message capture, inside the same boundary, working directory, private Codex state and effective read-only policy. Resume receives `session_id` from the durable checkpoint, never `--last` or an ID supplied by the user or model. Check actual binding and context again immediately before launch; reject missing/replaced context or runtime mismatch, no fresh start on failure. Return attempt-bound timing and observations as for readiness, plus the context identity. |
| Collect (`checkpoint` / `resume`) | Independently confirm the same clean Git binding, context and actual checkout plus the saved result, tied to the attempt. It cannot attest to quiescence on its own. |
| Stop (`retain` / `destroy`) | `retain` is only for the expected checkpoint, after collection and again just before resume. Confirm there is no owned execution and fence all starts through attempt 1; leave the same checkout and private saved context, but stop job-owned processes/services/previews and remove copied job auth. Return fresh proof of these facts and the context identity and integrity reference. `destroy` fences all starts for the job, stops owned execution and removes its disposable resources including private context and auth. Confirmation requires quiescence **and** removal. |

The checkpoint is a fixed two-turn probe, not a workflow decision interpreter.
Start requires the same admission checks as readiness, frozen prerequisites
and non-model readiness included. In the read-only root, explicitly invoke the
pinned execution skill in a separate checkpoint mode: verify the committed spec
as for readiness, acknowledge a short, host-generated nonsecret challenge and
retain it in the conversation. The closed result is the readiness fields plus
`checkpoint_token`. The continuation prompt requests the same check and the
previous challenge without supplying its value. Pass the challenge only to the
start prompt, not via the resume request, schema, environment or files visible
to the resumed model. Keep expected hash and skill marker out of both prompts.
Do not ask for implementation, delegation, validation, or publication. The
existing readiness mode and schema remain one-shot. A checkpoint result is
not an implementation or human approval signal.

Require strict native event evidence for a single completed root turn, matching
last-message and collected results, numeric successful exit and consistent
timing. Bind the saved root to the observed start `thread.started` UUID; the
resume stream must independently identify that same UUID and complete. A token
match proves exercised conversation continuity, not authority or correctness
of other model recollections. A partial stream may yield a diagnostic UUID
only. The private Codex home and native state needed for exact lookup stay in
the boundary; do not scrape history, copy transcripts to the host for resume,
or restore from the Lead's personal home. The recipe keeps a boundary-owned
association of job, root, private state and retained context integrity (an
opaque native state snapshot identity or verified digest, not transcript
parsing). Fresh retain proof and turn precheck must match that same context.
If the recipe cannot support these observations with the pinned runtime,
refuse or leave the capability off.

## Quiescence, cleanup and frozen inputs

Wrapper exit, local signal or process-group kill, SSH loss, model output,
missing exit data and host lock release do not establish remote stop. Even a
zero wrapper exit is insufficient without verified boundary evidence. A
capable recipe must register starts under exact job/attempt ownership in the
boundary before they can run; it must inspect and fence delayed dispatches as
well as stop or observe the end of the root, descendants and other owned
writers. Use the selected environment's existing ownership controls (for
example an exact job container and its job-owned storage), not process-name
matching or shared service teardown. A retain fence prevents a delayed attempt
1 from starting after inspection while permitting the one authorized attempt
2; destroy prevents either from recreating effects. Keep only the minimal
nonsecret boundary bookkeeping needed to establish this, even after partial
prepare or loss of transport. This is recipe-local effect ownership, not a
second host lock or a distributed coordination protocol.

New stop invocations use fresh artifact directories. Checkpoint receipts
require a successful wrapper exit and strict `stopped.json` bound to the job,
mode and attempt. Destroy requires `quiescent: true` and
`job_resources_removed: true`; retain requires `quiescent: true`,
`job_resources_removed: false`, confirmation that owned services and copied
auth are gone, and matching boundary, checkout, retained root/context and
closed-through attempt. For checkpoint jobs, already-absent resources count
only if absence is verified and delayed starts are fenced. A retain mismatch
or failed observation cannot start a replacement. Use destructive stop for
terminal failure or explicit stop, never to create a fresh resumable environment.

Resume uses the recorded sealed approval binding and frozen inputs, never
restaging from the current source, selection or plugin cache. Validate that
the original sealed handoff still matches the execution record and that its
recorded approval and limits remain intact. Reopen only the expected private
snapshot paths; verify exact file identities/modes, config/entry points,
declared inputs, approved bundle, package and skill digests against the
recorded verification and staging identities. Recheck prerequisites and the
frozen non-model readiness test. In the boundary recheck the same direct topic
ref, exact approved HEAD and sole parent, raw spec blob hash, clean index and
worktree including ignored files, independent Git metadata, private state,
native skill resolution, Codex version, working directory and permissions.
No replacement boundary, checkout, plugin, account or policy on drift. For
resume alone the cookbook may provision the same approved auth privately after
fresh quiescence proof and verification; do not retain copied auth at pause or
expose it in commands, records or artifacts. On auth failure report the blocker;
there is no automatic account change or retry.

Stop only needs independently valid recorded authority (job identity, binding,
verified stop command/args and its declared stop dependencies). Reconstruct
legacy authority from the execution record's verified config identity and
stop input identities rebased onto the expected frozen snapshot path; do not
trust a path merely because a record names it. A corrupt result, damaged
skill, unrelated setup edits or missing host source checkout must not prevent
safe stop. If the authority, job ownership or stop inputs cannot be validated,
do not execute an alternative command; report which exact boundary needs
inspection. Historical readiness attempts and noncapable v2 recipes keep
their existing stop request and receipt: successful invocation plus the exact
`job_id`, `quiescent: true` and `job_resources_removed: true`, based on actual
boundary observations. No new fields, attempt fence or recipe upgrade is
required retroactively. That receipt is cleanup evidence, not the stronger
delayed-start proof required for checkpoint continuation, and cannot authorize
resume. If the legacy recipe cannot verify safe cleanup after an ambiguous
start, leave cleanup unknown; do not infer safety from disappearance of the
wrapper, transport loss or an inconclusive absence check.

## Durability and budgets

Use the existing private host job directory and atomic, synced record writes.
Keep the current readiness writer/records compatible; give checkpoint records
an explicitly versioned shape. Store an attempt kind, ordinal, stage/intent,
job/boundary binding, wrapper and native evidence locations, checkpoint identity
and consumed allowances. Keep per-attempt invocation directories and immutable
raw streams, result, observed facts and wrapper status; repeated stop attempts
get fresh directories/receipts even for a legacy job. Before any effect, sync
its intent and referenced inputs, including a turn reservation before launch
or stop intent before destruction. Sync evidence before publishing state
derived from it. On missing, malformed, orphaned or inconsistent records,
unexpected paths, duplicate JSON keys or failed persistence, fail closed. Do
not overwrite original evidence; a validated cleanup receipt can record removal
separately from corrupt or unresolved turn evidence. If effect completion could
not be persisted, next use must see unresolved intent, not repeat the effect
as though it never happened. No PID file as execution authority.

Carry the sealed active-time and correction limits and planning consumption.
At most two model turns total per checkpoint job. Bound each by the lesser of
three minutes and remaining approved active seconds; enforce a bounded
deadline where the native process runs as well as at the wrapper. Round verified
native elapsed up to seconds, validate against deadline and measured wrapper
wall time and add it once per attempt, including a known failed native turn
with independently valid timing. Do not charge human-wait between commands.
Always reserve in advance; if timeout, cancel, disconnect, corrupt timing or
launcher loss prevents reliable reconciliation, retain unknown consumption and
the reservation. Do not treat it as zero, invent elapsed time or retry with a
new budget. Cleanup proof alone cannot settle missing consumption. Preserve
the approved finite per-category correction limits and their carried counts;
the probe dispatches no corrections, including on exhausted time or evidence
failure. No retry loop or allowance extension.

Keep the existing 15-second readiness and three-minute prepare/collect caps;
each stop operation, including retain, has a one-minute cap. On failure,
cancellation or timeout after effects are possible, attempt one bounded
destructive cleanup with a fresh context even when the caller was cancelled.
Host loss can prevent that attempt; later explicit stop reconciles under the
same lock. No automatic repeated cleanup; an operator can issue another bounded
stop once the boundary is reachable or evidence can be reconciled. Record
cancellation, timeout, lost transport and corrupt evidence distinctly. A
complete result with known cleanup is a success only when all required
observations agree; any uncertain cleanup is actionable, never success.

## Acceptance

Implement coverage alongside the existing job/recipe fixtures; run
`./scripts/check-cli` and `npm --prefix scripts/plugin-check run check` with the
documented locked tools for changed shipped plugin documentation or resources.
Use disposable Git/XDG roots, verified fixture
cookbooks and clearly simulated approvals through the real planning/seal
interface where appropriate. Keep routine checks credential-free, without
network, inference or a live provider. Fixtures must assert effects, not just
strings or fabricated state transitions:

- Start a real CLI checkpoint through admission, inspect `paused` after the
  start exits, continue from a separate invocation, and verify exact ID,
  token, unchanged Git/root context, consumption, cleanup and terminal status.
  Stop a different paused job and prove stop/resume/run repeats cause no
  duplicate launch or cleanup after confirmed removal. Check ordinary readiness
  success and failure, pre-feature records and a noncapable v2 recipe without
  new request or receipt fields. Check that ambiguous legacy cleanup stays
  unknown when the recipe cannot confirm it. No readiness UUID permits resume.
- Hold the actual job lock during an effect and verify busy/refusal for competing
  run/resume/stop and read-only status. Use synchronized fixtures for blocked
  writes and launcher loss between intent and outcome; no effect on an intent
  write failure, no replay of persisted intent after host loss. Status must
  not invoke any recipe. Check fresh stop receipts and exact-job resource scope.
- Model a boundary writer that survives the wrapper, including a delayed
  dispatch. Cancel, time out or drop transport. Without a fresh matching proof
  of fenced quiescence, assert no continuation and no false stopped result.
  With observable quiescence and removal, assert explicit stop reconciles the
  same job, leaves unrelated resources and records unknown timing honestly.
  Exercise stop timeout and lost stop acknowledgement, and explicit retry on
  reconnection without replaying the turn.
- Reject pending/rejected/changed approval, a tampered frozen snapshot or
  boundary binding, missing or swapped context, wrong root, invalid output,
  mismatched collection/exit/timing and ambiguous cleanup. Check carried repair
  counts, cumulative rounded accounting, no human-wait charge, insufficient
  time refusal and preserved unknown reservations. Corrupt turn evidence may
  still permit exact authorized stop; corrupt authority must not invoke stop.

Before claiming live acceptance, obtain explicit authority for one disposable
real isolated v2 cookbook, the actual supported Codex version and isolated auth.
Cap the exercise at two model turns and at most 120 seconds of combined active
time beyond carried planning time, enforced by the sealed budget and per-turn
remaining allowance. Cap live operations at 15 minutes, including a reserved
final minute for stop. Use a preverified cookbook; do not run extra paid setup
work inside that budget. Use the short, fixed start task to leave time for
resume. After `run --checkpoint`, check recorded remaining time and observe
actual quiescence at `paused`. Run `resume` from a fresh CLI invocation only
if enough time remains to attempt it; otherwise stop and record live acceptance
as blocked. Do not add a product flag to split or extend the budget. Verify exact
native root and returned challenge, clean unchanged Git, separate host evidence,
auth absence at pause and final removal without touching shared resources. In
the same boundary, exercise loss of a disposable job-owned non-model process's
wrapper through the recipe's ownership controls and verify independent stop;
no extra model turns are required. Record commands, boundary observations,
versions, receipts and remaining limitations, not secrets. If prerequisites,
authorization, time or environment are unavailable, report live acceptance as
not run or blocked, not passed from fixtures, a v1 proof or earlier experiments.

## Design Review

Review the proposed public checkpoint opt-in and the intentionally restricted
recovery envelope before implementation: a clean, read-only checkpoint is the
only resumable state here; interrupted or ambiguous jobs support inspection
and stop, not continued work. This leaves recovery of in-flight edits,
arbitrary decisions and changed approved inputs to later work. Review the
verification split as well: unchanged v1 setup proof plus explicit native v2
acceptance of the new modes, not an assertion that v1 exercised those modes.
If these restrictions do not satisfy the approved outcome, resolve the scope
before implementing broader recovery. Resuming a destroyed readiness job,
changing the approved boundary, or permitting continuation without verifiable
context, accounting or quiescence would change the approved design and requires
Lead review and explicit design approval, not an implementation fallback.
