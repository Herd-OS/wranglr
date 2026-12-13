# Managed Compose reviewed continuation

Use this path once for an already approved personal Managed Compose v2
delivery with a confirmed open draft and its spec still tracked. Keep the
original approved base `B`, spec-only commit `S`, and verified implementation
`C0` pinned. The continuation starts in a fresh job at `C0` and produces
`C1`. Use full object IDs.

## Verify and record the decision

Verify the original sealed handoff and private owner response using the
[publication authority rules](delivery.md#verify-publication-authority).
Match the review binding and effect coverage against the exact original
job, repository, endpoint, transport and full refs. Verify that the grant
covers this fast-forward. Stop before publication-side probes if any part
of the grant, transport mapping or coverage is uncertain or restricted.
A seal for local work or draft intent alone supplies insufficient authority.

Use verified terminal status and confirmed private collection for the original
job. With open findings, require the successful `--for-draft` collection and
all three verified reports at `C0`. With complete finding-free reviews, require
ordinary collection and a substantive acceptance finding that you documented
independently at `C0`. Keep the acceptance evidence in the original job directory
as a private `lead-acceptance-finding.json` with `candidate` and `finding`. Use the
report's finding and location fields. Source locations identify the exact
candidate and requirement locations identify the original spec at `S`.
Record the raw SHA-256 of that file. Review reports are evidence. The Lead
makes an explicit repair decision before any preparation.

For the eligible original delivery use its private publication journal
`publication.json` under the original job-directory lock and existing
[publication record procedure](recovery.md#publication-record). For this
path the journal uses a version 1 record with these fields.

- `authority` binds `handoff_sha256`, `decision`, `draft_review_sha256`,
  the exact approval `binding`, the approved `destination`, and the exact
  private `owner_response` and its private file locator `owner_evidence`.
  Record `allows_topic_fast_forward` and `restricted` from the verified
  original grant. For a legacy grant, the recorded response and original
  authority must cover the exact destination and effect. Its review digest
  field is empty.
- `destination` uses the draft intent fields. `draft` pins
  `repository_id`, `number`, `node_id` and `url`. `confirmed_draft` records
  the pinned `draft`, `repository`, `base_repository_id`, `topic_repository_id`,
  full `base_ref`, `topic_ref` and `default_ref`, GitHub `base` and `topic`
  OIDs, `git_base` and `git_topic` OIDs, `state` and `is_draft`.
- `collection` preserves the exact private `managed-collection.json` from
  the private delivery store after successful collection. Keep the original execution, cleanup, store and
  complete review identities available for re-verification. An older original
  may supply its contemporaneous private capture as
  `original-collection-evidence.json` with literal `argv`, successful `exit`,
  exact `result`, `store_identity` and verified `terminal_sha256`. Add the
  capture's raw `evidence_sha256` to the collection binding in the journal.
- `effects` preserves the chronological original confirmed `push` and
  `create`, followed by any confirmed body `edit` at the same candidate.
  Each records `kind`, `outcome`, `authority_sha256` (the JSON authority
  binding), `destination`, `base`, `spec_commit`, `new_topic` and the private
  `evidence` path and raw `evidence_sha256`. The initial push has no old topic or draft observation.
  A confirmed creation or edit binds `old_topic` and `draft_observation`.
  The journal's `outstanding` flag reflects any unresolved effect.

Preserve original records and private evidence. If you cannot reconstruct the
verified bindings from original evidence, stop and preserve the observed
state. An outstanding effect or contradictory evidence blocks preparation.

## Prepare, seal and run

Pass the private decision JSON on standard input.

```sh
wranglr plan prepare --managed-reviewed-continuation < decision.json
```

Set `original_job`, `candidate` at `C0`, the explicit Lead `decision`,
the approved `requirement`, the bounded `assignment`, the `scope_reason`,
and known new Lead `planning_seconds`. Specify one to three selected
`findings` with `pass`, verified `report_sha256`, zero-based `finding`
index and exact `location` from the report. For independent acceptance
evidence, provide its raw `acceptance_sha256` instead of review selections.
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
and its evidence. An uncertain effect never authorizes another writer.

## Inspect and update the same draft

After passing checks, complete finding-free reviews and confirmed removal,
use ordinary `wranglr job collect NEW_JOB_ID`. Verify both `C0..C1` and
`B..C1` for scope, exposure and check weakening. Inspect every commit and
the net deltas from the new private store. Keep the full inspected patches
and hashes in private evidence. The patch hash for each range comes from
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
that finding at `C1`. Check success and empty reports alone leave the
original finding open. Preserve all unrelated baseline findings. Any
remaining substantive blocker prevents the update.

Invoke the update with verified authority.

```sh
wranglr job update-reviewed-draft < inspection.json
```

The CLI re-verifies both jobs, the original authority, the confirmed
closure, and the checked and collected `C1`. Under the original lock it
reads exact Git and PR state, records the intent, and uses one explicit
`C1:<topic-ref>` push with the lease set to `C0`. It then records the
immediate post-effect Git and PR observations. The lease and strict fast-forward check protect the existing topic. The
existing PR stays open and draft with its existing
text and tracked spec. All new dispositions stay in the private journal.

On base or head drift, changed draft identity or state, lease rejection,
or an ambiguous post-effect read, preserve the journal and withhold further
effects. Reconcile the actual observed state using the original grant.
Leave competing updates in place. An unresolved effect permits neither a
retry nor a replacement PR.
