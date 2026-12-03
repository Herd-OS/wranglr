# Wranglr

Wranglr ships a small Go CLI and a local Codex plugin. The [Wranglr design](docs/designs/wranglr.md)
describes interactive setup, native Lead conversations, and the planned sandboxed
job workflow.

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
codex plugin marketplace add --json "$PWD"
codex plugin add --json wranglr@wranglr-local
```

Open an interactive Codex session after installation. Normal Codex session
requirements apply. In a prompt, type `$` and select the skill by name, or use
`/skills` to browse the installed skills. [Codex skill invocation](https://learn.chatgpt.com/docs/build-skills)

| Explicit skill selector | Current behavior |
| --- | --- |
| `$wranglr:wranglr-lead` | Discuss scope, review approved inputs, and assess whether the next step is ready. |
| `$wranglr:wranglr-setup` | Create, repair, or verify the selected cookbook through the setup launcher. |
| `$wranglr:wranglr-execution` | Run the explicitly approved sandbox readiness, checkpoint, or implementation assignment. |

## Set up and launch a project

Use Git 2.0+ and Codex 0.172.0+, with the installed plugin from this checkout.
Put the built `wranglr` on PATH or invoke it by absolute path. Run these from a
Git checkout. The temporary directory must allow execution of verified recipe
copies. Set `TMPDIR` if the system default is mounted with `noexec`.

```sh
wranglr setup
wranglr doctor
wranglr
wranglr fork SESSION_ID
```

Setup opens a separate interactive Codex session. It asks for a Git checkout
path when started outside one. The setup agent considers the documented
development environment first and offers Compose when none is suitable. Choose
an execution boundary, review the files, and explicitly approve the live proof
and any isolated proof authentication. After successful proof and cleanup,
exit the session to save your selection.

Each canonical Git root has its own selection, including same-name clones.
A personal cookbook is the default and lives under
`$XDG_CONFIG_HOME/wranglr/projects/<project-id>/` (default
`~/.config/wranglr/projects/<project-id>/`). You can explicitly choose and
review a repository cookbook in `.wranglr/`. Selecting personal setup can
override a previously verified repository cookbook. Verified state is stored
under `$XDG_STATE_HOME/wranglr/` (default `~/.local/state/wranglr/`).
The [cookbook agreement](plugins/wranglr/skills/wranglr-setup/references/cookbook.md)
defines configuration, readiness and proof evidence.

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

After the Lead seals an approved plan with a verified version 2 cookbook, run
`wranglr job run JOB_ID` for one read-only sandbox readiness turn followed by
cleanup. Use `wranglr job run JOB_ID --checkpoint` to start a read-only probe
with a verified cookbook that explicitly enables checkpoints. Once the job
reports `paused`, `wranglr job resume JOB_ID` continues the exact saved root
once and attempts removal.

Use `wranglr job run JOB_ID --implement` with a verified cookbook that opts
into sandbox implementation. It runs one native writer, verifies its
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
for acceptance and the separate publication decision.

## Run the checks locally

From the repository root, run the Go formatting, vet, test, and build checks.

```sh
./scripts/check-cli
```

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
