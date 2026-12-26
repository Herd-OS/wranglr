# Managed Compose reviewed continuation

For automatic repair, use the [Lead triage procedure](delivery.md#automatic-lead-directed-review-repair).

The one-off path applies to an already approved personal Managed Compose v2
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
For a one-off start at `C0`, specify one to three selected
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


## Automatic repair rounds

The post-draft limit stays at three selections per attempt and three
attempts in total. Respect a recorded `selection_limit` stop. For
[pre-draft](delivery.md#one-private-repair-before-the-first-draft) and
[local-only](delivery.md#one-private-local-repair) work, use the respective
private grant and one bounded assignment. The shared group format conveys
no additional authority.

Use `validation_repairs: 1` in a bounded continuation decision only when
the sealed original policy explicitly covers that additional writer. Include
the same allowance in the preceding `next_assignment` when applicable.
Omission or zero leaves that action disabled. Verify the derived binding
before sealing. A claimed validation repair spends time in the same job
and appears as `validation_repair_attempted` in status. Inspect both sets of
evidence and use only the final verified candidate for acceptance.

Use this section when the original review returned
`automatic_repair_policy` version 2 and the exact unrestricted draft
response is sealed. Pin `B`, `S`, the numbered draft, `C0`, the verified
original collection and all original limits. Use the existing
`plan prepare --managed-reviewed-continuation` route with
`automatic_review_repair: true` and a `rounds` object.

- For the first attempt use `rounds.ordinal: 1`, `candidate: C0`, and
  `rounds.initial_groups`. Give each group a stable `id`, approved
  `requirement`, `disposition` and evidence-backed `evidence`. Its
  `entries` lists every exact pass, report SHA-256, index and location
  for that defect. For actionable groups, list the approved source or
  assertion paths in `repair_evidence_paths`. Include proposed new
  assertion paths when they are part of the bounded repair. For the initial
  groups of a fresh automatic reservation, set `triage.relation` to `new`
  and omit reopening evidence. Record `triage.priority` as `P1`, `P2` or
  `P3`, and use `blocker`, `deferred`,
  `dismissed`, `out_of_scope` or `uncertain` as the disposition. Explain
  the verified material effect, reachability and scope in `evidence`.
  Preserve revised wording and duplicate reports in full. Keep one
  representative per blocker group in `findings`. Older reservations
  replay their original disposition format.
- For a later attempt use the next ordinal, the exact
  `rounds.previous_sha256` from the verified advance closure, the
  latest checked private candidate as `candidate` and its exact
  `next_selections` as `findings`. Include each selected group's exact
  approved requirement text in `requirement` and the writer assignment. Preserve each unresolved defect's
  identity, including when report wording changes. Record the bounded
  assignment, approved requirement and scope rationale exactly as
  recorded in `next_assignment`. Pass zero new planning seconds when
  preparing that exact assignment.

Run review, seal and dispatch on the linked job. Seal with its exact
carried consumption and the original approval decision. Charge initial
Lead planning in the first preparation. Complete the next assignment and
charge its planning before recording an advance. Prepare and seal it with
the recorded evidence and carried consumption.
Use status, then `wranglr job close-reviewed-continuation NEW_JOB_ID` to
close reconciled evidence. The writer starts at the preceding checked
candidate. Triage-based rounds bind the original full-review baseline,
the exact predecessor and candidate, the bounded assignment and approved
requirements at `S`. Each independent reviewer performs a targeted
follow-up and receives only the previously verified dispositions relevant to
its pass as quoted data. Carry earlier closed concerns when the assignment
affects their evidence paths, even if the latest reports omitted them.
A targeted source finding may cite a tracked blob at the exact immediate
predecessor, original review baseline or candidate. A rejected report ends
the attempt.

Inspect the private store reported by closure. Verify each commit and the
net deltas from the predecessor, `C0` and `B`. Use the reported patch
digests for these exact ranges. Check scope, exposure and preservation
of approved checks. Record the inspection with
`wranglr job close-reviewed-continuation NEW_JOB_ID --inspect < round.json`.
Record the following fields.

- `ordinal`, `claim_sha256`, `closure_sha256`, `predecessor`,
  `candidate`, `patches` and measured `planning_seconds` bind the
  exact closed candidate, three patch digests and remaining allowance.
- `scope_verified`, `exposure_verified` and `checks_preserved` record
  the three inspection gates. For every failed gate include a `gate_evidence`
  entry with its `gate`, exact `path`, raw `before_entry` at `C0`, raw
  `after_entry` at the candidate and `evidence` explaining the failure.
  Retain all current finding groups in
  `groups` with the same fields as the original groups. The Lead records
  `triage.relation` as `new` for a distinct behavior with an unused ID,
  `same` for an already recorded behavior, or `reopened` for a change to a
  prior closed disposition. Keep the original ID for `same` and `reopened`,
  including when earlier reports omitted the concern. An unchanged deferred
  or dismissed concern keeps its disposition even if the locator is
  paraphrased or another function in the same file changed. A verified
  distinct concern can use its own ID in that file.
  For `reopened`, set `triage.reopen.prior_group_sha256` to the exact latest
  closed group digest and `triage.reopen.reason` to the rationale explaining
  what materially changes the earlier decision. Set `triage.reopen.entry`
  to an exact current verified report entry in that group. Include
  `triage.reopen.excerpt` for source or requirement evidence, quoting the
  blob at the cited candidate, immediate predecessor, or sealed spec.
  Check evidence cites the verified check at the exact candidate and omits
  the excerpt. The CLI verifies the recorded relation against the existing
  identities and dispositions, the entry against the verified report, and
  the excerpt against Git. The Lead determines which behavior it describes
  and whether it warrants reopening.
- `fixes` covers every assigned defect and every previously verified
  fix. Each row needs the group `id` and its exact `group_sha256` from
  closure, a `disposition`, the repository-relative evidence `path`,
  the raw NUL-terminated `before_entry` and `after_entry` from
  `git ls-tree -z`, and the exact `before_code` and `after_code`
  excerpts supporting the stated `behavior`. Use empty entries and
  excerpts for absent paths. Bind a recurrence through a changed
  causal path to the same preceding finding group. Compare with the immediate predecessor for `fixed`,
  `partial` and `unresolved`. For `holds` or `recurred`, compare
  against the previous revision that verified the fix. A new object ID,
  a passing check alone or review silence cannot prove a fix.
- Record `decision` as `advance`, `accept` or `stop`. Advance requires
  material resolution of an assigned blocker, persistence of preceding fixes,
  no repeated tree, exact representatives in `next_selections`, and
  `next_assignment` with the exact `decision`, `requirement`,
  `assignment` and `scope_reason`.
  Use the same group identity for a reintroduced defect, including a
  different symptom or tree. With uncertain equivalence or progress,
  record the applicable uncertain finding or unresolved disposition.
  For a stop use the evidence-supported `reason` and leave next
  selections empty. Reasons include `unchanged_tree`, `earlier_tree`,
  `recurrence`, `inspection_gate`, `nonprogress`, `finding_free_gate`,
  `finding_scope`, `selection_limit`, `attempt_limit` and
  `active_limit`. For a known failed or ineligible terminal use
  `ineligible_terminal`, its exact closure and candidate when present,
  and leave patch, finding and fix evidence empty.

A finding-bearing result remains private. Its seed receipt is bound to the
verified closure, bundles, reports and exact private refs. An incomplete
reservation, claim, closure or effect fences further dispatch and
publication. Preserve the evidence and use the
[recovery procedure](recovery.md#recover-automatic-review-rounds).

Collect the first verified finding-free accepted candidate with the
ordinary collection command. For `job update-reviewed-draft`, include
`round_tip_sha256`, original and final job IDs, `old` at `C0`, `new`
at the final candidate, the predecessor and outgoing patch digests, and
the recorded scope, exposure and check gates. The host binds the
cumulative dispositions from closure and uses one explicit lease for
`C0` on the original topic. Restore ordinary acceptance only after
confirmed Git and PR observations. For a safe no-push stop follow the
[Managed Draft Stop Summary](delivery.md#managed-draft-stop-summary).
