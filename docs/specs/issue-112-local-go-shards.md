# Parallel Go shards for the Linux offline CLI check

[Issue #112](https://github.com/Herd-OS/wranglr/issues/112) covers the Linux
offline adapter, shard coordination, regression tests, and candidate
validation. It builds on the Go shard planner and execution checks from
[PR #108](https://github.com/Herd-OS/wranglr/pull/108). Use the feature name in
shipped code, output, and instructions.

## Required behavior

- From the root of the clean selected candidate, `./scripts/check-cli-offline
  --parallel` runs Go shards 0 and 1 concurrently in the same pinned Linux
  offline checker. Use the existing `scripts/goshard` discovery, deterministic
  partition, plan digest and execution checks. Preserve all-package discovery,
  test assignment, and checked package and test outcomes, including packages
  without runnable tests. The parallel lane runs the ordinary Go suite
  through the two shards only. Set parallel as the no-argument default in the
  private proposed final candidate. Accept that default only if the Lead
  benchmark qualifies it. Use serial as the final default if parallel does
  not qualify. Keep both explicit lanes available.
- A parallel check can succeed only after observing successful completion
  from both shards, exactly one valid nonempty `plan=` digest per shard from
  dedicated current-run evidence, and equality of the two digests. Use the
  existing digest format. A digest precedes execution completion and cannot
  substitute for it. Keep shard identity and existing planner and execution
  evidence in captured streams. Identify the affected shard and cause on
  failure, and identify both shards for a mismatch.
- Give the local coordinator a small local-only distinction between a proven
  test failure and an execution or evidence error. The underlying goshard
  exit 1 can mean either and is insufficient for classification. Reuse the
  existing Go test event validation. For a verified failure, require a
  well-formed, complete failure sequence for the invocation, with an assigned
  test following a valid start-to-fail transition and a consistent terminal
  package failure and Go process outcome. Preserve assignment, package,
  ordering, and completion checks on the failure path. An unrelated,
  malformed, truncated, or contradictory event stream is insufficient.
  Require an ordinary test-failure termination and rule out a Go test
  timeout, which can itself emit failure-looking events. Check the Go
  runtime's timeout evidence as well as coordinator and supervisor deadline
  outcomes. Keep the hosted interface and avoid a generic result protocol.
- Return exit 1 for a verified shard test failure eligible for code repair,
  with agreeing valid plans and no independent validation or boundary
  problem. Return exit 2 for adapter-reported timeout, interruption,
  launcher or runner failure, invalid or incomplete test evidence,
  unexpected missing results, missing or invalid digest evidence, or plan
  mismatch. Preserve existing supervisor timeout or cancellation status
  when the supervisor ends the check. Any validation or boundary problem
  takes precedence over a proven test failure. Once the coordinator has
  verified the failure and both plans, it may intentionally cancel a still
  running healthy peer. Its own recorded cancellation followed by verified
  cleanup explains that peer's absent terminal result and preserves repair
  eligibility. Independently invalid peer evidence, an unexpected missing
  result, or an independent timeout or interruption remains a validation
  problem.
- Preserve the formatting check and `go vet ./...` once before the ordinary
  suite. The ordinary suite runs with `WRANGLR_PLUGIN_SMOKE` unset and
  records the expected skip of `TestPluginInstallSmoke`. After the serial
  suite succeeds or both parallel shards succeed and agree, run the
  explicitly enabled plugin smoke once. Keep the
  existing offline smoke fixture and preinstalled tools on PATH. Run the
  existing CLI build and smoke once, including the empty-PATH version,
  usage rejection, and missing-project rejection checks. Preserve the
  existing success and short-circuit behavior of the full check.
- Provide `./scripts/check-cli-offline --serial` as the diagnostic lane
  through the same offline preflight. With `WRANGLR_PLUGIN_SMOKE` unset, run
  `go test -count=1 -json -timeout 20m ./...` or retain equivalent uncached,
  package-qualified terminal events under the existing 20-minute Go test
  timeout. Preserve package completions, top-level test pass and skip
  outcomes, and packages with no runnable tests. Distinguish these ordinary
  results from the separately enabled smoke result. Run the same formatting,
  vet, and smoke checks under the existing full-check deadline. Preserve
  `./scripts/check-cli-offline --focused` and its existing comparison input,
  test selection, CLI smoke fallback, inherited smoke environment, report,
  and exit semantics. Reject unsupported argument combinations. Preserve
  `./scripts/check-cli`, its hosted Linux shard interface, the hosted workflow
  and macOS behavior.
- Preserve the existing executable, identity, Git isolation, clean
  full-history checkout, pinned toolchain, and offline dependency preflight.
  Seed and verify dependencies with the existing local module seed and verify
  that module inputs need no changes. Give each shard private writable build
  and module caches, home and XDG directories, temp space and fixtures.
  Any shared inputs must be read-only in use. Preserve the selected revision,
  checkout cleanliness, and the supervisor's receipt and stream capture.
- Install cancellation handling before starting either shard. Route a start
  failure, shard failure, timeout, or interrupt through one bounded,
  coordinator-owned teardown. Track each successful start immediately so
  partial startup still cleans up the first shard if the second fails to
  start. Stop any further launches, terminate all started shard trees,
  force termination as needed within the cleanup bound, and wait for each
  started child and its streams. Account for discovery processes, test
  executables, fixture descendants, and processes holding streams open.
  Retain available shard diagnostics. Latch failure for the entire teardown,
  including an interrupt observed while waiting or cleaning up after
  otherwise successful shard exits. Decide success only after cleanup and
  a final cancellation check. Incomplete cleanup or cancellation blocks
  success even if both exit codes and digests match.
- Preserve the existing external full-check budget and Go test timeouts.
  Keep coordinator cleanup bounded without extending that deadline.
  Managed Compose kills the checker process group at its outer deadline
  and reaps remaining descendants in the guest PID namespace. Arrange any
  child process groups so that this outer teardown still stops both trees.
  Limit changes to the project checker and its tests and documentation.
- Review `scripts/goshard` discovery for compatibility with any new helper
  or tests so ordinary discovery and hosted behavior still work. Adapt
  `scripts/test-check-cli-offline` if the dispatch seam changes. Preserve
  the fixture's check that a missing required tool prevents suite dispatch,
  and its success and failure propagation checks. Update the root README's
  offline full-check description and serial diagnostic invocation.

## Regression validation

Add fast Go regression tests in a package covered by ordinary shard discovery.
Use deterministic fixture synchronization to show that both shard processes
are in flight together. Cover successful matching results and require both
shards to finish before success. Use real subprocess fixtures for overlap
and cleanup. Verify that the coordinator waits for started children and
stops descendants, including one holding an output stream open. Cover a
second-shard start failure after the first starts and an interrupt during
cleanup after successful exits. Keep fixture deadlines short.

Exercise the real offline adapter's exit mapping and show that the configured
failure-exit handling makes a verified test failure eligible for repair
(exit 1). Cover both shard indices and the case where the coordinator
intentionally cancels and reaps a healthy peer after confirming the failure.
Show that an underlying shard exit 1 also occurs for execution or evidence
errors and cannot by itself yield repair eligibility. Cover Go timeouts with
failure-looking events, coordinator timeouts, interruption, launcher and
runner failures, malformed and incomplete failure-looking test streams,
unexpected missing results from either shard, missing, malformed or duplicate
digests, and mismatched plans. Assert adapter exit 2 or the existing
supervisor timeout or cancellation status as appropriate. Include a verified
test failure alongside a validation problem and verify non-repair
classification. Ensure the post-suite smoke cannot make a failed shard check
successful.

Required validation on the collected candidate covers `offline-go` for
offline dependencies, `status-collection` for checker status handling,
`plugin-check` for plugin validation, and `check-cli` for the real
no-argument `./scripts/check-cli-offline` invocation. Its receipt and
captured output must show the selected default lane, fast Go regression
tests, and ordinary and enabled smoke outcomes. Run
`./scripts/test-check-cli-offline` separately from the candidate root in the
pinned offline checker if it is outside default coverage, and retain its
exit and logs. Collect separate real parallel execution and comparative
benchmark evidence through the explicit lanes below, including when serial
remains the default.

## Lead acceptance benchmark

1. Start with one private proposed final commit that exposes both explicit
   lanes and defaults to parallel. Use that exact revision for both
   benchmark invocations. Managed Compose may already have run the normal
   no-argument required check on that commit before collection and the
   private Lead benchmark. Prepare separate disposable checker containers
   with the same pinned local Docker runtime, image, tool versions, and
   effective CPU configuration as the required check. Use the same offline
   module seed. Stage the exact candidate into each container from the same
   full-history bundle, with a clean full-history checkout and private,
   freshly initialized writable scratch per lane. Run as `65533:65533`.
   Use a clean environment and Git configuration with
   `GIT_CONFIG_NOSYSTEM=1`, `GIT_CONFIG_GLOBAL=/dev/null`,
   `GIT_TERMINAL_PROMPT=0`, and empty `GIT_ALLOW_PROTOCOL`. Disable
   networking and exclude host secrets, host Git settings, and shared
   writable caches. Use the pinned checker PATH and verify the Go toolchain.
   Confirm before each invocation that `git rev-parse --verify HEAD` gives
   the collected revision, `git rev-parse --is-shallow-repository` gives
   `false`, `git rev-list --objects --missing=error HEAD` succeeds, and
   `git --no-optional-locks status --porcelain --untracked-files=all --ignored`
   is empty. Check revision and cleanliness again after each completed run.
2. With the machine otherwise idle, run each of these commands once from its
   respective candidate root, sequentially and away from other validation
   load. Use the same cold scratch policy and existing full-check deadline
   for both.

   ```sh
   ./scripts/check-cli-offline --serial
   ./scripts/check-cli-offline --parallel
   ```

   Time each entire command from launch to exit or deadline with a
   monotonic timer, including preflight and smoke. Retain a separate
   receipt and both streams for each invocation outside the checkout.
   Record candidate revision, lane, argv, elapsed time, exit or observed
   timeout or cancellation, effective CPU quota and period, effective CPU
   set, and any Go parallelism overrides. Record the applied check budget.
   Report whether parallel finished within that budget. Report a precise
   speedup only when both comparable runs completed.
3. Compare the serial ordinary Go package inventory and package-qualified
   test outcomes with the union of both shards' verified outcomes. Include
   packages with no runnable tests, compare completed top-level tests,
   examples and fuzz seeds as applicable, and account for pass and skip
   outcomes and unexpected omissions or duplicates. Check the ordinary
   skip of `TestPluginInstallSmoke`, one enabled smoke pass, and completion
   of formatting, vet and CLI smoke for each full lane. Use terminal test
   events or the equivalent verified execution records for test coverage
   parity. A plan match alone cannot show parity with the serial run.
4. If the serial lane times out, record its elapsed time, reached deadline,
   partial results and actual status as a censored run. Establish parity
   on the same revision in a fresh offline checker as above. When a
   complete serial comparison is needed, the Lead may use a bounded
   diagnostic-only measurement with a 30-minute ordinary Go test timeout
   and a 45-minute outer deadline, keeping the official measurements and
   budgets intact. Reproduce the offline preflight and module seeding in
   fresh scratch, then run the serial formatting check, `go vet ./...`,
   the following test commands, and the same CLI smoke. Keep complete
   outcome evidence and separate receipts for this diagnostic.

   ```sh
   unset WRANGLR_PLUGIN_SMOKE
   go test -count=1 -json -timeout 30m ./...
   WRANGLR_PLUGIN_SMOKE=1 go test -count=1 -json -run '^TestPluginInstallSmoke$' .
   ```

   Retain both original statuses and elapsed times. If parallel completed
   within the original budget and serial reached its deadline, establish
   test and smoke parity with the bounded diagnostic on the same revision.
   Treat the observed serial wall time at timeout as a lower bound and
   report the comparison without a precise speedup. Keep the diagnostic
   timing, budget and actual outcome separate from the original pair.
   A failed or timed-out diagnostic cannot establish parity. Preserve the
   original serial timeout status regardless of the diagnostic outcome.

5. Keep parallel as the final default only when the real parallel lane
   completes within the existing budget with equal test and smoke coverage
   and better elapsed wall-clock performance. A parallel completion before
   the serial timeout can qualify once parity is established under step 4.
   If both runs complete and parallel is no faster, report the measured
   result and use serial as the final default. Use serial whenever the
   available evidence fails to qualify parallel. When parallel qualifies,
   use the normal no-argument required check on the exact benchmarked
   commit. A passing no-argument receipt already captured for that exact
   revision is sufficient for this check.
6. If serial is selected, collect the actual serial-default final revision
   and run the normal no-argument check and all other applicable required
   validation on it. Carry forward the earlier explicit comparison only
   after verifying that the exact diff changes only default dispatch and
   that both explicit invocations behave identically across the two
   revisions. Bind that verification and the original benchmark receipts
   and parity evidence to both revisions. If a change outside default
   dispatch affects measured behavior, repeat both explicit measurements
   and the parity comparison on the same updated candidate under the
   original conditions. Bind the official no-argument receipt and other
   applicable required validation to the actual final revision.

Acceptance requires successful official checks for the final default,
applicable separate fixtures, real explicit parallel exercise, a recorded
same-candidate comparison, and reviewed cleanup and classification evidence.
A parallel default additionally requires proven parity and the qualifying
timing result above. A serial default requires the recorded result explaining
why parallel was not activated. Resolve any failures of the shard execution
contract before acceptance. Keep raw diagnostics, private receipts and
benchmark records in private job evidence. The Lead reviews the collected
candidate and benchmark before acceptance and any publication.
