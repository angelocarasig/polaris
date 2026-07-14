# Persistent Scheduler Wakes on Backlog Change

- Symptom (gate 53): an issue created while the scheduler session was alive was never scheduled. The scheduler had finished its turn (`{"orders":[]}`) and sat waiting on stdin.
- Root cause: the scheduler session is persistent by design (`monitor.isPersistentSchedulerSession` keeps it `running` after a result), so its schedule order stays live. `ensureScheduleIfNeeded` injects a schedule order on a mise change only when no schedule cook and no schedule order exist, so a live scheduler was never told about new work.
- Fix: `wakeIdleScheduler` (`loop/schedule_wake.go`) runs each cycle. It fingerprints the backlog items no live or failed order covers, and when one is new or changed, holds for `schedulerWakeDebounce`, then sends a `[brief_changed]` user turn once `AgentController.Idle()` reports the turn is over. It never interrupts a turn.
- Don't lose a wake: the send runs off the loop goroutine and reports on `schedulerWakeResults`; the baseline moves only on a successful report, a failure retries after another debounce, and only one send is in flight. `claudeController` joins messages queued during a turn into one user turn, so a forwarded failure and a wake can't overwrite each other.
- Not a hot loop: the baseline updates once the message is sent, so an unchanged backlog, the scheduler's own orders, and tracker-state moves of covered issues send nothing.
- Don't key it on `miseChanged`: that flips on every loop event (`recent_events`, `active_summary`).
- Tests: `loop/schedule_wake_test.go`.

See also [[codebase/scheduler-steer-alias-prefers-live-session]], [[codebase/schedule-bootstrap-hot-loop]]
