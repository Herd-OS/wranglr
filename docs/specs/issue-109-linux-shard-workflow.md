# Linux shard workflow regression

## Phase and outcome

Phase `issue-109` is a single small PR for Herd-OS/wranglr and builds on prerequisite PR #108. The written brief calls for replacing the hand-written YAML parser. The revised implementation route moves the regression to the existing Node suite and uses its locked `yaml` 2.9.1 dependency. [Issue #109](https://github.com/Herd-OS/wranglr/issues/109), [PR #108](https://github.com/Herd-OS/wranglr/pull/108)

Add a discoverable `*.test.mjs` under `scripts/plugin-check` that reads the candidate's `.github/workflows/checks.yml`. Locate the workflow relative to the test module so the test uses the candidate under the existing suite entry point, `npm --prefix scripts/plugin-check run check`. Remove the custom parser, Linux workflow regression and superseded parser cases from `scripts/goshard/workflow_test.go`. Preserve `TestCheckCLIFailures` and the independent Go shard checks.

Limit implementation edits to the regression tests. Preserve the workflow, shard runner and test partition, macOS job, production binary, dependency manifests and lockfiles, runner configuration and check scripts.

## Workflow contract

Use `yaml` to decode the workflow and check field values and types in their actual mappings. Accept equivalent quoting of keys and string values, mapping order, and block and inline `needs` sequences. Fail on unreadable or malformed YAML, ambiguous checked fields or missing or invalid required fields. Use the parser's diagnostics and parsed nodes as needed to catch duplicate keys, including equivalent quoted spellings in the same mapping. Reject unsupported merges, aliases or tags where they could obscure or change checked values. Apply these safeguards to the fields and mappings the test relies on.

- Keep `go (ubuntu-latest)` on the `linux` job and `go (macos-latest)` on the `go` job. Each check name appears once across the jobs. The Linux producers retain their default names, `linux-0` and `linux-1`.
- Run both producers on `ubuntu-latest`. They run independently with a 25-minute cap and without matrices, dependencies or job or step conditions. Preserve the `linux-0` install and shard-0 CLI commands in order. Preserve the `linux-1` invocation of `go run ./scripts/goshard -index 1 -plan-output "$GITHUB_OUTPUT"`. Each producer's shard command is in its final step with ID `shard`, and the job's `plan` output comes from `${{ steps.shard.outputs.plan }}`.
- Run the `linux` gate on `ubuntu-latest` with a 25-minute cap and without a matrix. It needs exactly `linux-0` and `linux-1`, each once, in either order. Require an `always()` condition on the job and on its sole verification step. Verify that step's environment bindings. `FIRST` and `SECOND` come from `${{ needs.linux-0.result }}` and `${{ needs.linux-1.result }}`. `PLAN_A` and `PLAN_B` come from `${{ needs.linux-0.outputs.plan }}` and `${{ needs.linux-1.outputs.plan }}`.
- Keep the macOS job independent and serial on `macos-latest`, with a 25-minute cap, no matrix or dependencies, and no job or step conditions. Preserve its install followed by the unsharded CLI check. For both this job and `linux-0`, the install is `npm --prefix scripts/plugin-check ci --ignore-scripts --no-audit --no-fund` and the CLI command uses `PATH="$PWD/scripts/plugin-check/node_modules/.bin:$PATH"` before `./scripts/check-cli`. Only the Linux producer passes `--linux-shard-0`.
- Reject failure masking on the checked jobs and steps. An absent or explicitly false `continue-on-error` is acceptable. Reject execution overrides such as workflow or checked job run defaults and checked step shell or working-directory overrides. Preserve the producer and serial run command sequence, including failure propagation.

## Shell behavior and regression cases

Execute the full decoded `run` value from the actual verification step using a real POSIX shell with error-exit behavior. Use a temporary working directory, a controlled environment containing the four gate inputs and only the shell setup required for the test, and a short subprocess timeout. Clean up the temporary directory and keep the test local and fast. Exercise the extracted scalar through its end, including commands after blank lines.

Require a normal exit with status zero when both shards succeed and produce the same nonempty plan. For each shard, require normal predicate rejection for failed, skipped, cancelled, missing and other non-success results such as `timed_out` while its peer succeeds and the plans match. With both results successful, require rejection when either plan is missing, both are missing, or the plans differ. A shell launch error, timeout, signal, or tool or script execution error must fail the test even in a rejection case. Check the gate predicate's ordinary rejection status (`1`) so execution errors cannot count as success.

Run the same contract checks on the candidate workflow and equivalent variants with single- and double-quoted keys and both forms of `needs`. Include focused mutations that exercise wrong or duplicate check names, missing, repeated or extra dependencies, changed or relocated job and step guards, failure masking, execution overrides, incorrect producer commands or output bindings, and crossed or duplicated aggregate inputs. Cover safeguards for ambiguous YAML in checked mappings. Include a mutation that appends an unconditional success after a blank line in the verification script, and show that the shell cases reject it. Ensure each mutation reaches its intended field or script. Failures should identify the job, step, field or shell case at issue.

## Required validation

Use the verified personal Managed Compose v2 runner on local Linux amd64, with offline checks against the isolated candidate. Implementation and focused review are enabled. Resolution is disabled.

Run `required_checks` in the order shown.

| Check | argv | failure_exits |
| --- | --- | --- |
| `offline-go` | `["/usr/local/bin/wranglr-go-check","probe"]` | `[]` |
| `status-collection` | `["/usr/local/bin/wranglr-go-check","status-collection"]` | `[]` |
| `plugin-check` | `["/usr/local/bin/wranglr-plugin-check"]` | `[1]` |
| `check-cli` | `["./scripts/check-cli-offline"]` | `[1]` |

The first two checks verify offline Go infrastructure and status collection. The offline plugin check discovers candidate tests through the existing Node suite, resolves the locked YAML dependency and reports assertion failures. It must exercise the relocated regression. The offline CLI check runs the existing Go checks, including shard tests and `TestCheckCLIFailures`, and CLI smoke. The hosted plugin check uses the same npm entry point. Hosted Actions scheduling, runners and status reporting are outside the coverage of these offline checks. No separate validation run is required.

## Acceptance

The Node suite discovers the regression under its existing entry point. The candidate workflow and equivalent formatting pass, the focused regressions fail for their intended reasons, and real shell execution produces the expected outcomes. The custom Go parser and superseded tests are removed. The independent Go coverage is preserved and all four required checks pass against the same candidate.
