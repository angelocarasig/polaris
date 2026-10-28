Back to [[index]]

# Control File Appends Take the Lock

`.polaris/state/control.ndjson` has several writers: the server (UI buttons) and the `polaris agent` CLI (drivers). The loop reads and truncates the file under `control.lock`. Every writer must append through `loop.AppendControlCommand`, which takes that lock; an unlocked append that lands while the loop truncates is lost silently.

`loop.SendControl` appends a command with a unique ID and polls `control-ack.ndjson` for its ack, so a CLI command can report the loop's answer (or "is `polaris start` running for this project?" on timeout).

Found in plan 121 phase 4: [[archive/plans/121-driver-pipeline/phase-04-agent-cli]].
