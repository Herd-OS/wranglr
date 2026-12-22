# Spec review menu (#84)

## Owner review

Use the same numbered menu for initial and revised implementation spec reviews
in the packaged Lead skill. After the planner quiesces, run `wranglr plan review`
and Lead-review the returned copy for scope, feasibility, validation and
publishability. Show a short summary of the behavior and what the checks prove,
plus a clickable, owner-accessible link to the exact returned snapshot. Require
current, accessible review links before approval. In packaged examples, show
substitutable link markup in fenced Markdown or inline code, following the
existing examples. Render real links in the live prompt without shipping a dummy
spec or changing the package validator.

1. Start implementation and open a draft PR
2. Start implementation without pushing
3. Request changes to the spec
4. Cancel

Offer draft only when the exact route is both prepared and reviewed. Otherwise
omit it and number the remaining choices 1–3. For draft, name the exact host,
owner, repository and base branch. Use the existing reviewed-effects disclosure
for the scoped topic push, single draft, authorized updates and any applicable
repair or stop-summary limits. Spec-only sealing keeps its existing flow.

## Selection and authority

Accept a number from the current menu or a clear supported plain-language
selection for one action on that review. A bare yes, silence, an ambiguous or
conflicting reply, or a reply bound to a stale review selects no action. Ask
only for the unresolved selection on the current menu when clarification is
needed. A request for changes uses the existing planner revision flow and
its limits, then requires a fresh exact review and menu. Cancel closes the
proposal and quiesces the planner while retaining the review copies privately.
Both choices leave the proposal unsealed and start no implementation.

Keep the exact prompt, actual reply, reviewed copy, scope, validation plan,
effects and applicable destination in the existing private Lead decision
evidence. Seal only against the returned exact binding and decision reference.
For local approval, omit the draft approval fields. Verify that a local seal
grants no publication authority even if the prepared job carries draft intent.

In `plan_draft.go`, keep `exactDraftSelection` a bounded exact match shared by
`plan_seal.go` and `verifyDraftDecisionEvidence`, which is also used by the
publication gate. Keep the current draft menu number `1` and both existing
`Run the job and open a draft PR` forms, including the exact repository match
for the destination-qualified form. Add the exact full label
`Start implementation and open a draft PR` and the single exact short phrase
`Open a draft PR`. Apply these menu selections only to the current exact
reviewed menu offering the prepared draft route. Pass the original reply
unchanged as `draft_owner_response` and bind it to the exact spec, reviewed
destination and effects through the existing seal and downstream verification
using the exact draft review digest. If a clear draft reply falls outside the
seal's accepted inputs, explain the limited verified
inputs and ask for the unresolved choice using the current menu. The Lead
prompt does not require a fixed phrase or turn a custom or qualified reply into
a standard grant.

Preserve seal verification, draft intent and decision evidence, legacy approvals
and publication gates. This change uses the existing paths for decisions,
revisions and approvals. A second approval store, new decision or amendment
lifecycle, separate prompt CLI and general language parser are out of scope.
Implementation method, working spec and linked history changes belong in
follow-up #91.

## Regression acceptance

Extend the shipped planning examples and existing Lead draft fixtures in
`lead_draft_test.go` and `plan_draft_test.go`. Exercise initial and revised
reviews with exact accessible links and menu order, with and without an
eligible draft. Cover a current number and a supported plain-language reply
for each implementation choice, preserving the original reply in private
evidence. Exercise `Open a draft PR` through the real seal and downstream
verification and assert that both preserve the original reply. Verify refusal
of bare yes, stale or ambiguous replies, silence, conflicting selections,
absent or unreviewed draft intent, and a mismatched destination. Verify
request-changes returns to the planner for a fresh review and cancel closes
the proposal. Neither seals or dispatches implementation. Verify that a
local-only seal blocks publication before remote probes, pushes or draft
creation.

Use small deterministic fixtures for snapshot bytes, binding, seal and
publication assertions. Label simulated owner turns as such where selection,
revision and closure are Lead instruction behavior. These cases exercise the
shipped instructions and existing workflow boundaries. The seal and verifier
tests establish which draft replies can carry authority.

## Local execution and handoff

Use verified Managed Compose v2 on local Linux amd64, with implementation and
three focused reviews enabled, resolution disabled, four hours and zero generic
corrections. Run the unchanged cookbook checks in order: `offline-go`,
`status-collection`, `plugin-check`, `check-cli`. One validation repair may
diagnose the first verified deterministic required-check failure and make a
minimal in-scope edit only if this change caused it. After an edit, rerun all
four checks within the original budget. Require all four checks and three
focused reviews on the exact accepted candidate. This allowance covers no
further review repair or external effect.

This proposal's execution is for local handoff to Main Lead. Its approval menu
omits draft because no draft intent is prepared. After approval, prepare clean
outgoing history that retains only this narrowed, approved spec in history.
Pin its link to the last commit containing it and make the final commit solely
the spec deletion. Keep broader specs and correction records out of every
outgoing commit. If outgoing implementation differs from the verified
candidate, rerun all four checks and bind three focused reviews to the outgoing
candidate. Hand off the final branch to Main Lead for separately authorized
publication.
