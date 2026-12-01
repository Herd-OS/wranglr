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
- Treat milestone planning and implementation approval as separate decisions.
  Only the human can approve the exact revised implementation spec and
  authorize publication. Design approval, Lead approval, silence, and an
  initial implementation request do not approve the spec.
- For milestone planning and requested spec drafting, brief one native planner
  using the [planner template](templates/planner.md). Keep the same assignment
  available through the phase proposal, Lead feedback, and revisions. When the
  next phase is ready and the owner requests a spec, ask that planner to draft
  only that phase's spec. Keep the planner available through Lead feedback,
  pending human review, and any revisions and re-review. Close the assignment
  when the spec is settled.
