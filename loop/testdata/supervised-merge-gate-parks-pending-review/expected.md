---
schema_version: 1
expected_failure: false
bug: false
source_hash: 78f6c16ded79cb358c51695ca63b949be456471204e0974a5b76b21e0cb164d7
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
