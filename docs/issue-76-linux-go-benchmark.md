# Linux Go sharding benchmark draft

**Keep the required serial Linux job.** Local results were invalid and no
hosted pair is available. Temporary comparison jobs run beside the existing
Go matrix in this draft. Remove the temporary jobs and scaffolding before final
review. The required check identities and settings remain unchanged.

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

## Hosted evidence still needed

No draft was published here. The live required status source, final draft head,
merge checkout SHA, Linux and macOS outcomes, job links, timestamps, test-step
timings and cache freshness are unavailable. Confirm them through authorized
ordinary draft CI. Verify source and fixture parity with pinned main, identical
helper coverage, matching toolchains and runners, fresh serial results and
comparable cache setup including subprocess builds.

Measure first start to last completion including the aggregate. Compare serial
active time with the maximum active shard time plus aggregate active time.
Record slowest shard and groups, skew, waiting and extra runner minutes. Adoption
requires a successful lane, a shorter actual span, at least 20% and 120 seconds
saved after queue adjustment and each proposed Linux job below 20 minutes under
the 25-minute cap. For a serial timeout record its elapsed lower bound, cutoff,
last group and unfinished checks. Keep the failed required status as a merge
blocker and report savings only as lower bounds.
