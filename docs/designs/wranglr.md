# Wranglr

**Status:** Approved for implementation. This is a design, not an implementation
specification or a claim of current capabilities.

## Purpose

Wranglr automates the engineering work between an approved design and a pull
request ready for human review. It runs on an owner-managed workstation or VM,
using Codex skills, native delegation, and project-specific execution cookbooks.
Jobs run with full permissions inside an owner-approved sandbox environment;
setup uses the project's documented environment first and suggests Docker Compose
when no suitable environment is documented. Each cookbook is project-specific,
not an out-of-the-box sandbox backend supplied by Wranglr.

The human works with a knowledgeable Lead on the host: discuss the problem,
research alternatives, write and review a design, then request implementation of
one phase or bounded task, then review and approve its implementation spec before
execution starts. The Lead manages the routine handoffs. The human
should not copy prompts between agents, press enter after ordinary steps, or
supervise a review/fix loop.

Successful execution produces validated, reviewed commits and an accurate PR.
Failure preserves the work and explains the actual blocker. Human control of
scope, architecture, credentials, and merge decisions remains intact.

## Product Boundaries

Wranglr is the solo-developer and very-small-team version of the engineering
process. It does not require a GitHub App, organization installation, Actions
workers, or a hosted orchestration service. GitHub is the initial publication
destination, not the execution-state database.

HerdOS is a separate, future enterprise-oriented system applying the same ideas
and processes through GitHub, a hosted GitHub App, and organization-owned Actions
runners. Wranglr provides a practical place to refine those processes. It does
not replace HerdOS or need to implement its infrastructure first.

Share proven practices and, when useful, portable guidance between the products.
Do not build a shared orchestration engine, enterprise extension points, or a
custom plugin framework before both systems have a concrete need. Using Codex's
existing plugin package format does not require building such a framework.

## Goals And Non-Goals

### Goals

- One human-facing host Lead for design, authorization, decisions and delivery.
- A short request starts planning; explicit human spec approval starts execution.
- Autonomous jobs in an owner-approved environment prepared with Codex's help.
- Interactive first-run setup that writes and verifies the project's cookbook.
- Native Codex delegation where it satisfies the required role and context.
- Separate planning, implementation, and focused review assignments.
- Measured validation, bounded correction attempts, preserved work and recovery.
- Optional project files; personal setup can support a repository unchanged.
- Linux and macOS hosts, with actual native acceptance on both.
- Multiple independent jobs with isolated branches, checkouts and job resources.

### Non-Goals

- A custom workflow engine, scheduler, database, daemon, or agent messaging bus.
- Terminal-multiplexer integration as an execution or completion mechanism.
- Other agent harnesses in the first implementation.
- A generic infrastructure provisioner or VM/LXC provider framework.
- An unsandboxed execution mode for real jobs.
- Automatically keeping generated sandbox setup compatible with all project changes.
- Cloud execution, multi-user administration, or unattended human PR feedback.
- Automatically merging PRs or approving product/architecture changes.
- Guaranteed recovery from every possible crash without human reconciliation.

Running Wranglr from an ordinary terminal must work. Native subagents are useful
implementation tools, not substitutes for
validation, isolation, or explicit engineering decisions.

## Architecture

```text
Human <-> Host Codex Lead + Wranglr Lead skill
                 |
       Fresh host planning subagent -> proposed spec in isolated job checkout
                 | Lead review -> human spec approval -> spec-only commit
       Small Go CLI: wranglr -> transfer approved branch
                 |
       Owner-approved job environment, selected by its cookbook
         Execution Codex + engineering skill
           Implementation subagent -> candidate
           Separate focused review assignments
           Validation and accepted corrections
                 |
       Commits + Codex events/results + saved conversations
                 |
       Host Lead acceptance -> push -> PR -> CI
```

| Component | Responsibility |
| --- | --- |
| Host Lead | Human discussion, design, scope, spec review and human approval request, escalation decisions, final acceptance and publication |
| Setup agent | Interactively inspect the project, prepare its execution cookbook/files and verify them with the owner |
| Execution agent | Run the approved engineering workflow inside the selected job environment and coordinate its specialists |
| Planning agent | Host Lead's fresh native subagent; write a self-contained technical spec in the isolated host job checkout |
| Implementation agent | Be the sole code writer, assess review findings, fix those it agrees with, and explain disagreements |
| Review agents | Evaluate the candidate and verify accepted fixes; do not implement them |
| Codex plugin and skills | Package the engineering playbook, role templates and supporting resources using Codex's native distribution mechanism |
| Go CLI (`wranglr`) | Launch explicit project setup or the host Lead; prepare/inspect isolated work, launch/observe/resume/stop job Codex, preserve evidence and clean up owned resources |
| Project cookbook | Describe the approved execution environment, runnable setup, dependencies, validation and cleanup |

The execution agent runs a separate Codex session inside the selected environment.
Its implementation and review subagents execute there too; the host planner is
separate. In a Docker-based cookbook, this is
a container, not a host subagent labelled as containerized. A separate job VM
can serve as the approved boundary without nested Docker.

The host Lead remains the human's point of contact. The execution agent can
coordinate implementation and reviews without the host Lead approving every
message. Codex's structured execution results carry decisions, final results and
genuine blockers across the execution boundary. Files
retain the proposed spec and actual validation/review evidence. No custom agent
messaging service or transcript parser is required.

## Go CLI And Distribution

Implement the host-side helper as one Go executable named `wranglr`. Distribute
the skills and role templates separately as a Codex plugin, not as guidance
embedded in the executable. Users do not need Go, Ruby or another language runtime
installed. Git and Codex are explicit prerequisites; host-side GitHub CLI (`gh`)
is additionally required for publication and CI observation.
Environment tools such as Docker Compose, SSH or LXC are prerequisites only when
selected by the project's cookbook. The Lead uses Git/`gh` for publication. The
execution environment does not need Wranglr installed merely because the host
uses it to launch execution.

Keep the command surface small:

- Bare `wranglr`: resolve the project and verify setup readiness. If setup is
  missing or incomplete, exit nonzero with "Project setup is required. Run
  `wranglr setup`." Do not launch Codex or switch to setup automatically.
  When setup is ready, launch interactive host Codex with the
  installed Wranglr Lead skill explicitly invoked and the selected project context.
  Starting the Lead is not authorization to implement or publish anything.
- `wranglr setup`: launch an interactive host Codex session with the setup skill
  to create, finish or repair the selected project's cookbook, then exit. It does
  not launch the Lead afterward.
- `wranglr fork SESSION_ID`: require the source Codex conversation UUID and use
  native Codex forking. Reject missing or malformed IDs before running readiness
  or Codex. Reapply the Lead skill and independent-fork instructions; require
  verified project setup just like bare `wranglr`. Forking never launches a job.
- `wranglr doctor`: check required tools, supported versions and selected project
  sandbox setup without starting paid model work or changing credentials. Reuse
  native Codex diagnostics where useful; do not recreate its auth/config debugger.

The Lead uses `wranglr job run`, `wranglr job status`, `wranglr job resume` and
`wranglr job stop` to launch, inspect, continue and stop a scoped sandbox job.
These are low-level operations, not the normal user workflow or top-level aliases.
Keep them documented under `wranglr job --help` for troubleshooting. The namespace
keeps them out of the ordinary workflow; it is not an authorization boundary.

Reserve top-level `wranglr resume` for a post-MVP command that reopens a host Lead
and reconnects it to an existing job. Do not ship it as a sandbox resume alias.

The CLI does not decide the engineering stages, approve designs/specs, judge
findings, or schedule agents. Those decisions belong to skills and Codex agents.
It checks mechanical boundaries such as job ownership, exact approved inputs and
reported revisions. No background service is required. The bare-command launcher
is a convenience around normal interactive Codex, not another agent supervisor.
Keep normal host permissions and native Codex model/configuration preferences;
never enable dangerous mode for the host Lead. Start a fresh Lead conversation by
default rather than silently resuming an unrelated session. The human can also
invoke the same Lead skill directly in an existing Codex conversation.

Do not implement a skill installer, marketplace, role registry or skill updater
in Wranglr. Codex installs the plugin through its native plugin/marketplace
commands and refreshes its Git-backed marketplace through native mechanisms.
Distribute the plugin through a Git-backed marketplace source that users add
directly in Codex. Consumer repositories need no plugin files. Local development
can use a checkout as the source. No hosted MCP server is required.

Submission to the official OpenAI marketplace is out of scope for these
milestones. Do not plan a manual submission phase or make a listing a release
gate. Revisit a listing separately after a few weeks of successful real-project use.

Record the CLI, Codex and plugin version/revision used by each job. Stage only the
selected plugin instructions/resources and role configuration into the job's
private environment using supported Codex discovery. Do not mount the host's
whole plugin cache. Preserve the job's selected bundle so a native plugin refresh
does not silently change a running or resumed job. Version compatibility is a
small declared contract, not a dependency resolver or lockfile framework. Missing
or incompatible resources require reconciliation rather than substitution.

Initially developers build the executable locally with Go and load the plugin
from a local source. Other users can run a supplied platform binary without Go.
Later publish versioned Linux/macOS binaries and checksums through GitHub Releases;
users install a verified binary and use Codex's normal plugin installation/update
flow. Document compatible versions. No custom binary self-updater or combined
CLI/skill update transaction is required for the first release. Never modify
unrelated skills/agents, global permissions, authentication or personal setup.

Use GitHub Actions for Wranglr's own CI from the first Go changes. Run formatting
checks, `go vet ./...`, `go test ./...` and a CLI build on pull requests and pushes
to the default branch. Use standard GitHub-hosted runners (`ubuntu-latest` and
`macos-latest`) for the public Wranglr repository. No larger runner or self-hosted
runner provisioning is needed for CI. Keep routine CI deterministic and
independent of Codex credentials, paid model calls and live sandbox setup.
Run the same checks locally when Actions is unavailable;
local results do not substitute for a required PR check.

Once the plugin package exists, run a separate `plugin-check` job on the
standard Linux runner for the same CI events. Validate each `SKILL.md`'s YAML
frontmatter, including a non-empty `name` and `description`, unique skill names
within the package, and no unfinished scaffold placeholders. Lint Markdown for
structural problems such as unclosed code fences and broken list nesting; do not
enforce line length, prose style or cosmetic formatting. Verify that local links,
referenced templates and files named in the plugin and marketplace manifests are
present. Do not check external link availability in PR CI.

Smoke-test installation from the local checkout into a temporary Codex home and
verify Codex recognizes the plugin, without logging in or making a model call.
These checks establish package integrity, not agent behavior. Test behaviors
such as human spec approval and fresh reviewer context in explicit live
acceptance runs, not on every Markdown edit.

Keep release automation separate from PR CI. A maintainer creates and publishes
a GitHub Release for the intended version. A GitHub Actions workflow triggered by
`release: published` builds the supported Linux and macOS binaries from that
release's tagged commit, generates checksums, and attaches the assets to the same
release. Saving a draft or pushing a tag alone does not trigger the build. This
flow requires release assets to remain editable after publication; immutable
releases would require building and attaching assets before publication instead.

GitHub Actions is not needed to build, install or exercise Wranglr locally, and
passing CI or cross-compiling is not a substitute for native, end-to-end acceptance.

## Skills And Project Setup

Package Lead, setup and execution-workflow skills with focused references,
templates and role instructions. Keep each `SKILL.md` short: state inputs, stages,
decision boundaries and which reference to load when needed. Do not inject the
whole playbook into every agent. Require explicit invocation for the autonomous
execution entry skill using Codex's supported invocation policy; a descriptive
match in an ordinary discussion is not execution or publication authorization.

For each ready implementation phase, the host Lead starts a fresh
native planner with a focused brief and normal host permissions. Use native
role/model preferences where configured; do not require role files in the
consumer repository. Use native Codex custom-agent roles for the job's
implementer and reviewers, including their model/reasoning settings. Codex handles spawning, messaging,
waiting and role context; Wranglr does not maintain a parallel agent registry or
message protocol. Role templates are plugin resources, not a claim that plugin
installation automatically registers custom agents. Stage selected role files
in supported Codex locations inside the private job environment and verify actual
discovery. Keep personal role/model preferences in native Codex configuration,
not a new Wranglr agent schema. Verify installed-version behavior: role settings
do not override the parent session's sandbox/approval boundary. Keep the execution
root's native conversation ID for external resumption; refer to its specialists
using the native handles Codex returns. A child handle need not be a UUID. Let
the resumed root send follow-ups rather than independently launching each child
with `codex exec resume` or discovering child IDs by parsing native history.

Personal model preferences use native Codex configuration. Project cookbook
selection and personal setup may override repository defaults, but cannot silently
override the approved scope or mandatory checks. An invocation records the actual
selected setup. Do not require committing Wranglr files to projects, or prescribe
a separate dotfiles repository.

Start the host Lead with `wranglr`, or invoke the Lead skill in an existing Codex
conversation. The Lead can discuss, research and develop a design before any job
is authorized. Requests such as "plan the next milestone" and "prepare a spec
for this phase" identify distinct steps. Resolve the
target repository, base, validation, budgets and publication authorization before
starting; ask only about material ambiguity, not routine process steps.

### Independent Lead Forks

Use `wranglr fork SESSION_ID` for related side work that benefits from the current Lead's
knowledge without adding the side job's detailed work to that conversation.
The owner supplies the source UUID. Codex owns the actual conversation fork;
Wranglr adds Lead entry guidance and the independent-work boundary. Keep normal
host permissions. Defer the session picker and do not copy transcripts.

The fork inherits conversation context, not ownership of the original Lead's
active jobs, approval records or implementation sessions. Its initial instructions
must explicitly ignore inherited requests to continue or manage that work. Confirm
the side task and target repository before creating new work. When execution is
requested, use a separate job record, checkout, branch and sandbox, with a separate
PR and explicit human approval of its own spec. Forking does not itself create
those resources, reset an existing job's budgets or authorize implementation.

Forks can be long-lived independent Leads. Closing or completing one does not
cancel, resume or block another. Reopen a Lead with native Codex resume using
that Lead's own session, not `wranglr job resume`. No
parent/child registry, automatic notification,
periodic reporting or cross-session message delivery is included. On request,
the Lead produces a concise handoff summary of changes, decisions, PR/commit
references, validation and implications for related work. The human chooses when
and where to paste it; receiving a summary is information, not new authorization.

## Interactive Project Setup And Cookbooks

### First Run And Setup Agent

The owner explicitly runs `wranglr setup` to create or repair the cookbook for
the repository's canonical local root. The setup agent helps author the files
rather than requiring the owner to write Dockerfiles or Compose by hand.
Bare `wranglr` never enters setup automatically: missing or incomplete setup
produces an actionable error directing the owner to `wranglr setup`.
The setup agent is a separate interactive Codex session on the host with a focused
setup skill and normal host permissions. Do not enable dangerous mode for this
discovery/configuration session. The existing host Lead need not be replaced.
`wranglr setup` returns its handoff and exits, whether setup succeeds, is cancelled
or remains incomplete. After successful setup, the owner can run `wranglr` to
start the Lead. Neither command implicitly authorizes a feature job.
A missing plugin/Lead skill is an actionable prerequisite error, not a reason to
start Codex without its role instructions or install resources silently.

The setup agent:

1. Reads applicable repository instructions, README, development/test documentation,
   package/build files and existing Docker, Compose or devcontainer setup.
2. Starts with the project's documented sandbox/development environment and
   confirms it is suitable with the owner. If none is suitable, suggests Docker
   Compose by default, without imposing it. Asks about missing dependencies,
   credentials, environment preference and required manual actions.
3. Writes the cookbook, its project config and any necessary Dockerfiles,
   Compose files and small setup/execution scripts. Use the project's established
   spec directory when clear; otherwise keep the default unless the owner selects
   another location. Reuse existing project assets where useful; inspect and
   test any adaptation rather than assuming devcontainer compatibility. Generate
   Docker/Compose files only when that is the selected environment; otherwise
   write the corresponding ordinary launch/setup instructions and scripts.
4. Reviews the planned commands and environment with the owner before setup
   effects, credential provisioning or live model checks. Provisioning a remote
   machine or making privileged host changes requires explicit owner approval.
5. Exercises startup/readiness, one representative validation command and a bounded
   Codex start/resume proof in the chosen environment. Verify how results return
   to the host and how owned execution is stopped. Disclose anything unverified.
6. Records the selected setup, tested inputs and outcomes, and whether the cookbook
   is ready or blocked by remaining manual steps. Stops temporary proof resources
   and returns a concise setup handoff. This does not authorize feature execution.

Setup is intentionally interactive; normal implementation jobs are not. The owner
approves the execution boundary once during setup rather than repeatedly approving
routine specialist commands. Auto-review is not the unattended job mechanism.
An explicitly supplied existing cookbook can be inspected and verified without
opening a second authoring session. `wranglr job run` reports missing/broken setup to
the Lead rather than silently starting interactive setup inside an unattended job.

### Cookbook Contents And Location

The cookbook describes how to enter/start the environment, prepare an independent
job checkout, launch/resume Codex, run dependencies and validation, expose/report
previews, collect commits/results, and stop only job-owned resources. Record which
files, paths, accounts and services belong to the environment. Its commands/scripts
are ordinary inspectable project setup, not a new infrastructure language.
The setup agent provides explicit runnable entry points for the CLI's small set
of job operations. The CLI invokes those approved commands and consumes Codex's
results; it does not infer commands from cookbook prose, branch on a provider
registry, or inject Docker commands into every job. Project-specific scripts can
call Compose, SSH or other existing tools without a new Wranglr backend.

Keep that agreement small: prepare the job, execute a Codex turn, collect files/
commits, and stop owned execution. The small project config identifies the approved
commands, paths and project settings; the cookbook explains them. Commands accept explicit job
inputs, preserve Codex's event stream separately from setup diagnostics, return
an exit status and provide a way to confirm shutdown in the actual job environment.
A lost SSH connection or exited host wrapper is not confirmation that remote Codex
and its writers stopped. Use argument lists and files/stdin rather than
interpolating prompts or model output into shell commands.
`status` reads the recorded process/result state, not a second workflow protocol.
Do not add a recipe language, provider inheritance, lifecycle callback graph or
environment scheduler. Setup exercises this same command agreement, not a
different set of demonstration commands that jobs never use.

Store repository-owned setup under `.wranglr/` at the repository root. Store
personal setup under `$XDG_CONFIG_HOME/wranglr/projects/<project-id>/`, defaulting
to `~/.config/wranglr/projects/<project-id>/`. Both locations use the same layout:

```text
cookbook.md
wranglr.toml          # approved commands, paths and optional project settings
compose.yaml          # when using Compose
Dockerfile            # when a custom image is needed
scripts/              # only the commands this setup needs
```

Derive the stable project ID from the canonical local repository root, not the
directory basename. Keep a small repository-to-cookbook mapping and verification
record; do not build a project database. Different local clones have separate
bindings unless explicitly associated by the owner. Setup outside a repository
asks for the target instead of guessing. Resolve setup-file paths relative to the
cookbook so files stored outside the source repository still work. `spec_dir` is
an exception: it is relative to the target Git repository root, with `docs/specs/`
as the default when omitted. Keep the setting out of tracked files when using
personal setup. Reject absolute paths and paths that escape the job checkout,
including through symlinks. Resolve and record the spec path for each job so later
config changes do not move an in-flight spec or change what the owner approved.

The owner explicitly selects and verifies a repository cookbook before its
commands run; the presence of `.wranglr/` does not grant trust. A personal setup
can override it by selecting the personal cookbook instead. Do not edit the source
project's development stack or commit generated setup into it without the owner's
approval. Secrets are supplied
separately, never written into the cookbook, generated images or tracked files.
Host job records, collected reports and delivery checkouts live under
`$XDG_STATE_HOME/wranglr/`, defaulting to `~/.local/state/wranglr/`, not in the setup
directory or consumer Git status. A local recipe can put job checkouts and private
Codex homes there too. A remote recipe records its corresponding remote paths and
transfers inputs/results explicitly; it does not require shared folders or the
same absolute paths on both machines. Preserve the job's environment-side paths
when resuming saved conversations unless an explicit reconciliation is needed.

`wranglr setup` can inspect and repair a cookbook after project changes. Preserve
local edits, show proposed changes, recheck affected behavior and leave existing
jobs on their recorded setup until explicitly reconciled. Setup verification is
not a promise of perpetual compatibility or a reason to automatically rewrite
the owner's files whenever a job fails.

Record the verified setup files/revisions. New jobs use the currently verified
selection; resumed jobs use their recorded setup, not a newly edited replacement.
Before launch, compare those selected files and run non-model readiness checks;
changed commands or a failed check require affected re-verification, not an
automatic paid setup session. A prior
successful setup does not authorize silently using subsequently edited commands.

### Environment Scope

The cookbook is the execution agreement, not a selection from built-in supported
providers. Docker Compose, a separate VM over SSH and LXC are environment
choices the setup agent can configure with the owner. If the Lead itself runs
on a VM, that VM is the host for this purpose. A separate checkout on the Lead's
host isolates Git work, not credentials; it does not qualify as a sandbox.

Readiness depends on the actual cookbook: verify its launch, result collection,
resume, validation and cleanup commands end to end before unattended use. A
familiar technology name or existing devcontainer file is not a readiness claim.
Unverified behavior remains a concrete setup blocker, not a missing provider to
implement. Do not build generic VM providers, fleet management or a sandbox SDK.
The owner chooses the acceptable environment; Wranglr records that choice rather
than attempting to certify every environment's security. Use Compose for the
initial end-to-end test fixture, not as a universal shipped recipe or a promise
that arbitrary Compose projects work without setup.

## Engineering Workflow

### 1. Design And Authorization

The human and host Lead establish intent and scope. Large work uses a design
document with named milestones that describe outcomes, constraints and how each
outcome will be verified. Number milestones `M1`, `M2`, `M3`, and so on, with
`M0` reserved for an optional proof of concept. A milestone may span repositories.
Leave phase boundaries and PR sequencing out of the initial design review. A
small fix can use a short written brief and go straight to a single phase spec.
Capture the approved input so execution does not rely solely on conversation.
Record the selected repository, base, intended branch, required checks, Git
identity, allowances and whether publication is authorized in one short run brief.
Resolve phase prerequisites before dispatch; do not start a scheduler.

For a written design, commit its approved contents on a dedicated design branch
before implementation planning. Push/create its design PR only when authorized;
the human merges. The Lead skill must require a topic branch and PR for all
tracked project changes, including documentation and initial README changes.
Never commit directly on or push directly to the default branch. If the repository
has no PR base branch, stop and ask the owner to establish one; do not bootstrap
it implicitly with the proposed changes. A run uses a recorded approved design
revision or brief, target repository/base and one intended delivery. It never
automatically executes every remaining milestone because one phase was authorized.
If implementation reveals a design or spec gap, preserve work and return the
decision to the Lead before deviating from the approved spec. Final Acceptance
checks that approved changes are reflected in the spec, design and any affected
downstream plans.

### 2. Phase Planning And Spec Approval

Start the milestone breakdown only after the owner explicitly approves the design
document in the Lead chat. A GitHub PR approval or merge does not replace that
approval. The host Lead breaks down the current milestone and agrees the breakdown
with the owner. Record the agreed phases under that
milestone in the design document on a topic branch. Use a fresh agent for a
second opinion only when the split warrants it; the Lead owns the breakdown.
Assign phase IDs such as `M1.1`, `M1.2`, and `M1.3`, including manual phases.
Give each phase a coherent outcome and explicit prerequisites. Use the fewest
implementation phases that still keep each PR small and independently reviewable
by agents and humans. Give each implementation phase one target repository.
Split cross-repository work at repository boundaries and record the interfaces
or merged changes that downstream
phases depend on. A small milestone may be one phase. Avoid both oversized PRs
and splits that leave a PR with no meaningful outcome to verify.

Milestone and phase IDs are project management labels. Use them in plans,
implementation specs, PRs and other planning records, not as explanations for
shipped behavior. In production code, comments, diagnostics, shipped skills and
user documentation, name the feature or behavior instead of referring to the
phase that introduced it. Runtime records may carry a caller-supplied phase ID
as metadata, and tests may use synthetic IDs when testing that metadata.

The owner may ask the Lead to record later milestones' breakdowns in advance.
Recording them does not authorize spec drafting or implementation.

Keep the recorded breakdown short: phase ID, outcome, target repository for code
changes, and dependencies. Do not duplicate the technical specs or track live
job status there. Each implementation phase has one spec and one intended new PR in
one repository. Write its spec only when the phase is ready, against the actual
prerequisite revisions. Independent phases may proceed when separately authorized;
approving one spec does not approve or start the rest of the milestone.

Keep the same planner through drafting, Lead review, and owner-requested
revisions for that spec. Close it once the owner approves the exact spec or
cancels the phase. When the next phase is ready, brief a fresh planner with the
recorded breakdown, relevant decisions and actual prerequisite revisions.
Normally wait until the preceding implementation is complete and its PR is
open; wait for the merge if the next phase depends on landed changes.
Separately authorized independent phases need not wait.

Use a **manual phase** when a human must act outside the implementation workflow,
such as creating an API key or configuring a service. Surface it early in the
plan, but place it where its dependencies require it, including mid-milestone
after an earlier PR lands. Record the action, the expected artifact or completion
confirmation, and which phases depend on it. When it is ready, the Lead asks the
human directly and waits without a timeout. A manual phase does not create a
spec, branch, PR, GitHub issue or sandbox job, and does not start an implementation
agent.

The human can point to the requested artifact or confirm the action is done.
Verify the outcome when the plan calls for a practical check; otherwise record
the human's confirmation in the phase plan. For credentials, ask for the secret
store location or a readiness confirmation, never the credential in chat, Git
or reports. Only dependent phases wait for the manual phase to complete; this
does not authorize dispatch of any other phase.

For a ready implementation phase:

Prepare an isolated host job checkout and branch from the approved source/base,
outside the human's working tree. The host Lead asks the phase planner to
inspect the repository and write the technical spec there. The planner starts
the milestone without inheriting the Lead's conversation and never changes
implementation files. It uses normal host permissions, not dangerous mode.
Project code or dependency checks
needed for research run through the cookbook in the approved environment, not
directly on the host. The spec includes scope, behavior, affected interfaces,
constraints, validation and acceptance criteria.
Write and commit it under the target project's configured `spec_dir` (default
`docs/specs/`). Agent roles, environment instructions
and Wranglr protocol details belong in skills/runtime instructions, not the
technical spec.

The planner returns the proposal directly to the host Lead. The Lead checks scope,
reviewability and completeness, and requests corrections within the agreed limit.
If the work no longer fits a small, coherent PR, revisit the phase plan before
requesting approval. The Lead presents the exact proposed spec with its readable file path,
a concise scope/validation summary and any unresolved decisions, and explicitly
asks for review and approval before implementation. An initial request to start
a phase, an approved design, or the Lead's own review is not spec approval.

Wait for an affirmative human response; silence is not approval and has no
response timeout. Requested edits return to the planner and Lead review before
the revised spec is presented again. Record the human's approval against the
exact spec bytes/hash and base in the job record. A later spec edit invalidates
that approval and requires review and approval of the revised contents.

Only after explicit human approval does the host Lead commit the spec on the job
branch and authorize its transfer for implementation. No implementation agent is
launched while approval is pending. Record the spec commit, parent/base and exact
spec hash. Once approved, continue the already-authorized workflow without another
routine launch confirmation; publication still follows its recorded authorization.
The cookbook transfers that committed branch into the sandbox using a Git bundle
or ordinary local Git transfer, without requiring a push. The sandbox checkout
starts at the same spec-only commit, preserving its history and branch identity;
do not recreate the spec in a second unrelated commit. The execution skill checks
the actual revision, spec bytes and clean tree before dispatching the implementer
with a minimal reference to the actual committed spec path. A mismatch returns a
blocker, not permission to repair or reinterpret approval silently.
No implementation starts against an unapproved or subsequently changed spec.
The host also checks that history when accepting delivery. This is an engineering
consistency check, not a claim that a full-permission model is technically unable
to violate its instructions. Do not build a capability-token or approval-service
system to disguise that distinction.

### 3. Implementation And Validation

The implementation agent works in the job's isolated checkout and commits its
candidate. It follows repository instructions and the approved spec, adding tests
proportional to the actual behavior and risk. Documentation changes are required
only by the project/spec or because affected existing documentation would be wrong;
they are not a universal requirement of using Wranglr.

If the approved approach turns out to be wrong or incomplete, the implementer
pauses the affected work and reports the evidence and proposed change to the
Lead. Ordinary implementation choices within the approved spec need no
amendment. When a change requires amending the spec, the Lead updates it or asks
a planner to draft the amendment. The human approves the exact
revised spec before the Lead records and commits it on the same topic branch.
Verify the updated approval and spec in the job checkout before resuming affected
work. Retain prior versions in Git and validate and review against the revised
spec. Do not silently deviate or amend the spec after the fact to justify work.

Run the declared tests, lint and other checks in the supplied environment. Retain
actual commands, exit status and logs bound to the candidate revision. Agent
claims and a clean Git status are not passing evidence. Repair failures within
the agreed allowance without weakening checks. An infrastructure failure is a
blocker to diagnose, not evidence that the code is correct or incorrect.

The execution agent checks the candidate against the approved spec before
requesting independent reviews. Keep one implementation writer; stop its edits
while another assignment inspects the candidate or a helper finalizes Git state.

### 4. Separate Review Assignments

Run these in order with distinct briefs and retained results, using native
custom-agent roles rather than a configurable Wranglr review pipeline:

1. **Complexity/proportionality:** unnecessary machinery, abstractions, dependencies
   or scope; identify a concrete simpler alternative and its tradeoffs.
2. **Correctness/safety:** required behavior, regressions and security boundaries.
3. **Test effectiveness:** missing meaningful coverage, duplication, brittleness
   and unnecessary execution cost. Never combine this with the correctness brief.

Use a fresh reviewer for complexity and another fresh reviewer for correctness.
The correctness reviewer may take the subsequent, separate test-quality assignment.
Fresh reviewers receive the approved inputs, base/candidate and focused brief,
not the Lead/implementer's conversation or previous review conclusions as a verdict.
Verify native delegation can provide that context boundary; where it cannot, use
a separate fresh Codex session in the job environment. Do not label inherited
context fresh.

Tell reviewers explicitly to continue through their entire assigned scope after
finding issues. There is no findings quota: three or four findings, or any other
count, is not a reason to stop. Report each distinct, evidence-backed finding
with impact and a suggested correction. Report what was covered and what could
not be reviewed; an incomplete pass is not a clean verdict. The execution agent
sends the findings to the implementer for
assessment, not as a list of mandatory edits. The implementer checks each finding
against the approved spec, code and evidence. It fixes only findings it agrees with
and that fit the approved scope. After making and validating those fixes, it
returns a response for every finding through the execution agent to the reviewer
who raised it: what changed and at which revision, or why it disagreed, with
supporting evidence. If no changes are warranted, it still sends the response.

The same reviewer verifies the fixes and considers the reasons for disagreements.
The execution agent records the final dispositions and reasons, including both
sides where a finding remains disputed. An implementer's disagreement alone does
not close a finding. Escalate unresolved material disputes to the host Lead with
both arguments rather than marking the review complete or repeating it broadly.
An instruction to review without editing is a behavioral rule, not a separate
filesystem security boundary between subagents sharing the same sandbox.
If the execution root can no longer continue a reviewer, give a fresh reviewer
the finding, the implementer's response and the current revision for targeted
verification; do not silently drop the finding or describe the replacement as
the original reviewer. A lost implementation
conversation requires a disclosed replacement/handoff through the host Lead,
preserving the existing candidate and correction history.

Structural redesign, conflicting requirements or a need to split delivery returns
to the host Lead. Material intent changes require the human. Do not hide replanning
in a fix prompt or implement a redesign merely because a reviewer suggested it.

No automatic unlimited review rounds. Later changes invalidate affected earlier
evidence; request focused re-verification within the existing budget, not broad
review from scratch after every commit. Escalate repeated contradictory findings
or exhausted allowances with the competing evidence and a recommended decision.

### 5. Draft PR And Final Acceptance

The execution agent returns committed results and reports. When publication is
authorized, the host Lead opens a draft PR as soon as it has checked the collected
candidate's base, head, destination and scope for publication. Do not wait for
full Lead acceptance or a separate local review by the owner. The draft gives
the owner a reviewable diff and starts CI; it is not an acceptance verdict.
The Lead reviews the complete delta against the approved inputs, review
dispositions and validation evidence. It does not rubber-stamp the summary.

The Lead runs required acceptance checks without asking the owner to run them or
to approve routine testing within the agreed environment and limits. Prefer
disposable fixtures with scripted owner decisions to test approval gates. Label
the decisions as simulated, verify the real behavior and resulting state, and
keep the fixture isolated from real work. Use an actual owner response only
when human interaction itself is what must be verified or a real decision is
needed. Ask for new access, credential use, or other effects that were not
authorized, and respect any sandbox approval prompt. A fixture decision never
authorizes work or publication for a real project.

During final acceptance, the Lead checks whether the work it is accepting changes
any downstream phase, using the actual diff and the implementer's handoff. The
implementer reports affected assumptions, interfaces or prerequisites; it does
not edit the phase breakdown. Once satisfied with the implementation, the Lead
updates the affected phases' outcomes, boundaries, prerequisites or acceptance
criteria before handing off delivery. Leave unaffected phases alone. The Lead
may ask a planner for a focused proposal if the change needs substantial
replanning, but owns the edits. If the change affects approved intent, outcomes
or constraints, get human approval and update the design itself too.

Include updates to the affected design or planning files in the implementation
PR when those files are in the same repository; do not require a separate
design-only PR for an approved in-phase change. For plans kept elsewhere, record
the impact and the required update in the handoff without expanding the PR to
another repository. Update only the downstream plan if a detailed spec does not
exist yet. If a downstream spec already exists and the change invalidates its
assumptions, flag it as stale and require updated contents and explicit human
approval before starting that phase. Escalate if affected work is already running;
do not silently change its approved scope.

Collect the committed branch into the dedicated host job/delivery checkout, never
the human's working tree. The original planning checkout can serve this purpose
once the planner is quiescent and its spec commit is confirmed; a second host
clone is not required. For remote execution, the cookbook returns Git objects
using ordinary Git transfer, such as a bundle, along with reports; it does not
require publication credentials on the job machine or manufacture a new commit
from a patch. Check the collected base/head and scope before running host-side
Git operations. Review the diff on the host; run project code/tests in the approved
environment, not accidentally on the host as part of final review.

Publication belongs to the host Lead, not the execution agent. For every recipe,
publication credentials remain with the host Lead and are not provisioned into
the job. If publication was not authorized, return the accepted candidate and
handoff without pushing or creating a PR; this is a valid unpublished delivery.
The initial draft includes an actual summary, checks completed so far, pending
validation or known limits, and a commit permalink to the current approved
implementation spec. The Lead updates that same draft as acceptance proceeds.
Do not link to the file on the branch: that URL stops working when the file is
removed.

After implementation and other PR changes are complete, remove only the job's
implementation spec in a standalone final commit. Set the description's spec
permalink to the deletion commit's parent so it shows the final approved bytes,
including any amendments. Verify the link still resolves. Never delete other
specs or the design. If later fixes are needed after deletion, keep the PR in
draft, restore the last approved spec as part of the repair, and repeat cleanup
and update the link without force-pushing or rewriting published history.

Observe required CI and use bounded repair for actionable failures. Re-run checks
affected by cleanup or repairs against the final head. Missing Actions capacity
is a disclosed blocker, not a pass or reason to change billing. When the
final-head gates pass, hand the draft back to the human who owns the design or
brief, with the PR link and check results. Only that human marks it ready for
review, signaling their acceptance before broader review. The Lead never marks
it ready or requests broader review on their behalf. The human retains merge
authority. No unsolicited automation comments, agent identities or branding
appear in the PR or commits.
Use the owner's explicitly configured Git author/committer identity.
Before committing or pushing, verify the destination is the intended topic branch,
not the default branch. Check current PR/branch state and the target branch. Never
force overwrite external work or silently rewrite a running job's base. Routine merge
conflicts or CI failures can return to the implementer within the existing repair
allowance, followed by affected validation/review. After any repair, repeat
collection and host acceptance against the new exact head before pushing; an
earlier delivery checkout or approval does not cover new commits. Reconcile the
job checkout with any accepted external changes before dispatching its writer.
Changed architecture, ambiguous conflict resolution or exhausted repairs returns
to the Lead/human. The host retains responsibility for waiting on CI and
delivering the final PR state.

## Execution Environment And Credentials

Use an independent clone initialized from the approved source/base, not the
human's working tree or writable Git metadata. Each job has its own branch and
dependency state; Compose jobs also have a distinct project name and stack. Stage
the recorded plugin bundle and native role files at launch rather than downloading
a mutable latest version during an assignment.

Full-permission execution is allowed only in the environment explicitly approved
in the cookbook. For a Compose-based cookbook, the image contains Codex and
project tools, without a baked-in checkout or credential. Mount only the job's
selected files/state, not the Docker socket, host SSH keys/agent, publication
credentials, broad home directories or the host Lead's full Codex home. Native
subagents share that job's access; role names do not create additional sandboxes.

A separate VM dedicated to jobs can be the execution boundary. If the Lead and
job use the same machine, including a VM, the job still needs an isolation
boundary that prevents access to the Lead's files and credentials. In particular,
exclude Git credential helpers, SSH keys and agent sockets, and GitHub tokens.
Check the actual access in setup; a different working directory or cleared
environment variables alone do not meet this requirement.

Wranglr development may explicitly bypass its sandbox requirement in a test
harness for disposable fixtures without real host or publication credentials.
Treat this as dangerous test mode, not a cookbook setting or a production CLI
option. Never select it automatically when a sandbox is missing or unavailable.

The setup cookbook establishes the Codex login/provisioning method. When reusing
selected host authentication, provision it into a private per-job Codex home,
preserving the conversation/index state needed for resume without copying
personal history, hooks, unrelated plugins or configuration. Stage the selected Wranglr bundle
separately, using mounts or explicit transfer as appropriate. Never overwrite
host auth from job credential state. Authentication expiry goes to the Lead, not
an automatic account or billing-method change.

The cookbook owns dependency startup and preview ports; for Compose, use its
service definitions and actual port mappings, not a separate port configuration.
Stop job-owned previews/services on stop or human-wait, leaving shared owner
infrastructure alone. Record access, exposure and resource bounds once in setup;
do not repeatedly reopen the owner's accepted environment decision during routine
execution. Secrets and runtime artifacts stay out of reports and Git.

## Helpers, Evidence And Recovery

The Go CLI provides small mechanical helpers, not an orchestration platform.
It creates isolated work, launches/observes Codex, preserves evidence
and stops owned resources. The Lead uses ordinary Git/`gh` commands for host-side
acceptance and publication rather than a new publication engine. Use bounded
`codex exec` turns and `codex exec resume` with the recorded conversation ID for
the Lead/job transport. The CLI invokes the cookbook's verified entry points to
run these commands in the selected environment, without assuming Docker or local
filesystem paths on a remote machine. The cookbook provides the transfer steps
needed for inputs and results. Use `--json` for progress/session events,
`--output-schema` for the final result shape and `--output-last-message` to retain
that result. Keep the original stderr and process exit status. Do not parse
terminal text, scrape native history files, reconstruct Codex's conversation tree,
or ask the agent to implement another completion-report transport.

Define a small result schema identifying the outcome, candidate/spec revision or
path, evidence references and decision/blocker when relevant. Preserve review
dispositions and real command logs as supporting files, not a bespoke event
protocol. Schema-valid output only establishes shape; independently check paths,
Git revisions and actual validation evidence. Missing/malformed output, a failed
process or an incomplete turn is not a successful job.

The host Lead invokes these commands through its ordinary shell tools. At a host
approval boundary, job Codex reports and exits; the Lead supplies its
decision in a subsequent resume turn. Process exit preserves conversation state
and does not imply successful completion or job finalization. Resume by exact
recorded ID, never `--last` for concurrent jobs, and verify the restored working
directory and permissions remain in the recorded execution environment. Do not
resume a dangerous job on the ordinary host merely because its original sandbox
is unavailable; a different environment requires an explicit setup decision.
Resume the execution root and let native delegation continue its saved children.
Directly resuming a child as a separate CLI session is not required or assumed.

App-server can provide streamed events, steering and approval handling over
stdio without a network service. It is deferred until an observed requirement
cannot be met cleanly by `exec`/`resume`; do not implement both transports now.

Each job has a private directory outside Git containing approved inputs/setup,
branch/base/candidate, native conversation identities, stage/checkpoint, budgets,
review reports, validation logs and publication result. Small files are enough;
do not add event sourcing, a database or a generic state-machine framework.
Reports identify whether work completed, needs a Lead decision, is blocked or
failed. Host helpers check reported revisions and Git state before publication;
job reports are evidence to inspect, not trusted executable instructions.

Use an exclusive job lock and one active writer. Before retrying after an
interruption, inspect actual processes, saved context, checkout and remote effects.
Preserve attempts and consumed allowances. Never create a duplicate writer or PR
because an acknowledgment was lost. If safe reconciliation is unclear, stop with
an actionable explanation rather than claim exactly-once recovery.
Scope the CLI lock to the controlling host and one job record. It serializes
launch/resume/stop operations, but does not prove remote processes have stopped;
the cookbook must establish that before a replacement writer starts. Multiple jobs
can run in parallel with separate work/state, but controlling the same job from
several machines is not an initial requirement. Do not build distributed locking.

The host Lead must actively observe/wait during an unattended run; a skill cannot
schedule its own future turn. The job execution process handles routine
stages until a host approval boundary or completion, then exposes a durable
handoff. Human-wait preserves progress without an automatic human-response timeout.
The normal CLI invocation waits for a turn's result and lets the Lead inspect
progress while waiting. Do not depend on a detached shell task to wake an idle
Lead later. In the MVP, reopen a closed Lead with `codex resume` and ask it to
recover the job. The Lead checks recorded and actual state before deciding whether
to collect a completed result, keep observing, or call `wranglr job resume`.
Unattended execution is not a promise of a persistent background service. At a
host handoff, quiesce native subagents before returning the final result so the
host never inspects or publishes a branch a hidden writer is still changing.
Use a simple owner-configured desktop notification when available; lack of a
notification client does not imply the human saw the question.

Native lifecycle hooks are optional conveniences, not required workflow stages.
A narrowly scoped hook may restore a short checkpoint or flag a missing result,
but explicit CLI checks remain authoritative when a hook is unavailable, skipped
or untrusted. Hook definitions need the user's trust and must not be silently
enabled globally. Do not use `Stop`/`SubagentStop` hooks to restart review cycles,
extend budgets, approve findings or keep execution running indefinitely. The
initial proof does not require hooks; add one only for a demonstrated need.

Use explicit finite spec-correction, validation-repair, review-correction and CI-
repair allowances. Initial defaults are two correction attempts per category and
four hours of active job time, excluding human-wait. The host Lead can select
different bounds in the authorized run brief; execution cannot silently extend or
reset them. Mechanical read-only observations are not new correction attempts.
One attempt is a dispatched correction assignment, potentially covering several
accepted findings, not each individual finding or shell command. Classify it by
its trigger without charging it to multiple categories: planning changes use
spec correction, failed local checks and routine integration conflicts use
validation repair, review findings use review correction, and post-publication CI
failures use CI repair. A repair must still run its required validation. Bound
each execution turn by the remaining active-time allowance; a process timeout is
an interruption to reconcile, not permission to start a fresh budget.
Measure active time as elapsed host planning assignments plus cumulative elapsed
top-level sandbox execution turns. Concurrent subagents are not charged again;
gaps waiting for Lead approval or human decisions are excluded. Carry planning's
consumed allowance into sandbox execution rather than starting a new budget.
Retain simple counts and elapsed durations in the job record, not
per-agent accounting or a budget service. An ambiguous interruption needs explicit
reconciliation of elapsed time, not a fresh allowance.

Keep specialists' native contexts available while corrections/verification remain
pending; this does not require separate long-lived OS processes. Preserve histories
and use supported native lifecycle controls when finished; do not invent child
close commands when the installed delegation interface does not expose them.
Confirm execution is quiescent and stop/remove owned disposable
resources once no assignment needs them. Follow cookbook ownership: an owner VM
or shared service is not disposable merely because a job used it. Keep saved commits,
reports and conversations for an explicitly authorized PR follow-up. A follow-up
reconciles the current open PR/head before resuming implementation; a merged PR
requires new work, not silently reviving its writer.
Remove disposable copies of authentication when finalizing a job. Re-provision
selected authentication through the cookbook if a later authorized resume needs
it; do not retain copied credentials merely to preserve conversation context.

No terminal UI integration is required. Clean up temporary UI resources created
for manual testing when finished, without closing unrelated sessions or independent
jobs. Saved context, not an empty terminal, supports future reuse.

## Delivery Milestones

These milestones define outcomes and acceptance gates. After design approval,
the Lead records the phase breakdowns here and maintains them during final
acceptance. All implementation phases below target `Herd-OS/wranglr`.
They do not authorize implementation or replace individual specs. The
pre-implementation experiments recorded below are evidence, not delivery work.
Do not create phases or specs to repeat them.

### M1. Package Skills, Interactive Setup And Planning

Make Wranglr usable from a local Go build and a natively installed Codex plugin.
Include the topic-branch and PR rule in the Lead skill and verify that a missing
PR base does not cause the Lead to commit or push directly to the default branch.
Provide explicit cookbook setup and verification, `doctor` without model calls,
and normal-permission Lead launch, direct skill invocation and native forking.
Missing or stale setup and missing skills must produce actionable errors, not
implicit setup or execution. Verify fork independence and manual-only summaries.
Establish GitHub Actions CI with the first Go code. Verify it runs the documented
checks on standard GitHub-hosted Linux and macOS runners for pull requests and
default-branch pushes without model credentials or a manual runner setup phase.
Add the Linux `plugin-check` job when the plugin is first packaged: validate
metadata, Markdown structure and local references, and verify a local install
without authentication or inference.

Verify personal setup and repair without consumer Git changes, using projects
with and without a documented development environment. Check canonical project
bindings (including same-name repositories), XDG paths, preserved local edits,
selected prerequisites, and cookbook operations with local and remote paths.
Verify explicit selection of repository-owned `.wranglr/` setup and personal
override without trusting repository commands merely because the directory exists.
Verify the default and configured `spec_dir`, reject paths outside the checkout,
and confirm the selected path survives approval, sandbox transfer and resumption.
Test the small command agreement with stubbed cookbook entry points, including
argument handling, stdout/stderr separation, exit status and invalid results.
Verify normal job launch rejects a checkout-only environment on the Lead's host
and never falls back to unsandboxed execution.

Verify that the Lead's design guidance uses numbered milestones, and that the
Lead records numbered phases only after design approval. The Lead can plan an
approved milestone across repositories, then delegate a spec for one ready phase
in its isolated host checkout. Exercise human review,
revision and approval before the spec-only commit and sandbox transfer. Preserve
the approved input bindings, selected plugin/role bundle and consumed allowances
across transfer and resumption. Verify that pending or rejected approval, edited
specs and unexpected revisions cannot start an implementation writer.
Exercise a mid-milestone manual phase with a preceding PR and a dependent
implementation phase. Verify the Lead asks the human directly, accepts the
expected artifact or confirmation, and creates no issue or sandbox job for it.
Verify that the same planner handles spec revisions through approval and then
closes. When the next phase is ready, verify that a fresh planner uses the
recorded breakdown and actual prerequisite revisions.

**Agreed phases:**

| Phase | Outcome | Prerequisites |
| --- | --- | --- |
| M1.1 | Buildable Go CLI, native Codex plugin and hosted CI for both. | Approved design and PR base. |
| M1.2 | Verified cookbook setup and repair, `doctor`, and native Lead launch and fork. Confirm the cookbook command agreement. | M1.1 merged. |
| M1.3 | Lead-guided phase planning and spec approval in an isolated host checkout. Exercise a manual phase with a fixture. | M1.2 merged. |
| M1.4 | Transfer the exact approved commit into the sandbox and run a bounded readiness turn. Guard launches against duplicate or ambiguous active runs before a writer starts. | M1.2 cookbook agreement and M1.3 approved handoff merged. |
| M1.5 | Inspect, resume and stop bounded sandbox jobs using recorded state. Reuse the M1.4 guard for resume and stop. | M1.4 merged. |

**Gate:** explicit `wranglr setup` can produce a verified personal cookbook without
the owner writing environment files or modifying project Git. Bare `wranglr`
then opens a correctly instructed host Lead with verified setup, or reports the
setup prerequisite without switching commands. Given an approved milestone, the
Lead can propose small, single-repository deliveries and bring a ready phase's
spec to human review. Only explicit human approval permits its commit and
implementation handoff, without manual prompt relaying.

### M2. Complete Implementation And Focused Reviews

Turn an approved spec into a committed candidate with one writer, measured
validation and bounded repairs. Keep complexity, correctness and test-quality
reviews separate, with revision-matched evidence, reasoned dispositions and
targeted verification. Verify a reviewer continues through its assigned scope
after finding several issues and reports any incomplete coverage. Exercise a
real defect and an unjustified suggestion in
the same review: verify that the implementer fixes the defect, explains why it
did not act on the suggestion, and the original reviewer receives both responses.
Check that an unresolved material dispute reaches the host Lead. Verify that correction allowances count assignments,
not findings, and survive resumption. Escalate structural changes to the Lead.

| Phase | Outcome | Prerequisites |
| --- | --- | --- |
| M2.1 | Run implementation with one writer, collect a committed candidate with revision-bound validation evidence, and exercise bounded validation repair. | M1.5 merged. |
| M2.2 | Run the three focused review assignments in order with the required native context boundaries. Collect revision-bound findings and coverage; incomplete coverage cannot pass. | M2.1 merged. |
| M2.3 | Resolve findings with reasoned implementer responses, targeted verification, and durable correction limits. Hand unresolved disputes, structural changes and exhausted allowances back to the Lead. | M2.2 merged. |

**Gate:** the host Lead receives a reviewed candidate or a precise preserved
blocker. Repeated findings cannot create an unlimited automatic review loop.

### M3. Deliver PRs And Recover Safely

Deliver accepted work locally when publication is not authorized. Otherwise,
open a host-published draft PR after checking the candidate for publication,
then finish Lead acceptance and final-head CI on that draft. Verify that the spec
permalink points to the deletion commit's parent and shows the final approved revision
even when there were spec amendments. Verify that the Lead leaves the PR in
draft even after CI passes. Exercise unexpected revisions,
external branch changes, in-scope conflicts and bounded CI repair. Recollect
and accept each repaired head before pushing; leave readiness and merging to the
human.
Exercise an unexpected implementation change that affects a downstream phase.
Verify the implementer reports the impact. The Lead updates the relevant phase
breakdown during final acceptance, flags a stale spec when one exists,
and includes same-repository design updates in the implementation PR without
writing specs for phases that are not ready.

Verify explicit recovery around approval and publication, including human-wait,
notifications, preserved allowances and PR follow-up. Test interruption with an
uncommitted edit and loss of SSH while a turn is active. Preserve available work
and establish writer quiescence before retrying; report uncertainty as a blocker.
Exercise two independent jobs with isolated resources, and verify cleanup removes
copied credentials without losing resumable context or stopping shared infrastructure.

| Phase | Outcome | Prerequisites |
| --- | --- | --- |
| M3.1 | Collect the exact reviewed candidate on the host, open an authorized draft before full Lead acceptance, and reconcile downstream plans and the final spec permalink before handoff. Support unpublished delivery. Leave PR readiness and merge to the human. | M2.3 merged. |
| M3.2 | Verify final-head CI and handle ordinary conflicts, external revisions and bounded CI repair. Recollect and accept each repaired head before publication. | M3.1 merged. |
| M3.3 | Recover interrupted work or ambiguous publication without duplicate writers or PRs. Exercise human-wait, notifications and resuming an authorized PR follow-up. | M3.2 merged. |
| M3.4 | Verify independent jobs can run in parallel and that finalization removes owned resources and credentials without losing resumable context or stopping shared infrastructure. | M3.3 merged. |

**Gate:** after approving the implementation spec and authorizing publication,
the human can leave and return to a draft PR for their review or an actionable blocker, with
no leaked execution resources or duplicate PR.

### M4. Real-Project Acceptance And Distribution

Exercise the binary and native plugin on Linux and macOS without a language
runtime dependency, including a real project with only personal setup. Verify
native plugin install and refresh, actual job-side role discovery, and preservation
of existing job bundles and user configuration when resources change or are missing.
Verify that publishing a GitHub Release triggers Actions to build from its tagged
commit and attach the versioned platform binaries and checksums to that release.
Make compatible plugin versions available from the Git-backed source. No official
marketplace submission or listing is needed to complete this milestone.
Document setup and repair, cookbook and auth selection, invocation, recovery and
limitations. Release automation must not make Actions a local build dependency
or introduce a custom updater.

For real-project acceptance, use a known-good Wranglr build to deliver a small
follow-up PR to Wranglr itself. One candidate is a read-only recovery summary in
`wranglr job status`: help a reopened Lead tell whether the original job is still
running, has a result to collect, or needs reconciliation before it can continue.
Report uncertainty rather than guessing. This is an example, not a release
dependency on automatic Lead reconnection, top-level `wranglr resume` or App
Server. If the status output already meets that need, pick another small real
change. Still verify personal setup without committing Wranglr files to a consumer
repository.

| Phase | Outcome | Prerequisites |
| --- | --- | --- |
| M4.1 | Publish tagged Linux/macOS binaries and checksums through GitHub Releases. Verify native installation without a language runtime, Git-backed plugin installation and refresh, compatible versions, and documented setup and recovery. | M3.4 merged. |
| M4.2 | Deliver a small Wranglr follow-up from personal setup through human PR review without manual agent handoffs. Exercise native job-side role discovery, preservation of existing bundles and owner config, and report any operational limits. | M4.1 merged. |

**Gate:** complete one real feature through human PR review without manual agent
handoffs. Document actual interruptions and unresolved limits. Keep ordinary tests
deterministic; live model/Docker acceptance is explicit, not required for every
unit-test run. Use focused tests for each real boundary/failure, not combinatorial
matrices of every role, stage and environment. HerdOS adoption is separate work,
not a Wranglr release gate.

## Post-MVP Follow-Up: Unattended Milestone Runs

Add an explicit milestone run that lets the owner approve work in advance and
return to a stack of draft PRs. This is a follow-up after the MVP, not an M1-M4
deliverable or release gate. Ordinary single-phase planning remains unchanged.

Start with one sequential stack in one repository. Before starting, the owner
reviews the phase order, approves the exact specs for the phases that can be
defined in advance, and authorizes draft publication. Approval covers the
recorded scope and dependencies, not implementation changes that have not
been seen. Record which phases are authorized; do not invent or approve missing
specs during the run.

The first draft targets the project's base branch. Start each later phase from
the preceding phase's accepted commit and target its branch in the draft PR
so the diff shows only the later phase's work. Before dispatch, the Lead checks
that the actual predecessor changes match the approved spec's assumptions.
Continue if they do. If an amendment, manual prerequisite, or other decision
requires the owner, pause the dependent work and leave completed drafts intact.
Routine validation and review repairs use the existing bounded allowances.
The owner still marks PRs ready and merges them.

Return the draft links, CI status, and the exact point and reason for any stop.
The machine running the Lead must remain awake. Reuse existing job state and
recovery rules; do not add a background service, parallel scheduler, or
automatic stack rebasing in the first version. This is a candidate to build
using Wranglr once the MVP works.

## Acceptance And Remaining Verification

The defining outcome is an approved input becoming a trustworthy PR with minimal
human babysitting, not a particular number of agents or a particular UI layout.
Keep the architecture only as complicated as the observed workflow requires.

The completed pre-implementation experiments below establish the core assumptions:
fresh subagent context, native roles and model settings, structured results and
events, session resumption, authentication reuse, and cookbook-driven transfer
and execution. They do not replace verification of the actual generated Compose
recipe or packaged helpers. M1 verifies plugin
packaging, private job-side discovery and setup authoring/verification without
relying on unproven automatic role registration. These are technical proof obligations, not permission
to relax review independence or change the approved execution environment. A failed
proof returns a concrete design decision to the Lead before
dependent implementation proceeds.

### Completed Proof Of Concept

A disposable check on 2026-11-26 used Codex CLI 0.172.0 with private configuration
and selected saved CLI authentication. Native local-marketplace plugin installation
worked both inside Docker and on the host. On the host in read-only mode, the
custom reviewer loaded its configured model/reasoning and plugin skill. Its fresh
`fork_turns: none` assignment did not inherit a synthetic parent-only memory marker.
The root resumed by its original ID and successfully continued the original child
through `/root/proof`, recovering both conversations' memory markers. Direct CLI
resume of the child's saved UUID failed with a multi-agent v2 parent-resume error;
the workflow therefore uses root resumption, not independent child CLI sessions.

Docker bridge HTTPS timed out on both default and dedicated bridges, while host
networking worked. The host's outbound route used a Tailscale exit node; the
precise forwarding/firewall cause was not established. A scoped Linux host-network
retry completed model calls with the selected saved login, loaded the role/skill,
recreated the container and continued the original child through the resumed root.
This is a verified test configuration, not a portable networking default or a
repair to bridge networking. After the owner disconnected Tailscale, the same
checks also passed on Docker's ordinary bridge, without published ports or host
networking: selected-login model calls, role/skill loading, fresh-context check,
container recreation and root-mediated continuation of the original child.
Both parent and child markers matched in that bridge retry. This establishes
the previously blocked container compatibility checks in this local setup, not
the exact cause of the earlier forwarding failure.

The earlier host-network Docker root returned an incorrect synthetic parent memory
marker even though the original input remained in its saved history; its child
recovered the correct child marker. Do not equate a schema-valid result or session identity with accurate
agent recall. Approved specs, revisions and decisions come from explicit artifacts,
not memory.

A second disposable fixture exercised the engineering workflow on ordinary Docker
bridge networking. A native planner proposed a self-contained Go implementation
spec; the host Lead inspected and approved its exact hash and base revision.
After container recreation, the resumed execution root committed those exact spec
bytes first, delegated implementation to a native specialist, and completed
separate complexity, correctness and test-effectiveness assignments. Complexity
and correctness used different fresh reviewers; test effectiveness was a separate
assignment to the correctness reviewer. All three reported no actionable findings.
The host Lead independently inspected the code and reran formatting, tests, race
tests, vet and additional acceptance cases inside the container; all passed.
The clean committed branch transferred through a Git bundle into a dedicated
delivery checkout and pushed to a disposable local bare remote.

A follow-up seeded a real stable-order regression. A fresh reviewer independently
identified it and reproduced failures; the execution Lead accepted the finding
and routed it to the original implementer. After validation and a single fix
commit, the host deliberately killed the container while the implementer was
still executing a checkpoint command before completion reporting. The resumed
root continued the original implementer and the same reviewer in a replacement
container. They reconciled the interruption and verified the fix without a
duplicate commit. Independent uncached normal/race tests, vet and additional
acceptance checks passed. This covers interrupted completion after a commit,
not every possible failure during an uncommitted edit.

A human-decision probe returned a persisted blocked result for an ambiguous new
feature without editing code or leaving an active model turn waiting. After the
host stopped the container, the owner selected one of the pending options. A
replacement container resumed the same root and original planning specialist;
the specialist incorporated that answer accurately without expanding its scope.
The original pending record was preserved, the resolution was recorded separately,
and the repository revision and clean working tree remained unchanged. This tests
the decision handoff and continuation, not production notification delivery.

An SSH-only probe used an unprivileged Ubuntu 24.04 Incus container with no
host-folder mounts. Provisioning installed SSH/Git and copied Codex CLI 0.172.0,
a Go toolchain, selected login and a Git-bundled fixture into the environment.
Runtime operations used SSH/SCP with a disposable key, pinned server host key and
no agent forwarding. A native specialist implemented a small approved fixture
spec, validated and committed it. After Ubuntu restarted, the same root resumed
and continued the original specialist without duplicating its commit; a different
fresh specialist reviewed the result. Independent uncached normal/race tests,
vet and acceptance checks passed. A Git bundle returned over SCP and cloned into
a clean host delivery checkout at the exact candidate revision. No GitHub push
or PR was performed. This verifies an SSH execution recipe, not an Incus provider
or a requirement to install Incus for Wranglr.

Provisioning exposed host-specific prerequisites: Incus needed root subordinate
UID/GID ranges, and UFW needed scoped DHCP/DNS/outbound allowances for its bridge.
A private DHCP reservation supplied a stable SSH address. Cookbook preparation
must establish connectivity and required toolchains before model execution;
these checks do not justify a generic network manager or firewall automation.

A targeted host-planning probe verified the selected planning boundary. A fresh
native host subagent wrote only a technical spec in an isolated job checkout.
The Lead reviewed one scope/test simplification, approved the corrected bytes and
made a spec-only commit. A Git bundle transferred the branch into a fresh Docker
checkout without sharing the host checkout. Independent Git/hash checks and a
fresh implementation specialist confirmed identical HEAD, parent, branch and
spec bytes with a clean tree. The specialist returned readiness without edits or
implementation. This tests the changed handoff, not another full implementation
cycle or an already-built Wranglr helper.

An interactive native fork of the actual design conversation accepted explicit
independent-Lead startup instructions and retained the current project decisions.
The fork used a distinct native session ID, did not continue inherited work or
reuse approval, and produced a manual summary only when requested. After its
terminal process exited, native resume restored the same independent role and
no-reporting boundary. This checks native context/behavior with temporary prompt
instructions, not technical enforcement of authority. The production Lead skill,
`wranglr fork SESSION_ID` wrapper remains M1 acceptance work. No transcript
parser, custom fork implementation or automatic reporting was needed.

These checks establish mechanics with a temporary skill and handwritten test
harness, not an implemented Wranglr CLI. Real GitHub publication, CI and macOS
acceptance require separate evidence. Interruption during uncommitted edits,
active SSH transport loss and the packaged workflow remain acceptance checks in
the delivery milestones above. Reports and histories are retained privately outside Git;
temporary resources and copied authentication are removed when each experiment finishes.

## References

- [Codex subagents](https://learn.chatgpt.com/docs/agent-configuration/subagents):
  native delegation, role configuration and inherited permission boundaries.
- [Codex CLI reference](https://learn.chatgpt.com/docs/cli/reference): supported
  execution and resume interfaces; verify against the installed version.
- [Non-interactive execution](https://learn.chatgpt.com/docs/non-interactive-mode):
  JSONL events, schema-constrained final output and saved-session resumption.
- [Building skills](https://learn.chatgpt.com/docs/build-skills): progressive
  disclosure, native discovery and explicit invocation policy.
- [Plugin packaging](https://developers.openai.com/plugins/build/plugins): personal
  and Git-backed marketplace distribution of the engineering skills/resources.
- [Hooks](https://learn.chatgpt.com/docs/hooks): optional lifecycle integration,
  trust requirements and continuation behavior.
- [App-server](https://learn.chatgpt.com/docs/app-server): deferred programmatic
  transport if bounded execution proves insufficient.
