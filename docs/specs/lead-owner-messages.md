# Lead owner messages

Phase `issue-57` is one small Wranglr PR with no predecessor, based on the owner
brief and Herd-OS/wranglr #57. Mention #57 in the eventual authorized PR description
as a repo-specific follow-up.

## Scope and behavior

Update the Lead skill in `plugins/wranglr/skills/wranglr-lead/` and its planning,
delivery and recovery guidance and examples. Start with the owner's action or
decision when one is required. Otherwise start with the status. Use short
sentences and familiar terms to tell readers what happened, why it matters
and what happens next. The message should be
easy to scan for readers including those who use English as a second language or
have ADHD.

Ask one question per decision turn. Label each choice with its effect and the exact
short reply to send. State what waits for approval. End every blocked, completed
and routine status with the owner's concrete next step or the literal
**No action needed**. If the owner can leave the work with the Lead, say what the
Lead will do or what must change before work resumes. For a forced stop, state what
finished, what is held, whether a push or draft write was never attempted, confirmed
or may have occurred, and whether cleanup was confirmed or is unknown. Report local
checks, review coverage and PR CI separately.

Link the exact owner-accessible spec review copy and candidate- or operation-bound
evidence. Summarize material findings, risks and coverage gaps. Keep full IDs,
digests, logs, receipt internals, host paths, exact responses and approval bindings
in private evidence. Block approval when the exact material is unavailable. Preserve
renewed review and approval on byte changes, the tracked spec commit before
implementation and the exact appendix permalink in any authorized PR. Keep private
evidence out of tracked specs, public history and payloads. Limit changes to
guidance, templates and focused fixtures. Exclude a TUI, parser, approval redesign,
CLI behavior changes and GitHub Issues integration.

## Decisions and effects

- With reviewed draft intent, offer **Draft PR** (reply `1`, run the job, push and
  open a draft), **Local only** (reply `2`, run the job without pushing) and
  **Cancel** (reply `3`, end the proposal without sealing or dispatch) in that
  order. Preserve the seal's supported standard draft replies
  `Run the job and open a draft PR` and
  `Run the job and open a draft PR (in HOST/OWNER/REPO)`. Bind the actual
  unrestricted reply privately to the exact review and seal. A bare yes, silence,
  ambiguity, stale or unbound replies and cancellation authorize no seal, dispatch
  or publication. Restricted or custom replies cannot use the ordinary Managed
  Compose draft path. Local approval stays local. Without reviewed draft intent,
  offer only the applicable local decision with an exact short reply. Spec-only
  approval stops at the local seal.
- Name the draft destination and base in the approval prompt. Explain the scoped
  topic push, draft creation, covered ordinary branch and description updates,
  and when safe substantive findings can appear in the draft. With reviewed policy
  v2, disclose up to three total private in-scope automatic repair attempts, one final fast-forward
  of the same draft and one body-only update on an eligible safe stop. For older
  reviews state only their original effects and limits. Readiness, review requests,
  merging, expanded repair and extra permissions are outside the draft choice.
- For local collection with unresolved findings, keep the decision short. Link an
  owner-accessible immutable review of the exact candidate, with every finding's
  pass, location, observation, impact and relevant suggestion, and the evidence
  for the full candidate identity, validation, verified review digests and
  confirmed removal. Block the decision if that review is inaccessible. Preserve
  `I accept` as a direct reply about that candidate. It grants local import with
  findings still open. Preserve existing recovery bindings, including exact PR
  adoption where applicable. A reply cannot settle an uncertain effect or
  reopen a terminal job.
- Use the existing `wranglr plan prepare --managed-local-review-repair` path for a
  single bounded repair. The original local Managed Compose job must have been
  prepared without draft intent or publication authority. A local selection on a
  reviewed draft preparation stays local but retains draft intent and is ineligible
  for this repair. Require passing checks at the exact candidate, complete focused
  reviews with findings, confirmed removal, resolved Lead triage, an unused slot and
  known remaining time. Link the exact spec and bounded private repair review. Seal
  with a distinct owner decision bound to that review and carried usage. The repair
  stays private, uses the original ordered checks and retains zero runtime
  corrections. Ordinary private collection requires verified closure, accepted
  inspection and the existing finding-free, check and cleanup gates. Preserve
  evidence and spent claims on a stop.

### Completed local delivery

A local-only seal grants local work and delivery. Wranglr 0.2.24's built-in
[delivery](../../plugins/wranglr/skills/wranglr-lead/references/delivery.md#verify-publication-authority)
and [recovery](../../plugins/wranglr/skills/wranglr-lead/references/recovery.md#publication-record)
procedures require matching sealed authority for publication and its probes.
The local seal cannot be upgraded in chat. It establishes no standalone
publication route or authority for a direct push.

Offer `Request a draft` only if the project already has a verified, available
standalone procedure that can publish this exact verified candidate under
independent authorization. The request starts a separate review and grants no
effects. Keep the implementation unchanged. Fresh implementation is outside this
handoff of the verified work. Obtain separate explicit publication authority
binding the exact unchanged candidate and outbound tip, scope, intended effects,
repository, transport and endpoint, and full base and topic refs.

Apply the existing report and coverage gates, inspect the full outgoing history
and exact public payload for publishability, and resolve the exact spec link
against the approved bytes. Require revision-bound validation for the exact
outbound tip. If normal finalization changes the tip, require the applicable
checks at that exact tip. Verify authority before publication probes and apply
the existing preflight and recovery controls before remote effects. Preserve
uncertain effects for reconciliation without replay. When the standalone route
cannot be verified, preserve the candidate, name the actual unmet prerequisite
and end with the concrete owner action or **No action needed**.

## Example owner messages

Illustrative links stand in for the exact reviewed copy and bound evidence.

### Ordinary draft approval with reviewed policy v2

> **How should I deliver the search filter fix?**
>
> 1. **Draft PR** — Reply `1`. Run the job, push to `github.example.invalid/team/project`
>    and open one draft against `main`. Includes ordinary branch and PR description
>    updates, up to 3 private in-scope automatic repair attempts, one final
>    fast-forward, and a body-only summary on an eligible safe stop.
> 2. **Local only** — Reply `2`. Run the job locally without pushing.
> 3. **Cancel** — Reply `3`. End the proposal without sealing or running the job.
>
> The checks verify that clearing the search also clears the filter.
>
> [Exact spec](reviewed-search-spec.md) · [Reviewed effects and limits](draft-review.md)

The effects link points to the owner-accessible details for this exact review,
including when safe findings can appear in the draft. Retain the exact spec,
destination, effects, policy and actual reply together in the private binding.
Adapt the visible count and covered effects to the policy actually reviewed.

### Bounded local repair

> **Choose whether to fix one issue locally.** The checks passed and the job was
> cleaned up. Review found that clearing the search leaves the old filter active.
> One repair would fix that behavior and rerun the checks. Would you like one local
> repair?
>
> - **Repair locally** — reply `Approve one local repair`. Run the reviewed repair.
>   No push or draft PR.
> - **Stop here** — reply `Cancel`. Keep the evidence and start no repair.
>
> [Exact spec](reviewed-spec.md) ·
> [Candidate and bounded repair review](local-repair-review.md)

### Forced stop

> **Waiting for the push check.** I confirmed job cleanup before the push. The
> connection dropped during the push, so the branch may already be on GitHub.
> Draft creation never started.
>
> [Evidence for this stop](delivery-stop.md)
>
> I’ll verify the remote branch against the recorded push before taking any
> further delivery step. No action needed.

### Local delivery with a verified standalone procedure

> **Local changes are ready.** The checks passed, review found no open issues, and
> cleanup was confirmed. Nothing was pushed, and PR CI was not observed. This
> project has a separate draft review for these changes. Publication needs its own
> approval.
>
> [Local delivery and checks](local-delivery.md) · [Exact spec](approved-spec.md)
>
> To start that review, reply `Request a draft`.

### Local delivery with no verified standalone procedure

> **Local changes are ready.** The changes are in the private delivery repository.
> Local checks passed, review found no open issues, and cleanup was confirmed.
> Nothing was pushed, and PR CI was not observed. The seal grants local delivery
> only, and there is no verified standalone publication procedure for this candidate.
>
> [Local delivery and checks](local-delivery.md) · [Exact spec](approved-spec.md)
>
> No action needed.

## Validation and acceptance

The runner executes the required cookbook checks on the exact candidate before
collection, in the order below, inside the verified offline cookbook environment.
At collection, the Lead verifies that the evidence matches the candidate and the
required checks. Keep the verified literal argv in the private review binding.

| Check | Coverage | `failure_exits` |
| --- | --- | --- |
| `offline-go` | Offline Go probe | `[]` |
| `status-collection` | Focused job status and collection. Doctor is outside this check. | `[]` |
| `check-cli` via `./scripts/check-cli-offline` | Formatting, vet, full Go workflow tests, build and CLI smoke | `[1]` |

Prefer focused updates in existing Lead tests such as `lead_draft_test.go`,
`lead_delivery_test.go` and `lead_recovery_test.go`, and the existing delivery
transcript fixture. Reuse the local repair checks in `continuation_local_test.go`.
Use clearly simulated owner responses and disposable fixtures. Test the shipped
ordinary draft approval example itself. Assert that one question comes first, the
exact `1`, `2` and `3` replies appear in order, and the destination, base, push,
single draft, applicable repair count, ordinary updates and eligible stop summary
are visible. Check the exact-spec and reviewed-effects links and exercise their
binding to the exact review and reply in the disposable workflow. Assert the seal,
dispatch and publication effects or their absence for draft approval, local
approval, cancellation and missing or stale authority. Cover a forced stop with
an uncertain push or cleanup and verify held effects stay held. Avoid broad prose
snapshots. Use neither live publication nor actual owner approvals in tests.

Lead will manually read the shipped examples at the exact candidate. Confirm that
the first line states the decision or status, replies match their effects, and the
links identify the exact material. Check that every status ends with the exact
next action or **No action needed** and still communicates material limits and
unknowns. Fixtures establish workflow constraints. Manual review establishes
readability.
