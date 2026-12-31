# Managed Compose cookbook

`compose.toml` pins the local image ID, Engine and Compose versions,
the isolated native Codex login file locator and literal project checks. Review
this file with `wranglr.toml` and `compose.json` before proof. The
`wranglr-compose` entry point is a regular copy of the exact release
that materialized this kit.

This selection runs on a Linux amd64 host with a local rootful Docker daemon.
The reviewed image supplies the exact pinned Codex binary, Git and any
project dependencies. The runner creates an owned volume for job Git and
private supervisor state, and one Compose service at a time. Only native turn
containers join the job's dedicated bridge and receive the separately approved
regular 0600 login file through a read-only single-file mount. After preflight,
the supervisor copies the file to the native UID's private Codex home on the
container's existing tmpfs. Native Codex can refresh its copy there. The
native UID, including the tools it runs, can read the copy during the turn. The
supervisor removes that home and verifies absence after the turn. The host
also verifies removal of the exact container. The owner-provisioned source
is read-only throughout. Checks use a separate checkout with no login mount,
copied login, or network access.
Prepare, collection, checks and credential-free qualification run offline.
Codex and its tools share the owner-approved network during native model
turns. Tools can reach any destination the network allows. A read-only
checkout does not prevent data from leaving it.
No user Compose files or host working copy enter the boundary.

For setup start and resume and ordinary readiness, Docker mounts the
checkout and its Git metadata read-only without a writable alias. The
disjoint supervisor directory stays private. Before launch the native UID
verifies reads, EROFS write refusals and writable private scratch. The
supervisor rechecks Git after the turn. The CLI uses Docker's enforcement
for these turns. The implementation writer uses the job's writable checkout.

Stop fences launches using the private job owner record. It reconciles
the exact daemon, container, network, and volume before acknowledging
cleanup. A terminal retain preserves the job volume when work might
exist only there. A permanent destroy removes the owned resources and
keeps the host evidence and owner record.

Setup proof uses the configured project check and exact-root native resume.
Only the observed setup rollout crosses into the resume container. If the
login copy changes during start, its state is uncertain, or the approved
source changes before resume, the proof stops and reports the need for a
fresh owner-approved proof. The separate
pre-release native acceptance gate requires its own authorization. The
managed runner supports an initial implementation turn with explicit zero
corrections and no focused reviews or checkpoints.
Enable focused reviews for staged validation. Leave resolution disabled.

## Wranglr offline example

For a future job on a release supporting staged validation, retain the
existing image and runtime pins. Include the following registry in the
reviewed settings. The setup probe stays independent of the job checks.

```toml
implementation_reviews = true
setup_check = "offline-go"

[[checks]]
name = "offline-go"
argv = ["/usr/local/bin/wranglr-go-check", "probe"]
failure_exits = []

[[checks]]
name = "status-collection"
argv = ["/usr/local/bin/wranglr-go-check", "status-collection"]
failure_exits = []

[[checks]]
name = "plugin-check"
argv = ["/usr/local/bin/wranglr-plugin-check"]
failure_exits = [1]

[[checks]]
name = "check-cli-focused"
argv = ["./scripts/check-cli-offline", "--focused"]
failure_exits = [1]

[[checks]]
name = "check-cli"
argv = ["./scripts/check-cli-offline"]
failure_exits = [1]
```

For a fresh personal kit choose **Set up a Docker sandbox** in
`wranglr setup`. An ordinary launcher upgrade preserves saved settings.
To change the registry use `wranglr setup --interactive`. Under its active
attempt and bound launcher use `wranglr setup-compose ATTEMPT stage SETTINGS`
(or `restage`). Inspect the preview, settings diff, literal checks, pins,
backup, proof scope and revision containing this adapter. Follow login,
boundary and exposure review. After **Install and verify**, run
`wranglr setup-compose ATTEMPT install --owner-confirmed PREVIEW_ID REVISION REVIEW_TOKEN`
(use `upgrade` for an intact verified installation), then
`wranglr setup-proof ATTEMPT personal --owner-confirmed PREVIEW_ID REVISION`.
After proof and cleanup, enter `/exit` to save verification and run
`wranglr doctor`. Restaging or changing scope requires a new decision.
Reconcile interrupted upgrades and uncertain cleanup before proceeding.
Keep old approvals bound to their own frozen inputs and honor any live
setup drift checks.

On staged collection the supervisor supplies `WRANGLR_CHECK_BASE_OID`
from the sealed execution start. Linked jobs compare with their predecessor,
including after a validation correction. The focused command runs changed
root tests and same-stem siblings, falling back to CLI smoke tests.
Inspect the candidate report and both recorded streams. Exit 1 indicates
a verified failure. Exit 2 indicates invalid inputs or insufficient evidence.
The final command runs the unchanged offline suite, including
`go test -timeout 20m ./...`.
