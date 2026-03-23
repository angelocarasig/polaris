---
schema_version: 1
expected_failure: false
bug: false
source_hash: 8c464a2ebcc8964787b6191184b0751d5f89d19dcc31e956b203c33653c9aa9e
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
