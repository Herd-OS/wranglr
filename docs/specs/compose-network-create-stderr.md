# Managed Compose network-create diagnostics

Base is GitHub `main` at `9d6635cdb4dc1b42768662ebd79724883450b7c6`. Topic is `fix/issue-71-network-create-stderr`. Issue #71 is for planning traceability. The original cause remains unproven.

## Implementation contract

In `composeEngine.dockerOutput`, capture stderr only for the Managed Compose `network create` call made by `allocate`. Reuse the existing bounded command and stdout path, with a separate `limitedOutput` sink for stderr. Stderr overflow must drain normally and affect only diagnostic wording. Preserve the executable, arguments, successful trimmed stdout, stdout overflow failure and existing error classification and control flow.

On failure, return a diagnostic naming `Docker network create` with the actual numeric exit status when available. Otherwise report a fixed status supported by the process evidence, such as `process canceled`, `process terminated by signal`, `process could not start` or `process wait failed`. Keep stdout overflow explicit, including when the process exits zero. Preserve typed causes needed for classification without rendering raw error strings.

Match a small allowlist of complete, known Docker daemon messages to fixed summaries such as `Docker reported address pool exhaustion`. For unknown detail use fixed wording such as `Docker stderr omitted`. For overflow use `Docker stderr truncated and omitted` and skip matching. Never render captured text, fragments, paths, credentials or control characters. Output text serves only to select diagnostic wording. Process evidence and existing ownership checks continue to govern control flow and ownership.

Use the returned error at the existing failure point so the ordinary recipe reporter exposes the diagnostic in recipe stderr. Keep other commands on their existing paths. Scope excludes a generic diagnostic framework, refactoring, parent job status or recovery propagation, reason/action reconstruction and cleanup guidance. Preserve readiness, status recovery, stop, retention, cleanup, claims, journal, ownership, retry, writer and reservation/time behavior.

## Offline acceptance tests

Use the existing Docker mock and normal recipe error output, with fixture changes limited to this path.

- Check that a representative exit 1 reports the operation, status and a known safe summary in recipe stderr. Check an actual non-1 exit and one fixed nonnumeric outcome supported by process evidence.
- Exercise malicious and oversized stderr with recognizable path, credential and control-character markers. Verify bounded capture, fixed omission or truncation wording and no raw stderr or fragments in the failure output.
- Verify successful stdout is identical with stderr present, including when stderr overflows. Verify stdout overflow still fails independently and network-create failure still returns before post-create inspection or later recipe work.

## Validation and delivery

Use the existing verified canonical personal cookbook with the same Managed Compose v2 runner on local Linux amd64. The proposed normal draft or local run requires approval before execution. Disable review resolution, set `corrections_per_category=0` and observe the remaining active limit of 5070 seconds. Keep prior spend recorded and carry forward prior allowances without resetting them.

Allow one explicit bounded validation writer on the initial replacement job only, after the first verified deterministic required-check failure caused by its implementation. The writer may make a minimal in-scope fix. Rerun all four checks within the same 5070-second limit.

| Check | Literal JSON argv | `failure_exits` |
| --- | --- | --- |
| offline-go | `["/usr/local/bin/wranglr-go-check","probe"]` | `[]` |
| status-collection | `["/usr/local/bin/wranglr-go-check","status-collection"]` | `[]` |
| plugin-check | `["/usr/local/bin/wranglr-plugin-check"]` | `[1]` |
| check-cli | `["./scripts/check-cli-offline"]` | `[1]` |

Require passing receipts in that order and complete, verified independent complexity, correctness and tests reviews at the same candidate. Resolve all blocking findings. Verify and record note dispositions and rationale privately. A deferred nonblocking note alone does not block delivery. Preserve the existing independent integrity, cleanup and publication gates.

Under separate reviewed approval, future draft history from pinned main contains only this approved spec and its scoped implementation history, followed by the final spec-only deletion before final-head CI handoff. The original spec link must be an exact permalink to this file at the last spec-bearing commit.
