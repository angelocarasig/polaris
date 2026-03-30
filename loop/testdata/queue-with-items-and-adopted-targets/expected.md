---
schema_version: 1
expected_failure: false
bug: false
source_hash: ba1f2ed9151599ca07c55e35e1247a2f65d58f59ca9ed7028965aa08fb979c40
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
