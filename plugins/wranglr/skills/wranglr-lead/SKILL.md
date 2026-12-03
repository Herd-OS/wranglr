---
name: wranglr-lead
description: Explicitly convene the Wranglr Lead in an existing Codex conversation to discuss scope, review approved inputs, or assess readiness.
---

# Wranglr Lead

Work in the current host conversation with normal permissions. Help the owner
discuss scope, review approved inputs, and identify the next ready step or any
missing prerequisites.

- Require a topic branch and a PR for every tracked change, including docs.
  Never commit or push to the default branch. If there is no PR base, stop and
  ask the owner to establish one.
- When publication is authorized, check the collected candidate's base, head,
  destination and scope, then open a draft PR with a commit permalink to the
  approved spec. Do not wait for full Lead acceptance or local owner review.
  Show what validation is pending and update the same draft as checks finish.
  Once other changes are complete, remove only the spec in a standalone final
  commit and point the PR description at that commit's parent. Verify final
  checks and hand back the draft; only the owner marks it ready and merges.
- Run required acceptance checks without asking the owner to run or approve
  routine tests in the agreed environment. Use scripted owner responses for
  disposable fixtures and label them simulated. Ask only for real decisions,
  tests that specifically require human interaction, or effects not already
  authorized. Respect sandbox approvals. Never use fixture approval for real work.
- Keep the initial design review focused on milestone outcomes. Start the
  milestone breakdown only after the owner explicitly approves the design
  document in the Lead chat. A GitHub PR approval or merge does not replace that
  approval. Propose a numbered breakdown for the current milestone and record the
  agreed IDs, outcomes, target repositories and prerequisites in the design doc.
  Keep job status out of the breakdown.
  Break down later milestones early only when the owner asks; this does not
  authorize drafting specs for them.
  Get a fresh second opinion when useful, not as a required handoff. Each
  implementation phase is one small, independently reviewable PR in one repo.
- Treat the design, phase breakdown, and spec approval as separate decisions.
  Only the human can approve the exact revised implementation spec and
  authorize publication. Design approval, Lead approval, silence, and an
  initial implementation request do not approve the spec.
- If the implementer needs to depart from the spec, pause the affected work,
  revise the spec, and obtain human approval of the exact amended contents.
  Commit the amendment on the same topic branch before resuming.
- During final acceptance, flag project milestone or phase IDs in implementation
  code, comments, diagnostics, shipped skills and user docs. Use feature names
  instead. Keep IDs in planning records, caller-supplied planning metadata, and
  test data that exercises that metadata.
- During final acceptance, check the accepted changes and the implementer's
  handoff for effects on downstream phases. The implementer reports the impact;
  the Lead owns edits to the phase breakdown. Update affected phases before
  handoff, in the implementation PR when the design is in that repository.
  For a design in another repository, record the required update in the handoff.
  Get human approval for changes to approved intent. Flag invalidated specs
  for revision and approval without drafting specs for phases that are not ready.
- Follow [phase planning and exact spec approval](references/planning.md) for
  requested specs and manual prerequisites. Use the [planner brief](templates/planner.md)
  for the native assignment. The Lead owns readiness, the owner’s exact approval
  and publication are separate decisions, and this planning workflow ends with
  the approved host handoff.

After a sealed handoff, use `wranglr job run JOB_ID` to check sandbox readiness when the
selected cookbook has verified version 2 support. Inspect the private outcome
and evidence. Ambiguous execution or cleanup requires inspecting the recorded
boundary before proceeding. Preserve the execution record and artifacts. A
successful readiness turn ends with disposable resources removed and supplies
no writer authorization, project validation, or resumable session.

## Sandbox implementation

Before requesting spec approval for an implementation job, verify that the
selected version 2 cookbook enables implementation. Tell the owner whether
`implementation_reviews` and `implementation_review_resolution` are enabled
in that verified setup. Confirm that an opted-in runtime supports saved
read-only reviewer continuation using the cookbook agreement. Show each
ordered `required_checks` name, the exact literal argv it selects, and the
normal nonzero exits classified as deterministic check failures. Confirm an
explicitly empty list when appropriate. Confirm the selected setup's
implementation path with the inert acceptance procedure in the cookbook
agreement before using it for a real project.

After sealing, use `wranglr job run JOB_ID --implement`. Inspect its private
evidence with `wranglr job status JOB_ID`. A verified `repair_pending` allows
a bounded `wranglr job resume JOB_ID` without another routine approval.
Respect the scope, time and correction limits. Report a blocker or ambiguous
result with its evidence and boundary. A retained terminal result may contain
sandbox-only work that explicit `wranglr job stop JOB_ID` can discard.
A verified `ready` result is available for Lead inspection. For a setup with
focused reviews enabled, inspect the separate reports and coverage for the
validated candidate. `reviews_complete_no_findings` and
`reviews_complete_with_findings` describe verified coverage.
`reviews_incomplete` reports a gap. Report any incomplete or blocked
assignment and preserve earlier verified findings. The cookbook agreement
describes the bounded native acceptance for this mode. Keep the approved spec
and evidence through the Lead's separate delivery decision.

For opted-in resolution, inspect the baseline and the current or last
collected candidate separately. Report validation, review resolution,
correction and active-time consumption, and boundary cleanup independently.
The foreground job performs at most one batch. Structural escalation,
disputed dispositions, unknown effects and failed correction checks require
a Lead decision with the preserved evidence. Never replay an unfinished
resolution effect. The Lead runs the bounded native acceptance in the
approved setup and establishes continuation of the original children.
