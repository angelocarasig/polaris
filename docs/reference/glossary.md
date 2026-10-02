# Key Terms

Quick reference for terms used throughout the Polaris docs.

## Brain

A directory of markdown files (`.polaris/brain/`) committed to your repo, for your own sessions: principles, decisions and plans. Delivery orders neither read it for lessons nor write it; their lessons become checks. Compatible with [Obsidian](https://obsidian.md) vaults. Optional. See [Brain](/concepts/brain).

## Delivery order

An order whose stages change files. It runs on its own branch and worktree, opens a PR, and waits in review when its stages finish. Every order the library `schedule` skill writes is a delivery order.

## General skill

A skill without a `schedule` field. General skills are invoked directly by agents during execution rather than triggered automatically by the scheduler. Examples: `commit`, `review`, `debugging`.

## Land

The stage Polaris adds when you approve a PR. The `land` skill rebases the branch onto its base, re-runs the checks, waits for CI and squash-merges. Polaris marks the order done only when GitHub reports the merge.

## Mise

Short for _mise en place_. The project snapshot the scheduler reads before scheduling: the backlog, active orders, recent session history, and project context. Stored at `.polaris/state/mise.json`.

## Orders

Work assignments written by the scheduler, one per tracker issue. Each order has one or more stages that execute sequentially on the order's branch. The scheduler writes them to `.polaris/state/orders-next.json`. See [Scheduling](/concepts/scheduling#orders).

## Proof

Evidence a stage registers with `polaris proof add`: a demo video, screenshots, test results, a docs summary or a quality note. Polaris builds the PR description from it. Proof stages re-run after each rework round and rebase, so proof always matches the code under review. A drive order re-runs its verifiers instead: after a rebase that changes code under its proof, Polaris adds a "re-prove after rebase" `drive` stage in the same round.

## Review round

One pass of review on an order's PR. Requesting changes starts a new round: a new `drive` stage for a drive order, or a new run of the order's first work stage, then the proof stages again.

## Routing

The system that decides which agent provider and model handle each task. The scheduler assigns routing per stage when writing orders. Default provider and model are configured in `.polaris/config.toml`. See [Configuration](/reference/configuration#routing).

## Schedule field

The `schedule:` field in a skill's YAML frontmatter. A natural-language description of when the skill should fire. The scheduler reads it and decides when conditions are met. Skills with a `schedule:` field run autonomously in the polaris loop. Skills without one are [general skills](#general-skill).

## Scheduler

The agent that reads the [mise](#mise), evaluates the backlog, and writes [orders](#orders). The scheduler never touches code. It only decides what to work on and who does it.

## Skill

A markdown file (`SKILL.md`) that teaches an agent how to do something. The body is a prompt. The frontmatter is metadata. Skills are all you need to extend Polaris. See [Skills](/concepts/skills).

## Stage kind

The `stage_kind:` frontmatter field: `work`, `proof`, `drive`, `land` or `resolve`. It tells Polaris a skill's role in delivery. See [Skills](/concepts/skills#the-stage-kind-field).

## Stages

Steps within an order that execute sequentially. With the shared library, an order has one stage, `drive`, whose driver runs the pipeline through role agents. See [Scheduling > Stages](/concepts/scheduling#stages).

## Tracker

Where the backlog lives: `.polaris/todos.md` (the local tracker) or Linear. Tracker states also carry review decisions: Merging approves a PR, Rework sends it back. See [Tracker](/concepts/tracker).

## Worktree

A git worktree. Each order gets its own worktree under `.polaris/worktrees/`, on its own branch, so concurrent orders never conflict. Polaris removes it when the order ends.
