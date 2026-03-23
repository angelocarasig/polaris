---
schema_version: 1
expected_failure: false
bug: false
source_hash: 90c55e25438306e0296b7a40cbdbc73d18b5ab1eb4f1c3532c2577fb8d76744a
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
      "created_worktrees": 1,
      "active_summary_total": 2,
      "first_spawn": {
        "name": "fix-uncommitted-ui-changes-0-oops",
        "skill": "oops",
        "provider": "codex",
        "model": "gpt-5.4"
      }
    }
  }
}
```
