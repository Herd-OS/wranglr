# Repair record and seed inputs

Use this with [final-head CI and bounded repair](final-head.md). Keep
`repair.json` in the original job directory beside its sealed handoff and
`delivery.git`. It is private Lead state. Do not send it to the cookbook
or commit it. There is one controlling Lead.

For every record update, take a nonblocking exclusive `flock` on an open
descriptor for the original **job directory**, the same object used by the
CLI's job lock. Keep the descriptor open through the read, decision and
write. On Linux or macOS, a short host-local routine can use
`fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)` on the directory. Write the
new record to a private regular temporary file in that directory with a
`.repair-` prefix. Flush and fsync the file, atomically replace `repair.json`,
and fsync the directory before releasing the lock. A lock conflict, partial
record or leftover temporary file needs reconciliation before effects. Do
not hold the lock across a CLI invocation. The CLI acquires the same lock
when binding a prepared job and claiming its dispatch.

The record has `version: 1`, `handoff_sha256` (SHA-256 of the original
decoded handoff marshaled in the CLI's compact JSON form), `repository`
(`HOST/OWNER/REPO`), `repository_id`, `pr_number`, `pr_id` (node ID),
`pr_url`, `publication_decision` (private decision reference) and
`attempts` (chronological array). Current CLI seal stdout is the same compact
JSON with a trailing newline, which is excluded from this hash. Use the
verified seal output for the original job, including when confirming the
existing seal with the same decision and consumption.
For a combined draft seal, use the exact repository in its `draft_intent`
and the original seal's `approval.decision` as the publication decision.
Recheck the [original authority](delivery.md#verify-publication-authority),
pinned PR and applicable repair scope before publication-side probes or effects.

Before seed mutation, append a reservation with these fields:

| Field | Contents |
| --- | --- |
| `id` | Unique 64-character lowercase hexadecimal reservation ID |
| `head` and `base` | Full observed `H` and accepted `T` |
| `category` | `ci` for a CI correction, `integration` for an integration correction, `revalidate` for a clean adoption with no correction, `follow_up` for a bounded owner assignment |
| `decision`, `evidence` | Exact covering decision and private locator for the trigger and inspection |
| `carried` | Verified cumulative `active_seconds` and planning `corrections` before the new work |
| `validation_remaining`, `review_remaining` | Counts remaining after charging this reservation |
| `appendix`, `appendix_decision` | Immutable appendix commit and covering exact owner decision |
| `spec_sha256`, `spec_mode` | Latest approved raw appendix digest and regular Git blob mode, `100644` or `100755` |

Refuse a reservation if there is an open attempt or a prior attempt on the
same PR, `H`, `T` and category. A re-run or different attempt ID cannot
reopen that trigger. For the first reservation, verify actual consumption and
local correction use from the original job. For later reservations, compare
against its closed records and the verified linked job evidence. Check the
literal invocation timing and resolution ledger, retained or removed state
and writer quiescence. `consumption.active_seconds`, `validation_corrections`,
resolution usage and `unreconciled_reservation_seconds` in status are pointers
to that evidence. Include active Lead planning and integration time and
sandbox work under the existing timing policy. Exclude passive waits and avoid
double-counting concurrent review time. Keep the original active-time ceiling.
For CI, count reservations in the original record against the original
per-category ceiling. For integration, subtract one from the remaining
validation count. For a clean revalidation or owner follow-up, the initial assignment charges
neither correction category. Follow-up consumes active time. Apply
local review and validation corrections in their respective categories once
the native outcome is verified. If the smaller remaining validation/review
count cannot accommodate prior planning corrections, stop. Use that smaller
count as the native scalar limit and disclose the conservative cap.
During preparation, the CLI verifies the original and prior linked job evidence
against the consumption floors and closures. It requires the original verified
candidate, including the result of review corrections, to be an ancestor of
`H` in the private seed. The Lead still checks ancestry from the last confirmed
published head. The CLI also checks the immutable appendix in the observed
topic's history. If bytes or mode differ from the original seal, supply the
separate exact owner approval for the amended appendix.

Prepare the independent bare seed in a canonical private Git directory
accessible only to the Lead. Keep that Git directory outside the owner's
checkout and separate from the original delivery and planning checkout.
Use a regular standalone object store with complete history and the original
object format, no remotes, redirected metadata, alternates or shallow or
promisor state. A separate working snapshot can be used for an authorized
ordinary integration before making the bare seed. Keep the seed locked to the
verified contents under the Lead's control until preparation finishes. Under
the record lock, add `seed` with `Q` and `input` with the exact linked prepare
input below. For
`follow_up`, require exact `Q = H` and include the owner's exact bounded task
in the Lead-authored `diagnostic` with `revalidate_only: false`. Link the
assignment and pinned PR state to the decision and evidence references. Do not
change those fields after binding the job.

```json
{
  "original_job": "plan-example",
  "reservation": "<reservation id>",
  "git_dir": "/private/approved-repair-seed.git",
  "ref": "refs/heads/topic",
  "diagnostic": "Lead-authored facts about the observed revision, check and reproduction",
  "revalidate_only": false
}
```

Use that object as `repair` in the normal `plan prepare` brief. Set
`base_id` to `Q`, keep the original source for cookbook identity and retain
the original topic, spec filename, PR base and default refs, Git identity,
checks and other planning inputs. Set `publication_authorized` to false, omit
`draft_intent` and use the limits above. The direct seed ref must equal `Q`. The CLI imports
only its object closure into a new planning checkout, binds the job ID and
prepared digest in the original record, and includes the repair inputs in
the sealed handoff. A second prepare for the same reservation cannot bind a
different job. Verify the fresh job ID, exact seed, spec and decision against
the owner grant before approving. Use the reservation's `decision` reference
in the seal, omit `draft_review_sha256` and carry forward at least the reserved planning/time consumption,
including elapsed active planning for this seal. Proposal review and seal
verify exact restored bytes and mode.

The CLI binds `job` and `prepared_sha256` during preparation and adds
`claim` (exact sealed handoff digest) before any cookbook launch. The Lead
keeps those CLI-owned fields intact. A competing job, changed seal or already claimed
dispatch blocks. Keep any interrupted reservation and evidence intact. Close
under the same directory lock only on a known outcome with reconciled
consumption and quiescent writers. Add `closed` with `evidence` (known
disposition and evidence locator), cumulative `consumption` with
`active_seconds` and planning `corrections`, and this job's
`validation_corrections` and `review_corrections`. Keep the original trigger,
job and claim in the array. Closes leave spent attempts spent and have no
authority to replay dispatch. Preserve ambiguous reservations for the owner.
