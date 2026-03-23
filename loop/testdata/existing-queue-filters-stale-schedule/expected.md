---
schema_version: 1
expected_failure: false
bug: false
source_hash: 4f94c6681bf57e35d0bc2e0dd7b78582b43fc6adf4e5a8a3989b3398fae91e85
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
        "name": "42-0-execute",
        "provider": "codex",
        "model": "gpt-5.4"
      }
    }
  }
}
```
