# Run Wranglr’s full CLI check offline before review

Planning trace `wranglr-offline-cli-check`.

Base `959987c410a77d14a996494306967cdf2824e5f6` on `main` includes
PR #53’s publishable spec contract (`6a4a58bd4f91f3ce2d48e461274fceac7eed1807`)
and PR #54’s managed fixture ownership fix. PR #54 qualified the full CLI
suite on the pinned checker under the real checker UID and GID, with clean
full Git history and offline, credential-free execution.

## Scope

Add an executable `scripts/check-cli-offline` and document the Wranglr
project’s managed check in the README’s local checks section. The adapter
runs the unchanged `./scripts/check-cli` from the candidate repository root.
It runs formatting, vet, the full Go test suite, the build and the built
binary’s CLI assertions. Keep the existing CI entry point and checker image.

Use the existing Managed Compose setup, implementation collection and
focused review interfaces. Scope this change to the Wranglr repository.
Global runner defaults, generic lifecycle changes, automatic repair,
publication, releases and a new temporary-directory configuration feature
are outside scope.

## Named check

Register this exact row in the separately reviewed Wranglr project setup.

```toml
[[checks]]
name = "check-cli"
argv = ["./scripts/check-cli-offline"]
failure_exits = [1]
```

Keep `setup_check = "offline-go"`. For the implementation handoff that
validates the adapter, use these exact `required_checks` mappings in order.

| Name | Literal argv | `failure_exits` |
| --- | --- | --- |
| `offline-go` | `["/usr/local/bin/wranglr-go-check", "probe"]` | `[]` |
| `status-collection` | `["/usr/local/bin/wranglr-go-check", "status-collection"]` | `[]` |
| `check-cli` | `["./scripts/check-cli-offline"]` | `[1]` |

The probe provides the short setup proof and an implementation sanity check.
The status-collection check provides focused coverage of collection.
Both are useful independently of the full suite.

## Adapter behavior

- Use the pinned Linux amd64 image’s Go 1.27.4 toolchain at
  `/usr/local/go` and module seed at `/opt/wranglr/module-seed`. Verify the
  executable prerequisites, toolchain, usable offline module inputs and
  writable private scratch before starting the suite. Check module
  availability without writing to the seed or candidate module files.
- Start from the check runner’s sparse environment. Use a fresh
  permission-restricted scratch directory with private HOME, XDG cache and
  config, Go build cache, GOPATH, module cache and temporary work area. Copy
  the seed into the scratch module cache and make the copy writable by the
  checker. Use `GOROOT=/usr/local/go`, enable the pinned Go binaries on PATH,
  and set `GOTOOLCHAIN=local`, `GOPROXY=off`, `GOSUMDB=off`,
  `GOENV=off`, `GOWORK=off`, `GOFLAGS=-mod=readonly` and `CGO_ENABLED=0`.
  Leave GOOS and GOARCH unset. Use the existing guest scratch and cleanup
  lifecycle. Any host-side qualification scratch must be private,
  disk-backed and outside the project.
- Run as the actual checker UID and GID `65533:65533`, with no network,
  no credentials and no added mounts or privileges. Require the inherited
  `GIT_ALLOW_PROTOCOL` to be present and empty. Preserve that value and the
  isolated Git configuration. The fixture-local Git protocol allowances
  already in the suite remain scoped to their own subprocesses.
- Require a clean, non-shallow Git checkout with full reachable history
  at the candidate. Managed checks stage a disposable checkout from a full
  branch bundle. Preserve the repository root as the suite’s working
  directory. Keep adapter writes in its private scratch.
- Expose adapter preflight or setup failure as exit `2` with a concise
  diagnostic. After a successful preflight, execute the supplied
  `./scripts/check-cli` directly and preserve its result. Exit `0` means the
  entire suite passed. A normal suite exit `1` maps to `check_failed`.
  Runner launch, signal and timeout statuses retain their existing meaning.
  A failed exec of the suite or any other unclassified exit is infrastructure
  failure. Keep the ordinary check output available to the runner’s capture.

## Setup and implementation handoff

Review the adapter spec first. Register and reverify the mapping only after
separate exact approval of an isolated personal project setup using private
configuration and verification state. The normal setup proof selects only
`offline-go`, so it can verify the setup at the base before the
candidate-relative adapter exists. Native setup proof uses the existing
approved managed login boundary. The checker receives no credentials.
Installation, proof and sign-in are outside the tracked implementation scope.
If the pinned runner cannot verify the isolated setup with the existing
approved login, report the gap and stop. The active profile and all existing
sealed handoffs retain their original bindings.

Once that profile is verified, prepare and obtain exact approval for a fresh
implementation handoff from the pinned base with this reviewed spec and the
ordered mappings above. Use version 2 `compose-v2`, the local Linux amd64 job
service, implementation and focused reviews enabled, review resolution
disabled, zero runtime corrections and the approved 14,400-second active
limit. The writer introduces the adapter before collection stages the exact
candidate `C` and resolves the repository-relative executable. Actual check
execution uses the remaining shared active reservation after the writer
turn. Confirm there is enough remaining time for the full suite and the
other selected checks. The suite’s Go test deadline stays at 20 minutes.
The earlier strict qualification’s 25-minute outer guard was separate from
that deadline, the short setup proof and the current job’s reservation.

## Acceptance

1. Verify that `scripts/check-cli` and its CI invocation are unchanged
   relative to the base and that the candidate adds the documented
   executable adapter. Observe the exact `C` checkout, full reachable Git
   history, clean tracked inputs, actual checker UID and GID, explicitly
   empty inherited Git protocol allowlist, private scratch, and absence of
   network and credentials. Run the complete suite at `C` under those
   conditions. Preserve distinct evidence for any independent strict replay
   at `C` performed outside the normal receipt path.
2. Verify the normal collection receipt for `C` carries the sealed order
   and the exact `check-cli` name and argv with normal exit `0`, verified
   tracked inputs and matching stdout and stderr sizes and digests. The
   required successful run is the full unchanged suite through this named
   check. Focused review can begin once all selected checks pass.
3. Use disposable fixtures to validate failure handling. A deterministic
   suite failure exits `1`, records `check_failed` and ends validation
   without independent review or a correction. An adapter prerequisite
   failure exits `2` and blocks as infrastructure failure. An executable
   launch failure, signal or exhausted deadline remains distinguishable in
   the runner’s status and also blocks review. Fixture outcomes provide
   failure-path evidence. A green result requires the full suite at `C`.
4. Report any missing toolchain or module seed, checkout or credential
   boundary discrepancy, insufficient reservation, unsupported isolated
   registration or missing exact-candidate receipt as a validation gap.
   Keep image pins, host paths, raw logs, job details, login and verification
   records, and review data in private evidence.
