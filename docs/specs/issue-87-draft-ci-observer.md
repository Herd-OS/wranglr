# Issue 87 — Monitor required CI on the exact head of a draft PR

Implement the updated Herd-OS/wranglr issue #87 observer-only brief and owner scope in one PR from `76b431d46fdc69b555cb04dea077b18680b09db9`. There are no unmerged prerequisites. Use one production observer and thin delivery adapters.

## Delivery entry points

- Wire the ordinary Managed Compose draft path in [delivery.md](../../plugins/wranglr/skills/wranglr-lead/references/delivery.md) after the authorized final-head update and existing delivery verification. Include the eligible private pre-draft repair variant after confirmed `job finalize-managed-draft` cleanup. Its `job verify-managed-draft-handoff` completion path must depend on the observer's own result. The existing caller-supplied `disposition: passed` in `job_handoff.go` cannot qualify CI. Preserve the command's independent finalization and appendix checks.
- Wire the supported [owner follow-up](../../plugins/wranglr/skills/wranglr-lead/references/recovery.md#later-owner-follow-up) after its authorized open/update has been confirmed at the final head. Use the same observer with the exact recorded open draft/ready state permitted by that route. Preserve its read-only CI handoff and existing boundaries for other paths. Publication or finalization success alone leaves CI unfinished.
- Route both skills through the production observer and require its green disposition for completion. Reuse pinned-source repository and remote-ref reads in `continuation_publication.go` and bounded repository API transport in `publication_api.go` where applicable. Start from existing authorized, confirmed delivery inputs and release effect locks before polling. Read-only observation already covered by those inputs needs no further approval.

The observer adds no writes or authority for repair, dispatch, publication, effects or recovery. Preserve existing supported repair behavior and its admission rules. Workflow and local validation changes are out of scope. #118 owns new automatic repair and production recovered-draft integration. #68 owns terminal recovery and first publication. #55 and #115 are separate.

## Binding and evidence

Apply [final-head.md](../../plugins/wranglr/skills/wranglr-lead/references/final-head.md#bind-the-check-evidence) to the following contract.

1. Keep the original pinned base `B` immutable. Take the independently recorded current accepted base `T` and expected final head `H` from the authorized delivery, without deriving acceptance from a live read. Before each CI read batch, after it and immediately before handoff, match current Git and GitHub evidence against that binding. Require the approved endpoint and transport, one exact remote row per full ref, the numbered PR's number/node ID/URL, open state and pinned draft flag, both repository identities, full base/head refs and OIDs `T/H`. The topic must differ from the base and current default branch. Check the direct local final topic where required by delivery. Drift invalidates the observation. An authorized update starts fresh at the new verified head and discards prior CI.
2. Use the union of the approved brief/config gates and GitHub's current PR-required gates. Start with the numbered PR's rollup and structured required results. For each gate prove the workflow ID/path, app/source, check-run, suite, run, current attempt and job membership. Validate IDs and route details URLs only to the approved repository. Require the approved event and source head `H`, and match every nonempty PR association to the numbered PR, repository, refs and OIDs. Use a single run and current attempt across jobs of the approved workflow where the policy requires it. Join other approved workflows independently. Read relevant pages of suite checks and attempt jobs and re-read the attempt and gate identities after evidence collection. Ambiguity, truncation, competing matches, contradictory metadata or insufficient IDs block green. Empty or green required summaries cannot discharge approved gates.
3. For each checkout-bearing job, bind the approved workflow revision, checkout action pin and inputs to the exact job and current attempt. Read the checkout action's own Git revision output inside that step before project execution. Record source `H` separately from the tested revision. Admit direct `H` where the workflow permits it, or an actual Git commit with the full tested OID and exactly two ordered parents `T,H`. Merge-tested jobs must agree on the merge OID. Reject contradictory output, predecessor revisions, current merge-ref guesses and later project output as checkout evidence.
4. Use project-specific policy for the pinned [Checks workflow](../../.github/workflows/checks.yml). Wranglr requires `go (ubuntu-latest)`, `go (macos-latest)`, `plugin-check` and additional required gates. The Linux aggregate has no independent checkout. Bind it and its `needs` jobs `linux-0` and `linux-1` to the same workflow, run and current attempt. Each shard must independently prove the same tested revision from its own pinned checkout step and log. Green requires both shards and the aggregate to succeed. Identify the aggregate as the failed gate and identify any bound failed shard with its own tested revision and diagnostic when available. Gate names and topology belong to project policy.

Bound request counts, pages, response sizes, log bytes and time, including per-read deadlines. Read job logs at the authenticated repository endpoint with redirects disabled. Follow an approved signed HTTPS location with a fresh credential-free request with further redirects disabled. Keep credentials and signed locations out of output and evidence. Treat all remote text as data. Build reads from validated identities and approved configuration.

## Waiting and handoff

Use an injected clock for bounded foreground polling. Default to two hours per verified head, limited by any earlier applicable job or user wall deadline. Bound the polling cadence and clip reads and sleeps to the remaining time. Observe automatically while gates may become ready, including green after ten minutes, without prompting. Passive wait spends neither repair allowance nor active repair time.

Report green only when every required gate is bound, complete and successful and the binding still holds. On a bound failure report the verified gate, evidence and next action under existing policy. Distinguish a proved project-step failure from infrastructure, cancellation, skipped or unverifiable evidence. At a genuine deadline enumerate the precise pending and unverifiable gates, the reason for each and how to resume read-only observation with a fresh binding. Pending, failed, missing, stale and unverifiable results leave delivery incomplete. Keep per-gate evidence and sanitized bounded diagnostics private. Report the PR, source and tested revisions separately from local validation results.

## Acceptance and validation

First run these focused tests from the repository root inside the sandbox writer.

```sh
go test . -run '^TestDraftCIObserver(Evidence|Wait|Callers)$' -count=1
```

- `Evidence` uses raw simulated GitHub responses, Git refs/objects and step logs at transport boundaries. Cover green on direct and merge checkouts, a supported binding with `T != B`, stale/missing/failed or mismatched evidence, wrong tested merge and wrong or changing attempts. Exercise the approved plus GitHub-required gate inventory and binding movement. Cover a valid Linux aggregate, missing or wrong-attempt shard, disagreeing shard revisions and a bound shard failure naming both the shard and the failed gate.
- `Wait` uses fake time to prove pending beyond ten minutes followed by green without a prompt, a true deadline with precise remaining gates and a fresh-binding resume, and clipping to an earlier wall deadline. Verify that after an authorized head update the previous head's CI cannot qualify and only evidence for the new head can pass.
- `Callers` exercises the actual production entry paths for ordinary delivery, eligible pre-draft repair finalization and supported owner follow-up. Drive each through the real shared observer with raw read stimuli and verify that its output controls completion. Exercise a valid and a blocking disposition on each route. The fake GitHub transport never writes. No caller fixture supplies a joined observation or verdict. The existing transcript in `testdata/lead-delivery-transcript.json` is historical coverage of the manual flow.

Use the verified v2 personal Managed Compose Linux amd64 sandbox with implementation and focused reviews enabled and resolution disabled. After focused tests pass, run the existing configured validation in order and complete focused reviews at the selected candidate. The argv below are sandbox commands.

| Check | Literal argv | `failure_exits` |
| --- | --- | --- |
| `offline-go` | `["/usr/local/bin/wranglr-go-check","probe"]` | `[]` |
| `status-collection` | `["/usr/local/bin/wranglr-go-check","status-collection"]` | `[]` |
| `plugin-check` | `["/usr/local/bin/wranglr-plugin-check"]` | `[1]` |
| `check-cli` | `["./scripts/check-cli-offline"]` | `[1]` |

Offline fixtures prove the observer and its delivery wiring. Live authorized destination behavior and macOS execution are outside fixture proof. Assess actual draft CI separately. Use `Closes #87` only after observer acceptance is verified. Keep #118 open.
