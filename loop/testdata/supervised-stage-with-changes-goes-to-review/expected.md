---
schema_version: 1
expected_failure: false
bug: false
source_hash: 4b3074a9e052788931add43d85d21f6cf7b1c29cb0e432ac92d6a9691485efad
---

## Runtime Dump

```json
{
  "states": {
    "state-01": {
      "transition": "running",
      "normal_task_scheduled": true,
      "spawn_calls": 1,
      "normal_spawn_calls": 1,
      "created_worktrees": 0,
      "active_summary_total": 1,
      "first_spawn": {
        "name": "schedule",
        "skill": "schedule",
        "provider": "claude",
        "model": "claude-opus-5-5"
      },
      "orders": [
        {
          "id": "42",
          "status": "in_review",
          "stages": [
            {
              "task_key": "execute",
              "status": "completed"
            }
          ]
        },
        {
          "id": "schedule",
          "status": "active",
          "stages": [
            {
              "task_key": "schedule",
              "status": "active"
            }
          ]
        }
      ]
    }
  }
}
```
