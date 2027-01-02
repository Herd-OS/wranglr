# Phase planning and spec approval

Use the approved design or written brief and the recorded phase breakdown. An
approved breakdown grants no planning authorization. Start only when the owner
requests a spec for a ready phase. Bind the actual prerequisite revisions and
decisions in the run brief. An open predecessor PR is enough only when this
phase does not require its changes to have landed. Independent phases need
separate authorization.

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

Resolve routine defaults from the request, approved sources and ordinary
local inspection. When local records establish the default base and a
supported focused check covers the change, proceed without a preliminary
question.
Ask only when a missing fact or decision materially blocks correct planning,
required validation or authorized delivery. For example, ask which repository
or base to use if the approved sources conflict, or which behavior is intended
if interpretations would change the acceptance criteria. If a required check
has no approved execution route, name the gap and ask for the missing decision
or authorization. Mention other known blockers briefly, but ask one question
per turn. Pause affected work until resolved. Do not assume material
scope, behavior, validation, delivery routes or permission to use another
environment or publish elsewhere. Resolve missing details before asking for
or acting on approval. An unresolved blocker prevents sealing, dispatch and
publication probes.

For the official Managed Compose runner, use the locally verified setup and
the CLI's job checks. Do not search for maintainer qualification records,
repeat release fixtures, or ask the owner to provide release evidence. For
custom boundaries, see the [cookbook agreement](../../wranglr-setup/references/cookbook.md#approved-sandbox-implementation).

A draft request permits local planning. Resolve the proposed GitHub
host/owner/repository, exact nonsecret push endpoint, transport and full
destination base and topic refs from owner input and local records. Resolve
missing destination details before preparing. Run zero publication-side
network, Git, GitHub or credential probes through seal. Leave them to
[delivery](delivery.md#verify-publication-authority), after its local
authority check. Every new brief sets `publication_authorized` to false.

If clearing the search is undefined, ask and wait for the missing fact.

> What should happen to the saved filters when someone clears the search?

If only the reset decision remains, ask instead:

> Should clearing the search also clear saved filters?

“Yes” adds a reset of saved filters to the proposed spec. “No” keeps saved
filters when clearing the search. Both resolve scope only. Neither authorizes
sealing, implementation or publication.

### Validation before approval

For implementation, verify the selected version 2 runner, actual boundary
and the `implementation`, `implementation_reviews` and
`implementation_review_resolution` settings. Require implementation to be
enabled. For collection, require focused reviews as specified in
[delivery](delivery.md#collect-and-inspect).

Establish the validation plan before preparing. Include in the planner brief
and private record of the exact review the verified runner and version,
boundary and settings, and each ordered `required_checks` name, its literal
argv and `failure_exits`, or an explicitly empty check list. State what the
checks cover and identify gaps against the requested change. For example, the
managed status-collection check does not exercise Doctor. Prefer a supported
named focused check. If the cookbook needs to change to provide it, follow
normal setup and reverification before preparing. If a focused test will run
separately, record its selection, environment, execution at the collected
candidate `C` and required pass evidence in the same private review record.
Explain in plain language to the owner what the validation is meant to prove
and any meaningful gaps. Block when a required route is unavailable. Record
focused Lead validation at `C` separately from runner receipts and follow the
[final-head rules](final-head.md) for later revisions. Routine tests within
agreed effects need no new approval. Setup, credential, boundary and other
authorization gates still apply.

### Optional staged validation

On a supported Managed Compose v2 kit with focused reviews enabled and
resolution disabled, merge these ordered selections into the brief for a
local job or managed draft.

```json
{
  "required_checks": ["offline-go", "status-collection", "plugin-check", "check-cli-focused"],
  "final_checks": ["check-cli"]
}
```

Use `wranglr plan prepare < brief.json`. After the planner is quiescent,
run `wranglr plan review JOB_ID`. Review both nonempty, disjoint mappings,
literal argv, failure exits and frozen cookbook identity with the spec.
Use the returned binding verbatim in `wranglr plan seal JOB_ID < approval.json`
with the approval reference and known consumption. Changes to stage, order,
mapping or runner require a freshly prepared and approved job. Linked work
inherits both lists. Ordinary test selection, additions and renames within
scope need no reseal. An absent `final_checks` retains single-list behavior,
including an empty collection list. A local plan grants no publication.
Adopt the registry through the reviewed setup workflow in the cookbook.

For personal Managed Compose (`Runner: "compose-v2"`), include the runner
version and set `limits.corrections_per_category: 0` explicitly in the
preparation brief. On CLI releases with default bounded validation repair,
omitting `limits.validation_repairs` on a new eligible initial plan selects
`1`, even without focused reviews. Set integer `0` to opt out. On older
supported CLIs, omission means zero and requesting repair requires explicit
integer `1`. Existing plans keep their recorded allowance.

For every job, use the actual plan review. Show the owner the effective
allowance and `validation_repair_scope` for both local and draft implementation
choices. Pass the returned binding verbatim to seal, preserving field presence
and value. With `1`, the same approval covers one fresh
writer action per eligible job after the first verified deterministic required
check failure. The writer must diagnose the cause and make only a minimal fix
within the assignment. All checks run again within the original time limit.
The allowance can also cover the first writer candidate of a bounded reviewed
continuation only with an original sealed grant and an explicit continuation
decision requesting it. Omit the allowance in the private pre-draft decision.
Initial plans allow up to two dispatched
planning corrections, separate from both runtime limits. The managed selection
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

For requested draft delivery, add `draft_intent` to the brief, for example:

```json
{
  "repository": "github.example.invalid/team/project",
  "push_endpoint": "https://github.example.invalid/team/project.git",
  "transport": "https",
  "base_ref": "refs/heads/release",
  "topic_ref": "refs/heads/feat/example"
}
```

Use the direct repository HTTPS URL, or `transport: "ssh"` with a direct
`git@HOST:OWNER/REPO.git` or `ssh://git@HOST/OWNER/REPO.git` endpoint.
Supply the exact spelling you will use. The destination base is the resolved
branch's full `refs/heads/` ref, including when the local input is a tracking
ref. Omit the intent for spec-only, local-only and linked repair briefs.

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
Before requesting owner approval, review the exact tracked copy returned as
`copy` for publishability and completeness, even for local work. Check scope,
behavior, interfaces, constraints, feasibility, validation and acceptance
criteria against the [planner brief](../templates/planner.md). Flag any
failure and resolve it through the revision flow below before asking for
approval, sealing or committing. In the existing private review evidence,
bind the publishability decision and supporting evidence to the exact spec
SHA-256. Keep this assessment and all digest checks private.

Present the full reviewed contract through the exact-copy link for every
approval. A summary alone is insufficient.
For a menu of two or more available actions, start with a short,
change-specific question. For a single approval, ask directly and show any
required verbatim reply. In every approval turn,
include a plain-language summary of planned behavior and what validation
will prove, and a clickable, owner-accessible link to the exact returned
review copy. Check that every link is current and accessible before approval.
Use the snapshot itself, never the live draft or a mutable branch. Surface
concrete exceptions, meaningful validation gaps and open decisions. Block
approval when a required route is unavailable, including access to the exact
copy. Keep routine runner version, readiness and settings, scripts and
arguments, digests, job ID and Git endpoint, transport and ref metadata out
of the prompt. Explain any material consequence the owner needs to decide.

### Spec review routing

After the checks above, match the requested outcome to one row on every
review, including revisions. Use these examples to identify the outcome.

- “Work on this issue” → Issue work
- “Show me the implementation spec before you start” → Approval-gated work
- “Don't start until I approve the spec” → Approval-gated work
- “Save the spec only” → Save or seal only
- “Seal the spec only” → Save or seal only

Issue work requests implementation. Approval-gated work requires exact spec
approval before implementation. Go directly to the applicable menu for either
intent. Never ask for a separate save or seal first. Only an explicit request
to save or seal alone selects the yes/no question, even if draft intent was
already prepared.

| Requested outcome | Local implementation | Reviewed draft | First decision | Explain | reviewed-spec.md source |
| --- | --- | --- | --- | --- | --- |
| Issue work | Eligible | Verified | [Draft menu](#draft-menu) | None | `copy` |
| Approval-gated work | Eligible | Verified | [Draft menu](#draft-menu) | None | `copy` |
| Issue work | Eligible | Unavailable | [Local menu](#local-menu) | Draft blocker | `copy` |
| Approval-gated work | Eligible | Unavailable | [Local menu](#local-menu) | Draft blocker | `copy` |
| Issue work | Blocked | Any | [Local menu](#local-menu) changes and cancel only | Local blocker | `copy` |
| Approval-gated work | Blocked | Any | [Local menu](#local-menu) changes and cancel only | Local blocker | `copy` |
| Save or seal only | Any | Any | [Save only](#save-only) | None | `copy` |

Verified means prepared, reviewed and verified for the exact destination
and base. Check each action's prerequisites before offering it. Replace
`reviewed-spec.md` in the selected form with the immutable `copy` from
this turn's `wranglr plan review`. Use the new copy after every revision.
Block approval for a missing, stale or inaccessible required link. Bind the
decision to this copy and perform only the selected action under the response
rules below. Changes and cancellation authorize no seal or dispatch.

### Draft menu

Use the same numbered menu for initial and revised implementation reviews.
Offer draft delivery only when the exact route is both prepared and reviewed.
For the draft menu, name the destination by GitHub host, owner and
repository and always name the base branch. Explain the scoped topic push,
single draft and ordinary branch and description updates. Link the exact
reviewed effects and limits. If review returns `pre_draft_repair`, show the
conditional slot in choice 1 and link its exact eligibility, scope, single
writer limit and cumulative active time. Keep blockers private. Omit this slot
when absent. Only for older grants explain there that verified, safe substantive
findings within scope may appear in the draft under the unrestricted grant
after the [disclosure checks](delivery.md#unresolved-review-findings).
Readiness, review requests, merging, expanded repair and extra permissions
remain outside that choice. Block approval if either link is inaccessible
or stale. Adapt both links, behavior, checks, destination and effects below
to the actual review. Offer the four choices in this order.
In the owner-facing prompt, render the Markdown with
a clickable link to the exact returned review copy.

```markdown
**How should I deliver the search filter fix?**

1. **Start implementation and open a draft PR** — Run the job, push the scoped topic branch to
   `github.example.invalid/team/project` and open one draft against `release`.
   If the first version passes checks and reviews find blockers, I can make one private repair
   before the first draft for all verified blockers within scope and the
   approved limits. I’ll rerun checks and
   reviews, accept the corrected revision and inspect the exact draft text
   before publishing. I’ll stop privately if acceptance is blocked.
   After publication this covers ordinary branch and PR description updates, up to 3 total
   private automatic repair attempts within scope, one final fast-forward
   of the same draft and one body-only summary on an eligible safe stop.
2. **Start implementation without pushing** — Run the job locally without pushing.
3. **Request changes to the spec** — Send feedback to the planner for a fresh review.
4. **Cancel** — End the proposal without sealing or running the job.

Either implementation choice includes one bounded validation repair. If a
required check confirms a deterministic failure on the first version, one
fresh writer can diagnose and fix it within scope. All checks run again
within the original time limit.

The fix restores saved filters. Checks verify
that reopening results restores your filters and clearing them resets the results.

[Exact spec](reviewed-spec.md) · [Reviewed effects and limits](draft-review.md)
```

Both menus illustrate an allowance of one. For zero, tell the owner that
a failed check stops the job without a repair writer.

For the linked **Reviewed effects and limits** page in this example, use
the same destination and policy as the prompt. Keep its exact bytes bound
privately to the reviewed spec, draft review and actual owner reply.

> **Draft PR for the search filter fix**
>
> I’ll push the topic branch to `github.example.invalid/team/project` and
> open one draft against `release`. I may update the branch and PR description.
> If the first version passes checks and completes three reviews, I can make one private repair
> for all verified blockers within scope, regardless of count, within assignment
> and evidence limits. Checks and reviews must pass again within four hours
> total. I’ll stop privately on remaining blockers. I’ll stop if sharing risks exposure.
>
> After publication I can try up to 3 automatic repairs in total, privately and within scope.
> Each covers at most three selections. I can fast-forward the same draft once.
> On an eligible safe stop,
> I can update only the draft description once.
>
> Marking the PR ready, requesting reviews, merging, expanding the repair
> scope and using extra permissions all need separate approval.

Use the all-blockers wording in both examples only when the exact
`pre_draft_repair.scope` covers all counts. For a historical review with
`(1-3)`, disclose one private repair for one to three verified blockers
within scope and a private stop if more remain. Use the actual cumulative
time and validation allowance. The pre-draft child has no validation repair.

Include the three-attempt disclosure only when the exact review returns
`automatic_repair_policy` version 2. Retain that policy with the original
draft review digest and owner response. For an older review, disclose its
recorded effects and attempt limit. A seal that predates this policy keeps
its original authority. If its automatic repair stops with a new review finding,
disclose the original body-only summary authority when that effect is covered.

### Local menu

Without reviewed draft intent, offer no draft action. Renumber the
remaining choices as shown. Replace the example link with a current,
owner-accessible link to the returned snapshot before asking.
Replace the blocker placeholder with the specific reason draft delivery
or local implementation is unavailable. When local implementation is
blocked, omit the implementation choice and its repair paragraph. Keep
changes and cancellation as applicable and renumber from one.

```markdown
**How should I proceed with the search filter fix?**

{Specific blocker}

1. **Start implementation without pushing** — Run the job locally without pushing.
2. **Request changes to the spec** — Send feedback to the planner for a fresh review.
3. **Cancel** — End the proposal without sealing or running the job.

Implementation includes one bounded validation repair. If a required check
confirms a deterministic failure on the first version, one fresh writer can
diagnose and fix it within scope. All checks run again within the original
time limit.

The fix restores saved filters. Checks verify that reopening results
restores your filters and clearing them resets the results.

[Exact spec](reviewed-spec.md)
```

### Save only

For a spec-only review, ask only for permission to seal. Render the link
to the current reviewed copy as clickable Markdown, even when draft intent
was prepared earlier.

```markdown
> **Save the spec without starting implementation?**
> I’ll seal this spec locally. No job will start, nothing will be pushed and
> no PR will be opened.
> The spec covers restoring saved search filters. Its planned checks verify
> that reopening results restores your filters and clearing them resets the results.
> [Exact spec](reviewed-spec.md)
```

Only on this direct question, accept “yes” or clear consent such as
“Yes, save the spec” bound to the current exact reviewed copy. Respect
refusal, “no” or “cancel”. Keep the actual owner message or decision
reference with that review. Apply the same planner quiescence and drift
checks below. Use the existing seal action without a new CLI token.
Dispatch neither implementation nor repair.

### Response rules

Numbers apply only to the current reviewed menu and only where the workflow accepts them.

A number or clear plain-language answer that selects one action on the
current review is sufficient only where the menu permits that response.
Keep the stricter Managed Compose draft requirements below. Do not
reconfirm a clear choice. A bare `yes` does not select an action on either
menu. On any prompt, silence, cancellation, an
incomplete review or an ambiguous, conflicting, stale or unbound reply
authorizes no seal, dispatch or publication. A draft choice on a review that
omits the destination grants no publication authority. Ask only for the
unresolved selection on the current menu.
Do not require a fixed phrase for an implementation choice. The owner
can take as long as needed.

Privately retain the approved scope, the exact copy, the returned binding
(job ID, spec path, pinned base and spec SHA-256), the draft review digest, the full destination
and covered effects, the exact validation plan above, and applicable limits
and consumption. Keep the prompt, exact owner response and decision reference
together with the specific review they concern.

**Request changes to the spec** leaves the proposal unsealed and starts
no implementation. Send in-scope revisions through the same preparation,
planner assignment and native handle. Changes to the destination or other immutable inputs require a
fresh preparation and review. Keep the original brief intact and obtain
fresh approval on the replacement job. For each revision, quiesce the planner
again, run review on the new bytes, and Lead-review them. Changed spec bytes
require a fresh exact review and approval. For every amendment or other
byte change, repeat the publishability review and evidence binding and
obtain exact owner authorization for the new bytes before sealing or
committing them. Link the new returned copy in a
new approval turn using the same numbered implementation menu (or the
spec-only request) and bind that turn
and decision to the new review privately. Count each dispatched correction
assignment once, even if unsuccessful; the initial
planning turn is not a correction. Sum active planning time, including
corrections, excluding Lead review and human wait. Escalate to the owner
before exceeding the allowance or when consumption is uncertain. Record
whole seconds rounded up over the cumulative active time. The CLI validates
the reported count, not the number of model calls; it does not maintain a
planner ledger.

On exact approval, close the planner with native lifecycle controls where
available. Otherwise explicitly end the assignment and verify there is no
outstanding writer. Verify quiescence before sealing and send no further work
to that handle. **Cancel** closes the proposal.
Follow the same planner closure and quiescence steps on cancellation,
preserving the draft and all review copies privately. A declined or cancelled proposal ends without sealing
or dispatch.

Before sealing or committing, verify that the tracked bytes still match
the reviewed and owner-authorized digest. Stop on drift and repeat the
revision flow. Use the seal to commit the exact approved contract before
implementation begins. Verify the resulting spec blob against that digest
and retain the commit in the eligible publication ancestry.

After explicit approval, provide the returned binding verbatim to
`wranglr plan seal JOB_ID` on stdin, along with the approval reference and
known consumption. This example assumes review returned a grant of one.

```json
{
  "binding": {
    "job_id": "plan-12345",
    "spec_path": "docs/specs/example.md",
    "base_id": "0123456789abcdef0123456789abcdef01234567",
    "sha256": "use the exact digest returned by review",
    "validation_repairs": 1
  },
  "decision": "native owner message reference, or a short nonsecret decision note",
  "consumption": {"corrections": 1, "active_seconds": 132}
}
```

For **Start implementation without pushing** and spec-only approval, omit
both `draft_review_sha256` and `draft_owner_response`. A local seal grants
no publication authority even when the job carries prepared draft intent.

For **Start implementation and open a draft PR**, pass the exact returned
`draft_review_sha256` as a top-level string. If the review includes
`pre_draft_repair`, keep the exact review and scope evidence with the
owner's choice and use its digest at seal time.

For the ordinary Managed Compose draft path, pass the original reply unchanged
as `draft_owner_response` only for the current menu offering that reviewed route.
The seal accepts `1`, `Start implementation and open a draft PR`,
`Open a draft PR`, `Run the job and open a draft PR` or
`Run the job and open a draft PR (in HOST/OWNER/REPO)` with the exact
reviewed repository. If a clear draft reply falls outside these verified
inputs, retain it unchanged privately. Hold sealing, dispatch and probes.
Ask only for the valid number on this current menu.

> Which number on the current menu should I use?

Never translate a custom or qualified reply into a standard grant.
Use the actual owner response and its native message reference. Preserve the
private decision evidence emitted by the seal. The current review digest
binds the Managed Draft Stop Summary body-only effect. Disclose this effect
in the draft choice before taking the owner response. Existing records with
three effects carry only their original grants. An ambiguous, restricted or
custom response cannot use this path. Keep the existing ordinary handling
for an existing combined seal without the decision evidence. A prepared intent
by itself grants no authority.

Seal returns the versioned handoff also saved as `approved.json` in the private
job directory. If the helper reports a changed checkout, proposal or ambiguous
seal state, preserve evidence and reconcile with the owner before taking further
action. A repeat with the exact approval only verifies a completed seal. The
result includes the approved base ID, spec commit ID `S`, path, digest, and setup
identity for independent validation at job admission. Link the draft decision
to the original handoff digest and `S`. Before any publication-side probe or
effect, follow the [existing authority checks](delivery.md#verify-publication-authority)
against the original sealed handoff, recorded decision, digest, pinned base,
spec commit, scope and full destination, including endpoint, transport and
base and topic refs. Stop affected publication on missing authority or drift
and preserve the local candidate as appropriate. For jobs already
prepared with legacy `publication_authorized: true`, keep the original exact
grant and seal workflow. Preserve valid recorded approvals and existing seals
under their original bindings without reapproval for new wording. An unbound
response gains no authority retroactively.

When the owner requested implementation, use the sealed handoff for
[direct implementation dispatch](../SKILL.md#sandbox-implementation).
Start any later authorized and ready phase with a fresh planner.
