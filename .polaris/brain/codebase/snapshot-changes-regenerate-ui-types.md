Back to [[index]]

# Snapshot Changes Regenerate the UI Types in the Same Commit

The UI's TypeScript types are generated from the Go snapshot types. A commit that changes a snapshot, proof or state view field must also run `pnpm generate` and `pnpm --filter polaris-ui generate:types` and commit the result. Otherwise the drift only shows up later, when someone runs the full check, and lands as an unrelated "regenerate types" commit.

A new top-level snapshot field also needs `ui/src/test-utils.ts` `buildSnapshot` updated; otherwise only the UI typecheck fails, while generate and the tests pass.

Seen in plan 121 phases 4 and 5: [[archive/plans/121-driver-pipeline/phase-04-agent-cli]].
