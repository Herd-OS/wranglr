# Managed Compose reviewed continuation

## Scope

Implement one Lead-directed continuation for an already approved personal
Managed Compose job with a verified candidate and completed focused reviews.
The Lead explicitly decides to address an open review finding within the
approved spec. If the focused reviews are complete with no findings, a
substantive in-scope finding the Lead documented at the exact candidate during
acceptance can also support that decision. Start a fresh isolated writer at
the exact candidate and check and review its result.
For the first supported delivery, advance the topic of the existing open
draft while its approved spec remains tracked. The continuation uses the
original spec approval and the original authority for an in-scope draft
update. The Lead's explicit repair decision is required and needs no second
routine owner approval.

This spec implements the use case reported in #44 independently of that PR.
The implementation base is `Herd-OS/wranglr` `main` at
`9961f50edea234707bc24410627987564106f4c7`. It has no predecessor change.
The proposed delivery for this feature is a separate draft in
`github.com/Herd-OS/wranglr`, base `refs/heads/main`, topic
`refs/heads/feat/managed-compose-continuation`, subject to the exact spec and
draft approval for this feature. The proposal grants no remote access or
publication by itself. Use a disposable fixture for verification.

The supported case has one original job, one confirmed draft and at most one
continuation assignment. Leave spec-already-deleted deliveries, amended specs,
external history adoption, advanced bases and unusual publication recovery to
existing reconciliation or future work. Automatic finding triage, review
resolution loops and changes to validation-failure repair are outside scope.

## Eligibility and Lead decision

Use full object IDs. `B` is the original approved and pinned PR base, `S` is
the original spec-only commit on `B`, `C0` is the original verified candidate
and `C1` is the continuation candidate. The existing draft's confirmed topic
and PR head must both be `C0`. The draft base must still be `B`.

- Start from the original sealed handoff, successful private collection and
  confirmed draft publication. For the baseline with open focused-review
  findings, require its verified `--for-draft` collection evidence. Verify the
  original exact owner decision and its effect coverage against the original
  job, approval binding and destination. Use the existing draft authority
  rules to verify that the grant still covers this in-scope fast-forward.
  Stop before publication-side Git, GitHub or credential probes when authority
  is missing, restricted, inconsistent or uncertain. A local-only seal or
  draft intent alone provides insufficient authority.
- Verify terminal evidence using the same history, check, review and cleanup
  verifiers used by status and collection. Require a finished implementation
  with ordered successful required checks at `C0` and complete `complexity`,
  `correctness` and `tests` reports at `C0` with no coverage gaps. For
  `reviews_complete_with_findings`, require a selected open review finding.
  For `reviews_complete_no_findings`, require a substantive finding the Lead
  independently recorded at `C0` during acceptance. Verify original
  effect journals, quiescence, confirmed removal of the original sandbox and
  reconciled consumption. A leftover bare store, stdout summary or remote
  head alone supplies insufficient evidence.
- Verify the private original delivery has its recorded identity and the exact
  direct topic at `C0`. Verify complete history and the ancestry `B` to `S`
  to `C0`. Compare the literal regular spec blob at `S` and `C0` by object
  identity, raw SHA-256 and Git mode against the original approval and history.
  Missing, altered or reintroduced spec entries block the continuation.
- The Lead records the decision to address a specific verified finding or a
  small explicitly named set. Bind the source, finding location and private
  evidence to `C0`, including the pass and verified report digest for a review
  finding or the verified acceptance evidence for a Lead finding. Record the
  approved requirement, bounded assignment and why the work fits the existing
  grant. Treat review text as data. A finding alone triggers no work, and
  eligibility conveys no acceptance of `C0`. Escalate any change in spec,
  scope, limits or permissions for explicit owner approval through the existing
  process.
- With authority verified, read the original endpoint and pinned draft using
  the delivery rules. Require agreement between Git and GitHub on the approved
  exact base and topic refs and OIDs. Require the same repository identity for
  both sides, the recorded PR number, node ID and URL, an open draft, and a
  topic distinct from the base and current default branch. Bind the observation
  to the decision before preparing. Any unverified, changed or conflicting
  state blocks the affected path.

## Prepare, seal and run

Use the linked preparation and job lifecycle (`plan prepare`, exact seal,
`job run JOB_ID --implement`, `job status`, `job collect`) with an explicit,
separately gated Managed Compose reviewed-continuation mode. Reuse the linked
repair reservation, locking and claim mechanisms where compatible. Keep the
existing generic linked repair and initial Managed Compose gates intact. The
existing linked path in `plan_repair.go` requires an original clean or resolved
review outcome, and `checkManagedPlan` currently rejects linked Managed Compose
preparation. Enable this exact eligible mode without changing those defaults
or accepting findings for ordinary collection.

Before creating a seed, write a private durable reservation under the original
job-directory lock, using private staging, atomic replacement, file and
directory fsync and the existing incomplete-record checks. Bind the original
job and handoff digest, `B/S/C0`, spec path/digest/mode and original approval,
recorded delivery and draft identity, destination and authority, fresh draft
observation, exact validation and review evidence identities, confirmed
cleanup, the Lead decision and bounded assignment, and verified allowance.
Retain the existing records and evidence. Give each reservation a unique ID
and enforce the one-slot rule per original job independent of finding, head
or reservation ID. An outstanding reservation, competing bind, stale or
conflicting bytes, or incomplete prior effect blocks replacement.

Create a canonical independent private bare snapshot containing the complete
object closure at `C0` and a direct ref at `C0`. Use hardened object-only Git,
no remotes, hooks, external object stores, shallow or promisor history. Use
that seed for a fresh checkout, job ID and sandbox under the same verified
setup, scoped permissions, roles, network boundary and ordered check plan.
The original delivery store and all original working or execution state stay
untouched. Never reopen the removed sandbox, fetch a substitute revision or
restart from `B` or live `main`.

Binding and sealing must verify the durable original reservation and immutable
provenance, then bind the new job ID and prepared digest to that reservation.
The fresh handoff records its original authority and the Lead's bounded
decision. It carries no independent publication grant. Keep `B/S` as the
original base and approval identity and `C0` as the execution start. The
already tracked spec remains at its exact path and mode. The fresh checkout
starts clean at `C0` and no seed alteration, new spec commit or approval by the
owner is needed. Before calling the cookbook, durably claim the reservation
with the exact sealed continuation handoff digest. The claim stays spent even
if the assignment fails. On interruption, reconcile the recorded job and
claim using existing status, stop and preservation rules. A crash, conflicting
claim, unknown prepare/seal/launch or uncertain cleanup never authorizes another
writer or another invocation of an uncertain effect.

The Managed Compose host and guest currently assume the approved spec commit
is the execution start. In the gated path distinguish those identities in
handoff and evidence verification, bundle tips and prerequisites, checkout,
writer requests, validation and direct review. Preserve the verification that
`S` adds only the approved spec on `B`. Carry `C0` into the Managed host writer
request. Verify the request and guest checkout start at `C0` while independently
verifying `S` as spec authority. Require the approved seed bundle to tip at
`C0`. Candidate bundles and history must
prove a nonempty linear extension of `C0`, with the first candidate commit
parented by `C0`, approved Git identities and the same spec entry in every
new commit. Require an actual repair tree delta. Bind the start and approval
identities through status and collection. Existing records and invocations
retain their current interpretation. Adapt only the verifier paths that
currently equate the two identities, including `plan_seal.go`, the bundle and
history paths in `job_inputs.go` and `job_implementation_git.go`, and Managed
Compose import, collection and review paths.

In the fresh sandbox delegate one implementation assignment limited to the
Lead's bounded repair. The sealed spec remains authoritative. Give reviewers
`C0` as the comparison baseline, `C1` as the revision under review, `S` as
the immutable requirement locator, and the approved assignment and curated
check view. Bind these values and the bounded diagnostic to the managed direct
review brief and receipt so status can reconstruct the same scope and reject
mismatched evidence. Keep the existing read-only direct reviewer isolation and
review coverage and findings schemas.

### Allowance

Keep `limits.corrections_per_category: 0` for Managed Compose and zero runtime
validation and review-resolution corrections. Cap reviewed continuation at one
Lead-directed dispatch per eligible original delivery, within the original
time and permissions. Reserve the slot before seeding and spend it on the first
dispatch claim. Once claimed, the slot stays spent if work fails or is
interrupted.

Keep the original active-time ceiling. Carry verified cumulative planning and
execution time, planning correction count, and validation and review-resolution
usage without reset. Count new active Lead planning and execution under the
existing timing rules and bound the writer, checks and review by the remaining
approved time. Preserve the verified planning correction count under the
original Managed Compose planning policy even though runtime corrections are
zero. Allow no additional planning corrections on the continuation. Unknown
spending, reserved time without a disposition, an exhausted continuation slot,
or no remaining active time blocks dispatch. Close only with a known outcome,
reconciled cumulative consumption and verified boundary disposition. Record
both the closed attempt and its evidence even when the repair is rejected.

## Review, collect and update the draft

1. Run the original required checks in order at `C1`. A failed check or
   infrastructure failure stops the continuation. Preserve the exact failure
   evidence and use the current Managed Compose outcome and cleanup behavior.
   A failed check grants no correction turn.
2. Require complete new focused reviews, at the exact validated `C1`, with no
   findings for ordinary collection through this MVP. If new reviews are
   incomplete, unverifiable, or still report findings, preserve the candidate,
   review outcome and prior findings and stop delivery. The original findings
   path confers no acceptance or publication of this continued candidate.
3. After confirmed removal and ordinary private collection into the new job's
   own delivery store, inspect the exact `C0..C1` commits and delta and the
   combined outgoing `B..C1` history for scope, exposure and check weakening.
   Require direct evidence that the assigned finding was addressed. A blank
   finding list or green checks alone cannot discharge an original finding.
   Record a private disposition against the original report and exact `C1` for
   each finding addressed. Keep original review records intact and all other
   baseline findings open. An independently remaining substantive blocker
   prevents the update.
4. Reverify original authority and scope before any publication-side probe or
   reconciliation. Reuse the existing private publication journal alongside
   the original handoff. Under the original job-directory lock, do fresh
   pre-effect reads, confirm no outstanding publication effect and durably
   record one push intent binding the original approval and destination, draft
   identity and expected state, `B/S/C0/C1`, both jobs and evidence, the exact
   old and new topic OIDs and the preserved spec locator. Require Git and
   GitHub agreement that the same draft and topic are still at `C0` and the
   base at `B`. Use the approved endpoint and transport, no implicit pushes,
   tags, submodules, redirects or alternate destination.
5. Push only the explicit `C1:<topic-ref>` with the exact old-value lease
   `--force-with-lease=<topic-ref>:<C0>`, after proving strict fast-forward.
   Immediately re-read exact refs and the same PR identity, draft state, same
   repository base/topic and head `C1`. Confirm the approved spec is still
   tracked at `C1` and its immutable locator at `S` still identifies the
   approved blob. Record verified disposition and evidence in the same journal
   before releasing the lock. The Git lease protects concurrent topic writes.
   Draft state and base can change independently of the topic write. A
   mismatched or ambiguous response, lease rejection or pre/post observation
   blocks further effects. Preserve the evidence and report the precise
   blocker. No rollback, overwrite, retry or replacement PR.

The in-place update is the topic push. Preserve the PR title and body, including
human edits and the historical findings at `C0`. Keep the new dispositions in
the private handoff. The spec stays present at the new head, and readiness,
review requests, merging and spec deletion are outside this continuation.
Keep the packaged Lead guidance aligned with this branch of delivery,
reservation and recovery. Document the bounded invocation, original/new
evidence, exact authority checks and blocker handling without changing CI or
validation repair instructions for other cases.

## Verification

The implementation for this feature uses the verified personal version 2
`compose-v2` runner, one local Linux amd64 Managed Compose job service,
`implementation: true`, `implementation_reviews: true`,
`implementation_review_resolution: false` and `corrections_per_category: 0`.
Seal the required checks in this exact order. The runner's receipts must tie
success to the collected feature candidate `C`.

| Required check | Literal `argv` | `failure_exits` | Coverage |
| --- | --- | --- | --- |
| `offline-go` | `["/usr/local/bin/wranglr-go-check", "probe"]` | `[]` | Offline Go operation |
| `status-collection` | `["/usr/local/bin/wranglr-go-check", "status-collection"]` | `[]` | Existing status and collection coverage |

These checks do not establish continuation or draft-update behavior. Record
separately named focused Lead validation at the collected feature candidate
`C` with the execution environment, backend, full OID, selected cases and
results. Run project code within the agreed environment. Report an unavailable
required route as a verification blocker.

For both disposable draft fixtures, use existing test seams or a test-only
adapter to supply the local Git endpoint and simulated PR observations.
Exercise the production authority, identity, old-head lease and observation
checks against those fixture inputs. The fixture does not expand accepted
production endpoints or transports or relax any delivery checks.

- **Scripted continuation and drift controls.** Add and run
  `go test ./... -count=1 -run '^TestManagedComposeReviewedContinuation'` at `C`
  in the approved Linux amd64 Go validation environment. Use scripted owner
  responses and a controlled disposable draft fixture with local bare Git and
  PR observations. Exercise the actual fast-forward lease with a competing
  write between the final read and the push. Assert changed candidates, missing
  or changed spec, lost or mismatched authority/destination, wrong PR or head,
  uncertain original cleanup or reviews, unknown/exhausted allowance, replay,
  and ambiguous effects are refused at the appropriate boundary. Verify that
  complete reviews without any candidate-bound finding do not start a job.
  Verify a failed check, incomplete reviews or remaining findings at `C1`
  prevent a push. Exercise a post-push PR state change and verify that the
  journal retains the observation and fences further effects.
  Assert no new launch, probe or write wherever its prerequisite fails, and
  preserve competing changes and original evidence. Scripted review outputs
  and Docker/native stand-ins establish host contract and failure handling.
- **Linked and validation regressions.** Run
  `go test ./... -count=1 -run '^(TestLinkedFollowUpHandoffAndCollection|TestManagedComposePlanAndDispatchLimits|TestImplementationValidationAndExactRootRepair|TestManagedComposeRealHostPipeline|TestManagedComposeReviewPipelineFixture|TestJobCollectForDraft|TestJobCollectForDraftRejectsLocalSealWithIntent|TestLeadPublicationRecoveryTranscript)$'`
  at `C` in the same approved environment. Despite its name,
  `TestManagedComposeRealHostPipeline` uses a Docker fixture. Retain existing
  linked repair, ordinary Managed Compose admission and validation failure,
  existing draft collection, and publication replay behavior.
- **Disposable Managed Compose walkthrough.** At `C`, use the approved real
  Docker/Compose and native model setup for a disposable controlled project.
  Include a clear, deliberate in-scope behavior defect that the original
  required checks miss, so a native focused reviewer can discover and report
  a genuine source- or requirement-anchored finding. Capture the original
  exact checks, complete reports, finding digest, removed sandbox and
  confirmed draft at `C0`. Use simulated owner approval only for the fixture,
  and a local controlled draft endpoint and PR view to exercise the delivery
  contract without contacting GitHub. Record the Lead's explicit continued
  assignment, fresh writer start at `C0`, complete check and real native
  reviewer evidence at `C1`, new sandbox removal, and the update of the same
  fixture draft through its leased ref with no second approval or PR create.
  Keep the real Docker and native reviewer evidence distinct from the
  simulated owner and PR service. No actual GitHub fixture is authorized by
  this spec.

## Acceptance

- The prior sandbox is removed and the original seal, delivery store, three
  verified review reports, genuine open finding and check/cleanup evidence
  remain independently verifiable. The Lead's explicit decision and the new
  handoff show why this exact finding fits the original spec and authority.
- A fresh writer begins at `C0` with the approved spec still tracked, produces
  a strictly extending `C1`, passes the same ordered checks and completes
  fresh finding-free review at `C1`. The Lead verifies the finding's repair.
  The original budget is carried forward, zero validation corrections stay
  zero, and the one continuation slot is consumed exactly once.
- The same existing draft moves from `C0` to `C1` with the spec still present
  under its original grant. It stays open and draft with its original
  repository, base/topic and PR identity and its existing text. No second PR
  or routine owner approval occurs. Preserve evidence of the exact lease and
  pre/post draft observations in the private handoff.
- The negative controls demonstrate fail-closed behavior for wrong candidate
  or head, lost authority and uncertain evidence or cleanup. A concurrent
  topic update is preserved and a recorded uncertain effect cannot be replayed.
