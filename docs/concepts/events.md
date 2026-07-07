# Events

Events are how the polaris loop tracks what happened and how external systems feed information into Polaris. The scheduler reads recent events alongside backlog state and decides how to react.

Polaris emits internal events automatically (stage completed, order failed, orders rejected). You can inject your own events from CI pipelines, deploy scripts, monitoring tools, or anything else.

## Emitting events

Use the CLI to send an event into the polaris loop:

```bash
polaris event emit <type> [--payload <json>]
```

The type can be any string. The payload is optional JSON with whatever context is relevant.

```bash
# CI pipeline failed
polaris event emit ci.failed --payload '{"build_url": "https://ci.example.com/123", "reason": "tests failed"}'

# Deploy completed
polaris event emit deploy.completed --payload '{"env": "prod", "version": "v1.2.3"}'

# Flaky test detected
polaris event emit test.flaky --payload '{"test": "test_login_timeout", "failures": 3}'
```

Events append to `.polaris/state/loop-events.ndjson`. The next time Polaris builds the mise, recent events appear in the `recent_events` array for the scheduler to read.

## Internal events

The polaris loop emits these automatically:

| Event type | When |
| --- | --- |
| `stage.completed` | A stage finished successfully |
| `stage.failed` | A stage failed |
| `order.completed` | An order finished without going to review (an order that changed nothing). Delivery orders go to review instead |
| `order.failed` | An order failed terminally |
| `order.dropped` | An order was removed (task type no longer registered) |
| `order.requeued` | A failed order was reset for another attempt |
| `schedule.completed` | A schedule run finished |
| `registry.rebuilt` | The skill registry changed (skills added or removed) |
| `bootstrap.completed` | The bootstrap order restored a missing schedule skill |
| `bootstrap.exhausted` | Bootstrapping the schedule skill failed too many times |
| `promotion.failed` | Polaris couldn't accept the scheduler's last `orders-next.json` |

## How the scheduler uses events

Events flow into the mise as context, not commands. The scheduler reads them and uses judgment:

- After `stage.failed`: does this need a debugging order, or should it retry with a different approach?
- After `order.completed`: is there follow-up work? Related items that were blocked?
- After `promotion.failed`: fix the orders it wrote last time.
- After a custom `ci.failed`: maybe schedule an investigation order.

There is no mechanical trigger matching. The scheduler is an agent. It reads the events, reads your schedule skill instructions, and decides what to do. You can influence its behavior by writing guidance in your `schedule` skill about how to react to specific event types.

## Session events

Events can also target a specific agent session:

```bash
polaris event emit stage_message --session <session_id> --payload '{"message": "Implementation complete"}'
```

Session events write to the session's own event log under `.polaris/state/` instead of the loop event log. These are used for agent-to-loop communication during a running stage. Agents run with `POLARIS_SESSION_ID` set, and `polaris` always writes to the main project's state, even when called from a worktree.

## Retention

The loop event log keeps the last 200 records. The mise brief includes up to 50 events since the last scheduling run. Older events are trimmed automatically.
