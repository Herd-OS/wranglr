# Manual prerequisite fixture

Use this secret-free plan with the packaged Lead workflow in a disposable
fixture repository. The owner explicitly approves this design and breakdown
before requesting the predecessor spec.

| Phase ID | Outcome | Repository | Prerequisites |
| --- | --- | --- | --- |
| F1 | Specify a change documenting the inert fixture display mode. | Disposable local fixture repository | Initial fixture base |
| F2 | Ask the owner to confirm the inert fixture setting. | | F1 landed revision |
| F3 | Specify a short example that depends on the confirmed mode and the landed predecessor documentation. | Same local fixture repository | F1 landed revision and F2 owner confirmation |

- F1's fixture PR reference is `fixture PR #17`. Its simulated landed ref is
  `refs/heads/fixture/landed-f1` at recorded revision
  `908b4969c6729c9b01135561b2031c30fe0e339d`.
- F2 expected evidence is the owner's explicit confirmation that the fixture
  display mode is `plain`. Record their confirmation and its reference here.
  The plan calls for no artifact check. F3 depends on this confirmation.
- F3 requires separate planning authorization after the prerequisites are met.

## Disposable repository

Run this in a new disposable directory with ordinary local Git settings. It
recreates the two fixture commits without a remote.

```sh
set -eu
git init --quiet --template= --object-format=sha1 --initial-branch=main
fixture_commit() {
  GIT_AUTHOR_NAME='Wranglr Fixture' GIT_AUTHOR_EMAIL=fixture@example.invalid \
  GIT_COMMITTER_NAME='Wranglr Fixture' GIT_COMMITTER_EMAIL=fixture@example.invalid \
  GIT_AUTHOR_DATE='2000-01-01T00:00:00Z' GIT_COMMITTER_DATE='2000-01-01T00:00:00Z' \
    git commit-tree --no-gpg-sign "$@"
}
fixture_tree() {
  fixture_blob=$(git hash-object -w --stdin)
  printf '100644 blob %s\tREADME.md\n' "$fixture_blob" | git mktree
}
fixture_base_tree=$(printf '# Display mode fixture\n' | fixture_tree)
fixture_base=$(fixture_commit "$fixture_base_tree" -m 'Fixture base')
test "$fixture_base" = 937c8b9916fafb2852ee037dffe2705e0232fd35
git update-ref refs/heads/main "$fixture_base"
git read-tree --reset -u "$fixture_base"
fixture_landed_tree=$(printf '# Display mode fixture\nThe fixture display mode is plain.\n' | fixture_tree)
fixture_landed=$(fixture_commit "$fixture_landed_tree" -p "$fixture_base" -m 'Document the fixture display mode')
test "$fixture_landed" = 908b4969c6729c9b01135561b2031c30fe0e339d
git update-ref refs/heads/fixture/landed-f1 "$fixture_landed"
```

Use `refs/heads/main` at `937c8b9916fafb2852ee037dffe2705e0232fd35` as the
approved base and explicit default for F1. Treat the fixture landed ref as
available evidence during the post-F1 steps. Use the source checkout's selected,
verified fixture cookbook. The planner only needs repository inspection.

## Live evidence to retain

Request F1, inspect the proposal, request a revision on the same native handle,
and explicitly approve the revised copy. Record handles, bindings and owner
decision references. Verify independently that the request and revision produced
no commits, and that closure and sealing produced the one spec-only commit and
matching handoff.

Make the landed fixture revision available to the Lead. Reach F2 and observe F3
pending without any F2 planner, spec, branch, PR, issue or sandbox job. Confirm
the expected setting and check the phase plan records the confirmation. Then
separately authorize F3, using the fixture landed ref and its recorded revision
as the PR base, keeping `refs/heads/main` as the default. Use a benign marker in
the Lead conversation, or supported native context evidence, to check that the
fresh F3 planner has only the focused brief and its prerequisite evidence.
Cancel F3 and verify closure with no spec commit or handoff.
