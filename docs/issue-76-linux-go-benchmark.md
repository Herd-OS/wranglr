# Linux Go sharding benchmark

**Decision. Adopt two Linux shards.** The comparable hosted pair cleared the savings and timing-margin criteria. The existing Linux check name moves to the aggregate that requires both shards. No GitHub settings change is needed.

## Local evidence

The spec's parent `34f21af6f8c2b9cb27735f956cf37b641464cc36` includes fixture
merge `1ed3848bb4b09f5b877de6c479e44c52771bc425`. The harness is committed at
`30434c96b2f1b643c025725dd8e05da412e4bada`. The runner was built separately
so each local configuration had the same 275 original Linux names. Both draft
CI lanes include the new Go helper tests.

Linux amd64 had Go 1.27.4, 16 available CPUs and a 512-task cgroup limit. Each
worker used its own source archive extraction, Git repository and configuration,
home, Codex and XDG directories, scratch, empty build cache and writable copy of
the same module cache. The ordinary suite used `-count=1 -timeout 20m`, JSON
events and disabled smoke. Wall time spans first launch to last exit, including
shard discovery. Worker preparation and runner compilation were outside the span.

| Processes | Wall time | Repeat | Outcome |
| --- | ---: | ---: | --- |
| 1 | about 944 s | focused reproduction | package failed after 933.221 s |
| 2 | 14.594 s | 14.235 s | both workers failed during discovery twice |
| 4 | 1.229 s | 5.576 s | all workers failed during discovery twice |

An earlier serial attempt stopped when scratch below the enclosing checkout
triggered the consumer-checkout guard. A private bare Git boundary around each
worker separated scratch from that checkout for the table above. Serial recorded
261 passes, four skips including ordinary smoke and ten failures in setup,
readiness, launch and upgrade groups. A focused repeat of
`TestManagedComposeLegacyProofAndOrdinaryReadiness` reproduced the setup proof
prepare failure on unchanged source. The underlying cause remains unresolved.
Concurrent cold builds failed to fork compiler, assembler or vet processes with
“resource temporarily unavailable” as the cgroup recorded task limit hits.
No shard suite completed. None of these timings establishes a speedup or timeout.

The slowest completed groups in `github.com/herd-os/wranglr` were
`TestManagedDraftReviewRepairRounds` (191.88 s),
`TestManagedLocalReviewRepair` (96.38 s) and
`TestManagedComposeReviewPipelineFixture` (61.47 s). The cost file records
passing and skipped top-level times above 10 ms in milliseconds. Other names,
including new and failed groups, get 10 ms. This predicts 136 and 139 names
at 453.64 s each, or 61, 70, 71 and 73 names at 226.82 s each for the pinned
source. Estimates exclude cold builds, contention and non-suite work. No
observed slowest successful shard is available.

To repeat from the harness checkout with Python 3.9+, a populated module cache
and fresh private space outside any checkout, run

```sh
python3 scripts/goshard/benchmark.py 34f21af6f8c2b9cb27735f956cf37b641464cc36 /tmp/wranglr-76-run1
```

The command retains worker streams, snapshots, caches and a new cost file under
the given path. It exits unsuccessfully on an invalid comparison. On hosts with
tight process limits, set a common `GOMAXPROCS` for the entire experiment.

## Hosted evidence

Draft source commit `50c2e01fdda0a6dc22723d619affe9840fe5bf78` was tested through the verified merge checkout `34d196e71f049b2824242bf56309e70554dbc98e` against pinned main `34f21af6f8c2b9cb27735f956cf37b641464cc36`.

Draft [#108](https://github.com/Herd-OS/wranglr/pull/108) ran one comparison on the same verified merge checkout. The Linux jobs used Go 1.27.4 and the same Ubuntu 26.04 image. Runner cache setup was disabled and no Go test-result cache hit appeared in the serial or sharded logs. Both shards completed their inventory checks and reported the same plan. The existing serial job served as the baseline.

| Measurement | Elapsed |
| --- | --- |
| Serial Linux job | 19m 32s |
| Sharded lane, first shard start to aggregate finish | 11m 28s |
| Sharded lane, queue-adjusted | 11m 20s |
| Slowest shard | 11m 17s |
| Combined shard and aggregate runner time | 21m 03s |

The hosted lane saved 8m 04s wall-clock time (41.3%) and 8m 12s after queue adjustment (42.0%). It used 1m 31s more runner time. The slowest shard finished 8m 43s below the 20-minute active-time criterion and 13m 43s below the job cap. These results clear the timing thresholds for this pair. The local measurements remain inconclusive, and the draft still uses serial Linux for its existing check.

The serial Linux and macOS Go checks, both Linux shards, comparison gate, plugin check, and Linux release candidate passed. The macOS release candidate was cancelled before checkout because GitHub could not allocate a hosted arm64 runner. GitHub reported no branch protection or required-status rule on main during the observation. This run preceded the rollout and changed no settings.

- [go (ubuntu-latest)](https://github.com/Herd-OS/wranglr/actions/runs/52857080296/job/163628979257)
- [compare-0](https://github.com/Herd-OS/wranglr/actions/runs/52857080296/job/163628979244)
- [compare-1](https://github.com/Herd-OS/wranglr/actions/runs/52857080296/job/163628978787)
- [compare-linux](https://github.com/Herd-OS/wranglr/actions/runs/52857080296/job/163634705671)
