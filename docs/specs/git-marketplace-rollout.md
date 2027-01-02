# Roll out the official Wranglr Git marketplace

Finish [issue #106](https://github.com/Herd-OS/wranglr/issues/106) following
[PR #120](https://github.com/Herd-OS/wranglr/pull/120). Update only README
install, update, migration and recovery guidance. Keep `wranglr-local` and
`wranglr@wranglr-local` through this rollout and leave the rename to #124.
Preserve release workflows and refs, code, tests, running jobs and regular
installations.

## README contract

After the promotion gates pass, make the official Git marketplace the default
with Codex CLI 0.172.0 or newer. Install the checksum-verified Wranglr release
binary using the existing procedure. Use the same Codex home throughout and run
these commands in the target project.

```sh
codex plugin marketplace add Herd-OS/wranglr --ref plugin-stable
codex plugin add wranglr@wranglr-local
```

For routine updates, run `codex plugin marketplace upgrade wranglr-local`, then
`wranglr doctor`, then start a fresh Lead. Make no guarantee or attribution of
startup refresh. Reserve manifest, cache-path and skill-path checks for private
verification evidence or targeted troubleshooting.

Upgrade the binary independently using the existing checksum-verified release
procedure when the CLI and installed plugin share a valid
`wranglr-cli-skills-vN` contract. For the first legacy transition, upgrade the
binary and corresponding contract-capable plugin together. Legacy binaries
require an exact release and reject Git registrations. Missing contracts require
a paired upgrade.

Use the same sequence for the one-time archive-to-Git switch and pin rollback.
Use the intended Codex home and target project throughout, and inspect the
effective project and user configuration. Stop on any failed command, ambiguous
state, partial switch or managed setting that prevents the switch. Keep unrelated
entries and the verified archive, its extracted source and its matching binary
untouched. Keep the verified manual archive procedure for fallback.

1. Use scoped native plugin and marketplace listings in that home and project
   to confirm the intended existing `wranglr@wranglr-local` installation and its
   `wranglr-local` registration. Use `codex plugin marketplace list --json` for
   the marketplace listing.
2. Run `codex plugin remove wranglr@wranglr-local`.
3. Run `codex plugin marketplace remove wranglr-local` and confirm removal of
   that registration.
4. Add the intended official source and ref. For migration, run
   `codex plugin marketplace add Herd-OS/wranglr --ref plugin-stable`. For
   rollback, run `codex plugin marketplace add Herd-OS/wranglr --ref plugin-vX.Y.Z`
   with `X.Y.Z` replaced by the known-good version.
5. Reinstall with `codex plugin add wranglr@wranglr-local`.
6. Verify the registered source and ref, the actual installed version, contract
   compatibility and enablement. For rollback, also verify the marketplace
   snapshot release and require both releases to match the pin.

Confirm source and installed state before using the verifier in recovery
because `wranglr plugin install` can bootstrap an archive when the installation
is missing. Routine refresh follows the existing registration.

## Promotion evidence and review

Carry forward accepted clean Git install and fresh Lead on 0.2.34, native
refresh from 0.2.32 to 0.2.34 without reinstall, disposable and regular
archive-to-Git migration with Doctor and fresh Lead, and Doctor and Lead with
binary 0.2.34 and plugin 0.2.35 on the same contract. Limit new live work to the
following gates.

- **Rollback.** In a fresh disposable Codex home isolated from regular settings,
  prefer the official `plugin-v0.2.35` pin for a deterministic baseline. Verify
  the immutable known-good `plugin-v0.2.34` ref read-only at GitHub, then exercise
  the exact documented sequence in that home and project. Confirm the
  installation and registration with scoped listings, remove the plugin first,
  remove the marketplace and confirm removal, add the official source at
  `plugin-v0.2.34`, reinstall the plugin, and verify source and actual installed
  release. Apply the documented stop conditions. Use a compatible
  checksum-verified released binary. Before and after, record native canonical
  source/ref, the snapshot release separately from the actual installed release,
  cache root and manifest, contract, enablement, fresh scoped discovery of Lead
  and Setup at that root, and the Wranglr verifier result. Require the snapshot
  and installed releases to match the respective pins before and after the
  switch. Preserve immutable refs, job evidence and regular state. This gate
  needs no fresh interactive Lead.
- **Offline discovery.** Use real Codex CLI 0.172.0 and the current CLI (0.180.0
  at planning), and a compatible released binary. Reuse intact official Git
  snapshot and cache state from disposable rollback staging where practical.
  Treat setup as fixture preparation. Enforce network denial for the entire
  verifier process tree with Linux `unshare --user --map-root-user --net` or
  equivalent. Run `wranglr plugin install` against the existing Git copy to
  verify Lead, without authentication, model calls, refresh or reinstall. If
  offline Setup discovery needs verification, use a separate native skills
  discovery check scoped to the same cache root under network denial. Compare
  native source/ref, snapshot, installed release/root/manifest, contract,
  enablement and required skill paths before and after. Require the verifier to
  succeed without archive fallback or mutation of installation state.

Keep the detailed rollback and offline discovery records in private verification
evidence. Record the platform, exact Codex CLI, Wranglr binary and installed plugin
versions, and outcome for each offline run. Mark any release without a recorded
run as lacking offline evidence. Limit README claims to existing-install checks
on the tested platform and versions. Make no wider offline support claim.
Interactive sessions may still require network and authentication.

Clean up owned temporary homes after recording the evidence. If either required
environment or verification fails, record the precise gap and retain the archive
default. Report genuine defects separately.

Use verified personal Managed Compose v2 with implementation and focused reviews
enabled, resolution disabled, an empty required check list for this docs-only
change, and no validation repair. The Lead separately reviews the collected
README candidate with `git diff --check` and checks scope, commands, sequence
and links. The Lead records disposable live verification against the exact
documented steps.

The owner chooses how to deliver the rollout. Scope the PR to #106
documentation and verification. Use `Closes #106` once in the PR description
only after all acceptance criteria pass, including the rollback and offline
discovery gates.
