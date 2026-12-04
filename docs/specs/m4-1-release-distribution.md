# M4.1: Release Distribution

**Inputs:** Herd-OS/wranglr at `3c404afcf160b0c14315393d62d15ded7cad5474`
(M3.4, merged PR #16); [approved design](../designs/wranglr.md), SHA-256
`c757c7e69735b6e88c4d2c5ec5213713455062b0dc764074307e6719d13db1a2`.
Lead observed that GitHub immutable releases were disabled and not enforced by
the owner, with no published releases. This is planning evidence only; recheck
before publication and never change the setting as part of this work.

## Version and assets

- The intended first release is `v0.1.0`. This does not reserve or authorize a
  version, tag, or release. Accept only stable tags matching
  `^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$` in full; reject
  leading zeroes, suffixes, and a GitHub release marked as a prerelease.
- Keep ordinary builds at `wranglr 0.0.0-dev`. Release builds report
  `wranglr X.Y.Z` by injecting the validated tag version at link time.
  Preserve Go VCS stamping and fail packaging unless the binary records the
  expected clean source revision. Set the plugin manifest and existing
  `pluginVersion` expectation to `0.1.0`; do not redesign version enforcement.
  Refuse a release whose tag, CLI-reported version, expected plugin version,
  and manifest version do not agree. Keep `wranglr@wranglr-local`.
- Build one raw executable per native target with `CGO_ENABLED=0`:
  `wranglr_vX.Y.Z_linux_amd64` on `ubuntu-latest` and
  `wranglr_vX.Y.Z_darwin_arm64` on `macos-latest`. Assert the runner's
  OS and architecture rather than silently cross-compiling if labels change.
  Publish those two files and `SHA256SUMS`, with exactly one SHA-256 row
  for each asset basename, in stable order.

## Workflow

Use a separate release workflow, triggered only by `release: published`.
No draft-save, tag-push, or manual publish trigger. In the official repository
read the event's repository, release ID, tag and commit as data. Pass
event-derived values into scripts via environment variables or structured
inputs, never interpolated into shell source. Validate them before use. Check
out the event commit and verify detached HEAD and the release tag peeled to a
commit both equal the event commit, for annotated or lightweight tags. Never
fall back to branch tip, the release target branch, or a moved tag.

Use the existing hosted runner, pinned checkout/setup and Go toolchain
pattern. Add only necessary actions, pinned to full commit SHAs. Disable
checkout credential persistence and keep packaging jobs read-only. Each
native job hashes its one binary after smoke-testing those same bytes and
uploads that binary with exactly one checksum row as a workflow artifact.
The final publisher alone gets `contents: write`. It runs only after both
native jobs pass, rejects missing, extra, duplicate or mismatched files or
rows, and verifies each native job's row against the fetched binary bytes.
It concatenates the accepted rows in stable asset-name order into
`SHA256SUMS`, without executing any fetched artifact. A checksum first
computed after download does not bind the binary to native smoke evidence.
Recheck the official repository, published release ID, tag and tagged
commit before attachment. Attach exactly the three named files to that release;
do not create or edit releases or tags. Refuse existing target asset names;
never use `--clobber` or retry an ambiguous upload. Inspect the release and
hand off partial or uncertain state to the owner, without deleting or replacing
anything automatically.

## Install, Refresh and Recovery

- Document separate binary and plugin installs. Select the matching raw asset
  and `SHA256SUMS` from the same release. Verify exactly the chosen asset's
  unique checksum row using `sha256sum -c` on Linux or `shasum -a 256 -c` on
  macOS, in the download directory, before installing it as executable
  `wranglr` on a user-owned PATH. Stop on missing, duplicate or mismatched rows.
  No Go or other language runtime is required to run the installed binary.
  On macOS, do not alter OS security settings to install or run Wranglr.
- Use native Codex Git-backed marketplace commands against
  `https://github.com/Herd-OS/wranglr.git` with `--ref vX.Y.Z`, and install
  `wranglr@wranglr-local`. Test with the existing Codex CLI pin `0.172.0`.
  `codex plugin marketplace upgrade wranglr-local --json` refreshes the
  configured ref; it does not select another release tag. For a switch in
  either direction, remove only the `wranglr-local` marketplace, re-add the
  same Git URL with the desired tag, then install `wranglr@wranglr-local`.
  Confirm the existing marketplace is the intended Wranglr source before
  removing it. Do not require plugin removal unless cross-version testing
  demonstrates it is needed; any such step must target only this plugin.
  Document the tested commands and report the tag, CLI version, plugin version
  and revision, and Codex version rather than an untested range.
- Document rollback by reinstalling the last verified binary and selecting its
  matching plugin tag. On a mismatch, reconcile the pair; do not bypass the
  existing exact check. Preserve unrelated Codex config and caches, credentials,
  project settings and job evidence. Point users to `wranglr setup`,
  `wranglr doctor`, and existing cookbook/auth selection and repair guidance.

## Acceptance

1. **Before merge, without publishing:** Keep `./scripts/check-cli` and the
   existing locked plugin check passing. On both existing native runner labels,
   run the same packaging entry point as release jobs, with only read access
   and no release credentials or publisher job. Use the candidate commit and
   a simulated intended version; any test tags live only in disposable Git
   fixtures, never on project refs. Check valid annotated and lightweight tag
   bindings and rejection of malformed tags, mismatched or moved tag commits,
   version mismatches, and missing, duplicate or corrupt checksum inputs.
   Verify the produced asset, install it to a scratch directory, then run
   `--help` and exact `--version` with an empty PATH and no Go, Codex or Git
   checkout required. Retain native results and the candidate commit for review.
2. **Native Git-backed plugin smoke:** On both platforms, use an isolated
   Codex home, Git config and scratch checkout. Verify actual Git-source add,
   install and enabled skill discovery without login or inference. Refresh a
   tracked fixture ref from one revision to another and verify the observed
   refreshed revision or changed contents. Separately, verify a tag-pinned
   install does not advance to the next tag on refresh, then explicitly select
   the next tag and verify the newly selected installed version and skills.
   Check an unrelated config entry or plugin remains unchanged across the
   switch. Use the observed fixture transport below and record exact commands
   and results. Report a blocker if Git-backed behavior cannot be verified;
   filesystem marketplace smoke is not a substitute.

   Codex `0.172.0` rejected a direct `file://` source. The Lead verified this
   credential-free substitute for the add step, with an absolute path to the
   disposable bare fixture repo and private directories:

   ```sh
   env -i PATH="$fixture_path" HOME="$private_home" CODEX_HOME="$private_codex_home" \
     GIT_CONFIG_COUNT=2 \
     GIT_CONFIG_KEY_0="url.file://$fixture_repo.insteadOf" \
     GIT_CONFIG_VALUE_0=https://github.com/wranglr-fixture/marketplace.git \
     GIT_CONFIG_KEY_1=protocol.file.allow GIT_CONFIG_VALUE_1=always \
     GIT_TERMINAL_PROMPT=0 \
     codex plugin marketplace add --json --ref main \
       https://github.com/wranglr-fixture/marketplace.git
   ```

   The response reported `marketplaceName=wranglr-local` and a Codex-managed
   snapshot. Keep the rewrite process-local and limited to the fixture URL.
   In that isolated environment, the Lead also observed:

   - `codex plugin add --json wranglr@wranglr-local` installed the fixture
     plugin from that snapshot (`0.0.0`).
   - After fixture `main` advanced, `codex plugin marketplace upgrade
     wranglr-local --json` returned zero errors and the snapshot Git HEAD
     advanced to the new commit.
   - Adding the same marketplace directly with a different ref was rejected.
     `codex plugin marketplace remove --json wranglr-local`, then
     `codex plugin marketplace add --json --ref v0.0.0
     https://github.com/wranglr-fixture/marketplace.git`, then
     `codex plugin add --json wranglr@wranglr-local` succeeded and selected
     the pinned tag's commit, without removing the plugin first.

   These probes used the same manifest version throughout, without login,
   inference or public GitHub access. Implementation must still prove that
   moving between distinct manifest versions selects the expected installed
   cache version and enabled skill paths in both directions. Public GitHub
   behavior remains part of post-merge acceptance.
3. **Delivery:** After candidate validation, remove this premerge spec in the
   last implementation commit and preserve a durable link to the reviewed
   spec and validation evidence in the delivery record. No project tag or
   GitHub Release is created or published during implementation.
4. **Post-merge gate before M4.2:** Separately, the owner rechecks repository
   settings, authorizes the exact version and merged commit, and personally
   tags and publishes the GitHub Release. Record the resulting workflow run,
   release ID, peeled tag commit and exact attached assets. On both native
   platforms, download and checksum the published asset, install and verify
   its version, and verify the matching public Git-backed plugin install and
   same-ref refresh. Record that evidence separately. Until then, actual
   release acceptance remains pending; dry runs cannot satisfy it.

Out of scope: extra architectures, Windows, self-hosted runners, other
distribution methods, marketplace submission, automatic updates, live model
work, and M4.2 real-project delivery or job-side acceptance.
