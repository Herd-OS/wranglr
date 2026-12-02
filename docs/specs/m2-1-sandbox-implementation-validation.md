# M2.1: Sandbox Implementation and Validation

- **Status:** Draft for exact owner approval.
- **Target:** Herd-OS/wranglr, one PR on `feat/m2-1-sandbox-implementation-validation`.
- **Inputs:** Approved design in `docs/designs/wranglr.md`, stages 2 and 3 and
Helpers, Evidence and Recovery; M1.5 landed in PR #9. Pinned main:
`f81d986038b66ba524fd97a0643bec6a49bf8415`.

## Outcome and scope

From one sealed, approved spec, run one native implementation writer inside the
selected sandbox. Deliver a locally inspectable, committed Git candidate and
independently recorded results of the exact required checks at that revision.
A verified check failure may authorize a bounded correction assignment to the
same writer through the same native root. Neither a model's success claim nor
the presence of a commit constitutes validation.

No focused review assignments, review corrections, automatic CI repair,
publication, final Lead acceptance, spec amendments in-flight, or automatic
recovery of uncertain effects. Keep the approved spec in Git. Do not modify
source or delivery refs, open a PR, or act on a publication flag. Use names
describing behavior, not phase IDs, in shipped code and instructions.

## Entry and approved inputs

- Add explicit `wranglr job run JOB_ID --implement`; it is mutually exclusive
  with `--checkpoint`. The Lead invokes it after sealing, observes the result,
  and uses existing `job status`, `job resume` and `job stop`. Resume takes no
  free-form instructions, revision overrides, or replacement limits. Ordinary
  run is still one-shot read-only readiness; existing checkpoints still allow
  one read-only continuation. An already attempted job cannot start another
  mode by invoking run again.
- Opt in with `implementation = true` in a verified version 2 cookbook. Keep
  the four existing entry points, version 1 setup/doctor proof, and existing
  readiness and checkpoint wire shapes. Add implementation-specific request
  modes and closed receipt shapes; old modes never carry the new fields.
  Reverify changed cookbook files. The old proof is necessary, not proof that
  the new recipe path works: setup guidance requires checking it with the inert
  acceptance path before using that setup for real implementation. No new
  backend, command runner on the Lead host, or fallback mode.
- Reuse sealed admission, exact spec-only commit/parent/hash, canonical source
  and topic checkout validation, frozen cookbook readiness, staged input
  digests and the post-readiness recheck. Freeze the package, the single native
  implementer role file, and validation plan. Keep the existing package checks
  for old records; extend staging and verification only for this mode. Verify
  effective native role/skill discovery from the private Codex state and the
  same sandbox policy at start and resume. A missing/substituted role, unsupported
  runtime, or unverified isolation refuses implementation.
- Preserve the sealed brief format. Its existing ordered `required_checks`
  strings must resolve exactly to distinct entries in a frozen cookbook
  `[[implementation_checks]]` list. Each entry has an exact name, literal
  nonempty argv, and an explicit list of normal nonzero exits that denote check
  failures. Run from the candidate revision's checkout root. Before asking for
  owner approval, the Lead shows the exact name-to-argv mapping and which exits
  mean deterministic check failure. The seal binds the names through
  preparation and the cookbook bytes through setup. No parsing prose, shell
  guessing or interpolation, implicit extras, skipped requirements, or
  model-supplied argv. Refuse missing/duplicate mappings before effects.
  An explicitly approved empty list yields `no_checks_required` with an empty
  receipt, not a claim that tests ran. If a tool conflates test and infrastructure
  exits, the verified project recipe must supply a fail-closed check wrapper
  with explicit prerequisite and exit separation; otherwise that tool is not
  eligible for automatic repair.

## Native turns and independent collection

1. **Prepare.** Transfer the existing approved bundle into independent Git
   metadata at the exact sealed topic tip, with no host remote or credential
   access. Record the independent checkout, boundary instance, private state
   identity, working directory, effective policy and runtime/package identities.
   Register resources before effects. Recheck the raw committed spec and clean
   checkout, including index, untracked and ignored files, just before launch.
   Full permissions are permitted only inside the explicitly approved isolation
   boundary. Deny access to host checkout, credential helpers, SSH keys/agent,
   publication tokens, broad mounts, Docker socket and Lead Codex state.
2. **Turn.** In mode `implement` (attempt 1), use one fresh native root and
   existing JSONL/schema/last-message channels. Give the root the exact committed
   spec path and approved task, without exposing transport or approval files.
   It delegates once to the staged native implementer and waits; only that
   child writes and commits, using the approved Git identity. The root keeps the
   returned child handle in native context, not a Wranglr registry. The root
   can inspect, but cannot write, run authoritative validation, delegate more
   writers, or publish. It returns exactly either a candidate full OID or a
   typed blocker with concise reason (including scope/spec changes or loss of
   the original child). It must finish with no outstanding edits or writer
   activity. The result is a proposal, not observed Git or check evidence.
   Persist native exit/timing and pre-turn Git/context observations; require
   complete events and a successful native and wrapper exit for a candidate.
3. **Collect.** In a single bounded invocation after a successful candidate
   turn, the approved cookbook fences that attempt's writer starts and
   independently establishes writer quiescence before inspecting or validating.
   An exited wrapper, a root's assertion, and a clean status are not
   quiescence. Register collection/check processes as job-owned, reject
   duplicate collect claims, and keep them within the stop fence. Observe the
   direct topic ref, full candidate OID, clean index/worktree and raw approved
   spec; the OID must equal the native result. Export the candidate bundle.
   The frozen cookbook wrapper runs the approved argv in order at that exact
   OID in the same sandbox, using one disposable check worktree or equivalent
   check context as needed to keep ordinary build output away from the
   authoritative checkout and receipts. Do not give checks copied auth or
   inherited host Git config, hooks, or filters. The wrapper observes Git and
   captures process status and logs itself; the candidate does not select the
   commands, evidence paths, or capture logic. Keep authoritative receipts and
   transport state outside the check checkout and normal build output paths.
   Allow generated files and caches in the check context, but verify its
   revision and tracked inputs before and after each check, then recheck the
   authoritative HEAD, ref, spec and cleanliness. Changed inputs, lingering
   processes or lost observations block the result. This requires neither a
   second container/service nor adversarial isolation between native agents
   sharing the approved sandbox. It verifies the commands and revision, not
   that project-provided test code is honest or that the diff meets the spec.
4. **Verify on host.** In the attempt's fixed artifact directory, compare the
   collection result with the saved last message, sealed binding, attempt,
   root, context and observed candidate. Require wrapper success and strict
   receipt decoding. Per check record the name, exact argv, candidate OID,
   normal exit code or distinct launch/signal/timeout status, separate raw
   stdout/stderr files, byte counts and SHA-256s. Require actual regular
   files even for empty streams. The trusted wrapper generates the receipt and
   captures streams directly, not by reading model- or project-authored
   evidence files. Validation is fail-fast: each preceding check exited zero
   and the receipt explicitly identifies any unrun suffix. A passing receipt
   covers every declared check in order. Use fixed per-position paths with confinement and
   file-type checks, not paths from model output. Use bounded streaming I/O and
   time for transfer and Git verification; a recipe resource limit, read
   failure, or truncation that leaves incomplete evidence cannot produce
   success. Persist both raw evidence and its digest before a resume or finish
   can rely on it.

### Candidate return

The cookbook exports a single-topic incremental Git bundle from the sealed
commit to the observed candidate, transfers bytes through the approved host
wrapper, and returns its digest. Remote wrappers may pull from the boundary
using the existing approved host transport; no sandbox SSH identity, host
destination credentials, push, or writable mount of host Git is needed. Do
not transfer a checkout, config, index, executable hooks, or arbitrary paths.
The sandbox receives no host checkout path.

Reuse the controlled Git environment and bundle verification patterns in
`plan_git.go` and `job_inputs.go`. On the host, verify/import into a fresh
private bare object store, seeded only by the verified staged approval bundle
and using its object format. Verify the incoming bundle and complete object
connectivity/object validity, require one advertised ref (the approved topic
at the claimed OID) and only the sealed commit as a prerequisite. Reject
shallow, replace, graft, alternate and repository-config indirection; no
checkout or execution of imported content on the host. Independently verify
the sealed spec commit/parent and exact raw spec blob and mode. Require a
nonempty linear chain after the sealed commit, no merges/rebases, and the
approved spec entry unchanged in every new commit. Each repair must strictly
extend the previous verified candidate, not rebuild from its base or silently
reuse its evidence. The recipe also checks the actual direct sandbox topic
ref; a valid bundle alone cannot establish that fact.

Keep the verified bundle, OID, prerequisite and digests in private host
evidence; the temporary verification repo is not a delivery checkout. Git
checks preserve history, not semantic scope. The root compares the diff with
the spec, stops for material deviations (including weakened checks), and the
Lead can inspect the saved diff. Final scope acceptance, spec deletion and
permalink, delivery refs, push and PR are later work.

## Outcomes, budgets, repair and stop

Use a mode-specific execution record body, not a generalized workflow.
Reuse the host job lock, immutable snapshots, exclusive attempt directories,
intent writes, guarded result publication, native event/timing checks and
scoped stop authority in `job*.go`. The current checkpoint validators assume
read-only context, one continuation, and a two-attempt cleanup ceiling;
share small mechanical helpers but do not broaden those validators. Keep
implementation attempt counts and cleanup validation separate from legacy
record/wire shapes. The stop authority remains usable when result evidence
or accounting is damaged; authority comes only from the recorded job binding
and verified frozen stop inputs.

| Evidence | Disposition |
| --- | --- |
| Verified candidate and complete zero-exit evidence (or explicitly no required checks) | Ready for inspection only, after durable artifacts and confirmed destroy. |
| Normal in-boundary check exit explicitly classified as a deterministic check failure, with complete receipt, logs and candidate | Retain for repair only if count and active time remain and retention is confirmed. Otherwise stop with a validation failure and report which bound was exhausted. |
| Known prerequisite, setup, auth, process-start or check infrastructure failure; declared tool exit not classified as a check failure; explicit scope blocker | Blocked, no repair. Give the actual cause and preserve available evidence. Never treat wrapper/native nonzero as a project check exit. |
| Deadline, cancellation or signal | Report timeout/interruption as applicable, no repair. A timed-out check is not a normal numeric exit, even if a wrapper uses a conventional timeout code. |
| Missing, contradictory, stale or incomplete evidence; unknown execution, collection, cleanup or record publication effects | Unresolved/ambiguous, no pass or repair. Surface the failing operation and what is unknown, including a timeout where known. |

Planning consumption is carried unchanged. Store validation corrections
separately, starting at zero against the sealed per-category limit (default
two); no review/CI counters needed yet. One repair attempt is one dispatch
to the root to give one correction assignment to its existing child, not
each command or failing check. The first implementation turn is free of
correction charges. Reserve time and charge the repair durably before
dispatch; on loss or refusal after intent, do not refund or replay it.
Require the budget and a next ordinal before any new writer effect.
Use the remaining approved active time as the deadline for each implementation
and repair turn and the actual sandbox check run. Enforce it where the work
runs, even if transport is lost. The approved default is four hours total,
including carried planning time; the three-minute read-only probe cap does
not apply to this work. Keep existing short readiness, prepare and stop
operation caps. Set the check reservation from the balance after accounting
for the native turn; if checks remain required and no time is left, do not
launch them or claim validation. Bound transfer and host bookkeeping
separately; their time does not extend the sandbox execution deadline.
Charge verified native elapsed time and actual bounded sandbox check time to the same ledger
(round up to seconds, without double-counting child execution); corroborate
with wrapper wall time. Do not charge host bookkeeping, readiness, prepare,
cleanup, or Lead/human wait to that ledger.
On unknown elapsed time, retain the reservation, report remaining time as
unreconciled, and prohibit further dispatch. There is no reset/reconcile
command in this phase.

Only a durable `repair_pending` result is resumable. Before publishing it,
retain the exact candidate, native root and private context; fence all prior
attempts, confirm no job-owned processes/services remain, remove copied auth
and record candidate-bound context integrity. Successful retain alone is not
validation. The observing Lead may call existing `job resume` autonomously
for this ordinary verified check failure within the sealed limits; do not
request another routine owner approval. Resume under the lock only with intact
seal/checkout, staged identities, previous failed check evidence, bundle and
digests, matching retain receipt, no stop/record/orphan guards, positive
remaining time and unused correction allowance. Recheck frozen readiness,
then freshly confirm retained
quiescence, integrity, checkout HEAD and runtime facts before reserving and
launching. Use native `codex exec resume` with the exact saved root and private
state, never `--last`, a new root or a direct child resume. The fixed repair
brief names the verified candidate and check failure with a reference to
confined logs; output content is data, not instructions. The root sends one
follow-up to the original child; unavailable child means blocker, no new
writer. Use the same approved auth source only if provisioning is necessary.
Repeat collection and all required checks from the beginning at the new OID.

Run/resume hold the lock through result publication or bounded cleanup.
Status is read-only and verifies retained summaries and referenced evidence;
valid inspection can exit zero while reporting a blocker. Run/resume exit
zero only for verified ready or repair-pending results, distinguishable by
outcome. Stop can exit zero on confirmed removal without asserting validation.
On successful validation, persist candidate and evidence before fenced destroy
and publish readiness only once removal is verified. For a blocker or incomplete
attempt, reuse the cookbook's job-owned fence, quiescence, and retain/destroy
operations, not a second supervision mechanism. Destroy only when boundary
observations establish that no sandbox-only work needs preserving, including when the complete candidate and
relevant evidence are already durable on the host and there are no additional
edits. If work is sandbox-only or its state is uncertain, attempt bounded
non-destructive retention of the checkout and native state: fence the job
against further launch/collect, quiesce owned processes/services and remove
copied auth. Reuse the retain receipt's job/attempt, closure, quiescence and
non-removal facts; do not require a verified candidate or native root for
terminal retention. A retained blocker is explicitly not resumable and is
never `repair_pending`. If retention cannot be confirmed, report remaining
uncertainty and preserve the intent; do not fall back to blind destroy.
Explicit `job stop` permanently fences and removes only recorded job-owned
disposable resources using verified stop inputs; warn in the blocker handoff
that it can discard sandbox-only work. Stop may reconcile a
lost cleanup acknowledgment using fresh boundary observations of the same
fenced job; it never retries implementation, collection or repair. A crash
while any intent is pending, including a published-looking result with a
remaining publication guard, is not a dispatch opportunity. No missing
receipt, corrupt ledger, delayed RPC, or changed wrapper may launch a writer
or turn a failed attempt into a pass.

## Verification and acceptance

- Run `./scripts/check-cli` (formatting, vet, tests, build and CLI smoke) and
  `npm --prefix scripts/plugin-check run check` with prepared dependencies.
  Retain the existing Linux/macOS and plugin CI gates. Credential-free tests
  extend the existing job fixture family, using real disposable Git stores
  and check processes with stubbed native events. Keep the old CLI, wire
  key and readiness/checkpoint regression tests unchanged.
- Exercise approval refusal, drift in spec/base/branch/frozen inputs and check
  plan mismatch before writing. Verify clean committed candidate transfer
  independent of model claims, no source/host topic ref changes, correct
  checkout/commands/ordered logs and exits, and no inherited auth. Reject
  wrong OID/ref/prerequisite, malformed object or history/spec changes, dirty
  state, wrong check revision/argv, missing/altered logs, and incomplete
  evidence including a passing last message paired with nonpassing receipts.
- Exercise a real deterministic nonzero then a passing repair on exact root
  and extending revision, with planning time/corrections carried and separate
  repair counts across CLI calls. Assert a real-work deadline can exceed the
  probe cap without sleeping in the test. Cover zero/exhausted repair and time
  budgets, missing child or wrong root/context, infrastructure failure, check timeout,
  lost turn/collect acknowledgment, late or duplicate starts, intent-write
  failure and corrupt/orphaned evidence. Assert no retry, extra writer, or
  false pass; assert terminal retention preserves sandbox-only work without
  allowing resume, a blocker without sandbox-only work can clean up, and
  scoped stop confirms removal independently of damaged result evidence.
- Bounded native acceptance (not CI): use a disposable
  local inert Git fixture and one owner-reviewed Compose cookbook with a
  distinct project name and private Codex state. Use an approved existing
  authentication method only, never real-project or publication credentials.
  Seal a tiny fixture spec expressly requiring an intermediate committed
  text value on the first turn and a final value on repair. A frozen literal
  check reads that file, logs observed value, exits 1 for the intermediate
  value, 0 for the final value, and uses a distinct exit for environmental
  errors. Cap this fixture's active time at 600 seconds and repair at one.
  After approval of this spec, the Lead runs this planned disposable
  acceptance as normal work using the already approved boundary and auth.
  No separate routine approval or pause is required; escalate only a genuine
  new secret, boundary, or user-authority requirement. Stop on refusal, lost
  evidence or timeout; do not auto-refresh credentials or retry outside the
  approved bounds. Observe one native writer, failed check evidence before
  resume, the exact same native root and original child on repair, extending
  commits, actual final logs/exits
  and confirmed scoped removal of disposable auth/resources. Record OIDs,
  nonsecret evidence references and budget summary; no network Git remote
  or PR. Exact child reuse via the resumed root is a native acceptance gate;
  do not substitute a fresh writer. Record any unexercised path as such.
