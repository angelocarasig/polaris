# Stage Message Schema

Emitted by agents via `polaris event emit --session $POLARIS_SESSION_ID stage_message --payload '<json>'`.

```json
{
  "message": "string — findings in natural language, for a human reviewer",
  "blocking": "boolean — if true, the stage is parked for human review instead of advancing. Omit or null = true"
}
```

## Blocking Behavior

- **`blocking: true` (or omitted)** — the loop does NOT advance. It parks the stage for human review in the Polaris UI, with the message as the reason, and also forwards the message to the scheduler if one is running.
- **`blocking: false`** — the loop advances to the next stage and forwards the message to a running scheduler for information.

## Examples

Quality accept:
```json
{ "message": "All checks pass. Tests green, scope clean.", "blocking": false }
```

Quality reject:
```json
{ "message": "Rejected: 3 high issues. [1] Missing test for edge case in handleCompletion. [2] Scope violation: modified cook_merge.go outside plan phase scope. [3] Error message uses expectation form.", "blocking": true }
```

Execute complete:
```json
{ "message": "Implementation complete. 3 files changed, 2 new tests added. Ready for review.", "blocking": true }
```
