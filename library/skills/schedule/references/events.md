# Event Types

## Internal Events

The loop appends these to `.polaris/state/loop-events.ndjson`. Mise's `recent_events` holds the ones after the latest `schedule.completed`, at most 50.

| Event type | Meaning |
|------------|---------|
| `stage.completed` | A stage finished successfully (order ID, stage index, task key, and the stage's message if it sent one) |
| `stage.failed` | A stage failed (includes the reason) |
| `order.completed` | An order finished without going to review (loop-control orders, orders that changed nothing). Delivery orders go to review instead |
| `order.failed` | An order failed terminally |
| `order.dropped` | An order was removed because its task type is no longer registered |
| `order.requeued` | A failed order was reset and re-queued for another attempt |
| `schedule.completed` | A schedule run finished. It is the watermark for `recent_events`, so you rarely see one |
| `registry.rebuilt` | The skill registry was rebuilt (skills added or removed) |
| `bootstrap.completed` | The bootstrap order restored a missing schedule skill |
| `bootstrap.exhausted` | Bootstrapping the schedule skill failed too many times; it needs manual repair |
| `promotion.failed` | The loop couldn't promote your last `orders-next.json` (invalid JSON or orders); the reason is in the summary. Fix it in your next output |

## External Events

Users can inject custom events via `polaris event emit <type> [payload]`. These have arbitrary types like `ci.failed`, `deploy.completed`, `test.flaky`, etc. You won't know every possible type — interpret them from context and the summary string.
