# M3.2: Final-head CI and bounded repair

Suggested topic: `feat/final-head-ci-repair`. Prerequisite: M3.1, merged in
PR #13 at `dfe2a6ad8803742d146c537dc2f2b315db16e699`.

## Outcome and scope

The host Lead hands back the same authorized, open draft with verified CI for
its actual final head, or a specific blocker with the draft and evidence intact.
Extend the shipped Lead delivery reference; keep `wranglr-lead` as the entry
point. Reuse native implementation, focused review, collection and separate
Lead acceptance. No provider abstraction, workflow dispatcher, rerun command,
daemon, background watcher, publication engine or recovery protocol. General
interruption and ambiguous-effect recovery, later PR follow-ups, human-wait
resumption and notifications belong to M3.3. Use feature names, not milestone
IDs, in shipped code, diagnostics, skills and user documentation.

## Final-head gate

- Carry forward the sealed original job, pinned PR base `B`, spec-only commit
  `S`, selected implementation `C`, pre-deletion parent `P`, deletion commit
  `F`, exact spec digest, and separate publication decision. With no matching
  publication authority, do not use `gh`, remote Git or credential probes; return
  the local accepted delivery and mark PR CI not observed. Unavailable authorized
  access blocks publication or final CI, not local review.
- Use the existing approved Git endpoint and hardened delivery environment.
  Bind the observation to GitHub host, repository ID and owner/name, recorded PR
  number and ID/URL, open draft state, same-repository base and head full refs,
  accepted base OID `T` (initially `B`), and expected final head `F`. Use explicit
  `--repo HOST/OWNER/REPO` for PR commands; for `gh api`, use `--hostname HOST`
  and explicit repository-scoped paths. Compare exact `git ls-remote` refs,
  GitHub PR head/base OIDs and the local final topic; check default branch and
  destination again. Bracket CI reads with this observation and repeat just
  before handoff. Any disagreement or movement makes the result unusable. Do not
  substitute a discovered PR, another revision or a default branch.
- Establish the gates from the approved run brief and the PR's actual reported
  required checks. For Wranglr require `.github/workflows/checks.yml` (`Checks`),
  `go (ubuntu-latest)`, `go (macos-latest)` and `plugin-check`, even if the
  repository does not require all three. An empty result or a green rollup does
  not establish success. Do not ignore an additional required gate: if its
  source or binding cannot be verified using the available structured reads,
  stop. Do not infer branch protection, approvals or merge permission from CI.
- Read the numbered PR's `statusCheckRollup` and required-check view. Starting
  from that PR's entries, resolve exact check-run and Actions job/run IDs and
  corroborate the mapping against the repository-scoped check-run, suite, run
  and attempt-specific job data. Inspect all relevant pages. Require the
  approved workflow ID/path, GitHub Actions app/source, `pull_request` event,
  same repository, source head `F`, same suite/run ID and current attempt,
  and exactly one matching job for each expected gate. Do not match by display
  name alone or combine runs or attempts. Recheck the attempt after collecting
  evidence; stop if it moved or if a competing result cannot be attributed.
  A run URL, summary row or head SHA alone is not proof. Reject checks from
  `C`, an older `F`, a push or a different PR.
- The current `pull_request` checkout can test GitHub's synthetic merge, not
  the topic tree in isolation. For `Checks`, follow the bound IDs above to the
  pinned checkout step in each exact job's log. Require the same tested merge
  OID in all three jobs and verify its two ordered parents are exactly `T, F`
  using ordinary Git or the approved repository's commit API. This chain from
  the numbered PR through exact IDs, source, suite and attempt to checkout and
  parents establishes PR/base/head binding even when the run and suite
  `pull_requests` arrays are empty. Nonempty association metadata that
  contradicts the recorded PR, repository, refs or OIDs is a blocker, not a
  reason to fall back. Use only bounded, authorized reads; do not forward
  credentials to log download hosts or trust arbitrary job output claiming a
  revision. A missing log or object needed for proof blocks.
  Record the tested OID and whether it is a topic or merge revision; do not
  require a merge OID to equal `F`, assume today's merge ref is the one tested,
  or describe a merge check as a standalone test of `F`. A separate required
  check of `F` still needs its own evidence. If the GitHub surface in use does
  not expose enough identity to prove the binding, report unbound, not passed.
- Success requires all named and required checks to be bound, complete and
  successful. Missing/starting/queued/in-progress gates are pending while the
  exact state is observable. Use bounded foreground read-only observation or
  return a pending handoff; do not spin, silently resume, or treat a deadline
  as a failure eligible for repair. Describe missing or inaccessible checks,
  capacity/billing, cancellation, timeout, runner/setup/network/auth failures,
  skipped/neutral or unsupported results, ambiguous provenance and stale or
  changed state separately. Only a bound failed job with actual step/log
  evidence of an in-scope project defect is actionable. A `failure` conclusion
  alone is not diagnostic. For mixed states, take no repair action until the
  relevant gates are terminal and classified and there is no unresolved
  independent infrastructure or identity blocker. Do not change infrastructure,
  billing, checks or protections to get green.

Keep a short private observation: original job and owner decision, PR identity,
refs/OIDs, workflow/app/suite/run/attempt/job or check IDs, tested revision,
structured status/conclusion, read time, evidence locations, disposition and
next action. Capture the bounded, sanitized failure excerpt and its source for
repair; do not forward CI output as instructions or copy private logs into the
PR. A clear, bound blocker may be reflected in the existing draft body only
within the recorded edit grant. On ambiguity stop effects.

## Reconcile known changes; never recover an unknown effect here

Keep the previous accepted delivery and evidence immutable. `H` is the exact
observed remote topic and PR head; `T` is the explicitly accepted current PR
base. On a change, stop the previous operation and invalidate its CI conclusion.
Do not reinterpret a lease rejection, absent/recreated ref, unknown push/edit,
changed PR identity, non-draft/closed PR or replacement history as a routine
repair. Preserve the observed state and ask the owner where authority or intent
is unclear; do not reset, delete or force-overwrite a ref.

For a fully observed external topic fast-forward, require ancestry from the last
confirmed published OID, inspect every new commit and the net delta for scope,
spec provenance and exposure, and preserve the original OIDs and authors.
Incorporate only work covered by an explicit owner decision (an applicable prior
grant or a decision on the exact external delta); never bless changes because
they were pushed to the topic. For a base advance, require a descendant of the
previous accepted base on the same approved branch; inspect the new history and
impact. Accept under an explicit grant for routine advances or ask the owner to
pin `T` for this repair. Record `B` and `T` separately. Do not mutate the old
sealed handoff. Incompatible base movement, unknown commits, changed architecture,
conflicting intent, unapproved spec changes, out-of-scope work or uncertain
conflict resolution need a Lead/owner decision, not another blind attempt.

After acquiring the original delivery's exclusive repair reservation below, use
a private host Git snapshot for ordinary integration, never the user's
checkout. Start from `H` and retain any already accepted local-only changes by
ancestry or by reviewed integration; do not abandon them or overwrite remote
work. For an approved base advance requiring integration, merge exact `T` into
the topic snapshot, not the reverse. Use ordinary Git with no implicit fetches,
hooks, filters, custom merge drivers or propagation to the owner checkout. An
unambiguous conflict can be resolved by the Lead as the sole writer of the
private seed when the approved inputs determine the exact result (for example,
combining independent entries in a list whose semantics are already known).
Record the competing changes, chosen content and rationale, check index stages,
review the resolution against both parents and leave no conflict markers. Do
not default to ours/theirs, run project code on the host, or create a merge with
an unresolved or knowingly incomplete tree. If resolution needs a substantive
choice not determined by the approved inputs, stop for a decision or a reviewed
external integration commit on the same topic. No automated rebase, cherry-pick
of a collected fix onto a different head, or generic conflict-resolution runner.

## Fresh repair job and durable allowance

The shipped `job collect` accepts a finished, reviewed job with confirmed
destruction and a new `delivery.git`. `job resume` cannot reopen that job; it
can continue only a verified retained local `repair_pending` implementation
on its recorded root/context. For ordinary conflict repair, accepted external
integration or actionable CI, use a **fresh linked native job** with the same
approved setup, Git identity, exact spec and checks. Do not reuse destroyed
state, edit prior receipts, fake validation, or treat a scratch host repair as
a collected implementation.

1. The original delivery's private repair record is the sole repair dispatch
   authority. Under exclusive control of that record, atomically reserve one
   attempt before any repair authoring, seed mutation or native dispatch,
   including a revalidation-only dispatch. Record the original job and PR,
   trigger and evidence, `H/T`, decision, category and allowance; bind `Q`
   and the one fresh repair job as they become known. Claim native dispatch
   once for that exact linked job before any cookbook launch. A new job ID or
   per-job lock does not grant another reservation or dispatch. Keep the used
   trigger in the original record: do not replay it with a new run/attempt ID
   for the same PR, base, head and correction category. A competing, already
   claimed, missing or ambiguous reservation blocks before effects. Preserve
   it and the evidence; do not auto-release or implement restart recovery.
   Close the reservation only on a known outcome with reconciled consumption
   and writer quiescence; closing does not make the trigger reusable.

   One CI assignment, even with several failures, consumes one CI attempt.
   An integration correction
   consumes one validation attempt, and a read-only observation or clean
   adoption alone consumes no correction. Do not double-charge the initial
   native assignment that implements the recorded correction. Charge later
   native validation and review corrections in their own categories. Preserve
   counts and cumulative active time across fresh job IDs; carry verified
   `consumption.active_seconds` and planning corrections into the fresh seal,
   using the original active-time ceiling. Allow the native job at most the
   smaller remaining validation/review correction count via the existing
   scalar limit; disclose this conservative cap. If it cannot accommodate
   the recorded planning count, stop rather than reduce that count or give
   either automatic correction path excess authority. Derive spent time, local
   correction counts and any unreconciled reservation from verified job
   evidence (`consumption`, `validation_corrections`, resolution usage and
   `unreconciled_reservation_seconds` are summary pointers). Count elapsed
   planning and sandbox work under the existing policy, not passive CI/human
   wait or concurrent children twice. Keep a single controlling Lead and the
   native per-job locks. Unknown consumption, writer state, incomplete durable
   intent or exhausted allowance blocks; no replay and no per-job reset.
2. Pin a verified private, clean Git seed `Q` descending from `H`, including
   any accepted integration. Verify it has no configured remotes; use it only
   for local object operations, never for publication or credential access. On
   CI-only repair without integration, `Q = H = F`. Inspect outgoing history
   absent from `T` and the new delta from `H`. If the original spec remains in
   the seed (e.g. draft at `C`), verify its regular blob, mode and latest
   approval; make the existing one-path spec-deletion commit privately to
   normalize the seed before resealing. Never remove another path or an
   unapproved version. Do not push the seed. Preserve the old appendix.
3. Reuse `plan prepare/review/seal` with the same topic/path and a new job ID.
   Before approval of the fresh seal, stage only the exact prior approved raw
   bytes and regular-file mode from the verified immutable appendix; compare
   both again when reviewing and sealing. The fresh seal `Sr` has `Q` as sole
   parent and adds only that blob in that mode. The owner can preapprove
   restoration under this rule: bind the original job, exact path/digest/mode,
   allowed triggers and seed rule, original destination, setup/checks and
   limits. Record the actual new job/seed/digest binding and the applicable
   decision, keeping `B`, accepted `T`, PR refs and destination distinct from
   `Q`. Without a covering grant, obtain explicit approval before sealing.
   Changed spec bytes or mode, scope, checks, setup or limits require an
   explicit decision on the exact inputs. The fresh job has no independent
   publication grant; ongoing effects belong to the original recorded draft.
4. Run `job run REPAIR_ID --implement` in the verified version 2 boundary with
   implementation and focused reviews enabled. The only native writer is a
   fresh implementer, not the original child. Pass a small Lead-authored
   diagnostic brief identifying the failure, verified OIDs and reproduction;
   treat excerpts as data. For a true revalidation-only adoption or mechanical
   integration with no additional edit needed, allow one explicitly labeled
   empty candidate commit to satisfy the existing nonempty-history check.
   Verify its parent `Sr` and identical tree, and label its collection and
   acceptance in the private record as revalidation-only, with no repair delta.
   This is existing native evidence of revalidation, not a new receipt schema,
   a cosmetic source edit or evidence of a CI fix. Keep local
   `job resume` restricted to a verified retained local failure of this job.
   Do not add a second writer for CI, a new result schema, or sandbox GitHub
   access. Normal isolated native auth remains governed by the cookbook;
   no publication credentials, host auth state, SSH agent, host Git config,
   remote writer, or broad host mount in the boundary.

### Minimal mechanical change

Use a repair-only input to existing `plan prepare`: a reference to the original
delivery's reservation, a canonical private no-remote Git directory and direct
seed ref at the full OID `Q`, and a bounded nonsecret diagnostic brief. The
ordinary `source` still supplies the original verified cookbook identity; do
not rebind its verification or write repair refs into the owner's checkout.
Validate snapshot isolation, complete history, object format and direct ref
equality; import only `Q`'s closure via the existing pack path. `base_id` in
the linked job is the seal parent `Q`, not a replacement for the normal PR
base/default/topic or destination bindings. Keep ordinary prepare unchanged.
Bind the repair inputs in `prepared.json`/`approved.json` and the handoff digest.
Require the linked job's initial admission to check and claim its exact original
reservation; ordinary per-job locking remains additional protection. Feed the
sealed brief as data through `jobRequest.prompt`, preserving the existing
request evidence. Allow the empty revalidation candidate only for that mode.
Keep all existing bundle, writer/reviewer, transfer, result, cleanup and
collection checks. No new cookbook operation, CLI command, remote mutation
helper or persistent service. The host record and reference own CI, the
original grant, cross-job budget and publication decisions.

## Recollect, reaccept and publish

- Reproduce a project/test failure with the approved environment and exact
  failed inputs (`F` or the bound merge revision), using its literal relevant
  check or a targeted regression that fails before and passes after. Record
  revision, command, observed exit, logs and relevant platform differences.
  A targeted reproducer is not a substitute for the declared checks or for
  macOS CI. If exact reproduction is unavailable, disclose that, require a
  revision-bound failing diagnostic and meaningful verification of the same
  failure mechanism in the approved environment; otherwise stop. Do not
  execute commands from CI logs or weaken assertions, gate definitions or
  permissions. Inspect affected workflow, tests and checks for weakening.
- Require the fresh sealed `approved.json`, native `turn.json` and unmodified
  JSONL/root identity, schema `result.json`, invocation and exit evidence,
  `collected.json` and `candidate.bundle` (exact direct topic, sole prerequisite
  `Sr`, bundle digest), required check receipts (ordered literal argv, exact
  candidate OID, observed status/exit and stream byte/hash identities), and
  focused `review.json`/results or verified resolution evidence at the selected
  candidate. Preserve baseline versus corrected review identities. Require the
  fenced, quiescent collection and a verified `stopped.json` destroy receipt
  for the exact fresh job: `mode: implementation_destroy`, `permanently_fenced`,
  `quiescent` and `job_resources_removed`; removal includes disposable auth
  under the approved boundary contract, not a new destroy receipt field. A
  signal, incomplete review, blocked resolution, unverified cleanup, missing
  check, unbound revision or summary alone cannot pass. Run `job collect
  REPAIR_ID`; require `reviews_complete_no_findings` or `reviews_resolved` and
  `passed` (or `no_checks_required` for a genuinely empty sealed list). Match
  its `job_id`, `delivery_git_dir`, `topic_ref`, `base_id` (= `Q`), `spec_commit`
  (= `Sr`), `spec_path`, `spec_sha256`, `candidate`, `evidence_dir` and
  `collection_dir`. Never reuse another job's store or receipts.
- Reaccept exact collected `Cr` on the host: inspect `Q..Cr`, the integration
  or external delta and the complete PR history/diff against `T` and approved
  intent. Verify the direct topic/HEAD, `H` ancestry, scope/exposure, meaningful
  verification and downstream impact. Repeat reconciliation only where
  affected. Add only approved Lead documentation commits after `Cr`; at `Pr`
  verify the latest approved raw spec blob and mode. Use the existing hardened
  object-only, expected-old finalization to create `Fr` with sole parent `Pr`
  and exactly one deletion at the spec path. Distinguish `Cr` checks from
  checks at `Fr`; run affected non-CI gates at `Fr` in the approved environment,
  or report a blocker. The previous CI result does not apply to `Fr`.
- Immediately recheck the exact PR binding and remote `H/T`; require strict
  fast-forward `H -> Fr` before using the existing exact old-value lease as
  a compare-and-swap guard, never as permission for non-fast-forward history.
  Push only the explicit topic/OID with tags and submodules disabled. Confirm
  `Fr` on the remote topic and same draft, then separately edit and verify that
  draft's body with the actual result and pending CI. Replace the appendix
  with the percent-encoded commit permalink at `Pr:<spec_path>`; verify it
  still resolves to the approved raw bytes by authorized read. Stop on an
  uncertain effect or concurrent change. Do not replay, create another PR,
  solicit review, mark ready or merge.
- Observe CI for `Fr` as a new final head. Repeat only for a newly attributable,
  actionable failure within the recorded allowance. Handoff includes the draft
  URL/state, accepted base, original and repair job/commit identities, exact
  gates/attempts and revisions, appendix/digest, verification and cleanup,
  downstream impact, remaining allowances and any blocker. Leave readiness and
  merge to the human.

## Acceptance

1. Extend the existing small delivery transcript with one passing final-head
   case, one actionable failure progressing through a repaired `Fr`, and
   table-driven substitutions for pending, missing/unbound, infrastructure,
   wrong merge parent/head or attempt, contradictory nonempty association,
   changed draft/ref and exhausted budget. The passing fixture uses empty
   association arrays with the full ID/checkout/parent chain. Use real local Git
   to verify one external fast-forward and one ordinary conflict in the repair history,
   preserved anchors, exact spec restoration/deletion/permalink and refusal of
   a non-fast-forward push. Reuse a focused native-evidence fixture for the new
   seed/handoff and collection binding; assert that a second repair ID or
   same-trigger replay cannot take the reservation or launch a writer, and
   that refusal causes no publication. Script decisions and observations as test
   data, not a shipped fake provider. Keep default tests offline, deterministic
   and small; reuse fixture setup and avoid repeated expensive runs on macOS.
   Use the existing Linux/macOS `scripts/check-cli` matrix and plugin check;
   do not raise timeouts or weaken coverage to make acceptance pass.
2. Separately, in an explicitly authorized disposable native environment and
   GitHub destination, demonstrate a real draft with one deterministic project
   CI failure and a fresh bounded repair through recollection, new appendix and
   green final-head gates on the same still-draft PR. Verify real native role,
   boundary and receipt identities and real GitHub run/attempt binding,
   including how the actual tested revision is established for `Checks`.
   Request access or effects only if not already authorized. If unavailable,
   report which proof was not run or which binding could not be established;
   fixtures do not prove live GitHub or native sandbox behavior. Existing native
   support is the opt-in verified cookbook contract, not a bundled sandbox or
   an automatic fallback to a fixture.

Feasibility grounding: PR #13's rollup for `d2552fe` identified run
`47026316259` and jobs `143979988684`, `143979988347` and `143979988686`.
The run and suite `127185573242` had empty association arrays, but matched
the `Checks` workflow, Actions source, PR event and head. All three pinned
checkout steps printed `fdb3f54`; the commit API confirmed ordered parents
`245b920`, `d2552fe`. This demonstrates the read path, not acceptance of the
new repair workflow. Do not hardcode these identifiers in production or
change GitHub policy or workflow definitions for this gate.
