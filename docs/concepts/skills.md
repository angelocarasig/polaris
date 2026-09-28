# Skills

Skills are all you need to extend Polaris. Every behavior an agent can perform is a skill: scheduling work, implementing tasks, proving and reviewing changes, merging approved PRs, reflecting on mistakes.

For why this matters, see the [Introduction](/introduction).

## The `schedule:` field

The `schedule:` field in the frontmatter is what makes a skill run autonomously. Polaris discovers every skill with a `schedule:` field and feeds those descriptions to the scheduler agent as context. The scheduler reads them alongside the current project state and decides what to dispatch.

```yaml
---
name: schedule
description: >
  Reads .polaris/state/mise.json, writes .polaris/state/orders-next.json.
  Schedules work orders based on backlog state and session history.
schedule: >
  When orders are empty, after backlog changes,
  or when session history suggests re-evaluation
---
```

Without `schedule:`, a skill is general purpose. Agents invoke it directly when they need it.

## Scheduled vs general skills

The `schedule:` field is the dividing line.

A skill **without** `schedule:` is a **general skill**. Agents invoke it directly when they need it. For example this `commit` skill is a general skill: agents call it when they need to commit code, but nothing triggers it automatically.

```yaml
---
name: commit
description: >
  Create conventional commit messages following best conventions.
---
```

A skill **with** `schedule:` runs autonomously in the polaris loop. The scheduling agent reads the `schedule:` value, matches it against current conditions, and adds the skill as a stage when the trigger fits. Some examples:

```yaml
# implement: runs when there's work to do
schedule: >
  When backlog items with linked plans
  are ready for implementation

# review: reviews the order's diff and proof
schedule: >
  After the proof stages, before review

# meditate: a standalone order now and then
schedule: >
  Standalone order after several orders
  have finished since the last one
```

The scheduler does not parse these strings mechanically. It reads them as prose and uses judgment. You can write conditions like "When the backlog has high-priority items", "After a failed session", or "On Mondays" and the scheduling agent figures out the rest.

## The `stage_kind:` field

`stage_kind:` tells Polaris what role a skill plays in delivery. It takes one of five values:

| `stage_kind` | Meaning |
| --- | --- |
| `work` | Changes the code (`reflect`). The default when it's omitted |
| `proof` | Produces proof for the PR (`docs`). Proof stages run again after each rework round and after a rebase, so the reviewer never sees out-of-date proof |
| `drive` | Runs the whole order through role agents and finishes with `polaris order ready`. The shared `schedule` skill makes it an order's only stage, and Polaris adds it again when you request changes |
| `land` | Rebases, re-checks and merges an approved PR. Polaris adds it when you approve |
| `resolve` | Resolves rebase conflicts. Polaris adds it when the branch stops rebasing cleanly |

A skill with a `stage_kind` but no `schedule:` is registered as a stage, but isn't listed to the scheduler as a task type. That's how `land` and `resolve` work, which only Polaris adds, and `drive`, which only the shared `schedule` skill writes.

```yaml
---
name: land
description: Delivery land stage. Merges the order's approved PR.
stage_kind: land
---
```

## Skill discovery

Polaris discovers skills by scanning configured search paths. The default is `.polaris/skills`, then `~/.polaris/skills`. Configure the list in `.polaris/config.toml`:

```toml
[skills]
paths = [".polaris/skills", "~/.polaris/skills", "~/shared-skills"]
```

A directory counts as a skill only if it contains a `SKILL.md` file.

### Resolution order

When resolving a skill by name, Polaris walks the `paths` list top to bottom:

1. Check if `<path>/<name>/` exists and contains a `SKILL.md`
2. If yes, use this skill. Stop.
3. Otherwise, try the next path.

First match wins. If `.polaris/skills/execute/` and `~/.polaris/skills/execute/` both exist, the project's copy takes precedence because it appears first.

This means you can override any shared skill. Put your replacement in `.polaris/skills/`, and the resolver picks it up instead.

## The shared skills library

The Polaris repository keeps its delivery skills in `library/skills/`: `schedule`, `drive`, `land` and `resolve` as stages, the role skills the driver's agents use (such as `gather`, `review-design`, `tutor`, `learn`, `audit`, `review-code`, `pilot`, `test` and `profile`), and `docs` and `reflect`. Link them into `~/.polaris/skills` from a checkout of the repo:

```sh
polaris skills install --from <polaris checkout>/library/skills
```

Each skill becomes a symlink, so pulling the checkout updates them. Re-running the command changes nothing, and it refuses to replace a real folder or a different link with the same name. Run `polaris skills list` to see which copy of each skill resolves.

Skills with scripts get their own folder in the session environment as `POLARIS_SKILL_DIR`, so a skill can run `"$POLARIS_SKILL_DIR/scripts/…"` from any worktree.

## Composition

Skills compose naturally. You can call skills from other skills. For example, if you want your `review` skill to use the `debugging` skill, you can ask your agent to include it. `Skill(name)` seems to work best as a way to reliably get skills invoked.

If you want skills to be scheduled in a certain order, you specify that in the `schedule:` field. For example, you can say that a `review` skill should always follow `implement`. See [Scheduling > Composition](/concepts/scheduling#composition) for how the `schedule` skill composes stages.
