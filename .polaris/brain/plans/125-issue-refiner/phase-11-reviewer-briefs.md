Back to [[plans/125-issue-refiner/overview]]

# Phase 11 — Questions in reviewer briefs and skills

## Goal

Make sure every reviewer sees the open questions and knows its four options. Make sure the driver plans for them. **Use the `skill-creator` skill for the skill edits.**

## Changes

- `agent/brief.go`: add an "Open questions" section to `Brief` and `RenderBrief`. The loop fills it from order state when the role is reviewer. Each question shows its ID, text and any defer notes.
- `library/skills/review-design/SKILL.md` and `library/skills/review-code/SKILL.md`:
  - a short step: for each open question, answer, dismiss with a reason, or defer with a note; add new ones as they come up
  - the report lists what was done to each question
- `library/skills/drive/SKILL.md`:
  - before `polaris order ready`, run `polaris question list`
  - if anything is still open, spawn a reviewer to settle it
  - the driver doesn't settle questions itself

## Routing

`claude` / `claude-opus-5-5` (Skill creation)

## Verification

**Static:** `pnpm check`, plus the skills tests.

**Runtime:**
- A `RenderBrief` golden test with and without questions.
- A subagent run of `review-design` against a fixture order with two questions: it uses the CLI on both and its report says so.
