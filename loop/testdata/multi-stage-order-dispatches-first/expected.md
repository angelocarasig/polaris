---
schema_version: 1
expected_failure: false
bug: false
source_hash: 7261553cf6755aaf2014460bb1068c018034d740b1fc30fd392578b2bc7e6f9e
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
        "name": "pipeline-1-0-execute",
        "provider": "claude",
        "model": "claude-opus-5-5"
      }
    }
  }
}
```
