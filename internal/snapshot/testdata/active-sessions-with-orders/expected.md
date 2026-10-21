---
schema_version: 1
expected_failure: false
bug: false
source_hash: e87e3874133c3621811007af2199e4626c6c7c7874123ea07e86b4b913edbe5a
---

## Expected Snapshot

```json
{
  "updated_at": "2026-02-27T12:00:00Z",
  "loop_state": "running",
  "sessions": [
    {
      "id": "cook-a",
      "display_name": "Chef Alpha",
      "status": "running",
      "runtime": "",
      "provider": "claude",
      "model": "claude-sonnet-5-5",
      "total_cost_usd": 0,
      "duration_seconds": 9223372036,
      "last_activity": "2026-02-27T12:00:00Z",
      "current_action": "",
      "health": "",
      "context_window_usage_pct": 0,
      "retry_count": 0,
      "idle_seconds": 0,
      "loop_state": "",
      "task_key": "execute"
    },
    {
      "id": "cook-b",
      "display_name": "Chef Beta",
      "status": "running",
      "runtime": "",
      "provider": "claude",
      "model": "claude-sonnet-5-5",
      "total_cost_usd": 0,
      "duration_seconds": 9223372036,
      "last_activity": "2026-02-27T12:00:00Z",
      "current_action": "",
      "health": "",
      "context_window_usage_pct": 0,
      "retry_count": 0,
      "idle_seconds": 0,
      "loop_state": "",
      "task_key": "review"
    }
  ],
  "active": [
    {
      "id": "cook-a",
      "display_name": "Chef Alpha",
      "status": "running",
      "runtime": "",
      "provider": "claude",
      "model": "claude-sonnet-5-5",
      "total_cost_usd": 0,
      "duration_seconds": 9223372036,
      "last_activity": "2026-02-27T12:00:00Z",
      "current_action": "",
      "health": "",
      "context_window_usage_pct": 0,
      "retry_count": 0,
      "idle_seconds": 0,
      "loop_state": "",
      "task_key": "execute"
    },
    {
      "id": "cook-b",
      "display_name": "Chef Beta",
      "status": "running",
      "runtime": "",
      "provider": "claude",
      "model": "claude-sonnet-5-5",
      "total_cost_usd": 0,
      "duration_seconds": 9223372036,
      "last_activity": "2026-02-27T12:00:00Z",
      "current_action": "",
      "health": "",
      "context_window_usage_pct": 0,
      "retry_count": 0,
      "idle_seconds": 0,
      "loop_state": "",
      "task_key": "review"
    }
  ],
  "recent": [],
  "orders": [
    {
      "id": "order-1",
      "title": "Implement feature A",
      "stages": [
        {
          "task_key": "execute",
          "skill": "execute",
          "provider": "claude",
          "model": "claude-sonnet-5-5",
          "status": "running",
          "session_id": "cook-a"
        }
      ],
      "status": "active",
      "driver": null,
      "agents": [],
      "handover": []
    },
    {
      "id": "order-2",
      "title": "Review feature B",
      "stages": [
        {
          "task_key": "execute",
          "skill": "execute",
          "provider": "claude",
          "model": "claude-sonnet-5-5",
          "status": "completed"
        },
        {
          "task_key": "review",
          "skill": "review",
          "provider": "claude",
          "model": "claude-sonnet-5-5",
          "status": "running",
          "session_id": "cook-b"
        }
      ],
      "status": "active",
      "driver": null,
      "agents": [],
      "handover": []
    }
  ],
  "backlog": [],
  "active_order_ids": [
    "order-1",
    "order-2"
  ],
  "action_needed": [],
  "events_by_session": {},
  "feed_events": [],
  "total_cost_usd": 0,
  "session_costs": {
    "cook-a": 0,
    "cook-b": 0
  },
  "mode": "",
  "max_concurrency": 3,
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
