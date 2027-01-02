# Wranglr

Wranglr ships a small Go CLI and a Codex plugin. The [Wranglr design](docs/designs/wranglr.md)
describes interactive setup, native Lead conversations, and the planned sandboxed
job workflow.

## Install a release

### Wranglr binary

Download the raw executable for your platform and `SHA256SUMS` from the same
[GitHub release](https://github.com/Herd-OS/wranglr/releases). Linux supports
x86-64 (`linux_amd64`), and macOS supports Apple Silicon (`darwin_arm64`).
Keep macOS security settings in effect. The installed binary requires no Go
or other language runtime.

Set `tag` to the selected release tag and run this block from the download
directory. It checks that the chosen file has exactly one valid checksum row
and installs the verified file into `~/.local/bin`. Include that user-owned
directory on your PATH.

```sh
(
  set -eu
  tag=vX.Y.Z
  case "$(uname -s):$(uname -m)" in
    Linux:x86_64) asset="wranglr_${tag}_linux_amd64" ;;
    Darwin:arm64) asset="wranglr_${tag}_darwin_arm64" ;;
    *) printf '%s\n' 'Unsupported Wranglr platform' >&2; exit 1 ;;
  esac
  row=$(mktemp "${TMPDIR:-/tmp}/wranglr-sha.XXXXXXXX")
  trap 'rm -f "$row"' EXIT
  awk -v asset="$asset" '
    $2 == asset || $2 == "*" asset {
      if (++matches != 1 || length($1) != 64 || $1 ~ /[^0-9a-f]/ ||
          $0 != $1 "  " asset) exit 1
      row = $0
    }
    END { if (matches != 1) exit 1; print row }
  ' SHA256SUMS >"$row" || {
    printf '%s\n' 'Expected one valid checksum row for the selected asset' >&2
    exit 1
  }
  case "$(uname -s)" in
    Linux) sha256sum -c "$row" ;;
    Darwin) shasum -a 256 -c "$row" ;;
  esac
  mkdir -p "$HOME/.local/bin"
  install -m 755 "./$asset" "$HOME/.local/bin/wranglr"
  "$HOME/.local/bin/wranglr" --version
)
```

Verify that `--version` prints `wranglr X.Y.Z` for the selected tag.

### Codex plugin

Put Codex CLI 0.172.0 or newer on PATH. Run plugin commands from the target
project using the same Codex home throughout. Leave `CODEX_HOME` unset for
the default, or export an absolute path to the intended existing directory.
If the home is missing, run Codex once to initialize it.

#### Git marketplace

The official Herd-OS/wranglr Git marketplace at `plugin-stable` is the
default for clean installs and routine plugin updates. The
[verified release archive](#verified-archive-fallback) is the fallback.

For a clean install, first install the [verified release binary](#wranglr-binary)
with a compatible contract. In the target project and intended Codex home,
run these commands. If Wranglr is already registered, follow the
[switch procedure](#switch-from-the-archive-or-roll-back-to-a-git-pin) instead.

```sh
codex plugin marketplace add Herd-OS/wranglr --ref plugin-stable
codex plugin add wranglr@wranglr-local
```

To pin a clean installation, replace `plugin-stable` with the immutable
`plugin-vX.Y.Z` tag for the chosen release. Verify the pin as in step 6 below.

To update the Git plugin, keep the existing registration. A refresh follows
its ref, so a pin stays pinned. Run each command after the previous one
succeeds. The last command starts a fresh Lead.

```sh
codex plugin marketplace upgrade wranglr-local
wranglr doctor
wranglr
```

Interactive sessions may require network access and authentication.

#### Compatibility and upgrades

For the first upgrade from a legacy release, install the first contract-capable
binary and its corresponding plugin together. Follow the
[Git migration](#switch-from-the-archive-or-roll-back-to-a-git-pin) or use
the [verified archive fallback](#verified-archive-fallback). Older binaries
still require the exact release and reject Git registrations. A missing
contract requires a paired upgrade even when versions match. For invalid
metadata, check the intended home and reinstall from a verified source.

Later binary and plugin releases can upgrade independently when their
contracts match. To upgrade just the binary, repeat the
[checksum-verified binary installation](#wranglr-binary) for the new release
and run `wranglr doctor`. The CLI embeds the same
[plugin-root metadata](plugins/wranglr/wranglr-compatibility.json) shipped
in both sources. It reads the installed copy separately. This UTF-8 JSON
object has one string field, `contract`, in the form `wranglr-cli-skills-vN`.
N has one to nine ASCII digits and starts with a nonzero digit. Bump N for
breaking changes to commands or arguments used by the skills, their input
or output formats, or required execution behavior including approval and
handoff semantics. Keep N for compatible changes. Release tags still set
the real CLI and plugin versions. Sealed jobs retain their frozen inputs
and exact package and executable requirements across host upgrades.

#### Switch from the archive or roll back to a Git pin

Use the same target project and Codex home for every step. Inspect the
effective project and user configuration first. **Stop** if any command
fails, the state is ambiguous, the switch is partial or a managed setting
prevents the change. Preserve unrelated entries, credentials, job evidence,
the verified archive, its extracted source and its matching binary. Keep
the fallback binary separate when installing a new one.

1. Run `codex plugin list --marketplace wranglr-local --json` and
   `codex plugin marketplace list --json`. Confirm the intended existing
   `wranglr@wranglr-local` installation and its `wranglr-local` registration.
2. Remove the plugin first with `codex plugin remove wranglr@wranglr-local`.
3. Run `codex plugin marketplace remove wranglr-local`. Repeat
   `codex plugin marketplace list --json` and confirm the registration is gone.
4. Choose one source. For migration, run
   `codex plugin marketplace add Herd-OS/wranglr --ref plugin-stable`.
   For rollback, replace `X.Y.Z` with the known-good release number and run
   `codex plugin marketplace add Herd-OS/wranglr --ref plugin-vX.Y.Z`.
5. Reinstall with `codex plugin add wranglr@wranglr-local`.
6. Repeat both listings from step 1. Confirm the official Herd-OS/wranglr
   Git source, selected ref and installed, enabled plugin before running
   `wranglr plugin install`. If the installation is missing, that command
   can bootstrap an archive. On an existing installation it checks contract
   compatibility and reports the actual installed release. The catalog may
   show a different version. For rollback, check the marketplace snapshot
   release separately and require both the snapshot and installed release
   to match `X.Y.Z`.

#### Verified archive fallback

To bootstrap the archive on a clean installation, install the
[verified binary](#wranglr-binary) for the selected archive release and run
`wranglr plugin install`. It downloads the matching release archive and
checksums, verifies the package and registers a persistent private directory
under your Codex home. Keep that directory. Installation needs no login,
GitHub CLI, or root access.
An enabled compatible installation needs no archive download. Bare
interactive startup can also offer this step for an already verified project.
Compare the actual installed plugin release reported by
`wranglr plugin install` with the selected archive release. **Stop** on a
mismatch.

If bootstrap stops before adding the plugin, verify the original home before inspecting
`codex plugin marketplace list --json` and
`codex plugin list --marketplace wranglr-local --json` there.
If only the intended marketplace was added,
confirm its root matches the retained verified source and that no conflicting
plugin or explicit setting exists, then run
`codex plugin add --json wranglr@wranglr-local`. Rerun
`wranglr plugin install` and apply the same release check. If the source
changed or the records disagree, inspect the effective project and user
settings and resolve the conflict before proceeding. Never delete the whole
Codex home.

##### Manual install and upgrade

Download `wranglr-plugin_vX.Y.Z.tar.gz` from the same release as the binary.
From the download directory, verify it with the release's `SHA256SUMS`, then
extract it to a persistent location. Codex CLI 0.172.0 is used to test the
native installation during packaging.

```sh
(
  set -eu
  tag=vX.Y.Z
  archive="wranglr-plugin_${tag}.tar.gz"
  row=$(mktemp "${TMPDIR:-/tmp}/wranglr-sha.XXXXXXXX")
  trap 'rm -f "$row"' EXIT
  awk -v asset="$archive" '
    $2 == asset || $2 == "*" asset {
      if (++matches != 1 || length($1) != 64 || $1 ~ /[^0-9a-f]/ ||
          $0 != $1 "  " asset) exit 1
      row = $0
    }
    END { if (matches != 1) exit 1; print row }
  ' SHA256SUMS >"$row"
  case "$(uname -s)" in
    Linux) sha256sum -c "$row" ;;
    Darwin) shasum -a 256 -c "$row" ;;
    *) exit 1 ;;
  esac
  root="${XDG_DATA_HOME:-$HOME/.local/share}/wranglr/marketplaces"
  mkdir -p "$root"
  mkdir "$root/$tag"
  tar -xzf "$archive" -C "$root/$tag"
)
```

From the target project, set the same release tag below, register the
extracted source and install the plugin.

```sh
(
  set -eu
  tag=vX.Y.Z
  root="${XDG_DATA_HOME:-$HOME/.local/share}/wranglr/marketplaces"
  codex plugin marketplace add --json "$root/$tag"
  codex plugin add --json wranglr@wranglr-local
)
```

To switch back to an archive or change archive releases, use the same
precautions and steps 1–3 of the [switch procedure](#switch-from-the-archive-or-roll-back-to-a-git-pin).
Install the matching verified binary and use the blocks above. If you already
verified and extracted that release, reuse its directory for the two
`codex plugin` commands instead. Run those commands from the target project
with the same Codex home.

For any manual archive install, confirm the retained source and enabled plugin
with both listings from step 1 of the switch procedure. Then run
`wranglr plugin install` and compare the actual installed plugin release it
reports with the selected archive release. **Stop** on a mismatch.

For releases without a plugin archive, use the installation instructions in
that release's tagged README. Preserve other Codex config, caches and
credentials, project settings, and job evidence.

If Codex reports the plugin disabled, set `enabled = true` in the
`[plugins."wranglr@wranglr-local"]` table in the effective Codex config.
Run `wranglr doctor` to check the pair and project readiness. Use
`wranglr setup` to set up or upgrade a project and
`wranglr setup --interactive` for explicit repair. See the cookbook agreement for project
selection, authentication and repair guidance.
[Cookbook agreement](plugins/wranglr/skills/wranglr-setup/references/cookbook.md)

## Build and run the CLI

From the checkout, build with Go 1.27.4.

```sh
out=$(mktemp -d)
go build -o "$out/wranglr" .
"$out/wranglr" --help
"$out/wranglr" --version
```

`-h` also shows help. Help and version work without Codex,
Go at runtime, or a Git checkout. `wranglr 0.0.0-dev` identifies the development
build.

## Install the Codex plugin locally

With Codex CLI 0.172.0, run these commands from the repository root. Local
installation requires no login.

```sh
codex plugin marketplace add --json "$PWD/plugins"
codex plugin add --json wranglr@wranglr-local
"$out/wranglr" plugin install
```

The development binary uses the source manifest version and the shared contract.
To switch an existing installation to the checkout, first run
`codex plugin marketplace list --json` and confirm that `wranglr-local` is
the intended Wranglr marketplace. Follow the targeted removal instructions
above, then run the two commands here. Leave unrelated plugins, configuration,
and credentials alone.

Open an interactive Codex session after installation. Normal Codex session
requirements apply. In a prompt, type `$` and select the skill by name, or use
`/skills` to browse the installed skills. [Codex skill invocation](https://learn.chatgpt.com/docs/build-skills)

| Explicit skill selector | Current behavior |
| --- | --- |
| `$wranglr:wranglr-lead` | Discuss scope, review approved inputs, and assess whether the next step is ready. |
| `$wranglr:wranglr-setup` | Create, repair, or verify the selected cookbook through the setup launcher. |
| `$wranglr:wranglr-execution` | Run the explicitly approved sandbox readiness, checkpoint, or implementation assignment. |

## Set up and launch a project

Use Git 2.0+ and a compatible installed plugin. Put `wranglr` on PATH or
invoke it by absolute path. Run these from a
Git checkout.

With `TMPDIR` unset or empty, Wranglr creates private host scratch at
`$XDG_STATE_HOME/wranglr/tmp` (default `~/.local/state/wranglr/tmp`). This
must be a real directory owned by the current user with no group or other
permissions. Set `TMPDIR` to an existing directory to override it. Relative
paths start in the caller's working directory. Either location must allow
execution of private copies of verified recipes. If the default filesystem
uses `noexec`, choose an executable location with `TMPDIR`.

```sh
wranglr setup
wranglr doctor
wranglr
wranglr fork SESSION_ID
```

Setup reports progress and the next action. Doctor prints the first blocker
on stderr before a checklist on stdout. A skipped check appears as
`Not checked`. A healthy checklist ends with `Ready to start: wranglr`.
Redirected output uses plain labels. Set `NO_COLOR` for plain terminal output.
Use `wranglr doctor --verbose` or `wranglr setup [--interactive] --verbose`
for paths, observed versions and applicable pins. These options leave checks
and approvals unchanged.

Wranglr requests native Codex Auto-review for Lead, fork, and the final setup
conversation. This session override takes precedence over a local
`approvals_reviewer = "user"` setting. Codex still applies its configured
approval policy, permissions, and managed requirements. Set
`WRANGLR_CODEX_AUTO_REVIEW=0` on the Wranglr invocation to use Codex's normal
reviewer resolution, including your local preference where managed requirements
allow it. Every other value enables the override.

Setup asks for a Git checkout path when started outside one. On a fresh
Linux amd64 setup, press Enter to choose **Set up a Docker sandbox (recommended)**.
Wranglr prepares or reuses an isolated Codex login for Managed Compose.
Choose **Use my own sandbox** to skip sign-in and continue with a custom
cookbook. If input ends before a choice, setup continues to the conversation
without managed sign-in. Wranglr keeps the managed login under
`${XDG_DATA_HOME:-$HOME/.local/share}/wranglr-isolated-codex`. An existing
verified managed selection keeps its pinned path. Wranglr handles sign-in
only for the default managed path. Existing custom setups and other
platforms go straight to the setup conversation.

The ordinary setup flow opens the host Codex TUI in the same invocation. The agent considers the documented development environment first.
For custom or repository setup, choose an execution boundary, review the
files, and explicitly approve the live proof and any isolated proof
authentication. After successful proof and cleanup, exit the session to
save verification, then run `wranglr doctor` from the project checkout.

Each canonical Git root has its own selection, including same-name clones.
A personal cookbook is the default and lives under
`$XDG_CONFIG_HOME/wranglr/projects/<project-id>/` (default
`~/.config/wranglr/projects/<project-id>/`). You can explicitly choose and
review a repository cookbook in `.wranglr/`. Selecting personal setup can
override a previously verified repository cookbook. Verified state is stored
under `$XDG_STATE_HOME/wranglr/` (default `~/.local/state/wranglr/`).
The [cookbook agreement](plugins/wranglr/skills/wranglr-setup/references/cookbook.md)
defines configuration, readiness and proof evidence.

The [managed Compose selection](plugins/wranglr/skills/wranglr-setup/references/cookbook.md#managed-compose-selection)
ships a versioned runner for one local Linux amd64 service. It uses a
reviewed, pinned image with project dependencies, the Codex CLI and its
`codex-code-mode-host` and `codex-exec-server` companion executables, a
pinned isolated native Codex login and literal checks. Choosing Docker
at startup or selecting a personal managed upgrade authorizes inspection
and private staging. Review the five exact paths, full Preview ID and Git
revision, checks, isolated login and scoped proof. Choose **Install and verify**
or **Stop**. One yes covers preserving the reviewed old kit at its sibling
backup path for an upgrade, installing the exact preview and running proof
through cleanup. Restage or scope drift requires fresh approval. Native
permission gates still apply. Docker gives native proof and readiness turns
read-only checkout and Git access. Codex and its tools share the job network
during model turns and can read the private isolated login copy during those
turns. After successful proof and cleanup, type `/exit` to save verification,
then run `wranglr doctor` to check setup or `wranglr` to start.

### Upgrade an intact Managed Compose kit

On Linux amd64, a newer launcher stops before recipe readiness when the
verified personal kit contains a different launcher. Run `wranglr setup`
with the intended release, or use the release that staged the existing kit
with its matching plugin. Bare launch and fork check the verified kit and
discover the matching enabled Lead skill before running readiness.

An intact kit with a different launcher takes the managed upgrade path.
The preview preserves the saved settings byte for byte, including pins,
checks, the isolated login path, and omitted or explicit review settings.
While setup waits, run the printed `cat` command in another terminal on
the same host to see all five staged paths, file identities, pins and literal
checks. If the private view is unavailable, setup shows those details inline.
Docker and proof work begin after one **Install and verify** choice.
While the decision is pending, choose **Stop**, press Ctrl-C, or end input
to leave the installed kit in place. After a successful install, proof,
cleanup, and final verification, setup saves automatically and prints the
next commands.

Use `wranglr setup --interactive` to inspect or repair drift, change pins,
or recover the isolated login at its approved path. When setup can confirm
the saved binding and the default isolated login needs repair, choose sign-in
to prepare that login separately from regular Codex. You manage external
pins yourself. A changed kit can prevent startup sign-in, including after
an upgrade installed the kit but failed verification. In that case, inspect
the selection and repair it in the conversation. Setup checks the binding
again on each invocation. Sign-in returns to review and requires separate
proof approval. After proof and cleanup, type `/exit` to save verification.

Failed upgrades report the blocker and retain the previous verification
and any backup created.
For an interrupted install, inspect the listed destination, sibling backup
and retained setup attempt. Reconcile which kit is present and preserve the
backup. Confirm the proof has stopped and all temporary resources and private
credential copies are gone before retrying. If cleanup is unconfirmed,
follow the evidence and reconciliation instructions in the [cookbook agreement](plugins/wranglr/skills/wranglr-setup/references/cookbook.md).

### Managed implementation

Managed implementation uses the project's verified cookbook and a sealed plan
with explicit zero corrections. Maintainers test releases separately; users
do not need release qualification records to run jobs. New managed kits
default to direct complexity, correctness and test-effectiveness reviews
after validation. Set
`implementation_reviews = false` in the settings to turn them off. Stage, review, install and reverify that kit through
setup before sealing a new plan. Existing personal and repository custom
cookbooks remain available for other environments.

Run setup again to inspect, reverify or repair the cookbook. Review changes
before applying them. A cancelled or incomplete session preserves the last
verified record. If files changed, launch and fork still require successful
reverification before running the recipe. Doctor checks installed skills and
the selected recipe's verified inputs, prerequisites and current readiness
without starting a model turn.

Bare `wranglr` opens a fresh native Lead. Run `wranglr fork SESSION_ID` with
the UUID of the source Codex conversation to start an independent fork.
Missing or invalid UUIDs produce usage guidance before any readiness or Codex
checks. Actual setup proof and native session acceptance require owner approval
and are outside CI.

For requested diagnosis, use a separate approved handoff and job ID with a
verified version 2 cookbook. Run `wranglr job run JOB_ID` for one read-only
sandbox readiness turn followed by cleanup. Use
`wranglr job run JOB_ID --checkpoint` to start a read-only probe
with a verified cookbook that explicitly enables checkpoints. Once the job
reports `paused`, `wranglr job resume JOB_ID` continues the exact saved root
once and attempts removal.

After the Lead seals the approved implementation plan, run
`wranglr job run JOB_ID --implement` directly with a verified
version 2 cookbook that opts into sandbox implementation. It runs its own
admission, preflight and prepare checks and skips the standalone native
readiness turn. It runs one native writer, verifies its
committed candidate and the approved checks, and saves the bundle, diff and
logs in private job evidence. `repair_pending` authorizes one bounded check
correction through `wranglr job resume JOB_ID`. `ready` means the candidate
is ready for Lead inspection after verified cleanup. If the selected cookbook
also enables `implementation_reviews = true`, the same command runs focused
complexity, correctness and test-effectiveness reviews of the validated
candidate. Status shows each report and its coverage. Complete coverage with
findings is a handoff for Lead inspection. Incomplete review coverage returns
a nonzero exit during execution. An approved cookbook can opt in to
`implementation_review_resolution = true` after verifying that the runtime
can continue original reviewers in saved read-only contexts. With complete
review evidence, Wranglr can dispatch one assessment of the findings, check
a changed candidate, and verify only the applicable responses and correction
delta. Status records the reviewed baseline, current collected candidate,
validation, resolution and cleanup. The original reports and their coverage
stay tied to the reviewed baseline. Blocked resolution returns the preserved
evidence to the Lead.

`wranglr job status JOB_ID` reads local evidence and reports the recorded state
and allowance. Use `wranglr job stop JOB_ID --preserve` for explicit terminal
retention of an interrupted implementation. Check status for the verified
fence, retained checkout locator when available, and unresolved execution.
Use plain `wranglr job stop JOB_ID` only to discard the recorded job resources.
Each command returns a JSON summary and keeps evidence in the private job
directory. See the
[cookbook agreement](plugins/wranglr/skills/wranglr-setup/references/cookbook.md)
for inputs, boundary obligations and receipts.

`wranglr job collect JOB_ID` verifies a finished job's sealed inputs, validation,
focused review and destructive cleanup evidence, then imports the selected
revision into a new private `delivery.git` in the job directory. Its JSON
identifies the exact local revision and evidence for the Lead. Collection
requires complete reviews with no findings or verified resolution, and an
existing delivery repository is preserved. See the
[Lead delivery procedure](plugins/wranglr/skills/wranglr-lead/references/delivery.md)
for acceptance and publication.

For a requested draft PR, the Lead prepares locally and presents one
plain-language decision with a link to the exact review copy. The Lead
summarizes the change and what the checks will prove, names the destination
repository and explains what the draft choice covers. The owner can run the
job and open a draft PR, run the job locally without pushing, or cancel.
Publication probes and effects require a matching sealed handoff and owner
decision, verified against the private record of the exact review. See the
[planning workflow](plugins/wranglr/skills/wranglr-lead/references/planning.md)
for the exact approval and legacy handoffs.

With a confirmed Managed Compose draft under the unrestricted standard
draft approval, automatic Lead-directed review repair can address an
in-scope review finding in one bounded continuation under that approval.
The Lead verifies the original draft, candidate and reviews before deciding.
Nonblocking suggestions stay recorded and use no continuation slot.
A verified repair can update the same draft once after passing the original
checks and completing all reviews with no findings. A finding on the repair
candidate, missing proof of a fix or a scope or delivery blocker stops the
repair path. See the
[Lead delivery procedure](plugins/wranglr/skills/wranglr-lead/references/delivery.md#automatic-lead-directed-review-repair).

## Run the checks locally

From the repository root, run the Go formatting, vet, test, build and
first-install checks. Put Codex CLI 0.172.0 or newer on PATH. The smoke test
uses a disposable home and a local release fixture without login or inference.

```sh
./scripts/check-cli
```

To reproduce the ordinary Go tests for one native shard, run
`go run ./scripts/goshard -index 0` or `go run ./scripts/goshard -index 1`
on Linux or macOS. Both print the same `plan=` digest for the same assignment.
The ordinary suite skips the plugin smoke test. To debug it separately,
put `scripts/plugin-check/node_modules/.bin` on PATH after installing the
locked plugin tools and run `go run ./scripts/goshard -smoke`.

To time the suite without reusing test results, run
`time go test -count=1 -timeout 30m ./...`. For a cold build, also set
`GOCACHE` to a fresh empty directory for each run. Compare passing runs on
the same idle machine with the same toolchain and cache policy.

Use the smallest fixture that catches the failure. Test a decision directly
when its inputs suffice. Keep a real CLI, Git repository, filesystem or
subprocess where the behavior depends on it. For a materially expensive new
or expanded case, report its uncached timing, the failure it catches and
why a cheaper fixture would miss it.

Managed Compose runs this same suite offline before focused review. In
Wranglr’s separately approved project setup, keep `setup_check = "offline-go"`
and register the full suite as follows.

```toml
[[checks]]
name = "check-cli"
argv = ["./scripts/check-cli-offline"]
failure_exits = [1]
```

The implementation handoff runs `offline-go`, `status-collection`,
`plugin-check`, then `check-cli`. The adapter expects the Linux amd64 checker
(UID and GID 65533), Go 1.27.4 and the image’s module seed. Managed Compose
supplies a clean checkout with full history, an empty Git protocol
allowlist, and no network or credentials.

From the checkout root, `./scripts/check-cli-offline` defaults to
`--parallel`. After formatting and vet, two concurrent Go shards use
private caches in guest scratch. Both must complete with matching plans
before the enabled plugin smoke and CLI smoke run. For serial diagnostics,
run `./scripts/check-cli-offline --serial` in the same checker to capture
uncached Go test events under the same budget. Exit 1 reports a suite
failure eligible for repair. Preflight, shard execution and evidence
errors exit 2 and block review as infrastructure failures.

For the plugin check, use Node.js 26.13.1 and npm 11.20.0. Install the locked
validator tools, including Codex CLI 0.172.0.

```sh
npm --prefix scripts/plugin-check ci --ignore-scripts --no-audit --no-fund
```

Run the same entry point as the Linux `plugin-check` job.

```sh
npm --prefix scripts/plugin-check run check
```

The check validates the package and installs it into a temporary Codex home
without login or inference. GitHub Actions runs the Go checks on Linux and macOS
and the plugin check on Linux for pull requests and pushes to `main`.

The release candidate jobs also run on Linux x86-64 and macOS Apple Silicon.
They use a test tag different from the development manifest version, then
retain the native binaries, plugin archives and checksum rows. Each job
extracts its archive, installs that marketplace in a temporary Codex home
and verifies the resulting CLI/plugin pair without credentials or inference.
The published-release workflow uses the GitHub release tag to set both
versions and attaches assets only after both native packaging jobs pass.
For a failed or uncertain attachment,
inspect the workflow and the release asset list before any owner-directed
recovery.

The official release workflow also publishes the Git marketplace when the
owner sets the Actions variable `WRANGLR_PUBLISH_PLUGIN_MARKETPLACE` to
`true`. This separate job advances `plugin-stable` and creates the immutable
`plugin-vX.Y.Z` tag together. The archive remains available on the release.

If marketplace publication fails after asset publication succeeds, retry
only the marketplace job. It rechecks the original Linux Actions artifact,
the published archive digest and the current Git refs. If the binding or
that artifact is unavailable, expired or mismatched, stop for owner
inspection. Do not rebuild, rerun the successful publish job or replace
release assets.
