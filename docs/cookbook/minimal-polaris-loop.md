# Minimal Polaris Loop

The smallest working Polaris project. Two skills, a backlog, and a config file. This is the "hello world." If you can run this, everything else builds on top of it. The same files are in the repository's [`examples/minimal`](https://github.com/angelocarasig/polaris/tree/main/examples/minimal).

## Project structure

```
.polaris/config.toml
.polaris/.gitignore
.polaris/skills/schedule/SKILL.md
.polaris/skills/execute/SKILL.md
.polaris/todos.md
```

## Configuration

`.polaris/config.toml` sets the mode, the default model and where skills live:

```toml
mode = "supervised"

[routing.defaults]
provider = "claude"
model = "claude-sonnet-5-5"

[skills]
paths = [".polaris/skills", "~/.polaris/skills"]
```

`~/.polaris/skills` is where `polaris skills install` links the shared library. This loop needs two of its skills: `land`, which merges a PR you approve, and `resolve`, which fixes rebase conflicts. When you request changes, the order's own work stage runs again with your comments. Everything else comes from `.polaris/skills/`.

`.polaris/.gitignore` keeps runtime state out of git:

```
state/
worktrees/
```

## The schedule skill

`.polaris/skills/schedule/SKILL.md`:

````yaml
---
name: schedule
description: Reads the backlog from mise and writes one order per new issue.
schedule: "When orders are empty or after backlog changes"
---

# Schedule

Read the `backlog` array in `.polaris/state/mise.json`. Each item is one
tracker issue from `.polaris/todos.md`. Write `.polaris/state/orders-next.json`
with one order for each item in state `todo` that has no order yet.

The order `id` is the issue `id`, exactly. Each order has a single execute stage:

​```json
{
  "orders": [
    {
      "id": "1",
      "title": "the backlog item title",
      "rationale": "one or two sentences on what the change delivers and why",
      "stages": [
        { "do": "execute", "prompt": "the backlog item title and description" }
      ]
    }
  ]
}
​```

Leave out items in any other state. When there is nothing new, write `{"orders": []}`.
````

The scheduler's job is reading. It looks at the backlog, decides what needs doing, and writes structured orders that other skills pick up. It doesn't implement anything itself. Items already in progress or in review belong to Polaris and the reviewer, so it leaves them alone.

## The execute skill

`.polaris/skills/execute/SKILL.md`:

```yaml
---
name: execute
description: Implements a backlog item. Reads the task prompt, makes changes, commits.
schedule: "First stage of every order, to implement the issue"
---

# Execute

Implement the task described in the prompt. You run in the order's own
worktree, on the order's branch. Make the code changes, verify they work,
and commit with a one-line `<type>: <subject>` message. Don't merge or push:
Polaris pushes the branch and opens the PR.
```

The execute skill is the workhorse. It gets a task, makes changes, verifies them, and commits. Each order runs in its own worktree on its own branch, so multiple agents can work in parallel without stepping on each other.

## The backlog

`.polaris/todos.md`:

```markdown
# Todos

<!-- next-id: 3 -->

## Backlog

1. [ ] Add a hello-world CLI command that prints "Hello from Polaris"
2. [ ] Write a README explaining what this project does
```

Numbered checkboxes. This is the local tracker: each number is an issue ID. When an order's PR merges, Polaris checks the box.

## Running it

```sh
polaris start
```

Here's what happens:

1. Polaris reads `.polaris/config.toml` and discovers the skills.
2. The scheduler runs first. It reads the backlog from the mise, finds two `todo` items, and writes two orders.
3. Polaris creates a branch and worktree for each order and spawns an agent there.
4. The agent runs the execute skill: reads the task, implements it, runs any checks, and commits.
5. Polaris pushes the branch and opens a PR. The order waits in review.
6. You open the review page in the web UI and approve. A `land` stage rebases the branch, re-runs the checks and squash-merges the PR.
7. Polaris checks the item off, and the scheduler moves on to what's left.

Open `localhost:3000` to watch it in the web UI, or run `polaris status` from the terminal. To skip step 6, set `mode = "auto"` and Polaris approves each PR itself.
