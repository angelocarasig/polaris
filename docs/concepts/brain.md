# Brain

The brain is a directory of markdown files committed to your repo at `.polaris/brain/`. It stores project knowledge: principles, patterns, past mistakes, codebase quirks, architectural decisions, and plans. Agents read the brain before they start working and write to it when they learn something.

**Polaris works without a brain.** The polaris loop does not depend on it. The brain becomes useful when you want agents to share context across sessions: avoiding repeated mistakes, following project-specific conventions, building on past decisions.

## Structure

The brain is an [Obsidian](https://obsidian.md)-compatible vault. One topic per file, organized by directory, cross-referenced with `[[wikilinks]]`.

A typical brain looks like:

```
.polaris/brain/
  index.md           # top-level index with links to sections
  principles.md      # project principles
  codebase/
    index.md
    api-patterns.md
    test-conventions.md
  plans/
    12-config-loader/
      overview.md
      phase-01-parser.md
```

Plans live in `.polaris/brain/plans/`. The local tracker links a backlog item to a plan with `[[plans/<id>-<name>/overview]]`, and the scheduler gives the order one `execute` stage per unfinished phase.

## Brain edits are reviewed

The shared library's `reflect` skill is the last stage of every delivery order. It reads what the order did (the diff, the proof, the earlier stages' messages) and writes brain notes in the order's worktree. They're committed on the order branch, so you review them in the same PR as the change they describe. Nothing writes to the brain behind your back.

## How agents use it

Agents treat the brain as shared memory:

- Before starting work, an agent reads relevant brain files for context
- During work, if an agent encounters something notable, it writes a brain note
- At the end of an order, `reflect` reviews what happened and encodes learnings

The brain accumulates your project's actual working knowledge. It replaces the knowledge that usually lives in someone's head and gets lost when they leave.

## Going further

[brainmaxxing](https://github.com/poteto/brainmaxxing) is a separate skill pack with `meditate` and `ruminate` skills on top of reflect: one prunes and distills the vault, the other mines past conversations for knowledge that was never written down. See the [Self-Learning cookbook](/cookbook/self-learning). It installs its vault at `brain/`; move it to `.polaris/brain/` for Polaris.
