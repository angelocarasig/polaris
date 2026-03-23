---
schema_version: 1
expected_failure: false
bug: false
source_hash: 6d5a544124516e7f3f910018b3698e1b5324c6db8c06a292333b6c6775bda00b
---

## Expected Snapshot

```json
{
  "updated_at": "2026-02-27T12:00:00Z",
  "loop_state": "running",
  "sessions": [],
  "active": [],
  "recent": [],
  "orders": [
    {
      "id": "review-1",
      "title": "Feature with conflict",
      "stages": [
        {
          "task_key": "execute",
          "skill": "execute",
          "provider": "claude",
          "model": "claude-sonnet-5-5",
          "status": "active"
        }
      ],
      "status": "active"
    }
  ],
  "active_order_ids": [
    "review-1"
  ],
  "action_needed": [],
  "events_by_session": {},
  "feed_events": [],
  "total_cost_usd": 0,
  "pending_reviews": [
    {
      "order_id": "review-1",
      "stage_index": 0,
      "task_key": "execute",
      "worktree_name": "review-1-0-execute",
      "worktree_path": "/tmp/wt/review-1-0-execute",
      "session_id": "cook-review",
      "reason": "merge conflict on branch polaris/cook-review"
    }
  ],
  "pending_review_count": 1,
  "mode": "",
  "max_concurrency": 0,
  "warnings": null
}
```
