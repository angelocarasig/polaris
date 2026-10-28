Back to [[index]]

# Stage Sessions Come From Canonical Attempts

A stage's session link (issue page "latest agent", workpad durations, proof chips) is read from the stage's last attempt in canonical state, never from the loop's in-memory `RecentHistory`. That list is empty after a restart, which made the issue page say "No agent has run" for an order whose 8 stages had all run (ALE-9, plan 121 phase 1).

A stage completed with no attempt never ran, so the reducer marks it **skipped**, not completed. The projection folds a stage that ended without a run of its own (failed, skipped, cancelled) into the next stage with the same task key and review round, as that stage's earlier attempts.

See [[archive/plans/121-driver-pipeline/phase-01-truthful-issue-page]] and [[codebase/add-stage-must-not-shift-dispatched-stages]].
