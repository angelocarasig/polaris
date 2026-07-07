# Skill Authoring

How to create and update Polaris skills — task-type skills that plug into the scheduling loop, domain skills that teach agents about the codebase, and workflow skills.

## The Pipeline

Understand this before writing any skill:

```
tracker (.polaris/todos.md or [tracker.linear])
  ↓ read each cycle
state/mise.json        ← backlog + task_types[] + recent_events + resources
  ↓ schedule skill reads mise, writes orders
state/orders-next.json ← one order per tracker issue, with staged pipelines
  ↓ loop validates and promotes
order branch + worktree ← stages run one at a time, each commits to the branch
  ↓ last stage finishes
PR in review           ← Merging adds land (merge), Rework adds revise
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
- `stage_kind`: Optional delivery role: `work` (the default), `proof` (re-runs after each rework round and rebase), or `revise`, `land`, `resolve` (stages only Polaris adds; give them no `schedule`). Any other value fails skill discovery.

### Two Kinds of Skills

**Task-type skills** have a `schedule` field and appear in `mise.json` as `task_types`. The scheduler places them as stages in orders. Examples: execute, quality, reflect, meditate.

**Domain/workflow skills** have no `schedule` field. They're loaded alongside task-type skills to provide context. Examples: go-best-practices, react-best-practices, polaris.

## Writing Task-Type Skills

### The schedule Field

This is the scheduler's instruction for when and how to use this task type. Answer: **when should this appear, and where in the pipeline?**

Three positioning patterns:

| Pattern | When | Schedule hint |
|---------|------|---------------|
| **Follow-up stage** | Runs after another stage in the same order | `"Follow-up stage after execute. Cross-provider review preferred."` |
| **Standalone order** | Own order, triggered by conditions | `"Standalone order when [condition]. [constraints]."` |
| **Primary stage** | The main work of an order | `"When backlog items [condition]"` |

Real examples from this project:

```yaml
# quality — follow-up
schedule: "Follow-up stage after execute."

# reflect — follow-up
schedule: "Follow-up stage after quality — capture learnings from the completed execute→quality cycle."

# meditate — standalone
schedule: "Standalone single-stage order after several reflect cycles have accumulated. Expensive — don't over-schedule."

# execute — primary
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
      "do": "execute",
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

**Delivery pipeline**: the shared library's `schedule` skill uses plan (for `needs-plan` issues), execute, verify-ios (with `[proof.ios]`), test-proof, docs, quality, reflect:
```json
[
  {"do": "execute", "with": "claude", "model": "claude-opus-5-5"},
  {"do": "test-proof", "with": "claude", "model": "claude-sonnet-5-5"},
  {"do": "docs", "with": "claude", "model": "claude-sonnet-5-5"},
  {"do": "quality", "with": "claude", "model": "claude-opus-5-5"},
  {"do": "reflect", "with": "claude", "model": "claude-opus-5-5"}
]
```

**Prepended stage**: add before execute when preconditions apply:
```json
[
  {"do": "plan", "with": "claude"},
  {"do": "execute", "with": "claude", "extra_prompt": "Implement the plan the previous stage wrote."}
]
```

**Single-stage standalone**: for periodic/event-driven tasks:
```json
[{"do": "meditate", "with": "claude", "runtime": "process"}]
```

Never schedule `revise`, `land` or `resolve`: Polaris adds them after review and rebases.

## Full orders-next.json Examples

### Backlog item with a plan: one execute per remaining phase, then proof

```json
{
  "orders": [
    {
      "id": "49",
      "title": "implement work orders redesign",
      "plan": [".polaris/brain/plans/49-work-orders-redesign/overview.md"],
      "rationale": "foundation-before-feature: core infra needed by all other work",
      "stages": [
        {
          "do": "execute",
          "with": "claude",
          "model": "claude-opus-5-5",
          "extra_prompt": "Phase 2 of the work orders redesign. Read .polaris/brain/plans/49-work-orders-redesign/phase-2.md for the full brief. Phase 1 (schema types) is complete."
        },
        { "do": "test-proof", "with": "claude", "model": "claude-sonnet-5-5" },
        { "do": "docs", "with": "claude", "model": "claude-sonnet-5-5" },
        { "do": "quality", "with": "claude", "model": "claude-opus-5-5" },
        { "do": "reflect", "with": "claude", "model": "claude-opus-5-5" }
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
      "rationale": "high-priority bug, straightforward fix",
      "stages": [
        {
          "do": "execute",
          "with": "claude",
          "model": "claude-sonnet-5-5",
          "prompt": "Fix the login timeout bug. The HTTP client in auth/client.go uses a 5s timeout which is too short for users on slow connections. Increase to 30s and add a configurable timeout option."
        },
        { "do": "test-proof", "with": "claude", "model": "claude-sonnet-5-5" },
        { "do": "docs", "with": "claude", "model": "claude-sonnet-5-5" },
        { "do": "quality", "with": "claude", "model": "claude-opus-5-5" },
        { "do": "reflect", "with": "claude", "model": "claude-opus-5-5" }
      ]
    }
  ]
}
```

### Item labelled `needs-plan`

The plan stage writes the plan on the order branch, so it lands in the same PR as its implementation.

```json
{
  "orders": [
    {
      "id": "81",
      "title": "add real-time collaboration",
      "rationale": "complex feature, needs plan before implementation",
      "stages": [
        { "do": "plan", "with": "claude", "model": "claude-opus-5-5" },
        {
          "do": "execute",
          "with": "claude",
          "model": "claude-opus-5-5",
          "extra_prompt": "Implement the plan the previous stage wrote under .polaris/brain/plans/."
        },
        { "do": "test-proof", "with": "claude", "model": "claude-sonnet-5-5" },
        { "do": "docs", "with": "claude", "model": "claude-sonnet-5-5" },
        { "do": "quality", "with": "claude", "model": "claude-opus-5-5" },
        { "do": "reflect", "with": "claude", "model": "claude-opus-5-5" }
      ]
    }
  ]
}
```

### Standalone meditate order

Not tied to a tracker issue. It still gets its own branch and PR when it changes files.

```json
{
  "orders": [
    {
      "id": "meditate-1",
      "title": "audit brain vault after recent reflects",
      "rationale": "3 reflects accumulated, time to consolidate",
      "stages": [
        { "do": "meditate", "with": "claude", "model": "claude-opus-5-5", "runtime": "process" }
      ]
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
