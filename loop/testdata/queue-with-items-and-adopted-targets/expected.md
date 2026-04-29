---
schema_version: 1
expected_failure: false
bug: false
source_hash: 71785e6d7bd0d54a362452612dbd65c2c2059f1ac6c45bd2af3ec41f369f7758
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
