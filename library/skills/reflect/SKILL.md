---
name: reflect
description: >-
  Reflect on the conversation and update the brain. Use when wrapping up, after mistakes
  or corrections, or when significant codebase knowledge was gained. Triggers: "reflect",
  "remember this".
schedule: "Follow-up stage after quality — capture learnings from the completed execute→quality cycle."
stage_kind: work
---

# Reflect

Review the conversation and persist learnings — to `.polaris/brain/`, to skill files, or as structural enforcement.

## In a Delivery Order

This section applies only when `$POLARIS_WORKTREE` is set and differs from `$POLARIS_PROJECT_DIR`:

```sh
[ -n "$POLARIS_WORKTREE" ] && [ "$POLARIS_WORKTREE" != "$POLARIS_PROJECT_DIR" ] && echo delivery
```

Otherwise you are in the main checkout: follow only the Process below and **never commit**. In a delivery order you are the last stage of the order's pipeline. Work fully autonomously; never ask the user.

- **Source:** there is no conversation to scan. Read what the order did instead: `git log --oneline` and `git diff` against the PR's base, `polaris proof list` (test results, docs summary, quality note), and the earlier stages' messages in your prompt.
- **Destination:** write brain notes under `.polaris/brain/` **in the order's worktree** (your current directory), never in the main checkout. They are committed on the order branch, so the reviewer sees them in the same PR as the change they describe.
- **Commit:** commit only the brain and skill files you changed, with one line, `docs: <what was learned, lowercase, no period>`, and no body or trailers (see the `ai-attribution` skill). **Don't push**: Polaris pushes the branch and updates the PR. If nothing is worth keeping, commit nothing.
- **Finish:** `polaris event emit --session $POLARIS_SESSION_ID stage_yield --payload '{"message": "Reflect: <N notes written | nothing new>"}'`

## Process

**Use Tasks to track progress** (TaskCreate per step, TaskUpdate to in_progress/completed).

1. **Read `.polaris/brain/index.md`** to understand what notes already exist
2. **Scan the conversation** for:
   - Mistakes made and corrections received
   - User preferences and workflow patterns
   - Codebase knowledge gained (architecture, gotchas, patterns)
   - Tool/library quirks discovered
   - Decisions made and their rationale
   - Friction in skill execution, orchestration, or delegation
   - Repeated manual steps that could be automated or encoded
3. **Skip** anything trivial or already captured in existing brain files
4. **Route each learning** to the right destination (see Routing below)
5. **Update `.polaris/brain/index.md`** if any brain files were added or removed

## Routing

Not everything belongs in the brain. Route each learning to where it will have the most impact.

### Structural enforcement check

Before routing a learning to `.polaris/brain/`, ask: can this be a lint rule, script, metadata flag, or runtime check? If yes, encode it structurally and skip the brain note. See `.polaris/brain/principles/encode-lessons-in-structure.md`.

### Brain files (`.polaris/brain/`)

Codebase knowledge, delegation principles, gotchas — anything that informs future sessions. This is the default destination. Use the `brain` skill for writing conventions.

- One topic per file. File name = topic slug.
- Group in directories with index files using `[[wikilinks]]`.
- No inlined content in index files.

### Skill improvements (`.polaris/skills/<skill>/`)

If a learning is about how a specific skill works — its process, prompts, or edge cases — update the skill directly. Use the `skill-creator` skill for guidelines on effective skill content.

### Orchestration workflow improvements

If the session revealed systemic orchestration issues, route to:
- **Brain principle** (new delegation heuristic) → `.polaris/brain/delegation/`
- **Skill mechanics change** (monitoring loop, review step) → relevant skill file
- **New skill opportunity** (recurring workflow that could be encoded) → note in summary for the user

### Backlog items (`.polaris/todos.md`)

Follow-up work that can't be done during reflection — bugs, non-trivial rewrites, tooling gaps. Use the `todo` skill to file.

## Summary

```
## Reflect Summary
- Brain: [files created/updated, one-line each]
- Skills: [skill files modified, one-line each]
- Structural: [rules/scripts/checks added]
- Todos: [follow-up items filed]
```
