# Minimal Example

The smallest Polaris setup: one schedule skill, one execute skill and a two-item backlog. Each backlog item becomes one order, one branch and one PR.

## What's Here

```
.polaris/config.toml                # Mode, routing defaults, skill paths
.polaris/.gitignore                 # Keeps state/ and worktrees/ out of git
.polaris/skills/schedule/SKILL.md   # Reads the backlog, writes orders
.polaris/skills/execute/SKILL.md    # Implements an issue and commits
.polaris/todos.md                   # Local tracker backlog with two items
```

## How It Works

1. Polaris starts and finds no orders, so it runs the **schedule** skill.
2. The scheduler reads the backlog from `.polaris/state/mise.json` and writes one order per unchecked item.
3. Each order gets its own branch and worktree. The **execute** stage implements the item and commits.
4. With a github.com remote, Polaris pushes the branch and opens a PR. The order then waits in review.
5. You approve or request rework from the review page in the web UI. On approval, the library `land` skill merges the PR.

Approval and conflicts run the `land` and `resolve` skills from the shared library; rework runs this example's own work stage again with your comments. Run `polaris skills install --from <polaris checkout>/library/skills` once to link them into `~/.polaris/skills`, which this config searches after `.polaris/skills`.

## Running

```sh
polaris start
```

Open the web UI (default `localhost:3000`) to watch progress and review each PR.
