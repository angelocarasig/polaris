# Add Stage Must Not Shift Dispatched Stages

- A cook knows its stage only by index (`cookHandle.stageIndex`). Completion, failure, commit messages and loop events all use that index, so the index of a dispatched stage must never move while its session runs.
- ALE-9 (aletheia, 2026-11-29): verify-ios failed at commit, the order failed, and the scheduler recovered it with two `add-stage` control commands ten seconds apart. The first (`execute`) revived the order and was dispatched at index 2. `reduceStageAdded` inserted the second (`verify-ios`) "after the last completed or failed stage", which was still index 1, so it landed at index 2 in front of the running execute. The execute session then completed index 2 (the new verify-ios, never run) and execute at index 3 stayed `running` with no session, holding a concurrency slot for 20 hours.
- Fixes:
  - `stageInsertIndex` (`internal/reducer/order_control.go`) inserts after the last stage that has left `pending` (running, dispatching and review included), so new stages go in front of the stages still to run and never in front of a busy one.
  - `stage_completed` now carries `attempt_id` and `session_id`, and `dispatchedStageIndex` (`internal/reducer/reducer.go`) credits `stage_completed` / `stage_failed` to the unfinished stage that holds the attempt, whatever its index now is.
  - `controlAddStage` builds the stage the way promotion does: `skill` defaults to the task key (promotion sets `Skill: do`) and `extra_prompt` is accepted. Without the skill the cook prompt had no `Use Skill(...)` line, and the scheduler's `extra_prompt` was silently dropped.
  - Safety net: `reconcileOrphanedStages` runs every cycle and emits `stage_reset` for any dispatching/running stage with no cook at that index and no adopted session. Dispatch records the cook in the same step that marks the stage busy, so a busy stage without a cook will never finish. Startup reconcile uses the same code (`resetStagesWithoutSession`).
- A reset and re-dispatch at the same index reuses the attempt ID (`<order>-<index>-attempt-<n>`), so `dispatch_completed` overwrites the reset attempt in place.
- Regression tests: `TestAddStageWhileAddedStageRunsKeepsDispatchedIndex`, `TestCycleResetsRunningStageWithNoSession` (loop), `TestRetriedOrderKeepsDispatchedStageIndex`, `TestStageResultCreditsTheStageHoldingItsAttempt` (reducer).

See also [[codebase/failed-target-auto-repair-for-requeued-orders]], [[codebase/scheduler-active-order-amendments]], [[codebase/adopted-session-reconciliation]], [[principles/make-operations-idempotent]]
