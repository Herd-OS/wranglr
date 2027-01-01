# Recovered repair grant admission

Implement one checkpoint for issue #68 in Herd-OS/wranglr on `fix/recovered-repair-grant-admission`, based on `main` at PR #114. Given exact candidate and review evidence already admitted for a bounded repair, select an eligible existing grant and reach one private writer dispatch. The Managed pre-draft grant is the single end-to-end run choice and requires no new owner prompt.

## Production boundary

In `continuation_local.go`, put grant selection where verified origin evidence enters private repair admission, before a reservation is written. Keep the identity of the admitted evidence separate from the caller's choice of route. Today `preparePrivateContinuation` treats a nil pre-draft route as local and `requireLocalOrigin` rejects a sealed Managed draft decision. For an admitted origin with no preselected route, match its exact handoff, candidate, full review digest set and bounded Lead decision to the original sealed pre-draft grant. Pass the resulting `preDraftBinding` through the existing verification and reservation path.

Have `repairBeforeDraft` in `job_pre_draft.go` use this admission and dispatch path. Keep its command and input contract. Pass the supplied handoff and review digests as expectations to match against the verified origin and let admission select the route. Keep evidence verification in production. Reuse `preDraftBinding.verify`, the existing grant and triage checks, frozen inputs, cleanup evidence and slot fences. Persist the selected binding in the existing reservation under the original job lock. Use the existing pre-draft seal rules in `plan_seal.go` and retain the history checks at seal, dispatch and writer entry, with the normal durable claim before writer launch. Preserve the original decision, exact appendix, carried counters and allowance, and any existing pins and claims. Retain the original grant's scope, including a historical finding cap where applicable.

Keep the existing local route subject to its distinct exact owner approval for the repair review. A local-only original decision conveys no repair grant. A refusal, ambiguous state, incomplete verification, or spent or ineligible grant stops admission under that authority. Any separately admitted future recovery grant is distinct.

## Regression and checkpoint

1. Start with `TestJobStatusRecoveredRepairGrantAdmission` using `runOriginWithChecks` and the simulated private pre-draft host. Supply the exact verified candidate and reports at the evidence boundary and leave the repair route unselected. Use the admission-to-dispatch action consumed by `repairBeforeDraft`, with the existing `preDraftWriter` hook delegating to `executeJobMode`. If an extraction is needed for the test to compile, preserve the old selection in the first run. Record the actual command and failing result. The one-dispatch assertion must see zero because the old nil route goes to local admission and refuses the draft authority. Confirm the fixture reached that branch with admitted evidence. An ordinary pre-draft request with the route already selected would miss this regression.
2. Make that assertion pass with the minimal selection change. Observe one writer callback, one native writer turn, one reservation and matching durable claim, and completion with the original decision and no new owner input or prompt. Check that the original records and counters are preserved, the exact appendix remains intact, and publication stays untouched.
3. Submit the same admitted evidence against the spent fixture slot. Require refusal before another callback or writer turn, with no second reservation and the retained claim and usage intact. Record the actual focused green result including this counterexample. Use `go test -count=1 -run '^TestJobStatusRecoveredRepairGrantAdmission$' ./...` for the supplemental red and green evidence in the offline environment.

## Configured validation

Use the verified Managed Compose v2 local Linux amd64 service with implementation and focused reviews enabled and review resolution disabled. Run the ordered cookbook checks and collect their candidate-bound receipts.

| Check | Argv | Deterministic failure exits |
| --- | --- | --- |
| offline-go | `["/usr/local/bin/wranglr-go-check","probe"]` | `[]` |
| status-collection | `["/usr/local/bin/wranglr-go-check","status-collection"]` | `[]` |
| plugin-check | `["/usr/local/bin/wranglr-plugin-check"]` | `[1]` |
| check-cli | `["./scripts/check-cli-offline"]` | `[1]` |

The existing status-collection command runs `go test -count=1 -run '^TestJob(Collect|Status)' ./...` before the full parallel offline suite. The writer commits only this slice on the isolated topic, keeps the approved appendix intact, and returns the full candidate OID with the recorded red and green evidence. The Lead verifies the committed diff and appendix and checks the official ordered check receipts and focused review reports against that exact OID before any effect or next phase. Supplemental test output does not substitute for those receipts.

## Handoff

Stop at the committed, verified checkpoint. No publication in this assignment. Use `Refs #68` in the eventual independent PR body and list the remaining work separately there. The checkpoint exercises admission from already verified evidence. Full recovery and evidence acquisition from terminal jobs, terminal checkout recovery, separate recovery grant policy and storage, and publication remain outside it. Keep the two real terminal jobs, their volumes, evidence and counters out of all work. Automatic repair rounds, CI policy and issues #55, #83 and #87 are outside this slice.
