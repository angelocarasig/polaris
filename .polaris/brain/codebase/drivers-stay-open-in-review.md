Back to [[index]]

# Drivers Stay Open in Review

After `polaris order ready`, the driver's drive stage completes when its turn ends, but its Claude session keeps running, idle, while the order is in review (`loop/review_driver.go`). It ends once the order is done.

- **Parking:** `enqueueTerminalActiveCompletions` completes a steerable driver's stage only once its controller is `Idle()`, and does not kill a ready one (`driverReady`). After the completion, `keepOrEndDriver` parks it in `cooks.reviewDrivers` and emits `driver_parked` (`DriverNode.Open`), or kills it. Parking closes the cook's `released`, so its stage watcher exits: a draining loop waits for watchers to reach 0. Review drivers count against no cap and are not active cooks.
- **The monitor must not see drivers.** It stops any tracked session whose claims say finished, which a driver's every turn end looks like. `monitoredSessionIDs` leaves out steerable drive cooks and review drivers; `liveSessionIDs` keeps them, so reconcile never adopts or orphans them.
- **Next rounds run in it.** `spawnCook` hands a drive stage to `resumeReviewDriver` when the order has a review driver: same session, new attempt, `dispatch_completed` with its ID (the reducer sets the driver back to running, so `DriverReady` is false), and the round's message: the steer, or the stage's `rework round` / `re-prove` prompt. `POLARIS_STAGE_INDEX` in that session is stale, so the Stop hook finds the running drive stage by session.
- **Steers:** `steer` with no running stage falls to `steerOrderDriver`. In review, `review_steered` opens a new round (`synthesizeRound`, issue to In Progress, no PR needed) and the message waits in `cooks.driverSteers` for the dispatch. With no open driver (orders from before this, ALE-1 and ALE-4), the new driver session resumes the last driver's Claude conversation (`resumedDriverRequest`). Request changes on an order with no PR takes the same path. A done order's steer is refused: "order X is done; its driver session has ended".
- **Ending:** `endFinishedReviewDrivers` each cycle, `stopOrderCook`, and review-close: Terminate, then ForceKill after 10 s, and `driver_ended`. A held order with no PR finishes when its issue is marked done (`issue_done_external`), keeping its branch.
- **Restarts:** `reattachReviewDriver` follows an open driver again through its session host, or records it ended when the host is gone.
- **UI:** `driver.open` shows "waiting in review"; `order.done` makes the feed and roster read-only.

Tests: `loop/review_driver_test.go`, `internal/reducer/review_driver_test.go`, `TestStopHookKeepsTheDriverWorkingUntilOrderReady`.

See [[codebase/sessions-outlive-polaris-under-a-session-host]], [[codebase/a-held-pr-keeps-the-order-off-github]].
