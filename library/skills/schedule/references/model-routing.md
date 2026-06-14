# Model Routing

| Task type | Provider | Model |
|-----------|----------|-------|
| Tiny/small tasks (no deep thinking needed) | claude | claude-sonnet-5-5 |
| Implementation, execution, coding | claude | claude-opus-5-5 |
| Judgment, strategy, planning, review | claude | claude-opus-5-5 |

Use sonnet for small, mechanical tasks (simple renames, one-liner fixes, straightforward additions). Use opus for anything requiring multi-step reasoning or cross-file coordination. When uncertain, use opus.

## Delivery pipeline defaults

| Stage | Model | Why |
|-------|-------|-----|
| `plan` | claude-opus-5-5 | Design judgment |
| `execute` | claude-opus-5-5; claude-sonnet-5-5 for small, single-concern items | Implementation |
| `verify-ios` | claude-opus-5-5 | Writes and debugs AXe flows against a live simulator |
| `test-proof` | claude-sonnet-5-5 | Scripts run the suite and build the proof; the agent only reads results |
| `docs` | claude-sonnet-5-5 | Targeted doc edits from a known diff |
| `quality` | claude-opus-5-5 | Review judgment over the diff and proof |
| `reflect` | claude-opus-5-5 | Deciding what is worth keeping |
| `meditate` | claude-opus-5-5 | Vault-wide judgment |

Raise a sonnet stage to opus when `recent_history` shows it failed on that order before.
