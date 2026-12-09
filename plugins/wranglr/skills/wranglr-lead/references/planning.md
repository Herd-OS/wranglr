# Phase planning and spec approval

Use the approved design or written brief and the recorded phase breakdown. An
approved breakdown grants no planning authorization. Start only when the owner
requests a spec for a ready phase. Bind the actual prerequisite revisions and
decisions in the run brief. An open predecessor PR is enough only when this
phase does not require its changes to have landed. Independent phases need
separate authorization. Stop for a missing PR base, unidentified default branch,
or a material scope or readiness gap. Bring that decision back to the owner.

For a ready manual phase, ask the owner directly for the action or confirmation
in the plan. Wait without a timeout and record the confirmation in the phase
plan. Verify an artifact only when the plan calls for it. Create no planner,
spec, branch, PR, issue or sandbox job for that phase. Only dependent phases
wait, and confirmation alone does not authorize their planning.

## Prepare and delegate

Use the Wranglr CLI through ordinary host shell tools. The planning helpers
require Git with object-format and ref transaction support. Before preparing,
bind the scope, canonical source checkout, pinned base `B`, default, base and
topic refs, verified cookbook and intended delivery.

When the owner requests implementation, with either local or draft delivery,
resolve [qualification](../../wranglr-setup/references/cookbook.md#approved-sandbox-implementation)
for the selected build, runtime and enabled capabilities before running
`wranglr plan prepare`. Stop before preparation if qualification is unresolved.
Report missing, mismatched or unqualified release evidence immediately as a
maintainer blocker.

A separately requested spec-only task may proceed through planning while
implementation qualification is unresolved. Disclose the qualification gap
and state that the planning handoff confers no dispatch eligibility.

For a draft, reuse an earlier exact owner grant if it matches the intended
job, scope, `B`, GitHub host/owner/repository, Git push endpoint and full
base and topic refs. Otherwise, resolve those details from the owner and
local records and request one exact authorization before preparation. Cover
the topic push and draft creation and, for ordinary final delivery, the
in-scope fast-forward and body update in that decision. A vague or mismatched
draft request leaves delivery unresolved. Wait for an exact grant or an
explicit choice of local delivery. Record the original grant privately and
link it to the one prepared job, exact approval and spec commit `S` as they
become known. Set `publication_authorized: true` only with the matching grant.
Use false for agreed local delivery. Leave publication-side Git, GitHub and
credential probes to [delivery](delivery.md), which first requires the
sealed flag and revalidates the original grant and destination.

### Validation before approval

For implementation, verify the selected version 2 runner, actual boundary
and the `implementation`, `implementation_reviews` and
`implementation_review_resolution` settings. Require implementation to be
enabled. For collection, require focused reviews as specified in
[delivery](delivery.md#collect-and-inspect).

Establish the validation plan before preparing. Include in the planner brief
and exact owner review the verified runner, boundary and settings, each
ordered `required_checks` name, its literal argv and `failure_exits`, or an
explicitly empty check list. State what the checks cover and identify gaps
against the requested change. For example, the managed status-collection
check does not exercise Doctor. Prefer a supported named focused check. If
the cookbook needs to change to provide it, follow normal setup and
reverification before preparing. If a focused test will run separately,
agree before exact approval on its exact selection, approved environment,
execution at the collected candidate `C` and required pass evidence. Block
when a required route is unavailable. Record focused Lead validation at `C`
separately from runner receipts and follow the [final-head rules](final-head.md)
for later revisions. Routine tests within agreed effects need no new
approval. Setup, credential, boundary and other authorization gates still apply.

For personal Managed Compose (`Runner: "compose-v2"`), include the runner
version and set `limits.corrections_per_category: 0` explicitly in the
preparation brief. The runner performs one initial writer turn, collects and
checks the exact candidate, and returns the evidence of a failed
deterministic check. Initial plans allow up to two dispatched planning
corrections, separate from the zero runtime allowance. The managed selection
has no checkpoint, review resolution, linked repair or writer resume.
Explain that Docker enforces checkout and Git read-only access for native
setup proof and ordinary readiness. In native model turns, Codex and its
tools can reach every destination the owner-approved job network allows,
including from read-only mounts.

### Prepare the job

Run `wranglr plan prepare` with a JSON run brief on stdin. This example shows
the structure for local delivery with Managed Compose limits.

```json
{
  "source": "/absolute/canonical/project",
  "phase_id": "M1.3",
  "design": {"identity": "docs/designs/project.md", "revision": "approved document digest"},
  "prerequisites": [
    {"identity": "predecessor fixture PR #17", "revision": "full landed commit ID"},
    {"identity": "manual fixture confirmation", "revision": "owner message reference"}
  ],
  "pr_base_ref": "refs/heads/release",
  "base_id": "0123456789abcdef0123456789abcdef01234567",
  "default_ref": "refs/heads/main",
  "topic_branch": "feat/example",
  "spec_filename": "example.md",
  "required_checks": ["verify project"],
  "git_identity": {
    "author_name": "Example Author", "author_email": "author@example.invalid",
    "committer_name": "Example Committer", "committer_email": "committer@example.invalid"
  },
  "limits": {"corrections_per_category": 0, "active_seconds": 14400},
  "publication_authorized": false
}
```

Use full local branch refs for the PR base. A local remote-tracking branch
(`refs/remotes/REMOTE/BRANCH`) is also supported. Identify the default with a
full `refs/heads/BRANCH` name. Reconcile a conflict with the local remote HEAD
before continuing. For a remote-tracking base, the helper checks its named
remote. For a local base, it checks the base branch's configured remote, the
default branch's configured remote, or `origin`, in that order. Supply a
complete base commit ID, even when the named local ref
has advanced. Use empty arrays when there are no prerequisites or required
checks. Where a cookbook permits omitted limits, they default to two
corrections per category and four hours of active time. Use nonsecret
references and instructions in all records.

Take `job_id`, `checkout`, `topic_branch`, `base_id` and `spec_path` from
the result. Start a fresh native planner with no inherited Lead turns, ordinary
host permissions and that checkout as its working context. Give it the
[planner brief](../templates/planner.md), approved inputs and exact scoped
destination. Use installed native controls that support fresh context, the
isolated working context, the same handle for revisions and verifiable
quiescence. Report a blocker if an interface cannot provide these conditions.

Project code or dependency checks for research must run through the approved
cookbook environment. If it is unavailable, record the gap.

## Review, revise and seal

Quiesce the planner before taking a review copy. Run `wranglr plan review JOB_ID`.
Lead-review the returned `copy` for scope, behavior, feasibility and validation.
Present that exact readable copy, its `binding` (including SHA-256), the
checkout-relative destination, the scope and validation plan above, and any
open decisions. Ask the owner explicitly to approve that version. The owner
can take as long as needed. Planning permission, design approval, Lead review
and silence grant no spec approval.

Send in-scope revisions through the same preparation, planner assignment and
native handle. If scope or immutable inputs change, pause for the applicable
decisions and fresh exact approval. Never carry an approval to a replacement
job. For each revision, quiesce the planner again, run review on the new
bytes, and Lead-review them. Present
the revised copy and its exact new binding for owner approval. Count each
dispatched correction assignment once, even if unsuccessful; the initial
planning turn is not a correction. Sum active planning time, including
corrections, excluding Lead review and human wait. Escalate to the owner
before exceeding the allowance or when consumption is uncertain. Record
whole seconds rounded up over the cumulative active time. The CLI validates
the reported count, not the number of model calls; it does not maintain a
planner ledger.

On exact approval, close the planner with native lifecycle controls where
available. Otherwise explicitly end the assignment and verify there is no
outstanding writer. Verify quiescence before sealing and send no further work
to that handle. Follow the same closure on cancellation, preserving the draft
and any review copies. A declined or cancelled proposal ends without sealing
or dispatch.

After explicit approval, provide the returned binding verbatim to
`wranglr plan seal JOB_ID` on stdin, along with the approval reference and
known consumption in this form.

```json
{
  "binding": {
    "job_id": "plan-12345",
    "spec_path": "docs/specs/example.md",
    "base_id": "0123456789abcdef0123456789abcdef01234567",
    "sha256": "use the exact digest returned by review"
  },
  "decision": "native owner message reference, or a short nonsecret decision note",
  "consumption": {"corrections": 1, "active_seconds": 132}
}
```

Seal returns the versioned handoff also saved as `approved.json` in the private
job directory. If the helper reports a changed checkout, proposal or ambiguous
seal state, preserve evidence and reconcile with the owner before taking further
action. A repeat with the exact approval only verifies a completed seal. The
result includes the approved base ID, spec commit ID, path, digest, and setup
identity for independent validation at job admission. When the owner requested
implementation, use the sealed handoff for
[direct implementation dispatch](../SKILL.md#sandbox-implementation).
Start any later authorized and ready phase with a fresh planner.
