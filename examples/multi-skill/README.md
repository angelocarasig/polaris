# Multi-Skill Example

Extends the minimal example with custom task types. Every order runs a three-stage pipeline on its own branch, and the PR carries all three stages' commits and proof.

## What's Here

```
.polaris/config.toml                 # Routing defaults, skill paths, concurrency
.polaris/.gitignore                  # Keeps state/ and worktrees/ out of git
.polaris/skills/schedule/SKILL.md    # Builds execute -> test -> changelog orders
.polaris/skills/execute/SKILL.md     # Implements an issue and commits
.polaris/skills/test/SKILL.md        # Runs the tests and registers them as proof
.polaris/skills/changelog/SKILL.md   # Adds the change to CHANGELOG.md
.polaris/todos.md                    # Local tracker backlog with three items
.polaris/brain/principles.md         # Project principles the agents follow
```

## How It Works

The `test` and `changelog` skills have `schedule` frontmatter, which registers them as task types. The scheduler includes them as stages in every order:

1. **execute**: implement the backlog item
2. **test**: run the suite and attach the results to the PR with `polaris proof add`
3. **changelog**: record the change for users

Stages run one at a time in the order's worktree. When the last one finishes, the order goes to review. With `max_concurrency = 2`, two orders can be mid-pipeline at once, each on its own branch.

As in the [minimal example](../minimal/), approval and rework need the shared library's `land`, `revise` and `resolve` skills in `~/.polaris/skills`.

## Running

```sh
polaris start
```

Watch the web UI at `localhost:3000` to see orders move through their pipelines and into review.
