---
schema_version: 1
expected_failure: false
bug: false
source_hash: 2bb87a65c6d02274e17b630ee1b682da2ed12c9e00b8e91bce67b94aee8a92cb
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
        "name": "plan-42-0-execute",
        "skill": "execute",
        "provider": "claude",
        "model": "claude-opus-5-5"
      }
    }
  }
}
```
