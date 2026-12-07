# Managed Compose: Direct, Independent Reviews

## Outcome

Extend the managed Compose runner merged in PR #18 to optionally run
complexity, correctness and test-effectiveness reviews, in that order,
against one validated implementation commit. Wranglr launches each reviewer
directly in a fresh Codex process and receives its report directly. No parent
delegates or relays a review. Do not change the writer path, custom cookbooks,
automatic correction policy, or existing review-resolution paths.

## Dispatch and isolation

- Reuse the existing review scheduler, time reservations, report schema and
  coverage rules. Bind each pass to the sealed spec, pass identity, exact
  candidate, collection digest, approved instructions, brief, schema and
  original check manifest/streams. Do not rerun checks or allow the reviewer
  to mutate the writer's checkout or authoritative evidence.
- Build a fresh disposable, self-contained view from the verified Git bundles.
  Mount the candidate tree, Git metadata and curated check streams read-only
  with no writable aliases. Use a new private Codex home and scratch per pass.
  The process must not have access to the writer state, sibling review state,
  supervisor state, raw transfer bundles, host credentials, Docker socket, or
  the host checkout. Disable project-native overrides and unrelated tools and
  config using the supported pinned runtime. Verify actual mounts and effective
  UID before launch and inputs again after the process and descendants exit.
- Use the same pinned complete native CLI runtime as the writer. Invoke a
  fresh, ephemeral Codex root with the exact verified pass instructions
  as trusted launch input, the existing brief, structured schema, original
  JSONL and unmodified last-message capture. Select instructions
  deterministically from shipped assets, never from candidate-controlled
  config. Disable delegation for direct reviews and verify the effective
  configuration. No inherited sessions, previous results or resume.
  Start by proving model-free that the pinned configuration supports the
  required launch policy with no nested sandbox in the Docker boundary;
  report an exact blocker if it cannot. No App Server turn driver or auth proxy.
- Docker supplies the read-only policy. The native CLI may run without its
  nested sandbox only inside the verified boundary; do not claim Codex-native
  read-only mode. Codex and its tools share the explicitly owner-approved job
  network during the live turn. Explain that any destination allowed by that
  network is reachable and read-only mounts do not prevent data leaving the
  container. Prepare, transfer verification and offline qualification have
  no guest network or login. Reuse the turn-private isolated login practice
  only for the turn; never write back to the source or retain the copy.
- Keep one exclusive bounded launch per slot, reuse the managed ownership
  fence for all effects and supervise deadlines inside the actual boundary.
  Fence late launches, reap descendants and verify per-slot and final removal
  of exact resources and copied login even when outcome evidence is partial.
  Do not automatically retry, resume, self-fix findings or start a new writer.

## Evidence and compatibility

Add a narrowly gated managed direct route for the initial reviews. The host,
not an incoming receipt, selects the route from the verified sealed/frozen
managed runner. Record verified pass instruction identity, a single direct
launch, a fresh private home and a distinct completed native root from
original events. Do not report a delegated role, child count or inherited route
that did not occur. Keep all existing Git, input, timing, report-digest,
freshness, coverage, and cleanup checks. Custom cookbook receipts retain
their existing native delegation verification; direct evidence cannot
satisfy saved context, original reviewer or replacement verification.
Keep managed review resolution and checkpoints disabled and require zero
corrections. Do not reinterpret earlier frozen jobs or silently enable reviews
in an installed cookbook. Document normal setup, explicit opt-in and reverify.

## Verification

- Deterministic: cover all three ordered slots on the exact validated commit,
  pass-instruction mismatch, launch duplication and stale roots/homes, wrong
  evidence route, mount and input drift, missing/altered streams, incomplete
  coverage, report binding and cleanup after refusal, timeout and transport
  loss. Show custom delegation and resolution checks still reject managed
  direct receipts and that writer/packaging checks pass. Keep fixture
  simulators distinct from actual execution evidence.
- Credential-free Docker: from a frozen kit on the reviewed isolated daemon,
  show the job UID can read the expected tracked file, Git refs and check
  streams; writes to all three are denied, writer/supervisor state is
  inaccessible and private scratch works. Verify exact resource cleanup.
- Live, separately authorized: run one disposable fixture without remotes or
  publication, with an isolated login, a passing literal validation command,
  explicit zero corrections and at most 600 active seconds total. Seed
  independent reviewable issues in the three scopes. Confirm actual distinct
  fresh roots and pass instructions, the common Git/collection/manifest
  identities, findings or explicit gaps, no check reruns or candidate changes,
  and exact absence of copied login and owned resources. Stop on uncertainty.
  This spec authorizes no live run, credential provisioning, release or push.

References: `job_review.go`, `job_review_wire.go`, `job_review_history.go`,
`compose_engine.go`, `compose_recipe.go` and the cookbook's Focused
Implementation Reviews section. The real M4.2 attempt stays separate until
both runners merge and are released.
