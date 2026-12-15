# Managed check fixture ownership

Phase `managed-check-fixture-ownership`, topic `fix/managed-check-fixture-ownership`. Base B is `refs/heads/main` at `caef0415dc2cb6ccc46a03aca6ef32bf68a27efb` (merged PR #52). Limit the work to fixture compatibility and local delivery from an isolated checkout.

## Outcome and baseline

Make the unchanged `./scripts/check-cli` pass as real UID/GID 65533 in the existing pinned Managed Compose checker and as an ordinary non-root developer. Use the exact same collected implementation commit for both. Preserve all tests and assertions, including the existing timeout and the real ownership policy.

Use the existing strict and file-only qualification runs against exact B as read-only evidence to isolate the fixture failures. Preserve their Managed validation boundary. Use the same pinned Linux amd64 checker image and offline checker from the approved validation environment, Go 1.27.4, real UID/GID 65533, a PID limit of 512, no network or credentials, a read-only container root, and separate checkout and tmpfs scratch. Use a clean full-history checkout, corresponding to 291 Git commits at B. The strict run uses an explicitly empty inherited `GIT_ALLOW_PROTOCOL`. The file-only run serves as a diagnostic comparison.

Use the existing focused run at B under the strict boundary as the comparison for the clone, auth-copy, fresh and reuse login, and preview cases, including `occupied`. Preserve the `TestComposeAuthWorkerOwnership` baseline coverage for `native_worker` and `check_worker`. Carry the baseline trace into acceptance in private evidence.

## Fixture changes

- In `TestProjectDiscoveryAndPaths`, give only the synthetic clone child process `GIT_ALLOW_PROTOCOL=file`. Pin its local source and destination inside that fixture. Preserve the same-name clone binding assertion and the inherited Git policy for the shell, other Git invocations, the suite and the runner.
- Reuse `composeAuthOwner` and `composeFixtureLogin.owner`, or an equally narrow fixture seam. Observe only the owner used by credential-file validation and match the exact fixture-provisioned path, device and inode. Keep real stat ownership for unmatched observations and production callers. Reuse existing `TestMain` Compose recipe and fake guest hooks where applicable. For auth-copy payload negatives, use the legitimate fixture observation so the payload validation is reached. Preserve link rejection and absence-of-output assertions.
- Trace the failures through login preflight and post-sign-in inspection (`prepareManagedLogin`, `probeManagedLogin`, `inspectManagedLogin`), setup stage/restage and install rechecks (`checkComposeAuth`), and setup proof (`runSetupProof` and `checkManagedAuth`), including the upgrade callers. Add only the internal observer plumbing those paths need. Scope injection to each affected test fixture, including direct calls, `fixture-cli` subprocesses and fake Codex preview/proof calls. Keep readiness and other boundary checks intact.
- Record synthetic identity when the fixture provisions the file. For fresh login, have the fake sign-in fixture supply the identity it actually created before post-sign-in inspection. A record must confer no approval on an unrelated or replaced file, including stale identity after removal and recreation. Keep real directory and file ownership checks such as `ownedByUser`, canonical path and scope checks, type, size, mode, link, payload and wrong-owner assertions. Keep `TestComposeAuthWorkerOwnership` on the production validator with a nil observer so deliberate UID 65533 and 65534 observations still prove refusal. Production uses real stat and a nil observer. Any fixture control or identity record belongs to test code and disposable fixture state. Add no shipped environment or flag override or serialized setting.

The fake sign-in identity crosses a subprocess boundary, and the existing recipe/guest observer does not reach setup validation. Confirm that explicit fixture wiring covers both gaps and that the full runs expose no further blocker. Stop for Lead review if a replacement cannot be excluded within the fixture seam, or if additional behavior, permission or budget changes are needed. Exclude root, credentials, extra privileges, adapters, image or cookbook registration, runner changes, automatic repair and edits to existing jobs, settings, volumes or evidence. Same-round and named check specs are separate.

## Validation and acceptance

Use Wranglr 0.2.23 with the verified v2 `compose-v2` runner and one local Linux amd64 job service. Implementation and focused reviews are enabled, resolution is disabled, runtime corrections are explicitly zero and the active budget is 14400 seconds. Preserve ordered implementation receipts:

| Check | Literal argv | `failure_exits` |
| --- | --- | --- |
| `offline-go` | `["/usr/local/bin/wranglr-go-check","probe"]` | `[]` |
| `status-collection` | `["/usr/local/bin/wranglr-go-check","status-collection"]` | `[]` |

These receipts do not cover the fixture regression. Separately run the following focused command, then the full unchanged `./scripts/check-cli`, on the exact collected commit in the pinned boundary above. Use an explicitly empty inherited `GIT_ALLOW_PROTOCOL`, clean full-history checkout and isolated HOME, XDG directories, tmpfs temp and Go caches populated from the image seed for offline use. Observe the actual UID/GID and PID boundary. Use the baseline preflight's 25-minute safety deadline for managed validation within the existing implementation allowance, with the script's `go test -timeout 20m` intact.

```sh
go test -count=1 -v -run '^(TestProjectDiscoveryAndPaths|TestComposeAuthWorkerOwnership|TestManagedComposeCopiesOnlyApprovedNativeLogin|TestSetupManagedLoginFreshAndReuse|TestManagedComposePreviewCLI)$' .
```

Run the full unchanged `./scripts/check-cli` again on a disposable clean full-history checkout of the same exact commit in the ordinary Linux developer environment as non-root UID 1000 with Go 1.27.5 and normal fixture Git defaults. Isolate HOME, XDG directories, temp and Go caches. Use the existing pinned modules from the approved developer validation environment and exclude actual personal auth and state.

Require exit 0 for all three commands, green results for the focused B failures and continued green reserved-worker refusal cases. Preserve the full suite, including its assertions, with no added skips or smoke substitution. Record full base and candidate OIDs, elapsed time, exit status, command output, observed boundary and exact HEAD, history and checkout cleanliness before and after each run. The full script remains an unchanged, separately executed command.
