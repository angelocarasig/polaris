# Skill Authoring

How to create and update Polaris skills — task-type skills that plug into the scheduling loop, domain skills that teach agents about the codebase, and workflow skills.

## The Pipeline

Understand this before writing any skill:

```
tracker (.polaris/todos.md or [tracker.linear])
  ↓ read each cycle
state/mise.json        ← backlog + task_types[] + recent_events + resources
  ↓ schedule skill reads mise, writes orders
state/orders-next.json ← one order per tracker issue
  ↓ loop validates and promotes
order branch + worktree ← stages run one at a time, each commits to the branch
                          (a drive stage runs role agents and ends with polaris order ready)
  ↓ last stage finishes
PR in review           ← Merging adds land (merge), Rework adds a stage for the round
```

The `schedule` skill is the only writer of `orders-next.json`. Skills influence scheduling through their `schedule` frontmatter field — the scheduler reads these from `task_types` in mise.

## Skill Anatomy

```
skill-name/
├── SKILL.md          ← required: frontmatter + instructions
├── references/       ← optional: docs loaded on demand
├── scripts/          ← optional: deterministic executable code
└── assets/           ← optional: files used in output, not loaded into context
```

**SKILL.md** has two parts:
1. **Frontmatter** (YAML) — `name`, `description`, and optionally `schedule`. Only frontmatter is always in context; the body loads after triggering.
2. **Body** (markdown) — what the agent should do when this skill runs.

### Context Budget

The context window is a shared resource. Only add what Claude doesn't already know. Prefer concise examples over verbose explanations. Keep SKILL.md under 500 lines; split into references when approaching that limit.

Three-level loading:
1. **Metadata** (~100 words) — always in context
2. **SKILL.md body** (<5k words) — loaded on trigger
3. **References/scripts** — loaded on demand by the agent

### Frontmatter

```yaml
---
name: my-skill
description: >-
  What the skill does and when to trigger it. Put ALL trigger info here —
  the body only loads after triggering.
schedule: "When and where to place this task type in order pipelines"
stage_kind: proof
---
```

- `name` + `description`: Required. Description is the primary trigger mechanism.
- `schedule`: Optional. Presence makes this a **task type** discoverable by the scheduling loop.
- `stage_kind`: Optional delivery role: `work` (the default), `proof` (re-runs after each rework round and rebase), or `drive`, `land`, `resolve` (stages only Polaris adds; give them no `schedule`). Any other value fails skill discovery.

### Two Kinds of Skills

**Task-type skills** have a `schedule` field and appear in `mise.json` as `task_types`. The scheduler places them as stages in orders. Examples: reflect, meditate.

**Domain/workflow skills** have no `schedule` field. They're loaded alongside task-type skills to provide context. Examples: go-best-practices, react-best-practices, polaris.

## Writing Task-Type Skills

### The schedule Field

This is the scheduler's instruction for when and how to use this task type. Answer: **when should this appear, and where in the pipeline?**

Three positioning patterns:

| Pattern | When | Schedule hint |
|---------|------|---------------|
| **Follow-up stage** | Runs after another stage in the same order | `"Follow-up stage after implement. Cross-provider review preferred."` |
| **Standalone order** | Own order, triggered by conditions | `"Standalone order when [condition]. [constraints]."` |
| **Primary stage** | The main work of an order | `"When backlog items [condition]"` |

Examples:

```yaml
# review — follow-up
schedule: "Follow-up stage after implement."

# meditate — standalone
schedule: "Standalone single-stage order after several reflect cycles have accumulated. Expensive — don't over-schedule."

# implement — primary
schedule: "When backlog items with linked plans are ready for implementation"
```

### The Skill Body

Write instructions for what the agent should do when dispatched. The body should NOT describe when to schedule itself — that's the `schedule` field's job. Keep these concerns separate.

## Orders Schema

Run `polaris schema orders` for the canonical schema. Polaris parses `orders-next.json` strictly: an unknown field (`task_key`, `skill`, `status`, `provider`, `group`) rejects the whole file with a `promotion.failed` event. Key structure:

```json
{
  "orders": [{
    "id": "the tracker issue ID, exactly",
    "title": "brief description",
    "plan": ["linked plan paths"],
    "rationale": "why scheduled, citing a principle",
    "stages": [{
      "do": "drive",
      "with": "claude",
      "model": "claude-opus-5-5",
      "runtime": "process",
      "prompt": "full task prompt",
      "extra_prompt": "supplemental approach instructions (~1000 chars max)"
    }]
  }]
}
```

The order `id` links the order to its tracker issue, branch and PR. Delivery orders run on the `process` runtime only.

### Stage Composition

Stages always run one at a time, in order, in the order's worktree, and all commit to the order's branch.

**Delivery orders**: the shared library's `schedule` skill gives each order the single stage `drive` (a skill with `stage_kind: drive`), which Polaris runs on Claude Opus at high effort. The driver runs the pipeline through `polaris agent` and finishes with `polaris order ready`. A drive stage must be the order's only stage; promotion refuses an order that mixes it with others:
```json
[{"do": "drive", "runtime": "process"}]
```

Polaris runs stages as the scheduler wrote them, so a project's own skills can form a pipeline instead:
```json
[
  {"do": "implement", "with": "claude", "model": "claude-opus-5-5"},
  {"do": "review", "with": "claude", "model": "claude-opus-5-5"}
]
```

Never schedule `land` or `resolve`: Polaris adds them itself. On rework, Polaris adds a new `drive` stage to a drive order, or runs a work order's first work stage again.

## Full orders-next.json Examples

### Backlog item with a plan

```json
{
  "orders": [
    {
      "id": "49",
      "title": "implement work orders redesign",
      "plan": [".polaris/brain/plans/49-work-orders-redesign/overview.md"],
      "rationale": "Redesigns work orders so every later feature builds on one order model.",
      "stages": [
        {
          "do": "drive",
          "runtime": "process",
          "extra_prompt": "Phase 1 (schema types) is complete; phase 2 is next."
        }
      ]
    }
  ]
}
```

### Simple backlog item without a plan

```json
{
  "orders": [
    {
      "id": "73",
      "title": "fix login timeout on slow connections",
      "rationale": "Stops logins timing out for users on slow connections.",
      "stages": [{ "do": "drive", "runtime": "process" }]
    }
  ]
}
```

### Empty orders (nothing to schedule)

```json
{
  "orders": []
}
```

## Creating a Skill

1. `mkdir -p .polaris/skills/<name>`
2. Write `SKILL.md` with frontmatter. Add `schedule:` if it's a task type.
3. Add `references/` for large docs, `scripts/` for deterministic code, `assets/` for output files.
4. The loop discovers it automatically — appears in `task_types` on next mise generation.

### Project-Specific Conventions

- **Read brain at runtime.** Skills referencing brain principles should `Read` the files so they pick up changes. Don't inline principle text.
- **Don't use plan mode for plan-only skills.** `EnterPlanMode` restricts tools to read-only. For skills that produce plans as output, write plan files directly.
- **Skills live in `.polaris/skills/`**. The `.claude/skills` symlink makes them visible to Claude automatically.

## Iteration

After using the skill on real tasks:

1. Notice struggles or inefficiencies
2. Before adding text to SKILL.md, ask: can this be a script, a reference file, or a structural change? Structural fixes outlast prose.
3. Test the change on a real task
