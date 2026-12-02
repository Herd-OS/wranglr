# M1.3: Phase Planning and Spec Approval

## Outcome and Scope

From an approved design and recorded phase breakdown, the owner can request a
spec for one ready phase, review the exact proposal, request revisions, and
explicitly approve the final contents. The result is one spec-only commit in a
private host checkout and a local record that M1.4 can verify. M1.3 stops there.

Target: `Herd-OS/wranglr`. Baseline: merged M1.2 at
`f55c24eaf49982bc62c49b862c108e4f3e5f3999`. Reuse M1.2's canonical project
binding, explicit verified cookbook selection, XDG state conventions, and
configured `spec_dir`. Preserve existing setup, doctor, Lead launch, direct skill
invocation, and fork behavior.

Do not implement sandbox transfer, feature-job execution, launch guards,
status/resume/stop, bundle staging, implementation or review dispatch, push/PR
creation, credential handling, or post-MVP transports. There is no scheduler,
workflow engine, native-history parser, or agent registry.

## Planning Behavior

- Update the packaged Lead skill, a focused reference if needed, and the existing
  planner brief to connect the workflow to the host helpers. The Lead owns the
  authorization and readiness decisions; Go does not interpret chat, decompose
  milestones, or judge whether a dependency or human action is complete.
- A numbered breakdown follows explicit design approval and records agreed phases
  in the design: ID, outcome, repository and dependencies; no job status table.
  An implementation phase is one small delivery in one repository. An approved
  breakdown alone does not start planning. For a requested phase, bind the
  approved design/brief and actual prerequisite revisions, including a merge
  when required. An open predecessor PR is sufficient only when the dependency
  does not require landed changes. Independent work needs its own authorization.
  A missing PR base or a material scope/readiness gap stops planning for that
  phase. Do not bootstrap the base or silently change the breakdown.
- The native planner starts fresh without inherited Lead turns, with a focused
  brief, ordinary host permissions, and the isolated checkout as its working
  context. Its only project write is the designated technical spec: scope,
  behavior, interfaces, constraints, validation and acceptance. Project code or
  dependency checks needed for research may run only via the approved cookbook
  environment; if that is not available, report the gap rather than run on the
  host. The M1.3 fixture needs only repository inspection.
- A proposal gets Lead review before it is shown to the owner. Present the
  readable, digest-bound review copy, the destination path, a short scope and
  validation summary, and any unresolved decisions. Neither planning permission,
  design approval, Lead review, nor silence is spec approval. Pending approval
  has no human-response timeout. An edit request returns to the original planner;
  review and present the new bytes before asking again. Declining a proposal
  creates no commit. Cancellation ends the assignment without an approved
  handoff and preserves the draft evidence.
- Keep the same native handle through revisions; use native lifecycle controls
  to close it after exact approval or cancellation where available. Otherwise
  explicitly end the assignment and verify there is no outstanding writer; no
  later requests go to that handle. Quiesce the planner before taking a review
  copy and before committing. Brief a fresh planner for the next authorized,
  ready implementation phase. If the installed native interface cannot establish
  fresh context, isolated working context, continued access to the same planner,
  or quiescence, report a blocker rather than simulate delegation or use broader
  permissions.

### Manual Phase Fixture

Add a reusable, secret-free fixture for a three-phase slice: a predecessor with a
recorded landed revision (and PR reference as fixture data), a manual phase
asking the owner to confirm an inert setting or point to a harmless local
artifact, and an implementation phase that depends on that confirmation and the
landed revision. Record the expected evidence and the dependent phase in the
fixture plan. Use the real Lead workflow, not bespoke code for manual phases.
The Lead asks the owner directly when ready, waits without a timeout, and records
the confirmation in the phase plan; verify the artifact only if the plan calls
for that check. This records a prerequisite, not permission to start the next
phase. No planner, spec, branch, PR, issue, or sandbox job is created for the
manual phase. Its wait does not block separately authorized unrelated work.

## Host Helper Contract

Add three low-level `wranglr plan` operations, documented under `plan --help`,
not a second user-facing workflow. They run no Codex, setup/repair, or cookbook
entry points. Use structured JSON for helper data, with diagnostics on stderr
and nonzero status on failed checks. The Lead invokes them via ordinary shell
tools; direct use of a helper is not proof of human authorization.

1. **`plan prepare`** reads a run brief as JSON on stdin, containing the canonical
   source checkout, phase ID, approved design or written-brief identity and
   revision/digest, relevant prerequisite revisions or manual confirmation
   references, PR base ref, full approved base commit ID, explicitly identified
   default branch ref, proposed topic branch, spec filename, required checks,
   explicit Git author/committer identity, agreed allowances, and publication
   authorization (default false). Verify the source has the named local base
   ref and the approved commit reachable from it; pin the
   checkout to the supplied commit even if that ref has advanced. Do not fetch
   missing revisions from a remote or substitute `HEAD`. Check the current
   selected M1.2 verification record against the **source** root. Create a fresh
   private job directory and independent Git checkout under
   `$XDG_STATE_HOME/wranglr/jobs/<job-id>/` (use the existing XDG fallback).
   Use only local committed Git objects with independent writable metadata, not
   a copy of owner working files or an alternate object store. Leave the source
   worktree, index and refs unchanged. Require a valid topic branch distinct
   from both the PR base and the Lead-supplied default ref. If the Lead cannot
   identify the default ref, fail; do not assume it is the PR base or infer it
   from the current checkout. If the local remote HEAD for the target repository
   is present and identifies a different default branch, stop for reconciliation.
   Fail rather than adopt an existing job checkout. No remote contact,
   recursive submodule setup, project hooks, external filters, or inherited Git
   overrides that redirect the work.

   Read the relative `spec_dir` from the matched cookbook config (default
   `docs/specs`) and resolve and confine it anew in the **new checkout**. Do not
   derive it by trimming the source root from M1.2's canonical absolute
   `SpecDir`. Validate a single new `.md` filename, reject metadata paths,
   traversal and escaping links or non-directories, and record a single
   canonical checkout-relative Git path. An in-tree directory alias, if allowed,
   resolves to this one path and cannot retarget the spec later. Reject existing
   spec paths at base, symlink leaves and nonregular files. Return the job ID,
   checkout, exact branch/base and spec path. Create no spec commit.

2. **`plan review JOB_ID`** verifies that the private checkout is on the recorded
   branch at its exact base, the index matches base, and the only working-tree
   addition is the designated regular spec. Refuse unrelated changes, including
   ignored artifacts. Recheck path confinement in the actual checkout. Create a
   private, digest-addressed copy of the raw spec bytes outside the checkout;
   never overwrite a prior proposal with different bytes. Return that readable
   copy's path and the binding `(job ID, checkout-relative spec path, base ID,
   SHA-256 of raw bytes)`. Repeating a review of the same bytes is harmless. A
   review copy is evidence of what was proposed, not an approval record.

3. **`plan seal JOB_ID`** reads the just-approved binding, an owner decision
   reference (a native message reference when available, otherwise a short
   nonsecret decision note), and planning consumption from JSON on stdin. The
   caller supplies these only after explicit owner approval; the helper does not
   authenticate chat or decide approval. For an unsealed job at its recorded
   base, recheck the review copy's digest and all `review` invariants against
   the current checkout. A changed spec, path, branch, base or unrelated file
   is a failure, not authorization to
   replace the review copy, restage differences, or commit different bytes.
   Build one commit using the approved bytes literally (no clean filters,
   newline conversion, hooks or implicit signing); verify its blob digest,
   sole parent, and tree diff before accepting it. The diff must be one regular
   file addition at the recorded path, and the recorded branch must finish at
   that commit with a clean index and worktree. Use a conditional branch update
   from the expected base. Only report success once the exact approved handoff
   and matching commit both exist. A repeat invocation may verify the existing
   handoff against the supplied approval and check its commit, branch and clean
   checkout as above, then report that result without writing a new commit.
   Stop on ambiguous partial Git/state failures; preserve both and report what
   needs reconciliation. Do not silently retry or roll back. No execution
   launch follows seal.

## M1.4 Handoff

Use small, versioned JSON in the private job directory, not a database. Use
atomic file replacement for records. Keep the preparation binding and review
copies distinct from the approved handoff. No valid handoff exists until seal
succeeds. The approved record carries:

- Job and phase identity, canonical source and host job checkout, intended PR
  base and topic branch, full base/parent and spec commit IDs, checkout-relative
  spec path and raw SHA-256, and the approval decision reference;
- Approved design/brief and prerequisite references, required checks, Git
  identity, and publication authorization from the run brief;
- The M1.2 verified setup identity (selection, location, boundary and verified
  file identities, including the config that selected `spec_dir`), not copied
  credentials or an executable setup bundle;
- Agreed correction/time limits and consumed planning corrections and active
  planning duration. Default to two correction attempts per category and four
  hours active time unless the brief sets different limits. One correction is
  one dispatched revision assignment, not each finding. Count active planning
  assignments, not Lead review or human wait; record uncertainty or exhausted
  allowances as a blocker rather than zeroing them. Go validates the submitted
  counts/duration against the recorded limits; there is no timer service.

M1.4 must independently check the approved record against the actual branch,
base/parent, sole changed path, committed blob hash, clean checkout and selected
setup before transfer. It consumes the recorded commit and path, not a moving
ref, review copy, or a newly resolved `spec_dir`. No setup/proof operation is
repurposed as approved-branch transfer in M1.3.

## Verification and Acceptance

**Without inference:** Use temporary Git repositories and XDG state plus stubbed
M1.2 verification inputs. Test preparation from a pinned non-`HEAD` base, with
uncommitted owner changes left intact, independent checkouts for two preparations,
default and configured paths (including spaces), and a PR base distinct from the
default ref. Reject a topic branch matching either protected ref, a missing
default ref in the brief, or a conflicting local remote HEAD. Also test absent
base, invalid branch, stale or wrong project verification, and unsafe checkout
paths.
Include an escape introduced at the approved revision or after preparation, not
just in the source checkout. Prove review does not commit or produce an approved
handoff. Seal must reject a missing or stale proposal/digest, wrong job/base/path,
changed ref or staged/unrelated work, and tampered review copy. A revised and
newly reviewed proposal can seal with the new binding only. Independently read
the commit with Git: exact parent, one added file, raw bytes (include a newline
conversion case), clean tree and matching handoff values. If repeat reporting
is supported, verify the exact repeat returns the existing commit without
creating another one. A commit without its matching handoff must stop without
retry or rollback. Assert no Codex, cookbook execution, or remote contact from
the helpers. Run existing CLI and
plugin CI checks; packaging checks or mocked helpers do not prove native agent
behavior or human approval.

**Live acceptance at implementation time:** In one disposable host scenario
using the packaged skill and installed Codex, exercise a ready predecessor
fixture spec through native delegation, a requested revision to the same handle,
explicit approval of the revised proposal, planner closure, and a spec-only
commit. Check Git and the handoff independently and confirm neither the initial
request nor the revision request created a commit. Use a local fixture ref to
represent the landed predecessor; no real PR or push. Reach the manual phase,
observe the dependent phase stay pending and no manual-phase resources appear,
give the expected confirmation, and separately authorize the dependent spec.
Observe a fresh planner with the recorded prerequisite revisions; use a benign
parent-only marker or supported native context evidence to check freshness.
Cancel that proposal and verify there is no commit or approved handoff for it.
Retain only nonsecret evidence of the approval boundary, handles and revisions.
No sandbox feature launch, transfer, provider matrix or real service setup is
required by this phase. A missing native behavior is an acceptance blocker, not
a passing mock or a reason to add a custom control plane.
