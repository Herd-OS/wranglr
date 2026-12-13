# Automatic Lead-directed review repair

The Lead should repair a verified, in-scope finding on the current Managed Compose draft under the original owner approval. This is one independently reviewable follow-up to merged PR #45, using the single reviewed continuation shipped in Wranglr 0.2.19.

- Planning identifier `lead-directed-review-repair`. Use the feature name in shipped guidance, diagnostics and user documentation.
- Scope authority is the owner's written brief. The source checkout is `/home/jf/Code/herd-os/wranglr` and the pinned base is `258ffa4aa87e1496c3e23fda8c7a230e77285ab7`.
- Proposed delivery is one draft in `Herd-OS/wranglr` from `feat/lead-directed-review-repair` to `main`. The prepared binding uses HTTPS `https://github.com/Herd-OS/wranglr.git`, `refs/heads/feat/lead-directed-review-repair` and `refs/heads/main`.

## Host Lead behavior

The `lead` entry in [launch.go](../../launch.go) invokes the packaged [Lead skill](../../plugins/wranglr/skills/wranglr-lead/SKILL.md) in the host conversation. Add the automatic decision to its existing [delivery procedure](../../plugins/wranglr/skills/wranglr-lead/references/delivery.md), immediately after the ordinary managed draft is confirmed and before ordinary acceptance, finalization and spec cleanup. Reuse the [reviewed continuation procedure](../../plugins/wranglr/skills/wranglr-lead/references/reviewed-continuation.md) for the execution and delivery steps. Keep the CLI, schemas and publication path unchanged. Exclude a scheduler, automatic validation-failure repair, repeated jobs and reassignment. Leave closed PR #44 untouched.

Use full object IDs. `B` is the original base, `S` the original spec-only commit, `C0` the original collected candidate and confirmed draft head, and `C1` the linked repair candidate. Before publication-side probes, verify the original job's modern sealed, unrestricted standard draft decision, its exact private review binding and effect coverage, and the approved repository, endpoint, transport and refs. Verify the original successful `--for-draft` collection receipt in `delivery.git`, terminal removal, required checks and all three review reports at `C0`. Require the ordinary `publication.json` with confirmed initial push and creation. Verify the exact saved candidate and tracked spec and confirm the recorded open draft identity, Git and PR head at `C0`, and pinned base. Stop on missing, stale, conflicting or uncertain evidence or authority.

Triage the verified findings against `C0` and the approved requirements at `S`.

- For a concrete regression or unmet approved requirement that a bounded assignment can fix, record an explicit Lead decision and take the continuation without a second owner instruction. Give the implementer the approved requirement, bounded repair assignment and scope rationale.
- For a nonblocking suggestion, retain the exact candidate, finding identity and rationale in the private evidence. Keep the original report and disposition intact. A nonblocking-only set uses zero continuation slots and stays eligible for ordinary acceptance subject to its existing gates. Preserve the normal draft findings record and leave the suggestion open or deferred.
- Stop the affected path when repair requires wider scope or permissions, evidence is ambiguous, an unrelated substantive blocker remains, a safe actionable assignment cannot be made, or the slot or remaining budget is exhausted or unknown. Report the exact blocker and preserve the verified state for the owner.

## One continuation and one draft update

Pass the decision privately to `wranglr plan prepare --managed-reviewed-continuation` with `original_job`, full `candidate`, explicit `decision`, `requirement`, `assignment`, `scope_reason` and measured `planning_seconds`. Bind each selected finding by `pass`, verified `report_sha256`, zero-based `finding` and exact `location`. Preserve `B`, `S`, `C0`, the original spec bytes and tracked entry, and the original scope, approved effects and limits. Use `wranglr plan review` and `wranglr plan seal` for the linked job with the exact review binding, original approval decision and cumulative consumption including additional Lead planning time. Inherit the remaining allowance and keep runtime validation and review corrections at zero. Preparation reserves the single slot and the first dispatch claim spends it. Respect all existing rechecks at seal and dispatch.

Run `wranglr job run NEW_JOB_ID --implement` once from the exact saved `C0`. Require passing ordered original checks on `C1`, complete correctness, complexity and tests reviews of `C0..C1` against `S`, and confirmed boundary removal. Use `wranglr job status` to verify the result and ordinary `wranglr job collect NEW_JOB_ID` for eligible `C1`. Close the known, reconciled terminal attempt with `wranglr job close-reviewed-continuation NEW_JOB_ID`, including rejected attempts. Preserve uncertain effects using existing recovery and stop further repair effects. The reservation and claim provide no replay, retry or second writer.

Before update, inspect every commit and the net deltas in `C0..C1` and `B..C1` for scope, exposure and check weakening. Bind the two inspected patch digests in the existing inspection record. For each selected finding, bind the exact original tuple and direct candidate-specific evidence of the fix, such as an assertion that reproduces the regression at `C0` and passes at `C1`. Require a material change that addresses the finding. Green checks, an empty report or a new commit ID alone leave the finding open. Preserve baseline findings and dispositions, and keep new repair dispositions private.

Only `wranglr job update-reviewed-draft` may deliver the repair. Require confirmed closure, ordinary collection, no remaining substantive blocker and the existing publication rechecks. The command fast-forwards the same topic ref with one explicit `C1:<topic-ref>` push leased to `C0`, records both Git and PR observations, and preserves the same open draft, title, body and tracked spec at this update. A confirmed update allows ordinary Lead acceptance to continue using the updated evidence. Drift, lease rejection or an uncertain result stops further effects and follows existing reconciliation.

The current continuation requires `reviews_complete_no_findings` at `C1`. A verified `C1` finding blocks ordinary collection and the repair update even when the Lead classifies it as nonblocking. Report that limitation specifically and leave the draft at `C0`. Apply the same stop to failed checks, incomplete review, missing removal, missing material progress, an unverified fix or a substantive blocker. Preserve findings as reported. `--for-draft` is an initial collection path only. Keep regular publication and spec cleanup out of the blocked repair path. Report one concise outcome with the draft when known, the verified revision and the repair result or concrete blocker.

## Validation at the feature candidate

`C` denotes the exact collected implementation candidate for this feature. The verified version 2 `compose-v2` Managed Compose setup uses one local Linux amd64 job service with `implementation = true`, `implementation_reviews = true` and `implementation_review_resolution = false`. The prepared limits are `corrections_per_category = 0` and `active_seconds = 14400`. Docker enforces read-only checkout and Git access during native setup and readiness. Native model turns and tools can reach destinations allowed by the authorized job network.

Require these exact ordered check receipts at `C`.

| Check | Literal argv | `failure_exits` |
| --- | --- | --- |
| `offline-go` | `["/usr/local/bin/wranglr-go-check", "probe"]` | `[]` |
| `status-collection` | `["/usr/local/bin/wranglr-go-check", "status-collection"]` | `[]` |

The receipts cover the offline Go probe and status/collection. Automatic triage and the reviewed continuation require separate evidence. At `C`, use the approved offline Go fixture route in the pinned Linux amd64 environment with the existing local image `sha256:1beb427b7a139ca4f21ec9339653447addabed7b0d77625152d29dca7ff001f9` and cached dependencies. Run the named tests with the network disabled, using disposable fixture repositories and existing seams. Record the exact `C`, image and per-test pass evidence with zero selection skips.

```sh
go test -count=1 -v -timeout 20m -run '^(TestLeadDeliveryTranscript|TestManagedComposeReviewedContinuation(Delivery|Drift|JournalCannotAuthorizeLocalSeal|RechecksCollection|NoFinding|RejectsChangedSpec|StopsUndeliverableCandidate)|TestLeadAutomaticReviewRepair)$' .
```

Add `TestLeadAutomaticReviewRepair` with named control cases `nonblocking-only`, `out-of-scope`, `nonprogress` and `c1-review-gate`. Reuse the continuation fixtures in [continuation_test.go](../../continuation_test.go) and the host delivery evidence patterns in [lead_delivery_test.go](../../lead_delivery_test.go). Cover the following outcomes in the focused checks and disposable Lead proof.

| Case | Required result |
| --- | --- |
| Nonblocking only | The suggestion and its candidate-bound disposition remain recorded. Zero reservations, claims or repair pushes. |
| Out of scope | The scope or permission boundary is explicit. Zero reservations, claims or repair pushes. |
| Nonprogress | A claimed attempt with no material repair or a persisting finding is preserved and closed when reconciled. The draft stays at `C0` with zero repair pushes or retries, including when checks pass and reports are empty. |
| Finding-bearing `C1` | A materially fixed selected finding and a new nonblocking `C1` finding still leave the draft at `C0`. Preserve the report, show the existing finding-free gate, and record zero repair pushes or retries. |

## Disposable product proof

At `C`, exercise the actual host Lead entry and the shipped delivery guidance from the candidate package. Use one simulated standard owner draft approval bound to the exact fixture spec, a controlled writer and reviewers, a local bare Git remote and simulated PR observations and creation. Exercise normal initial collection and draft creation, and route the Lead's generated decision through the real continuation and update contract using the existing seams. Keep production checks unchanged. Label the scripted owner, writer, reviewers and PR service as simulated. Use a disposable project and no externally visible fixture PR.

Capture a Lead session and tool trace showing the confirmed current-job draft at `C0`, one actionable report finding, the Lead's exact selection and rationale, and the continuation starting without another owner prompt or instruction to repair. A scripted transcript or a driver that feeds a preselected finding into preparation covers mechanics only. The product proof must capture the Lead applying the shipped guidance to the evidence.

Retain private evidence of the original authority, immutable `B` and `S`, the exact `C0` seed and `C1` result, carried budget, direct regression proof and material diff, ordered rerun check receipts, all three rerun reviews, removal, collection and terminal closure. Require one claim, one draft creation and PR identity, and one real local repair push leased to `C0`. Verify Git and simulated PR heads at both revisions and compare the exact spec entry and PR title and body before and after the repair update. Capture the controls with the same decision and effect tracing. Report an unavailable required route as an acceptance blocker with the missing evidence named.

## Exact review handoff

The Lead presents the exact review copy with the three standard choices. Draft delivery covers the scoped topic push, one draft creation and the authorized in-scope update. Local delivery keeps implementation and validation local. The owner chooses before implementation or publication.

1. Implement and open a draft PR in `Herd-OS/wranglr` against `main` from `feat/lead-directed-review-repair`.
2. Implement locally without pushing.
3. Cancel.
