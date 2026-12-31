---
name: wranglr-setup
description: Create, repair, or verify a Wranglr cookbook with the project owner in an explicit setup session.
---

# Wranglr Setup

Work with the owner at the canonical Git root supplied by `wranglr setup`.
Read the project's instructions, development environment and validation docs.
Prefer a suitable documented environment. Use the [managed workflow](references/cookbook.md#managed-compose-selection)
when the owner selects Docker at startup or chooses to upgrade a personal
Managed Compose kit. This selection authorizes inspection and private staging.
Present one exact preview and ask **Install and verify** or **Stop**. A clear
yes covers the listed backup, install, isolated login use, proof and cleanup.
Use ordinary native permission gates. Restage or scope drift requires a new
preview and decision even if the Preview ID repeats. On Stop or native denial,
stop and report any effects already completed.

For existing cookbook inspection or reverification and for custom or
repository setup, keep these scoped rules. A checkout on the Lead host
does not qualify as the execution boundary.

1. Ask the owner to choose the environment and confirm its boundary. Explain
   what starts, the source revision and validation, what is written, and how
   proof execution and cleanup are checked. Keep the host home, full Codex
   home, publication credentials, host SSH keys and agent, Git credential
   helpers, and Docker socket outside the boundary.
2. Default to the supplied personal directory. Ask the owner to explicitly
   select and review repository-owned files before executing their commands.
   Leave existing files alone during inspection or reverification. Show
   proposed repairs and receive approval before applying them. Obtain approval
   for the specific authoring effects before creating cookbook files. Preserve the
   consumer worktree, index and refs during personal setup.
3. Review the final cookbook and referenced inputs with the owner. Obtain
   specific approval before live proof, isolated authentication and credential provisioning,
   privileged host changes or remote provisioning. Keep authentication out of Git,
   cookbook files and logs. Report blockers before requesting proof approval.
4. Run the supplied executable at the project root with literal arguments
   `setup-proof ATTEMPT personal --owner-confirmed` or
   `setup-proof ATTEMPT repository --owner-confirmed` after scoped approval.
   Use normal native approvals as required. The proof runs readiness, prepare,
   start, exact-ID resume, collect and stop. Only it produces a valid handoff.
   Report the outcome. On unconfirmed cleanup, explain what remains uncertain
   and obtain approval before further actions. Remove proof credentials
   during cleanup and leave host authentication alone.

After successful managed proof and cleanup, say exactly:
**Type `/exit` now to save verification, then run `wranglr doctor` to check setup or `wranglr` to start.**
End the assignment and let the owner exit. For other setups, tell the owner
to exit the session to save verification. Leave Lead and feature execution
for a separate session.
