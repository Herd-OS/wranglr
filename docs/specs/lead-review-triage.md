# Lead review triage and bounded repair

Use the owner's written brief for this standalone Wranglr change. Start from
`05ad3a2751f7823ff911d917ea51136e745c99af` on `main` and use
`fix/lead-review-triage`. The proposed draft targets `Herd-OS/wranglr` on
`github.com`, subject to the exact spec and delivery decision. The earlier
candidate, job resources and evidence are off limits.

## Initial reviews and Lead triage

Keep independent initial correctness, complexity and test-effectiveness
passes thorough across their full applicable scope. Reviewers report
observations, impact and evidence at the exact revision. The Lead verifies
each observation against source, a requirement or a check. Group duplicate
symptoms by the underlying behavior, keeping the full evidence for each
entry. Give each distinct behavior a stable identity and an evidence-backed
disposition: blocker, deferred or dismissed. Scope or redesign blockers and
unresolved uncertainty prevent automatic dispatch and go to the owner.

Use priority as guidance. Treat credible, reachable high-impact faults as P1.
A P2 blocks only when the verified material effect or unmet approved
requirement warrants it. A P3 observation is a private nonblocking note and
cannot start another repair. If the evidence justifies a different priority,
record why using the actual impact, reachability and scope. Keep the
review-report evidence schema and exact receipt semantics. A priority label
alone never grants repair or delivery.

## Follow-up and stopping

The host Lead owns the review and repair loop for both Managed Compose
automatic continuation and any standalone sandboxed review fallback
already authorized by the owner. Put the shared rules in the packaged Lead
skill and its delivery guidance, where the Lead chooses and dispatches a
review. The standalone fallback is a Lead-orchestrated assignment within
its already approved sandbox and handoff. Current main has no dedicated CLI
entry point for that fallback. Use the existing native reviewer roles with
explicit bounded briefs and existing private evidence. Keep eligibility,
permissions and owner authorization as they are. A readiness turn or skill
invocation grants no fallback authority.

On either route, bind each follow-up to the exact predecessor and
candidate, the approved requirements and the bounded assignment. Recheck the
changed behavior, affected checks and likely regressions, including earlier
fixes that the changes can affect. Preserve the original review coverage and
keep the passes independent in their roles. Give each follow-up reviewer
only relevant previously verified dispositions and their reasons as quoted
data, without other reviewers' current findings or the full history of
private notes. Reuse the existing brief and assignment data and bind that
context to the sealed job and round evidence where applicable. Preserve the
exact prompt and hashes when replaying older requests. Unchanged deferred
and dismissed concerns stay closed. A change in
the relevant behavior or genuinely new evidence that invalidates the earlier
decision can reopen the same concern, with the reason and exact evidence.
A changed revision or report wording alone does not reopen it. Incomplete
coverage of the applicable follow-up scope still blocks.

Reuse the existing round journal where present, private Lead decisions, fix
evidence, candidate verification and limits. The Lead verifies one
cumulative attempt count and active-time spend for the same repair work,
including across an authorized switch to standalone sandboxed review. Record
the remaining allowance before dispatch and resume the prior review scope
and findings history on the replacement route. Carry the exact verified first
full-review baseline and its coverage as well. When that baseline applies,
the first fallback review is targeted even in a fresh isolated reviewer
process. An incomplete or unbound baseline cannot establish full coverage.
Route switches and fresh native sessions give no new attempt or time
allowance. For each spent attempt, record whether it materially resolved an
assigned blocker, with direct before-and-after evidence of the behavior.
Require material blocker resolution before another automatic round. A changed
tree, churn, a passing check alone, review silence or a repeated report
without new evidence cannot establish progress. Stop on no progress, a
repeated state or reintroduced behavior, exhausted attempt or active-time
limits, uncertain evidence, or a needed scope or redesign decision. Stop if
spend or outstanding effects cannot be reconciled. Preserve existing route
fences and owner approvals. Leave the prior verified candidates and evidence
available on stop, including the
best verified candidate and why it was retained. Explain the remaining
decision privately.

## Acceptance and public output

Keep the existing deterministic validation, coverage, scope, exposure,
check-preservation, cleanup, collection and draft fast-forward gates. Apply
triage when deciding whether another automatic attempt is justified. If a
round reports only deferred or dismissed concerns and the existing
finding-free gate prevents collection or final delivery, stop automatically
and preserve the verified candidate privately. Record the distinction in
private Lead chat between an outstanding verified blocker and an existing
delivery gate that cannot pass with nonblocking notes. Keep the raw outcome
and exact evidence in either case. Never waive a verified blocker or
incomplete validation.

Keep the existing initial draft procedure, renderer and publication
authority. Before any draft creation, update, stop summary or public
comment, verify that the exact public payload contains only information
the existing grant allows. Deferred, dismissed and other optional review
notes and their reasons go only to the owner in a short private Lead chat
summary. If the installed CLI requires rendering every verified report
entry and would disclose any of those notes, keep the candidate local and
explain the blocked effect privately. Apply the same privacy check to a
body update that would repeat optional notes. Preserve already recorded
effects and evidence for exact replay.

Keep this change within the existing Lead policies, targeted reviewer
briefs, repair stopping checks and disposable fixtures. Extending
finding-bearing collection, receipts and draft fast-forward to accept
exactly bound nonblocking findings, or changing the renderer to accept
private and public dispositions requires a separately reviewed follow-up
proposal. Initial-publication
redesign, removal of fallback authorization, generic scoring, scheduling and
unrelated refactors are out of scope.

## Validation

Use the verified Wranglr 0.2.20 Managed Compose v2 cookbook with one local
Linux amd64 job service, implementation and focused reviews enabled, review
resolution disabled and zero runtime corrections. Docker enforces read-only
checkout and Git for native setup proof and ordinary readiness. Native tools
can reach destinations allowed by the approved job network. Preserve the
cookbook's ordered required checks and literal argv.

1. `offline-go` runs `["/usr/local/bin/wranglr-go-check","probe"]` with
   `failure_exits: []`. It checks offline Go dependency loading.
2. `status-collection` runs
   `["/usr/local/bin/wranglr-go-check","status-collection"]` with
   `failure_exits: []`. It exercises job status and collection.

Those checks alone do not exercise triage and stopping. Extend existing
disposable fixtures in `TestManagedDraftReviewRepairRounds` and add focused
coverage in `TestLeadReviewTriage`, reusing those fixtures where useful. Run
both tests without skips as a separate Lead check on the exact privately
collected candidate before the first push of this PR. Repeat the check at
each affected changed candidate revision under the existing rules. Use the
exact candidate's Git archive in a fresh offline disposable container
from the same pinned image,
`sha256:1beb427b7a139ca4f21ec9339653447addabed7b0d77625152d29dca7ff001f9`,
with no credentials, no network or pulls, Go 1.27.4 and the offline module
seed at `/opt/wranglr/module-seed`. Run
`go test -count=1 -run '^(TestManagedDraftReviewRepairRounds|TestLeadReviewTriage)$' ./...`.
Record the candidate, command, output and exit status separately from runner
receipts. Use simulated owner decisions in fixtures and no external effects.

The fixtures must show that an optional P3 or an unchanged deferred concern
does not trigger a new round or enter public output, new evidence can reopen
the concern without losing its identity, and a nonblocking-only result stays
private when the existing collection or publication gates cannot pass. Also
prove that verified blockers, incomplete checks or coverage and stale
disposition evidence still block where applicable, and that recurrence,
repetition or nonprogress stops within the existing budget without routing
around previous spend. Verify
independent initial review scope and targeted review context. In
`TestLeadReviewTriage`, add a simulated standalone fallback trace in the
existing Lead fixture style that switches after the initial full passes and
at least one spent attempt. Assert that the Lead contract carries the exact
verified full-review baseline, uses targeted follow-up next, keeps both
round and active-time consumption, and stops within the existing allowance
while retaining the verified candidate. The
trace checks the shipped instructions and expected orchestration, without
claiming to exercise a live human or model-led fallback. Keep existing
revision-bound final-head CI verification for any delivered draft.
