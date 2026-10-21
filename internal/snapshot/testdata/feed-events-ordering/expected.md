---
schema_version: 1
expected_failure: false
bug: false
source_hash: 31db2b9064849aed92a56daf2efce9a5e59fabf835d0da2ffe2f9b7ee8a2e428
---

## Expected Snapshot

```json
{
  "updated_at": "2026-02-27T12:00:00Z",
  "loop_state": "running",
  "sessions": [],
  "active": [],
  "recent": [],
  "orders": [],
  "backlog": [],
  "active_order_ids": [],
  "action_needed": [],
  "events_by_session": {},
  "feed_events": [
    {
      "session_id": "loop",
      "agent_name": "loop",
      "task_type": "",
      "at": "2026-02-27T11:01:00Z",
      "label": "Bootstrap",
      "body": "Bootstrap completed",
      "category": "bootstrap"
    },
    {
      "session_id": "chef",
      "agent_name": "cook-a",
      "task_type": "",
      "at": "2026-02-27T11:02:00Z",
      "label": "Steer",
      "body": "focus on tests",
      "category": "steer"
    },
    {
      "session_id": "loop",
      "agent_name": "loop",
      "task_type": "",
      "at": "2026-02-27T11:03:00Z",
      "label": "Rebuild",
      "body": "Registry rebuilt — added: [execute], removed: []",
      "category": "registry_rebuild"
    },
    {
      "session_id": "chef",
      "agent_name": "cook-b",
      "task_type": "",
      "at": "2026-02-27T11:04:00Z",
      "label": "Steer",
      "body": "fix the bug",
      "category": "steer"
    }
  ],
  "total_cost_usd": 0,
  "session_costs": {},
  "mode": "",
  "max_concurrency": 0,
  "warnings": null,
  "tracker": {
    "provider": "",
    "label": ""
  },
  "links": {
    "tracker_url": "",
    "repo_url": ""
  },
  "issue_creates": [],
  "simulators": {
    "capacity": 0,
    "leases": []
  }
}
```
