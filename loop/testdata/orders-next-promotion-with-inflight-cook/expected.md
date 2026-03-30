---
schema_version: 1
expected_failure: false
bug: false
source_hash: 6a9a780f3368faec7421653ba5485004fd0481ea6bb5c3ab88d30546997c8cfc
---

## Runtime Dump

```json
{
  "states": {
    "state-01": {
      "transition": "running",
      "normal_task_scheduled": true,
      "spawn_calls": 2,
      "normal_spawn_calls": 2,
      "created_worktrees": 2,
      "active_summary_total": 2,
      "first_spawn": {
        "name": "order-existing-0-execute",
        "skill": "execute",
        "provider": "claude",
        "model": "claude-opus-5-5"
      }
    },
    "state-02": {
      "transition": "running",
      "normal_task_scheduled": true,
      "spawn_calls": 2,
      "normal_spawn_calls": 2,
      "created_worktrees": 2,
      "active_summary_total": 2,
      "first_spawn": {
        "name": "order-existing-0-execute",
        "skill": "execute",
        "provider": "claude",
        "model": "claude-opus-5-5"
      }
    }
  }
}
```
