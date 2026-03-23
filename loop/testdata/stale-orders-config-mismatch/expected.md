---
schema_version: 1
expected_failure: false
bug: false
source_hash: 1f16811f905d024183c4236690b45d6c939354ca6b02aaeb0107559e7450269a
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
