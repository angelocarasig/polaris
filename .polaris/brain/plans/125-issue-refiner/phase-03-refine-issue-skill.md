Back to [[plans/125-issue-refiner/overview]]

# Phase 3 — `refine-issue` skill

## Goal

Write the method the refine session follows. **Use the `skill-creator` skill for this phase.**

## Changes

- New `library/skills/refine-issue/SKILL.md`. Frontmatter has `name` and `description` only: no `schedule` and no `stage_kind`, so the scheduler never picks it.
- `library/skills/skills_test.go`: the new skill is discovered and is not a task type.

## Method (the skill's content, in brief)

1. **Classify** the request as refactor, feature, bug or chore. The kind decides the emphasis: a refactor lists the behaviour to preserve, and a bug lists repro steps.
2. **Explore** within a fixed budget (about 40 files):
   - module boundaries, entry points and callers
   - test coverage gaps
   - agent rules that apply (CLAUDE.md, brain principles)
   - cite file paths
3. **Expand** the request into the template. Every acceptance criterion must be checkable.
4. **Flag unknowns.** Anything the user left open becomes an open question, never a guess. Questions are phrased so a reviewer can answer them in one line.
5. **Size** the work. L or bigger gets a suggested split.
6. Write the draft JSON to the path given in the prompt, then stop.

Put one bad and one good example of "guess vs. open question" in the skill. That is the main way the refiner can fail.

## Routing

`claude` / `claude-opus-5-5` (Skill creation)

## Verification

**Static:** `pnpm check`, plus the skills tests.

**Runtime:**
- Before phase 5 exists, run the skill through a subagent on this repo with the sample "reader module" request.
- Check that its output passes the phase 2 parser.
- Check that it guessed none of: API change allowed, PR split, scope of the extra wins.
