Back to [[plans/121-driver-pipeline/overview]]

# Phase 9 — Teacher ⇄ Student Pairs

**Depends on:** 7.

## Goal
Cheap execution that is checked strictly.

- The **teacher** (`tutor`, Opus) owns one work unit.
- The **student** (`learn`, Haiku 5.5 at low effort) writes the code.

## Changes
- **`tutor`:**
  - Reads `plan.md`, its unit, and the gather and design-review reports.
  - Writes exact step-by-step instructions for the student: files, functions, the examples to copy, and the checks to run.
  - Spawns its student with `polaris agent spawn --role student --branch` set to the pair's sub-branch.
  - Reviews each round against the unit's acceptance criteria, then sends corrections or passes the unit.
  - Rejects quick fixes and justification comments.
  - Reports pass or fail to the driver, with evidence (the check output).
  - At most 5 rounds, then escalates to the driver.
- **`learn`:** does exactly what the brief says, nothing more. It runs the named checks and reports. It writes no markdown and no comments (the Swift file header excepted).
- **Agent count:** a pair counts as 2 of the driver's 6 agents. The teacher spawns its student through the driver's quota (`polaris agent spawn` checks the order cap).
- The driver merges each passed pair's sub-branch.

## Tests
- Skills contract tests.
- A loop test: the teacher spawns a student, the student reports, the teacher passes, the driver merges. Use the fake runtime.
