# Linear Request Budget

- Symptom (gate 54): after about 40 minutes with 2 orders at `[polling] interval = "15s"`, Linear rate-limited the key for an hour. `tracker_workpad` burned its 5 attempts on the 30s·2^n schedule, and the order's `publish_pr` waited behind it, so ALE-7's PR body went stale.
- Root cause of the volume: the loop cycles every second (`pollInterval`), and every cycle builds the mise brief, which called `ListEligible`. That alone is about 3,600 requests an hour against Linear's 2,500.
- Budget now (2 orders, 15s poll): `ListEligible` reuses its result for `Options.ListInterval` (the polling interval; dropped after a `Transition` or `Create`), about 240/h. The poller's `Get` is one request for all keys, about 240/h. Effects add a few dozen per order lifecycle. Total about 500/h, down from about 3,850/h.
- Per call, measured in `tracker/linear/requests_test.go`: `Get` 1 (page size = number of keys), `Transition` 2 (3 the first time per team, for workflow states), `UpsertWorkpad` 1 when the body changed and 0 when unchanged (2 the first time per issue per process; the comment ID is remembered in memory), `AttachLink` 1, `PrepareBoardURL` 1 once per process (`organization { urlKey }` for a team, the project's `url` for a project) and 0 after it succeeded.
- Startup: `StartTracker` also calls `PrepareBoardURL` for the UI's Linear quick link. A failure only warns and leaves the link out; nothing retries it.
- The transition effect handler doesn't read the issue first: `Tracker.Transition` converges by contract, and the extra read was a third request.
- Complexity counts too: a connection without `first:` costs 50 of its nodes. `issueFields` keeps `labels` and `inverseRelations` at `first: 10`; a 50-issue page drops from about 11,000 points to about 2,300.
- Backoff: `tracker.BackoffUntil(err)` reads `ErrRateLimited.RetryAt` or the client's `UnavailableError.RetryAt`. The executor defers such a failure to that time and counts it in the record's `Deferrals`, not `Attempts`, up to `effectMaxDeferrals` (100). The Linear client itself sends nothing while a backoff lasts.
- Lanes: `effectLaneKey` is order plus lane (`tracker` for `tracker_*`, `delivery` for the rest). Each lane keeps ledger order, so later workpads and transitions never overtake earlier ones. Nothing across lanes depends on completion order: In Review is planned from `pr_published`.
- Tests: `loop/effects_backoff_test.go`, `internal/reducer/effects_test.go` (`TestApplyLedgerEventDeferredRefundsAttempt`).

See also [[codebase/agent-gh-calls-use-gh-repo]]
