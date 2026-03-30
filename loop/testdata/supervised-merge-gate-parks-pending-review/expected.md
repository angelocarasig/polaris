---
schema_version: 1
expected_failure: false
bug: false
source_hash: 564015ac5c4e27e42f74fce76dbfd2cbc5d5a7574a052523a4a3c9cae3a1c655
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
