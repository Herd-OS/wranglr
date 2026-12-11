# Wranglr cookbook agreement

Place `cookbook.md` and `wranglr.toml` in the selected directory. Describe the
approved boundary, validation, host prerequisites, provisioning, isolated
authentication, transfer, and how cleanup is confirmed in `cookbook.md`. Use
project-specific, inspectable executable scripts.

```toml
version = 1
boundary = "Describe the selected isolation boundary"
spec_dir = "docs/specs"
inputs = ["environment.yaml", "scripts/shared"]
stop_inputs = ["environment.yaml"]
prerequisites = ["tool-used-by-this-recipe"]
readiness = ["./scripts/readiness"]
prepare = ["./scripts/prepare"]
turn = ["./scripts/turn", "--literal-option"]
collect = ["./scripts/collect"]
stop = ["./scripts/stop"]
```

Use `version = 1` for setup proof, doctor and Lead launch. Use `version = 2`
to opt in to approved job readiness as well. Selecting or changing either
version requires a successful setup proof against the selected files.

This example names placeholders for files and executables the project chooses.
Every array of commands is one executable and zero or more literal arguments.
Wranglr runs a private copy of the verified executable with the cookbook as
working directory. Resolve relative paths from that directory, since the copy
may be outside it. Configure the executable as a relative path to an
executable file in the cookbook. Include every other consumed file
in `inputs`, including scripts called indirectly, Compose overlays, Dockerfiles,
and any other environment inputs. Do not refer to unverified, mutable setup
files elsewhere. Supply any recipe argument that denotes a file relative to
the cookbook. The launcher neither parses Markdown for commands nor expands
arguments. The optional `spec_dir` is relative to the Git root and defaults
to `docs/specs`. Paths must stay within their base, including through symlinks,
and may not contain parent traversal. Wranglr checks the config, cookbook
Markdown, entry points and declared inputs before recipe execution. Use
`stop_inputs` to list every cookbook file used by stop, directly or indirectly.
Cleanup checks the stop executable and these inputs so unrelated edits cannot
block cleanup. Stop must use only those verified files and proof-owned state. No provider
or environment is selected implicitly.

Each invocation reads one UTF-8 JSON object on stdin, followed by EOF.
Readiness and setup proof always use `version: 1`, for either cookbook
version. Readiness additionally receives `project_root` (the
canonical host Git root). It is bounded to 15 seconds and must report whether
the selected prerequisites and boundary are currently usable without changes,
provisioning, starting services, or any model turns. On success, exit zero and
write only `{"ready":true}` to stdout. An unready recipe may return
`{"ready":false,"reason":"actionable cause"}`. Send diagnostics to stderr.
List only the tools needed by the chosen recipe in `prerequisites`; Wranglr
checks availability on PATH and the recipe checks its required versions and
other conditions. The wrapper receives PATH and limited host identity, locale,
and runtime variables. It must pass only the required, explicitly approved
values into the execution boundary. Host wrappers own the approved transport.
They must transfer files explicitly for remote execution, with no shared
directory or matching absolute path assumption.

## Managed Compose selection

Use this personal selection for a local rootful Docker daemon at
`/var/run/docker.sock` on Linux amd64. On fresh supported setups, press Enter
to choose **Set up a Docker sandbox (recommended)**. The launcher prepares or
reuses a native ChatGPT login in the persistent private home
`${XDG_DATA_HOME:-$HOME/.local/share}/wranglr-isolated-codex`.
Choose **Use my own sandbox** to skip sign-in. Setup continues to the ordinary
host Codex TUI after either choice or if input ends before a choice. For an existing
Compose topology, shared services, custom networks, or a different auth
method, review a custom cookbook with the owner.

Supply one reviewed local Linux amd64 image by exact Docker image ID. The
image supplies Git, the project's declared dependencies and these three
executables from the same trusted Codex CLI 0.174.0 Linux amd64 installation:

| In-image path | Required SHA-256 |
| --- | --- |
| `/usr/local/bin/codex` | `3ad531ae35b6619a9a6545d8d337aefb6efe9a63c7595da813a2c1e837944c1f` |
| `/usr/local/bin/codex-code-mode-host` | `97fccc459ee93f9592217edeb50b203165f7a30792d817afbe5759ce159c02b1` |
| `/usr/local/bin/codex-exec-server` | `70627402c2061ad42807e3f8225e3d852805c9b7a85e7c692ad1d22ad638c9bd` |

Copy the three regular, executable files into the image together. A
successful `codex --version` does not establish that native tools work.
Prepare rejects missing or mismatched executables before native discovery.
Use the Bookworm SCM base from the credential-free discovery procedure
below, or review the project's pinned base and build inputs with the
owner. Provision the image separately; keep credentials out of the build
and image. The runner uses the local image by ID and neither builds an
image nor pulls dependencies during dispatch.

### Upgrade from another launcher release

On Linux amd64, `wranglr setup` can upgrade an intact, verified personal
Managed Compose kit when its launcher differs from the running release.
It stages the five files privately and preserves the exact saved
`compose.toml`, including the isolated login source, pinned Docker boundary,
checks, spec path and review setting. The CLI checks login file metadata
and shows the saved Docker pins before approval. A single **Install and
verify** choice authorizes checking those pins against local Docker,
renaming the old kit to the listed backup, installing the preview,
and proving the installed kit at the reviewed Git revision through cleanup.
**Stop** or end input to leave the kit in place. The CLI saves verification
automatically after successful proof and final rechecks.

Use `wranglr setup --interactive` to open the conversational flow for
explicit repair, pin changes, or recovery of the owner-managed login.
Those workflows use the staging and save procedure below. On failure,
inspect the reported destination, backup, and evidence. The saved
verification still describes the last successful proof. Reconcile interrupted
installation or unconfirmed cleanup before retrying.

### Select pins and checks

Selecting Docker at startup or Personal Managed Compose for an upgrade
authorizes reading project and CI inputs, private settings and stage or
restage, and the needed read-only queries against the supported local daemon.
Reuse matching observations for that daemon endpoint and selected image.
Use a private empty Docker client config inside the attempt and a clean
environment without inherited Docker settings. Run each command with
`docker --config PRIVATE_CLIENT_DIR --host unix:///var/run/docker.sock`.
Use `version` for the Engine server version and
`compose version --short` for Compose. If needed, list candidates with
`image ls --no-trunc`. Inspect only the selected full immutable image
ID with `image inspect --format` for its ID, Linux amd64 platform and
absence of implicit volumes. Group needed reads when supported. Keep preview
work to these reads and private staging. Leave checks, pulls, builds,
containers, context changes and credential reads out of preview.

Read the project's CI configuration, its invoked scripts and validation
docs. Propose a fast representative proof check and a real named
implementation test when the reviewed offline image supports one. Base
the plan on evidence without running the checks. Treat ambiguous checks,
unsupported images or boundaries, unsafe paths and missing or unusable
login as blockers. Explain what needs fixing or clarifying before offering
the install decision.

Set `setup_check` to the name of an entry in `[[checks]]`. Prefer a focused
test for both roles when it fits the three-minute total prepare deadline. If
proof uses a fast non-test check, keep the supported named implementation test
as a separate entry in `[[checks]]`. Vet, lint, build and generic checks count
as tests only if they run tests. A command that selects no tests or only skips
tests provides no test coverage. If the approved image supports no test, say
that no test check is configured and explain why.

For Wranglr, `.github/workflows/checks.yml` invokes `scripts/check-cli`,
which runs vet and tests separately. For a named test, consider
`/usr/local/bin/wranglr-go-check status-collection` only if the selected image
provides it. Otherwise select bounded, non-skipping tests from the CI suite
that the image supports. Keep full CI out of the proof and confirm that the
selected proof check fits prepare using available evidence.

### Stage, review and install

Write the non-secret settings to a private regular file directly inside the attempt. The helper fills an
omitted `auth_file` with the attempt's pinned isolated login path. An explicit
path must match. Check the path's availability from metadata only. The
optional `spec_dir` is relative to the Git root.

```toml
image = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
engine_version = "29.0.0"
compose_version = "2.40.1"
setup_check = "verify project"
spec_dir = "docs/specs"

[[checks]]
name = "verify project"
argv = ["./scripts/check-project", "--strict"]
failure_exits = [1]
```

Use literal arguments to the supplied executable in the project root.

1. Run `setup-compose ATTEMPT stage SETTINGS` or, to revise the preview,
   `setup-compose ATTEMPT restage SETTINGS`. New kits default to implementation
   reviews on. Explicit `false` turns them off. Resolution and checkpoints
   stay off, and sealed plans require explicit zero corrections. An occupied
   destination must be an intact verified personal managed kit with the same
   login pin. Inspect mismatches through explicit repair or review.
2. Show one concise preview with the canonical destination, fresh install
   or upgrade, backup path and exact old-to-new changes for upgrades. Use the
   helper's file identities and give the concrete content or setting changes
   for modified files. Include all five exact staged paths, full Preview ID,
   launcher SHA-256 and mode, daemon endpoint, pinned Engine and Compose
   versions and full image ID, full Git revision, named proof and
   implementation checks with literal argv and failure exits, any coverage
   gaps, review setting, and exact login path and metadata availability.
   Provide exact contents or diffs where needed for review.
3. State that approval preserves the old kit at the listed sibling path
   for an upgrade, installs the exact preview, and runs scoped Docker proof
   on a disposable checkout at that revision. State that native turns see a
   read-only checkout, model turns have network access, and native tools can
   read the private isolated login copy during those turns. The guest receives
   neither host auth nor the Docker socket. The proof includes scoped cleanup.
   Ask **Install and verify** or **Stop**. One unambiguous yes covers all these
   effects. A restage or scope drift requires fresh review and approval even
   if the Preview ID repeats. On Stop leave the installed kit untouched.
4. After yes, use the current full ID, revision and review token from staging.
   Run `setup-compose ATTEMPT install --owner-confirmed PREVIEW_ID REVISION REVIEW_TOKEN`
   for a fresh destination, or the same arguments with `upgrade` for a
   verified occupied destination. The upgrade exclusively renames the intact
   old directory to its reviewed sibling before the exact install. Use
   normal native permissions and stop on denial.
5. After successful install, run
   `setup-proof ATTEMPT personal --owner-confirmed PREVIEW_ID REVISION`.
   The same yes covers this proof and cleanup. Let the command finish cleanup.
   On any failed or interrupted swap, install or proof, report the destination
   and backup state, retain the backup and stop. Unconfirmed cleanup retains
   private evidence and blocks retry until reconciliation.
6. After successful proof and cleanup, say **Type `/exit` now to save verification, then run `wranglr doctor` to check setup or `wranglr` to start.**
   Let the owner exit.

Installed managed kits keep their pinned `auth_file`. Setup checks the
default pin using native local status and offers sign-in there when needed.
The owner controls any previously installed external pin. Restart setup to
restore a missing default login. Removing the pinned file disables native
turns. Changing the pin requires explicit repair and new verification.
Startup sign-in prepares the isolated source. The preview decision covers
installation and use of that source in proof.

The runner mounts only the isolated source file read-only for native turns.
After model-free preflight, the supervisor copies it into the private Codex
home on the existing container tmpfs. Native Codex can update its private copy,
including by atomic refresh. The native process and tools it runs as the
native UID can read the copy during the turn. The staged preview decision includes this exposure. The existing
extent of owner-approved use applies to other proof and job paths. The supervisor reaps native processes,
removes the private home including refresh files, and verifies absence. If
evidence indicates any copy outside that home, stop and reconcile before
handoff. The host verifies exact container removal before accepting evidence.
Checks receive neither the bind nor a copy and have no network. The owner
controls the lifetime of the external source.

Only native model turns join the explicitly owner-approved job network.
Codex and its tools share that network. Tools can reach any destination
allowed by the network, and a read-only checkout does not prevent its
contents from leaving it. Include this scope in the preview decision.
Preparation, collection, project validation and credential-free
qualification run offline.

Setup resume reconstructs the private Codex home with the exact observed
root rollout and a fresh copy of the approved source. A refresh during
setup start can make the external source stale. Any uncertainty about
the copy after start, or a source change before resume, blocks continuation.
Resolve the isolated login with the owner before a new authorized proof. The runner never writes refreshed credentials
to the source or carries them to another container.

The host registers an exact daemon and owner record before creating any
resource. One Compose service at a time receives a named job volume. The
volume owns independent Git, private supervisor files and the exact setup
rollout used for proof continuation.
The service receives bounded explicit transfers rather than mounts of host
requests, evidence, checkouts or homes. It receives no Docker socket or Git
publication credentials. The guest supervisor owns native and check process
deadlines, terminates descendants in the job PID namespace, and returns raw
streams and observed status. The host verifies actual resource identity and
PID-zero exit. On uncertain transport, exact scoped stop fences new claims
and reconciles the registered container, bridge and volume. Terminal retain
preserves potentially unreturned work in the job volume.

For managed Compose only, Docker enforces read-only access during the v1
proof's native start and resume and the ordinary v2 readiness turn. The
guest mounts the checkout subdirectory, including its Git metadata, read-only
at the prepared path. A disjoint, supervisor-only subdirectory holds
runner state. The guest verifies the Git binding and tests the mount as
the native UID before launch, then rechecks Git after the turn. Private
native state, scratch and process outputs use the existing private storage.
The pinned CLI runs without its nested filesystem sandbox inside this
verified Docker boundary. Report Docker-enforced read-only access.


## Setup proof

Managed Compose follows the same proof wire. For its native turns, use the
Docker-enforced read-only boundary above in place of Codex-native read-only
sandboxing.

The four operations receive `proof_id`, `revision` (full Git object ID),
`evidence_dir` (the private host directory for the entire proof), and
`artifact_dir` (a fresh private host directory for this invocation). The proof
ID ties all resources and outputs to this attempt. Nonzero exit, missing or
malformed evidence, and uncertain cleanup fail verification. Stdout, stderr,
and numeric exit status are kept separately in `stdout`, `stderr`, and
`exit.json` under each invocation directory. Recipes reserve these names for
Wranglr. Keep secrets out of all results and logs. Failed proofs retain private
evidence after setup exits. An active proof or unconfirmed cleanup blocks
another setup for that project. Check the proof's actual execution and
resources in the selected environment before clearing an unconfirmed cleanup
marker. Keep the other evidence files. The verified record retains the file
identities and structured proof outcomes.

| Operation | Additional input and required behavior |
| --- | --- |
| Prepare | Receives `source_checkout` (host Git root). Start or enter the approved boundary and extract the given revision into a disposable independent checkout. Use a private Codex state directory. Use no owner working files or shared writable Git metadata. Make the project's validation command available and run it once in the boundary. Write `prepared.json` with `proof_id`, observed `revision`, `checkout` (recipe-owned path or identifier), `independent_checkout: true` and `private_codex_state: true`. |
| Turn | Receives `mode: "start"` or `mode: "resume"`; resume receives the exact `session_id` from the start's native `thread.started` event. Run one bounded native Codex turn in the same prepared checkout and private Codex state. Use `codex exec --json --output-schema FILE --output-last-message FILE ...` for start and `codex exec resume --json --output-schema FILE --output-last-message FILE SESSION_ID ...` for resume. Pass a fixed proof instruction to return `{"ok":true}`, without editing, using broader permissions, or doing feature work. The supplied `result.schema.json` in the artifact directory may need explicit transfer. Return the last-message file to `artifact_dir/result.json`, preserve native JSONL unmodified on stdout and diagnostics on stderr, and propagate Codex's exit status. |
| Collect | From the prepared checkout, inspect Git to confirm access and the exact HEAD revision. Transfer that evidence as `collected.json` with `proof_id`, observed `revision` and the same `checkout` identifier as prepare. Include `validation_command` (nonsecret description of what ran) and actual numeric `validation_exit`. Return the validation output in `validation.log` and both proof last-message files as `start.json` and `resume.json`. Transfer only proof evidence. |
| Stop | Scope cleanup to this proof ID even after partial prepare or a lost connection. Confirm in the actual environment that proof execution is quiescent and temporary resources, including isolated proof authentication, have been removed. Return `stopped.json` with the exact `proof_id`, `quiescent: true`, and `proof_resources_removed: true` only after these observations. On unreachable or uncertain state, report failure. A stopped host wrapper or disconnected SSH transport is insufficient. |

Prepare, each turn, and collect are bounded to three minutes per operation and
stop to one minute. Wranglr attempts stop after prepare has been attempted,
including on validation or turn failure. Any recipe that can outlive its host
wrapper must keep enough boundary-side state to stop by proof ID after a
timeout. Credential sources and removal are specific to the approved setup.
A setup proof authorizes neither approved-branch transfer nor feature work.

## Approved job readiness, cookbook version 2

`wranglr job run JOB_ID` calls readiness with the same version 1 request as
setup and doctor. It then uses the same four entry points with `version: 2` and
`job_id` for the approved job. Dispatch by version before interpreting any other
fields. A version 1 proof still exercises prepare, validation, native start and
exact-root resume, collect, and stop with the existing evidence format.

Every version 2 request has `job_id`, `branch` (short topic branch name),
`commit`, `parent`, `spec_path` (relative to the checkout), `spec_sha256`,
`evidence_dir`, and `artifact_dir`. The directories are private host paths.
The cookbook owns boundary-side paths and must explicitly transfer the staged
files and requested artifacts. It receives no host checkout path. The working
directory is the frozen cookbook, with the relative layout of all declared
inputs. Use that directory for all recipe inputs, including during stop. Keep
the logs and all other evidence free of credentials. Use only isolated
authentication explicitly approved for the boundary, without host home, full
Codex home, SSH agent, publication credentials or Docker socket access from
the boundary.

Each invocation has its own directory under `evidence_dir`. Wranglr reserves
`invocation.json`, `stdout`, `stderr`, and `exit.json` for the request, raw
streams and wrapper status. `exit.json` records `started`, `exit` (numeric if
the wrapper exited normally, otherwise null), `timed_out`, and `interrupted`.
When the wrapper was invoked, `wall_milliseconds` records rounded-up wrapper
wall time. It bounds native elapsed evidence. Missing status can indicate
launcher loss.

Report observed Git facts in prepare, turn and collect using the same binding
fields as the request plus `checkout` (stable boundary identity),
`direct_topic_ref: true`, `clean_index: true`, and `clean_worktree: true`.
Inspect the actual checkout within the approved boundary. Verify the full
commit and sole parent, symbolic HEAD on the direct topic branch, the raw
spec blob SHA-256 and a clean index and worktree including ignored files.
Configure checkout to preserve raw bytes, including when committed attributes
would otherwise apply filters or newline conversion.

| Operation | Additional input and required artifacts |
| --- | --- |
| Prepare | Receives `bundle`, `skill_dir`, and `skill`. Import the bundle under the exact topic branch into independent Git metadata. Verify the staged skill files against the supplied identities. Copy the skill directory to `$CODEX_HOME/skills/wranglr-execution` in the job's private Codex state. After checking Git, the skill and the supported runtime, return `prepared.json` with observed Git facts, `independent_checkout: true`, `private_codex_state: true`, observed `skill` and `codex_version` (the full `codex --version` output, at least 0.172.0). |
| Turn | Receives `checkout`, `skill`, `codex_version`, `result_schema` (host file), and `turn_seconds`. Immediately recheck the prepared checkout and runtime facts. Confirm that native skill discovery for this checkout and private Codex state resolves the explicit invocation to the pinned skill path. Refuse an ambiguous or substituted selector. Transfer the schema and run exactly one fresh native `codex exec --json --output-schema FILE --output-last-message FILE` in that checkout with `--sandbox read-only` and explicit `$wranglr-execution` invocation. Give the skill the spec path and ask for its sandbox readiness result. Keep the marker and expected spec hash out of the prompt. Use no validation, delegation, implementation or resume. Preserve native JSONL on stdout, diagnostics on stderr and Codex's exit status. Return the last message as `result.json`. When the native process returns with a known exit status, return `turn.json` with the independently observed pre-turn fields from `prepared.json`, `native_exit`, and `elapsed_milliseconds` measured around the native process only and rounded up. |
| Collect | Receives `checkout`. Independently observe the Git facts after the turn and return them as `collected.json`, with `result` containing the saved last-message object. |
| Stop | Uses the exact `job_id`. Stop or inspect only job-owned execution and remove its disposable resources and isolated authentication, even after partial prepare or lost transport. Return `stopped.json` with `job_id`, `quiescent: true` and `job_resources_removed: true` only after confirming both in the actual boundary. Retain host evidence and shared owner infrastructure. |

Managed Compose uses the Docker-enforced read-only boundary above for this
ordinary readiness turn in place of the table's `--sandbox read-only` flag.
The native CLI, schema, observed events and receipts follow the same
contract.

The `skill` object has `plugin`, `plugin_version`, `name`, `manifest_sha256`,
and `files`, an array of relative `path` and `sha256` pairs for the packaged
execution skill. Preserve its resource layout. The host retains the package
manifest separately from discoverable skill files.

The closed readiness result contains `ready: true`, `spec_sha256` and
`skill_marker`. Git facts, native events and cleanup evidence are independently
required. An ordinary Lead host checkout does not meet the isolation agreement.

Prepare, turn and collect each have a three-minute host cap and stop has a
one-minute cap. The supplied turn limit may be shorter. Apply that deadline
where Codex actually runs when it can outlive the host wrapper. Keep enough
boundary-owned state for stop to reconcile the exact job even when its earlier
transport was lost or interrupted. Record timing only when it is known. A
stopped wrapper alone cannot establish that the boundary is quiescent.

## Bounded job checkpoints

Set `checkpoint_resume = true` only in a version 2 cookbook that implements
the contract below. The default is false. Explicitly verify the selected
configuration and all declared inputs again after opting in. The existing
version 1 setup proof keeps its wire format and does not cover checkpoint
modes. Ordinary `job run` always uses the readiness protocol above.

A checkpoint dispatch adds `mode` and integer `attempt` to job requests and
operation evidence. Start uses `"checkpoint"` and attempt 1. The one native
continuation uses `"resume"` and attempt 2. The `context` object contains
`boundary_instance`, `checkout_identity`, `private_state_identity`,
`working_directory`, and `sandbox_policy: "read-only"`. Observe fresh facts
within the boundary. Treat identities as opaque, nonsecret values that change
if resources are replaced at the same path.

| Operation | Checkpoint-specific contract |
| --- | --- |
| Prepare | Receives the existing bundle and skill inputs. Return the usual `prepared.json` plus `mode`, `attempt`, and `context`. Register the job's resources so they can be reconciled even if the wrapper or transport disappears during prepare. |
| Turn | Receives the usual inputs, `context`, and a complete fixed `prompt`. Resume also receives `session_id` and `context_integrity`. Recheck the exact Git facts, isolation, working directory, effective policy, runtime, and pinned native skill resolution immediately before launch. For resume, verify the retained state identity and integrity against the boundary-owned association of job, root and context. Use exactly one native `codex exec` or `codex exec resume` with that UUID and the saved private Codex state. Apply the read-only policy and supplied deadline in the boundary. Use the supplied JSON schema and last-message capture and return the same turn evidence and streams as for readiness. Add `mode`, `attempt`, `context`, and, for resume, the observed pre-launch `context_integrity` to `turn.json`. |
| Collect | Receives `checkout`, `context`, `mode`, and `attempt`. Independently observe the same context, Git facts, and saved last-message result. Include `mode`, `attempt`, and observed `context` in `collected.json`. This step does not attest to quiescence. |
| Stop, retain | Receives `mode: "retain"`, `attempt: 1`, `session_id`, and `context`. The recheck before resume also supplies `context_integrity`. Return `stopped.json` with the exact `job_id`, `mode`, `attempt`, observed `session_id`, `context`, `context_integrity`, `closed_through: 1`, `quiescent: true`, `job_resources_removed: false`, `owned_services_stopped: true`, and `copied_auth_removed: true`. Confirm all prior owned execution and writers have stopped. Fence delayed attempt 1 starts before observing quiescence. Keep the same clean checkout and private native root, using a native snapshot identity or digest for `context_integrity`. |
| Stop, destroy | Receives `mode: "destroy"` and the latest possibly dispatched `attempt`. Permanently fence starts for this job, including either delayed attempt. Stop all job-owned execution and remove the private context, checkout, copied auth and other disposable resources. Return `stopped.json` with the exact `job_id`, `mode`, `attempt`, `quiescent: true`, and `job_resources_removed: true` only after observing both quiescence and removal. Verified absence is sufficient only with the fence in place. |

Register each start with the boundary's existing exact-job and attempt
ownership controls before it can run. Enforce the fences at dispatch, including
on delayed requests. Account for all descendants, writers, services and
previews inside that ownership boundary. Keep only minimal nonsecret
bookkeeping needed for reconciliation. Shared systems and other jobs remain
outside this authority. A successful wrapper exit is required for a stop
receipt, but cannot substitute for boundary observations.

Use the supplied prompt as-is and pass it to Codex without including the
request itself in model-visible context. The checkpoint schema adds
`checkpoint_token` to the readiness object. Only the start prompt carries the
challenge. The resume prompt asks for recall, and the model retrieves it only
from the saved conversation. Do not expose the first prompt or invocation,
old artifact directories, sealed metadata, the expected hash, or the expected
skill marker as extra model inputs. The cookbook may privately provision the
same approved auth for resume after verifying the retained context and fresh
quiescence, without copying the Lead's home or selecting another account.
Report auth failure without retrying. Keep transcripts and native state in the
boundary. Forward the native JSONL and last-message evidence for each attempt
in its own host invocation directory.

On an authentication refusal before native launch, exit nonzero and write
`blocked.json` with the exact `job_id`, `mode`, `attempt`, and
`reason: "authentication"`. Keep auth messages and values out of this receipt.
A blocker cannot reconcile a turn's reserved time.

## Approved sandbox implementation

Enable `implementation = true` in a verified version 2 cookbook only after
implementing the contract below. Reverify the selected files whenever the
cookbook changes. The existing version 1 setup proof exercises the four
entry points with its original request shapes. Each project still needs
verified setup, exact spec approval and the per-job checks in this agreement.
On a qualified setup the Lead dispatches implementation directly after sealing.
Implementation has its own admission, preflight and prepare checks.

For the managed runner in an official build, use the maintainer's qualification
record in the release notes or handoff. Match the exact packaged version, applicable runner and
runtime, enabled capabilities and nonsecret evidence reference. Lead uses the
declared record without searching private directories or repeating release
fixtures for each project. CI package smoke and project setup proof do not
establish native writer qualification. Missing, mismatched or unqualified
release evidence blocks real dispatch. Report it to the maintainer for
resolution.

For a custom cookbook or boundary, including with an official binary,
establish qualification in that approved boundary with the applicable
evidence for native writer execution, repair,
focused reviews and saved-child continuation. Use evidence from separately
authorized native qualification, including
[inert writer and repair acceptance](#inert-native-acceptance) for cookbooks
with repair, [focused review acceptance](#native-acceptance) for reviews and
[resolution observation](#bounded-native-observation) for resolution.
Managed release evidence applies only to the qualified build, runtime and
capabilities it covers.

```toml
implementation = true

[[implementation_checks]]
name = "verify project"
argv = ["./scripts/check-project", "--strict"]
failure_exits = [1]
```

Each `required_checks` string in the approved brief selects one exact
distinct name. Run only those entries, in brief order, from the candidate
check checkout's root. The Lead shows this mapping, literal arguments and
failure exits before approval. Specify an explicit `failure_exits` array
for every mapping. An empty array classifies every normal nonzero exit as
infrastructure failure. If a tool uses one exit for test and prerequisite
failures, use a fail-closed, verified wrapper to distinguish them. Pin the
wrapper and its dependencies as cookbook inputs and make it available in the
boundary without relying on candidate-controlled capture code. An explicitly
approved empty list permits collection with no checks run.

Dispatch implementation operations by the version 2 `mode` and the
`implementation` object when present. Ordinary readiness and checkpoints
retain their original request and receipt shapes. Implementation starts in
`implement` mode at ordinal 1 and repairs use `repair` at subsequent
ordinals. Git receipt binding fields remain those of the sealed approval.
Observe the current candidate HEAD separately.

### Prepare and native turn

Prepare receives the usual bundle and skill inputs. Its `implementation`
object supplies `head` (the sealed OID), `role_file` (private host input),
`role` (relative staged path and SHA-256), and `git_identity` (the approved
author and committer names and emails). Before effects, register disposable
resources to the exact job. Import the bundle into independent Git metadata.
Pin raw checkout behavior, configure the approved Git identity and stage the
skill and single role in the private Codex state. The role path is
`codex/agents/wranglr-implementer.toml` in the staged layout, corresponding
to `agents/wranglr-implementer.toml` inside the private Codex state.

Write `prepared.json` with the usual prepared Git and package facts plus
`mode`, `attempt` and `context`. Use the checkpoint context identity fields
with effective `sandbox_policy: "danger-full-access"`, plus
`isolation_verified: true`, `skill_resolution_verified: true` and
`discovered_role` (the observed relative path and SHA-256), and
`check_log_directory` (a stable absolute path inside the job boundary,
separate from both the checkout and transport state). Verify the actual
native skill and role resolution for the
private state and working directory and refuse substitutions or ambiguity.
Use full permissions only inside the explicitly approved isolation boundary.
Keep host working copies, SSH credentials and agent, credential helpers,
publication credentials, broad mounts, Docker socket and Lead Codex state
outside the boundary. Give the native processes the spec path and approved
assignment without exposing host request, transport or approval files.

Turn receives `checkout`, `codex_version`, `skill`, `result_schema`,
`turn_seconds`, the complete fixed `prompt`, and its
`implementation.context`, `implementation.role` and `implementation.head`.
A repair also receives `session_id` and `context_integrity`. Register the
attempt exclusively before launching. Immediately observe the direct topic
and exact HEAD, raw spec blob and mode, clean index and complete worktree
including ignored files, isolation, runtime, identities and native skill and
role resolution. Use exactly one fresh `codex exec`, or one
`codex exec resume` with the given UUID in the exact retained private state.
Use native JSONL stdout, stderr, schema and last-message channels as in
readiness. Pass the prompt as supplied. For repairs, preserve the exact
failed check streams under the observed `check_log_directory`, in
`attempt-N/check-NNNN.stdout` and `attempt-N/check-NNNN.stderr`. Use the
actual prior attempt ordinal and the one-based, zero-padded check position.
The prompt supplies these paths, the check name and the observed exit code.
Keep these streams available for read-only diagnostic use. Keep host
evidence and other transport files outside model context. Confirm
the retained digest first. Provision only the same approved auth source if
needed. Apply `turn_seconds` where Codex and the writer run, including on
transport loss. The host invocation allows a separate short acknowledgment
window.

Return the native last message as `result.json`. Return observed pre-turn
facts as `turn.json` with the same fields as implementation prepare plus
`head`, `native_root_id`, `native_status`, `native_exit`, measured
`elapsed_milliseconds` and, on repair, the observed `context_integrity`.
A candidate requires complete native events and zero native and wrapper
exits. Use `native_status: "exit"` and the observed numeric exit for a
normal termination. For a known deadline, signal or cancellation, return
`"timeout"`, `"signal"` or `"canceled"` with null `native_exit`, a nonzero
wrapper exit and elapsed evidence. The host can distinguish such
outcomes from loss of transport or an unobserved termination. A known
pre-launch failure can return a nonzero wrapper exit and a
`blocked.json` with `job_id`, `mode`, `attempt`, `kind`, a concise nonsecret
`reason` and `no_work_started: true`. Produce this receipt only when native
or check execution was never launched. Native stdout remains empty on a
turn launch refusal. Allowed kinds are `prerequisite`, `authentication`,
`process_start`, `infrastructure` and `isolation`. Once an effect is
uncertain, report the transport or execution failure without retrying it.

#### Managed Compose role evidence

For the first-party Compose runner, the implementation receipt field
`discovered_role` records verified launch configuration. The runner verifies
that the single explicit `wranglr_implementer` selector in its private Codex
configuration points to the pinned role file, checks the file path and SHA-256,
and verifies the configuration and working directory used at launch. It
excludes ambient role sources, project overrides and alternate selectors, and
repeats these checks before dispatch. The evidence establishes the configured
binding. The runner must independently
verify native skill discovery at the pinned path, with a unique enabled match
for the checkout. All existing receipt bindings and verifier checks apply.
Custom cookbook reviews and review-resolution turns retain their existing
delegation and verification requirements.

#### Managed direct reviews

The managed kit defaults to implementation without reviews. To opt in, set
`implementation_reviews = true` in the settings for a new kit. Stage and review
the kit, install with owner approval, and complete the normal setup proof and
reverification before sealing a new plan. Keep explicit zero corrections.
The review setting is frozen with the cookbook. Managed checkpoints and
review resolution remain disabled.

After validation, Wranglr directly launches complexity, correctness and
test-effectiveness in order. Each pass gets the same validated commit and
original check evidence in a new read-only view, its shipped pass instructions,
and a fresh ephemeral native Codex root and private home. Docker enforces
read-only access to the checkout, Git metadata and curated streams. Native
delegation is disabled. The host admits original events and a directly captured
report under the existing coverage and timing rules. The production runner
qualifies each view without network or login before attaching the live turn
to the owner-approved network. Tools can reach every destination that network
allows, and read-only mounts do not prevent data from leaving the container.

#### Credential-free Compose qualification

The initial credential-free discovery gate used the Linux amd64 Bookworm
SCM image at
`docker.io/library/buildpack-deps@sha256:7f1df9258f51f0379175ec1c069f66b5b93b4b86c8a2e796a084cfc689262160`
and Codex CLI 0.174.0 with executable SHA-256
`3ad531ae35b6619a9a6545d8d337aefb6efe9a63c7595da813a2c1e837944c1f`.
The first gate recorded verified launch configuration, a unique native
skill match, refusal of a conflicting project role and exact container
removal. The production prepare and turn paths now share those checks.

Before paid acceptance, authorize credential-free qualification of the
actual managed service on the reviewed local daemon. Use the matching
packaged binary and installed plugin from a clean candidate, a fresh
disposable local Git fixture and a separately identified Compose project.
Record the candidate OID and executable hashes, pinned local image ID,
platform, daemon identity, Engine and Compose versions.

1. Stage and freeze the kit with one literal passing Git check and a
   canonical absent auth-file locator under a private scratch directory.
   Use the v1 recipe envelope to invoke only frozen `compose-v2 prepare`
   with the fixture Git root and exact committed OID. Verify the actual
   project check, native skill and `read-only.json`. The offline probe
   uses the actual read-only native-turn mount shape, with no network or
   login. As UID/GID 65534, it verifies the committed files and Git
   metadata, gets `EROFS` when attempting writes to the checkout and a
   Git ref, and verifies writable private scratch.
2. Exercise the frozen v2 implementation `prepare` with the inert fixture's
   approved bundle and pinned assets, without invoking `turn`. Require the
   receipt's configured role path and digest, exact Git facts and unique
   native execution skill. In a fresh independent proof repeat with a
   committed competing project role and require refusal before native
   discovery. Record both observations and refuse ambiguity.
3. Capture the runner's actual daemon inspect responses during the
   invocations. The runner inspects and removes each container before
   returning. A credential-free qualification can use a temporary local Docker
   client pass-through that logs only inspect arguments and results and
   otherwise forwards the exact command, streams and exit status. Confirm
   network mode `none`, the read-only root and private `/tmp` tmpfs.
   For the probe, require disjoint subpath mounts of the one owned
   volume, a read-only checkout with Git metadata and a writable
   supervisor-only directory. Confirm there is no writable checkout
   alias, credential mount or unrelated input. Read the exact ID and PID-zero exited state from the captured
   responses, then query those IDs for absence after the frozen
   `compose-v2 stop`. Check absence of the registered local volume and
   any job network on the same daemon. Use the saved ownership record
   if transport is lost.

The preliminary shell mount experiment established feasibility. Qualify
the packaged runner using the frozen operations above. Native exact-ID
resume, the approved shared network and removal of an actual copied login
remain separate acceptance observations.

### Collection

Collect receives the expected `session_id`, context, role, proposed
`implementation.head`, ordered `implementation.checks` and
`implementation.check_seconds`. Each check has `name`, `argv` and
`failure_exits`. Claim collection once under the same job-owned fence used
by turn and stop. Fence the attempt's writer launches and observe all writer
activity has ended before inspecting the candidate or starting checks.
Register the collector and checks under the same stop authority. A wrapper
exit, model assertion or clean checkout cannot establish quiescence.

Observe the direct topic and actual candidate OID independently. Export
`candidate.bundle` with exactly that topic ref and the sealed commit as
its sole prerequisite. Transfer only the bundle bytes and receipts, using
the approved host transport. Keep host delivery Git and credentials outside
the sandbox. Bound the transfer in the wrapper. The host admits only the
fixed regular artifact files. The limits are 1 MiB per JSON artifact,
512 MiB per raw stream or bundle, and 2 GiB across an invocation. A resource
limit or truncation fails collection.

Run checks in the same boundary at the exact candidate OID using a disposable
check worktree or equivalent checkout, with logs and transport outside it.
Use a controlled Git and process environment without copied auth, host Git
config, hooks or filters. Verify the check revision and tracked inputs before
and after each check, and independently recheck authoritative HEAD, topic,
raw spec and cleanliness after execution. Do not return a successful wrapper
receipt if inputs changed or any process remains. Enforce the check deadline
in the boundary even when the transport is lost. Only the actual check run
counts toward active time. Export and transfer have separate bounded time.
Report observed native and check execution time in milliseconds. A confirmed
boundary timeout may include shutdown and reaping that extend beyond the
execution deadline. Wranglr charges at most the reservation for that timeout
and corroborates the full observation against wrapper wall time.
The wrapper captures the ordered argv, statuses and streams itself, even for
empty streams. Run checks fail-fast.

Write `collected.json` with the usual observed Git binding fields plus
`mode`, `attempt`, `context`, `native_root_id`, `candidate`,
`bundle_sha256`, `attempt_fenced: true`, `writer_quiescent_before_checks: true`,
`quiescent: true`,
`check_elapsed_milliseconds`, `checks` and the ordered `unrun` names.
With no required checks, return zero elapsed and two empty lists. Each
completed check has `name`, exact `argv`, `revision`,
`tracked_inputs_verified: true`, `status`, `exit`, `stdout` and
`stderr`. Use `status: "exit"` with the normal numeric exit, or
`"launch"`, `"signal"`, or `"timeout"` with null exit. Report a timeout as
a timeout even when the deadline tool uses a conventional numeric exit.
For each stream report `bytes` and `sha256` and transfer the original
regular file as `check-NNNN.stdout` or `check-NNNN.stderr` using the
one-based, zero-padded position. Even a zero-byte log requires a file.

### Retain and stop

Stop also dispatches `implementation_retain`, `implementation_recheck`
or `implementation_destroy`. Retain fences prior attempts against delayed
turn or collect, quiesces all owned processes and services, removes copied
auth and preserves native state and checkout. Retain or recheck with
`session_id` also verifies fresh effective policy, role and skill resolution,
runtime, exact candidate HEAD, context and the retained native snapshot.
For a terminal retain without a root, permanently fence launches and
collection and inspect the boundary for any work
that would be lost if destroyed. Treat unknown work as worth preserving and
report uncertainty if quiescence or retention cannot be confirmed. These
operations must use the same job ownership and fencing as turn and collect.

For retain or recheck, write `stopped.json` with `job_id`, `mode`,
`attempt`, `closed_through` (the exact current ordinal),
`quiescent: true`, `job_resources_removed: false`,
`owned_services_stopped: true`, `copied_auth_removed: true`,
`permanently_fenced` (true for terminal retain), and `sandbox_only_work`. When a root is supplied, also return `git`
(the observed Git binding and clean checkout facts), `context`,
`native_root_id`, `candidate`, `codex_version`, `skill` and `context_integrity` (a SHA-256 identity
bound to the candidate, root and retained state). A recheck must confirm the
same identity and protect it through the next dispatch.

Implementation destroy uses the exact job binding and a permanent
all-attempt fence, independent of the result and time ledger. After
confirming removal return `stopped.json` with `job_id`,
`mode: "implementation_destroy"`, `permanently_fenced: true`,
`quiescent: true`, and `job_resources_removed: true`. A retry of explicit
stop can confirm already removed resources behind the same fence. Stop runs
with only the verified stop inputs. Keep all host evidence.

### Inspect terminally preserved work

For explicit terminal preservation use the same frozen stop entry point and
`implementation_retain` with the current attempt, no session or asserted
candidate, and the verified review fence selection. Locate the exact job
using the boundary's registered ownership. Before touching the checkout,
permanently fence delayed turn, collect, review and resolution claims. Reap
or prove absent all job writers and their tools, stop only owned services
and remove copied auth. Keep the checkout, index, Git objects and private
native context. Return the ordinary terminal receipt with
`sandbox_only_work: true` even when its contents are unknown. Refuse when
ownership, fencing or cleanup cannot be established.

After fencing, you may add `retained_checkout` to the receipt with
`job_id`, the exact requested `attempt` and canonical absolute `checkout`
path. Return it only after independently verifying the registered checkout
belongs to this retained job at this attempt. A prepare receipt may assist
only if it is verified and its location is corroborated against retained
ownership. Do not derive a path from an ID or partial prepare artifacts.
Omit the field if a locator cannot be verified. Success of the fence alone
does not establish readable work, turn completion or elapsed time.

For recovery proof, supply a bounded read-only inspection over the verified
boundary, without retrieving model or Git credentials. Recheck the fence,
ownership and locator. Verify the checkout's Git metadata and use a hardened
Git environment with optional locks, fsmonitor, includes from untrusted
config, external diff, text conversion, filters, hooks, lazy fetch and
submodule recursion disabled. Observe symbolic HEAD with `symbolic-ref`
and the full HEAD and direct topic OIDs with `rev-parse` and `show-ref`.
Use `ls-files --stage -z` for index stages, `diff-index --cached --name-only -z HEAD`
for staged paths, `diff-files --name-only -z` for unstaged paths and
`ls-files --others --exclude-standard -z` for untracked paths. Add `--ignored`
to the last command for ignored paths. Keep filenames NUL-delimited until
safe display. Read only exact owner-selected index blobs or owner-selected
relative regular files through a confined, no-symlink traversal of the
retained checkout. Reject special files and paths that escape the checkout.
Keep output private, bounded and free of secrets. Use existing approved
transfer only for explicitly selected material. Whole checkouts, ignored
files and private native context are excluded from default transfer. Make no
changes to either checkout and apply no patch. Report an unreadable checkout
separately from quiescence. Recovered work is for manual reconciliation and
cannot become an imported candidate.

### Inert native acceptance

For custom writer and repair qualification, use a disposable local Git fixture
and an owner-reviewed Compose cookbook with a distinct project name, separate
private Codex state and the already approved isolated auth method. Seal a
small fixture spec that
requires an intermediate committed text value and a final value on repair.
Use a frozen literal check that logs the observed value, exits 1 for the
intermediate value, exits 0 for the final value, and has a distinct exit for
environmental errors. Set active time at 600 seconds and validation
corrections at one. Observe the initial native writer and failed check before
resuming. Observe the same root and original native child on repair, an
extending candidate, final logs and confirmed removal of disposable
resources and auth. Record OIDs, nonsecret evidence references, active time
and any unexercised path. Stop on a refusal, lost evidence or timeout.
Keep Git local and do not provision publication credentials.

### Inert managed Compose acceptance

Release maintainers complete the credential-free qualification above before
running the separately authorized pre-release native acceptance. Use the
reviewed Linux amd64 image with all three pinned Codex executables, the
matching packaged release and installed plugin, a clean personal selection
and a disposable local Git fixture. Keep
the fixture Git local with no remote credentials. Use a distinct Compose
project and separately approve the exact owner-provisioned isolated native
login file, Docker effects and native turns.

Run the ordinary v1 setup proof through the configured literal project check,
native start and exact-ID resume. Then run ordinary v2 readiness with one
fresh read-only native turn. Verify Git binding, native skill, raw evidence
and destruction. Seal the implementation fixture as a tiny inert text change
with `limits.active_seconds: 600`, explicit zero corrections, one passing
literal check and publication authorization false. Run
`wranglr job run JOB_ID --implement` after its separate authorization. Verify
the actual launch configuration and native skill, exact candidate and sealed
spec bytes and mode, literal check argv, returned bundle, diff and original
streams, permanent fencing and resource removal. Require confirmed absence
of each copied login and its refresh files and of the exact credential-bound
containers. Have the owner remove the isolated source after use. Show that
the positive allowance and generic default fail planning and dispatch before
native work. Record the OIDs, runtime, image, architecture, active budget and
private nonsecret evidence paths for the pre-release decision. In the release
notes or handoff, declare the exact qualified packaged version, applicable
runner and runtime, covered capabilities and a nonsecret evidence reference.
Include focused review or continuation capabilities only when supported by
the applicable qualification evidence.

Stop on refusal, timeout, missing evidence or uncertain cleanup. The setup
proof, credential-free discovery gate, and offline fixture reviews do not
grant authority for native acceptance. Do not reopen the writer or publish
during this variant. Keep the existing native repair acceptance above for
cookbooks that implement that contract.

## Focused implementation reviews

A verified version 2 cookbook may declare `implementation_reviews = true`
when it also enables implementation. Enable it only when the verified turn
and stop entry points implement this agreement. The Lead shows the selection
and the required check mapping before exact spec approval. One selection
enables complexity, correctness and test effectiveness in that fixed order.
They use the validated candidate and run within the sealed active-time
balance. The same rules apply after a successful validation repair.

### Review turn

The existing turn executable receives `mode: "review"`, the sealed binding,
the final implementation attempt, `turn_seconds`, pinned `codex_version`, and
a `review` object. It has no writer session ID. The object identifies the pass
(`complexity`, `correctness` or `tests`), candidate, spec mode, collection and
manifest digests, role and skill paths and digests, and the brief and schema
digests. Top-level `checkout` identifies the authoritative checkout. The
`review.role_file`, `review.skill_file`, `review.check_directory`, bundle
paths in `review.approved_bundle` and `review.candidate_bundle`, and the
top-level `result_schema` are host transfer sources. Verify the role, skill,
brief, schema and bundle digests independently. Transfer only the selected
role and the review skill to their declared relative paths under the new
Codex home. Verify effective discovery for that private state before launch.

Use a disposable execution filesystem view within the approved job boundary,
with a home provisioned only from the approved auth source and selected
configuration, role and skill. The checkout is the working directory and its
sibling directory named `checks` contains only `manifest.json` and the named
check streams.
Mount the worktree, its Git metadata and checks read-only. If a separate
checkout is necessary, import the approved bundle and incremental candidate
bundle preserving history and the direct topic. Do not expose the bundles,
job records, previous logs and captures, any other home, sibling review
views, credentials beyond the copied native auth, or unrelated native
configuration, plugins, hooks or connectors. Keep capture and last-message
paths process-local and outside the model-visible inputs. Audit access from
the root and child's effective execution view.

Use one fresh native `codex exec --ephemeral --json --output-schema FILE
--output-last-message FILE` with effective read-only sandbox and approval
policy `never`, and no inherited stdin. Disable candidate-controlled native
configuration, hooks and rules. Use the supplied brief. The root
delegates exactly once to the pinned native role and relays its report. Use
supported no-history delegation when available. If only the fresh root's
brief is inherited, record that route. Resolve and observe the runtime and
role through supported native surfaces. A new thread ID, successful
discovery, or a model's claim about its own role establishes only part of
the required evidence.

Claim the pass exclusively under the existing job/attempt ownership before
launch. Honor the permanent fence, including delayed launches. Keep checks
and the writer quiescent and the writer fence closed, and enforce the
reservation around the root, child and tools inside the boundary, even if
transport is lost. Reap the whole assignment before taking the post
observation. Never resume or replay a review.

Before launch and after reaping, observe the same boundary, authoritative
checkout and execution view. Verify direct HEAD, exact candidate, sealed
commit and base ancestry, committed spec bytes and mode, clean index and
complete worktree (including untracked and ignored files). Use read-only Git
inspection with optional index writes disabled and without hooks, filters or
candidate-controlled helpers. Verify that the execution view has self-contained Git metadata without
remotes, replace refs, writable indirection or external object alternates.
Verify the manifest bytes and each stream's byte count and digest in the
read-only execution view both times. The manifest includes the ordered check
receipts with the literal argv, observed exit and revision, and explicit
`unrun` list. Streams use the collection's fixed `check-NNNN.stdout` and
`check-NNNN.stderr` names and include empty files. An empty approved plan
has explicit empty lists. Checks are evidence and must not be rerun.

### Receipt and report

Return the original native JSONL on stdout, stderr separately and the
unmodified last message as `result.json` in the invocation artifact
directory. A successful capture has one completed native turn on the fresh
root and matching zero native and wrapper exits. Do not truncate. Use the
standard prelaunch `blocked.json` receipt if refusal occurred before any
review work. Include `review_pass` with the refused slot, keep native stdout empty and omit the review receipt and result.

The trusted recipe writes `review.json` with the sealed binding and the
pass identity fields (`pass`, `candidate`, `spec_mode`,
`collection_sha256`, `manifest_sha256`, `role`, `skill`,
`brief_sha256`, `schema_sha256`). Include `mode`, `attempt`,
`codex_version`, `native_root_id`, `native_status`
(`exit`, `timeout`, `signal`, or `canceled`), explicit
`native_exit` (null for abnormal termination), and measured
`elapsed_milliseconds`. Use `report_sha256` for the digest of the raw
successful last message and an empty string for failure. Include the
effective `context` (standard boundary, checkout identity, private state
identity, working directory and sandbox policy), `approval_policy`,
`fresh_home_verified`, `allowlisted_inputs_verified`, `discovered_role`,
`discovered_skill`, independently observed `invoked_role` and `assignments` count, and delegation
`route`
(`native_no_history` or `native_fresh_root_brief` for success). Record
the invoked role and count only when observed for this dispatch. If the recipe
cannot establish actual use of the selected role and the delegation route,
it cannot attest to a successful review.

Both `pre` and `post` contain `boundary_instance`, `writer_fenced`,
`quiescent`, `read_only_tree`, `read_only_git`, `read_only_checks`,
`manifest_sha256`, and `authoritative_git` and `view_git` observations.
Each Git observation contains `checkout_identity`, `working_directory`, `direct_ref`,
`candidate`, `commit`, `parent`, `spec_sha256`, `spec_mode`,
`verified_history`, `clean_index`, `clean_complete_worktree`, and
`self_contained_git`. Report only independently observed facts. A failed
observation cannot establish verified coverage. Preserve available evidence
on failure and fence further work.

The report has an explicit `findings` array and `gaps` array. Each gap
has a nonempty `scope` and `reason`. A finding's location uses `kind`, `revision`,
`reference`, and `position`. For `source`, give the candidate or base
OID, a committed path, and a line or symbol. For `requirement`, give the
approval OID, sealed spec path and requirement location. For `check`, give
the candidate OID, approved check name and an empty position.

When terminal retain or destroy receives `review_fence: true`, extend its
permanent fence to all review slots and reap and remove their private views
and homes, including copied auth, before acknowledging
`review_resources_removed: true`. Ownership and fencing must work with
missing or corrupt review artifacts. Retain preserves the authoritative
checkout if it may hold sandbox-only work. Explicit destroy uses the
existing job ownership and removes only that job's resources.

### Native acceptance

For focused review qualification, the release maintainer for an official
build or the Lead for a custom boundary runs one bounded native fixture after
exact approval in the verified disposable setup, using the real runner,
approved private auth, no Git remotes,
a passing literal check with meaningful output, and zero validation
corrections. Seed separate reviewable issues across the three assignments,
including a late area. Observe the actual review mounts, access restrictions,
fresh state and native role invocation. If supported observation does not
show role invocation, use a distinct harmless marker confined to each
fixture role's native instructions and verify it in the scope summary,
keeping its source unavailable to model filesystem inspection. Record the
runtime, policy, root and private-state identities, route, input isolation,
candidate and collection digest, separate findings and coverage, active time,
and confirmed cleanup. If role use or context separation cannot be
established, record the blocker. Stop on refusal, timeout or uncertainty.

## Review finding resolution

A verified version 2 cookbook can additionally set
`implementation_review_resolution = true` with both `implementation` and
`implementation_reviews` enabled. The Lead shows all three selections and
the literal check plan before exact approval. The frozen cookbook selection
controls the job throughout its lifetime.

Enable resolution only in a runtime that supports an exact saved read-only
root and native continuation of its original reviewer after exit. Verify
this alongside the same-root writer continuation and the protections below
in the approved boundary. A saved root ID or a model's report about its
identity cannot establish the child route. Stop on unavailable native
observability or ordinary continuation support. The previous ephemeral
review agreement applies when this capability is absent or false.

In the existing readiness result, opted-in cookbooks also return a
`review_resolution` object. It records the verified `boundary` label,
`codex_version`, `sandbox_policy: "read-only"`,
`approval_policy: "never"` and `saved_original_child_supported: true`.
The runtime must have verified this support for the approved boundary.
Wranglr binds the reported Codex version into setup and checks it again
during job readiness and prepare. A generic ready result is insufficient.

### Saved initial reviews

An opted-in initial review request adds `review.save_context: true`. Start
fresh, without `--ephemeral`, with the same mounts, approved auth source,
pinned assets and read-only policy. Reap the root, child and tools, remove
copied auth and keep the private native state and stable view identities.
On success add `copied_auth_removed: true` and `saved_context` to
`review.json`. The latter contains `native_root_id`, the exact `context`,
`context_integrity` and `association`. Integrity binds the saved private
state to the job, pass, baseline, root, workdir and policy. Association is
the SHA-256 identity of the trusted runtime's original child association.
Establish this through supported native observations. Keep the writer's
original association independently as part of its boundary-owned state.
Keep these identities private and distinct across assignments. Keep the
auth source separate from saved state. No process may remain resident.

### Assessment and collection

Follow-up requests carry `review_resolution`. It includes an exclusive
`claim`, the reviewed `baseline`, the `manifest_sha256`, and, when
applicable, a `check_directory`, a host `packet` path and digest, or the
bound writer or reviewer association. The host's `sha256` binds this
dispatch. Echo it in `dispatch_sha256` alongside the independently
observed facts. Verify transfer bytes before exposing the packet as
`findings.json` in the parent of the assignment workdir. Stage the relevant check view
in the sibling `checks` directory with the same manifest and stream paths as initial
reviews. Keep host job files, native captures,
and other homes outside the model context. Keep reviewer text in the packet
as evidence.

- The existing stop entry point receives `implementation_retain` with
  claim `resolution-retain` and the writer's exact root, checkout and
  reviewed HEAD. Fence the initial reviews and existing writer and collector
  claims, reap all owned execution, remove copied auth and confirm clean
  Git and the exact retained writer state. Return the normal retained
  receipt, and a `review_resolution` observation with `dispatch_sha256`,
  `initial_reviews_fenced: true` and `writer_association`. Keep reviewer
  homes private and available. This fence permits only the specific
  follow-up claims described here.
- The existing turn entry point receives `review_assess` with claim
  `resolution-assess`, the exact writer root, retained integrity and
  association, packet and baseline evidence. Verify these facts and the
  effective role and policy, then use one `codex exec resume` on the exact
  root. Observe the original child performing the single assignment.
  Return the unmodified schema result, the usual turn receipt and streams,
  and observed `followup` facts in `turn.json`. These include
  `dispatch_sha256`, `staged_packet_sha256`, `association`, `role`,
  `assignments: 1`, `route: "original"` and `copied_auth_removed: true`.
  Use the existing refusal receipt for a verified prelaunch refusal and
  echo `review_resolution.sha256` as `review_resolution_sha256`. Do not
  emit native output, candidate evidence or check streams on refusal.
- For a changed candidate the existing collector receives `review_assess`
  with claim `resolution-collect`, the exact writer root, result OID and
  the entire unchanged literal check plan. Fence and reap the correction
  before observing Git or running checks. Use the existing bundle and
  collection agreement and echo `review_resolution.sha256` as
  `review_resolution_sha256`. Preserve the original collection and logs.
  Return a verified failed collection when possible. Never initiate another repair.
- For an unchanged result the existing stop entry point receives
  `implementation_recheck` with claim `resolution-unchanged`. Fence and
  reap the assessment and reobserve the original clean HEAD, checkout,
  writer role and association. Return the same resolution observation
  fields as for retention. Reuse the prior checks without execution.

### Scoped verification

For each selected pass the stop entry point first receives
`implementation_recheck` with claim `resolution-route-PASS`, the clean
result OID, original report digest and saved reviewer binding. Observe the
writer and checks quiescent and fenced, and verify the exact saved reviewer
state and that no earlier or delayed verification can run. Return the
normal retained facts and the resolution observation with the dispatch
digest, initial review fence, `pass`, `no_verification_started: true` and
`route`. For an available original context use `"original"` and report
the matched `reviewer_context_integrity`. A trusted observation of an
unavailable context can use `"replacement"` with `reason` equal to
`"saved_context_missing"` or `"saved_context_unavailable"`. Wrong
revisions, drift, unsafe policy, ambiguous effects and unsupported runtime
continuation fail the operation.

The existing turn entry point receives `review_verify` with claim
`resolution-verify-PASS`, the same route and reason, the exact scoped
packet and current `review` view. On the original route recheck the saved
identity, integrity and role. While quiescent update the narrow read-only
checkout and checks mounts, preserving the saved home, checkout identity
and workdir. Resume the exact root and independently observe the original
reviewer on the single scoped assignment. On the replacement route use the
specified role, a distinctly fresh home and root, and no old home or
history. The packet and receipt disclose that route. A failure cannot
trigger a replacement or replay.

Use the ordinary review capture with the supplied verification schema.
Add `verified_baseline` and `read_only_packet_sha256` to both pre and
post observations. Confirm both revisions are available in the Git view,
recheck packet, check view and Git after reaping, and remove copied auth.
Use `native_original_child` as the review receipt route for original
continuation, and the usual fresh routes for replacement. Include the
same observed `followup` fields as for the writer, with the selected
route and observed reviewer association. On the original route include
`observed_context_integrity` from the verifier's actual prelaunch recheck.
A replacement association must be distinct from all retained associations. No new report queue is opened.

Every claim is job-owned, exclusive and protected by the same permanent
stop authority, including late or interrupted calls. Terminal retain and
destroy under `review_fence: true` cover saved roots, verification views,
replacement homes and copied auth as well as all original resources.
Preserve unknown or uncollected writer work on terminal retain. When the
host omits `implementation.head` because it could not reverify available
evidence, retain the checkout and report `sandbox_only_work: true`. A later
`job resume` cannot continue an unfinished resolution intent.

### Bounded native observation

For resolution qualification, the release maintainer for an official build or
the Lead for a custom boundary owns the separately authorized acceptance run
in the approved disposable runtime.
Use one correction allowance, no validation repairs and a literal check
that passes before and after correction. Seed a genuine defect and a
plausible unwarranted suggestion in one review scope. Independently observe
the writer and the reviewer continuing their original children. Compare
supported like-for-like child observations in both turns alongside the
role and parent association. A controlled private recall challenge can
serve when backed by the native role and parent observations and the
challenge is inaccessible except through the child's saved context.
Keep fixture-only observations private and separate from product captures.
Confirm exclusive claims, read-only views, exact revisions and cleanup.
Stop on refusal, timeout or uncertainty.
