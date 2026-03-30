---
schema_version: 1
expected_failure: false
bug: false
source_hash: abfc2311b193b1d1999cf3d1a5d3e06a4cc5f2febbde522217802e2051175258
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
        "name": "blocked-1-0-execute",
        "provider": "claude",
        "model": "claude-opus-5-5"
      }
    }
  }
}
```
