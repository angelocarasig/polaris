---
schema_version: 1
expected_failure: false
bug: false
source_hash: 2dcef9021059a72752fe44e9f281e7ea4310b0070dc434f1feaea3310af688ed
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
