Back to [[index]]

# Claude Code's Goal Feature and Agent Reports

Claude Code's `/goal <condition>` keeps a session working until a small model judges the condition met. It is a session-scoped prompt-based Stop hook. It is documented only as a typed command or a `claude -p "/goal …"` prompt string: no flag, environment variable or settings key sets it, and it is not documented over `--input-format stream-json`, which is how Polaris sends prompts. So Polaris does not use it.

Polaris's equivalent for agents (plan 121 phase 6):
- An agent is done only after `polaris agent report` (with `--blocked` when it needs the driver).
- A `--settings` Stop hook blocks stopping until the report exists, which is the documented way to get the same effect inside one session.
- A session that still ends cleanly without a report is resumed with `claude --resume <uuid>` and "Goal not met yet", up to 3 times. The UUID is the `session_id` on any `raw.ndjson` line. A crashed session is not resumed.

See [[archive/plans/121-driver-pipeline/phase-06-handover-and-goals]].
