# M1.2: Verified Cookbook Setup and Native Lead Launch

Target: `Herd-OS/wranglr`, branch `feat/m1-2-cookbook-setup-and-lead-launch`,
base `dff89b09bca1c12551f3e9c0d6cb8fa612e8f465` (M1.1 merged). Deliver one PR
against the [approved design](../designs/wranglr.md). Make setup and repair usable
for a real project, then use the verified selection to start or fork a native
host Lead. Define and exercise the cookbook agreement using setup proofs only.
No live validation was performed during planning. The live checks below are
bounded implementation acceptance checks, not prerequisites to spec approval.

## Command Behavior

| Command | Behavior |
| --- | --- |
| `wranglr setup` | Resolve the canonical Git root and open a separate interactive host Codex session with the installed `$wranglr-setup` skill explicitly invoked. Outside a repository, ask for the target rather than guessing; if no target can be obtained, fail actionably. Allow create, finish, repair, or inspect/reverify an existing cookbook in that session. Return the setup outcome and exit, including on cancellation or incomplete setup; never start the Lead afterward. |
| `wranglr` | Resolve the root, check verified setup and non-model readiness, and open a fresh interactive host Codex conversation at that root with `$wranglr-lead` explicitly invoked and the recorded project selection supplied as context. Missing, unverified, stale, or unready setup exits nonzero with ``Project setup is required. Run `wranglr setup`.`` and, when known, the cause. Never enter setup implicitly. |
| `wranglr fork [SESSION_ID]` | Apply the same prerequisites as bare `wranglr`. Use native Codex fork for the supplied ID or its native picker when omitted; cancellation starts nothing else. Supply the verified project context, explicit Lead invocation and independent-work guidance as startup context in both forms. Do not use `--last`, select a session on the user's behalf, copy transcripts, or silently fall back to a fresh Lead. |
| `wranglr doctor` | Report Git and Codex availability and supported versions, required installed skills, selected cookbook trust and freshness, and the selected recipe's prerequisites and non-model readiness. Return nonzero with targeted remediation for failed checks; do not execute unverified recipe commands. Do not launch an interactive session, start a model turn, change credentials, or start/provision the environment. Do not require `gh`, Compose, SSH, or other optional tools globally. |

Keep existing `-h`, `--help`, `--version` and unsupported-argument behavior;
update usage for the commands above. Help and version remain independent of Git
and Codex. Use the native installed plugin and local, non-model checks for skill
availability; a marketplace catalog entry alone is not enough. Missing, disabled,
or incompatible skills must fail actionably before interactive launch, not trigger
installation or an unqualified session. Keep the M1.1 Codex `0.172.0` baseline
unless the required native behavior shows it is insufficient. Invoke Git and
Codex through argument lists, keep terminal I/O interactive, and honor native
model/config preferences without opting into dangerous mode or changing global
configuration. Direct `$wranglr-lead` invocation in an existing native session
remains available without a launcher preflight and grants no new authorization.

The fork inherits context, not authority over the original conversation's jobs,
approvals, or implementation sessions. Its startup guidance must explicitly say
to ignore inherited requests to continue or manage that work and confirm the side
task and repository before acting. Forking creates no job, branch, or PR; a fork
summary is produced only on request and is not authorization. No registry,
automatic report, notification, or reconnection command is added.

## Setup Selection and Verification

- Resolve the Git top-level directory and canonicalize aliases such as symlinked
  paths. Derive the stable project ID from that root, not its basename. Separate
  clones, including same-name repositories, receive separate bindings by default.
  Store personal files in `$XDG_CONFIG_HOME/wranglr/projects/<project-id>/`
  (default `~/.config/wranglr/projects/<project-id>/`). Repository-owned files
  live at `<root>/.wranglr/`; both locations contain `cookbook.md`, `wranglr.toml`,
  and only the scripts/environment files needed by the chosen setup. Keep local
  selection, proof evidence and verification state under `$XDG_STATE_HOME/wranglr/`
  (default `~/.local/state/wranglr/`), out of consumer Git. Use a small per-project
  record keyed by the canonical root, not a database or discovery registry.
- Default to personal setup when authoring. The presence of `.wranglr/` never
  selects or trusts it. Require explicit owner selection and review before any
  repository-owned command runs; a personal selection can override it. Inspect
  an existing cookbook without rewriting it merely to verify it. Resolve setup
  file paths relative to the selected cookbook, not the caller's working directory.
  `spec_dir` defaults to `docs/specs/` and is relative to the Git root instead.
  Reject absolute or out-of-root paths, including symlink escapes through an
  existing ancestor, even when the final directory does not yet exist. No spec
  directories, job checkouts, or job bindings are created by this setting.
- Setup inspects the project's instructions, validation and existing environment
  documentation. Prefer a suitable documented environment; offer Compose when
  none is suitable. With the owner, select the environment and author or adapt
  only the needed cookbook files. On repair, inspect and preserve local edits,
  show proposed changes, and reverify affected behavior. Personal setup leaves
  the consumer worktree, index and refs unchanged; no implicit repository edits
  or commits. Ask the owner before setup effects, credential provisioning or live
  checks, and explicitly before privileged host changes or remote provisioning.
  If approval or a prerequisite is missing, report the blocker rather than
  substituting an environment or claiming success.
- A verified record must identify the root, selected cookbook, owner-confirmed
  boundary, verified file identities/content (config, scripts and referenced
  environment inputs), tested prerequisites and proof outcomes. Use an explicit
  per-attempt handoff from interactive setup to the launcher, scoped to the
  selected project. Process exit or prose alone does not mark setup verified:
  require a complete structured handoff for the attempted selection, including
  evidence of the checks below and confirmation of cleanup. Validate its inputs
  against the final files before saving verified state. Do not store secrets.
  A cancelled or incomplete repair must not replace the last verified selection
  or record. Retaining that record does not authorize changed live bytes. Before
  bare launch or fork, and during `doctor`, compare the actual selected files to
  the verified record before running any configured check; changed or missing
  inputs fail the gate and require explicit re-verification. Then run a bounded,
  non-mutating, non-model readiness check for the selected setup. Do not execute
  replacement commands, silently refresh setup, or use a cached pass instead.

## Cookbook Command Agreement

Document one small TOML configuration and invocation contract shared by authored
cookbooks, setup proof, and future job callers. Use a standard TOML parser and
ordinary executable/argument lists, plus documented per-invocation files or
stdin for data. Resolve configured file paths using the cookbook root; do not
interpret Markdown as commands or interpolate prompts, paths or model output
into shell command strings. Provide explicit inputs for the proof identity,
private host evidence directory, and source checkout/revision or resume session
as applicable. Keep remote paths recipe-owned; a remote recipe transfers files
explicitly, with no shared-directory or matching-absolute-path assumption.

| Entry point | Minimum behavior exercised in setup |
| --- | --- |
| Prepare | Start or enter the selected boundary, prepare a disposable independent checkout and private Codex state, and make the documented validation command available. Do not use the owner's working tree or shared writable Git metadata. |
| Turn | Run one bounded Codex start or exact-root-ID resume in that same environment. Preserve native JSONL events on stdout and diagnostics on stderr, process exit status, and a separate structured final result (`--output-schema` and `--output-last-message`). Use a minimal proof result, not a job or review schema. |
| Collect | Return the proof result and representative validation evidence to the designated host path. Verify the expected checkout revision and artifact locations; exercise access to the checkout/commits through the recipe without implementing approved-branch transfer. |
| Stop | Stop only proof-owned execution and temporary resources. Confirm quiescence in the actual environment; a lost SSH connection or stopped host wrapper is not confirmation. Report failure or uncertainty and do not verify setup on that basis. |

The non-model readiness check is a separate setup check, not a fifth job
operation. Document command arguments, input and output locations, exit status,
and the evidence required to confirm stop. Return failures for nonzero exit,
missing or malformed required results, or unconfirmed shutdown; do not infer
success from an exit code alone or add another event transport. The setup proof
uses these actual configured operations, including one representative validation,
a bounded Codex start and continuation with the recorded root ID, collection and
cleanup. Verify the boundary with the owner: a checkout on the Lead host does not
qualify. Confirm the recipe does not expose the host home or full Codex home,
publication credentials, host SSH keys or agent, Git credential helpers, or the
Docker socket. Any selected proof authentication is owner-approved, isolated,
never written into setup files or Git, and removed from disposable proof resources
at cleanup. Do not modify host authentication. Provide no provider registry,
recipe language, universal Compose recipe or unsandboxed fallback.

## Validation and Acceptance

- Run `./scripts/check-cli` and `npm --prefix scripts/plugin-check run check`
  using the locked tools and install step documented in the README. Keep M1.1
  Linux/macOS Go CI and Linux `plugin-check` model- and credential-free.
  Reuse M1.1's native plugin-list smoke in the temporary Codex home for exact
  installed-selector evidence (`wranglr@wranglr-local`), not as proof that an
  individual required skill can be invoked. Check actual invocation in the
  native sessions below; do not add a separate smoke harness.
- Add deterministic tests that use temporary Git roots, XDG directories and stub
  executables: cover root discovery (including symlinks and same-name clones),
  default and explicit XDG paths, explicit repository selection and personal
  override, default/custom and escaping `spec_dir`, missing/disabled skills and
  tools, stale and cancelled setup, failed readiness, and unchanged consumer Git
  state in personal setup. Assert that stale or merely present recipes never run.
  Exercise literal argument handling, distinct stdout/stderr, nonzero exit,
  malformed or missing results, different local/remote paths, and a stop that
  cannot confirm remote quiescence. Assert that doctor performs no model action,
  and that setup never chains to Lead and launch/fork never chain to setup.
- In explicit owner-approved acceptance outside CI, build the CLI and install the
  packaged plugin natively. Use disposable projects with and without documented
  development environments. Verify create and repair without owner-authored
  environment files or consumer Git changes; demonstrate the documented setup is
  considered first, and Compose is offered when none is suitable. Run the newly
  authored Compose fixture through actual prepare, validation, bounded
  start/resume, collect and verified cleanup. Check explicit repository cookbook
  verification and personal override. Confirm `wranglr doctor` is model-free and
  a changed file causes `wranglr` and `wranglr fork` to refuse without executing
  the changed recipe. Remote transport needs fixture coverage, not new VM
  provisioning for this phase.
- Verify actual fresh Lead launch and direct skill invocation with normal host
  permissions. Fork a selected Lead by ID and from the native picker. In both,
  verify the startup guidance is applied, the fork has distinct native identity,
  inherited work/approval is not acted on, and a summary occurs only on request.
  Codex `0.172.0` help lists `[SESSION_ID] [PROMPT]`; that does not establish
  how to pass startup guidance with `SESSION_ID` unset. Use a supported native
  path and verify it live. Never pass a lone positional prompt as the session
  ID or silently omit the guidance. If not supported, report that specific gap;
  mocks cannot pass this check, and no replacement picker is in scope. Update
  the README with usage, selection/repair,
  prerequisites, local checks, and known limitations.

## Out of Scope

No phase-planning automation, isolated host spec checkout or exact spec approval
records (M1.3); no approved-branch transfer, job bundle staging, writer dispatch
or exclusive job launch guard (M1.4); no production `job status`, `job resume`, or
`job stop` (M1.5). Setup proofs do not authorize feature jobs. No M2 workflow,
publication, release infrastructure, or repetition of pre-implementation probes
as separate deliverables.
