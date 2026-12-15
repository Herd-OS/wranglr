# Publishable implementation specs

## Scope

Wranglr Lead must approve implementation specs as public artifacts from the start, including plans prepared for local work. The exact reviewed contract must be committed before implementation and retained in published PR history. The PR description must link to the final revision of that contract before the last PR commit removes the spec from the tree. The merged tree must omit the spec.

Update the existing Planner and Lead instructions in `templates/planner.md`, `references/planning.md`, and `references/delivery.md` under the `wranglr-lead` skill. Add a narrow clarification to the skill entry point or recovery instructions only if needed to make those paths enforce the same rules. Use the existing exact-byte review and approval flow, outgoing Git object inspection, and final appendix procedure. Preserve CLI commands, job and record formats, authorization and delivery semantics, and the exact appendix rule. Keep renderer behavior as-is and bring any material renderer gap to Lead review. This change requires no new scanner or workflow lifecycle.

## Planning, approval, and sealing

1. The Planner writes the tracked spec as the complete public implementation contract. It must cover scope, required behavior, affected interfaces, constraints, validation, and acceptance criteria using portable repository-relative paths and commands. Keep raw diagnostics, private evidence and its locators, local job details, host paths, credential references, owner-chat excerpts, deferred findings, and private review material in private job evidence. Exclude those details from the tracked spec, commit messages, and PR description.
2. Before requesting owner approval, Lead reviews the exact tracked copy for publishability and completeness, even when the job has no publication intent. Flag a publishability failure at that point. Resolve it through the existing review flow before requesting approval, sealing, or committing those bytes. Present the full reviewed contract for approval. A summary cannot stand in for the contract.
3. Privately bind the publishability decision and supporting evidence to the exact spec digest using the existing evidence flow. Verify the bytes still match the reviewed and authorized digest before sealing or committing. On amendment or changed bytes, repeat the publishability review and evidence binding, and obtain exact owner authorization for the new bytes before sealing or committing them. Keep that assessment and verification private.
4. Commit the exact reviewed and owner-approved contract before implementation begins. Keep that commit in the eligible ancestry for publication. The final pre-deletion spec must match the exact current approved bytes, including any separately authorized amendment.

## Publication and final appendix

1. Before each push, use the existing outgoing object inspection to review the exact eligible outgoing ancestry for the proposed tip and destination. Inspect the actual commit messages and patches, including the first addition of the spec and content later deleted or reverted. Check the public payload as well, including the rendered PR description, the appendix link, and the exact historical spec bytes the link exposes. A clean final tree and PR description alone cannot establish that the outgoing history is publishable.
2. Preserve the exact final appendix rule. The PR description links to the spec at the parent of the last PR commit using the immutable revision and repository-relative spec path. Verify the link resolves to the exact final approved contract bytes. The last PR commit must contain only the deletion of that spec, and its tree must omit the spec. Retain the contract in history and treat the deletion solely as final-tree cleanup.
3. Fail closed before any remote effect if the outgoing history or public payload exposes private material, if publishability cannot be verified, or if a required renderer cannot exclude private findings. Surface a material renderer gap to Lead for review and keep publication blocked.
4. If an existing sealed spec contains private material, preserve its exact seal and history and stop before publication. Ask the owner for a specific decision on replacing it with a separately reviewed publishable contract and publishing only history free of the old private material. Leave the original contract and history intact while awaiting that decision. Silent amendment or rebasing is prohibited. Replacement mechanics are outside this change.

## Acceptance

Extend the existing offline lead fixtures and transcript assertions. Reuse `TestLeadBareAppendix`, `TestLeadDeliveryTranscript`, and `assertFixturePermalink` in `lead_delivery_test.go`, the approval prompt and clarification cases in `lead_draft_test.go`, and the exact appendix linkage coverage in `lead_final_head_test.go` where applicable.

- The approval workflow covers the publishability check on the exact tracked copy before approval, even for local work, and exact owner authorization after changed bytes. A sealed-spec failure preserves the original bytes and history and asks for a specific replacement decision.
- In the positive delivery fixture, create the approved spec commit before the implementation commits and assert that it is an ancestor of the outgoing tip. Read its spec blob and compare it byte-for-byte with the approved contract. Resolve the PR description permalink using the fixture Git objects, assert its revision is the parent of the last commit, and compare the linked spec blob byte-for-byte with the expected final approved contract. Assert the last commit's only change is the spec deletion and that the spec path is absent from the final tip.
- Put a synthetic non-secret private evidence marker in a fixture sidecar outside Git. Assert the marker is absent from the actual messages and patches across the outgoing range and from the rendered public body, including the linked spec bytes.
- In a separate negative delivery fixture, commit a synthetic non-secret private marker and remove it in a later commit. Assert that the final tree and proposed public body are clear of the marker while inspection of the outgoing objects finds it. Use the existing scripted harness to demonstrate the workflow blocks before any simulated publication effect. Keep the marker check in the fixture and use no live GitHub calls.

Run the focused tests against the exact collected implementation commit in a clean, offline checkout with credentials absent. Run the existing required checks through the approved validation environment and record results privately.

```sh
go test -count=1 -v -run '^TestLead(BareAppendix|DeliveryTranscript|ApprovalPrompt|ApprovalClarification|FinalHeadTranscript)$' .
```
