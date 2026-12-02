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

## Setup proof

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
