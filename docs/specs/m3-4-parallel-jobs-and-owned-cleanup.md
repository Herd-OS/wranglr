# M3.4: Parallel Jobs and Owned Cleanup

Repository: `Herd-OS/wranglr`. Prerequisite and pinned base: M3.3, merged
PR #15, `00f9996319c98154b46fffdea081d7490541bc4e`. Reviewed design:
`docs/designs/wranglr.md`, SHA-256
`c757c7e69735b6e88c4d2c5ec5213713455062b0dc764074307e6719d13db1a2`.

## Scope

Verify that two independently sealed and approved jobs on one controlling host
can execute overlapping turns through the same project and verified cookbook.
While job B remains active, job A must retain, continue its own conversation,
and finalize without touching B or shared infrastructure. Use two disposable
read-only checkpoint jobs with distinct job IDs, topic branches, checkouts,
private Codex state, evidence directories, and finite per-job budgets. The
checkpoint is a controlled proof of native continuity, not proof of writer
or PR follow-up after destruction.

Reuse `plan` approval and sealing, `job run JOB_ID --checkpoint`,
`job status JOB_ID`, `job resume JOB_ID`, and `job stop JOB_ID`. Keep the
per-job host lock, frozen cookbook inputs, durable intent, exact binding, and
existing receipts. No scheduler, registry, distributed lock, automatic retry,
cleanup sweep, publication, or release work. No new production API, command,
config key, or receipt field. If the proof exposes a narrow product bug,
report it with evidence and obtain Lead approval before any production change.

## Lifecycle and Authority

- **Retain:** Fence the prior attempt, verify quiescence, stop owned disposable
  services, and remove job-local auth copies while preserving the exact checkout
  and usable private native context. The host accepts the existing retain
  receipt only for the recorded job, attempt, root, and context. On explicit
  resume, reverify the retained context and quiescence before provisioning only
  the approved auth again and starting the exact saved root. Prove usability by
  recall of A's own start-only challenge; a saved UUID or a receipt alone is not
  evidence of usable conversation state.
- **Terminal destruction:** Permanently fence every eligible dispatch for the
  exact job and confirm quiescence and removal of its owned checkout, disposable
  private state, copied auth, processes, and other owned resources. Keep the
  host job record, cleanup evidence, and already collected artifacts. That
  evidence does not make a destroyed sandbox or writer resumable. Do not try to
  resume after destruction, and do not describe terminal preservation via
  `job stop --preserve` as the resumable checkpoint retain path.
- **Native history:** Preserve native history wherever the verified cookbook
  already provides owner-controlled, credential-free storage outside the
  disposable resources. Document what the cookbook actually preserves and how
  the owner can inspect it. Do not require a new transcript export, copy a
  whole Codex home, or invent a restore API. Without supported storage, record
  the limitation and retain only existing host evidence and collected artifacts.
  Neither a transcript nor captured JSONL establishes a restorable session.

The host must use the exact job authority and frozen cookbook, persist intent
before destructive effects, and accept cleanup only with valid job-bound
evidence. The cookbook must establish actual ownership, fences, quiescence,
and removal in the execution boundary. A wrapper exit, transport loss, or
missing receipt does not establish cleanup. On uncertainty, fail closed with a
job-specific blocker and preserve available evidence; do not broaden teardown,
replay a turn, or start replacement work. B, the auth source, and shared
infrastructure are outside A's destruction authority even if A used them.

## Deterministic Verification

Add `TestCheckpointParallelTurnsAndOwnedCleanup` in `job_recovery_test.go`.
Reuse the fixture subprocesses and two sealed jobs under one fixture project.
Extend only the needed fixture helpers to support a bounded checkpoint turn
barrier keyed by job and attempt. Use a normal successful path; the existing
`hold-turn` fault also injects recovery behavior and is not the success case.
Use distinct fake roots and job-local auth markers for this case, without
changing unrelated fixture expectations.

1. Start both jobs. Require an entered signal from each fake boundary after
   turn start and before release. Do not infer overlap from timestamps, sleeps,
   or the presence of two CLI processes. Keep B's first turn gated and observe
   its active claim again after A's finalization before releasing it.
2. Release A through checkpoint retain. Assert A's copied-auth marker is gone
   and the exact saved root and private context remain. Resume A via a separate
   CLI invocation. The fixture must verify A's saved root and context-only
   challenge, check auth was absent before reprovisioning, and reject cross-job
   context or a challenge supplied anew in the resume input.
3. Require A's verified terminal cleanup, job-local resource and auth absence,
   and readable host cleanup record and collected evidence. While B is still
   gated, assert its original active claim, binding, checkout, private state,
   and auth marker remain intact, that no A operation targeted B, and that a
   fixture-owned shared sentinel remains unchanged. Release B, verify its own
   result and accounting, and explicitly stop its retained checkpoint. Require
   B's verified cleanup and intact sentinel. Use bounded waits and release and
   reap fixture subprocesses on failure so no test helper is left running.

This is incremental to `TestJobGuardIsSharedAndHeldThroughStop` (admission
during a peer's stop) and `TestCheckpointStopRejectsSubstitutedAuthorityAndScopesRemoval`
(wrong authority and a paused peer). The new test covers overlapping active
turns and destruction while the other turn remains active. Keep normal CI
hermetic: use existing synthetic subprocess fixtures and temporary directories
allocated by the test runner, with no model, Docker, SSH, network, real auth,
fixed machine paths, or historical acceptance fixtures.

Run these commands from the implementation checkout in the approved test
environment:

```sh
go test -timeout 5m -count=10 -run '^TestCheckpointParallelTurnsAndOwnedCleanup$' .
go test -timeout 5m -count=1 -run '^(TestJobGuardIsSharedAndHeldThroughStop|TestCheckpointStopRejectsSubstitutedAuthorityAndScopesRemoval|TestCheckpointSeparateInvocationsAndExactContext|TestCheckpointResumeRefusalsAndTerminalEvidence|TestCheckpointAmbiguousTurnAndLostStopAcknowledgement|TestCheckpointHostLossNeverReplaysContinuation)$' .
./scripts/check-cli
```

## Separately Approved Native Acceptance

One Lead-run case in an explicitly owner-approved disposable runtime, outside
CI. Before starting, record the candidate revision, verified checkpoint
cookbook and runtime, owner-approved auth source (identifier only), per-job
turn limits, overall deadline, and teardown authority. Preflight that both
jobs can reach independent in-boundary gates and that B's existing turn limit
leaves time for A's retain, resume, and destruction. Do not extend a dispatched
budget. Use newly provisioned fixtures, no GitHub writes, no unrelated
resources or credentials, and no access to the Lead's full Codex home.

1. Start A and B and gate both after their native turns have entered. Observe
   each boundary's job and attempt claim, exact native root, and an active
   native turn at its gate before releasing either. Use an independently
   observable in-boundary signal, such as a verified native turn-start event
   paired with inspection of the live native process at the job-scoped gate.
   A host wrapper, a pending launch, timestamps alone, or a fixed delay are
   insufficient. Establish a real, functioning shared sentinel deliberately
   provisioned for the proof but owned by neither job; record its identity and
   verify a functional probe before cleanup.
2. Release A only. Observe quiescent retain, check that the job-local auth
   copy is absent without reading or recording its contents, and verify the
   recorded checkout and private context still match. Invoke A's explicit
   resume. Observe fresh provisioning of only the approved auth, the same
   native root in the verified context, and recall of A's distinct challenge.
   The challenge must come from its saved conversation, not B, a fixture file
   made visible to the model, a prior artifact mounted as input, or the resume
   prompt. Keep private evidence scoped to the fixture.
3. Observe A's terminal fence, quiescence, and removal of its disposable
   resources and auth copies. Confirm A's host evidence and collected artifacts
   remain. Before releasing B, independently confirm B still occupies its
   original active boundary claim, with its checkout, private state and auth
   scope intact. Probe the same live shared sentinel again; restarting or
   replacing it does not pass. Release B, verify its own result, and explicitly
   stop its retained checkpoint. Verify B's scoped cleanup and continued
   sentinel operation before teardown. Tear down the sentinel separately under
   fixture-owner authority, not under either job's stop.

Fail acceptance if native overlap, B's continued activity during A's
finalization, exact-root recall, owned cleanup, or sentinel continuity is
unobserved. Refusal, timeout, or uncertain ownership is a blocker, not a pass
or a reason to retry. On failure use only bounded, preapproved fixture teardown
against exact known ownership; report anything not confirmed clean. Record
nonsecret observations, cleanup outcomes, and any history retention limitations.
The hermetic tests prove host behavior against the modeled cookbook; the one
native case qualifies only the observed runtime and cookbook, not arbitrary
cookbooks, auth arrangements, or writer recovery after destruction.

## Delivery

Keep the approved spec through validation and acceptance. Only after the Lead
accepts the deterministic and native evidence may the normal Lead documentation
cleanup remove this phase spec from the implementation topic. Preserve the
approved spec permalink from the deletion commit's parent under the existing
delivery procedure. This spec authorizes no live operation or publication.
