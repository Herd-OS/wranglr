# Wranglr cookbook agreement, version 1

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
`version` is always `1`. Readiness additionally receives `project_root` (the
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
The cookbook agreement carries neither approved-branch transfer nor feature
job authority.
