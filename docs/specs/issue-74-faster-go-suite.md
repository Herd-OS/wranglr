# Shorten the Go test suite

Implement [issue #74](https://github.com/Herd-OS/wranglr/issues/74) in one phase
and one PR. Use main at `3bde415b19c8bdf0c4f5266d446b91b5d88d91e2` as the
baseline. It includes validation repair (#61 via #73) and verified nonblocking
delivery (#62 via #75). This is the sole active Wranglr phase until merge.
The intended draft destination is `github.com/Herd-OS/wranglr` against
`main`, subject to approval of the exact plan and draft intent.

## Profile the work first

Shorten the time to run all Go tests while retaining or improving their ability
to catch important failures. The issue's 14m25s offline run from #61 and the
#67 CI runs of 17m55s on Ubuntu and 11m46s on macOS are historical context.
The Lead completed an authorized passing offline baseline on pinned main
using the disposable checker below. Use these findings to choose what to
investigate before changing tests. Limit the writer's profiling to short
targeted timings as needed.

The slowest top-level tests are listed by approximate inclusive elapsed
time. The source observations identify paths to investigate. The elapsed
times cover the whole tests.

| Top-level test | Elapsed | Source observation |
| --- | ---: | --- |
| `TestManagedDraftReviewRepairRounds` | 248 s | In `continuation_rounds_test.go`, each scenario uses `setupContinuationFixtureWithGrant` in `continuation_test.go` to run and review the original job and open a simulated draft. Some scenarios run multiple continuation rounds. |
| `TestManagedLocalReviewRepair` | 147 s | In `continuation_local_test.go`, most scenarios prepare and seal the original job and run its managed writer and reviews before checking follow-up evidence. |
| `TestManagedComposeReviewEnabledRetention` | 107 s | In `compose_review_retention_test.go`, each scenario creates a `newManagedReviewFixture` and seeds or runs the boundary before checking retention. |
| `TestManagedComposeReviewPipelineFixture` | 78 s | In `compose_review_test.go`, each scenario creates a fresh approved fixture and invokes the simulated implementation, check and review pipeline. |
| `TestOwnerAcceptanceWrongDecision` | 65 s | In `job_owner_acceptance_test.go`, each scenario uses `newOwnerFindingsJob` to run an implementation with review findings before checking refusal of an invalid decision. |

- For acceptance, the Lead runs the full suite on the exact collected
  candidate using the same pinned offline Linux amd64 image and disposable
  checker protocol as the passing baseline. Serialize measurements and
  keep each separate from the managed job, its checks and any other job or
  suite on the runner. Compare passing runs with the same image, toolchain,
  Git version, resource limits, disk-backed storage class and cache policy.
  Use a fresh disk-backed checkout and private state for each sample, a fresh
  Go build cache, the same seeded module cache, and `-count=1` to force test
  execution. Record the policy and run order. If using a warmed build-cache
  comparison as a diagnostic, warm it equivalently and report it separately.
- Record elapsed wall time for the Go command, package timing from the
  terminal package events, and the outer runner wall time or setup duration
  as separate observations. Use JSON timestamps and build events where
  available to explain build and scheduling time. Package elapsed covers
  package test execution and can include test-process startup, cleanup and
  idle time. Suite wall time also includes Go's load, build and vet work.
  Package timings can overlap, and a residual between wall and test elapsed
  is not a direct build-only measurement. Leave standalone vet, formatting,
  CLI build and smoke checks out of the timed Go interval.
- Report which packages dominate, then rank the actual top-level tests or
  nonoverlapping groups. Use top-level elapsed as inclusive and drill into
  subtests separately. Never add a parent and its descendants together.
  Account for parallel overlap and distinguish test durations from critical
  path contributions. Trace the slow groups to repeated Git operations,
  process launches, fixture setup or waits where observed. Use targeted
  timings or private operation counts if needed to resolve the cause.
- Report the absolute and relative wall-time change and the timings of the
  affected groups. Reuse the passing baseline for the exact candidate
  comparison. Repeat a matched baseline and candidate pair only if noise,
  order effects or a small observed delta leave the comparison inconclusive.
  Alternate the revision order where practical. Report samples and
  variability instead of selecting the fastest run. The gain should
  exceed ordinary variation and be consistent with the work removed.
  Unavailable profiling, an inconclusive hotspot ranking or an inconclusive
  improvement is a blocker to claiming the phase complete. There is no
  fixed timing threshold or automated timing gate.

## Optimize the measured costs

Prioritize repeated Git, subprocess and fixture work demonstrated by the
profile. `integration_test.go` and the shared job and Managed Compose fixtures
are places to inspect. Use the smallest fixture that proves the behavior.
For cases that assert decisions or data handling independently of orchestration,
exercise the existing narrow boundary with the same distinguishing inputs
and outcomes. Reuse immutable inputs or seed objects where that preserves
isolated writable state and the real Git semantics of each case. Remove
redundant setup where possible. Preserve setup, checkout and cleanup isolation
for cwd, environment, mutable repos, global state, child processes and
parallel execution. Avoid blanket `t.Parallel`, especially across tests
using `t.Chdir`, `t.Setenv` or shared mutable state. Preserve the platform
guards, CI and offline checks. Keep production changes limited to any
minimal, behavior-preserving refactor that directly enables test coverage
at an appropriate boundary. Leave #65 and unrelated work outside this phase.

Retain representative real CLI and workflow paths through both success and
failure. Preserve the real Git, subprocess, file, permission, protocol and
cleanup boundaries wherever they are what gives an assertion meaning.
Examples within the affected groups include status and collection through
the CLI, Managed Compose validation and evidence binding, and scratch
fallback, cancellation or cleanup when the filesystem or child process is
part of the behavior under test. Preserve meaningful skips and failure
classification. Reorganizing a test is acceptable when it still catches the
same failures. Reduced test count, weaker assertions and replacing a
boundary with a mock that assumes the result do not explain an accepted gain.

For each changed test group, map the prior behavior and failure assertions
to the candidate's test and fixture boundary. Identify what rejects the wrong
input or result and which real boundary the representative case still
exercises. Compare skip and package results, including platform-specific
coverage, and explain any assertion consolidation. Independent statement
coverage on the affected code can corroborate parity if useful. Collect it
on separate comparable runs and explain package, subprocess and platform
limitations. Keep instrumentation out of the primary timed runs.

Prefer a single full suite on each existing CI OS. Consider sharding only
if residual measurements justify it after reducing test cost. If sharding is
necessary, each OS's required Go gate must still depend on the complete
platform-applicable suite, and the offline CLI check must still run the
whole suite. Preserve the existing formatting, vet, build, CLI invocation,
plugin and release checks and their failure propagation.

Add concise contributor guidance in `README.md` near the local checks.
Explain how to measure an uncached run, select the smallest fixture that
proves a behavior and justify the added cost of materially expensive new or
expanded cases. Add that concrete expectation to the existing test-effectiveness
pass in `plugins/wranglr/agents/wranglr-review-tests.toml`. Keep the current
pass, read-only review workflow and report contract.

## Reproduce the independent offline profile

Use the same immutable local image already verified for the Managed Compose
checks. This is a disposable check-only run separate from
`scripts/check-cli-offline`, which sets up the required full CLI gate.
Leave the verified wrappers and their arguments intact. The image's
`/usr/local/bin/wranglr-go-check` accepts exactly `probe` or
`status-collection`. Scope all environment settings to the isolated command.

For each revision, set `source_checkout` to an available local Git
repository with complete history, `source_ref` to a full local ref at that
revision, and `revision` to the expected full commit ID. Use a private
disk-backed parent directory for `profile_parent` and a private empty
Docker client directory for `docker_config`. Set `checker_image` to the
verified full local image ID. Use a clean host Docker client environment
against the verified local rootful daemon. Prepare a fresh bundle from a
local ref and compare its advertised commit to the expected ID. Run the
following as a POSIX shell script for one sample.

```sh
set -eu
umask 077
sample=$(mktemp -d "$profile_parent/wranglr-go.XXXXXXXX")
bundle="$sample/input.bundle"
git -C "$source_checkout" bundle create "$bundle" "$source_ref"
test "$(git bundle list-heads "$bundle" "$source_ref")" = "$revision $source_ref"

status=0
(
  time docker --config "$docker_config" --host unix:///var/run/docker.sock run \
    --rm --interactive --pull=never --platform linux/amd64 --network none \
    --user 65533:65533 --cap-drop ALL --security-opt no-new-privileges \
    --log-driver none --entrypoint /usr/bin/env "$checker_image" \
    -i PATH=/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin GOROOT=/usr/local/go \
    LC_ALL=C /bin/sh -ceu '
      test "$(id -u):$(id -g)" = 65533:65533
      test "$(go version)" = "go version go1.27.4 linux/amd64"
      umask 077
      scratch=$(mktemp -d /tmp/wranglr-profile.XXXXXXXX)
      export HOME="$scratch/home" XDG_CACHE_HOME="$scratch/cache"
      export XDG_CONFIG_HOME="$scratch/config" XDG_STATE_HOME="$scratch/state"
      export GOCACHE="$scratch/build" GOPATH="$scratch/go"
      export GOMODCACHE="$scratch/modules" TMPDIR="$scratch/tmp"
      mkdir "$HOME" "$XDG_CACHE_HOME" "$XDG_CONFIG_HOME" "$XDG_STATE_HOME" \
        "$GOCACHE" "$GOPATH" "$GOMODCACHE" "$TMPDIR"
      export GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off GOENV=off GOWORK=off
      export GOFLAGS=-mod=readonly CGO_ENABLED=0
      export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null
      export GIT_TERMINAL_PROMPT=0 GIT_ALLOW_PROTOCOL=

      cat > "$scratch/input.bundle"
      GIT_ALLOW_PROTOCOL=file git clone --quiet --no-checkout --no-tags \
        "$scratch/input.bundle" "$scratch/checkout"
      cd "$scratch/checkout"
      git checkout --quiet --detach "$1"
      git remote remove origin
      test "$(git rev-parse HEAD)" = "$1"
      test "$(git rev-parse --is-shallow-repository)" = false
      git rev-list --objects --missing=error HEAD >/dev/null
      test -z "$(git --no-optional-locks status --porcelain --untracked-files=all --ignored)"
      test -d /opt/wranglr/module-seed
      cp -R /opt/wranglr/module-seed/. "$GOMODCACHE/"
      chmod -R u+rwX "$GOMODCACHE"
      cp go.mod go.sum "$scratch/"
      (cd "$scratch" && go mod download && go mod verify >/dev/null)
      cmp -s go.mod "$scratch/go.mod"
      cmp -s go.sum "$scratch/go.sum"

      started=$(date +%s)
      status=0
      go test -count=1 -json -timeout 30m ./... </dev/null || status=$?
      ended=$(date +%s)
      printf "go_test_wall_seconds=%s go_test_exit=%s\n" \
        "$((ended - started))" "$status" >&2
      exit "$status"
    ' wranglr-profile "$revision" <"$bundle"
) >"$sample/go-test.json" 2>"$sample/stderr.log" || status=$?
printf '%s\n' "$status" >"$sample/exit-status"
exit "$status"
```

Use the disposable container's disk-backed writable layer for checkout,
build cache and fixture scratch with the same storage configuration for
both revisions. Supply only the local bundle via stdin. The checker has no
network, credentials, Docker socket, host worktree mount or persistent state.
The file protocol is enabled only for staging the bundle. Keep the JSON,
diagnostics, bundles and private run details out of tracked files and
public reports. Check the exit and terminal package events before accepting
a sample. Use elapsed seconds from the example as coarse Go wall timing and
the outer elapsed time for the entire container invocation. Record aggregate,
sanitized results and the coverage mapping with the candidate.

## Validation and acceptance

Use the verified Managed Compose v2 runner `compose-v2` on local rootful
Linux amd64. Enable implementation and focused reviews and leave review
resolution off. Explicitly set `limits.corrections_per_category = 0` and
`limits.validation_repairs = 1` with a four-hour active limit.

The original job approval covers one bounded validation repair after the
first eligible, verified deterministic required check failure. One fresh
writer diagnoses the failure and makes only the minimal fix within the
approved assignment. Run all four checks again in the listed order within
the original four-hour active limit. The eligible repair requires no
additional approval for the original job. Infrastructure failures and
failures of uncertain cause are outside this allowance.

Run the following cookbook checks in order with these literal arguments
and failure classifications.

| Check | argv | `failure_exits` |
| --- | --- | --- |
| `offline-go` | `['/usr/local/bin/wranglr-go-check','probe']` | `[]` |
| `status-collection` | `['/usr/local/bin/wranglr-go-check','status-collection']` | `[]` |
| `plugin-check` | `['/usr/local/bin/wranglr-plugin-check']` | `[1]` |
| `check-cli` | `['./scripts/check-cli-offline']` | `[1]` |

The first check probes offline Go dependencies. The second runs focused
status and collection coverage. The third runs the package and plugin
checks. The fourth runs the complete CLI gate, including formatting, vet,
the full Go suite, a build and CLI invocation smoke checks. The GitHub
workflow `.github/workflows/checks.yml` runs `./scripts/check-cli` on Ubuntu
and macOS. Local checker results exercise Linux. Use the macOS CI result
for macOS validation.

If host-scratch tests, their helpers or temporary filesystem behavior change,
also run this case separately on the exact collected candidate in the same
credential-free Linux checker. Follow the staging and seeded environment
above, including a private, writable, disk-backed `XDG_STATE_HOME`. Ensure
the disposable OS temp fallback is writable and executable. Remove
`TMPDIR` only for the Go test process and its descendants, since the usual
CLI gate sets it.

```sh
env -u TMPDIR go test -count=1 -json -timeout 20m -run '^TestHostScratch' .
```

This selects the tests in `host_scratch_test.go`, including
`TestHostScratchLaunch`, `TestHostScratchReuse`,
`TestHostScratchGuestIsolation` and `TestHostScratchLegacyFrozenLauncher`.
Require the affected cases to run and pass. Keep the focused run's evidence
separate from the four cookbook check results and from the performance samples.

Acceptance requires the ordered checks on the exact collected candidate,
passing matched profiles that show a meaningful gain, the assertion and
boundary mapping for affected groups, and the contributor and reviewer
guidance. Before first draft publication, the Lead verifies the passing
matched profiles and, when applicable, the passing Linux `TMPDIR`-unset
result on the exact collected candidate. If a later repair changes the
test suite, profiling inputs or relevant scratch behavior, repeat the
affected validation on the revised exact candidate during final-head
acceptance in addition to the existing checks. Use the existing Ubuntu and
macOS gates for platform coverage before merge.
