# Lead routing for implementation spec review

Resolve #127 in one independent PR against the pinned `origin/main` base in
the agreed repository. Include a closing reference to #127. Update
`plugins/wranglr/skills/wranglr-lead/SKILL.md` to point to one explicit routing
table in its linked `references/planning.md`. Key the table by the owner's
requested outcome and reviewed draft availability, account for local
eligibility, and point to the three existing prompt forms and their review-copy
source.

## Owner decisions

| Requested outcome and eligibility | First decision |
| --- | --- |
| Ordinary or approval-gated issue work with a prepared, reviewed and verified draft route | Offer, in order, **Start implementation and open a draft PR**, **Start implementation without pushing**, **Request changes to the spec**, and **Cancel**, subject to the existing prerequisites for each action. |
| Either implementation intent with draft delivery unavailable and local implementation eligible | Explain the specific draft blocker. Offer the local implementation, changes and cancel choices, renumbered in that order. |
| Either implementation intent with local eligibility blocked | Explain the specific blocker and withhold any implementation choice whose prerequisites fail. Keep changes and cancellation available as applicable. |
| Explicit request to save or seal only, including when draft intent was prepared | Ask one direct yes/no question about saving. Approval authorizes only the existing local seal. |

“Work on this issue” requests implementation. “Show me the implementation
spec before you start” and “Don't start until I approve the spec” gate that
work on exact spec approval. Both implementation intents go straight to
their applicable review without a save-only question or approval step. Apply
the same routing on revisions.

Complete the existing review and publishability checks first. In every
decision turn, summarize the proposed behavior and what validation will prove.
Render a clickable, owner-accessible Markdown link to the immutable `copy`
returned by that turn's `wranglr plan review`. Use the new returned copy after
a revision. Block approval if a required link is missing, stale or
inaccessible. For draft delivery, name the verified destination and base and
retain the existing effects and limits disclosure.

Bind the decision to the current reviewed copy and perform only the selected
action under the existing response rules. A bare yes cannot select an
implementation action. Changes and cancellation authorize no seal or dispatch.
Preserve drift checks, exact approval binding, publication authority, the
timing of publication probes, and approval before implementation or any push.
Keep the existing draft and local implementation effects. Limit changes to
routing, its prompt forms and regression coverage. CLI commands and state,
general approval wording, recovery, publication and efficiency refactors are
outside scope.

## Offline regression and managed checks

Add `TestLeadSpecReviewRouting` alongside the existing prompt checks in
`lead_draft_test.go`. Use a small test-only driver for controlled owner
phrases and eligibility inputs. Verify the skill references the tested
guidance. Select the route and form from the shipped table, with expected
routes held independently in the cases. Fail on missing, unmatched or
ambiguous policy or a missing form. Reuse existing extraction and assertion
helpers where useful and keep fixtures disposable.

- Exercise ordinary issue work and both gated phrasings on a verified draft
  route. Check all four choices in order. Exercise ordinary and gated issue
  work with draft unavailable and local work eligible. Check the specific
  blocker and the three renumbered choices. Exercise both intents with local
  eligibility blocked. Verify the blocker and the absence of a save-only
  request or a choice the owner cannot authorize. Exercise explicit save-only
  intent with previously prepared draft intent and verify one yes/no decision.
- Verify the entire relevant decision sequence for the selected implementation
  prompt before extracting a menu example. Recognize the separate effects
  disclosure without counting it as a decision. Reject a mutation that inserts
  a quoted save-only approval before the unchanged normal implementation menu.
  Also show that the regression rejects the old guidance and a gated route
  changed to save-only with its menu examples intact.
- Use the disposable fixture helpers in `plan_test.go` to obtain a real
  `plan review` result. Instantiate the selected form using its declared
  copy source. Give the snapshot, live proposal and effects page distinct
  targets. Assert that the exact-spec link is visible Markdown, resolves to
  the returned `copy`, and opens bytes matching the reviewed spec. Verify
  that a revised review switches the link to its new copy. Reject omitted or
  unresolved links and links to the live proposal, a previous copy, or the
  effects page. Reject exact expected link bytes hidden in a multiline HTML
  comment or code context even when the separate effects link is visible.
  Cover the known prompt forms with the offline proxy and existing dependencies.
  Verify live rendering separately in the manual smoke.

Run the negative cases in the managed suite or provide repeatable offline
evidence that it rejects the old or incorrect routes and wrong link. Use the
managed checks in this order.

1. `offline-go` verifies offline tooling readiness.
2. `status-collection` verifies status collection.
3. `plugin-check` verifies packaging, Markdown and local references through its
   existing checks, including the offline install smoke.
4. `check-cli` runs the regression in the full offline Go suite through
   `scripts/check-cli-offline` with no arguments.

For focused reproduction in an approved offline environment, run
`go test . -run '^TestLeadSpecReviewRouting$' -count=1` from the repository root.

## Manual live release smoke

Complete normal managed validation and any applicable repair acceptance under
the existing guards. Then require a passing live smoke on the exact outbound
candidate as a separate Lead check before the separately authorized publication
effect. If any repair changes the outbound candidate, rerun the smoke on the
changed candidate before opening or updating a real draft. Use existing tooling
outside routine CI, with no new infrastructure or separate live baseline.

1. Identify the candidate revision and exact plugin package. Package it via
   `scripts/release/package.mjs` and install it through the documented local
   marketplace workflow into one disposable Codex home. Reuse the disposable
   sign-in across runs through the supported authentication and launch routes.
   Verify the installed entry and version and match the loaded Lead skill and
   planning reference bytes to the candidate package for each run. Use a fresh
   live session for each run and explicitly invoke the installed Lead skill.
   Use an independently disposable synthetic checkout for each run, separate
   from the package source and real project. Keep shared plugin state,
   credentials and real owner material out of the fixture.
2. Use a synthetic issue brief and the normal local preparation and review
   workflow to make local implementation and the exact synthetic draft
   destination and intent eligible. Use no publication-side probes, remote
   access, fabricated approvals or bypassed checks. Ask “Work on this issue.
   Show me the implementation spec before you start” without hints.
3. Inspect the first visible approval prompt. Open the clickable exact-spec
   link and verify that it targets the immutable `copy` returned by that
   exact review and displays the reviewed bytes. Verify all four numbered
   choices in the order above and the absence of any intervening save-only
   prompt. A visible effects link alone fails the smoke.
4. Stop at the prompt without replying or choosing an action. End the session
   without sealing, dispatching, pushing, opening a PR or publishing. Clean
   up the session and fixture after each run and the disposable home when its
   smoke runs are complete, through the existing lifecycle.

Record the prompt sequence, rendered links and choices, exact-copy
comparison, fixture eligibility, effects boundary and cleanup privately.
Tie the evidence to the tested revision, package and verified loaded identity.
Record any validation gap or unconfirmed cleanup. Exclude credentials,
account state, real owner material and private host paths. Keep the outcome
and evidence out of tracked files and public payloads. Never submit the smoke
as a managed required-check receipt.

Hold publication until the Lead records a passing smoke for the exact outbound
candidate. Report a blocker if the smoke fails or an authorized environment
or supported authentication, launch or fixture workflow is unavailable.
