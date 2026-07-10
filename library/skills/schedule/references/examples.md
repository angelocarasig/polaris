# Order Examples and Field Reference

Every ```json block below is a complete `orders-next.json`. A test (`internal/orderx/skill_examples_test.go`) parses each one the way the loop does, so keep them valid.

## extra_prompt

Optional string on each stage — supplemental instructions about *how* to approach the task. Distinct from `prompt` (what to do) and `rationale` (the reviewer-facing summary of what the order delivers and why; see the Output section of SKILL.md).

Use cases:
- Relay failure context from `recent_history` (e.g., "previous attempt failed because tests weren't run — run tests this time")
- Flag dependencies or preconditions the cook should be aware of
- Suggest approach constraints based on scheduling context

~1000 chars max (silently truncated). Leave empty when there's nothing extra to say.

## Plain issue

Backlog item `{"id": "57", "title": "add --dry-run to polaris migrate", "state": "todo"}`: no plan, no `needs-plan` label, and `polaris proof config --json` shows `"ios": null`. The order ID is the issue ID.

```json
{
  "orders": [
    {
      "id": "57",
      "title": "add --dry-run to polaris migrate",
      "rationale": "Adds a --dry-run flag to polaris migrate that prints the planned moves without touching files, so users can check a migration before running it.",
      "stages": [
        {"do": "execute", "with": "claude", "model": "claude-sonnet-5-5", "runtime": "process"},
        {"do": "test-proof", "with": "claude", "model": "claude-sonnet-5-5", "runtime": "process"},
        {"do": "docs", "with": "claude", "model": "claude-sonnet-5-5", "runtime": "process"},
        {"do": "quality", "with": "claude", "model": "claude-opus-5-5", "runtime": "process"},
        {"do": "reflect", "with": "claude", "model": "claude-opus-5-5", "runtime": "process"}
      ]
    }
  ]
}
```

## Issue labelled needs-plan

Backlog item `{"id": "97", "title": "proof metadata schema validator", "labels": ["needs-plan"], "state": "todo"}` with no `plan` field. The plan stage writes the plan on the order branch; execute implements it in the same PR.

```json
{
  "orders": [
    {
      "id": "97",
      "title": "proof metadata schema validator",
      "rationale": "Plans and adds a validator for proof metadata, so malformed proof items are rejected when they are registered instead of breaking the PR body later.",
      "stages": [
        {"do": "plan", "with": "claude", "model": "claude-opus-5-5", "runtime": "process"},
        {"do": "execute", "with": "claude", "model": "claude-opus-5-5", "runtime": "process",
         "extra_prompt": "Implement the plan the previous stage wrote under .polaris/brain/plans/ for this issue. Work through its phases in order."},
        {"do": "test-proof", "with": "claude", "model": "claude-sonnet-5-5", "runtime": "process"},
        {"do": "docs", "with": "claude", "model": "claude-sonnet-5-5", "runtime": "process"},
        {"do": "quality", "with": "claude", "model": "claude-opus-5-5", "runtime": "process"},
        {"do": "reflect", "with": "claude", "model": "claude-opus-5-5", "runtime": "process"}
      ]
    }
  ]
}
```

## Planned issue in an iOS project

Linear issue `ENG-84` links `.polaris/brain/plans/84-notifications/overview.md`, whose phases 2 and 3 are unchecked, and `polaris proof config --json` shows a non-null `ios`. One `execute` stage per remaining phase, in phase order, then `verify-ios` before the other proof stages.

```json
{
  "orders": [
    {
      "id": "ENG-84",
      "title": "notifications",
      "plan": [".polaris/brain/plans/84-notifications/overview.md"],
      "rationale": "Finishes notifications: wires the shared event types into the notification service and adds the notification panel, so users see new activity in the app.",
      "stages": [
        {"do": "execute", "with": "claude", "model": "claude-opus-5-5", "runtime": "process",
         "extra_prompt": "Phase 2: wire the shared event types from phase 1 into the notification service."},
        {"do": "execute", "with": "claude", "model": "claude-opus-5-5", "runtime": "process",
         "extra_prompt": "Phase 3: build the notification panel. Depends on phase 2's service API."},
        {"do": "verify-ios", "with": "claude", "model": "claude-opus-5-5", "runtime": "process"},
        {"do": "test-proof", "with": "claude", "model": "claude-sonnet-5-5", "runtime": "process"},
        {"do": "docs", "with": "claude", "model": "claude-sonnet-5-5", "runtime": "process"},
        {"do": "quality", "with": "claude", "model": "claude-opus-5-5", "runtime": "process"},
        {"do": "reflect", "with": "claude", "model": "claude-opus-5-5", "runtime": "process"}
      ]
    }
  ]
}
```

## Blocked and in-review issues are skipped

Backlog: `57` (`todo`), `58` (`todo`, `"blocked_by": ["57"]`), `41` (`in_review`) and `39` (`merging`). Only `57` gets an order. `58` waits for its blocker, and `41` and `39` belong to the reviewer and Polaris, so they are never re-proposed or amended.

```json
{
  "orders": [
    {
      "id": "57",
      "title": "add --dry-run to polaris migrate",
      "rationale": "Adds a --dry-run flag to polaris migrate that prints the planned moves without touching files, so users can check a migration before running it.",
      "stages": [
        {"do": "execute", "with": "claude", "model": "claude-sonnet-5-5", "runtime": "process"},
        {"do": "test-proof", "with": "claude", "model": "claude-sonnet-5-5", "runtime": "process"},
        {"do": "docs", "with": "claude", "model": "claude-sonnet-5-5", "runtime": "process"},
        {"do": "quality", "with": "claude", "model": "claude-opus-5-5", "runtime": "process"},
        {"do": "reflect", "with": "claude", "model": "claude-opus-5-5", "runtime": "process"}
      ]
    }
  ]
}
```

## Shared infrastructure order

A slug ID, so it has no tracker issue and causes no tracker effects. It still gets its own branch and PR.

```json
{
  "orders": [
    {
      "id": "infra-event-system",
      "title": "shared event types used by subagent-tracking and diffs-integration",
      "rationale": "Adds the event types that subagent tracking and diffs integration both build on, so each feature can land without redefining them.",
      "stages": [
        {"do": "execute", "with": "claude", "model": "claude-opus-5-5", "runtime": "process",
         "extra_prompt": "Create shared event types in internal/event/ that both subagent-tracking and diffs-integration will consume. Keep scope narrow — only the shared interfaces, not plan-specific logic."},
        {"do": "test-proof", "with": "claude", "model": "claude-sonnet-5-5", "runtime": "process"},
        {"do": "docs", "with": "claude", "model": "claude-sonnet-5-5", "runtime": "process"},
        {"do": "quality", "with": "claude", "model": "claude-opus-5-5", "runtime": "process"},
        {"do": "reflect", "with": "claude", "model": "claude-opus-5-5", "runtime": "process"}
      ]
    }
  ]
}
```

## Standalone meditate order

A slug ID and a single stage. Its brain changes get their own branch and PR through the normal delivery path.

```json
{
  "orders": [
    {
      "id": "meditate-2026-11-29",
      "title": "audit brain vault after recent reflects",
      "rationale": "Prunes outdated brain notes and merges duplicates left by recent reflect stages, so later sessions read a smaller, consistent vault.",
      "stages": [
        {"do": "meditate", "with": "claude", "model": "claude-opus-5-5", "runtime": "process"}
      ]
    }
  ]
}
```

## Nothing to schedule

Every item is blocked, in review or already running.

```json
{"orders": []}
```
