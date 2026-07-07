---
name: schedule
description: Reads the backlog from mise and writes one order per new issue.
schedule: "When orders are empty or after backlog changes"
---

# Schedule

Read the `backlog` array in `.polaris/state/mise.json`. Each item is one tracker issue from `.polaris/todos.md`. Write `.polaris/state/orders-next.json` with one order for each item in state `todo` that has no order yet.

The order `id` is the issue `id`, exactly. Polaris links the order to its issue, branch and PR through it. Each order has a single execute stage:

```json
{
  "orders": [
    {
      "id": "1",
      "title": "the backlog item title",
      "rationale": "unchecked backlog item ready for work",
      "stages": [
        { "do": "execute", "prompt": "the backlog item title and description" }
      ]
    }
  ]
}
```

Leave out items in any other state: Polaris and the reviewer own them. When there is nothing new, write `{"orders": []}`.
