Back to [[index]]

# Sessions Outlive Polaris Under a Session Host

Restarting `polaris start` must not kill running agents. Each local session runs under `polaris session-host --dir <session dir> -- <agent...>` (hidden command, `dispatcher/session_host.go`), started detached (`Setsid`, output to `host.log`, no pipes held by Polaris). The host owns the agent's pipes; Polaris talks to it through files in the session directory:

- **Output:** the host runs the stamp processor, writing `raw.ndjson` and `canonical.ndjson`. Polaris follows `canonical.ndjson` from a byte offset (whole lines only) and saves it to `canonical.offset` (throttled, and on detach/finish), so a reattach logs no event twice.
- **Input:** Polaris appends whole lines to `stdin.ndjson`; the host forwards them. `stdin.eof` closes the agent's stdin once all is forwarded (codex writes the prompt and the marker up front).
- **Exit:** the host writes `exit.json` atomically after the output is drained. Done = `exit.json` plus a drained tail; host gone without it = crashed.
- **Signals:** the agent shares the host's process group; `process.json` names the host (`"host": true`), so Terminate/ForceKill reach both. The host catches SIGTERM/SIGINT/SIGHUP with `signal.Notify` (never `Ignore`: an ignored disposition is inherited by the agent) and waits for the agent.

`Loop.Shutdown` detaches sessions that can run on (`runtime.Detach`) and stops only the rest (sprites, mocks, retiring agents). Watchers stop on `l.detaching` instead of waiting for `Done`. Startup (`loop/reattach.go`) reattaches the running stage's session from its last canonical attempt (attempt number parsed from the attempt ID) as a real active cook, and running/blocked agents' sessions as their handles, before shallow adoption and stale-stage reset run. A session with no live host and no `exit.json` falls through to the old handling.

Reattach restores what the consumed prefix established: cost, completion flags, whether the prompt was logged, and the Claude controller's turn state (user messages sent vs results seen).

Regression tests: `TestRestartKeepsSessionsRunning` (loop), `TestProcessSessionReattachPicksUpWhereItStopped`, `TestSessionHost*` (dispatcher). Windows builds, but a host there is ended alone: its agent is not in a group Polaris can signal.

See [[codebase/never-signal-an-unverified-pid]], [[codebase/adopted-session-reconciliation]], [[codebase/stage-sessions-come-from-canonical-attempts]].
