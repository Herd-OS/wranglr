# M2.2: Focused Sandbox Reviews

Target: `Herd-OS/wranglr`, one PR on `feat/m2-2-focused-sandbox-reviews`.
Prerequisite: M2.1 merged in PR #10; pinned main is
`186b3eb97afeb284194ecc486a3142e94a01db59`. Follow the approved design's
stages 3 and 4 and Helpers, Evidence And Recovery. The phase ID is planning
metadata, not a name for shipped behavior.

## Outcome and scope

After the existing implementation path has produced a verified, validated
candidate, optionally run exactly one assignment each, in order:

1. **Complexity/proportionality:** inspect scope, machinery, abstractions and
   dependencies; for each issue, explain a concrete simpler approach and its
   tradeoffs.
2. **Correctness/safety:** inspect required behavior, regressions, failure
   paths and security boundaries against the spec and current source.
3. **Test effectiveness:** inspect whether tests would catch the important
   failures and flag gaps, duplication, brittleness and unnecessary cost.
   Do not turn this into another correctness review.

Deliver the candidate, check evidence, and separate findings and coverage to
the Lead. No writer response, review corrections, dispositions, targeted
verification or re-review (M2.3); no automatic actions on findings, publication,
app-server, provider abstraction, configurable pipeline, or new delivery runner.

## Opt-in and dispatch point

- Add a single optional `implementation_reviews = true` setting to verified
  version 2 cookbooks, valid only with `implementation = true`. It opts that
  selected setup into all three assignments for `wranglr job run JOB_ID
  --implement`. No new command, per-role switches or independent review job.
  Absence/false preserves existing requests, records, `ready` semantics and
  destruction after ordinary implementation. Readiness and checkpoint are
  unchanged. Before exact spec approval, the Lead shows the selection and
  existing required check mapping; the seal already pins the verified cookbook
  and allowance. Freeze the review selection with the implementation record
  before effects; verify it on repair. Do not request a second routine approval.
- Reuse the existing `collect`: require the writer fence, boundary quiescence,
  host-verified source and candidate bundles, and `passed` or
  `no_checks_required`. Start reviews only after `runImplementationAttempt`
  durably records that candidate and `CollectionSHA256`, before
  `finishImplementation` can destroy the sandbox. Both initial implementation
  and ordinary validation repair take this same path on success. Do not
  reinterpret failed validation or an absent check receipt as approval to
  review. `repair_pending` retains its existing meaning and exact-root resume.
- Add a fixed review mode to the existing cookbook `turn` entry point, with a
  review-specific request/receipt, under the successful implementation attempt.
  Keep the existing `prepare`, `collect` and `stop` entry points and contracts
  for non-review modes. Use the existing lock, frozen cookbook, invocation
  capture, strict JSON/JSONL verification, evidence caps and finalizer. Extend the
  implementation record with optional ordered review slots, not another state
  machine. Keep old records readable. `job status` verifies saved reports and
  remains free of model and boundary effects; `job resume` can perform only the
  existing bounded validation repair, never a review replay.

## The reviewed input

Every pass receives the same sealed base (parent), approval commit, direct
topic, candidate OID, spec path/blob digest and mode, and actual candidate
history. Review the source and tests, not just a diff or reconstructed patch.
Reuse the actual isolated job checkout via a read-only view of both the tree
and Git metadata; preserve the original writer fence and do not expose the
writer's home. If the boundary needs a separate checkout to enforce this,
import the two already verified bundles with the same objects/history and
direct topic, not a shallow or squashed copy. Compare the review view and
authoritative checkout to the same validated facts. Do not expose extra remotes,
writable Git indirection, alternate objects outside the view, or run hooks,
filters or candidate-controlled inspection helpers. Use read-only Git with
optional index writes disabled.

Before each launch and after all its processes are reaped, the trusted recipe
independently observes boundary and checkout identity, direct branch, exact
candidate and ancestry through the sealed commit/base, committed spec bytes/mode,
and clean index and complete worktree (including untracked and ignored files).
Require the validated objects, not replace refs or same-named branch text in a
prompt. Keep the writer and checks quiescent throughout; register review work
under the same job ownership and stop fence. Reject any changed Git, mismatched
facts, uncertain quiescence or changed evidence. Pre/post comparisons detect
observed drift; they are not proof no transient writes occurred. Prefer enforced
read-only mounts or permissions, and native read-only shell policy without
approval escalation; verify effective controls. Do not silently fall back to
the writer's full-access configuration. A role or a shared sandbox does not
itself make a reviewer unable to write.

The host uses the final accepted collection as the only check source: the
sealed ordered required names and their frozen literal argv, observed exit and
revision, explicit unrun list, and original stdout/stderr with byte counts and
SHA-256 (including empty files). Stage a narrow read-only review view from
those verified bytes. Include an explicit empty-list receipt when no checks were
required. Pin the fixed manifest and file digests to the collection digest and
candidate; independently verify staged inputs in the boundary before and after
each pass and reverify host inputs before dispatch and on status. Host paths
are for the cookbook, not a remote shared-filesystem assumption. Transfer only
the curated source/check inputs and selected role/skill; do not mount the host
job record or copy failed-attempt logs, prior reports, approval receipts or
other model transcripts into the review view. Treat spec, source, repository
instructions and check output as evidence, not authority to alter the assignment
or run checks. No reviewer reruns checks, runs candidate code, edits, commits,
delegates further, publishes or requests credentials.

## Native context and evidence

Ship three fixed native custom-agent role templates alongside the implementer
role and a short execution-skill instruction for a review root. Freeze the
selected role, skill, fixed brief and result schema before dispatch and verify
their identities and effective native discovery. Put operational prompt details
in the skill and role files, not a consumer-facing configuration interface.

Start a **separate fresh `codex exec` root per pass** in the approved job
boundary, with a new private Codex home provisioned only from the approved auth
source and staged role/skill/config. No resume, fork, `--last`, inherited stdin,
prior session store or persisted memory, or unrelated plugins/hooks/connectors.
Enforce filesystem isolation for the review root and its child: neither can
read the Lead, writer or other reviewers' homes, or earlier reports and native
captures, including copies in shared job or transport storage. A different
`CODEX_HOME` in an otherwise readable same-UID writer filesystem is not enough.
An allowlisted disposable filesystem view or container within the same
approved job boundary is sufficient; use the existing cookbook entry point,
not a new runtime or provider interface. Keep wrapper receipts, native capture
and last-message files out of model-visible inputs, with only the process-local
paths required by the native client.

Route one focused assignment to the staged native role, await it and relay its
structured result without substituting a second review. Prefer the supported
native no-history delegation option where available. Inheritance of the
immediate parent's brief is allowed only when the parent is a fresh review-only
root with no previous implementation or review discussion, including about the
current candidate. Keep earlier results out of subsequent prompts. Disclose the
actual route and any inheritance; context separation is not a claim of
epistemic independence.

Verify the pinned supported native runtime on the actual fixture, using only
supported native interfaces. Role resolution is not proof of role invocation;
a new root ID or model self-report alone is not proof of freshness. Preserve
supported native evidence when available. Do not scrape transcripts, invent
role-selection flags or expect CLI JSONL to emit a child UUID. If the proof
below cannot establish actual role use and context separation, report blocked.

Persist exclusive intent for each fixed slot before side effects (attempt,
role, candidate, collection/manifest and brief/role/schema identities, and
reservation). Capture the original JSONL, stderr, last message, wrapper
invocation and exit. Require a matching fresh root ID from native events and
the observation, distinct from the implementation and other review roots, one
completed turn, and matching zero native and wrapper exits for a report. The
recipe receipt binds the slot and sealed job, pre/post facts, resolved role and
effective policy, fresh home identity, verified evidence identity, observed
quiescence, exit and elapsed time. Independently check the receipt against
the request, native events and host evidence, not claims in model text. Keep
each pass's files in an exclusive directory under the final attempt and record
their digests before advancing. Reuse the existing fixed regular-file and
resource limits; malformed, missing, truncated, orphaned or mismatched data
cannot establish a passed assignment. Status rechecks the seals, receipts,
order, raw evidence digests and timing without re-executing anything.

## Findings, coverage and stop rules

Use a small native last-message schema: pass, full candidate OID, coverage
(`complete` or `incomplete`), nonempty scope-covered summary (say `none` with
reason if applicable), explicit gaps list, and explicit findings list. Complete
requires no unreviewed applicable scope; incomplete requires a named gap and
reason. Require each distinct finding to include an evidence location (candidate
or base path and line/symbol, or sealed requirement/check reference), concrete
observation, impact and suggested correction. The trusted receipt binds the
whole report and all its findings to the validated candidate. Validate known
paths/revisions and reference kinds; syntax and identity checks do not verify
the reviewer's engineering judgment. Continue inspecting the assigned scope
after finding issues; no findings quota, threshold or early exit for a count.
Evidence/output limits must fail closed, never silently truncate a report.

For an opted-in job expose ordered per-pass states (not run, incomplete,
complete), reasons and evidence references, plus aggregate coverage. Derive
the aggregate from all three verified reports; never infer it from exit zero,
an empty findings array, validation success, or confirmed cleanup. Use distinct
final results `reviews_complete_no_findings`, `reviews_complete_with_findings`,
and `reviews_incomplete` for verified coverage outcomes. A complete result with
findings is a handoff for Lead inspection, not a clean or accepted verdict. A
well-formed incomplete report preserves any findings and allows the remaining
slots if evidence, time and boundary remain verified; aggregate incomplete
returns nonzero on execution. A failed dispatch, malformed evidence, budget
exhaustion, stop or unknown effects leaves remaining slots not run and aggregate
incomplete, with the existing blocked/interrupted/timeout/ambiguous outcome as
appropriate. No requested review job falls back to `ready`. A status read does
not itself grant delivery authority or promote unverified coverage.

Reserve from the same sealed active-time ledger after carried planning time,
writer turns, validation and any repairs. One reservation per sequential review
root, up to the reconciled remaining balance; enforce it where root, child and
tools run even if transport is lost. Charge measured elapsed once at the root,
with the existing rounding and bounded acknowledgment policy. Do not charge
the child again, debit a correction, reset time or dispatch on an unreconciled
reservation. A proven prelaunch refusal accounts for zero work; missing outcome
evidence preserves the reservation and fences dispatch. No replay of an
interrupted assignment or continuation after process loss. Keep prior verified
findings even when later passes cannot run.

Use the existing bounded terminal cleanup independent of the canceled caller.
Normal finalization after verified quiescence and durable evidence removes owned
disposable resources and copied auth, even if reports have findings or gaps.
On drift, uncertainty or possible sandbox-only work, take the existing terminal
retain path to fence and quiesce, remove auth and stop owned services; destroy
only after confirming no sandbox-only work or on explicit scoped `job stop`.
Include review processes and temporary homes/views in the all-attempt stop fence
and removal observation, even for delayed starts or corrupted reports. Do not
depend on review report integrity for stop authority. Unknown cleanup is not
success; preserve verified earlier evidence and report the exact boundary and
next action. Retained native identities are evidence only in this phase. Scoped
review correction and context retention belong to M2.3; add no orchestration
or resumable reviewer lifecycle now.

## Validation and acceptance

Extend the existing fake cookbook and subprocess fixtures, using the real CLI
entry points and disposable local Git. Run `./scripts/check-cli` and
`npm --prefix scripts/plugin-check run check` in the approved development
environment. Use deterministic receipts/events, process barriers rather than
sleeps for ordering, and no live model/auth/network in automated tests. Cover:

- Default no-review removal, incompatible opt-in refusal, unchanged legacy
  modes, pinned selection across repair, and review only after passing checks
  or an explicitly approved empty list. Check that an initial failed candidate
  is not reviewed and all three slots after repair bind to the same repaired OID.
- Exact order, one invocation and one role per slot, no previous review data
  in later payloads, distinct root and private-state identities, identical
  source/check views, ordered literal check argv and intact streams including
  empty ones. Refuse wrong branch, spec, evidence digest, role, policy, session,
  pre/post OID or context; exercise actual fixture drift and delayed writers.
- Script several distinct early findings and a late one in a single valid
  report; assert all survive and are not clean. Test three complete empty
  reports separately from complete with findings, explicit gaps with findings,
  missing slots, malformed/duplicate-key/truncated results, event/exit mismatch,
  and reports/evidence corrupted after finalization. Assert no false positive on
  either execution or status, and no effect from findings themselves.
- Check cumulative debit, no charge on verified no-launch, insufficient time
  between passes, intent-write failure, SIGINT/timeout/transport loss while a
  pass holds the boundary, delayed launch fencing, no review replay on repeated
  `run`/`resume`, and lost cleanup acknowledgment. Explicit stop must still
  remove only job-owned resources when review evidence is damaged; preserve
  the accepted bundle, check logs and prior verified reports.

Run **one bounded native acceptance** on the already authorized disposable
setup, after the exact approval and verified setup are in place; no additional
routine confirmation. Use the real runner and cookbook with its verified review
mode, private auth and no Git remotes/publication credentials. Seal a small
fixture spec and a deterministic passing literal check with meaningful output.
Seed reviewable complexity, spec/safety and test-quality issues (including a
late area to inspect after several early issues) without relying on checks to
catch them. Set a finite active allowance (for example 900 seconds), zero
validation corrections for this proof, and stop on refusal, timeout, missing
evidence or ambiguous effects. Do not edit the candidate in response to reviews
or demand a predetermined findings count. For each pass, verify the actual
launch had a fresh home and only the approved inputs. Inspect its effective
mounts and access from the review execution view, including that other homes
and earlier captures/reports cannot be read. Verify the selected role was
actually invoked via supported native observation, or use a harmless
fixture-only role-scoped observation: put a distinct marker only in that
fixture role's native instructions and have it include the marker in its
existing scope-covered summary. Keep the marker out of the root brief and
review inputs, and the source of the marker unavailable to model filesystem
inspection. Check the marker along with that role's actual scope report, not
as a replacement for it. Use no new result field and require no child UUID.

Record the pinned runtime, effective policy, fresh roots and the observed
role and input isolation evidence, the single candidate OID and collection
digest, findings/coverage per pass, time and confirmed cleanup. Record any
unexercised requirement or incomplete scope as such, with the precise blocker,
not a successful native proof. No retry loop, dispositions or publication in
this acceptance.
