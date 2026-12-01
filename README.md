# Wranglr

Wranglr ships a small Go CLI and a local Codex plugin. The [Wranglr design](docs/designs/wranglr.md)
describes future work, including interactive setup and sandboxed jobs that turn
approved specs into reviewed pull requests.

## Build and run the CLI

From the checkout, build with Go 1.27.4.

```sh
out=$(mktemp -d)
go build -o "$out/wranglr" .
"$out/wranglr"
"$out/wranglr" --help
"$out/wranglr" --version
```

The bare command and `-h` also show help. Help and version work without Codex,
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
| `$wranglr-lead` | Discuss scope, review approved inputs, and assess whether the next step is ready. |
| `$wranglr-setup` | Inspect documented environment options and discuss sandbox prerequisites with the owner. |
| `$wranglr-execution` | Gated entry that reports the required owner-approved environment and verified handoff. |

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
