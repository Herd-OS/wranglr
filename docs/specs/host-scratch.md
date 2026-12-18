# Host scratch under Wranglr state

Tracking issue #58. Deliver one focused PR covering Wranglr's launcher and host
helpers, regression coverage, and the corresponding `README.md` update.

## Scratch selection and reuse

When `TMPDIR` is unset or empty, use `$XDG_STATE_HOME/wranglr/tmp` as host
scratch. Apply the existing XDG state rules. An absolute `XDG_STATE_HOME`
takes precedence and the fallback is `$HOME/.local/state`. Create the default
on demand with access restricted to the current user. Before reusing the
default for a scratch allocation, verify that it is a real directory owned by
the effective user with all group and other permission bits clear. Reject an
unsafe default, including a symlink at the selected path. Report the path and
reason and leave unsafe directories as found. Use the selected location or
fail the operation. Allocate unique temporary entries for concurrent work.

A nonempty caller-supplied `TMPDIR` takes precedence. Anchor a relative
override to the caller's working directory so host subprocesses use the same
location after changing directory. Preserve OS path traversal semantics for
absolute and relative overrides. In particular, the OS must traverse a
symlink before applying a following `..`, and an intervening missing
component must still cause the operation to fail. Preserve that behavior when
deriving paths, passing them to host helpers, and cleaning up entries. Report
the attempted path and cause if a selected path cannot be used. Preserve the
override directory's ownership and permissions, and remove only the temporary
entries that Wranglr owns.

Keep the origin of the selected path throughout the host invocation and
across controlled nested host invocations, including the frozen Managed
Compose launcher. Exporting the effective `TMPDIR` must preserve whether
it was selected by default or supplied explicitly. Later allocations in both
the parent and controlled children must reject default reuse if the selected
directory has become unsafe through a mode change or replacement. Apply the
ordinary override permissions behavior to a caller's explicit selection.
Both locations must support execution of the private copies of verified
recipes. Document the default, the override, and the execution requirement
in `README.md`.

## Host operations and guest isolation

Apply the host policy to setup and setup proof, plain `wranglr doctor`, fresh
Lead and fork launches, and planning and job helpers. Include both paths that
pin a verified recipe executable, the Managed Compose readiness client's
temporary directory, host implementation bundle verification, and host
continuation remote-ref observation. Also use host scratch for these
disposable inputs currently allocated beside durable state:

- The Docker client directory in the managed setup boundary check
  (`checkReviewedComposeBoundary` in `compose_setup_review.go`).
- The isolated bare verification store for the job bundle
  (`createJobBundle` in `job_inputs.go`).
- The base transfer pack used to initialize the planning checkout
  (`planningGit.initialize` in `plan_git.go`).

Keep setup state, prepared checkouts, durable proof and job evidence, and
artifacts in their established locations. Keep temporary state used for
same-filesystem atomic publication alongside its destination.

Pass the effective `TMPDIR` to native host Codex sessions, verified recipe
processes, and their nested host helpers. The frozen Managed Compose launcher
must receive it in its restricted host environment and use the selected
location without recomputing the XDG default. Preserve the existing
environment allowlists and credential isolation apart from the necessary
scratch selection information for host processes.

Keep guest scratch, mounts, and process environments guest-local, including
the guest `/tmp` tmpfs, guest-private Codex scratch, and the offline check
environment. Keep host scratch paths out of guest commands and environments,
recipe request data, the Compose model, and container mounts. Preserve
compatibility with the cookbook format, installed cookbooks, setup
verification, and the job agreement. Preserve the applicable check that the
frozen Managed Compose executable matches the running launcher.

## Failure reporting, verified bytes, and cleanup

Report the failing host scratch operation, actual path, and underlying
filesystem error for failures to create, write, or finalize temporary
entries. If a verified recipe copy cannot start, identify the path of the
copy and retain the OS execution error. Preserve the distinction between
scratch or recipe launch failures, changes to verified inputs, and failures
returned by a successfully started recipe. Keep those distinctions in setup,
doctor, and job reports.

A Managed Compose readiness scratch failure after verification and pinning
must reach doctor and private job readiness with the actual operation, path,
and cause. Doctor must exit unsuccessfully without setup or cookbook repair
advice for a scratch failure. Retain the existing setup remedy for genuine
verification failures and leave existing verification intact after a failed
attempt. Keep private job readiness diagnostics limited to the validated
scratch failure detail and preserve existing restrictions on recipe output
and credentials. A bounded, validated mechanism within the existing
launcher and recipe boundary is acceptable. Preserve the cookbook and job
protocols.

Execute only the private executable copy of verified recipe bytes. Retain the
input verification, digest checks, copy-time checks, and process bounds.
Remove the copy after execution and on preparation, start, execution, or
cancellation failure. Clean up disposable host helper entries at their
existing lifecycle boundaries and preserve evidence retention.

If Managed Compose stages a separate executable for the guest mount, use the
verified bytes and keep host scratch outside the guest boundary. Ensure the
host or a durable independent owner can clean up the owned executable even
when the recipe process is killed while staging it or while the guest uses it.
Track ownership in time to recover partial staging. Remove only owned copies,
when the boundary no longer needs them, on success, failure, or cancellation.
Preserve the existing container lifecycle and evidence.

## Validation and acceptance

Use the verified Managed Compose v2 job agreement with one local Linux amd64
job service. Enable implementation and focused implementation reviews.
Disable review resolution.

Use only these checks, in order, from the repository root in the approved
boundary. Use the existing cookbook and check definitions and keep repository
and global default check selection.

| Check | Literal argv | `failure_exits` |
| --- | --- | --- |
| `offline-go` | `["/usr/local/bin/wranglr-go-check","probe"]` | `[]` |
| `status-collection` | `["/usr/local/bin/wranglr-go-check","status-collection"]` | `[]` |
| `plugin-check` | `["/usr/local/bin/wranglr-plugin-check"]` | `[1]` |
| `check-cli` | `["./scripts/check-cli-offline"]` | `[1]` |

Add focused, deterministic regressions to the suite run by `check-cli`,
using disposable fixtures. The check sets `TMPDIR`, so explicitly remove it
for isolated invocations testing the unset path.

- With `TMPDIR` removed, exercise setup, plain doctor, and an ordinary Lead
  launch under isolated XDG state. Check the fallback under isolated `HOME`
  with no absolute `XDG_STATE_HOME`. With the default precreated at mode
  `0755`, assert a nonzero exit and a diagnostic with the actual path and
  permission reason. Verify that the directory mode is preserved and no
  scratch fallback occurs.
- Cover a mode change and an unsafe replacement after default selection. Check
  rejection on later parent allocation and in a controlled nested host
  invocation. Exercise the explicit override
  through a changed child working directory and through verified recipe
  children, including the managed environment. Verify that the override
  directory and its permissions survive. Use a symlink followed by `..` and
  a missing component followed by `..` to distinguish OS traversal from
  lexical cleanup.
- Exercise the managed setup boundary client, job bundle verification store,
  and planning base transfer pack with a selected scratch fixture. Check that
  their temporary entries use and are removed from that location. Preserve
  the verified-bytes regression that replaces the cookbook entry after
  snapshot creation, and cover cleanup after failed recipe preparation or
  execution.
- Cause a scratch filesystem failure after the managed recipe has been
  verified and pinned. Assert the operation, path, and cause through doctor
  and private job readiness, and check that doctor omits setup advice.
  Exercise a recipe execution-location failure without a privileged mount
  and retain the setup remedy assertion for a genuine verification failure.
- Exercise cancellation during creation and active use of any separately
  staged guest executable. Assert cleanup by the owning host or boundary
  after release, including partial staging, with unrelated entries preserved.
  Reuse the existing guest and Compose fixtures to check guest scratch and
  environments for the host default and explicit override.
