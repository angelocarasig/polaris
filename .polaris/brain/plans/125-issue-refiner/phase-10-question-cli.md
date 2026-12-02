Back to [[plans/125-issue-refiner/overview]]

# Phase 10 — Reviewer question actions

## Goal

Let reviewers act on questions through the CLI, and only reviewers.

## Changes

- New `internal/cli/cmd_question.go`, with five subcommands:
  - `polaris question list`
  - `polaris question answer <id> --text`
  - `polaris question add --text`
  - `polaris question dismiss <id> --reason`
  - `polaris question defer <id> --note`
  - Every action except list goes through `sendAgentControl`, so `POLARIS_AGENT_ID` is the caller. `list` reads the snapshot.
- `loop/agents.go`, a control handler:
  - Refuse unless the caller is an agent of this order with `Role == "reviewer"`, or the call comes from the UI as `human`.
  - Error messages describe the failure ("caller is not a reviewer", "question q3 already answered").
- `internal/reducer/questions.go` (new): `question_answered`, `question_added`, `question_dismissed` and `question_deferred` events. A terminal question can't change status again.

## Rules

- `dismiss` requires a reason, and `defer` requires a note. An empty one is refused.
- The driver can't answer or dismiss. It can `list` and hand a question to a reviewer.

## Routing

`claude` / `claude-opus-5-5` (Implementation)

## Verification

**Static:** `pnpm check`.

**Runtime:**
- CLI and loop tests:
  - a reviewer can do each action
  - the driver and an auditor are refused
  - an answered question can't be dismissed
  - a defer keeps it `open` and adds a note
  - a replayed event is a no-op
