# Model Routing

| Task type | Provider | Model |
|-----------|----------|-------|
| Tiny/small tasks (no deep thinking needed) | claude | claude-sonnet-5-5 |
| Implementation, execution, coding | claude | claude-opus-5-5 |
| Judgment, strategy, planning, review | claude | claude-opus-5-5 |

Use sonnet for small, mechanical tasks (simple renames, one-liner fixes, straightforward additions). Use opus for anything requiring multi-step reasoning or cross-file coordination. When uncertain, use opus.
