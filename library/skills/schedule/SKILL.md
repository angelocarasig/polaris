---
name: schedule
description: Orders scheduler. Reads .polaris/state/mise.json, writes .polaris/state/orders-next.json. Schedules work orders based on backlog state, plan phases, session history, and task type schedules. Triggers when orders are empty, after backlog changes, when the loop re-evaluates, or when /schedule is invoked.
schedule: "When orders are empty, after backlog changes, or when session history suggests re-evaluation"
---

# Schedule

Read `.polaris/state/mise.json`, write `.polaris/state/orders-next.json`.
The loop atomically promotes `orders-next.json` into `orders.json` — never write `orders.json` directly.
Use `polaris schema mise` and `polaris schema orders` as the schema source of truth.

Operate fully autonomously. Never ask the user to choose or pause for confirmation.

## One Plan at a Time

This is the cardinal scheduling rule. Pick the highest-priority plan with remaining phases and schedule all of them. Do not spread work across multiple plans — finishing one plan end-to-end produces shippable results; advancing many plans one phase each produces nothing usable. If the current plan is blocked, idle (empty orders) rather than context-switching to a different plan. Exception: infrastructure orders can run alongside a plan's phases.

## Orders Model

**One tracker issue = one order = one branch = one PR.** Output is `{orders: [...]}`. Each order is a pipeline of stages that run one at a time, in order, in the order's own worktree, and commit to the order's branch. Polaris opens a draft PR after the first commit and pushes after each stage. When the last stage finishes, the order goes to review: the PR carries every stage's commits and proof.

Each stage has a `do` field (a task key from `task_types` in mise). Stages never run in parallel.

## Delivery Pipeline

Compose every issue order from these stages, in this order:

| # | `do` | Include when |
|---|------|--------------|
| 1 | `plan` | The issue's `labels` contain `needs-plan` and it has no `plan` field |
| 2 | `execute` | Always. One stage per remaining plan phase, or one stage for an unplanned issue |
| 3 | `verify-ios` | `polaris proof config --json` shows a non-null `ios` (the project has `[proof.ios]`) |
| 4 | `test-proof` | Always |
| 5 | `docs` | Always |
| 6 | `quality` | Always |
| 7 | `reflect` | Always. Its brain notes are committed on the order branch, so they're reviewed in the same PR |

Run `polaris proof config --json` once per schedule run to decide on `verify-ios`.

**Never schedule `revise`, `land` or `resolve`.** They aren't in `task_types`: Polaris adds them itself when a reviewer requests rework, approves, or the branch stops rebasing cleanly. Proof stages (`verify-ios`, `test-proof`, `docs`, `quality`) re-run automatically after each rework round.

## Which Issues to Schedule

Schedule from the `backlog` array in mise. Each item is one tracker issue.

**`mise.json` is the source of truth for the backlog.** Don't re-derive it from `.polaris/todos.md`, `tracker-local.json` or the tracker itself. The local tracker keeps a cancelled issue's box unchecked (`[ ]`) in `todos.md` and records the cancellation only in `tracker-local.json`, so an open-looking line there can be an issue that's gone from the backlog. If an issue isn't in `backlog`, don't schedule it.

Backlog items always have `id`, `title` and `state` (`todo`, `in_progress`, `in_review`, `merging`, `rework`, `blocked` or `other`; done and cancelled issues are left out). They may also have `tracker_id`, `description`, `labels`, `priority`, `blocked_by`, `url`, `plan` and `meta`. The local tracker (`.polaris/todos.md`) fills `labels` from `#tags` (without the `#`), `plan` from plan links, and `meta.section` and `meta.estimate`. Treat every field as useful context.

- **The order `id` is the issue `id`, exactly** (a string such as `"42"` or `"ENG-123"`). No prefixes, suffixes or slugs: Polaris links the order to its tracker issue through this ID.
- **Skip blocked issues:** any item with a non-empty `blocked_by`, or with state `blocked`. Schedule it once its blockers are gone.
- **Never amend `in_review` or `landing` orders.** Leave out every item in state `in_review`, `merging` or `rework`: the reviewer and Polaris own those orders now, and the reducer ignores amendments to them.
- **`todo` items** get a new order. **`in_progress` items** already have one; re-proposing the same ID amends its not-yet-started stages, so include it only to change its remaining pipeline on purpose. Leaving an order out of `orders-next.json` never removes it.

**Items with plans:** When a backlog item has a `plan` field (a relative path like `.polaris/brain/plans/29-foo/overview.md`), read the plan overview and phase files. Add one `execute` stage per remaining unfinished phase (each unchecked `- [ ]` item), in phase order, then the proof stages. Populate `order.plan` with the plan path(s). Use `extra_prompt` on each execute stage to inject the phase brief and any cross-phase dependencies.

**Items labelled `needs-plan`:** start the pipeline with a `plan` stage. Give the `execute` stage after it an `extra_prompt` telling it to implement the plan the previous stage wrote under `.polaris/brain/plans/`. The plan lands in the same PR as its implementation.

**Other items:** a single `execute` stage, using the item's title and description as the prompt context, then the proof stages.

## Infrastructure and Standalone Orders

Orders that serve no single issue (shared infrastructure, maintenance, brain upkeep) use a descriptive slug `id` (for example `"infra-shared-types"` or `"meditate-2026-11-29"`) that can't collide with an issue ID. They have no tracker issue, so they cause no tracker effects: nothing is claimed, moved or marked done. They still go through the normal delivery path: their own branch, PR and review.

- **Shared infrastructure:** when several plans depend on common infrastructure (shared types, utilities, base packages), propose an infra order before the plan's phases, with the same pipeline from `execute` on.
- **Meditate:** schedule a standalone single-stage `meditate` order when its `schedule` hint in `task_types` says so. Its brain changes are reviewed in their own PR.

## Follow-Up and Standalone Stages

Each task type's `schedule` field describes when and how to schedule it — as a follow-up stage within an order, as a standalone order, or both. Read these hints from `task_types` in mise; for the stages in the delivery pipeline, the table above sets their order.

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

Don't react mechanically to every event. Use judgment: a single stage failure in a long pipeline is normal; three consecutive failures of the same order suggests a deeper problem.

## Scheduling Heuristics

- **Cheapest mode**: Prefer the lowest-cost provider/model that can handle the task.
- **Reasoned placement**: Place every order by a named rule or principle. Say which in your session output, not in the order.
- **Timebox failures**: If an item has failed 2+ times in `recent_history`, deschedule or split it.

## Model Routing

See [references/model-routing.md](references/model-routing.md) for model selection, including a default per pipeline stage.

## Runtime Routing

Always set `"runtime": "process"` on all stages. Delivery orders run only on the `process` runtime. Always include `"runtime"` on scheduled stages so dispatch routing is explicit.

## Output

Write valid JSON to `.polaris/state/orders-next.json` matching `polaris schema orders`.

**`rationale` is for the reviewer.** It becomes the Summary of the order's PR and of its Polaris review page, and the cook reads it as context. Write one or two sentences on what the order delivers and why it matters, from the issue's title and description. Leave scheduling mechanics out of it: priority, blockers, pipeline shape, proof config and model choice.

- Good: `"Adds a --dry-run flag to polaris migrate that prints the planned moves without touching files, so users can check a migration first."`
- Bad: `"small single-concern item; standard delivery pipeline, no verify-ios since proof.ios is null; sonnet per cheapest-mode"`

See [references/examples.md](references/examples.md) for order JSON examples and `extra_prompt` field usage.

## Principles

- [[cost-aware-delegation]]
- [[foundational-thinking]]
- [[subtract-before-you-add]]
- [[never-block-on-the-human]]
- [[guard-the-context-window]]
