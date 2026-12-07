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
require Git with object-format and ref transaction support. Identify the canonical source checkout
and its verified cookbook selection. Run `wranglr plan prepare` with a JSON run
brief on stdin, using this structure.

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
  "required_checks": ["go test ./..."],
  "git_identity": {
    "author_name": "Example Author", "author_email": "author@example.invalid",
    "committer_name": "Example Committer", "committer_email": "committer@example.invalid"
  },
  "limits": {"corrections_per_category": 2, "active_seconds": 14400},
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
checks. Omitted limits default to two corrections per category and four hours
of active time. Publication defaults to false and requires separate explicit
authorization. Use nonsecret references and instructions in all records.

Take `job_id`, `checkout`, `topic_branch`, `base_id` and `spec_path` from
the result. Start a fresh native planner with no inherited Lead turns, ordinary
host permissions and that checkout as its working context. Give it the
[planner brief](../templates/planner.md), approved inputs and exact scoped
destination. Use installed native controls that support fresh context, the
isolated working context, the same handle for revisions and verifiable
quiescence. Report a blocker if an interface cannot provide these conditions.
When the verified cookbook records `Runner: "compose-v2"`, show the
managed runner version, the actual boundary and the exact named check mapping
including literal argv and `failure_exits` before approval. Explain that
Docker enforces checkout and Git read-only access for native setup proof
and ordinary readiness. In native model turns, Codex and its tools share
the owner-approved job network and tools can reach any destination it
allows. Read-only access does not prevent data from leaving the checkout.
Record explicit
`limits.corrections_per_category: 0` in the preparation brief. This runner
performs one initial writer turn, collects and checks the exact candidate, and
makes zero automatic validation corrections. A failed deterministic check
returns its evidence. Initial plans for verified personal Managed Compose
allow up to two dispatched planning corrections, separate from the zero runtime
allowance. The managed selection has no checkpoint, review resolution, linked
repair or writer resume. Native managed runner acceptance is a separate
pre-release gate described in the cookbook agreement. Verify this project's
cookbook and seal its plan through the ordinary project workflow.

Project code or dependency checks for research must run through the approved
cookbook environment. If it is unavailable, record the gap.

## Review, revise and seal

Quiesce the planner before taking a review copy. Run `wranglr plan review JOB_ID`.
Lead-review the returned `copy` for scope, behavior, feasibility and validation.
Present that exact readable copy, its `binding` (including SHA-256), the
checkout-relative destination, a short scope and validation summary, and any
open decisions. For sandbox implementation, show whether the selected verified cookbook
enables focused reviews and review finding resolution. Include its
exact literal argv and deterministic failure exits for each ordered
`required_checks` entry. Ask the owner explicitly to approve that version. The owner
can take as long as needed. Planning permission, design approval, Lead review
and silence grant no spec approval.

Send revisions through the same planner assignment and native handle. Quiesce
the planner again, run review on the new bytes, and Lead-review them. Present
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
and any review copies. A declined or cancelled proposal creates no commit or
approved handoff.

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
identity for independent validation by the sandbox readiness check. End this
workflow at the handoff.
Start any later authorized and ready phase with a fresh planner.
