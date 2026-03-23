---
schema_version: 1
expected_failure: false
bug: false
source_hash: 4781bb78044ae84107c500f617c0a4e21bbf2351373e57ec20b3185a2ed3a53c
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
          "status": "active",
          "session_id": "cook-a"
        }
      ],
      "status": "active"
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
          "status": "active",
          "session_id": "cook-b"
        }
      ],
      "status": "active"
    }
  ],
  "active_order_ids": [
    "order-1",
    "order-2"
  ],
  "action_needed": [],
  "events_by_session": {},
  "feed_events": [],
  "total_cost_usd": 0,
  "pending_reviews": [],
  "pending_review_count": 0,
  "mode": "",
  "max_concurrency": 3,
  "warnings": null
}
```
