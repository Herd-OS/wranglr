# Managed Compose reviewed continuation

For automatic repair, use the [Lead triage procedure](delivery.md#automatic-lead-directed-review-repair).

Use this path once for an already approved personal Managed Compose v2
delivery with a confirmed open draft and its spec still tracked. Keep the
original approved base `B`, spec-only commit `S`, and verified implementation
`C0` pinned. The continuation starts in a fresh job at `C0` and produces
`C1`. Use full object IDs.

## Verify the original draft

Verify the original sealed handoff and private owner response using the
[publication authority rules](delivery.md#verify-publication-authority).
Match the review binding and effect coverage against the exact original
job, repository, endpoint, transport and full refs. Verify that the grant
covers this fast-forward. Stop before publication-side probes if any part
of the grant, transport mapping or coverage is uncertain or restricted.
A seal for local work or draft intent alone supplies insufficient authority.

Require verified terminal status, passing ordered original checks, confirmed
boundary removal and all three verified reports at `C0`. Require a successful
`--for-draft` collection receipt in `delivery.git` for a draft with open
findings, or an ordinary collection receipt for finding-free reviews.

Use the original `publication.json` produced by
[ordinary Managed Compose draft delivery](delivery.md#push-and-verify-the-draft).
It records the initial push and draft creation as chronological intent and
disposition pairs, with their observed Git and PR states. The confirmed
creation pins the PR identity. The journal supplies evidence of those
effects. Authority comes from the modern sealed draft decision, its exact
review binding, and the approved destination. The original modern seal
emits the private decision evidence and binds the exact unrestricted
standard draft choice.

Verify the saved candidate and exact tracked spec entry against `S`. Only
after local verification, confirm the same recorded open draft, Git and PR
heads at `C0` and pinned base `B`. Stop if evidence or authority is missing,
stale, conflicting or uncertain. Legacy grants and outstanding effects also
block continuation. Preparation binds the exact receipt and journal to the
reservation; seal and dispatch recheck their bytes and terminal evidence.

## Record the decision

The Lead makes an explicit repair decision before preparation. Review reports
are evidence, not authority. With finding-free reviews, require a substantive
acceptance finding independently documented at `C0`. Keep it in the original
job directory as a private `lead-acceptance-finding.json` with `candidate` and
`finding`. Use the report's finding and location fields. Source locations
identify the exact candidate; requirement locations identify the spec at `S`.
Record the raw SHA-256 of that file.

## Prepare, seal and run

Pass the private decision JSON on standard input.

```sh
wranglr plan prepare --managed-reviewed-continuation < decision.json
```

Set `original_job`, `candidate` at `C0`, the explicit Lead `decision`,
and known new Lead `planning_seconds`. Put the approved requirement, bounded
repair and scope rationale in the writer-visible `assignment`, with distinct
`Approved requirement:`, `Bounded repair:` and `Scope rationale:` labels.
Also keep `requirement` and `scope_reason` as separate fields in the private
decision; the writer receives only the `assignment` text from that record.
Specify one to three selected
`findings` with `pass`, verified `report_sha256`, zero-based `finding`
index and exact `location` from the report. For independent acceptance
evidence, provide its raw `acceptance_sha256` instead of review selections.
Supply `automatic_review_repair: true` only for the packaged Lead's automatic
review repair. Human-directed continuations omit it.
Escalate changes to scope, limits, permissions or the spec for explicit
owner approval through the existing workflow.

The CLI verifies authority and original terminal and collection evidence
before reading the pinned draft. It durably reserves the single slot under
the original lock before staging a private seed. It binds the fresh job and
the exact reservation. The original delivery and execution remain available
as evidence. Check the reservation under the original job lock before
any other publication or linked work for this delivery. Keep the reservation, seed and provenance private.

Run `wranglr plan review NEW_JOB_ID` to obtain the exact spec binding. Use
`wranglr plan seal NEW_JOB_ID` with that binding, the original approval
decision from the prepared proof, and cumulative consumption. Keep the
verified planning correction count. Include any additional active Lead time
spent before sealing. The seal preserves `B`, `S`, the exact tracked
spec and the original owner decision, and binds the Lead assignment and
`C0`. The continuation inherits the original scope and active-time
ceiling and carries no independent publication grant.

Use `wranglr job run NEW_JOB_ID --implement`, then `wranglr job status
NEW_JOB_ID`. The first dispatch claim spends the slot, including on failure
or interruption. Checks run in the original order. Runtime validation and
review-resolution corrections stay at zero. Focused reviewers compare the
exact validated `C1` to `C0`, and use `S` for spec requirements. Close a
known reconciled terminal attempt with `wranglr job close-reviewed-continuation
NEW_JOB_ID`, including a rejected repair. For incomplete or uncertain effects,
use the existing status, stop and preservation procedure. Preserve the slot
and its evidence. The reservation and claim permit no replay, retry or
replacement writer.

## Inspect and update the same draft

Require verified `reviews_complete_no_findings` on `C1`, passing original
checks and confirmed removal before ordinary `wranglr job collect NEW_JOB_ID`.
Any verified finding at `C1`, including a nonblocking suggestion after a
material fix, blocks collection and the topic update under this finding-free
gate. Preserve the report and leave the draft at `C0`. Report that gate
explicitly. For a closed automatic review repair with passing checks and
confirmed cleanup, follow the [Managed Draft Stop Summary](delivery.md#managed-draft-stop-summary)
handoff. Failed checks, incomplete reviews or missing removal also block
collection and the update. Use `--for-draft` for initial collection only.

Verify both `C0..C1` and `B..C1` for scope, exposure and check weakening.
Inspect every commit and the net deltas from the new private store. Keep
the full inspected patches and hashes in private evidence. The patch hash
for each range comes from
the raw output of `git log --reverse --format=fuller --patch --binary
--no-ext-diff --no-textconv --no-color BASE..C1 --` with the hardened
object-only environment described in the [delivery reference](delivery.md).

Record `inspection.json` with `original_job`, `new_job`, `old` at `C0`
and `new` at `C1`. Set `repair_diff_sha256` and `outgoing_diff_sha256` to bind
the two inspected ranges. Record `scope_verified`, `exposure_verified`,
`checks_preserved` and `remaining_blocker`. Supply a `dispositions`
entry for each assigned finding in the decision's order. Bind each
`review_finding` to its exact selection, or use `acceptance_sha256` for
the acceptance finding. Include direct `evidence` that the repair addressed
that finding at `C1`, such as an assertion that reproduces the regression
at `C0` and passes at `C1`. Require a material change that addresses the
finding. Check success, empty reports or a new commit ID alone leave the
original finding open. Preserve baseline findings and their dispositions.
Missing material progress, an unverified fix or a remaining substantive
blocker prevents the update. Preserve the attempt and close it when
reconciled.

Use only the command below to deliver the repair. Require confirmed terminal
closure, ordinary collection and the exact publication rechecks.

```sh
wranglr job update-reviewed-draft < inspection.json
```

The CLI re-verifies both jobs, the original authority, the confirmed
closure, and the checked and collected `C1`. Under the original lock it
reads exact Git and PR state, records the intent, and uses one explicit
`C1:<topic-ref>` push with the lease set to `C0`. It then records the
immediate post-effect Git and PR observations. The lease and strict
fast-forward check protect the existing topic. The same PR stays open and
draft and retains its title, body and exact tracked spec entry. Keep all
new repair dispositions private.

On base or head drift, changed draft identity or state, lease rejection,
or an ambiguous post-effect read, preserve the journal and withhold further
effects. Reconcile the actual observed state using the original grant.
Leave competing updates in place. An unresolved effect permits neither a
retry nor a replacement PR.
