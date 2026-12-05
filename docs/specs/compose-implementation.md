# PR1: First-party Compose runner for sandbox implementation

## Outcome

An owner selecting the supported Compose shape in personal `wranglr setup`
gets a reusable, shipped version 2 cookbook runner, not a generated
proof-only script or a checkout on the Lead host. After setup proof and
separate implementation acceptance, an approved job can use the existing
`wranglr job run JOB_ID --implement` path to run one native writer, validate
the exact committed candidate, return private host evidence, and confirm
boundary cleanup. `ready` is handoff for Lead inspection; it is not
`job collect` delivery eligibility and does not publish anything.

The released v0.1.0 personal v1 recipe passed the project check, native
exact-session proof resume and teardown in the earlier live exercise. That
is regression evidence, not v2 implementation evidence. The abandoned
offline v2 attempt's Git/asset helpers are reuse candidates if available and
reviewed; its missing live lifecycle and simulated repository receipts are
not acceptance. Do not carry forward job state or attestations from that attempt.

## First gate: explicit role binding and native skill discovery

Before building the full Compose lifecycle, check the proposed image and
pinned Codex runtime in a disposable instance. In a fresh private Codex
home, explicitly configure the one Wranglr implementer selector to point
at the exact staged role file. Independently verify its path and digest
and the configuration used by the actual launch. Exclude ambient role
sources, project configuration overrides and other selectors that could
alter that binding. Require the runner to refuse an injected conflict or
substitution before launching a model, even if Codex would warn and
continue. Use supported native skill discovery to verify that the
execution skill resolves uniquely to the pinned path for the checkout.

Do not require a native prelaunch API that reports the loaded role file.
Report the role evidence as verified launch configuration, not independent
observation of role invocation or proof that the role ran. Define this
interpretation explicitly for the managed runner in the cookbook agreement
and keep the existing receipt bindings and verifier checks; do not weaken
evidence requirements for other cookbooks or for PR2 reviews. A file
listing, parsed role name or model claim alone is insufficient. Do not run
Docker, provision auth or start a model turn without separate authorization
for those effects. Record the runtime, observations, conflict refusal and
cleanup; report unsupported or ambiguous configuration before investing in
the full lifecycle.

## Setup and distribution

- Keep the documented environment first and let the owner explicitly choose
  the maintained Compose runner. Support a local Docker Compose boundary
  with a reviewed Linux job image, job-specific writable storage, private
  Git/Codex state, and project dependencies and checks described as data.
  Start with one job service and no implicit reuse of existing containers,
  networks or volumes. Do not import arbitrary Compose topologies or
  run user Compose files as-is. Unsupported shapes get an actionable
  blocker or the existing custom-cookbook path.
- Make one checked-in, inspectable, versioned runner kit the source of truth:
  Go host entry point plus embedded lifecycle assets and templates, like
  the packaged assets in `job_inputs.go`. The matching
  Git-backed plugin ships the setup skill and reference that select the kit
  using the exact executable and active attempt provided by `setup.go`.
  Add a narrow setup materialization action for this purpose: read the
  active attempt and canonical personal destination, then stage the kit for
  review and explicitly install it only into a new or owner-approved,
  nonconflicting runner location. It does not run Docker, provision auth,
  verify a cookbook, or infer approval. No fetching loose scripts, no
  dependency on a checkout or mutable plugin cache at job time. Materialize
  a regular executable copy of the exact running release binary as the
  cookbook-relative entry point. Each literal argv selects a narrow,
  versioned internal recipe command and operation in that copy. It reads
  the existing stdin envelope and verified relative inputs; it does not
  invoke an installed Wranglr, examine owner configuration or grant new
  authority. No Go, Node or Python requirement on the host. List and
  snapshot every consumed cookbook file in `inputs` and all transitive
  stop dependencies in `stop_inputs`; make frozen entry points self-contained.
  `recipe.go:pinExecutable` and `job_inputs.go:copyRecipeFile` stream copies
  without a recipe-specific cap today; context-bounded input identification
  uses the 512 MiB regular-file ceiling via `openImplementationFile`.
  Don't treat the JSON receipt cap as a binary cap or raise evidence limits.
  Reuse the existing bounded regular-file handling for the managed
  executable and stream its materialization, snapshot and private copy;
  don't add a smaller size ceiling. Reject over-limit, short, replaced
  or changed bytes before execution, honor operation deadlines, and
  retain digest and executable-mode checks.
  Verify real release binary sizes and copy timing in packaging smoke.
- Keep project adaptation declarative: select the supported image/build
  inputs and dependencies, validation argv and check failure mapping,
  prerequisites, and the isolated auth method. Pin consumed environment
  files and tool/image identities or report drift; don't build from the
  mutable owner checkout or download runner code at dispatch. Show the
  owner the actual execution/cleanup boundary and the resulting files
  before proof. A project check wrapper, if needed, is a separately reviewed
  project input, not generated runner logic. No credentials in cookbook files,
  image layers, transport requests, outputs or logs. Only the explicitly
  approved isolated native auth is passed to the native process; never
  mount host working copies, home/full Codex state, SSH agent, Git
  credential helpers, publication credentials or the Docker socket.
- Keep the ordinary setup proof on its existing v1 wire, including
  validation and exact-root resume. It saves setup verification only,
  not feature, auth reuse or v2 acceptance authority. A v2 cookbook must
  implement ordinary v2 readiness too. Select implementation only for the
  accepted runner/configuration; do not enable checkpoints, initial
  reviews, or review resolution in this PR's setup. Document the separate
  implementation gate; no automatic paid job during setup or doctor.
- Personal setup must not modify the consumer worktree, index, refs,
  repository cookbook, user Codex configuration, existing verified
  personal files or old frozen jobs. Prefer side-by-side staging for a
  repair or upgrade; no silent replacement, migration or selection
  change. Preserve the previous usable selection on cancellation or
  failed proof; don't overwrite files which that record still names.
  If the canonical personal destination already contains owner files or
  a different cookbook, leave it as-is and report the conflict; migration
  of an occupied destination is not required in this slice.
  Keep the existing explicit review, selection and reverify path for
  personal and repository cookbooks. Docker is only a prerequisite for
  the selected Compose recipe.
- Update README and the setup skill/reference for this selection and its
  limitations, and update the Lead planning reference to display the
  managed runner's policy before approval. In the design, limit changes to the Environment Scope
  language around lines 426-439 (and directly affected setup wording):
  a maintained opt-in Compose runner for one supported shape, not a
  universal Compose recipe or provider architecture. Other cookbooks
  remain supported and unchanged.

## Execution and trust boundary

1. Dispatch by version, then operation/mode. Preserve v1 proof/readiness
   and implement v2 ordinary readiness per the cookbook agreement
   (approved bundle and pinned skill, one fresh read-only native turn,
   observed Git facts and destruction). For managed Compose only, Docker
   enforces read-only access for the v1 proof's native start/resume and
   ordinary v2 readiness turns. Present the exact disposable checkout and
   its Git metadata read-only, with no writable alias or access to supervisor
   state. Keep only the required private native home, scratch and bounded
   output writable. Verify the actual mounts and effective job UID before
   launch, and recheck the Git binding afterwards. Use the existing native
   CLI and its events, schema and exact-session resume. The CLI may run
   without its nested sandbox only inside this verified Docker boundary.
   Report Docker-enforced read-only access, not Codex-native read-only
   mode. Do not change the v1 wire, the custom cookbook contract, the
   implementation writer's boundary or Docker's security profile. Keep
   readiness free of model calls or Compose writes where the v1 readiness
   request requires it.
2. For implementation prepare, register exact job ownership before
   creating resources. Transfer the staged approved bundle, schema and
   assets explicitly at the relevant step; never mount host evidence or
   treat request paths as container paths. Import the direct topic into
   independent Git metadata. Verify full OIDs and sole parent, committed
   raw spec SHA-256 and mode, and clean index and complete worktree
   (including ignored files); disable Git transformations and unsafe
   inherited configuration. Pin approved identity, private Codex home,
   runtime, explicit verified launch role binding, native skill resolution
   and the isolated context. Recheck these facts before launch. A file's
   presence alone is not proof of the launch configuration.
3. Claim the turn exactly once and recheck prelaunch facts. Run the
   supplied prompt and schema with one native root delegating to the
   single packaged implementer, the only code writer. Use full access
   only inside the approved isolated job environment. Do not expose the
   host request, approval or transport records to root or child. Enforce
   the deadline and reap descendants where they run. Preserve the original
   JSONL, stderr, last message and observed exit/timing separately. A
   result's candidate OID is a proposal; known prelaunch refusals may use
   the existing no-work receipt, never after a possible launch.
4. Claim collect once and fence writer launches before observing
   quiescence. Independently inspect the actual candidate, preserve the
   spec bytes and mode, and return the incremental bundle with exactly
   the topic ref and the sealed approval commit as sole prerequisite.
   Run only the sealed, exact named argv in order and fail fast, from a
   disposable checkout at that candidate without copied auth. Recheck
   tracked inputs per check and authoritative Git after checks. Capture
   exact exits, elapsed time and original streams (including empty
   files), classify failures only through the approved `failure_exits`,
   and account for unrun checks. A timeout or infrastructure failure is
   not a test failure. Return only allowed artifacts within host limits.
   The host independently verifies bundle, history, receipts and logs,
   and saves the diff; no runner Git delivery or push.
5. Use one ownership and fence mechanism for prepare, writer, collector,
   checks and stop. Record exact IDs before effects; make closure and start
   mutually exclusive, including delayed launches and transport loss.
   Scope Docker resources by an exact owner-checked project identity and
   inspect actual processes/resources rather than inferring from wrapper
   exit or a project-name prefix. Keep minimal nonsecret reconciliation
   state independent of receipts and credentials. Implement permanent
   destroy (including verified absence behind the fence) and terminal
   retain for potentially unreturned work, with the existing receipt
   meanings. Preserve unknown work; report uncertain ownership, cleanup
   or removal rather than synthesizing success. A repeated explicit stop
   must be able to confirm removal without consulting the current setup
   or a missing/corrupt turn artifact.

**Network policy for managed Compose:** Model turns may use the same
explicitly owner-approved job network for Codex and its tools. Show that
scope before approval: tools can reach any destination allowed by that
network, and a read-only checkout does not prevent data from leaving it.
Do not describe the policy as inference-only or as tool network denial.
No host network, credential proxy, new App Server turn driver, or change to
Docker capabilities or namespace policy is required. Keep credential-free
qualification, prepare, collection and project validation offline; only
the reviewed native turns receive the configured network and approved
native login. The second spec's reviewer network and evidence requirements
are unchanged.

## Runner Policy

The managed runner supports the initial implementation turn only. Bind
its versioned runner identity to the verified recipe configuration and
its snapshot, not a boundary label, path basename or editable prose.
For this selection the Lead shows the literal check mapping and zero
automatic validation corrections before exact approval. Use the existing
sealed `limits.corrections_per_category` field with explicit zero for
this runner (it is shared with other correction categories; this slice
does not split the ledger). Reject a positive value, including the
generic positive default, at plan preparation/approval and again before
implementation dispatch with the selected/frozen recipe. Reject repair
and resume of a writer in the managed recipe before effects. Do not
silently clamp allowances or change defaults, admissions or receipt
meaning for old/custom cookbooks. Keep failed check evidence and use
the existing validated failure and terminal retention/destruction
semantics; unknown or unreturned work remains protected. This is a
runner-scoped restriction, not an implementation protocol rewrite.
Document its separate acceptance variant alongside, not in place of,
the existing full-contract native repair acceptance.

Before landing, record the selected job image/toolchain and architecture
support, the supported discovery observations for the pinned Codex
runtime, and the concrete supervisor and auth-provisioning/removal
mechanism. Require the same ownership and evidence across transport loss;
if that cannot be shown, stop and raise the limitation. No fallback to
the Lead's home, an unrestricted host launch, or copying the owner checkout.

## Verification

**Offline, required:** Extend `scripts/check-cli` coverage and the installed
plugin/release smoke (`scripts/plugin-check/`, `scripts/release/package.mjs`,
`.github/workflows/{checks,release}.yml`). From a packaged binary outside
the source tree with the matching plugin in disposable state, exercise
the materialization path without Docker, auth or inference. Require a complete
expected asset inventory, executable modes and transitive entry/stop
dependencies, and a usable frozen invocation from that inventory; detect
missing assets, version mismatches and ambient source/cache dependencies.
Exercise both release platforms for distribution, without claiming
native Compose support on an untested configuration. Keep the existing
credential-free plugin installation smoke.

Test production runner paths with local Git and controlled process/Compose
substitutes: v1/v2 dispatch and old cookbook compatibility; no-clobber and
frozen inputs across refresh; exact Git/bundle and literal check handling;
wrong candidate/spec mode, changed or ignored files, check exit classes
and empty streams; duplicate and delayed claims, interrupted prepare,
timeout/transport loss, scoped idempotent stop and unconfirmed cleanup.
Test pre-approval and pre-dispatch refusal of positive or default
allowance, and a failed-check collection with zero allowance and no
repair dispatch. Confirm old/custom repair remains unchanged. Reuse
host-side contract tests, but do not mistake simulated native evidence
for a production pass.

**Credential-free Docker qualification:** Exercise the frozen runner and
the actual read-only native-turn mount shape without starting a model or
provisioning a login. As the job UID, verify the exact known tracked file
and Git metadata are readable, writes to the worktree and Git refs fail
because of the read-only mount, and private scratch is writable. Inspect
the mounts for writable aliases and unrelated inputs; confirm exact
cleanup. Exercise the v1 prepare/check and clean/conflicting v2 prepares
and stops. A shell-only mount experiment establishes feasibility, not
qualification of the packaged runner.

**Native, separately authorized and required before claiming support:**
Use a clean personal selection, matching packaged artifacts, disposable
local Git fixture and a distinct Compose project. No remote Git or
publication credentials. With owner-approved isolated auth, run the v1
setup proof (actual project check, native start and exact-ID resume, stop)
and an ordinary v2 readiness job. Then seal a tiny inert text change and
run the real implementation path; verify the packaged role binding used
for launch, exact candidate and actual literal check, verify returned bundle,
diff and streams on the host, and confirm resource and copied-auth
removal. Use a 600-second active cap, zero corrections and a passing
literal check; demonstrate a positive allowance is refused before
approval/dispatch without launching native work. No repair is authorized
by this acceptance. Record actual version, OIDs, budget,
nonsecret evidence references and any unsupported or unexercised path.
Stop on refusal, timeout, evidence loss or uncertain cleanup; no silent
retry or widening permissions.

## References and non-goals

- Authority: `plugins/wranglr/skills/wranglr-setup/references/cookbook.md`
  (setup proof, v2 readiness, implementation and inert acceptance);
  `setup.go`, `project.go`, `recipe.go`, `job_recipe.go` and
  `job_inputs.go` (selection, proof, verified invocation and snapshots).
- Consumer: `job_implementation.go`, `job_implementation_{wire,turn,git,validation,recovery}.go`,
  `job_stop.go`, `job_preserve.go`; approval in `plan.go`, `plan_seal.go`
  and `plugins/wranglr/skills/wranglr-lead/references/planning.md`.
  See `integration_test.go`, `job_test.go`
  and `job_implementation_test.go` for existing assertions.
  `job_implementation_fixture_test.go` is a simulator, not runner code.
- No new provider abstraction, generic agent or approval framework, job
  recovery redesign, review execution or finding fixes, publication, or
  real follow-up feature. Keep milestone and PR workflow terms out of
  production code. The real setup-to-draft follow-up is after both
  runner PRs merge and compatible artifacts are published.
