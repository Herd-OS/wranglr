# M1.4: Approved Sandbox Readiness

Target: `Herd-OS/wranglr`, `feat/m1-4-approved-sandbox-readiness`, based on
`1de1fd9d0f3eccbf25a3e1261f935b2b61d897ae`. This phase implements the approved
[Wranglr design](../designs/wranglr.md) from the M1.3 sealed host handoff through
exact sandbox checkout, one bounded native readiness turn, evidence collection,
and confirmed cleanup. Success proves readiness at the approved revision, not
project validation, a deliverable candidate, or authority to start a writer.

## Host Admission

Expose `wranglr job run JOB_ID` and `wranglr job --help`. The synchronous helper
uses the existing XDG job directory and reports a structured outcome and private
evidence location, with diagnostics on stderr and nonzero exit for refusal,
failure or ambiguity. No inputs override the sealed checkout, ref, commit,
cookbook or allowances. The helper checks the local approval binding; it does
not authenticate chat, infer approval, or extend authorization. Keep the Lead
and execution workflow instructions in the packaged skills.

Before invoking a cookbook command or creating sandbox job resources:

1. Resolve the canonical private job directory by ID and acquire the same
   exclusive, nonblocking directory lock used by M1.3 review/seal. Hold it
   through result and cleanup recording. Factor the guard so M1.5 can acquire
   it for the same job; no second lock, project-wide job lock or distributed
   lease. Refuse a busy job before effects. Inspect durable execution state
   under the lock and fail closed on previous attempts, orphaned attempt
   artifacts, or unreadable/inconsistent state. Distinct jobs may run independently.
2. Require matching supported `prepared.json` and `approved.json` records and
   no `seal-pending.json`. Recheck the decision reference, exact approval
   binding, and persisted limits/consumption; reject missing, negative, unknown
   or over-limit values and no positive remaining active time. Equality with
   the planning correction limit is allowed: readiness spends no corrections.
   Pending, rejected and incomplete seals cannot run. Never infer approval from
   a review copy, a Git commit alone, or an exit status.
3. Verify the canonical source binding and the exact independent host job
   checkout from preparation. Reuse M1.3's Git and path checks: direct topic
   ref and symbolic `HEAD` on that ref (not the recorded base or default ref),
   both at the full approved commit, matching index and clean worktree including
   ignored files, and confined recorded spec path. Independently verify the
   sole parent is the recorded base and the tree delta is only a regular file
   addition at the recorded path, with the approved SHA-256 of the raw committed
   blob. Reject edited or substituted checkout, refs, metadata or content.
   Do not fetch, rebase, resolve a new `spec_dir`, or substitute the latest base.
4. Match the handoff's setup to the currently verified selection for the
   **source** root, including proof, boundary, location, config and all file
   identities. Require the job-capable cookbook agreement below and the
   selected prerequisites. Fail actionably on stale or unsupported inputs;
   do not auto-repair, reinterpret an old approval against new setup, or fall
   back to host execution. A changed setup requires explicit reverification
   and a matching newly approved handoff before launch.

Stage the exact job bundle, only the files named by the verified cookbook
contract, and the selected packaged execution skill and its required packaged
resources. Retain these private snapshots with the admitted attempt. Record
their identities, CLI version/revision, cookbook agreement version, and plugin
identity/version and resource hashes. Verify copied bytes and executable modes;
reject missing, changed or incompatible inputs. Preserve the cookbook's relative
layout and existing literal argument and confined-file rules. Job-capable recipes
must use the frozen paths for these inputs, including during stop, not reread
the live cookbook or plugin. No recursive dependency discovery, provider-specific
copier, full plugin cache, unrelated skills/roles, or mutable latest download.
Make the staged skill discoverable natively in the private job Codex state.

Pack a self-contained Git bundle advertising only the exact topic ref at the
approved commit, and verify that advertisement and bundle usability before
transfer. Use independent Git metadata and committed objects only; exclude
source/host working files, other refs, Git configuration and credentials. No
push, patch application, recreated spec commit, shared writable metadata, or
assumption of shared paths/objects. Use the existing bounded non-model readiness
check against the frozen recipe for the canonical source root. Recheck the
admitted host Git and setup bindings after readiness and before prepare. The
recipe consumes the verified bundle, not a moving host branch.

## Cookbook Delta

Version 1 remains valid for existing setup proofs, doctor, and Lead launch;
it does not support `job run`. Use `version = 2` as explicit job capability
on the same TOML keys and command arrays. Keep the existing v1 readiness and
setup-proof requests/results unchanged even for v2 cookbooks. V2 verification
still requires the actual M1.2 readiness, prepare, representative validation,
native start and exact-root resume, collection, and confirmed cleanup. The
verified config hash binds the opt-in; no new verification or seal format is
needed. Document both modes in the existing cookbook reference. The new
job request is `version: 2` and carries `job_id` instead of `proof_id`;
never interpret a proof as a job or feed job data to a v1 cookbook.

Keep the four entry points. Each job request carries the exact job ID, branch,
commit, parent, path, blob SHA-256 and private host evidence/artifact paths.
The recipe owns environment-side paths and explicit file transfer. In addition:

| Operation | Job behavior and evidence |
| --- | --- |
| Prepare | Import the staged bundle, establish an independent checkout on the exact topic branch and private Codex state, and stage the pinned execution skill. Return `prepared.json` with observed Git binding, clean index/worktree, job and checkout identities, independence/private-state confirmations, staged skill identity and actual sandbox Codex version. Check Git from within the boundary, including the full parent and raw spec bytes. Verify the supported Codex version and presence of the pinned skill before turn; an isolated checkout on the ordinary Lead host does not qualify. |
| Turn | Receive the prepared checkout identity, staged skill identity, schema and explicit seconds limit. Recheck the actual checkout binding and pinned runtime inputs immediately before start. Run exactly one fresh native `codex exec --json --output-schema ... --output-last-message ...` turn in that checkout, with explicit native skill invocation and read-only permissions. No delegation, project changes, validation or implementation; no resume. Return `result.json` separately from unchanged native JSONL stdout, diagnostics on stderr and exit status. Require a valid root UUID, exactly one started and completed turn with no failed turn, and a closed result schema with `ready: true`, the observed `spec_sha256` and `skill_marker` from the pinned skill. A model assertion cannot substitute for Git, version or cleanup evidence. |
| Collect | Return `collected.json` with the independently observed post-turn Git binding and clean index/worktree at the same checkout, plus the matching last-message result. Host acceptance compares pre/post facts to the approved binding and the returned result to the turn evidence. No candidate, project validation records or unrelated files are required. |
| Stop | Given the job ID, verify actual execution quiescence and removal of only job-owned disposable resources, including isolated copies of authentication, even after partial prepare or transport loss. Return `stopped.json` naming that job with `quiescent: true` and `job_resources_removed: true` only on confirmation. Keep host evidence; leave shared owner infrastructure untouched. |

Keep the existing readiness/operation caps (15 seconds, three minutes per
prepare/turn/collect, one minute for stop). Bound the native turn to the smaller
of three minutes and remaining active time, on the host and where the turn
actually runs if it can outlive the wrapper. Cancellation of a wrapper or
process group is not an environment-side deadline or cleanup confirmation.
Use the existing restricted recipe environment and owner-approved isolated
authentication only. No credentials in staged files or evidence, no access to
host home, full Codex home, SSH agent, publication credentials or Docker socket
from the boundary. No new authentication method or host configuration changes.

## Durable Outcome and Blockers

Use one private versioned execution record, separate from the M1.3 handoff, and
the existing separate stdout/stderr/exit and structured invocation artifacts.
Before prepare may run, durably record the attempt and that cleanup is pending;
before turn may run, durably record turn intent and its bounded time allocation.
Use atomic replacement and synchronize record/directory writes at these effect
boundaries so a crashed launcher cannot make an attempted operation look never
started. Failure to persist intent means no corresponding effect. Preserve
partial evidence, including no-exit/timeout distinctions and a valid observed
native root ID if available; never fabricate evidence for an operation that did
not return. Record the binding, execution stage, actual runtime versions,
artifact locations, carried-in consumption, allocated turn limit and observed
elapsed active time when trustworthy (whole seconds, rounded up). If time is
uncertain, retain the allocation and mark consumption unreconciled; do not
refund it, zero it, or create a new budget. Waiting and non-model operations
are not charged as turns.

This is a one-shot readiness proof. After any prepare attempt, try the pinned
stop operation under a separate bounded cleanup context, including on success,
ordinary interruption or turn/collect failure. Host process exit, released
lock, expired timeout, missing root ID,
or lost SSH/local transport never proves remote quiescence. Only matched stop
evidence backed by observations in the boundary closes cleanup. Report success
only when prepare, turn, collect and cleanup are all confirmed, under the same
job and exact binding. A cleanly stopped failure is still a failure. On hard
interruption, contradictory evidence, or failed cleanup, keep the pending or
ambiguous record and report the failed step, evidence path, job identity and
what needs inspection in the recorded environment. Do not delete or reset state
to make another launch admissible.

An existing admitted attempt never launches again through `job run`, even
after success or proven cleanup; a repeat reports that no new run was started
and identifies the prior outcome or blocker without invoking a recipe. A
preflight refusal before durable prepare intent has no sandbox effect and
needs no attempt record; scratch staging by itself cannot start anything.
Even on success, cleanup removes the disposable environment and its private
Codex state. The saved native root UUID is evidence, not a resumable session
handle. M1.5 reuses the guard and outcome evidence and can define persistence
for jobs intended to resume. M1.4 adds no session export, persistence or
recovery commands and does not automatically clear ambiguous records.

## Verification and Acceptance

- Use temporary real Git repositories, private XDG state and credential-free
  stub executables. Drive real M1.3 prepare/review/seal with simulated fixture
  decisions. Exercise v1 setup/doctor/Lead regressions and v2 proof compatibility:
  setup still validates, starts/resumes the exact root, collects both results and
  fails verification until cleanup is confirmed. Assert no job cookbook calls
  for pending/partial seal, mismatched records, changed checkout/ref/parent/tree/
  blob/index, ignored edits, unsafe paths, wrong source, stale setup, v1 job
  invocation, incompatible/missing staged inputs or exhausted/invalid budgets.
- Stub the cookbook as a separate execution-side directory with different paths
  and independent metadata. Actually copy and import the bundle, inspect Git
  before and after, and check a path with spaces and raw bytes sensitive to
  newline conversion. Deny access to host checkout data through the job request;
  verify source and sealed checkout are unchanged. Simulate native JSONL, schema
  result, and process status separately. Fail on wrong prepare/collect binding,
  changed tree, missing/wrong skill or version, malformed or incomplete events,
  failed exit, missing final result and mismatched stop identity. Exercise a
  source recipe/plugin edit after snapshot and show it cannot substitute turn
  or stop bytes. Assert no native service or credentials are required in CI.
- Exercise contention from two CLI processes, completed replay and launcher
  loss after intent. Model transport failure with a fixture-owned worker or
  separate boundary state that outlives the wrapper; assert the next invocation
  sees a durable blocker despite the released lock. Cover both actual stop
  confirmation and unreachable/unconfirmed cleanup, partial prepare, turn
  timeout and carried-forward budget. Assert at most one start for the job and
  that no failure path invokes a writer, another turn or publication. Run the
  existing CLI and plugin checks.
- At implementation acceptance, use one disposable approved sandbox (the initial
  Compose fixture is sufficient) with the actual packaged skill, versioned
  cookbook and installed Codex. Use labelled simulated owner approval for the
  inert fixture, not real project authority. Show a pending request refused,
  then transfer the sealed commit; independently inspect actual Git facts and
  clean status before/after the one turn. Prove actual native skill loading
  with observable evidence (for example a nonsecret marker available only in
  the staged skill, not the prompt or schema), one saved root ID, a bounded
  result, no writer, and actual cleanup. A replay must start nothing. Retain
  nonsecret evidence only. Run routine acceptance within the agreed boundary
  and limits; new access or credential use requires separate authorization.
  Missing native behavior or live cleanup proof is a blocker, not a mock pass.

## Deferred

Production `job status`, `job resume` and `job stop` (M1.5); implementation,
review and correction dispatch (M2); publication, draft PRs, release and phase
stacking. Existing separately authorized early draft behavior is unchanged;
readiness produces nothing publishable. No provider framework, App Server job
transport, generic recovery or scheduling subsystem.
