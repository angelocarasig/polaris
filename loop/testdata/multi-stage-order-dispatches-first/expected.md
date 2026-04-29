---
schema_version: 1
expected_failure: false
bug: false
source_hash: c663df7692e835b4b018b316bd73976dfc0efe1e88fd616780b1ac6dcb4fd28c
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
      "created_worktrees": 1,
      "active_summary_total": 1,
      "first_spawn": {
        "name": "pipeline-1-0-execute",
        "provider": "claude",
        "model": "claude-opus-5-5"
      }
    }
  }
}
```
