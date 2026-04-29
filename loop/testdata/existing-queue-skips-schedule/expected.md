---
schema_version: 1
expected_failure: false
bug: false
source_hash: b833f1bb089ff9040d01e53d79a09ed2eb3de0b07391bce990e6bb8039d4be9a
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
        "name": "42-0-execute",
        "provider": "codex",
        "model": "gpt-5.4"
      }
    }
  }
}
```
