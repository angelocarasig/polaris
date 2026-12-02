# Scheduling

The polaris loop decides what work to do, when to do it, and which agent handles it. The scheduler is itself a [skill](/concepts/skills). It reads project state, evaluates skills with `schedule` fields, and writes work orders.

One tracker issue is one order, one branch and one PR. Every stage of an order commits to that branch, and nothing merges into `main` until you approve the PR.

## The Polaris loop

Each cycle follows this sequence:

1. **Brief.** Polaris gathers current project state into a mise (short for _mise en place_, a French culinary term which means "putting in place"). This snapshot includes the backlog from the [tracker](/concepts/tracker), active agents, recent history, available capacity, and registered schedulable skills.
2. **Schedule.** The scheduling agent reads the mise and decides what to work on next. It writes decisions as orders to `.polaris/state/orders-next.json`.
3. **Validate.** Polaris validates the new orders against the skill registry and promotes them into its state.
4. **Dispatch.** For each order's next pending stage, Polaris spawns an agent session in the order's worktree.
5. **Execute.** The agent reads the skill prompt, does the work and commits to the order branch.
6. **Deliver.** Polaris pushes the branch and keeps the order's PR up to date. When the last stage finishes, the order goes to review.

The polaris loop runs continuously and reacts to file changes: when `orders-next.json` or `control.ndjson` changes on disk, Polaris runs a cycle immediately. Between cycles it polls the tracker and GitHub for review decisions.

## Mise en place

Before each scheduling decision, Polaris builds a mise (a snapshot of everything the scheduler needs). Written to `.polaris/state/mise.json`, it contains:

| Section          | Contents                                                                    |
| ---------------- | --------------------------------------------------------------------------- |
| `backlog`        | Tracker issues that are neither done nor cancelled, with their state        |
| `active_summary` | Running agents grouped by skill, status, and runtime                        |
| `resources`      | Total agent capacity and available slots                                    |
| `recent_history` | Outcomes of recently completed sessions                                     |
| `recent_events`  | Loop and external [events](/concepts/events) since the last schedule run    |
| `task_types`     | All skills with `schedule` fields and their triggers                        |
| `routing`        | Default provider/model configuration and available runtimes                  |
| `warnings`       | Issues the scheduler should know about (stale config, failed registries)    |

Because the mise is plain JSON, you can inspect it directly to see exactly what the scheduler sees. `polaris schema mise` prints its full schema.

## Orders

An order is a unit of work with one or more stages. The scheduling agent writes orders to `.polaris/state/orders-next.json`. The order `id` is the tracker issue's ID, exactly: that's how Polaris links the order to its issue, branch and PR.

```json
{
  "id": "42",
  "title": "Fix login timeout bug",
  "rationale": "Fixes logins timing out after 30 seconds on slow networks, which locked users out in production.",
  "stages": [
    {
      "do": "execute",
      "prompt": "Fix the login timeout bug described in issue 42",
      "with": "claude",
      "model": "claude-opus-5-5"
    }
  ]
}
```

| Field       | Description                            |
| ----------- | -------------------------------------- |
| `id`        | The tracker issue ID                   |
| `title`     | Human-readable summary                 |
| `rationale` | What the order delivers and why, for the reviewer; the PR's Summary |
| `plan`      | Optional list of linked plan paths     |
| `stages`    | Pipeline of stages to execute          |

`polaris schema orders` prints the full schema.

## Stages

A stage is a single step within an order.

| Field          | Description                                     |
| -------------- | ----------------------------------------------- |
| `do`           | Which task type to run                          |
| `prompt`       | Instructions for the agent                      |
| `with`         | Agent provider for this stage                   |
| `model`        | Model to use                                    |
| `runtime`      | Where to run. Delivery orders need `process`    |
| `extra_prompt` | Supplemental instructions for the cook          |

The loop manages stage status itself (pending, dispatching, running, review, completed, failed, skipped, cancelled). The scheduler does not write status fields.

### Composition

Stages run one at a time, in order, all in the order's worktree. Each stage starts from the commits the previous one left on the branch, so one stage's output feeds the next. Polaris commits anything a stage leaves uncommitted when it ends.

```json
{
  "stages": [
    { "do": "implement", "with": "codex", "model": "gpt-5.4" },
    { "do": "tests", "with": "claude", "model": "claude-sonnet-5-5" },
    { "do": "review", "with": "claude", "model": "claude-opus-5-5" }
  ]
}
```

Each stage can use a different provider and model. In this example a coding model does the implementation, then cheaper and stronger models prove and review it. The scheduler decides these assignments when writing orders.

The shared skills library's `schedule` skill writes one stage instead: `drive`. Polaris runs an order's stages as the scheduler wrote them, so a project with its own pipeline keeps it. The driver runs on Claude Opus and works through a pipeline of role agents (gather, design review, teacher and student pairs, audit and code review, verification, docs and chronicle) with `polaris agent`, then finishes with `polaris order ready`.

### Proof

Proof stages register what they produce with `polaris proof add`: a demo video and screenshots, test results, a docs summary, a quality note. Polaris builds the PR description from that proof and attaches the media to the PR, so the reviewer sees evidence, not only a diff. Media stays under `.polaris/state/proof/` and is never committed.

### Routing

Each stage specifies a provider, model, and runtime. The scheduler can route different stages to different configurations:

- Run analysis on a powerful model, then run tests on a cheaper one
- Match the model to the task: a coding model for implementation, a reasoning model for review

Default routing comes from `.polaris/config.toml`:

```toml
[routing.defaults]
provider = "claude"
model = "claude-opus-5-5"
```

The scheduling agent can override defaults per stage when writing orders. See [Runtimes](/concepts/runtimes) for where stages execute.

## From review to merge

When an order's last stage finishes, Polaris publishes the PR body, attaches the proof, marks the PR ready and moves the issue to In Review. The order is now `in_review`: neither running nor finished. What happens next depends on the tracker state you set (see [Modes](/concepts/modes) and [Tracker](/concepts/tracker#review-decisions)):

- **Approve** (`merging`): Polaris adds a `land` stage. It rebases the branch onto its base, re-runs the checks, waits for CI, refuses while a review thread is unresolved, and squash-merges. Polaris marks the order done only when GitHub reports the PR merged.
- **Request changes** (`rework`): Polaris adds a stage for the review round that addresses the PR comments on the same branch: a new `drive` stage for a drive order, whose driver turns the comments into requirements, or a new run of the order's first work stage otherwise. The proof stages run again, then the PR returns to review.
- **Close**: Polaris closes the PR and cancels the order.

A drive order's driver stays open, idle, while the order is in review. Steering it from the issue page sends the order back to work in a new review round, run by that same session with its whole conversation; no PR comment is needed, so this works for a held order too, and Request changes on an order with no PR does the same. The driver runs `polaris order ready` again to return the order to review. A rework or a re-prove runs in the open driver as well. Polaris ends the driver once the order is done; an order already in review whose driver ended resumes the driver's conversation in a new session when steered. A held order with no PR finishes when you mark its issue done.

The `drive`, `land` and `resolve` skills have a `stage_kind` instead of a `schedule:` field, so the scheduler doesn't see them as task types. Polaris adds `land` and `resolve` itself; `drive` is the one stage the shared `schedule` skill writes.

### When `main` moves

When the base branch advances, Polaris rebases every open order onto it. An order that already has proof re-runs its proof stages, so you never review proof of code that no longer matches the base. A drive order has no proof stages: when the rebase changes code under its proof, Polaris adds a `drive` stage in the same review round, "re-prove after rebase", whose driver runs the verifiers again and finishes with `polaris order ready`. If the rebase conflicts, Polaris adds a `resolve` stage that rebases by hand, keeps both sides' intent and records how it resolved each conflict.

## Agent concurrency

Multiple orders run in parallel, each in its own worktree under `.polaris/worktrees/`. The `max_concurrency` setting controls how many orders (tickets) run at once, 3 by default. An order's role agents don't count toward it; each order runs at most 5 live agents:

```toml
[concurrency]
max_concurrency = 3
```

Stages within one order never run in parallel, so concurrency is across orders. A failed order keeps its branch, PR and tracker link; `requeue` resumes it on the same branch.
