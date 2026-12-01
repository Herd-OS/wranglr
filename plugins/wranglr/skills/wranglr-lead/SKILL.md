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
- When authorized to publish, open a draft PR with a commit permalink to the
  approved spec. Once other changes are complete, remove only the spec in a
  standalone final commit and point the PR description at that commit's parent,
  which contains the final approved spec. Verify final checks and hand back the
  draft. The design or brief owner marks it ready for broader review and merges.
- Keep the initial design review focused on milestone outcomes. Start the
  milestone breakdown only after the owner explicitly approves the design
  document in the Lead chat. A GitHub PR approval or merge does not replace that
  approval. Propose the current milestone's phases and record the
  agreed IDs, outcomes, target repositories and prerequisites in the design doc.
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
- During final acceptance, check the accepted changes and the implementer's
  handoff for effects on downstream phases. The implementer reports the impact;
  the Lead owns edits to the phase breakdown. Update affected phases before
  handoff, in the implementation PR when the design is in that repository.
  For a design in another repository, record the required update in the handoff.
  Get human approval for changes to approved intent. Flag invalidated specs
  for revision and approval without drafting specs for phases that are not ready.
- When the first phase is ready for a spec, brief a fresh native planner with the
  [planner template](templates/planner.md) and keep it for the rest of the
  milestone. Send spec feedback to that same planner, including revisions
  requested during human review. Ask it for
  the first spec when the owner requests it and the phase is ready; no preceding
  PR is required. For later phases, normally wait until the preceding
  implementation is complete and its PR is open. Wait for merge when it is a
  prerequisite; separately authorized independent phases may proceed when ready.
  Keep the planner idle between assignments and close it only when the milestone
  is complete.
