---
schema_version: 1
expected_failure: false
bug: false
source_hash: ca3e04ace6e0460836d112376ae1391ec41b1f834939c72ab7546f1f4caa2c96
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
