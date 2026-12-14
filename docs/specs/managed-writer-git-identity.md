---
phase: managed-writer-identity-and-check-ownership
---

# Managed writer Git identity and check ownership

This is a standalone phase with no prerequisite patch or dependent phase. Approve this exact spec through the normal Wranglr workflow before implementation.

## Evidence

In `plan-3361075005`, prepare received all four approved identity fields. The native writer reported missing author identity and attempted both required cookbook checks as UID 65534. The check helper requires UID 65533. The job produced no candidate, collection receipt, or host validation. The report contains neither the exact Git diagnostic command nor evidence of a failed commit.

The Lead's disposable fixture exercised the normal Managed Compose writer handoff on pinned main (`b0a6946e3b6e6ce611d4c89ab15ee3398056e515`) in the pinned Linux amd64 image. In the owned checkout, with actual UID/GID 65534 and the generated writer shell environment, both `git var GIT_AUTHOR_IDENT` and `git var GIT_COMMITTER_IDENT` resolved to the approved identities. Local `user.name` and `user.email` lookups each exited 1. The simulated writer committed and host checks passed. Stock provisioning therefore worked under the tested conditions. The demonstrated mismatch is between absent generic keys and working role-specific identity. The historical cause remains unknown.

## Implementation

- Keep `importBundle` and `composeConfigureGit` provisioning the four checkout-local `author.*` and `committer.*` keys. In `compose_process.go`, add an identity gate for Managed Compose implementation turns after the final verified launch-input checks and immediately before auth copy and model launch. Use the supervisor-owned `planningIdentity` from verified prepare. Existing checkout, metadata, and hash rejection takes precedence.
- Run read-only Git commands in the verified checkout with the native launch UID/GID under the existing hardened sandbox boundary. Share the values from `compose_discovery.go` that generate the writer shell policy (`inherit = "none"`) and use them as the probe's complete environment, with no inherited or injected Git identity variables. Verify the four explicit approved role keys so fallback cannot mask missing values, then verify both effective identities with `git var`. Use direct argv, bounded time and output, and compare name and email exactly, allowing spaces in names and distinct author and committer identities. Validate Git's identity record shape and exclude its timestamp and timezone from the comparison.
- Refuse missing, malformed, unresolvable, or mismatched identity through the existing bounded pre-launch isolation refusal. Suppress raw observed values and Git diagnostics. Refusal must precede auth copy and model inference dispatch. Preserve nonimplementation paths, candidate and commit identity validation, and the existing wire and schema. Keep generic identity keys, host Git configuration and credentials, `safe.directory` scope, Git permissions, and the check execution boundary unchanged.
- In `plugins/wranglr/agents/wranglr-implementer.toml`, keep the instruction to use the configured approved identity and name `git var GIT_AUTHOR_IDENT` and `git var GIT_COMMITTER_IDENT` as the verification commands. Add this instruction to the base role:

  > You may run useful task-local development tests in the writer sandbox. Return the committed candidate to the root. After you hand it back, the host runs the sealed required cookbook check commands during collection in a separate check environment and records their acceptance evidence. Do not run those commands, switch UID, or treat their absence in the writer sandbox as a blocker.

- Keep host implementation prompt bytes unchanged. Require the current role for new jobs and any fresh or initial dispatch. For historical evidence reads through `recordedImplementationInputs` and an existing job's already-authorized exact-root custom-cookbook validation correction or review resolution, verify the originally staged role against the recorded digest and canonical role path. Accept only the current digest or the exact prior SHA-256 for the recorded selection. The ordinary digest is `096934917a381746b5e4d5643b4cb8b98e4aee4f734d23d244552986507f1a21` and the resolution digest is `5d1d66c25989dbf1035b89839b9aa355eed031094e284cc052b0fbb392a3f9cf`. Verify archived bytes and retain existing invocation replay, authority, and admission checks. Leave historical artifacts intact. This grants no new resume or review resolution authorization. Managed Compose still disallows writer resume.

## Validation

Use the verified Wranglr 0.2.21 `compose-v2` personal version 2 agreement with one local Linux amd64 job service. Enable implementation and focused reviews, disable review resolution, allow zero runtime corrections and 14400 active seconds, and use local-only implementation without draft intent. Keep the ordered required checks `offline-go` (`["/usr/local/bin/wranglr-go-check","probe"]`) and `status-collection` (`["/usr/local/bin/wranglr-go-check","status-collection"]`), each with `failure_exits: []`.

Those cookbook checks do not exercise the new gate or ownership contract. The Lead separately runs `go test -count=1 -run '^Test(ManagedComposeWriterGitIdentity|ManagedComposeRealHostPipeline|ManagedComposeRefusesTurnPreflightBeforeCopyAndLaunch)$' .` on the exact collected candidate in the pinned cookbook image. Use a disposable network-none fixture with read-only source and writable scratch, synthetic credentials, only the test capabilities needed for UID/GID and ownership, and no host auth or Docker socket. Cover the following in that suite.

- Missing and mismatched author and committer identities with otherwise consistent fixture metadata. Assert refusal before auth copy or inference dispatch, with no candidate collection or checks.
- Approved distinct identities with names containing spaces under the generated writer shell policy. Observe actual native UID/GID 65534 in the disposable positive test, then verify a committed candidate and ordered host check receipts after collection under the separate credential-free offline boundary at UID 65533. Provide a portable helper or seam for nonroot CI without setuid. A fake launch that clears credentials cannot substitute for the actual UID/GID observation.
- The shipped role distinguishes writer development tests from host checks. Use bounded role and evidence tests for recorded invocation replay with both exact historical selections, originally staged bytes on eligible exact-root continuations, rejection of altered bytes or wrong selections, and rejection of legacy bytes for new jobs and fresh or initial dispatch. Use disposable evidence fixtures and leave prior jobs untouched.

The fixture establishes ordering and admission without live inference or a deliberate live failure. Keep the set-aside retry work, retry and fallback authorization, approval, publication, release setup, and prior jobs and volumes unchanged. Record downstream impact in the writer's existing candidate commit message if relevant.
