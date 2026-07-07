---
name: schedule
description: Reads the backlog from mise and writes multi-stage orders (execute, test, changelog).
schedule: "When orders are empty or after backlog changes"
---

# Schedule

Read the `backlog` array in `.polaris/state/mise.json`. Write `.polaris/state/orders-next.json` with one order for each item in state `todo` that has no order yet. The order `id` is the issue `id`, exactly.

Every order is the same pipeline. Its stages run one at a time in the order's worktree and all commit to the order's branch, so the PR carries all three:

1. `execute`: implement the change
2. `test`: run the test suite and register the results as proof
3. `changelog`: add the change to `CHANGELOG.md`

```json
{
  "orders": [
    {
      "id": "1",
      "title": "the backlog item title",
      "rationale": "why this order was scheduled",
      "stages": [
        { "do": "execute", "prompt": "the backlog item title and description", "with": "claude", "model": "claude-opus-5-5" },
        { "do": "test" },
        { "do": "changelog" }
      ]
    }
  ]
}
```

Leave out items in any other state. When there is nothing new, write `{"orders": []}`.
