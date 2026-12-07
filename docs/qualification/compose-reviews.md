# Credential-free qualification for managed Compose reviews

This procedure is pending separate Main Lead authorization for Docker on the
reviewed isolated daemon. It needs an absent login locator and makes no model
requests. Use the model-free pinned-runtime test and the deterministic Go
fixtures as prerequisites. Their results establish CLI configuration and
runner behavior under simulation.

## Freeze the inputs

1. Record the exact implementation commit and release-candidate binary hash.
   Freeze a managed kit with `implementation_reviews = true`, explicit
   zero corrections, the reviewed local Linux amd64 image ID, exact Engine
   and Compose versions, and a canonical absent login locator outside project
   and Wranglr state. Record the daemon identity and the three pinned Codex
   executable hashes. Use a disposable project without remotes, preserved
   outside the implementation checkout.
2. Create a deterministic local fixture with a sealed spec commit, a linear
   implementation candidate, and one passing literal check that writes
   distinct known stdout and stderr. Record the exact OIDs, bundle headers,
   spec bytes and mode, and original stream lengths and hashes. Stage the
   review manifest with the production manifest writer. Keep the fixture
   ledger separate from production jobs. Seed the stopped writer state and
   collection binding as fixture data in the approved disposable volume.
   Label these records as synthetic. They establish inputs to the probe and
   make no claim about native writer execution.
3. Use the frozen entry point and production Compose transport for
   `review-prepare`, `review-probe` and `review-clear`. A fixture harness can
   invoke these under the normal owner lock with the staged fixture binding.
   Confirm the actual frozen guest binary is mounted, and stop before any
   review turn. Exercise all three known pass-instruction selections in fresh
   slots. Record the probe response and compare its Git and manifest facts to
   fixture inputs.

## Observe the boundary and cleanup

1. Retain the daemon's actual create, inspect and removal observations for
   each exact resource ID. For the probe require network mode `none`,
   unprivileged launch at UID/GID 65534, no login mount, a read-only root,
   private tmpfs, and only the one read-only owned view subpath plus the
   frozen executable bind. Require absence of writable aliases, the writer
   checkout and supervisor storage, raw bundles, other passes' homes, host
   checkout and Docker socket from the reviewer process. Run no check inside
   the review probe.
2. Require the actual guest probe to read the expected tracked bytes, direct
   Git ref and check streams. Require the guest to observe `EROFS` under the
   checkout, Git refs and check stream directory, and to create and remove a
   file in private scratch. Preserve the sealed manifest digest and Git
   observations from `review-probe.json`.
3. On the same daemon verify every probe container exited at PID zero and
   that each exact container ID is absent after removal. Verify the review
   view is absent after each clear. Use frozen stop under the same ownership
   record to verify final absence of the volume and any owned network. Record
   the stop acknowledgement and independently query the registered resource
   identifiers. A lost acknowledgement or mismatch leaves qualification
   unresolved until the owner record and daemon agree.
4. Retain the candidate ID, tool versions, fixture identities, sanitized
   inspect responses, probe receipts and exact removal observations
   together. Keep actual Docker observations distinct from fixture
   state and host simulation output. A live acceptance turn has its own
   approval and evidence requirements in the specification.
