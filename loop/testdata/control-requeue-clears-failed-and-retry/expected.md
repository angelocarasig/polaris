---
schema_version: 1
expected_failure: false
bug: false
source_hash: d210a425f67173c110a8819c63da01515f7527a50f8b7b1dbc48fdca91b706d5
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
        "name": "requeue-1-0-execute",
        "skill": "execute",
        "provider": "claude",
        "model": "claude-opus-5-5"
      }
    }
  }
}
```
