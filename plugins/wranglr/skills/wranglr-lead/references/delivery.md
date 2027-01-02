# Host delivery and draft handoff

## Staged delivery

For staged jobs, verify focused receipts before every review and distinguish
a pending final suite from a pass in status. Private collection and intermediate
repairs use the focused list. Only a selected reviewed head may enter the
offline final checker through opening or updating the managed draft.
This includes documentation-only changes. Inspect each actual receipt and
both streams. Label supplemental writer runs with candidate and command.
They supply no gate evidence. Reviewers inspect evidence without running code.

For a private pre-draft repair, first confirm removal, the pinned closure and
all three reviews. In the inspection, name deferred final checks in
`required_additional_checks` without a pass claim. Supply exact receipts for additional focused
requirements. The terminal accept proposal pins the full inspection and runs
the final suite before acceptance. On interruption repeat only the identical
inspection to join a verified pass. Require that join before collecting the
original job and inspecting the public payload. Stop on a missing, disputed
or failed receipt. This route grants no validation writer.

A classified failure in either stage spends the same single eligible repair
permit. After correction inspect the new focused checks and reviews, close
and inspect the corrected round when applicable, collect again, and inspect
the exact outgoing history and payload. Select the corrected head explicitly
for its own final run. Never reuse an old finding disposition. Reconcile
uncertain effects by observation. Status, recovery and body edits do not
launch checks. A deletion-only cleanup preserves the historical appendix.
When input equivalence is uncertain require a final pass on the cleanup
revision and verify GitHub CI on that exact final head.

## Collect and inspect

For an original draft choice with `pre_draft_repair` and verified blockers,
follow [one private repair before the first draft](#one-private-repair-before-the-first-draft)
before attempting collection or draft delivery.

Run `wranglr job collect JOB_ID` on the host for a finished, reviewed
implementation. Use its JSON result and the exact sealed handoff and private
evidence it names. Status summaries and native results are advisory. Plain
collection requires complete focused reviews with no findings or fully verified resolution,
revision-matched required checks and confirmed destruction. An
implementation-only cookbook is missing the required review capability. Preserve
any refusal and evidence for the Lead. If `delivery.git` already exists, inspect
its identity and state and stop collection.

### Ordinary collection with verified nonblocking findings

For an initial personal Managed Compose v2 implementation on Linux amd64,
use `wranglr job collect JOB_ID --nonblocking-triage FILE` when the raw
outcome is `reviews_complete_with_findings` and every concern was verified
and deferred or dismissed. Require exactly one implementation attempt,
zero runtime corrections allowed, focused reviews enabled, resolution off
and confirmed removal. Recheck the sealed job, exact candidate, topic and
bundle, every ordered check and receipt at that candidate, and the complete
initial scope and report for each independent pass, including empty passes.

Apply [Lead review triage](#lead-review-triage) before writing a private
regular JSON file (mode `0600`). Verify behavior against the approved
requirement, source or check evidence. Stop on any blocker, uncertainty,
coverage gap or missing evidence. Neither reviewer advice nor a priority
label decides delivery. Supply these fields in one object.

- Copy `job_id`, the full `candidate` and `attempt` (1) from verified
  terminal status, using `last_attempt` for the attempt. Copy
  `implementation.handoff_sha256` from the verified job's `execution.json`
  into `handoff_sha256`.
- Map `complexity`, `correctness` and `tests` in `reviews` to their exact
  status `evidence_sha256` values.
- In the `groups` array give each behavior a unique `id`, a verbatim
  `requirement` from the approved spec, private `evidence` explaining the
  verification and reason, `disposition` of `deferred` or `dismissed`, and
  `triage` with `priority` (P1, P2 or P3) and `relation` set to `new`.
  In each group's `entries` array retain every matching entry exactly once,
  including duplicate concerns across passes. Copy `pass`, the pass digest
  as `report_sha256`, the zero-based `finding` index and the entire
  unchanged `location` object.

Keep the decision and `delivery.git/managed-collection.json` private.
Collection preserves the raw outcome and reports. It grants no publication
authority and cannot convert an owner-accepted import or a `--for-draft`
collection. Use neither option with this file.

### Describe a repair decision before a draft

Only if an existing route requires a decision for an eligible in-scope
repair, ask once using that route's reply rules. This example adds no
repair option to a stopped job.

> **Should I fix the three review findings and continue toward the draft?**
> Local checks passed. Reviews found three issues. I’ll restore saved filters,
> clear the old filter on reset and add a test for reopening results.
> I’ll repeat checks and reviews privately. PR CI hasn’t started.
> This decision covers private repair only. Pushing the approved branch to
> `github.example.invalid/team/project` and opening a draft against `release`
> require existing publication approval and passing delivery checks.
> `[Review findings](candidate-review.md)` · `[Exact spec](reviewed-spec.md)`

If already authorized, proceed under the existing limits.

> **I’ll fix the three review findings privately and repeat checks and reviews.**
> Local checks passed. I’ll restore saved filters, clear the old filter on reset
> and add a test for reopening results. Nothing was pushed. PR CI hasn’t started.
> No action needed.

If publication is authorized and repository access is genuinely missing:

> **The draft is on hold until access to the approved repository is restored.**
> The repository administrator can restore access to `github.example.invalid/team/project`.
> No action needed.

### One private repair before the first draft

When the exact original **Draft PR** choice includes `pre_draft_repair`,
apply this section before any publication probe or collection with findings.
Reviews without that policy, local choices, reports and publication records
grant no pre-draft slot. Honor any reviewed `pre_draft_repair_limitation`.
Verify the exact project check names, order, literal arguments and failure
exits against the approved runner. Keep staged final checks at their final gate.

For an approved explicit `required_checks: []`, require `no_checks_required`
at both revisions. Verify an authenticated `collected.json` at each exact
head with `checks: []`, `unrun: []`, its bundle and ledger, and all three
fresh reviews. If the collection is missing, stop privately for missing
candidate evidence even when no checker ran. Use `required_additional_checks: []`
and `additional_checks: []` when no further requirements apply. Unsatisfied
requirements block opening. Required hosted PR CI still applies.

Keep finding-free delivery and [verified nonblocking initial collection](#ordinary-collection-with-verified-nonblocking-findings)
on their ordinary paths. Never use `--for-draft`, local acceptance or a
different mode to publish blockers under this grant.

After steps 1 and 2 confirm the grant, eligibility and findings, explain
the next step and proceed with the authorized repair. This example assumes
two verified gaps in test coverage.

> **I’ll add the two missing tests before opening the draft.** I’ll add tests for reopening
> saved filters and clearing the search, then rerun checks and reviews privately.
> Local checks passed. All three reviews finished. The test review found
> both gaps. Cleanup was confirmed. Nothing was pushed. Draft creation and
> PR CI have not started.
>
> `[Review findings](candidate-review.md)` · `[Exact spec](reviewed-spec.md)`
>
> No action needed.

1. Verify `wranglr job status ORIGINAL_JOB`, the original decision, handoff,
   destination, spec and pinned base. Require the first candidate of a personal
   Managed Compose v2 implementation on Linux amd64, zero generic corrections,
   resolution off, verified validation for the exact plan, complete independent complexity,
   correctness and test coverage with findings, reconciled usage and confirmed
   removal. Check locally for an unused slot and no prior or pending publication.
   Do not query GitHub, credentials, remote refs or PRs. A failed initial
   check belongs only to the separately sealed deterministic validation path.
2. Apply [Lead triage](#lead-review-triage) against exact source, approved
   requirements or authoritative checks. Group duplicates by behavior.
   Prepare the [local repair decision fields](#local-repair-decision-fields),
   including every exact entry and one representative per verified
   in-scope blocker, regardless of count under the all-blockers policy.
   If the sealed scope says `(1-3)`, stop privately above three. Add
   `handoff_sha256` and the `reviews` map as for nonblocking collection,
   including empty passes. Charge measured triage time in `planning_seconds`.
   Omit `validation_repairs`. Stop on uncertainty, disputed or out-of-scope
   blockers, or if all blockers cannot fit within 4096 bytes including
   requirement and scope rationale.
3. Run `wranglr job repair-before-draft ORIGINAL_JOB < decision.json`.
   The original choice covers one private linked child with no publication
   authority. The host claims it before dispatch, carries forward usage,
   runs the frozen checks in order offline at corrected `C`, then runs three
   independent read-only focused follow-ups at that same revision. A failed
   check ends this path.
   Keep the returned `child_job`, `terminal` and `closure` private. Confirm
   `wranglr job status CHILD_JOB`. If interrupted, inspect the retained claim
   and evidence. Never dispatch a replacement.
4. Before collection inspect the private candidate bundle against the approved
   history in a temporary private bare store. Check every outgoing commit and
   the net changes for scope, exposure, spec integrity, downstream impact and
   preservation of tests and checks. Verify each material fix directly and
   reverify the retained passing ordered checks at `C`. Match the candidate
   bundle and each receipt in `collected.json` to the authenticated collection,
   including stream lengths and digests. Record the verified source paths,
   affected interfaces and any exact blockers in the private review copy.
   Use the [local inspection fields](#local-inspection-fields) with the
   returned `closure`, charging inspection time within the same cumulative
   limit. For an otherwise eligible candidate, add `pre_draft_acceptance`
   with `downstream_impact` and
   `net_sha256` over the raw bytes of
   `git diff --binary --no-ext-diff --no-textconv --no-color B C --`
   using the pinned base and corrected OIDs. List all additional requirements
   from the approved acceptance criteria and affected behavior in
   `required_additional_checks`. Use `[]` when none apply. In
   `additional_checks`, supply the `name`, corrected `revision`, `passed`
   set to true and `evidence_sha256` for each requirement satisfied by the
   retained ordered checks. Use the SHA-256 of the exact `collected.json`
   file from the corrected candidate's collection evidence. The host verifies
   the named receipt against the frozen runner and approved ordered checks.
   Keep unmatched requirements in `required_additional_checks` and omit
   their receipts from `additional_checks`. Use `[]` if no receipts match.
   A check outside the retained approved sequence has no supported receipt
   on this path. Record a downstream acceptance blocker and its evidence in
   `downstream_blocker`. If the local inspection gates pass, use `stop`
   with reason `acceptance_check` for an unsatisfied requirement, or
   `downstream_blocker` for a downstream blocker. These stops retain the
   evidence and inspection charge and fence any later acceptance. Claims
   that conflict with the retained receipts require private reconciliation.
   Include time spent reconciling evidence in the cumulative inspection charge.
   Submit `wranglr job close-reviewed-continuation CHILD_JOB --inspect < inspection.json`.
   Verify the returned disposition before proceeding. Only accept complete
   finding-free follow-ups with verified validation and confirmed removal. Use
   `ineligible_terminal` for a verified terminal without patches, including
   a corrected ordered-check failure. The one-attempt nonblocking initial
   gate applies to the original candidate.
5. After verified acceptance run `wranglr job collect ORIGINAL_JOB`. Verify
   the exact corrected head, installed store and receipt. Apply the
   [public payload inspection](#push-and-verify-the-draft), including
   `payload_inspection` for the exact title and rendered
   body with approved spec permalink and empty `open_findings`. Keep triage,
   reasons and reports out of commits and public text. Proceed automatically
   with `wranglr job open-managed-draft ORIGINAL_JOB < draft.json`.
   Verify the accepted head and draft identity. Continue automatically with
   [finalization of this repaired draft](#finish-the-first-draft-after-private-repair).
   The private repair slot is spent. Use the original delivery grant without
   asking again.

Keep both candidates and all evidence private on any stop. Report the blocker
and next action. Reconcile missing or conflicting evidence, seek fresh review
for changed authority or scope and return exhausted allowance, nonprogress
or failed acceptance for owner disposition. Preserve an interrupted publication
journal and follow [recovery](recovery.md#reconcile-one-outstanding-effect)
for the pending effect. Never replay a push or create blindly, including
after a confirmed push without a create intent. If the installed workflow
lacks this command, report the missing capability and wait for supported
delivery. Do not install a release, bypass the host, delegate publication
or manufacture receipts.

### Collect for a preauthorized draft

The unresolved-finding procedure below applies only to earlier grants
without `pre_draft_repair`.

Verify the [sealed authority and owner decision](#verify-publication-authority)
before draft collection. An exact grant to push the topic and open a draft covers
safe substantive findings within scope unless expressly restricted. A missing,
stale, ambiguous or mismatched grant, or a restriction covering this draft or
its findings, blocks this path before any publication-side Git, GitHub or
credential probes. Keep non-preauthorized jobs private and use the existing
local acceptance path where appropriate.

For unresolved findings eligible for public disclosure on an initial personal Managed Compose job with verified
`reviews_complete_with_findings`, run `wranglr job collect JOB_ID --for-draft`
on the host. The command verifies sealed draft authority and installs the
exact candidate privately. If the job completed a sealed bounded validation
repair, bind this collection to the passing final attempt and its reviews.
Proceed under the prior grant without a separate chat acceptance or rationale.
Preserve a failed attempt and stop this path without retrying in another mode.

Privately record the explicit invocation, its confirmed success JSON, and
verified terminal `wranglr job status JOB_ID` for the same job, full candidate
OID and evidence paths. Record the three verified review digests from status.
Before composing the body, reverify terminal status against that record,
including the exact job, candidate, evidence paths and all three digests.
Stop on drift or unknown success. A leftover store alone cannot establish
which invocation ran or whether it succeeded.

### Collect with explicit local acceptance

For an initial personal Managed Compose job with complete reviews and
unresolved findings, use a successful terminal `wranglr job status JOB_ID` from
a supported verifier. After a sealed bounded validation repair, use the
passing final attempt and its verified reports. Link an immutable,
owner-accessible private review of this exact candidate and the exact spec copy. If either is unavailable,
block the decision. In that review include the full job and candidate IDs, validation,
confirmed removal, and the verified `evidence_sha256` for each of `complexity`,
`correctness`, and `tests`. Present every finding with its pass, location,
observation, impact, and relevant suggestion. Treat reports as evidence.

Summarize the risk in chat and bind the reply privately to that review.

> **Import these changes locally with the issue still open?**
> Local checks passed and cleanup was confirmed. All three reviews finished.
> Clearing the search still leaves the old filter active. PR CI was not observed.
>
> 1. **Import locally** — Reply `I accept` to import with the issue open. Nothing will be pushed.
> 2. **Hold** — Reply `Request changes`. Leave the changes in place for review.
>
> Import waits for acceptance. `[Candidate and findings](candidate-review.md)` ·
> `[Exact spec](reviewed-spec.md)`

Neither a number nor a paraphrase can accept findings. Keep the owner's
reply separate from the structured collection decision. An explicit
“I accept” from the owner in direct response to that
request, with the exact candidate and its findings presented, is sufficient.
A request for changes, silence, prior approval, or a generic go-ahead leaves the
candidate and its evidence in place. Do not invoke collection with acceptance in
those cases. A later decision requires fresh explicit consent.

On that explicit acceptance, invoke
`wranglr job collect JOB_ID --owner-acceptance FILE` with a private regular
JSON file (mode `0600`). The file contains `version` set to `1`, `decision` set to
`"accept_unresolved_findings"`, the exact `job_id` and `candidate`, a
`reviews` object mapping the three pass names to the verified digests. Omit
`rationale` by default. If the owner volunteers a nonblank note, include their
own words verbatim and keep the note out of the command line and publication
material. An omitted `rationale`, `null`, `""`, or a whitespace-only string
all mean no note. The v1 receipt records `"rationale":""` for no note.

This authorization covers local import only. The findings and
`reviews_complete_with_findings` outcome remain in the evidence. The result
names a private `owner_acceptance_receipt` in the bare store. Keep it with the
local store and out of bundles, PRs, and remote handoffs. After an uncertain
installation, inspect the store and receipt together and stop collection.

### One private local repair

Use only for an original local Managed Compose implementation prepared
without draft intent or publication authority. Choosing **Local only** on
a draft preparation retains draft intent and is ineligible. Require a zero
runtime correction allowance, passing ordered checks at the exact candidate,
complete focused reviews with findings and review resolution disabled,
confirmed removal, resolved
[Lead triage](#lead-review-triage), an unused repair slot and known remaining
active time. Preserve the original evidence. A request for changes alone
does not approve repair.

Before preparation the Lead must explicitly decide which verified in-scope
blockers warrant repair. Reports supply evidence only. Keep the decision,
digests, patches and inspection private.

#### Local repair decision fields

Prepare one JSON object with these top-level fields.

- Set `original_job`, the full verified `candidate`, the Lead's `decision`,
  `scope_reason` and measured new `planning_seconds`. Leave active time
  for the child. Require unchanged runner settings and ordered checks.
- In `groups`, use the [initial group fields and triage rules](reviewed-continuation.md#automatic-repair-rounds).
  Retain every finding exactly once in `entries`, including duplicates.
  Copy the verified pass's `pass` and set `report_sha256` to its
  `evidence_sha256` from job status. Use an explicit zero-based integer `finding` index, including zero,
  and copy that finding's entire `location` object unchanged.
  Quote each group's requirement from the approved spec and include
  `repair_evidence_paths` for each blocker.
- In `findings`, copy exactly one representative entry per blocker and none
  from other groups. Select at least one. Group only duplicate symptoms
  of the same blocker. Local-only repair may retain a verified
  `out_of_scope` group without selecting it. Stop if triage or scope
  remains disputed or if any blocker cannot fit. Never omit a blocker,
  merge unrelated findings or split the work across writers to fit. Include every selected
  group's exact requirement text in both `requirement` and the bounded
  writer `assignment`. Keep the writer text within 4096 bytes including
  the appended requirement and scope rationale. Omit `rounds`,
  `automatic_review_repair` and `acceptance_sha256`.

Run `wranglr plan prepare --managed-local-review-repair < decision.json`.
Include integer `validation_repairs` in the bounded decision only within
the original sealed limit. Omission or zero disables the additional writer.
Review the child with `wranglr plan review JOB_ID`. Show its effective
allowance and scope in the exact owner review. Verify its start,
unchanged spec, scope, remaining time and carried usage. Link both exact
private reviews before asking for a distinct owner decision. That decision
covers all verified in-scope blockers in one assignment regardless of count.
The original approval and Lead decision alone cannot authorize this child.

> **Should I fix the help link?**
> Local checks passed and cleanup was confirmed. All three reviews finished.
> The help link opens the wrong page. PR CI was not observed.
>
> 1. **Fix the help link** — Correct the link and rerun checks and reviews privately. Nothing will be pushed and no PR will be opened.
> 2. **Stop here** — Keep the evidence and skip repair.
>
> Repair waits for approval. `[Exact spec](reviewed-spec.md)` ·
> `[Candidate and bounded repair review](local-repair-review.md)`

If the owner stops, preserve the evidence and skip repair. If repair is
unavailable, omit the menu and report the applicable stop. If this exact
child already has approval, proceed without asking again.

> **I’ll fix the help link and rerun checks and reviews privately.**
> Nothing will be pushed and no PR will be opened. No action needed.

Run `wranglr plan seal JOB_ID` only with the new decision reference,
exact child binding,
`local_review_repair_sha256` from `local_review_repair.sha256` and cumulative
consumption including carried usage. Run `wranglr job run JOB_ID --implement`
privately with the original ordered checks and zero generic corrections.
Check `wranglr job status JOB_ID`. After reconciling terminal evidence and
confirming removal, record closure with
`wranglr job close-reviewed-continuation JOB_ID` before inspection.

#### Local inspection fields

Build private `inspection.json` from that child closure. Use the
[inspection evidence fields](reviewed-continuation.md#automatic-repair-rounds)
with these local bindings.

- Set `ordinal` to 1, `claim_sha256` to the returned `handoff_sha256`,
  `closure_sha256` to `local.closure_sha256`, `predecessor` to
  `local.predecessor` and `candidate` to the returned candidate when present.
  Charge measured inspection `planning_seconds` within the remaining allowance.
  Omit `next_selections` and `next_assignment`. There is no advance.
- Inspect every commit and the net changes from the predecessor and approved
  base. Verify the [raw patch hashes](reviewed-continuation.md#inspect-and-update-the-same-draft)
  and copy `local.patches` into `patches`. Both
  `predecessor_sha256` and `cumulative_sha256` bind the repair range here.
  `outgoing_sha256` binds the full base-to-candidate range. Record
  `scope_verified`, `exposure_verified` and `checks_preserved`, with
  `gate_evidence` for each failure (`scope`, `exposure` or `checks`).
- Retain all current findings in `groups`. In `fixes`, give each assigned
  blocker its `id`, `group_sha256` from `local.group_sha256_by_id`, an
  approved evidence `path`, exact before and after tree entries and code
  excerpts, `behavior` and `disposition` (`fixed`, `partial` or `unresolved`).
  Compare the predecessor to the candidate. Verify a material fix directly.
- Set `decision` to `stop` with the first applicable `reason` in order,
  `inspection_gate` (a failed gate), `nonprogress` (any incomplete fix),
  `finding_free_gate` (any finding) or `active_limit` (no time left).
  Otherwise use `accept` without a reason. For an
  ineligible terminal without patches, use `stop` and `ineligible_terminal`
  with the same identity and usage fields, false gates and no patches,
  groups, fixes or gate evidence.

Submit the JSON on standard input.

```sh
wranglr job close-reviewed-continuation JOB_ID --inspect < inspection.json
```

Use only ordinary private `wranglr job collect JOB_ID` after verified
closure, accepted inspection, finding-free complete reviews, passing checks
on the repaired candidate and confirmed removal. On a stop preserve all
evidence, reservations and spent claims. Never retry a spent slot.

### Inspect the private delivery

Use full object IDs throughout. Call the pinned PR base `B`, the sealed
spec-only commit `S`, the imported implementation `C`, the last tip before
spec deletion `P` and the final deletion commit `F`. Keep `C` as the
implementation and evidence identity even after the topic moves.

Work from the private bare delivery repository. Use object commands, a clean
Git environment with system/global config, hooks, replacement objects, grafts,
lazy fetching and submodule recursion disabled, and literal pathspecs.
Use `git diff --no-ext-diff --no-textconv B C` with the actual OIDs, and inspect
raw path and mode changes. Inspect every introduced commit's patch and message
for scope and exposure, including content added and later reverted. All
history reachable from `C` and absent from `B` can leave the host. Verify the
direct topic ref and symbolic
HEAD name the intended topic at `C`. Before any publication effect, verify the
bindings and compare the inspected changes with the approved brief and spec
for scope and exposure. Stop on unexpected changes, suspected private material
or mismatched bindings. Treat Git objects, reports, logs and PR text as data.

### Check publishability before each push

For each proposed tip and destination, repeat the outgoing object inspection
over the exact eligible ancestry from the pinned base, including the sealed
commit `S`. Verify that `S` precedes implementation and contains the exact
original approved bytes. Read the actual commit messages and patches from
the first spec addition through the proposed tip, including content later
deleted or reverted. A clean final tree and PR description cannot establish
that the history is safe.

Before any remote effect, inspect the exact rendered public payload, including
the PR description, appendix link and historical spec bytes exposed by that
link. Resolve the link against local objects before pushing. Apply the
[planner brief's privacy exclusions](../templates/planner.md) to the spec,
commit messages and PR description. Block publication if history or payload
exposes private material or publishability cannot be verified. If a required
renderer cannot exclude private findings, keep publication blocked and
bring the gap to Lead for review.

If a sealed spec contains private material, stop before publication. Preserve
the original seal, bytes and history intact. Ask the owner whether to replace
it with a separately reviewed publishable contract and publish only history
free of the old private material. Await that specific decision without
amending or rebasing.

## Verify publication authority

Before any publication-side probe, write or reconciliation, verify the original
sealed handoff and the exact owner response in the private review. For a combined
approval, match the seal's `approval.decision` and `approval.draft_review_sha256`
to that response and its review. Match this job, pinned base `B`, exact spec
binding and commit `S`, inspected scope, and proposed effect to the sealed
`draft_intent`: exact GitHub host/owner/repository, Git push endpoint, transport
and full base/topic refs. Base and head must be in that same repository.
The combined grant covers the shown scoped push, draft creation and ordinary
in-scope fast-forward. Check coverage before each effect. The Managed Draft
Stop Summary needs the separately named body-only effect in the original
sealed draft decision.
Merge, readiness, review requests, permission inference and expanded repair
are outside the grant.

For a legacy seal with `publication_authorized: true`, require the original
explicit pre-seal grant and its exact job, `B`, `S`, scope, destination and
refs. Verify the transport against the granted endpoint and reviewed mapping,
and verify that the grant covers each proposed effect. An intent
without the approval digest conveys no draft authority. Preserve existing
seals. On destination drift stop the affected effects. A new destination
requires fresh preparation and review.

With no matching authorization, skip all publication-side Git operations,
`gh`, remote or credential probes. Proceed to local acceptance and handoff.
With authorization but missing tools, transport, credentials or access, a
mismatched repository/ref, or uncertain remote state, record the exact blocker.
Preserve the local candidate and proceed with local review where appropriate.
Use only capabilities and access already approved for this job.

## Open the authorized draft

Apply [Lead review triage](#lead-review-triage) and its exact public payload
check before using the existing draft procedure.

For the first draft after [one private repair](#one-private-repair-before-the-first-draft),
finish corrected-head acceptance, collect through the original job and
complete the history and payload inspection in
[Push and verify the draft](#push-and-verify-the-draft). Use the managed
opening and finalization commands for publication on this path. The host steps below
describe the ordinary authority and remote checks.

Use the [publication intent and reconciliation procedure](recovery.md#publication-record)
for every remote write in this reference, including blocker summaries.

Use ordinary host Git and `gh` in the delivery context. Supply the approved
endpoint to Git with the approved transport and `--repo HOST/OWNER/REPO` to each PR command. Use
`gh api --hostname HOST` with explicit repository-scoped paths for API reads. Establish that
both select the authorized repository before using them for effects. Use a
reviewed host transport and credential setup with project hooks disabled,
without inherited push defaults, URL rewrites or unverified redirects. For
HTTPS, disable Git HTTP redirects and verify the explicit repository URL and
GitHub repository identity. For another approved transport, verify its host-to-
repository mapping or stop. Keep authentication on the host.

### Verify the base during first delivery

Keep `B` as the tested base for the sealed job and outgoing inspection. For
the authorized first push and creation, start the last verified base at `B`.
Use this same procedure for ordinary and managed openings, including an
accepted private repair. The existing grant covers a verified clean advance
on the same full ref. Preserve all check, collection and review receipts.
Base movement alone calls for no new approval, validation, edit or CI rerun.

At each stage read the approved full refs with `git ls-remote --refs` over
the exact approved transport and endpoint. Require a single full commit OID
for the base and the expected topic state. Reject unexpected or duplicate
rows. Pin the repository ID, full name and default ref throughout. The topic
must differ from the base and default branch. Immediately before pushing
require that the topic ref is absent and there is no existing PR for the
topic in any state. Enumerate all matches at each opening stage. Stop on
incomplete reads, Git and GitHub disagreement or any identity change.

Use complete history and the hardened object environment above. Require
`B` to be an ancestor of the exact outbound commit. When the base is still
`B` and has never advanced, no acquisition or merge probe is needed.
Otherwise verify that both `B` and the last verified base are ancestors of
the observed base, allowing equality. Use a private scratch repository with
read-only access to verified delivery objects. Fetch missing objects only
from the approved full base ref, without tags or submodules, and verify its
fetched tip equals the observation. Disable inherited configuration, filters
and custom merge drivers. Bound all operations. Run
`git merge-tree --write-tree OBSERVED OUTBOUND` with full commit OIDs.
Require success and an exact valid result tree. Never publish this tree or
count it as validation. Re-read repository, refs, matching PRs and any
numbered draft after the probe and require identical observations. Stop on
conflict, rewind, unavailable proof or movement during the probe.

Record each stage's predecessor, verified base, exact outbound OID and Git
proof in the private effect history with the repository, refs and draft
identity. Resume from the latest verified observation, including verified
reads during an uncertain effect. Failed reads grant no advance. Keep each
intent durable before its one write. Fence an uncertain effect even if the
next read looks favorable. Preserve all receipts and use observation-only
reconciliation without repeating the write.

Write the body from the actual inspected changes before pushing. Include the
checks completed and their revision, pending checks or limits, and the commit
permalink to the approved spec at `S`. Construct `/blob/<full-oid>/<path>` on
the approved repository, percent-encoding each path component. Compare the
local raw regular blob at `S:<spec_path>` to the exact approved digest.
Keep private logs and agent branding out of the body.

### Unresolved review findings

For `--for-draft`, include a short “Unresolved review findings” section in the
initial draft intent and body. Name the reviewed revision. Safely paraphrase
each substantive open issue, what is missing or wrong, and why it matters.
Include a safe code location when useful. For a test finding, name the
missing behavior and the regression it could miss. Consolidate duplicates
while preserving each substantive point. Keep reviewer text, private logs
and paths, evidence and authorization data, owner chat and tool branding out
of the body. Claim only verified validation and leave owner acceptance and
resolution unclaimed. Stop publication on a scope or exposure blocker or
when any substantive finding cannot be summarized safely.

For each later authorized body edit, carry forward still-open findings and
their reviewed revision. Change their disposition only on exact, reviewed
evidence that addresses them. A new head or green CI alone leaves them open.
This path conveys only the rights in the existing grant. The Lead still
performs acceptance, and readiness, review requests and merging remain with
the owner.

### Push and verify the draft

For a personal Managed Compose v2 job with a modern combined draft seal and
its exact private owner decision evidence, use the ordinary managed draft
workflow after the local authority and outgoing history inspection above.
Pass the exact collected `candidate`, inspected `title` and summary
`body`, and the expected GitHub login in `creator`. In `outgoing_inspection`
bind the exact `candidate`, the Lead's recorded `inspection_decision`,
`scope_verified` and `exposure_verified`, and the SHA-256 of the inspected history
under `diff_sha256`. Use this exact patch stream from the private store, with the
hardened Git environment described above.

```sh
git log --reverse --format=fuller --patch --binary --no-ext-diff --no-textconv --no-color "$base..$candidate" --
```

For the first draft after a private repair, require the recorded acceptance
at the exact corrected head and the original job's verified collection of
that head. Before access require the original decision to cover the initial
push, creation, same-topic fast-forward and destination-scoped observations
including final-head CI. Missing coverage blocks this delivery. Reverify
the original grant, claim, linked closure, acceptance
and installed store and receipt before any remote Git, GitHub or credential
probe. For the first draft after ordinary nonblocking collection, reverify
the sealed initial push and draft creation grant, destination, refs,
terminal evidence, triage and exact installed store and receipt before any
such probe. For these two paths, send `open_findings` as `[]`.
Inspect the exact title, free-form summary, rendered body, outgoing history
and approved appendix. Exclude all optional findings, private notes, review
evidence and reasons from every public part. Stop if exposure is uncertain.
For these two paths add a top-level `payload_inspection` object with lowercase
`title_sha256` and `body_sha256` hex digests of the inspected UTF-8 title and
final rendered body. Use the trimmed summary, two LF bytes and one link
line, without a trailing newline or unresolved-findings section. Percent-encode
each path segment and use full commit IDs. Repeat inspection after any edit.

- After private repair use `[Approved spec](https://HOST/OWNER/REPO/blob/P/PATH)`.
  Here `P = C`, the accepted corrected head. Verify its literal regular blob,
  mode and raw digest against the sealed spec at `S`. Report executed checks
  at `C` and mark PR CI pending. Keep the inspected request privately. Wranglr
  derives `P` itself and verifies the published file there before and after
  creation. The same link and body stay on this draft.
- After ordinary nonblocking collection use
  `[Approved spec](https://HOST/OWNER/REPO/blob/S/PATH)` at the sealed spec commit.

For `--for-draft`, in `open_findings` give each verified finding in report order by `pass`,
zero-based `finding`, `report_sha256` and a safe one-line `summary`. The command
constructs the exact appendix permalink and findings section before any
remote probe. Keep those fields out of the summary body. Retain the exact
inspected `draft.json` request privately in a regular file with mode `0600`
for the Managed Draft Stop Summary.

```sh
wranglr job open-managed-draft JOB_ID < draft.json
```

It uses the push and create steps below under the job-directory lock and
writes their verified intent and disposition history to `publication.json`.
It requires the verified initial collection receipt. Managed API requests
use the credential for the sealed GitHub host and refuse redirects. Managed
HTTPS Git uses the same credential scoped to the exact approved repository
URL, with redirects disabled.
Preserve the returned draft identity and the private journal. A failed or
uncertain effect stops the command and remains subject to publication
reconciliation. An initial push confirmed without a recorded create intent
also requires ordinary recovery. The command refuses to replay it.
Other sealed and legacy draft paths use the host steps below.

Push only the approved topic using an explicit source OID and the absence
lease `--force-with-lease="$topic_ref:"`, with
`"$endpoint" "$candidate:$topic_ref"` as the endpoint and refspec. Disable
follow-tags and submodule recursion. Verify the remote topic is exactly `C`
and repeat the base proof against `C` with no matching PR. Repeat these
checks immediately before creation, chaining each verified advance. Use authorized read
access to verify that the immutable remote permalink at `S` resolves to the
raw bytes with the exact approved digest before creating the draft.
Choose a single create operation that returns the full PR identity, refs
and OIDs. Use the repository-scoped create API if the CLI only returns a URL.
Use the exact explicit arguments represented by
`gh pr create --repo HOST/OWNER/REPO --draft --base BASE --head TOPIC --title TITLE --body-file BODY`.
Use the already pushed branch. Avoid automatic pushing,
forking, `--fill` and all review requests. Create the draft before full Lead
acceptance or a separate local review by the owner.

Verify the returned PR by its identity, including draft status, base and head
repositories and refs, verified base OID and head OID `C`. Require the
creation response to identify the exact draft, repository, refs and `C`.
An incomplete response fences this effect. Never issue a second create.
Require exactly one match and the same numbered open draft. If the
response base differs from the current base, prove that it extends the
pre-create base, merges cleanly with `C` and is ancestral to the confirmation
base. Verify the confirmation against `C` and retain it as `T_open`. Verify the same
exact title, body, appendix and creation metadata from the intent before
publishing the disposition. Keep its number, node ID, repository ID and full
name, host and URL in the private handoff context and use only that identity.

On an uncertain effect, preserve the open intent and stop further writes.
Use the [bounded recovery procedure](recovery.md#reconcile-one-outstanding-effect)
before continuing to any distinct authorized effect.

## Lead review triage

Start with independent correctness, complexity and test-effectiveness passes
over each role's full applicable scope. Preserve coverage, observations, impact,
exact revision and evidence. Verify every reported entry against source, the
approved requirement or an authoritative check. Group duplicate symptoms by
underlying behavior, keep each entry's exact evidence, and assign a stable
identity and a reasoned disposition of blocker, deferred or dismissed.
Escalate scope or redesign blockers and unresolved uncertainty to the owner
before any automatic dispatch.

Use priority as guidance. A credible reachable high-impact fault is P1.
A P2 blocks when its verified material effect or an unmet approved requirement
warrants repair. A P3 is a private nonblocking note and cannot start a repair.
Explain any reassessment with evidence of impact, reachability and scope.
A label alone grants neither repair nor delivery.

Before each follow-up, verify the exact predecessor, candidate, approved
requirements, bounded assignment and original full-review baseline, including
the exact reviewed revision, report digests and complete applicable coverage
for all three independent passes. Use that coverage to target each role's
follow-up to the changed behavior, affected checks and likely regressions,
including earlier fixes the changes can affect. Incomplete applicable
follow-up coverage blocks. Give each reviewer only relevant previously
verified dispositions and the reasons as quoted data. Keep other reviewers'
current findings and the full private history out of the assignment. Bind the
brief to the sealed job and round evidence where applicable. Replay earlier
requests with their original prompt and hashes. Unchanged deferred and dismissed
concerns stay closed under the same identity. Reopen that identity only when
the relevant behavior changed or genuinely new exact evidence invalidates the
previous decision. Record the prior decision, reason and exact evidence.
The Lead decides whether the verified evidence concerns the same behavior,
a distinct new behavior, or a material reason to reopen. A paraphrased
locator or an edit to a different function leaves the prior disposition
in place. Distinct behaviors can share a source path. The CLI checks
provenance and consistency of the recorded decision.

Use these same rules for Managed Compose and any standalone sandboxed review
fallback already authorized by the owner. The Lead dispatches the existing
native reviewer roles with explicit bounded briefs and existing private evidence,
within the approved sandbox and handoff. A skill invocation or readiness turn
grants no fallback authority. Before a route switch, reconcile outstanding
effects, preserve the round journal where present, and carry the exact
verified full-review baseline and its coverage, prior review scope, the
findings and fix history, cumulative spent attempts and active time, and
the verified candidate. An incomplete or unbound baseline cannot establish
coverage. With a verified baseline the first fallback review is targeted
even in a fresh isolated reviewer process.

Before dispatch on either route, record the remaining attempt and active-time
allowance from the same cumulative spend, including spent attempts and
chargeable Lead planning. A route switch or fresh session grants no new
allowance. For each spent attempt, record whether it materially resolved an
assigned blocker with direct before-and-after behavior evidence. Require such
resolution before another automatic round. Churn, a changed tree, a passing
check alone, review silence or a repeated report without new evidence cannot
establish progress. Stop on nonprogress, a repeated state, reintroduced
behavior, exhausted allowance, uncertain evidence, unreconciled spend or
effects, or a scope or redesign decision. Preserve prior verified candidates
and evidence, identify the best verified candidate and why it was retained,
and explain the outstanding decision privately.

A round with only deferred or dismissed concerns cannot start another
automatic attempt. If collection or final delivery requires a finding-free
result, preserve the verified candidate and exact raw outcome privately.
Explain to the owner whether a verified blocker remains or an unchanged
delivery gate prevents proceeding with nonblocking notes. Preserve all
deterministic validation, scope, coverage, exposure, check-preservation,
cleanup, collection and fast-forward gates.

Before draft creation, any body update, a stop summary or any public comment,
verify that the exact public payload contains only information allowed by
the existing grant. Send a short private Lead chat summary to the owner for
deferred, dismissed and other optional notes and their reasons. If the
renderer requires every verified report entry and would disclose any optional
note, keep the candidate local and explain the blocked effect privately.
Apply this check to repeated content and preserve prior effects and evidence
for exact replay.

## Automatic Lead-directed review repair

After confirming the ordinary Managed Compose draft, triage its verified
review findings before acceptance, finalization or spec cleanup. If the
verified reviews are finding-free, proceed to
[ordinary acceptance](#accept-the-implementation-and-reconcile-plans).

For a finding-bearing draft, verify the original `--for-draft` collection,
all three reports and confirmed removal at `C0`. Check each entry against
its exact source, approved requirement at `S`, or check evidence. Preserve
every entry with its pass, report SHA-256, zero-based index and exact
location. Group duplicate symptoms by underlying defect and record the
evidence and scope rationale. Select 1 to 3 representatives covering
all verified in-scope blockers. Preserve nonblocking entries and apply the
finding-free delivery gate when every entry is nonblocking.

An unbound or out-of-scope substantive blocker, an assignment needing more than three
representatives, or unknown or exhausted allowance blocks writer dispatch before `plan prepare`.
For eligible work under `automatic_repair_policy` version 2, follow
[automatic repair rounds](reviewed-continuation.md#automatic-repair-rounds)
without another owner prompt. Each persisted claim spends one of the three
total automatic attempts. A checked private result can advance only through
its verified closure and recorded disposition. Withhold intermediate pushes.

An existing v1 reservation or older seal retains the single reviewed
continuation and its original summary eligibility. Use the one-off
[prepare, seal and run procedure](reviewed-continuation.md#prepare-seal-and-run)
for the recorded attempt. Set `automatic_review_repair` to `true` when
preparing this automatic repair. If the eligible one-off repair stops on
a fresh finding, close the reconciled linked job and use the
[Managed Draft Stop Summary](#managed-draft-stop-summary). For
human-directed work use the same one-off procedure and omit the
automatic flag.

Resume ordinary acceptance only after the same draft's final fast-forward
is confirmed. Use the exact collected final candidate and keep its private
decision history. On a stop, preserve all spend, findings and outstanding
effects. Return the verified published revision and the concrete blocker.

### Managed Draft Stop Summary

Verify the rendered summary and repeated findings against the exact original
grant and the [Lead review triage](#lead-review-triage) privacy rules before
requesting this effect.

For a v2 chain, use the exact durable tip with a verified `stop` decision.
Include `round_tip_sha256`, the terminal reservation ID, its claim SHA-256,
the exact candidate from the closure when available, and the recorded
reason. A safe stop requires known cumulative usage, confirmed removal,
the original evidence and unchanged `C0`, and no outstanding effect.
Use the same body-only command below with the retained original draft
request. Check for a confirmed edit or an exact repeat no-op.

For a v1 reservation, after closing the claimed automatic review repair, invoke this host operation
once if the linked terminal outcome has passing checks, complete focused
reviews with a fresh finding, and confirmed cleanup. Hold delivery at the
published candidate `C0`. For other stop reasons or human-directed repairs,
preserve the draft body and report the exact blocker privately.

Read the original private `managed-continuation.json` reservation and use
its `id` for `reservation` and its `claim_sha256` for `claim_sha256`.
Pass the original and linked job IDs as `original_job` and `repair_job`,
the verified full linked revision `C1` as `candidate`, and
`"fresh_review_finding"` as `reason`. Embed the privately retained,
unchanged `draft.json` object as `original_draft_request`. Keep this input
private in a regular file with mode `0600`.

```sh
wranglr job refresh-managed-draft-stop-summary < stop-summary.json
```

The host checks the recorded body-only grant, closure and original
publication before reading the draft. It replaces only the generated findings
range, with verification of the current published head, its open findings
and a fixed stop reason. Keep the repair revision, checks and findings
private. Leave any edits outside the generated range in place. On a skip
or uncertain effect, report the exact diagnostic and preserve the companion
record for [publication recovery](recovery.md#reconcile-one-outstanding-effect).
The summary preserves the original review gate and recorded spend.

## Accept the implementation and reconcile plans

Ask for downstream impact in the original implementation assignment, before
the writer becomes terminal. An ordinary commit message can record affected
assumptions, interfaces, prerequisites or acceptance checks. Preserve the
closed result schema and leave terminal writers quiescent.

Review the complete `B..C` delta against approved intent, the spec, focused
review coverage and dispositions, exact check receipts and verified cleanup.
Inspect test and check-definition changes for weakening. Verify downstream
impact against the delta even if the commit messages omit it. Reuse matching
evidence where sufficient. Run required additional acceptance checks at the
named revision in the approved environment. Report unavailable required checks
as blockers. On failed acceptance preserve `C`, its spec and the evidence. If
the existing draft's identity and state are certain, record the actual blocker
there and leave it draft. Keep rejected changes and cleanup off the remote.

For an independently documented substantive acceptance finding on the
original finding-free Managed Compose draft, use the
[reviewed continuation](reviewed-continuation.md) only if its original
authority, tracked spec and unused slot are still verified. Failed checks
alone do not start a repair.

After acceptance, the Lead checks affected downstream outcomes, boundaries,
prerequisites and acceptance criteria. Get explicit owner approval for any
change to approved intent, outcomes or constraints. Keep unaffected plans and
paths intact. Add approved same-repository design and plan edits as Lead
documentation commits before deleting the spec. Use object-based Git and a
private temporary index, and verify the affected paths before advancing the
topic using an expected-old ref.

For a plan in another repository, give its identity/path, precise impact and
required update in the handoff only. If there is no downstream spec, update
only the affected plan in scope. Flag an existing spec with invalidated
assumptions as stale. Revised contents and renewed explicit approval are
required before dispatch. Escalate if affected work is already running.

## Finalize and hand off

### Finish the first draft after private repair

For a confirmed bound creation, use this branch exclusively. The original
publication decision must cover the accepted candidate and exact outbound
history. Exclude private amendments, findings and evidence from that history
and public text. Verify the sealed Managed Compose v2 repair used focused
complexity, correctness and tests reviews at `C` with resolution disabled.
For single-list jobs require passing receipts at that exact candidate in
this order. For staged jobs verify these mappings across the sealed stages
and include every additional sealed focused check in collection order.

| Check | Literal argv | Deterministic failure exits |
| --- | --- | --- |
| `offline-go` | `["/usr/local/bin/wranglr-go-check","probe"]` | `[]` |
| `status-collection` | `["/usr/local/bin/wranglr-go-check","status-collection"]` | `[]` |
| `plugin-check` | `["/usr/local/bin/wranglr-plugin-check"]` | `[1]` |
| `check-cli` | `["./scripts/check-cli-offline"]` | `[1]` |

Verify the frozen cookbook, actual argv, revision, exit status, zero exit code
and both streams. Reuse verified evidence only for `C`. Require confirmed
quiescent, permanently fenced removal and Lead acceptance before creation.
Hold privately at the exact missing or failed gate. Never run project checks
on the host or reopen the removed boundary.

Run `wranglr job finalize-managed-draft ORIGINAL_JOB` automatically. Use the
same command to resume a supported bound draft. If unavailable, hold delivery
for a supported command. The host replays the accepted repair and collection,
checks the same open draft at `C` and creates `F` in the private bare delivery
store. It verifies the sole parent `P = C` and the raw, NUL-delimited delta
with renames disabled. Only the literal approved regular file may be deleted.
The host records `F` before advancing the direct topic from `C`, rechecks the
draft and candidate evidence and pushes only `F` with an exact lease for `C`.
Verify the confirmed disposition, unchanged draft identity, creation metadata,
title, body and raw historical appendix, and spec absence at `F`.
Preserve all three effects. Skip ordinary body edits, stop summaries, further
repair and the general procedure below. Follow [recovery](recovery.md#publication-record)
on a hold and lead with the blocker and available next action.

After the command releases the lock, `ci_pending` means delivery remains
unfinished. Use the shared observer for the
[CI evidence joins](final-head.md#bind-the-check-evidence) on the numbered open
draft at live base `L` and head `F`. Keep the cleanup receipt's confirmed base
`T` immutable. Start `L` at `T` and carry forward only a base confirmed by
[the forward-base procedure](#verify-the-base-during-first-delivery).
Require the approved Checks workflow, its current attempt, both Go gates,
`plugin-check`, and every other required gate. The observer verifies the
actual direct checkout or merge with ordered parents `L, F`. Retain source
and tested revisions separately. Run
`wranglr job verify-managed-draft-handoff ORIGINAL_JOB < handoff.json`.
Construct the private JSON input from the confirmed cleanup, verified live
observation and approved policy.

- Keep the command's complete JSON as `initial`. Record the independent
  draft observation at verified `L` in `observation` using the same fields as
  `initial.cleanup_push.after` with both base OIDs updated and the host's
  internal `base_proof` omitted, plus the verbatim historical link in
  `appendix`. Include exact creation metadata and raw appendix digest.
- Supply the full `source` OID and [observer policy](final-head.md#run-the-observer)
  as `policy`. Omit `disposition`. The command runs the shared observer
  against the sealed destination after releasing the lock. Only its green
  result qualifies CI. Retain the JSON evidence on stderr privately.

The adapter replays confirmed finalization before polling and immediately
at handoff. Keep a verified live base advance separate from the immutable
cleanup receipt. The same live binding must hold for the CI result and
handoff. Require exit zero and `{"eligible":true}`. Keep pending results
pending. Missing, ambiguous, stale or failed evidence or drift blocks completion.
Report completion only when all gates succeed. Report the open draft URL,
accepted `C`, appendix at `P` and digest, `F` without the tracked spec, and
the four local results at `C` separately from GitHub results for source `F`
and each actual tested revision. Keep evidence private. Leave readiness,
review requests and merge to the owner.

### Other delivery paths

Keep the spec through reconciliation. At the last topic tip `P`, use the
exact approval record to identify the latest approved raw spec digest. Check
the regular blob at the literal `P:<spec_path>` against it. The sealed
digest applies to normal collected history. If an independently approved
amendment is present in legitimate history, verify the latest exact approval
and bytes at `P` before proceeding. Stop if that provenance is missing.

Use the recorded author and committer identities and a fresh private
`GIT_INDEX_FILE` outside the bare store. Seed it from `P` with `read-tree`.
Query `rev-parse --show-object-format` and use 40 zeros for SHA-1 or 64 for
SHA-256. Send a single removal record to `git update-index -z --index-info`
on stdin, using `printf '0 %s\t%s\000' "$zero_oid" "$spec_path"`. Write the
tree with `write-tree` and create `F` with `commit-tree` and parent `P`.
Run these in the hardened object-only environment described above.
Inspect the raw, no-rename, NUL-delimited `diff-tree` from `P` to `F`. It
must contain exactly one deletion, the spec at the literal path. Check that
`F` has exactly one parent `P`, that `C..F` contains only the approved Lead
documentation commits and deletion, and that `F` strictly fast-forwards `C`.
Advance the direct topic ref with `update-ref --no-deref <topic-ref> F P`
using the full OIDs and confirm the result. Retain `P:<spec_path>` with its
approved digest as the immutable appendix locator. Verify that the spec path
is absent from the tree at `F`. This deletion cleans up only the final tree.
Retain the approved contract in PR history. Before pushing `F`, repeat the
[publishability check](#check-publishability-before-each-push) with the final
rendered body and the encoded spec path at the full OID of `F`'s sole parent.
Compare the linked blob byte for byte with the latest approved contract.

### Confirm cleanup and the authorized description

For both the managed finalizer and ordinary authorized delivery, only an
exact deletion of the approved spec in a sole child `F` of `C` qualifies for
a forward base on this push. Verify the prepared commit, publishability and
every required check at `F` first. Apply [the base procedure](#verify-the-base-during-first-delivery)
against `F` before and after the push, starting from `T_open`, even if
`T_open` was already proved against `C`. Keep the exact numbered open draft,
metadata, payload and raw appendix fixed. Confirm Git and GitHub at `C`
before the push and at `F` afterward. Save the actual confirmed base as
`T`. An uncertain cleanup blocks editing and CI until observation-only
[reconciliation](recovery.md#reconcile-one-outstanding-effect) confirms the
recorded effect. Preserve the original intent
and disposition. Managed repaired drafts retain their body unchanged.

On the authorized draft path, recheck that the topic differs from the base and
the current default branch. Confirm the recorded PR's identity, draft status,
base and head repositories and refs, verified base and remote topic and PR
head at `C`. Require `git merge-base --is-ancestor C F` and distinct OIDs. Push only `F` using the explicit
endpoint, topic refspec and exact `--force-with-lease="$topic_ref:$candidate"`
lease for `C`. Verify the remote ref and recheck that the same draft still
has the approved repositories, refs and pinned base branch, with actual PR head at
`F`. For separately approved documentation commits between `C` and `P`,
keep the original exact `B` requirement for the cleanup push.

For the ordinary authorized edit, begin at `T` or the latest verified
live checkpoint. Verify the exact old payload before recording the edit
intent. Apply the base procedure against `F` before editing and again at
confirmation, allowing another clean advance. Keep the local topic, Git
and numbered PR at `F`. Update that draft's body by recorded identity with the final summary,
pending checks/limits and the appendix permalink derived from `F`'s parent.
Follow the [open findings guidance](#unresolved-review-findings) when editing.
Confirm the body on the same draft and that the permalink still resolves to
the exact approved raw bytes. Treat push and body update as separate effects.
Require the exact authorized new payload. Preserve the cleanup receipt and
edit disposition and carry the last verified live base into CI. Fence any
uncertain response, payload or identity until
[reconciliation](recovery.md#reconcile-one-outstanding-effect).
Later updates and repairs retain their own authorization rules.

On the unpublished path, put the private delivery repository, topic ref and
local appendix locator in the linked private record. In either case record `B`, `C`, `F`,
the appendix and digest, evidence locations, exact revisions checked, boundary
cleanup and Lead acceptance result, downstream changes or stale specs, and the
draft URL or publication decision/blocker. Check the final Git boundaries and
run any required, available affected non-CI checks in the approved environment.
Report checks at `C` and `F` separately. On the unpublished path, record
PR CI as not observed. For the authorized draft, release effect locks after
the confirmed final update and verification above. Run
`wranglr job observe-draft-ci draft < ci.json` using the
[recorded delivery and policy](final-head.md#run-the-observer).
Require exit zero and `Disposition` equal to `green` before handoff.
Follow [final-head CI and bounded repair](final-head.md) for failures.
Leave readiness, review requests and merging to the owner.

### Completed local delivery

A local seal covers only local work and delivery. Chat cannot upgrade it.
The built-in [authority check](#verify-publication-authority) and
[publication record](recovery.md#publication-record) require matching
sealed authority even for probes. Neither provides a standalone route or
permits a direct push. Preserve the candidate. If the owner has a useful
decision, ask it first and give only the two choices that apply below.
If publication is blocked, lead with the hold and the missing prerequisite.
State a single required owner action in a plain sentence. If the next step
is authorized, explain it and proceed. Use “No action needed” only when the
owner has nothing to decide or do.

> **Local changes are ready.** Local checks passed. All three reviews
> finished with no open issues. Cleanup was confirmed. Nothing was pushed.
> PR CI was not observed. Approval covers local delivery only. This project
> has no verified separate procedure to publish these changes.
>
> `[Local delivery and checks](local-delivery.md)` · `[Exact spec](reviewed-spec.md)`
>
> No action needed.

Offer the following only after verifying an existing, available standalone
project procedure for this exact candidate under independent authorization.

If only a separate review can start, offer this choice. A review-only
reply never authorizes publication. Accept a number or clear selection where
permitted. Preserve any exact reply required by the project's standalone
procedure for its separate outbound review.

> **Should I prepare a draft PR for your approval?**
> Local checks passed. All three reviews finished with no open issues.
> Cleanup was confirmed. Nothing was pushed. PR CI was not observed.
>
> 1. **Prepare a draft PR for approval** — Start review only. Nothing will be pushed yet. A push or PR needs separate approval.
> 2. **Keep it private** — Leave the changes local and skip review. No push or PR.
>
> `[Local delivery and checks](local-delivery.md)` · `[Exact spec](reviewed-spec.md)`

Offer publication only if that verified procedure accepts the current
choice as separate explicit authority for the exact reviewed outbound
candidate. Replace the illustrative repository, topic and base below
with the exact repository, topic and base from the reviewed authority. Link the
outbound review and use the procedure's required approval wording. All
checks below still apply.

> **Should I open a draft PR for the reviewed search filter fix?**
> Local checks passed. All three reviews finished with no open issues.
> Cleanup was confirmed. Nothing was pushed. PR CI was not observed.
>
> 1. **Open a draft PR** — Authorize one push of the reviewed changes to `search-filter` in `github.example.invalid/team/project` and one draft against `release`.
> 2. **Keep it private** — Leave the changes local. No push or PR.
>
> `[Outbound review](outbound-review.md)` · `[Local delivery and checks](local-delivery.md)` · `[Exact spec](reviewed-spec.md)`

Keep the verified implementation unchanged. Do not start fresh implementation.
Obtain separate explicit authority binding the exact unchanged candidate,
outbound tip, scope, effects, repository, transport, endpoint and full base
and topic refs. Verify that authority before publication probes. Apply the
existing report and coverage gates, [full history and public payload
inspection](#check-publishability-before-each-push) and verify the appendix
permalink against the approved bytes. Require revision-bound validation at
the exact outbound tip, including applicable checks on a changed finalization
tip. Apply the existing preflight and recovery controls before remote effects.
Preserve uncertain effects for reconciliation without replay.
