---
schema_version: 1
expected_failure: false
bug: false
source_hash: 33b88007b5a1b3fddb978744f5aa38901044db8c519726df3759feeacc5ab414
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
