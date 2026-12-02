---
priority: [120]
---

# Todos

<!-- next-id: 128 -->
<!-- completed todos live in archive/completed_todos.md -->
<!-- completed plans live in archive/plans/ -->

## Delivery Model

120. [ ] Delivery model refactor: `.polaris/` layout, Linear tracker, one PR per order with AXe/test/docs proof, Symphony-style land [[plans/120-delivery-model/overview]]

## Issue Refiner

125. [ ] Refine "New issue" input into a structured ticket before filing, and carry its open questions through reviewer stages with a hard completion gate [[plans/125-issue-refiner/overview]]

## Follow-ups

121. [ ] Resolve the project root by walking up to the git top-level (or nearest `.polaris/`), so running from a subfolder neither skips the legacy-layout gate nor scaffolds a stray `.polaris/` (found in plan 120 phase 7 review)
122. [ ] Investigate flaky `dispatcher` `TestProcessHandleSpawnAndDone` (stdout "" vs "hello\n", failed once then passed 4×; seen during plan 120 phase 32)
123. [ ] `mode = "manual"` does not gate dispatch: orders still dispatch in manual mode (reproduced on main during plan 120 phase 16). Make the manual-mode dispatch gate real, with a test
124. [ ] Skip a malformed skill (bad YAML or invalid `stage_kind`) with a warning and loop event instead of failing the whole registry discovery; today one typo stops a fresh `polaris start` after 3 cycles (found in plan 120 phase 22 review)
126. [ ] Web issue-create drops `Backlog` (`controlRequest` has no field) and `polaris issue create` has no `--priority` flag (found while planning 125)
127. [ ] Name an order's branch and worktree after its tracker key alone when it has one: `ALE-4`, not `ale-4-user-reports-of-high-thermals-while-using` / `ale-4-0a6afc09`; agent sub-branches and worktrees follow it (`ALE-4--pilot-3`). The user's standard for every ticket from now on
