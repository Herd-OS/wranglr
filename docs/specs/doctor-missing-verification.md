# Report missing verification in Wranglr Doctor

Phase `doctor-missing-verification` implements the owner's written brief for
this single fix. It has no prerequisite phases. The prepared topic is
`fix/doctor-missing-verification`, pinned to `main` at
`9e552d9892226b1eae3a97678450a9b4ce6c6ca5` in `Herd-OS/wranglr`.
Delivery intent is a GitHub draft PR targeting `main`, pending the owner's
choice on the exact spec.

## Behavior and scope

When `wranglr doctor` reaches verification and the project has no saved
verification, print the line `Cookbook: not set up` on stdout and the existing
`setupRequired` line on stderr. That line reads
``Project setup is required. Run `wranglr setup`.`` Return exit code 1 before
cookbook prerequisites or readiness run. Keep the earlier local prerequisite
and skill checks and their output as they are today. The absence case replaces
the verification error and its sentinel text with this status and guidance,
even if cookbook files already exist.

Handle `errVerificationMissing` in `cli.doctor` in `launch.go` before reporting
the `Verified cookbook` check. Reuse the existing classification in
`project.verified`. It returns that sentinel only when reading `verified.json`
reports a missing path and `Lstat` confirms there is no verification entry.
An entry that exists but cannot be read or parsed remains a verification error.
Once a record has been read, a missing file in its selected cookbook can also
carry `os.ErrNotExist`, wrapped by `inspect selected cookbook`. Use the
verification sentinel to select the unverified status.

Malformed or unreadable verification and missing selected cookbook files keep
exit code 1, their specific `Verified cookbook` diagnostic on stderr and the
existing explicit repair guidance. Preserve the verified status on stdout,
managed helper identity check, prerequisite and readiness checks, post-readiness
input recheck and exit behavior. Keep setup, normal Lead launch, fork and
verification storage outside the change.

## Focused regression tests

Add fixture-backed `TestDoctor`-prefixed cases in `integration_test.go`. Use
the existing temporary Git project, isolated XDG paths and fake Codex and recipe
fixtures. Invoke `doctor` through `cli.run` with distinct stdout and stderr
buffers, following the pattern in `callManagedCLI`. The combined capture used
by `invoke`, `expect` and `checkCalls` cannot establish stream placement. Keep
the cases portable across the supported Go test platforms and independent of
real Codex, credentials or Docker.

| Case | Acceptance criteria |
| --- | --- |
| No saved verification | Leave `verified.json` absent with a fixture cookbook present. Assert exit 1, the exact status line on stdout only, the exact `setupRequired` line on stderr only, and no `Verified cookbook` diagnostic, sentinel text or recipe calls. |
| Malformed verification | Write invalid JSON at the record path. Assert exit 1 and `read verified selection` and `invalid verified.json` on stderr. |
| Unreadable verification | Put a directory at the `verified.json` path. The regular-file check rejects it regardless of the test process's privileges, including as root. Assert exit 1 and the verification read and regular-file diagnostics on stderr. |
| Missing verified cookbook input | Establish a valid saved verification using fixture setup, then remove a required file such as `cookbook.md` from the selected cookbook while retaining the record. Assert exit 1 and the `inspect selected cookbook` diagnostic identifying the missing input on stderr. |
| Working verified cookbook | Use an intact fixture verification and a successful readiness run. Assert exit 0, the existing `Verified cookbook` and `Recipe readiness: passed` lines on stdout, and no stderr diagnostics or unverified status. |

For each verification error case, assert that the existing repair guidance
stays on stderr and the unverified status and plain setup-required line are
absent. Match stable application diagnostics and the relevant filename where
applicable, without depending on platform-specific filesystem error text.
Keep the existing managed helper identity and post-readiness recheck coverage.

## Validation and acceptance

Use Wranglr v0.2.18 with the verified version 2 personal Managed Compose
`compose-v2` runner, one local Linux amd64 job service. Implementation and
focused implementation reviews are enabled. Review resolution is disabled
and `corrections_per_category` is `0`.

Run the configured `required_checks` in this order and require them to pass.

| Name | Literal argv | `failure_exits` |
| --- | --- | --- |
| `offline-go` | `["/usr/local/bin/wranglr-go-check", "probe"]` | `[]` |
| `status-collection` | `["/usr/local/bin/wranglr-go-check", "status-collection"]` | `[]` |

These checks cover offline Go probe and status collection. Doctor coverage
comes from a separate required Lead check after the sandbox reviews. Archive
the exact collected candidate commit by its full object ID, extract it into
a fresh disposable directory without `.git`, and pass that directory to the
existing owner-supplied offline Doctor helper. It mounts the extraction
read-only in offline Docker and runs
`go test -v -count=1 -timeout=2m -run '^TestDoctor' .`.

Require exit 0 and inspect the verbose output for execution and passing results
of the focused cases above and the existing `TestDoctor` coverage. Record the
candidate object ID, exit status and focused test evidence separately from the
configured check receipts. The helper is Lead-side validation and stays
outside the reviewer check manifest.
