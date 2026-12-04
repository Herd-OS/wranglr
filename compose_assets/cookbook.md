# Managed Compose cookbook

`compose.toml` pins the local image ID, Engine and Compose versions,
the isolated API key file locator and literal project checks. Review
this file with `wranglr.toml` and `compose.json` before proof. The
`wranglr-compose` entry point is a regular copy of the exact release
that materialized this kit.

This selection runs on a Linux amd64 host with a local rootful Docker daemon.
The reviewed image supplies the exact pinned Codex binary, Git and any
project dependencies. The runner creates an owned volume for job Git and
Codex state, and one Compose service at a time. Only native turn containers
join the job's dedicated bridge and receive the separately approved
0600 API key file as a read-only single-file mount. The supervisor supplies
the key only to requests to the fixed OpenAI API via a job-local loopback
channel limited to the launched native process. Native Codex receives a local
client marker. Validation uses
a separate check checkout and has neither the key mount nor network access.
No user Compose files or host working copy enter the boundary.

Stop fences launches using the private job owner record. It reconciles
the exact daemon, container, network, and volume before acknowledging
cleanup. A terminal retain preserves the job volume when work might
exist only there. A permanent destroy removes the owned resources and
keeps the host evidence and owner record.

Setup proof uses the configured project check and exact-root native
resume. It does not authorize managed implementation acceptance or a
feature job. The managed runner supports only an initial implementation
turn with explicit zero corrections and no focused reviews or checkpoints.
