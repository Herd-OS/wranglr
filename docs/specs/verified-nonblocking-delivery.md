# Verified nonblocking delivery

Issue #62 covers initial ordinary collection and first Managed Compose draft
publication. An initial candidate can pass all required checks and complete
all applicable independent reviews while still carrying findings the Lead
has verified and deferred or dismissed. Admit that exact candidate to
ordinary private collection. If the existing seal separately authorizes the
first draft, allow the existing Managed Compose command to publish it with
no generated unresolved-findings section.

Implement from the pinned `main` revision in the approved handoff. There is
no prerequisite issue. Post-repair delivery is a separate follow-up,
including one-off and automatic reviewed continuations and private repair.
Later PR-body edits and stop-summary replay are outside this change.
Validation repair (#61), draft lifecycle redesign (#63 and #64), manual
terminal recovery (#68), and Lead wording (#69) are also outside scope.

## Verify the initial candidate

- Require one eligible initial personal Managed Compose implementation with
  the existing attempt, zero managed runtime correction, review configuration,
  and platform restrictions. Verify the sealed job, selected attempt, full
  candidate commit, exact collection bundle and topic, and confirmed boundary
  removal with the existing evidence checks.
- Verify the ordered checks and receipts at the selected candidate under
  the exact sealed list and the normal validation rules. Require a verified,
  complete report from each required independent pass (complexity,
  correctness and tests) over its full applicable initial scope. Verify
  report integrity and candidate identity even for passes with zero
  findings. Summaries alone are insufficient.
- Use the existing Lead triage rules where applicable. The Lead verifies and
  classifies behavior from the approved requirement, source or check evidence
  and records the reason privately. Each record binds the sealed job,
  selected attempt and full candidate to the exact reports for all passes.
  Match every finding entry by pass, report identity, zero-based index and
  exact location. Preserve each entry precisely once, including when
  multiple reports describe the same behavior. Reviewer output alone
  supplies no disposition or authority.
- Require every finding to have a verified `deferred` or `dismissed`
  disposition. Refuse missing, extra, duplicate, stale or altered entries,
  missing reports or check receipts, incomplete coverage, failed checks,
  unconfirmed cleanup, unsupported or uncertain dispositions, and verified
  blockers. A priority label, private rationale alone, or a manually
  claimed approval status cannot establish eligibility.

## Ordinary private collection

In `job.go` and `job_collect.go`, let the Lead provide the private triage
evidence to the ordinary `wranglr job collect JOB_ID` route. Document how to
provide that evidence through the CLI. Reuse existing triage fields and
evidence verifiers where they fit. Add only the private input and durable
receipt binding needed to replay collection eligibility at first draft
publication. Bind the decision to the verified terminal evidence, exact
candidate and installed delivery store. Perform the existing verifications
and the new eligibility check before installing the store or receipt. Keep
the raw `reviews_complete_with_findings` outcome and reports intact. Keep
triage, rationale, and the new receipt in private job or collection evidence.

Preserve the existing ordinary finding-free and verified-resolution
behavior. Keep explicit `--owner-acceptance` bound to the exact local-only
import, and keep the separate preauthorized `--for-draft` route for eligible
unresolved findings. The new evidence cannot upgrade an owner-accepted
receipt or authorize a different collection mode. Collection itself remains
private.

## First authorized Managed Compose draft

At `wranglr job open-managed-draft JOB_ID` in `publication.go`, verify the
existing sealed grant for initial push and draft creation. Verify the exact
job, candidate, store and ordinary nonblocking collection evidence through
the existing collection verifier in `continuation_publication.go`. Limit
recognition of the new finding-bearing ordinary receipt to this initial
draft path. Preserve the receipt expectations of other callers and the
existing handling of historical requests and journal entries.

Before any publication-side observation, verify the local evidence, grant
and approved destination and refs. Refuse local candidate, receipt or
destination mismatches and absent, stale or inadequate authority without
remote Git, GitHub or credential probes. Keep the existing live base, topic
and PR checks, exact lease, initial push and creation journal, and checks
against the approved appendix. If authorized observation reveals drift or
conflicting remote state, stop before any write. The nonblocking decision
conveys no push or draft authority on its own.

The managed initial draft renderer currently expects a public
`open_findings` summary for every raw finding on the unresolved-draft path.
Keep that contract for existing callers. For a verified nonblocking
ordinary receipt, require no public finding summaries and render no
unresolved-findings section. Preserve the approved spec permalink and
scope and exposure inspection of the exact outgoing history. Before
submitting the request, the Lead inspects the exact title and body,
including free-form summary text, and the history and appendix exposed by
the draft. Keep deferred and dismissed findings, private rationale and
review evidence out of every public part of the new initial draft effect.
Refuse unexpected public finding input or a payload that fails inspection
before remote observation.

Update the ordinary collection and first Managed Compose draft instructions
in `plugins/wranglr/skills/wranglr-lead/references/delivery.md`. Explain when
to use the new private evidence, the raw finding-bearing outcome, the exact
checks before first publication, and the requirement to keep optional and
private information out of the public payload.

## Validation and acceptance

Use the verified v2 `compose-v2` runner in Managed Compose with one local
Linux amd64 job service, implementation and focused reviews enabled, review
resolution disabled, and zero managed runtime corrections. Run the
cookbook's `required_checks` in this order with the literal argv and
`failure_exits`.

| Check | argv | `failure_exits` |
| --- | --- | --- |
| `offline-go` | `['/usr/local/bin/wranglr-go-check','probe']` | `[]` |
| `status-collection` | `['/usr/local/bin/wranglr-go-check','status-collection']` | `[]` |
| `plugin-check` | `['/usr/local/bin/wranglr-plugin-check']` | `[1]` |
| `check-cli` | `['./scripts/check-cli-offline']` | `[1]` |

The first two checks run the offline Go probe and the focused status and
collection regression. The plugin check validates the package. The CLI
check includes the scripted fixture suite. Use temporary Git repositories
and a simulated remote with observable calls and captured public requests.
This coverage uses no live GitHub, PR CI or publication credentials.

1. Exercise ordinary collection and the first Managed Compose draft entry
   point on a checked initial candidate with complete reports and verified
   deferred and dismissed findings. Include a duplicate concern reported
   by separate passes. Verify the raw outcome and reports remain intact,
   the private receipt binds the collected candidate, and an authorized
   draft uses the exact candidate and approved appendix without a generated
   unresolved-findings section, private note, or rationale.
2. Through the same gates, refuse missing or stale check or report evidence,
   incomplete coverage or triage, invalid dispositions, blockers and
   unconfirmed cleanup. Verify refused collection installs no store. Refuse
   publication when the private receipt is missing or mismatched, the
   candidate or approved destination differs, authority is absent, or the
   request contains unexpected public findings. Assert zero remote probes
   and writes for local publication failures. Verify authorized observation
   of remote drift results in no write.
3. Use existing coverage, adding targeted regressions where needed, for
   finding-free collection and first draft, verified resolution, explicit
   owner-accepted local-only import, and the existing preauthorized
   unresolved-draft collection and renderer contract.

If #61 lands first, revalidate the actual final-candidate receipt used by
these gates. Check shared attempt execution and replay
(`job_implementation.go` and `job_implementation_history.go`), validation
and recovery receipt verification, `checkFindingsCollectionEligibility` in
`job_owner_acceptance.go`, `checkContinuationTerminal` in
`plan_continuation.go`, and the initial `implementation-1/collect` binding
in `verifyContinuationCollection`. Preserve the current initial attempt
restrictions and topic bindings. Any widening to additional attempts or
changes to validation repair, retry, or branch handling belong to the
validation-repair integration.
