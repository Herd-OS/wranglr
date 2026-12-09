---
name: wranglr-setup
description: Create, repair, or verify a Wranglr cookbook with the project owner in an explicit setup session.
---

# Wranglr Setup

Work with the owner at the canonical Git root supplied by `wranglr setup`.
Read the project's instructions, development environment and validation docs.
Prefer a suitable documented environment. Offer a new managed Compose preview
for the supported local shape when the setup prompt supplies a managed login
binding and the owner chooses it. Startup handles native sign-in for the
default managed login. If the owner skipped sign-in, continue with custom
setup. Existing cookbooks keep their selection workflow and proof requirements.
A checkout on the Lead host does not qualify as the execution boundary.

1. Ask the owner to choose the environment and confirm its boundary. Explain
   what is started, which source revision and validation are used, what is
   written, and how the proof is stopped and checked. Confirm that the boundary
   receives neither the host home or full Codex home, publication credentials,
   host SSH keys or agent, Git credential helpers, nor the Docker socket.
2. Default to the supplied personal cookbook directory. Ask the owner to
   explicitly select and review repository-owned files before executing any
   of their commands. An existing `.wranglr/` is only a candidate. When
   inspecting or reverifying, leave existing files alone unless the owner
   approves repairs. Inspect local edits and show proposed changes before
   applying repairs.
3. For Managed Compose, follow the
   [managed workflow](references/cookbook.md#managed-compose-selection) for
   check selection, authorized discovery, staging and preview review. Use the
   supplied executable and active attempt. The approved boundary and inputs
   authorize private staging. Relay all five exact helper-reported paths and
   the full current Preview ID, plus the staged binary SHA-256 and mode,
   before requesting explicit install approval. Repeat the review and get
   fresh approval after any restage, even if the ID repeats. For other shapes, use the
   [cookbook agreement](references/cookbook.md) and obtain owner approval for
   the specific effects before authoring the necessary files.
   For personal setup preserve the consumer worktree, index, and refs. Do not
   implicitly edit or commit consumer files. Use normal native permissions and
   approval prompt if writing the selected personal directory requires it.
4. Review the final cookbook, including every referenced script and environment
   input, with the owner. Explicitly ask before executing the live proof,
   provisioning credentials, making privileged host changes, or provisioning
   remote infrastructure. Use only owner-approved isolated proof authentication.
   Keep authentication material out of Git, cookbook files and logs. Remove
   proof credentials during cleanup and follow the managed reference for the
   persistent isolated source. Leave host authentication alone. Report any
   missing prerequisite before requesting proof approval. End the attempt if
   a prerequisite or authorization remains missing. Managed startup sign-in
   grants no approval for installation, Docker activity, live proof or use
   of the bound credential in proof.
5. After the owner separately approves the selected cookbook and proof, run the supplied
   Wranglr executable in the project root with these distinct arguments:
   `setup-proof`, the supplied private attempt directory, `personal` or
   `repository` as explicitly selected, and `--owner-confirmed`. Pass literal
   arguments and quote paths safely. If native sandbox permissions require
   approval for the proof command to write its private state or operate the
   approved environment, use Codex's normal approval mechanism.
   The proof runs readiness, prepare, start,
   exact-ID resume, collect, and stop. Only the proof command produces a valid
   handoff. Report its outcome. On unconfirmed cleanup, tell the owner what
   remains uncertain and obtain approval before further actions.

End the setup assignment here. After successful proof and cleanup, tell the
owner verification is pending until they exit this setup session. After exit,
they can run `wranglr doctor` from the project checkout. Never transition to Lead
or feature execution.
