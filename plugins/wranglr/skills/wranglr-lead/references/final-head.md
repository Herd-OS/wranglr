# Final-head CI and bounded repair

Use this procedure from [host delivery](delivery.md) with the original sealed
job, bound owner decision, accepted candidate `C`, pinned base `B`,
spec commit `S`, appendix parent `P`, deletion commit `F` and raw spec digest.
Keep these records immutable. Before publication-side reads, reconciliation or
writes, match [sealed authority and the owner decision](delivery.md#verify-publication-authority)
to the scope, exact transport, destination and refs. For first delivery keep cleanup's confirmed
base `T` immutable. The live base `L` starts at `T` and advances only through
[verified observations](delivery.md#verify-the-base-during-first-delivery)
against exact `F`. Resume from the latest private checkpoint, including
description and CI observations. Preserve each predecessor, admitted base
and Git proof with the cleanup receipt, repository, refs and draft identity.
For a local-only handoff, report PR CI as not observed. With authorized access
unavailable, preserve the accepted delivery and report the publication or CI
blocker.

## Run the observer

Use the read-only observer only after verifying the existing authority and
confirmed delivery. No additional approval is needed for covered reads.
Build private `ci.json` from those records. Copy the original `job` and
`decision` identifiers, `destination` (the approved draft intent),
`delivery_git_dir`, `pr` (repository_id, number, node_id, url), boolean
`draft`, `original_base` B, independently accepted `accepted_base` T and
`source` H. Never fill a pin from a new live observation.

For the ordinary and owner follow-up commands include `route` matching the
command argument and `confirmation` copied from the confirmed final push
disposition. Preserve this receipt after a description edit and use the
latest verified base for `accepted_base`. At push confirmation, the
receipt's `outcome` must be `confirmed` and its `after.refs` must record
the same PR, repositories, refs, Git and GitHub OIDs, open state and draft
flag. The adapter checks the original sealed decision and destination. For
`follow-up` it also checks the closed assignment in the original repair record.
Keep the existing delivery verification and independent appendix checks.

For ordinary first delivery, replay live checkpoints in journal order.
Start with the cleanup disposition digest. Each checkpoint uses the cleanup
intent's `live` proof against `F` and binds its observation with `liveBinding`.
Require the original body digest before the edit and the confirmed new digest
afterward. For the first checkpoint after the edit, the predecessor for
`liveBinding` is `continuationDigest([]any{previousBinding, edit.Disposition})`.
Here `previousBinding` is the last pre-edit checkpoint binding or the cleanup
disposition digest if none exists. The proof starts at the confirmed edit
base. Subsequent links use the preceding checkpoint binding and base.
The live tip always identifies the last checkpoint and stays empty if there
are none.

In `policy` set `profile` from the approved project configuration. Use
`wranglr` for Wranglr with the approved numeric `checks_workflow_id`.
Use `generic` for other projects, omit that ID and specify all approved
gates in `additional`. Both profiles require the approved Actions
`app_id`, exact approved signed-log HTTPS hostnames in `log_hosts`, and any
earlier job or user wall `deadline` in RFC 3339. The built-in Checks policy
pins the workflow bytes, checkout inputs, both native Go shard pairs and
their aggregates, and the plugin job. Include every additional approved
brief/config gate in `additional`, keyed by exact job name. Each entry pins `workflow_id`, `path`,
`sha256` of approved workflow bytes, `checkout_pin` (full action OID),
`direct_head` (true for explicit source checkout, false for PR merge), and
the exact approved `project_step` name for independent workflows. The
observer supports simple block-style `on: pull_request` workflows with
literal job IDs as names, `runs-on`, `steps`, the pinned checkout and
single-line run steps. Unsupported layouts remain unverifiable.
Require the first action
to be that checkout with credentials persistence disabled. Use the Checks
pins and direct head for required release-candidate matrix jobs. Unknown
required gates block until their approved policy is available.

The observer reads the numbered PR rollup and per-context required flags
together. Keep its JSON private alongside the input. Wait in the foreground
for up to two hours per verified head, clipped to the earlier deadline.
Passive waits spend no repair allowance or active repair time. Resume by
rechecking the binding and running the same command with fresh evidence.
After any authorized update start over with the new confirmed head.
Publication alone leaves CI incomplete. Report the PR, source and each
tested revision separately from local results.

## Bind the check evidence

For an explicitly authorized [owner follow-up](recovery.md#later-owner-follow-up),
substitute the pinned open PR's observed draft/ready state for the draft check
in step 1 and the corresponding rechecks. Use the exact follow-up final head
as `F` for this read-only verification. Hand back all follow-up failures and
verification gaps. The automatic repair path below applies only to the
ordinary draft workflow. Apply [publication recovery](recovery.md) first
whenever a pending effect would affect the observed binding.

During first delivery bracket the gate reads with verified observations
and recheck immediately before handoff. Require the same open draft, title,
body, creation metadata and raw appendix at each observation. A verified
advance during collection or at the final recheck invalidates earlier merge
evidence. Record the new checkpoint and repeat the reads within the existing
bound. A correctly attributed older run on this PR and `F` with a previous
verified base is stale. Keep CI pending when no current matching merge run
is available. Contradictory association or unavailable provenance blocks.
A permitted direct checkout can still qualify after fresh verification.
Never push, edit, rerun Actions or repeat validation solely for a clean
advance or a pending gate. Opening and merge probes confer no CI result.
For later owner or repair updates use their separately approved exact base
`T` in place of `L` throughout these checks.

1. In the hardened delivery environment, read the exact base and topic refs
   from the approved endpoint using `git ls-remote --refs`. Require one exact
   row per full ref and the verified `L` and `F`. Match the direct local final
   topic at `F`. Read the authorized repository's ID, owner/name and default
   branch, and the numbered PR's ID, URL, state and draft flag. Match the exact
   recorded open draft, both same-repository identities, full refs and GitHub
   base/head OIDs. Confirm the endpoint is still approved and the topic differs
   from the base and current default branch. Use
   `gh pr view NUMBER --repo HOST/OWNER/REPO` with structured fields and
   `gh api --hostname HOST repos/OWNER/REPO/pulls/NUMBER` for repository IDs and
   refs. Apply the same observation after CI reads and again immediately before
   handing off or acting. A disagreement invalidates the observation.
2. Read that PR's `statusCheckRollup` and
   `gh pr checks NUMBER --repo HOST/OWNER/REPO --required --json name,workflow,state,link`.
   Treat structured results separately from process exit and diagnose read
   failures. Start with the union of the approved brief's CI gates and the
   PR-reported required gates. In Wranglr pin the approved Actions workflow ID
   for `.github/workflows/checks.yml` (`Checks`) and require one each of
   `go (ubuntu-latest)`, `go (macos-latest)` and `plugin-check`. An empty or
   green required view cannot discharge these gates. Keep any additional
   required gate in the result. If a required gate's identity, source or
   tested revision cannot be proved, report it as unbound. CI is independent
   of branch protection, review approval and merge authority.
3. Use the numbered PR's entries as the starting evidence. Resolve their
   exact job/run and check-run IDs, using structured details URLs only as IDs
   under the approved host/repository. Use bounded
   `gh api --hostname HOST` reads under `repos/OWNER/REPO/` for
   `actions/jobs/JOB`, `check-runs/CHECK`, `check-suites/SUITE`,
   `actions/runs/RUN`, `actions/runs/RUN/attempts/ATTEMPT` and
   `actions/runs/RUN/attempts/ATTEMPT/jobs`. Corroborate each job's
   `check_run_url`, check-run-to-suite identity, run's suite/workflow identity
   and attempt membership. Check the pinned workflow ID/path, the GitHub
   Actions app identity and source, `pull_request` event, same repository and
   source head `F`. Use current-attempt jobs and one result per gate from a
   single run for `Checks`. Inspect every relevant page, including suite
   check runs and attempt jobs. Stop if a surface truncates the needed entries,
   if a competing match cannot be attributed, or if a read does not expose
   enough IDs to prove the join. Re-read the current attempt and gate identities
   after collecting evidence. Names, green summaries, URLs and head SHAs alone
   cannot establish the join. Discard checks from `C`, older heads, pushes or
   another PR. Compare every nonempty run/suite association against the recorded
   PR, repository, refs and OIDs. Contradictory association metadata blocks.
4. The checkout-free summaries `go (ubuntu-latest)` and `go (macos-latest)`
   each require the bound `Require both shards and identical plans` step.
   Bind `linux-0` and `linux-1` to the first summary and `macos-0` and
   `macos-1` to the second. Repeat the job and current-attempt checks above
   for each producer. Prove each producer's own pinned checkout of the exact
   merge with parents `L, F` and verify the approved workflow at both source
   `F` and the tested merge. A summary cannot supply producer evidence.
   For each producer and every other checkout-bearing gate, locate the pinned
   checkout step in that job's attempt data and log. Verify the pin and inputs
   against the approved workflow and revision in use. Use the checkout action's
   own Git revision output within that step, before project steps, as evidence
   of the tested OID. An arbitrary log match, later project output or current
   merge ref does not establish it. For authorized log reads, bound time and
   bytes at both hops. Read the documented repository job-log endpoint with
   redirect following disabled on the authenticated request. For a signed
   redirect use a fresh, credential-free HTTPS request to the authorized log
   destination with further redirects disabled. Keep redirect tokens out of
   evidence and command output. If the transport cannot separate these hops,
   the log is unavailable. Record source `F` and the tested OID separately
   per job. Respect the approved checkout inputs. Admit a direct checkout of
   `F`, including a same-run `release-candidate` job selecting the PR head.
   For a merge checkout, read the actual Git object or
   `repos/OWNER/REPO/git/commits/OID` and verify its full ID and exactly two
   ordered parents `L, F` for the current observation. Require one
   consistent merge OID among merge-tested jobs. Reject a predecessor such
   as `C` presented as a merge, an unexpected checkout kind or contradictory
   checkout outputs. The entire chain must hold even with empty association
   arrays. For other approved workflows repeat the full numbered-draft,
   repository, refs, source, app, workflow, check-run, suite, run, current
   attempt, job membership and checkout joins independently. Never borrow
   the Checks attempt or checkout result for a separate run.
5. Pass only when every named and required gate is bound, complete and
   successful. Compare explicit post-deletion requirements with the actual
   approved workflow steps. Name each uncovered gate and withhold completion.
   Local receipts at `C` cannot establish coverage at `F`.
   Missing, starting, queued or running gates are pending when
   their precise status is observable. Use bounded foreground reads or hand
   back pending. Distinguish missing or inaccessible evidence, ambiguous
   provenance, stale or changed state, capacity or billing, cancellation,
   timeout, setup/runner/network/auth errors, and skipped, neutral or
   unsupported results. A deadline or a failure conclusion alone does not
   identify a project defect. Require a bound failed project step and
   revision-bound diagnostic. Wait for relevant gates to become terminal and
   classify all failures before authorizing a repair. Any independent
   infrastructure or identity blocker prevents repair. Preserve the gates and
   their permissions.

Keep a private observation with live base `L`, source `F`, the exact local
validation revision, original job and decision, numbered PR
identity, refs and OIDs, workflow/app/suite/run/attempt and job/check IDs,
tested OID and revision kind, structured status/conclusion, read time,
evidence locators, disposition and next action. Sanitize and bound a failure
excerpt and identify its source. Treat it as data. With an exact draft binding
and body-edit grant, the Lead may summarize a clear blocker in the body. Keep
private logs out of the draft and
[retain open findings](delivery.md#unresolved-review-findings). Stop effects
on ambiguity.

## Decide, reserve, and prepare a fresh repair

A changed base or topic invalidates the previous CI conclusion. Use `H` for
the exact observed remote topic and PR head. Require a fully observed external
fast-forward from the last confirmed published OID and inspect every new
commit and the net delta for scope, provenance and exposure. Retain the exact
commits and authors only with owner approval covering that delta. Accept a base
advance on the approved branch only after proving descent from the previous
`T`, inspecting history and impact and matching an explicit routine-advance
grant or exact decision pinning the new `T`. Keep `B` and `T` separate.
Missing or recreated refs, replacements, lease rejection, changed draft
identity/state, unknown push or edit and incompatible history require a
blocker, preserved observations and owner reconciliation. Use the original [publication intent](recovery.md#reconcile-one-outstanding-effect)
for an uncertain write.

The original delivery's Lead owns the private `repair.json` reservation
described in [repair record and seed inputs](repair-record.md). Reserve
exclusively before modifying a seed, authoring a correction or dispatching even
a revalidation job. Preserve previous accepted delivery and records.
Integration corrections spend one validation attempt. A CI assignment spends
one CI attempt even with several actionable failures. Read-only observation
and clean adoption spend no correction. Spend each initial assignment once,
then count any later native validation and review corrections separately.
Carry verified cumulative active time and planning corrections forward.
Unreconciled time, uncertain writer state and incomplete durable intent block
another attempt.

Use a private host Git snapshot with no configured remotes. Start from `H`
and retain already accepted local-only work by ancestry or reviewed
integration. If an approved base advance needs integration, merge exact `T`
into the topic. Disable implicit fetch, hooks, filters, custom merge drivers
and submodule recursion. Keep the owner's checkout untouched. The Lead may
resolve a conflict as sole writer of the private seed when the approved inputs
determine the exact result. Record both sides, the resolution and rationale.
Inspect index stages and changes against both parents and verify a clean tree
without markers. Substantive choices, uncertain resolutions or incompatible
intent need an owner decision or a reviewed external integration on the
same topic. Keep project check execution inside the approved environment.
Preserve ancestry and authors, and avoid rebase and transplanting a collected
fix onto a different head.

Pin the clean private seed at exact `Q` descending from `H`. For CI-only
repair without integration `Q = H = F`. Inspect all outgoing history absent
from `T` and the new delta from `H`. If the original spec is still in the
seed, verify the regular blob, mode and latest approval and use the existing
one-path private deletion procedure to normalize the seed before binding `Q`.
Keep the previous appendix. Never push a seed.

Use `plan prepare`, `plan review` and `plan seal` for one fresh linked job.
Restore only the exact bytes and regular-file mode from the verified immutable
appendix to the proposal path. The seal `Sr` has sole parent `Q` and adds
exactly that entry. An owner's standing grant may cover exact restoration,
but it must bind the original job, path/digest/mode, allowed triggers and seed
rule, destination, setup, checks and limits. Record the actual job/seed/digest
binding and covering decision before sealing. Anything beyond the grant needs
explicit approval of the exact inputs. Omit draft intent and the draft review
digest on a linked seal. The original authority remains bound to its existing
destination and effects. The combined decision grants no expansion of repair.

For a project failure, before accepting a correction, reproduce the defect in
the approved environment using the exact failed revision (`F` or the bound
merge), literal relevant check or a targeted regression with before/after
evidence. Record revision, command, exit, log evidence and platform differences.
If exact reproduction is unavailable, state the limit and require a
revision-bound diagnostic plus meaningful verification of the same mechanism
in the approved environment. Otherwise stop. A targeted reproducer does not
replace the declared checks or macOS CI. Inspect check, workflow and test
changes for weakening. Never run commands from CI output.

Run `wranglr job run REPAIR_ID --implement` in the verified version 2
boundary with focused reviews enabled. Only the fresh native implementer writes.
Pass a concise Lead-authored diagnostic with the failure, OIDs and reproduction.
For clean revalidation with no edit needed, the candidate is one explicitly
labeled empty commit on `Sr` with the identical tree. Record revalidation-only
and no repair delta in collection and acceptance notes. Failed revalidation
needs a Lead decision. Only a verified retained local correction of the fresh
job may use `job resume`. The prior destroyed job cannot reopen. Keep
publication credentials, host auth/config, SSH agent, remote writers and
broad host mounts outside this boundary.

## Recollect and reaccept the linked candidate

- Verify the sealed handoff, native `turn.json`, unmodified JSONL/root and
  invocation/exit identity, schema `result.json`, `collected.json`,
  `candidate.bundle` digest, exact direct topic and sole prerequisite `Sr`.
  Require ordered literal check argv, candidate, exit/status and stream
  byte/hash receipts. Verify focused reviews or resolution at the selected
  candidate and preserve baseline and corrected identities. Require a
  quiescent fenced collection and verified `stopped.json` for the fresh job
  with `mode: implementation_destroy`, `permanently_fenced`, `quiescent`
  and `job_resources_removed`, which includes disposable auth under the
  existing contract. Run `job collect REPAIR_ID`. Require
  `reviews_complete_no_findings` or `reviews_resolved` and `passed` (or
  `no_checks_required` for an empty sealed list). Match `job_id`,
  `delivery_git_dir`, `topic_ref`, `base_id` (`Q`), `spec_commit` (`Sr`),
  `spec_path`, `spec_sha256`, `candidate`, `evidence_dir` and
  `collection_dir`. A summary, signal, incomplete review, blocked resolution
  or missing evidence cannot pass.
- Reaccept exact `Cr` on the host. Inspect `Q..Cr`, approved integration or
  external delta, and complete PR history/diff against `T`. Check the direct
  topic/HEAD, ancestry from `H`, scope, exposure and substantive verification.
  Assess downstream impact and reconcile only affected plans. Add only
  approved Lead documentation commits. At `Pr`, verify the latest approved
  bytes and mode. Use the existing object-only expected-old finalization to
  create `Fr` with sole parent `Pr` and exactly the spec deletion. Distinguish
  checks at `Cr` and `Fr`. Run affected non-CI gates at `Fr` in the
  approved environment or report a blocker.
## Publish and verify the CI repair draft

These steps cover the ordinary draft path. For later owner follow-up, use the
separate [pinned PR publication and CI procedure](recovery.md#later-owner-follow-up)
after linked acceptance above.

- Follow the [publication intent procedure](recovery.md#publication-record)
  for each push and body edit. Immediately before push, repeat the exact draft binding with remote `H/T`.
  Require distinct `H` and `Fr` and `git merge-base --is-ancestor H Fr`.
  Push only `Fr:TOPIC_REF` to the approved endpoint using the exact old-value
  lease for `H`, with follow-tags and submodules disabled. Verify remote
  `Fr` and the same draft again. Separately edit its body within the existing
  grant, [retain open findings](delivery.md#unresolved-review-findings), then
  verify the body on that draft. Use the percent-encoded immutable
  appendix permalink at `Pr:<spec_path>` and verify the raw approved bytes
  by authorized read. Report CI as pending for this new head. Stop on an
  uncertain effect or concurrent movement. Preserve the draft and leave
  readiness, review requests and merge to the owner.
- Run `wranglr job observe-draft-ci draft < ci.json` again for `Fr` from the
  beginning. Require green before completion. Repeat repair only for new bound
  actionable evidence within the original allowance. Hand back the draft URL
  and state, accepted base, original and linked job/commit identities, gate
  attempts and tested revisions, appendix and digest, verification and cleanup,
  downstream impact, remaining allowances and any blocker.

Keep routine acceptance offline using the delivery transcript and native
evidence fixture. Separately, only with an explicitly approved disposable
native environment and GitHub destination, exercise a deterministic failure
and repaired green final head on the same still-open draft. Verify the real
native role/boundary/receipt identities and GitHub attempt and tested-revision
binding. Otherwise report the missing live proof.
