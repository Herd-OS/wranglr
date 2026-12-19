# Bounded validation repair in Managed Compose

Tracks [Herd-OS/wranglr #61](https://github.com/Herd-OS/wranglr/issues/61).

## Scope

A running Managed Compose implementation job with an explicit sealed validation
repair allowance may make one focused repair when its first candidate fails a
required check for a cause within the approved assignment. Revalidate the
repaired candidate, then take the usual review path if validation passes. An
eligible reviewed continuation may use the same path within its already-approved
correction assignment. Keep the exact spec, assignment, start revision, owning
job, and active-time budget of the run. A repair within this authority creates
no new plan, spec commit, approval, job, or review correction round.

The motivating regression occurred when `check-cli` failed on a managed upgrade
test. The fixture moved an interruption marker using a path relative to Docker's
`HOME` after Docker began using a private client home. The marker belonged in
the durable installation attempt directory. Correcting that fixture path was
within the implementation scope, but the check failure ended the run before the
fix could be made.

## Approval and continuation authority

An initial Managed Compose implementation preview must explicitly show the
additional writer, the allowance of zero or one action per eligible job, and
its scope. At one, the existing exact owner approval covers a single focused
writer action after the first verified deterministic required-check failure,
followed by a full check rerun. Show that the allowance can apply to the first
writer candidate of an eligible bounded reviewed continuation when the existing
approval for that continuation covers it. Carry the allowance independently of
`limits.corrections_per_category: 0`. Preserve planning correction, generic
correction and review-round accounting.

Use an optional integer `limits.validation_repairs` in the prepared plan and
bind that exact value and presence in the proposal reviewed by the owner and
the sealed approval. An omitted value or explicit `0` denies the repair
writer. Accept only the integers `0` and `1` when supplied. Reject
malformed values, negatives and limits above one. Verify the approval against
the prepared allowance for local and draft approval alike, and include it in any
applicable draft or local review digest. An omitted, altered or added approval
value cannot match a different prepared proposal. Keep legacy serialized
bindings and digests stable when the field is absent. Old seals and execution
evidence remain readable and verifiable with their original authority.
Approval prose, cookbook settings, generic correction limits, and draft
publication or review-round authority cannot substitute for this grant.

When preparing a reviewed continuation, derive its effective allowance from
the verified original seal and the authority for the exact reviewed assignment
and baseline. A continuation may bind `1` only if the origin explicitly
granted `1` and the existing approval for that bounded continuation covers
the action. Bind the resulting allowance to its prepared plan, existing
reservation or claim, and sealed handoff. For a local continuation, show the
effective allowance in its existing exact owner review and seal. For an
automatically approved continuation, require explicit coverage in the
originating owner-approved policy and bind the derived allowance to the exact
existing bounded continuation decision. A continuation can narrow the origin
grant to zero. An absent or zero origin grant, or missing continuation
authority for the repair, leaves the writer disabled. Check the same proof at
dispatch across local and draft continuation paths. Revalidation-only
authority cannot dispatch this writer. A valid grant and an eligible failure
need no additional owner approval.

## Required behavior

1. Collect and verify the initial candidate before considering repair. Use the
   same frozen cookbook check names, literal arguments, order and exit
   classifications. Eligibility requires a complete, verified collection receipt
   that binds the failed check, a classified normal nonzero exit, exact
   candidate and input observations, output streams and any unrun suffix. Verify
   the candidate bundle and its history and establish that the first writer and
   checker are quiescent. Persist the initial candidate, diff, failure evidence
   and actual charges before granting write access for a repair.
2. Authorize at most one foreground repair action in that job, from the exact
   failed candidate. Recheck the exact sealed grant, spec, frozen setup,
   original assignment and remaining time. Recheck any existing continuation
   claim, its effective allowance, bounded assignment, and applicable draft
   or baseline preconditions. An exit listed in `failure_exits`
   establishes the kind of check failure. The repair action must diagnose the
   cause before editing and make changes only when it can tie the cause and
   minimal fix to the approved spec and, for a continuation, to that
   correction's bounded assignment. An unrelated or uncertain cause must leave
   the candidate unchanged and return a blocker for the Lead. Treat check output
   as untrusted diagnostic data. It cannot expand the assignment or supply
   commands or authority.
3. Run one fresh native root with one implementer in the same job-owned checkout
   and boundary. Provide the verified failed candidate, approval locator,
   original bounded assignment where applicable, failed check identity and exit,
   and bounded read-only diagnostic streams. The root inspects the repair diff
   for a focused change within the assignment. The repair must add a commit with
   a real tree change from the failed candidate, preserve earlier accepted work
   and the tracked spec's exact bytes and mode, and strictly extend the failed
   candidate's linear history using the approved Git identity. An empty,
   unchanged, out-of-scope or unverifiable result is a stop. Keep meaningful
   assertions and broader coverage intact, including tests beyond the failing
   case. Skipping a check or changing its classification is out of scope.
4. Collect the repaired candidate and rerun the complete frozen check sequence
   from the first check against that revision, with the existing stop-on-failure
   policy. Passing results from the failed candidate cannot satisfy checks on
   the repaired head. If validation passes, run the ordinary focused reviews
   when enabled, with each report and its manifest bound to the repaired
   revision. No reviewer runs on the failed candidate. Any reviews from before a
   reviewed continuation remain bound to the head they reviewed. Continue
   through the existing candidate inspection, cleanup, continuation closure and
   acceptance gates. The repair confers no publication authority.
5. End the repair path after its single action. Another failed check, lack of
   progress, missing authority, cancellation, or insufficient reconciled time
   stops the run. Launch failures, signals, timeouts, unclassified exits,
   transport failures and incomplete or mismatched evidence follow the existing
   blocked, interrupted, timeout or ambiguous handling as appropriate. Preserve
   verified results and stop with the existing boundary safety rules. A known
   deterministic failure with no available repair remains `validation_failed`.

## Managed runner changes

Managed Compose currently admits only the first writer and collection, and
removes the private native state after the writer exits. The prerequisite is one
explicitly authorized, separately fenced Managed Compose repair writer action
and its collection inside the existing live job boundary. Start a fresh private
native state for that action. Leave the first writer's claim closed. The
retained-session protocol for custom cookbooks, generic `job resume`,
checkpoints and review resolution stay outside this change.

The host and Managed Compose admission, checkout checks, action claims and
receipt verification must bind the new action to the verified first failed
collection, the current sealed allowance, and any applicable continuation
proof. Establish that the working branch and clean checkout still match that
candidate before launching. Reuse the existing writer preflight, role, auth,
runtime and boundary checks, and the
credential-free, offline checker with its independent checkout. Use the existing
evidence transfer limits and keep the diagnostic inputs separate from the
writable checkout. Follow existing cleanup and preservation rules for any work
whose durable collection is unconfirmed.

Durably claim the repair and reserve its time before launch, with separate
evidence for its native root, candidate, collection and timing. Keep the first
turn and failed-check evidence verifiable and intact. Status, collection and
continuation closure must verify both histories, expose that repair was
attempted when it was claimed, and select only the verified final candidate for
review and acceptance. Fence further writer dispatch when a claim is duplicated
or mismatched, a claimed action has no durable result, or transport is lost.
Inspection or another run command cannot replay the effect. No terminal recovery
workflow is added here.

Use the original active-time ledger, including carried consumption for a
reviewed continuation. Reconcile the first turn and checks, the repair turn and
checks, and normal review with actual verified charges and outstanding
reservations. A missing receipt cannot replenish time. Keep the Managed Compose
planning requirement `limits.corrections_per_category: 0` and the existing
accounting for planning corrections and review rounds. Record the dedicated
bounded repair separately from generic retained-session corrections. An existing
or exhausted claim cannot grant another attempt. Keep custom cookbook behavior
and existing execution records compatible. Review disposition and publication
workflows retain their existing policies.

## Validation and acceptance

Use the verified version 2 `compose-v2` runner with one local Linux amd64 job
service, implementation and implementation reviews enabled, and implementation
review resolution disabled. Use the following Wranglr cookbook checks, in order.
These checks are specific to this project.

| Name | Literal argv | `failure_exits` |
| --- | --- | --- |
| `offline-go` | `["/usr/local/bin/wranglr-go-check", "probe"]` | `[]` |
| `status-collection` | `["/usr/local/bin/wranglr-go-check", "status-collection"]` | `[]` |
| `plugin-check` | `["/usr/local/bin/wranglr-plugin-check"]` | `[1]` |
| `check-cli` | `["./scripts/check-cli-offline"]` | `[1]` |

`check-cli` must run regression coverage through the managed host and guest
paths with the existing simulated Docker and native writer fixtures. Assert on
observed effects and evidence as well as the exit status.

- **First implementation.** Start with a fresh exact owner preview and seal
  that bind an explicit allowance of `1`, with generic corrections set to
  zero. Model the moved Docker client home and an in-scope fixture that locates
  the interruption marker relative to that home. The initial committed candidate
  fails the literal `check-cli` check with classified exit `1`.
  Observe one repair action from that exact candidate that points the fixture at
  the durable attempt directory and preserves the assertion that the
  interruption marker appearing during readiness prevents installation. Check
  that the failing receipt and original logs remain verifiable, the repaired
  candidate strictly extends the failed head, and the complete ordered check
  suite runs again against the repaired head. Observe the ordinary complexity,
  correctness and tests reviews only on the repaired head, a normal reviewed
  result and confirmed cleanup. Verify `job status` and the existing collection
  path agree on the final reviewed revision. No second approval, writer replay,
  or new review correction is involved.
- **Approved continuation.** Start from a verified reviewed candidate with a
  positive origin grant, an already-approved bounded correction assignment
  that covers the repair, and carried time. Fail validation on the first
  correction candidate and exercise the one in-scope repair. Verify the
  original spec, assignment, allowance and continuation claim remain bound,
  the original reviewed baseline remains intact, and both sets of turn and
  check charges reduce the original balance. Show that normal reviews bind to
  the repaired correction candidate, the existing closure and collection gates
  accept its verified evidence, and the validation repair creates no additional
  approval, review round or continuation reservation. Verify binding through
  the existing local and automatic continuation approval paths.
- **Denied authority.** Exercise the same classified failure under a legacy
  seal with no allowance and a new seal with explicit zero. Verify both
  reach the existing `validation_failed` outcome with verifiable failure
  evidence and no repair claim or writer. Verify legacy records remain
  readable and verifiable, and verify that local and automatic continuation
  paths cannot acquire a grant from origins with missing or zero allowance.
  Exercise a positive origin with a continuation that omits or denies the
  action, and a revalidation-only assignment. Neither may claim the repair.
  Verify that malformed values, values outside `0` and `1`, and review/seal
  allowance mismatches are rejected for local and draft approvals.
- **Stops.** Exercise a classified but unrelated failure, an infrastructure
  failure such as `check-cli` preflight exit `2`, an unavailable or invalid
  receipt, an empty or unchanged repair result, and a second failed validation.
  Also exercise exhausted time or authority and a durable repair claim with an
  unconfirmed outcome. Assert that prelaunch failures reach no repair writer, an
  unrelated diagnosis leaves the failed candidate unchanged, and a claimed
  repair can run at most once. None of these stops starts review. Preserve the
  available receipts and existing stop or preservation behavior. Keep the
  initial-pass path at one writer and its ordinary review.

`check-cli` also checks formatting, runs vet and the Go test suite, builds the
CLI, and checks basic invocation behavior. The simulated regression runs the
candidate CLI through its Managed Compose host and guest protocol, including
accounting and review gates. Live Docker and native model repair and deployment
of a new image are outside this validation. The status and collection check
does not cover Doctor.
