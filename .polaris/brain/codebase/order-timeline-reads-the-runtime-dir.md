Back to [[index]]

# Order Timeline Reads the Runtime Dir

`polaris order timeline` (`internal/timeline`) is the chronicler's evidence. It only reads files, so it works in an agent session with no loop running:

- `state.snapshot.json`: agents with attempts, stages, simulator leases, the effect ledger. There is no persisted canonical event log, only this snapshot.
- `sessions/<id>/`: `meta.json` (model, `total_cost_usd`), `canonical.ndjson` (timestamps, actions, `result` cost), `events.ndjson` (steers are `action` events with `tool: user`; any event type containing "deny"/"deni" is an enforcement denial).
- `control-ack.ndjson`: acks now carry `order_id`, `agent_id`, `target`, `caller`. Older acks lack them and can't be attributed, except sim acks (clone name holds `-<order>-`) and spawns (result has `order_id`).
- `orders/<order>/loop.ndjson`: the loop's `slog` warnings that name an `order` (tee'd by `orderRecordHandler`, written only when the order dir exists) and reattaches after a restart. Before this, loop warnings went only to stderr.
- `loop-events.ndjson` (capped at 200 lines), `orders/<order>/log.md`.

- `sessions/<id>/raw.ndjson`: the provider's stream, with every tool call's input and output (`tool_use`/`tool_result`), `tool_progress` heartbeats and each turn's `num_turns`. The timeline replays every call through the hook's rules (`enforce.Replay`, same functions as the hook, leases rebuilt from acks + snapshot + clone-name/UDID pairs in outputs) so breaches show for runs before the hook existed; it also reads test totals, 10-minute cut-offs, sleeps, false stalls and failed `polaris` commands from it.

**Findings** (`findings` in the JSON, `## Findings` first in markdown) give every problem an ID (`breach-N`, `verify-N`, `wait-N`, `run-N`, `stall-N`, `model-N`). The chronicle skill's `check-report.sh report.md timeline.json` fails on any ID the report does not name, and on `### Role breaches` `None.` while breach findings exist. ALE-1's chronicler wrote "Role breaches: None" because the timeline then only read `enforce.ndjson`.

Gotchas:
- A UDID no lease was ever seen with is not counted as a simulator breach: the record may just not show the caller's own clone's UDID.
- Agent-folder source files are dated by mtime; on a copied runtime dir that is the copy time.
- Explained total changes: only log text with total/gap/fewer/differ/scheme/test plan/baseline between two accepts counts.
- A requeue replaces the drive stage's attempts. The dropped run's sessions are found by the stage session ID prefix (`<order>-<hash>-`) and shown as "earlier run".
- A running session reports no cost until its turn's `result`. `completed_at` on a running attempt can be stale (from before the requeue), so the session's end is its last event.
- Active vs idle: time after a waiting action (agent watch, job wait, sim acquire, `sleep N`) or after a `result` is idle. Gaps are 5+ minutes with no event from any source, listed with each open session's last action.

Test: `TestTimelineOfAFixtureOrder` builds a runtime dir covering every section; `record_test.go` (`buildRecordFixture`, an ALE-1-like order with raw.ndjson) covers the record-derived sections.

See [[codebase/stage-sessions-come-from-canonical-attempts]], [[codebase/control-file-appends-take-the-lock]].
