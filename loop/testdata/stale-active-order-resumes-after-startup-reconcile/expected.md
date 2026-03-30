---
schema_version: 1
expected_failure: false
bug: false
source_hash: 5896a24f46f66e160e8520bbf98f16afc242cfce6f67ab98ccc9873bdc2ec2fc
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
