# Keep fixture repair limits out of implementation plans

Close #131 in one PR. The Lead assembles the outer implementation brief from
the owner's decisions and the verified route. A test may need a simulated job
with `validation_repairs: 0` so it stops on a known check failure. That value belongs
to the simulated job's input. The surrounding implementation job uses its own
allowance.

## Planning behavior

Update the shipped Lead workflow in
`plugins/wranglr/skills/wranglr-lead/references/planning.md` where it builds the
brief for `wranglr plan prepare` and where it presents the actual plan review.
Instruct the Lead to keep fixture values scoped to test data, including when
the implementation spec describes those values. For a new eligible initial plan,
omit `limits.validation_repairs` so prepare selects the existing default of one.
Use explicit integer zero for the outer plan only when the owner explicitly
opts that implementation job out. Managed Compose's explicit
`limits.corrections_per_category: 0` is a separate limit.

Present the actual outer allowance and scope from `wranglr plan review` for
each applicable implementation choice, including the reviewed draft effects
when offered. Preserve the returned binding, including the allowance's field
presence and value, through `wranglr plan seal`. Explain the actual limitation
on an ineligible route, such as an unsupported runner or an older CLI whose
omitted allowance gives no writer. When reporting a stopped fixture, attribute
its zero allowance and outcome to the fixture.

The CLI already handles the default in `plan.go`, review and seal in
`plan_seal.go` and `plan_draft.go`, and runtime eligibility and dispatch in
`managed_validation.go` and `managed_validation_dispatch.go`. Keep those paths
and their wire formats intact. Preserve the configured checks, original time
and assignment, first-failure classification, one-writer limit, review and
publication gates, continuation rules and historical seals. The existing
repair covers one fresh writer for a verified deterministic required-check
failure within the approved assignment, followed by the same ordered checks.
The applicable focused reviews use the passing revision. Keep #89 closed.

## Regression

Add `TestLeadFixtureValidationRepairIsolation` in
`lead_fixture_validation_test.go`. Put one clearly labeled worked example near
brief preparation in the shipped planning reference. Give it separate,
machine-readable fixture and outer preparation fragments with `limits` objects.
For the same representative assignment, show fixture zero and an eligible
outer brief with the field absent. The example should explain that an explicit
simulated outer owner opt-out sets zero on the outer brief.

Read the paired fragments directly from the shipped reference in the test and
apply each as supplied to its own disposable CLI prepare input. Common verified
setup, Git and time inputs can come from the existing harness. Carry the fixture
requirement and its zero setting into the representative outer spec as test
data, and exercise the outer prepare input for that same work. Assert field
presence at the prepare input boundary and assert the effective value
independently from the returned review. If the shipped example copies the
fixture zero into the outer input, prepare must receive it and the default
case must fail on the resulting zero allowance. Derive the opt-out case
from the same outer input by setting zero in response to the simulated
owner decision. Check the shipped guidance for the separation rule and for
showing the actual reviewed allowance.

Use `planSuccess`, `writeDraft` and the existing plan and job fixture helpers
in `plan_test.go` and `compose_managed_test.go`. Reuse the check mappings and
the deterministic readiness interruption writer/check fixture in
`managed_validation_test.go`, with a narrowly scoped test-only adaptation if
needed to assert the representative outer spec. Keep the three runs
disposable and separate, and capture the actual review before passing its
binding to seal. Mark every fixture decision as simulated. Use the existing
fake draft intent to inspect the policy returned by each outer review, then
seal for local implementation with no draft grant. Keep network, real
credentials, live model turns and publication outside the fixture.
Create the deliberate failing revision only in the disposable writer
checkout. The candidate implementing this spec must pass its own checks.

Acceptance requires all of the following.

- The fixture reviews and seals explicit integer zero and reaches
  `validation_failed` on the expected classified failure and diagnostic,
  with one implementation writer and no repair writer.
- The eligible outer case supplies no `limits.validation_repairs` to prepare.
  Prepare selects one. Review shows one in the binding and describes the
  bounded scope. The reviewed automatic draft policy shows one. The local
  seal and the admitted handoff retain one without granting publication.
- With the original simulated approval, the outer job records the first
  classified failure and dispatches exactly one repair writer. The repair
  fixes the in-scope cause on a descendant of the failed revision, preserves
  the assertion and the sealed spec, and consumes the original budget. All
  ordered checks run on the corrected revision and pass. Focused reviews
  complete on that revision. The same approval and handoff cover both attempts.
- With an explicit simulated owner opt-out on an otherwise equivalent outer
  brief, the review binding, reviewed automatic draft policy, local seal and
  handoff retain integer zero. The same deterministic failure stops the
  outer run before repair dispatch. The fixture input stays zero in both
  outer cases.
- Existing review, publication and historical approval behavior continues to
  pass the full suite. No new production CLI flags, record fields, check
  registrations or planning workflow changes outside this boundary are needed.

## Validation

Use verified Managed Compose v2 on local Linux amd64 with implementation and
focused reviews enabled and review resolution disabled. Run the existing
single-list required checks at the candidate in this order.

| Check | Literal argv | `failure_exits` | Coverage |
| --- | --- | --- | --- |
| `offline-go` | `["/usr/local/bin/wranglr-go-check","probe"]` | `[]` | Probes the offline Go toolchain and dependency environment. |
| `status-collection` | `["/usr/local/bin/wranglr-go-check","status-collection"]` | `[]` | Runs focused status and collection tests, including that path's fixture setup. Doctor is outside this check's coverage. |
| `plugin-check` | `["/usr/local/bin/wranglr-plugin-check"]` | `[1]` | Checks plugin metadata, Markdown and local references, and exercises local plugin installation. |
| `check-cli` | `["./scripts/check-cli-offline"]` | `[1]` | Runs the full offline suite, including formatting, vet, Go tests, plugin and CLI smoke, and the new regression. |

The focused Go selection from the candidate root in the approved offline
checker with its seeded Go environment is:

```sh
go test -count=1 -timeout 20m -v -run '^TestLeadFixtureValidationRepairIsolation$' .
```

For a separate focused run with the existing checker preflight, use
`./scripts/check-cli-offline --focused` in that checker on the clean candidate,
with `WRANGLR_CHECK_BASE_OID` set to the verified comparison base. The selector
includes the new root test file when changed from that base. Check for a
completed pass of the named test and each of its cases. The registered full
suite remains required and runs the same regression without a separate
focused registration. The deterministic fixture exercises the shipped example,
CLI bindings, dispatch and collection with simulated inputs. It does not
demonstrate a live model turn.
