# Issue #88 · Native Wranglr plugin first install

Add `wranglr plugin install` to install the release that matches the running binary as `wranglr@wranglr-local` using the supported native Codex commands `codex plugin marketplace add --json <source>` and `codex plugin add --json wranglr@wranglr-local`. No GitHub CLI, root privileges, or login is required.

## Installation behavior

- Inspect native registration, installation, effective configuration, and discovery. An enabled, exact matching installation is a successful no-op with no download or writes. Proceed only when there is no target registration, plugin or install evidence, effective explicit target configuration, or partial or ambiguous target evidence. Leave older working installs, explicitly disabled installs, partial state, and ambiguous discovery or registration untouched and give state-specific manual install, upgrade, or recovery steps. Give actionable guidance when Codex or the matching release is unavailable.
- Fetch only `wranglr-plugin_<tag>.tar.gz` and `SHA256SUMS` from the binary's exact release tag over HTTPS with time and size limits. Require one valid checksum entry for the expected archive and verify it before extracting into private staging. Bound extraction and manifest reads. Reject unsafe paths, symlinks, invalid or oversized manifests, and any layout, identity, version, or capability fields outside the shipped skills-only contract. Verify the exact release and staged package integrity before native writes. Before each native add operation, ensure the staged source still resolves to the same verified contents. Stop before the operation if the source or its bytes no longer match.
- Bind the lock, native interrogation and writes, recovery instructions, and Lead handoff to one effective `CODEX_HOME`, preserving the unset default. Resolve relative paths against the invocation directory and respect filesystem resolution of symlinks followed by parent components. Use a child-scoped absolute or otherwise proven path. Refuse ambiguous paths before mutation.
- Under the lock, recheck genuine absence immediately before the first native write. Between commands verify only the expected target state produced by this invocation. Confirm the enabled exact Lead skill through native discovery before reporting success. On native failure, contention, or competing or ambiguous target changes, stop with diagnostics identifying the affected step and actionable recovery in that same home. Preserve the staged source needed by Codex or for manual recovery. Partial first-install state may remain for manual recovery. First-install failure handling must never invoke native marketplace or plugin removal. Preserve unrelated settings and project state, and perform no rollback of other clients or existing installations.

## Startup and documentation

With a valid project and a genuinely absent target, bare interactive startup may offer first install. Start installation only after an explicit affirmative answer and continue through normal startup gates only after success. An outdated installation gets manual upgrade guidance without a switch prompt. On noninteractive startup with a genuinely absent target, tell the user to run `wranglr plugin install` and make no writes. Declining or encountering ambiguity produces clear guidance with no writes.

Update the README for normal first install and targeted manual upgrade and recovery. Setup, doctor, and fork are out of scope. Issue #94 owns automatic replacement, restoration proof, and rollback of older installations. Use validated first-install logic only as a reference. Keep this change based on current main and exclude earlier broad ancestry, private material, and generic transaction or rollback machinery.

## Acceptance

- Exercise the install entry points for successful first install, current no-op without downloads or writes, older install left intact, and no-op or refusal for disabled, partial, or ambiguous state. Cover wrong-home and path-resolution cases, contention, invalid packages, native failures, and competing changes. Verify blocked operations make no native writes and failures preserve external state.
- Keep a smoke test under `plugin-check` or `check-cli` that runs the actual built CLI's first-install entry point with verified local tagged fixtures and real Codex in a disposable home. Confirm the enabled exact Lead through native `skills/list` without login, live downloads, or inference.

Run the required checks in order against the exact implementation revision.

| Check | argv | failure_exits |
| --- | --- | --- |
| offline-go | `["/usr/local/bin/wranglr-go-check","probe"]` | `[]` |
| status-collection | `["/usr/local/bin/wranglr-go-check","status-collection"]` | `[]` |
| plugin-check | `["/usr/local/bin/wranglr-plugin-check"]` | `[1]` |
| check-cli | `["./scripts/check-cli-offline"]` | `[1]` |

Require focused correctness, tests, and complexity reviews at the exact validated revision. The first verified required-check failure caused by this change is eligible for the single remaining deterministic validation repair. After that repair, rerun all four checks in order within the remaining validation budget. Generic correction and review resolution are out of scope. Keep nonblocking notes private.
