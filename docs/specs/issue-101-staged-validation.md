# Staged validation for reviewed delivery

**Planning phase** — Issue #101, one PR against `main`.

There is no predecessor phase. The topic is
`fix/issue-101-staged-validation`.

Run the configured focused checks during implementation and repair. Defer
the configured final suite until a reviewed candidate is selected for an
initial push or an ordinary continuation push. A failed final suite blocks
delivery. An eligible validation correction must pass focused checks, receive
fresh focused reviews, and pass the final suite at the corrected revision.

## Check selection and admission

Add an optional ordered `final_checks` array of check names to the planning
brief and sealed handoff. Keep `required_checks` as the ordered collection
list. A staged plan selects at least one name in each list. Both lists select
exact distinct registered names and are disjoint. Reject unknown names,
duplicates, empty or malformed selections, and unsupported staged plans
before execution. An absent `final_checks` field keeps the current behavior,
including `required_checks: []`. Preserve legacy wire shapes, digests and
replay rules. Missing stage evidence in a staged record is a blocker.

Support the opt-in in Managed Compose v2 implementation with focused reviews
enabled, review resolution disabled and the existing Managed Compose correction
limits. A staged draft uses the existing managed draft routes. Reject a staged
plan that requests a publication route without an enforced final gate. A staged
local-only plan may collect privately with focused evidence and confers no
publication authority.

Use the same cookbook check registry for both lists. Resolve the names to
literal argv and explicit `failure_exits` in list order. Show the two ordered
mappings in the existing plan review and bind them to the seal and
frozen cookbook identity. Verify the binding when preparing, sealing,
dispatching and replaying, including in linked candidates. Changes to either
list, order, mapping, cookbook inputs or selected runner trigger the existing
drift checks. Changing a registered check mapping or stage assignment in the
sealed plan, including the check names or order, requires a fresh prepared
and reviewed job with its own seal. A continuation inherits both lists and
their mappings.

The implementation contract specifies the behavior tests must prove.
Ordinary changes to individual tests or to which tests a registered command
selects require no fresh job, reseal or owner decision. The existing
candidate, scope and review gates still apply. Within the approved scope,
the implementer can add a failing regression, fix the behavior, rename the
test and run useful supplemental tests in the writer sandbox. Read-only
reviewers can request coverage or inspect evidence. They do not execute
candidate code. Keep Go and project-specific selection rules in the Wranglr
adapter.

## Candidate lifecycle

- Implementation, review repair and validation repair run the collection list
  before focused review. Collection receipts and review manifests attest to the
  checks they actually ran. Private collection, triage, and intermediate
  continuation inspection can use complete focused evidence. Staged status and
  delivery summaries distinguish a focused pass from a pending, failed or
  passed final stage.
- Gate `job open-managed-draft` for every initial push under a staged plan,
  including documentation-only changes and ordinary, nonblocking-triaged
  and accepted pre-draft candidates. Gate both
  existing `job update-reviewed-draft` paths, including the accepted tip of a
  multi-round continuation. For ordinary candidates, run the final list only
  once the candidate satisfies the existing route's review, scope, findings,
  collection and exposure requirements. For private pre-draft repair, run it
  during the terminal inspection sequence below and verify its receipt again
  at delivery. Intermediate candidates sent for another review repair do not
  run it. Apply the gate to the exact OID the effect will push and require its
  receipt at the shared publication-intent boundary. Draft creation after a
  confirmed push uses that same evidence. An effect that updates only the draft
  body, read-only status and recovery observations do not trigger tests.
- Automatic continuation keeps its existing selection, progress, scope and
  cumulative accounting rules. Run the gate only for a terminal candidate
  selected for delivery. A failed final stage does not consume another
  review round or authorize another draft update. A corrected candidate
  requires a new exact inspection of its predecessor, cumulative and
  outgoing changes and the existing collection and acceptance checks before
  any update. Preserve the published head until a candidate passes all of
  those gates.
- The existing repaired-draft finalization may fast-forward to the verified
  direct child whose only tree change is deletion of the approved spec.
  For a staged plan, authenticate the previously published parent, its final
  pass and the exact deletion-only cleanup candidate using the existing
  finalization evidence. Reuse the parent's pass only if the sealed
  validation plan and verified evidence establish that all relevant inputs
  are unchanged, including any spec or history dependencies explicitly
  supplied as validation inputs. If cleanup changes an input or equivalence
  is uncertain, require a passing final-stage run at the actual cleanup OID
  in the existing offline boundary before any cleanup push. Hold delivery
  if that exact gated cleanup cannot be validated. This exception applies
  only to the verified deletion-only cleanup. Every initial push and every
  ordinary continuation push under a staged plan require a final pass at the
  exact reviewed OID. Preserve legacy
  finalization behavior and the existing appendix and GitHub checks,
  including final-head CI at the actual cleanup head.

### Private pre-draft repair and terminal inspection

Follow the command sequence in the shipped Lead delivery instructions
(`plugins/wranglr/skills/wranglr-lead/references/delivery.md`).
Preserve the original pre-draft grant, the one private linked writer,
Lead triage, the first-attempt and finding-free terminal guards, patch and
scope checks, cumulative accounting and confirmed removal. Preserve the
route's existing qualification and literal required mappings, including
their order for an unstaged plan. For staged selection authenticate the
union against the original plan and frozen registry, retaining the existing
required mappings and allowing expressly sealed additional focused checks.
Check counts, ordered receipts, stream inventories and missing-artifact
detection for collection use the focused list.

1. `wranglr job repair-before-draft ORIGINAL_JOB < decision.json` enters
   `repairBeforeDraft`, which calls `preparePrivateContinuation` and
   `runPrivateRepair`. The latter seals the private child, runs ordinary
   implementation under the existing claim, then calls `closeContinuation`.
   Require the child to finish focused collection and all three focused
   reviews and to have confirmed removal before any terminal acceptance
   attempt. Its initial closure through `closeContinuationWithInspection`,
   `closeLocalContinuation` and `localClosure` pins terminal evidence and
   candidate artifacts. This call and status do not run the final stage.
2. The Lead inspects the exact bundle and outgoing changes using the existing
   triage, patch, fix and downstream inspection fields. Submit them with
   `wranglr job close-reviewed-continuation CHILD_JOB --inspect < inspection.json`.
   The command routes through `closeContinuationWithInspection` to
   `closeLocalContinuation`. For a proposed staged `accept`, replay from
   `localClosure` and verify the original binding, exact terminal, bundle,
   complete focused receipts, completed independent reviews, removal, all
   inspection guards and the planning-time charge. Stop dispositions do not
   dispatch the checker. Require authentic focused receipts for any additional
   acceptance requirement naming a focused check. An additional requirement
   naming a sealed final check can remain pending. The Lead lists the name
   without supplying a pass claim. Reject unsupported requirements and
   conflicting or forged claims under the existing inspection rules.
3. Pin an immutable pending-inspection record under the original repair
   reservation before dispatch. Derive the identity from a versioned,
   canonical encoding of the record. Bind the original and child
   handoffs, repair claim, pinned closure and candidate evidence, predecessor
   and terminal OIDs, verified bundle, focused collection and reviews, and a
   digest of the entire validated inspection including patch and net digests,
   fix and gate evidence, downstream requirements and usage. Bind it also to
   the frozen validation inputs and ordered final mappings. An exact replay
   may use an already verified result for that identity. A changed inspection
   cannot replace the pending one. Use the pending identity and authenticated
   imported candidate to claim and run the final stage. The checker admission
   path verifies these inputs without requiring a recorded acceptance or
   installed delivery store. Dispatch only after reserving remaining active
   time. Give the checker its budgeted deadline separately from the short
   closure and remote metadata deadlines.
4. Verify the passing final evidence, including cleanup and any deferred
   additional checks by name, revision and their actual stage receipt. Recheck
   the pending inputs and charge before recording a durable acceptance
   binding the pending-inspection identity and the final receipt. A proposed
   `accept` on input is only a terminal selection. Preserve the existing
   inspection stop and reconciliation behavior. Use the existing lock and
   journal discipline to fence concurrent close, collect, stop and publish
   attempts. Failed, absent, stale or uncertain final evidence leaves
   acceptance, delivery collection eligibility and publication unchanged.
   Preserve attempts and elapsed usage for recovery. If interruption leaves
   a complete passing receipt before acceptance, allow the same inspection
   command to finish the join after verifying the saved result and every
   pending input. A repeated command
   cannot rerun a failed or disputed check, replace the child or turn a stop
   into acceptance. This route carries no validation writer grant.
5. Only after verified acceptance, run `wranglr job collect ORIGINAL_JOB`.
   `collectJob` and `collectLockedJob` select the private repair through
   `preDraftPending` and `replayPrivateRepair`/`verifyPrivateRepair`.
   Require replay of the joined acceptance, then install the verified
   candidate and bind the collection receipt to that reservation. Keep the
   existing refusal of direct delivery collection of the private child and
   the alternate original collection guards. After the existing payload
   inspection, `wranglr job open-managed-draft ORIGINAL_JOB < draft.json`
   replays the same repair and installed collection, verifies the exact
   payload, and requires the same passing final evidence at the push intent.
   Keep the existing push/create journal, remote checks and delivery grant.

## Running and recording the final stage

Replay the sealed inputs, reviewed terminal evidence and exact imported
candidate before dispatch. Collection normally removes the writer boundary.
Seed a disposable Managed Compose checker from the verified candidate
bundle and pinned history using the frozen settings. Reuse the existing
isolated checkout, check runner, receipt verification, artifact limits and
cleanup rules. Require a clean full-history checkout, pinned inputs before
and after execution, supervisor-owned streams, and the existing checker
restrictions on network, credentials and privileges. The check-only
operation has no writer or reviewer authority and takes its commands from
the sealed list. Keep it in the existing versioned recipe boundary.

Record a distinct final-stage intent and result. Bind them to the sealed
handoff, exact candidate and bundle, verified reviews and selected collection
or pending inspection, frozen validation inputs, and ordered check definitions.
Verify each receipt's revision, command, execution status, stream identities
and input checks. A pass requires all final entries to exit zero. It is
reusable only with the entire binding intact and cleanup confirmed. A pass
for the same tree at a different OID, a focused pass, or a report of successful
execution cannot substitute. Reopen and verify the exact local selection
and evidence immediately before recording the push intent. Continue to use
the existing remote preconditions, expected-head leases and observations.
After a check or repair, refresh those preconditions before any effect.

Charge the final stage and any repair against the existing remaining active
time, including time carried by a continuation. Reserve and settle before
further work can spend the budget. The check deadline comes from that
reservation. The short metadata and remote-operation timeout continues
to bound those operations separately, so it cannot truncate an otherwise
budgeted full suite. Refuse exhausted or uncertain reservations.

## Validation failure and recovery

A complete, verified normal exit in the selected check's `failure_exits`
is a deterministic check failure. Record the specific failure, revision and
diagnostics. Apply the existing one-time Managed Compose validation-repair
authority to that failure only when the original seal and this job's
assignment already cover it, the failed candidate is its first writer
candidate, the permit is unspent, the route permits its use and the budget
remains. A focused-stage repair and a final-stage repair spend the same
permit. A reviewed automatic continuation may use the permit only if it
already inherited it under the existing policy. No permit is added to a
legacy route, a pre-draft repair or a check-only/revalidation job. Preserve
the existing continuation admission limits. Where a staged automatic round
already carries the grant, closure may account for its one proven validation
correction within that same round. Require that proof explicitly in the
staged replay path and preserve the legacy zero-correction checks.

The ordinary validation-repair admission currently assumes a failure before
review in a live boundary. Add a stage-specific admission case to the same
bounded repair path. Authenticate the completed focused collection, prior
reviews, final failure and clean removal, and bind the repair to the exact
failed candidate bundle. Establish the fresh managed repair boundary from
those verified bytes. Record the spent permit and launch intent before
dispatch and independently verify the claim at the runner. Keep the original
execution and cleanup evidence immutable. Record the final stage and any
successor under the same sealed job with distinct artifact and launch
identities. Use the existing fresh writer,
diagnostic restrictions, descendant and spec-preservation checks, and
cumulative ledger. A scope blocker, unchanged candidate or regression of
the assigned work stops delivery.

Run focused collection and every configured focused review again on the
correction. Old reviews and prior inspection bind the failed OID. Preserve
them as history, link the new collection and inspection as its successor,
and select only the successor once a repair claim exists. Recompute route
dispositions and outgoing payload evidence at the corrected head. A prior
nonblocking disposition cannot be carried to a corrected head. Where the
existing findings route requires a first attempt, require a finding-free
correction for delivery. Run the final list again on that reviewed head.
A second failure or an ineligible failure leaves delivery blocked. A repair
never pushes the original request or automatically publishes a different OID.

Infrastructure failure, unclassified exit, signal, timeout, changed input,
incomplete evidence, uncertain launch or unconfirmed cleanup cannot grant
repair or publication. Persist the stop or unresolved intent and preserve
the evidence. Status and stop/recovery reconcile the recorded work without
automatically repeating a disputed check, launching a second writer or
replaying a push or create. Retain the existing publication journal semantics
for a failed or uncertain effect and verify staged evidence when replaying
history. If an exact effect can be confirmed by observation under existing
rules, carry forward its evidence, including for spec cleanup. Stop on
contradictions or missing evidence.

Implement the change through plan preparation, review and seal, the managed
implementation and check dispatch and their evidence replay, collection and
continuation selection, and the publication journal. Keep the recipe
interface and CLI route changes limited to the staged plan and its check and
repair operations. Use the existing approval and inspection steps.

The current Compose collector invokes checks against its owned job state.
Its validation-repair admission requires live original claims and rejects an
existing cleanup record. The current close helper also records the
inspection disposition directly after verification. Those interfaces cannot
perform the post-removal, pre-acceptance sequence as shipped. The staged
checker and repair admission, durable pending inspection and separate deadline
are required implementation work. If a supported boundary cannot re-seed the
verified candidate, verify cleanup or retain the exact approval bindings,
hold that staged route.

## Wranglr cookbook example

Update the tracked Managed Compose cookbook example
(`compose_assets/cookbook.md`) and corresponding planning and delivery
guidance. For future jobs using a release that supports staged validation,
keep `setup_check = "offline-go"`, the current fast checks and the final
entry. Register one reusable focused checker.

```toml
[[checks]]
name = "check-cli-focused"
argv = ["./scripts/check-cli-offline", "--focused"]
failure_exits = [1]

[[checks]]
name = "check-cli"
argv = ["./scripts/check-cli-offline"]
failure_exits = [1]
```

The no-argument invocation retains the current offline recipe, including
`go test -timeout 20m ./...`. Use the same offline preflight and scratch
setup for focused mode. Adopting this registry is prospective. Validate
the implementation of this change with the existing cookbook.

### Setup and upgrade

Use `wranglr setup` and select **Set up a Docker sandbox** for a fresh
personal Managed Compose kit. On a supported
existing kit, ordinary `wranglr setup` can upgrade the launcher when its
release differs and preserves the exact saved `compose.toml`. Use
`wranglr setup --interactive` to change the registry on an existing kit.
The shipped setup path in `setup.go`, `setup_upgrade.go` and
`compose_setup.go` uses the active setup attempt and its bound launcher.
Under that attempt, use
`wranglr setup-compose ATTEMPT stage SETTINGS` or
`wranglr setup-compose ATTEMPT restage SETTINGS` with the proposed registry.
Show the exact preview and settings diff, literal checks, image and runtime
pins, proof revision, proof scope and backup on upgrade. The existing
**Install and verify** decision covers installing the reviewed preview and
proving it through cleanup. Restaging or changing scope requires fresh
approval. Follow the existing login, boundary and exposure review.

Use `wranglr setup-compose ATTEMPT install --owner-confirmed PREVIEW_ID REVISION REVIEW_TOKEN`
for a fresh kit or the same invocation with `upgrade` for an intact verified
occupied destination. Then run
`wranglr setup-proof ATTEMPT personal --owner-confirmed PREVIEW_ID REVISION`.
After successful proof and cleanup, type `/exit` in interactive setup to
save verification, then run `wranglr doctor`. This one-time registry preview
and setup approval is separate from running the registered checks as part of
an authorized job. Require a proof revision containing
the supported adapter and preserve the existing named preflight probe.
On an interrupted upgrade or uncertain cleanup, follow the existing setup
reconciliation rules. For older jobs preserve replay wherever the existing
rules allow authenticated frozen inputs. A job that still requires matching
live setup remains subject to the existing drift refusal. Never substitute
the new kit or reinterpret a saved single-list job as staged.

### Authenticated comparison revision

The approved bundle is imported at the verified execution start. A linked
job starts at the predecessor authenticated by its continuation reservation
and history replay. Candidate collection exports a delta bundle based on
that start. The guest stages each check separately by bundling the full
candidate history into an independent repository and setting its only
branch to the exact candidate. That checkout retains the ancestor objects,
but its synthetic check branch does not identify the execution start. An
automatic round can also carry an earlier cumulative baseline for review.

For staged collection only, the check supervisor sets
`WRANGLR_CHECK_BASE_OID` in its existing fixed process environment to the
full, authenticated execution-start OID from the verified job binding.
Setup proof, legacy checks and final-stage checks keep their existing
process environment.
For the initial job this is the sealed spec commit. For a linked review or
pre-draft repair, including each automatic continuation round, it is that
child's verified predecessor. For a validation correction, use the same
execution start as the failed attempt in that job or round so that new and
changed tests from its first attempt still participate if retained. Verify
the failed candidate and its ancestry separately through the existing repair
claim. Use the same rules when establishing the fresh validation-repair
boundary after a final failure.

Before check execution verify the comparison commit is present and is an
ancestor of the exact candidate in the imported history. Recheck the
checkout and its authenticated inputs using existing input verification.
Replay derives the same comparison from the bound job, continuation or
repair evidence. Missing, inconsistent or incomplete authenticated history
blocks the staged collection check. Pass only this revision context to the
process. The command mapping and the existing stage receipt and stream
transport remain the authority for recorded execution.

### Focused selection in the offline adapter

Run `./scripts/check-cli-offline --focused` from the clean candidate root.
Use the comparison OID and verified `HEAD` to inspect the committed
tree delta with local Git, using NUL-delimited paths and disabling rename
detection, external diffs and text conversion. For the Wranglr root Go
package, include changed surviving `*_test.go` files and the surviving
same-stem `*_test.go` sibling of each changed root non-test `.go` file.
A renamed file is treated as removal and addition. Deduplicate and sort the
paths, and use Go's package metadata for the pinned build environment to
keep only files that participate in the root test build, including external
test package files. The rule is intentionally limited to this project's
root package and same-stem relationship.

Select eligible top-level tests in those files from parsed Go declarations
and the test binary's registered test listing. When the resulting selection
is empty, use the root CLI smoke tests in `main_test.go` as the explicit
fallback. This covers documentation-only changes and changes without a
same-stem test. The fallback runs within the existing check deadline.
Require a nonempty selection and fail if the fallback has no eligible tests
or if a selected name cannot be matched unambiguously to a registered test.

Build the test binary offline in scratch and run it fresh with an anchored,
escaped selection and the existing test timeout. Capture the binary's
termination status and Go test events, including completion of the selected
top-level tests. Emit one candidate-derived report in the existing check
streams with the candidate and comparison OIDs, selection mode (changed files
or fallback), selected paths and names, and actual test run and result
events. Require a completed
passing result for every selected top-level test for exit 0. An empty or
skipped run cannot pass. Use exit 1 for a verified test failure
with complete failure evidence and normal test-process termination. Use exit
2 for invalid or ambiguous selection, missing history, build or preflight
failure, skipped selections or incomplete execution evidence. Treat signals,
timeouts and uncertain execution as unclassified. Preserve failure output
within the existing artifact limits.

The supervisor binds both streams to the actual registered check receipt
with the candidate OID, literal argv and process result. The human-readable
test events describe what ran on that candidate. Review uses the verified
receipt and its streams. Run supplemental tests, including those suggested
by review, in the writer sandbox under existing writer authority. Label
those runs as supplemental and identify their candidate and command. Their
results do not satisfy any registered check or staged gate.

### Planning a staged job

Merge these fields into the normal JSON planning brief.

```json
{
  "required_checks": ["offline-go", "status-collection", "plugin-check", "check-cli-focused"],
  "final_checks": ["check-cli"]
}
```

Run `wranglr plan prepare < brief.json`. After the planner is quiescent,
run `wranglr plan review JOB_ID` on the returned job. Review the spec and
the binding for the frozen cookbook and both ordered lists with their literal
argv and failure exits. After approval, run
`wranglr plan seal JOB_ID < approval.json` with the returned binding verbatim,
the approval reference and known consumption. Future jobs may use the same
two lists for different work. The registered focused command evaluates each
candidate against that job or round's authenticated comparison revision.

## Acceptance and validation

Use disposable Git repos and the existing mock recipe, checker and remote
seams. Exercise normal admission, execution, collection and publication
entrypoints. Exercise the initial push through `openManagedDraft`, the
reviewed one-off update through `publishContinuation`, and the accepted
multi-round update through `publishContinuationRound`. Use `finalizeDraft`
to authenticate the previously published parent and exact deletion-only
cleanup candidate under the staged cleanup rules. Use real evidence replay,
candidate and intent verification, and journals. Replace external operations
at the process boundary and record commands, candidate OIDs and effect order.
Use explicit synchronization or deterministic injected outcomes. Fixtures
must not depend on sleeps, wall-clock thresholds, Docker, credentials or a
real remote.

1. Drive two intermediate candidates through collection and review repair
   and a third to a delivery choice. Record the exact focused commands on
   each and zero final calls on the first two. On the selected one prove all
   final commands pass in order before the actual push seam. Cover initial
   and later draft effects. Include a documentation-only initial candidate
   and verify that it cannot push without a final pass at its exact OID.
   Assert that private collection does not push or claim final validation.
2. Fail the final stage with a classified result and assert no push or
   create. With an eligible grant, verify one repair from that exact head,
   new focused receipts and reviews, fresh collection and inspection, and a
   fresh final pass before the corrected OID can push. Cover a spent or
   absent grant and an unclassified or uncertain result. Inject incomplete
   evidence and publication-effect uncertainty and assert recovery does not
   repeat the effect.
3. Accept reusable evidence only for the identical binding. Change the OID,
   including through a test-only change, the authenticated comparison,
   sealed check order or mapping, or a receipt or stream and assert stale
   evidence cannot authorize delivery. For cleanup, verify reuse
   with authenticated parent evidence and unchanged validation inputs.
   Exercise changed spec or history inputs and uncertain equivalence,
   requiring a pass at the actual cleanup OID or holding delivery. Reject an
   extra changed path or missing authenticated parent evidence.
4. Replay an existing single-list plan and sealed record, including one
   with an empty list. Verify unchanged collection order, phase timing,
   outcomes, and legacy record decoding. Prepare, review and seal the
   staged cookbook example through normal planning entrypoints. Under one
   sealed plan, run the fixed focused argv on at least two candidates with
   different changed test coverage. Require a newly added regression to
   execute and genuinely fail on one candidate. Correct the behavior and
   rename the regression in the successor, with another changed test or
   same-stem selection that distinguishes the candidates. Verify the
   actual run and result events from executing the adapter against the
   disposable candidates for the differing tests,
   including the corrected regression, in the streams verified by each
   candidate receipt. Prove the correction can reuse the existing eligible
   repair authority and plan without resealing. Exercise the comparison
   revision through guest import for an initial candidate, linked repair and
   validation correction, including a round whose review baseline differs
   from its writer start. Refuse missing or substituted comparison history.
   Exercise a successful CLI smoke fallback when no changed tests are
   eligible and a no-empty-pass guard when the fallback supplies no tests
   or yields only skips or incomplete results. Verify the selected terminal
   candidate still uses the registered final argv and exit mapping and that
   the no-argument adapter invokes the existing suite.
5. Through the actual job CLI routes, drive `repair-before-draft`,
   `close-reviewed-continuation --inspect`, `collect` and
   `open-managed-draft` with a simulated external checker and simulated
   remote at their boundaries. Verify no final invocation during the repair
   or initial closure or on an inspection stop. At checker dispatch assert
   complete verified focused receipts and reviews, the exact pinned pending
   inspection and no accepted inspection or delivery collection. Assert a
   passing result joins that identity into acceptance, original collection
   and then push/create in order without a second final run. Verify a named
   final acceptance requirement is satisfied by that receipt. For the
   failed-final case, start with `repair-before-draft`, fail the checker
   during `close-reviewed-continuation --inspect`, then explicitly invoke
   `collect` and `open-managed-draft` for the original job and assert both
   refuse. The failed check may record a bound stop or failure. Assert that
   acceptance, the collection pin, the installed delivery store and the
   publication journal remain unchanged, with zero push or draft creation.
   Apply the same refusal assertions to an absent result and stale or
   altered receipt or inspection binding. Verify there is no alternate
   collection or draft route and no validation writer under this grant.

Validate this PR with the existing cookbook and full suite, using ordinary
test discovery for the new regressions. The disposable tests establish the
local gate and effect ordering before first publication.
GitHub-side evidence is established separately at the exact published head
under the existing delivery procedure.
