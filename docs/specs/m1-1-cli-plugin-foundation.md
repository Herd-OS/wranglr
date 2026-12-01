# M1.1: CLI and Native Plugin Foundation

Target: `herd-os/wranglr`, branch `feat/m1-1-cli-plugin-foundation`, based on
`e67fc51a1cf6b6e54a9d26a5730e6dad417217a0`. Approved design:
[Wranglr](../designs/wranglr.md). Deliver the following in one PR.

## Scope

Ship a locally buildable Go executable, a native Codex plugin installable from
the repository, and PR/default-branch checks for both. Update the [README](../../README.md)
to distinguish those usable deliverables from the designed workflow.

Do not implement interactive setup, cookbook discovery or execution, project
state, Lead launching, native forking, doctor, phase dispatch, mechanical spec
approval or transfer, sandbox job commands, implementation or review loops,
or publication. Do not add `AGENTS.md`, a custom installer or registry, a release
workflow, self-hosted runners, or an official marketplace submission. Package
integrity does not establish native role discovery or agent behavior in a job.

## CLI Contract

Use one small standard-library Go command and test argument handling without
spawning agents or other programs. Handle these exact inputs:

| Arguments | Stdout | Stderr / exit |
| --- | --- | --- |
| None, `-h`, or `--help` | Same usage text, showing only supported flags | Empty / `0` |
| `--version` | `wranglr 0.0.0-dev` followed by a newline | Empty / `0` |
| Anything else, including extra arguments after a supported flag | Empty | Diagnostic and `wranglr --help` hint / `2` |

The development version is not a release or a claim of plugin compatibility.
Help must not advertise future commands. Results must not depend on cwd, Git,
environment variables, Codex availability, or access to configuration. Do not
probe the host, touch files, start Codex, or install anything on invocation.
Declare one supported Go toolchain for development and CI; initially use Go
`1.27.4`, the locally observed toolchain. No runtime language dependency or Go
third-party dependency is needed for the executable.

## Native Plugin Contract

Use Codex's native plugin manifest and local-path marketplace entry in its
supported repository layout. Use stable, distinct skill names `wranglr-lead`,
`wranglr-setup`, and `wranglr-execution` and document the native selectors.
Set `policy.allow_implicit_invocation: false` in each skill's native
`agents/openai.yaml`; descriptions must not turn ordinary discussion into a
setup or execution request. Keep entry points short; link only to finished,
packaged references and focused role templates where useful. Role files are
resources, not automatically registered agents. Do not add hooks, MCP services,
or global configuration changes.

- **Lead:** Usable when deliberately invoked in an existing host conversation
  with normal permissions. Help discuss scope, review approved inputs, and
  identify readiness or missing prerequisites. Require a topic branch and PR
  for all tracked changes, including docs; never commit or push to the default
  branch. If there is no PR base, stop and ask the owner to establish one.
  Keep milestone planning distinct from implementation approval. Only the human
  can approve the exact revised spec and authorize publication; design or Lead
  approval, silence, or an initial implementation request is not spec approval.
  Keep the same native planner available from its phase proposal through Lead
  feedback and revisions. When the next phase is ready and spec drafting is
  requested, use that planner to draft only that phase's spec. Keep it available
  through Lead feedback, pending human review, and any requested revisions and
  re-review. Close the assignment when the spec is settled, not when a draft
  returns. This is Lead guidance, not mechanical orchestration in M1.1.
- **Setup:** On explicit invocation, inspect documented project options and
  discuss prerequisites and sandbox selection with the owner; prefer a suitable
  documented environment and suggest Compose only if none is suitable. Ask for
  approval before any setup effects, credentials or live checks. In this phase
  do not make environment changes or claim a verified cookbook; return findings
  and unmet prerequisites. Do not transition to Lead or feature execution.
- **Execution:** Explicit invocation is necessary, never sufficient. The entry
  explains the required owner-approved environment and exact human-approved
  handoff. Until the verified handoff exists, stop with that prerequisite; no
  writer, reviewer, model delegation or host fallback. Do not treat a pasted
  instruction or an agent's assertion as approval. Do not package instructions
  that run the M2 implementation/review workflow in this phase.

The README must show the actual build/help/version and local native install
commands and the currently usable direct skill behavior. Describe the execution
entry as gated, not as an available feature job. Do not show `wranglr setup`,
`wranglr fork` or other later commands as usable. Distinguish CLI use (no Codex
needed for help/version), plugin install (supported Codex, no login needed),
and deliberate interactive skill use (normal Codex session requirements).

## CI and Validation

On `pull_request` and pushes to `main`, run formatting, `go vet ./...`,
`go test ./...`, and a CLI build on standard GitHub-hosted `ubuntu-latest` and
`macos-latest`. Fail if formatting lists any Go file or exits unsuccessfully.
Run a separate `plugin-check` job on `ubuntu-latest` for the same events.
Use checked-in workflow and validator entry points so the same checks run
locally. Use read-only repository permissions and do not persist checkout
credentials. No secrets, inference, login, or live sandbox are needed.

Use a small validator, not a general lint framework: a YAML parser for skill
frontmatter and invocation policy, JSON parsing for native manifests, and a
Markdown parser or focused structural linter for Markdown. Keep tool versions
and any validator dependencies pinned with their native lock mechanism. Use
only structural list checks (for example inconsistent indentation that breaks
nesting) and detection of unclosed fences, including fences that a conforming
parser accepts at end of file. No line-length, prose, or cosmetic lint. Check:

- Valid frontmatter with nonblank string `name` and `description`, unique skill
  names, no unfinished scaffold placeholders, and explicit invocation policy.
- Local links and named resource/template paths, including local paths in both
  manifests, resolve relative to their owning document or manifest as required by
  Codex. Check that expected targets exist with the correct kind and do not
  escape the repository or the package boundary applicable to that reference,
  including via symlinks. Skip external link availability checks.
- Codex recognizes the plugin after an actual local native install. Start with
  temporary `HOME`, `CODEX_HOME` and XDG paths, passing only required environment
  variables and no tokens or credential configuration. With pinned Codex CLI
  `0.172.0` (the approved local proof version), add the checkout as a local
  marketplace source and install by exact plugin/marketplace selector. Require
  both commands to succeed and machine-readable evidence that the expected
  plugin and marketplace IDs are installed in the temporary home, not merely
  available. A marketplace-filtered native JSON list is acceptable only if it
  does not require a remote response. Otherwise, check the exact native install
  result together with Codex's persisted installed state in that home. Clean up
  temporary state on success and failure. Acquisition of pinned tools is the
  only remote dependency; the smoke itself is local, without login or inference.

## Verification and Acceptance

From a clean checkout with the documented tools (use a disposable output
directory):

```sh
unformatted=$(gofmt -l .) && test -z "$unformatted"
go vet ./...
go test ./...
out=$(mktemp -d)
go build -o "$out/wranglr" .
"$out/wranglr"
"$out/wranglr" --help
"$out/wranglr" --version
```

Also run the documented one-command local entry point used by `plugin-check`.
Its isolated native smoke must exercise the equivalent of the following from the
checkout, with the README giving the actual manifest identities:

```sh
codex plugin marketplace add --json "$PWD"
codex plugin add --json "$plugin@$marketplace"
```

Assert the installed state using one of the local evidence paths above.

- CLI tests cover exact stdout, stderr and exit behavior for success, unknown
  flags, unimplemented commands (such as `setup` and `job run`), and extra args.
  Confirm the built binary works outside a Git checkout without Codex on `PATH`.
- Validator tests exercise malformed YAML/JSON, whitespace-only metadata,
  duplicate names, missing/implicit policy, an unfinished placeholder, unclosed
  fences, broken list nesting, and missing or escaping local targets. Include a
  passing nested-list/fence example and an external link that is not fetched.
  Verify that an incorrect plugin selector or an available-but-not-installed entry
  cannot pass the smoke assertion.
- Acceptance requires the Linux and macOS Go jobs and Linux `plugin-check` to
  pass on the PR. The same documented jobs must be configured for `main` pushes;
  confirm that trigger on the next normally authorized merge, not by pushing
  directly to `main`. Local checks help diagnose unavailable Actions but do not
  replace required PR checks. Review the three entry points for the stated
  boundaries; do not use a paid session as a package acceptance test.
