# Order Examples and Field Reference

Every ```json block below is a complete `orders-next.json`. A test (`internal/orderx/skill_examples_test.go`) parses each one the way the loop does, so keep them valid.

Every order has the one stage `{"do": "drive", "runtime": "process"}`. Polaris runs its driver on its own model.

## extra_prompt

Optional string on the stage: context the driver should have about *how* to approach the ticket. Distinct from `rationale`, the reviewer-facing summary of what the order delivers and why (see the Output section of SKILL.md).

Use cases:
- Relay failure context from `recent_history` (e.g., "the previous order failed because its tests never ran on the simulator")
- Flag dependencies or preconditions the driver should know about

~1000 chars max (silently truncated). Leave empty when there's nothing extra to say.

## Plain issue

Backlog item `{"id": "57", "title": "add --dry-run to polaris migrate", "state": "todo"}`. The order ID is the issue ID.

```json
{
  "orders": [
    {
      "id": "57",
      "title": "add --dry-run to polaris migrate",
      "rationale": "Adds a --dry-run flag to polaris migrate that prints the planned moves without touching files, so users can check a migration before running it.",
      "stages": [
        {"do": "drive", "runtime": "process"}
      ]
    }
  ]
}
```

## Planned issue

Linear issue `ENG-84` links `.polaris/brain/plans/84-notifications/overview.md`. Put the plan in `plan`, so the driver reads it.

```json
{
  "orders": [
    {
      "id": "ENG-84",
      "title": "notifications",
      "plan": [".polaris/brain/plans/84-notifications/overview.md"],
      "rationale": "Finishes notifications: wires the shared event types into the notification service and adds the notification panel, so users see new activity in the app.",
      "stages": [
        {"do": "drive", "runtime": "process",
         "extra_prompt": "Phases 2 and 3 of the plan are unfinished; phase 3's panel depends on phase 2's service API."}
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
        {"do": "drive", "runtime": "process"}
      ]
    }
  ]
}
```

## Shared infrastructure order

A slug ID, so it has no tracker issue and causes no tracker effects. It still gets its own driver, branch and PR.

```json
{
  "orders": [
    {
      "id": "infra-event-system",
      "title": "shared event types used by subagent-tracking and diffs-integration",
      "rationale": "Adds the event types that subagent tracking and diffs integration both build on, so each feature can land without redefining them.",
      "stages": [
        {"do": "drive", "runtime": "process",
         "extra_prompt": "Only the shared interfaces in internal/event/, not plan-specific logic."}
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
