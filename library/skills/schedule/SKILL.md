---
name: schedule
description: Orders scheduler. Reads .polaris/state/mise.json, writes .polaris/state/orders-next.json. Picks which backlog issues get orders, each run by a driver, based on backlog state, plans and session history. Triggers when orders are empty, after backlog changes, when the loop re-evaluates, or when /schedule is invoked.
schedule: "When orders are empty, after backlog changes, or when session history suggests re-evaluation"
---

# Schedule

Read `.polaris/state/mise.json`, write `.polaris/state/orders-next.json`.
The loop atomically promotes `orders-next.json` into `orders.json` — never write `orders.json` directly.
Use `polaris schema mise` and `polaris schema orders` as the schema source of truth.

Operate fully autonomously. Never ask the user to choose or pause for confirmation.

## One Plan at a Time

This is the cardinal scheduling rule. Pick the highest-priority plan with unfinished issues and schedule those issues. Do not spread work across multiple plans: finishing one plan end-to-end produces shippable results; advancing many plans a little each produces nothing usable. If the current plan is blocked, idle (empty orders) rather than context-switching to a different plan. Exception: infrastructure orders can run alongside a plan's issues.

## Orders Model

**One tracker issue = one order = one branch = one PR.** Output is `{orders: [...]}`. Every order has one stage, `{"do": "drive", "runtime": "process"}`: Polaris starts a driver for it that runs the whole pipeline. You decide **which** issues get orders and in what order, never how they are built. When the driver finishes, the order goes to review.

**Never schedule `land` or `resolve`.** Polaris adds them itself when a reviewer approves or the branch stops rebasing cleanly, and re-enters the driver when a reviewer asks for rework.

## Which Issues to Schedule

Schedule from the `backlog` array in mise. Each item is one tracker issue.

**`mise.json` is the source of truth for the backlog.** Don't re-derive it from `.polaris/todos.md`, `tracker-local.json` or the tracker itself. The local tracker keeps a cancelled issue's box unchecked (`[ ]`) in `todos.md` and records the cancellation only in `tracker-local.json`, so an open-looking line there can be an issue that's gone from the backlog. If an issue isn't in `backlog`, don't schedule it.

Backlog items always have `id`, `title` and `state` (`todo`, `in_progress`, `in_review`, `merging`, `rework`, `blocked` or `other`; done and cancelled issues are left out). They may also have `tracker_id`, `description`, `labels`, `priority`, `blocked_by`, `url`, `plan` and `meta`. The local tracker (`.polaris/todos.md`) fills `labels` from `#tags` (without the `#`), `plan` from plan links, and `meta.section` and `meta.estimate`. Treat every field as useful context.

- **The order `id` is the issue `id`, exactly** (a string such as `"42"` or `"ENG-123"`). No prefixes, suffixes or slugs: Polaris links the order to its tracker issue through this ID.
- **Skip blocked issues:** any item with a non-empty `blocked_by`, or with state `blocked`. Schedule it once its blockers are gone.
- **Never amend `in_review` or `landing` orders.** Leave out every item in state `in_review`, `merging` or `rework`: the reviewer and Polaris own those orders now, and the reducer ignores amendments to them.
- **`todo` items** get a new order. **`in_progress` items** already have one; leave them out. Leaving an order out of `orders-next.json` never removes it.

**Items with plans:** when a backlog item has a `plan` field (a relative path like `.polaris/brain/plans/29-foo/overview.md`), put it in `order.plan` so the driver reads it. Say in `extra_prompt` which parts are unfinished, if the plan shows it.

## Infrastructure Orders

An order that serves no single issue, such as shared infrastructure several issues depend on, uses a descriptive slug `id` (for example `"infra-shared-types"`) that can't collide with an issue ID. It has no tracker issue, so it causes no tracker effects: nothing is claimed, moved or marked done. It still gets its own driver, branch, PR and review.

**Nothing to schedule:** When no backlog items are actionable (all blocked, all in review, all done, etc.), still write `orders-next.json` with an empty orders array (`{"orders":[]}`). This signals to the loop that scheduling ran but found nothing — preventing hot-loop re-spawns.

## Messages Between Turns

Your session stays open after each turn. The loop sends you a new message when something needs your judgment:

- `[brief_changed]`: backlog items that no order covers were added or changed (for example, a new issue was filed). Re-read `mise.json` from scratch, since your earlier read is stale, and write `orders-next.json` again, with `{"orders":[]}` if nothing is actionable.
- `[stage_failed]`, `[stage_message]`, `[dispatch_failed]` and similar: an order's stage reported something. Decide whether recovery is needed.

## Recent Events

The mise brief includes a `recent_events` array — lifecycle events emitted by the loop since the last schedule run. These are context for your scheduling decisions, not commands. See [references/events.md](references/events.md) for the full event type catalog (internal and external).

### Using Events for Scheduling

Events are context, not commands. Consider them alongside backlog state and session history when deciding what to schedule:

- After `stage.failed` or `order.failed` — consider whether the failure needs a debugging order, or if the item should be retried with a different approach.
- After `order.completed` — only orders that skip review fire it. A delivery order goes to review when its last stage finishes, so follow its issue's tracker `state` instead (`in_review`, `merging`, then gone from the backlog once done); items it blocked become schedulable when their `blocked_by` clears.
- After `promotion.failed` — your previous `orders-next.json` was rejected; read the reason and don't repeat the mistake.
- After `bootstrap.completed` or `bootstrap.exhausted` — the schedule skill was restored, or needs manual repair; nothing to schedule for it.
- After external events like `ci.failed` — consider scheduling an investigation or fix order if it seems actionable.
- After `registry.rebuilt` — new task types may be available; check `task_types` for scheduling opportunities.

Don't react mechanically to every event. Use judgment: one failed driver can be a fluke; three consecutive failures of the same order suggest a deeper problem.

## Scheduling Heuristics

- **Reasoned placement**: Place every order by a named rule or principle. Say which in your session output, not in the order.
- **Timebox failures**: If an item has failed 2+ times in `recent_history`, deschedule or split it.

## Output

Write valid JSON to `.polaris/state/orders-next.json` matching `polaris schema orders`.

**`rationale` is for the reviewer.** It becomes the Summary of the order's PR and of its Polaris review page, and the driver reads it as context. Write one or two sentences on what the order delivers and why it matters, from the issue's title and description. Leave scheduling mechanics out of it: priority, blockers, pipeline shape, proof config and model choice.

- Good: `"Adds a --dry-run flag to polaris migrate that prints the planned moves without touching files, so users can check a migration first."`
- Bad: `"small single-concern item; standard delivery pipeline, no pilot since proof.ios is null; one drive stage per the skill"`

See [references/examples.md](references/examples.md) for order JSON examples and `extra_prompt` field usage.

## Principles

- [[cost-aware-delegation]]
- [[foundational-thinking]]
- [[subtract-before-you-add]]
- [[never-block-on-the-human]]
- [[guard-the-context-window]]
