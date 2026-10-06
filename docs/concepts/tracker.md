# Tracker

The tracker is where Polaris's backlog lives. Each tracker issue becomes one order, one branch and one PR. The tracker is also where review decisions happen: an issue's state says whether its PR is approved, sent back for rework, or done.

Polaris ships two trackers. The **local tracker** reads `.polaris/todos.md` and needs no setup. The **Linear tracker** reads a Linear team or project. Polaris uses Linear when `[tracker.linear]` names a team or project, and the local tracker otherwise.

## Issue states

Both trackers map their states to the same normalized set. The scheduler sees these in the mise, and Polaris moves issues between them as orders progress.

| State | Meaning | Who sets it |
| --- | --- | --- |
| `todo` | Ready to schedule | You |
| `in_progress` | An order is working on it | Polaris, when the order's first stage starts |
| `in_review` | The PR is ready for review | Polaris, after it publishes the PR |
| `merging` | Approved: land the PR | You (or Polaris in `auto` mode) |
| `rework` | Changes requested in PR comments | You |
| `done` | The PR merged | Polaris, after GitHub reports the merge |
| `cancelled` | Dropped | You, or Polaris when you close a PR from the review page |

`blocked` comes from blocking relations, not a state. The scheduler skips blocked issues until their blockers are done.

Polaris reads the tracker every `[polling] interval` (30 seconds by default), so a state you change in Linear takes effect within one poll. Changes made while Polaris was stopped are picked up on the next start.

## Local tracker

The local tracker reads numbered checkbox lines from `.polaris/todos.md`:

```markdown
# Todos

<!-- next-id: 4 -->

## Backlog

1. [ ] Add a --dry-run flag to the import command #cli ~small
2. [ ] Rework the config loader [[plans/12-config-loader/overview]]
   Indented lines under an item are its description.
3. [x] Write the README
```

- The number is the issue key, and the order ID.
- A checked box is `done`. An unchecked item with no saved state is `todo`.
- `#tags` become labels, `~small`, `~medium` or `~large` is the estimate, and a `[[plans/<id>-<name>/overview]]` link attaches a plan from `.polaris/brain/plans/`.
- The `## ` heading above an item is its section.
- `<!-- next-id: N -->` is the key the next new item takes.

Every other state lives in `.polaris/state/tracker-local.json` as `{"<key>": {"state": "...", "changed_at": "..."}}`. The review page's **Approve** and **Request changes** buttons write `merging` and `rework` there; editing the file does the same. When an order's PR merges, Polaris checks the box.

The **New issue** dialog in the web UI files new items under `## Inbox`.

Items under `## Parked` are left alone: their state is `other`, and Polaris does not schedule them until you move them to another section. Every other section, `## Backlog` included, is scheduled. `polaris issue create --backlog`, which the chronicler uses for cleanup issues, files them under `## Parked`.

## Linear tracker

```toml
[tracker.linear]
team = "ENG"
```

Set `team` (the team key) or `project` (the project slug ID), not both. Polaris schedules issues that have the opt-in label (`polaris` by default) and sit in one of `eligible_states` (`["Todo"]` by default). Every key is in the [configuration reference](/reference/configuration#tracker-linear).

### Setting up Linear

1. Add two custom workflow states to the team: **Merging** and **Rework**. Linear has no state type for them, so they must exist by name. Without them `polaris start` warns, and orders run but can't be approved or sent back.
2. Create a `polaris` label and add it to the issues you want Polaris to work on.
3. Create a personal API key and export it as `LINEAR_API_KEY` (or the variable `api_key_env` names). `polaris start` fails when the key is missing or Linear rejects it.

Polaris maps Linear's conventional state names (Todo, In Progress, In Review, Merging, Rework, Done, Canceled) to the normalized states, then falls back to each state's type. If your workspace uses other names, map them:

```toml
[tracker.linear.states]
merging = "Ready to Merge"
rework = "Changes Requested"
```

### What Polaris writes to Linear

- **State changes**, as in the table above.
- **A workpad comment** on the issue, kept up to date with the order's stages and PR.
- **The PR link**, attached to the issue.

All of these run as retried effects, so a crash or a Linear outage delays them without losing them.

## Review decisions

The review page in the web UI sets tracker states for you:

| Button | Tracker state | What happens next |
| --- | --- | --- |
| Approve | `merging` | Polaris adds a `land` stage, which rebases, re-checks and squash-merges the PR |
| Request changes | `rework` | Polaris posts your comment on the PR, then adds a stage that addresses every comment: a new `drive` stage for a drive order, or a new run of the order's first work stage |
| Close | `cancelled` | Polaris closes the PR and the order ends |

With Linear you can make the same decisions in Linear itself: move the issue to Merging, or to Rework after leaving comments on the PR.

## Scheduling from the tracker

The scheduler never calls the tracker. Polaris reads it into the `backlog` array of `.polaris/state/mise.json` before each schedule run, with each issue's `id`, `title`, `state` and, when present, `description`, `labels`, `priority`, `blocked_by`, `url` and `plan`. See [Scheduling](/concepts/scheduling).
