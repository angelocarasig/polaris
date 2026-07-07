# Self-Learning

This page describes three skills that form a self-learning loop on top of the [brain](/concepts/brain), the Obsidian-compatible vault at `.polaris/brain/`. Together they make the brain get better over time: reflect, meditate, and ruminate.

`reflect` ships in Polaris's shared skills library and runs as the last stage of every delivery order. `meditate` and `ruminate` come from the [brainmaxxing](https://github.com/poteto/brainmaxxing) skill pack, an optional addon. The polaris loop works without them.

## The loop

Each skill operates at a different timescale:

- **reflect** runs at the end of every order. It captures what just happened.
- **meditate** runs periodically, after several reflect cycles have accumulated. It distills and prunes.
- **ruminate** is run ad-hoc to mine past conversations for knowledge that was never captured.

Reflect captures. Meditate distills. Ruminate fills gaps.

## Reflect

*Part of Polaris's shared skills library (`library/skills/reflect`).*

```yaml
---
name: reflect
description: Reflect on the conversation and update the brain.
schedule: "Follow-up stage after quality — capture learnings from the completed execute→quality cycle."
stage_kind: work
---
```

After an order's other stages finish (implementing a feature, fixing a bug) the reflect stage reads what the order did: the diff, the proof, the earlier stages' messages. It creates or updates brain files with:

- What worked and what didn't
- Patterns the agent discovered while coding
- Corrections to existing brain content that turned out to be wrong
- New project-specific knowledge (API quirks, testing gotchas, deployment steps)

Reflect is fast and frequent. It runs in every order, so it captures information while the context is fresh. It commits its notes on the order branch, so you review them in the same PR as the change. The notes might be rough or redundant. That's fine. Meditate cleans them up later.

## Meditate

*Part of [brainmaxxing](https://github.com/poteto/brainmaxxing).*

```yaml
---
name: meditate
description: Audit and evolve the brain vault. Prune outdated content, discover cross-cutting principles.
schedule: "Periodically after several reflect cycles have accumulated"
---
```

Meditate reads the whole brain and looks for problems: outdated notes that no longer match the codebase, duplicate information scattered across files, patterns that appear in multiple places but haven't been named as principles.

It does three things:

1. **Prune**: delete notes that are stale or wrong. A reflection from two weeks ago about a bug that's since been fixed is clutter.
2. **Consolidate**: merge related notes into single, well-structured files. Five different reflections about the same API pattern should become one reference document.
3. **Extract principles**: when the same lesson appears in multiple reflections, promote it to `.polaris/brain/principles.md` so future agents follow it from the start.

Meditate runs less often than reflect. It needs enough raw material to work with. A single reflection isn't worth auditing, but ten of them probably contain patterns worth distilling.

## Ruminate

*Part of [brainmaxxing](https://github.com/poteto/brainmaxxing).*

Ruminate is the scavenger. It goes back through past conversations and session logs looking for knowledge that was never captured by reflect. Maybe a cook solved a tricky problem but the reflection was too brief. Maybe a conversation contained a design decision that nobody wrote down.

Ruminate fills these gaps. It reads old transcripts, extracts the useful parts, and writes brain files for them. Over time, this means less knowledge is lost between sessions.

## What this looks like in practice

Session 1: An agent implements a new API endpoint. Reflect runs and notes that the test database needs a specific seed file.

Session 2: Another agent implements a different endpoint. Reflect notes the same database seed requirement.

Session 3: Meditate runs. It sees both reflections mention the seed file, consolidates them into a single `.polaris/brain/testing/database-setup.md` file, and adds "Always run the seed file before integration tests" to `.polaris/brain/principles.md`.

Session 4: The next agent reads `.polaris/brain/principles.md` before starting work. It knows about the seed file requirement without having to discover it the hard way.

Session 5: Ruminate reviews older session logs and finds a conversation where the user explained why the seed file exists and what happens if you skip it. It adds this context to `.polaris/brain/testing/database-setup.md`.

Each session leaves the brain a little better than it found it. The agent gets smarter not by having a larger model, but by having better notes.

## Setup

`reflect` comes with the shared library: `polaris skills install --from <polaris checkout>/library/skills`.

For meditate and ruminate, install the brainmaxxing skill pack from [github.com/poteto/brainmaxxing](https://github.com/poteto/brainmaxxing) and put its skills in `.polaris/skills/`. Skip its `reflect`, or delete it: a copy in `.polaris/skills/` would replace the library's delivery-aware one.
