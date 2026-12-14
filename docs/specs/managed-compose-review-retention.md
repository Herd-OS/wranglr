# Managed Compose retention with implementation reviews enabled

Pinned base `b9af40dd302d383dbc30689b4691de347c27ff0e` (v0.2.20). The verified runner is `compose-v2`, agreement 2, with one local Linux amd64 job service. Settings are `implementation=true`, `implementation_reviews=true`, `implementation_review_resolution=false`, and `corrections_per_category=0`. Docker mounts checkout and Git read-only for readiness and proof. Codex and its tools have the approved network access during native turns.

## Scope and behavior

When a writer stopped before collection on v0.2.19, automatic terminal retention and `job stop --preserve` both failed with `managed Compose does not enable checkpoints, review or resumed implementation`. The boundary stayed unknown with cleanup pending. At the pinned base both host paths send `implementation_retain` with `ReviewFence` set when reviews are enabled. `managedJob` accepts fenced stops only for destroy. The retain receipt lacks `ReviewsRemoved`, and the retain branch of `composeEngine.stop` returns without inspecting the surviving volume.

1. Admit a review-fenced `implementation_retain` stop for the existing v2 terminal shape with reviews enabled, implementation attempt 1 and an empty session ID. Reuse the existing requests, host verifier and preservation receipts. Accept both an automatic request with a head and an explicit preserve request with an empty implementation dispatch.
2. Hold the Compose owner lock and bind the job and evidence path, nonce-derived owner, image and daemon through the existing ownership helpers. Treat unresolved owner journal replacements as uncertain ownership. For a bound owner, durably set `Permanent` and use the existing stop helpers to reap the registered container and bridge. Verify absence by owner and Compose project labels. This fences writer and reviewer launches and removes the native tmpfs, private homes and credential copies, including refresh artifacts. Leave the owner-provisioned login source untouched. Fence and reap independently of missing or corrupt review artifacts.
3. Establish the fate of the separate `review` volume subpath that holds the committed-candidate checkout, Git and curated checks. Review preparation follows a durable launch claim under the owner lock. A sound owner journal with no review launch claim proves the view was never created, even if collection was claimed, provided there is no contradictory ownership evidence. This path requires no full review ledger or report. For every recorded launch, require its matching `-complete` claim and verify the existing `review-cleanup.json` with `verifyManagedReviewPhase`, bound to the owner, daemon, operation, invocation and `review.json`. The review exchange writes this proof after the offline `clearComposeReview` removes the fixed subpath, verifies absence and confirms container removal. Treat incomplete, contradictory or unreadable proof as unresolved after fencing and reaping. Retention starts no post-fence cleanup guest and creates no review completion proof.
4. Positively inspect the existing acknowledged volume claim on the bound daemon using `inspectResource`. Require the exact registered name and identity, the local driver and the owner label. Fail closed for missing, unresolved or mismatched volume identity. Never allocate a replacement. Preserve the volume in place and leave the checkout and Git bytes untouched, including index, staged, unstaged, untracked and ignored work. Avoid mounting or running Git against the checkout during retention.
5. After all proof succeeds, emit the existing job- and mode-bound `implementationRetained` receipt with `Attempt=1`, `ClosedThrough=1`, `PermanentlyFenced=true`, `Quiescent=true`, `ServicesGone=true`, `AuthGone=true`, `Removed=false`, `SandboxWork=true` and `ReviewsRemoved=true` for the review fence. The host reports `quiescent_retained` and clears cleanup pending. Any unresolved proof returns an error without a retention or preservation receipt. The host reports `unknown` and cleanup pending.

Normal destroy keeps its existing receipt and removal behavior. Checkpoints, resumed implementation, resolution, repair budgets, published drafts, unrelated recovery and retroactive recovery are outside scope.

## Validation and acceptance

Run the ordered cookbook `required_checks` on the candidate.

| Order | Check | Literal argv | `failure_exits` |
| --- | --- | --- | --- |
| 1 | `offline-go` | `["/usr/local/bin/wranglr-go-check", "probe"]` | `[]` |
| 2 | `status-collection` | `["/usr/local/bin/wranglr-go-check", "status-collection"]` | `[]` |

Retention requires a separate fixture run. Run the following argv on collected candidate C in a fresh disposable checkout of C in the verified offline Linux amd64 image `sha256:1beb427b7a139ca4f21ec9339653447addabed7b0d77625152d29dca7ff001f9` with Go 1.27.4. Set `GOTOOLCHAIN=local`, `GOPROXY=off`, `GOSUMDB=off` and `GOWORK=off`. Use temporary fixture state and synthetic login only. Require all cases to execute and pass.

```json
["go", "test", "-count=1", "-v", "-run", "^TestManagedComposeReviewEnabledRetention$", "."]
```

Add `TestManagedComposeReviewEnabledRetention` using the existing Docker shim, synthetic native turns, disposable Git checkout and production wrapper and guest paths.

- **Automatic pre-collection retention.** Interrupt the writer before collection with distinct staged and worktree bytes plus untracked and ignored files. Verify the terminal retain receipt, `quiescent_retained`, cleared cleanup pending, unchanged checkout and Git/index bytes, the same volume, permanent fencing, and absence of collection, reviewer launch, container, bridge and private native credential copies.
- **Explicit preserve.** Start from a genuinely interrupted or seeded disposable pre-collection fixture with no verified automatic retain and no removal intent. Verify that `job stop --preserve` invokes its own stop and publishes its receipt. Check the same byte and ownership invariants, status re-reading the disposition, and rejection of delayed writer and reviewer launches. Also cover collection claimed with no review launch and a completed review with valid cleanup proof before destroy.
- **Uncertain cleanup and volume identity.** With a recorded review launch but no valid completion proof, exercise explicit preserve before destroy. Include a missing or corrupt cleanup artifact and a case where the container is gone and the view may remain. Reject a missing or wrong-owner retained volume. Verify permanent fencing and reaping of bound services where present, unchanged writer bytes where the volume remains, `unknown`, cleanup pending and no retention or preservation receipt.
- **Normal destroy.** Drive collection and focused review through ordinary destroy. Verify the destroy receipt, `removed`, and absence of container, bridge and volume.

Fixtures verify host and guest behavior against simulated Docker responses, including fault handling and real Git bytes in temporary directories. Real daemon removal, tmpfs teardown, volume and label observations, and kernel mount and network enforcement remain outside fixture coverage. No project tests have run.
