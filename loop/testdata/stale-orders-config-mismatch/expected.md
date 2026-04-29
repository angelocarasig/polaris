---
schema_version: 1
expected_failure: false
bug: false
source_hash: a45e3d83e0503faab273a54b9e28a484c9bc0cb966c9b860ae1769c0fc659d0b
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
        "name": "stale-1-0-execute",
        "skill": "execute",
        "provider": "old-provider",
        "model": "old-model"
      }
    }
  }
}
```
