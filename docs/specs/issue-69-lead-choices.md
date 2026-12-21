# Use numbered Lead replies only for real choices

Issue 69 is one phase for Herd-OS/wranglr, based on main at
`67838fcda73e104dbef11e91903e89e03a546fbb`. The approved written scope for
[issue 69](https://github.com/Herd-OS/wranglr/issues/69) defines the whole phase.
There are no prerequisite revisions, manual confirmations or additional
milestones.

## Owner-facing behavior

- Use a numbered menu only when the owner is choosing between at least two
  concrete, available alternatives. Ask the decision once, put it first and
  explain what each choice authorizes. Keep real menus such as Draft PR,
  Local only and Cancel, local acceptance or hold, and draft adoption or hold.
- Ask an open-ended question in plain language. On startup, say
  “Wranglr is ready. What would you like to work on?”
- State a single next step or approval request in a plain sentence. Show the
  required reply verbatim when the workflow requires one. For example, the
  reviewed local implementation prompt can say “Reply `Run locally` to seal
  this spec and run without pushing.” Keep the exact reviewed-spec link and
  the explanation of scope and checks. Apply the same format to the spec-only
  `Seal locally` prompt.
- Interpret a numeric reply only against the current reviewed menu and only
  where that workflow accepts it. Preserve exact phrases, review bindings and
  all existing response requirements, including the stricter Managed Compose
  draft response and the exact local findings acceptance and recovery
  requirements. A bare yes, silence or an ambiguous, stale or unbound reply
  grants no authority.
- For a status update, distinguish local check results, review coverage and
  findings, and delivery limits or unknowns. Report PR CI separately when
  relevant. If work is blocked, start with what is held and what must happen
  next. Ask for the exact decision or action only when the owner is needed.
  If existing authority covers the next safe step, say what the Lead will do
  and proceed. When the owner has nothing to do, use an informational update
  with no question or menu.
- State the concrete fixes in plain language, with the material result after
  the blocker. Keep detailed evidence in owner-accessible private links.
  Preserve the recovery distinction between operations never attempted,
  confirmed and uncertain, and state whether cleanup was confirmed.

An illustrative blocked update under existing authority follows. The three
test cases are illustrative and do not describe a particular job.

> The draft is blocked on three test fixes. I’ll add coverage for an
> open-ended question, a single exact-reply approval and a real draft menu,
> then rerun the checks and reviews privately. Local checks passed. The test
> review found the three gaps. Draft creation and PR CI have yet to start.
> No action needed.

## Implementation boundaries

Update the **Owner messages** section of
`plugins/wranglr/skills/wranglr-lead/SKILL.md` and the conflicting guidance
and examples in that skill’s `references/planning.md` and
`references/delivery.md`. Inspect `references/recovery.md` for consistency,
including the forced-stop update and the two-choice adoption example. Edit
recovery wording only where needed. Numbered procedure steps and milestone
breakdowns can keep their existing format.

Preserve the exact-copy review and approval requirements, seal and dispatch
gates, verified publication authority, candidate and public-payload review,
and recovery safeguards. Use a private pre-draft repair only for verified
findings that meet the existing eligibility and authorization rules.
Keep approval bindings and private evidence out of
tracked text, commit messages and PR descriptions. The change is to the
Lead’s chat presentation. Setup and Doctor CLI output (issue 65) and
production Go are outside this contract. Keep changes to shipped Lead
guidance, its relevant references and existing text tests.

## Validation and acceptance

Run all four required checks on the implementation candidate in this order
through the approved Managed Compose runner.

| Check | Coverage |
| --- | --- |
| `offline-go` | Offline Go readiness probe for the runner and its seeded dependencies. |
| `status-collection` | Focused status and collection coverage. |
| `plugin-check` | Plugin package and Markdown validation, local references and local installation smoke coverage. The repository entry point is `npm --prefix scripts/plugin-check run check`. |
| `check-cli` | `./scripts/check-cli-offline` preflights the offline environment, then runs `scripts/check-cli` for formatting, vet, the Go suite, the build and CLI smoke checks. |

Use the existing Go text-test route through `check-cli`. Extend
`TestLeadApprovalPrompt` in `lead_draft_test.go` to check both shipped
one-action examples for plain wording and their exact replies. Retain the
three-option draft example assertions, including the order, effects and
review links. Use the existing shipped-guidance checks in
`lead_delivery_test.go` to cover the plain startup example and a blocked
update with passing checks, concrete review findings and a delivery hold.
Reuse existing example readers and assertions where they fit. Preserve the
multi-choice assertions for local findings acceptance and draft recovery.
Keep the text assertions in the normal suite without skips. No new check
entry is needed.

Independently review the concrete shipped examples at the candidate revision.
Confirm that the startup question and single approvals have no list markers,
that genuine menus retain their alternatives and reply requirements, and
that blocked and informational updates lead with the material state and
request owner action only when required. Compare the recovery examples with
the authority and uncertainty rules. The text tests cover shipped examples
and the independent review checks their wording and decision boundaries.
Neither executes a live Lead conversation.
