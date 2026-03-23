---
schema_version: 1
expected_failure: false
bug: false
source_hash: 0398c6beb064d26cbba5e3d6a102368dcc9fd6ed75d212f62fcafabe1e4a88fa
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
