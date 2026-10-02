# Brain

The brain is a directory of markdown files committed to your repo at `.polaris/brain/`. It stores what you and your own interactive sessions want to keep: principles, decisions, and plans.

**Delivery orders keep no brain.** The agents of a delivery order neither read it for lessons nor write it. A lesson in a notes file is forgotten by the next agent; a check that fails is not. So at the end of each order the `chronicle` role turns the order's corrections into code: an architecture or type change, a lint rule whose error names the fix, or a test. It files the existing occurrences as one cleanup issue in your tracker's backlog. See [Skills](/concepts/skills).

**Polaris works without a brain.** Keep one for your own sessions if it helps you, as the Polaris repository does for its development.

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

Plans live in `.polaris/brain/plans/`. The local tracker links a backlog item to a plan with `[[plans/<id>-<name>/overview]]`, and the scheduler puts the plan on the order, where its driver reads it.

## Going further

[brainmaxxing](https://github.com/poteto/brainmaxxing) is a separate skill pack with `reflect`, `meditate` and `ruminate` skills for your own sessions: one writes notes, one prunes and distills the vault, one mines past conversations for knowledge that was never written down. See the [Self-Learning cookbook](/cookbook/self-learning). It installs its vault at `brain/`; move it to `.polaris/brain/` for Polaris.
