---
schema_version: 1
expected_failure: false
bug: false
source_hash: 1cc224338468486ed987b6a2b616e90e9a50dffbf14d388f3e9ff3b0b9909879
---

## Runtime Dump

```json
{
  "states": {
    "state-01": {
      "transition": "running",
      "normal_task_scheduled": false,
      "spawn_calls": 0,
      "normal_spawn_calls": 0,
      "created_worktrees": 0,
      "active_summary_total": 0,
      "pending_review": {
        "42": "supervised mode requires merge approval"
      },
      "orders": [
        {
          "id": "42",
          "status": "active",
          "stages": [
            {
              "task_key": "execute",
              "status": "active"
            }
          ]
        }
      ]
    }
  }
}
```
