Back to [[index]]

# Jobs Outlive the Bash Call

An agent's Bash call ends after 10 minutes, so builds, full test runs and captures run as jobs (`polaris job run|wait|status|stop|list`, package `job/`). ALE-1's pilot lost 11 minutes when a foreground capture hit the limit, and verifiers polled background logs with `sleep 420`.

- `job run` starts the hidden `polaris job-runner` detached (`dispatcher.DetachProcess`: `Setsid` on Unix), with the caller's cwd and whole environment (POLARIS_AGENT_ID etc., so a job's `polaris sim acquire` holds as the agent). The runner starts the command in its own process group (`dispatcher.OwnProcessGroup`), so `stop` and `--timeout` kill the group and the runner survives to write `exit.json`.
- Files in `$POLARIS_SCRATCH/jobs/<name>/`: `job.json`, `process.json` (runner and command `procx.Identity`), `output.log`, `exit.json`, `stop.requested`. Without `POLARIS_SCRATCH`, an agent uses `orders/<order>/agents/<agent>/scratch/`, anyone else the temp dir.
- `job wait` (default 9m) exits 0 done, 1 failed, 3 still running and never kills. The exit code travels as `exitCodeError` to `main.reportExit`; an empty message prints nothing.
- The command runs without a shell; pipes need `sh -c`.

Tests: `job/job_test.go` uses `TestMain` so the test binary stands in for the runner (like `dispatcher/session_host_test.go`), including a caller that exits at once (`TestJobOutlivesItsCaller`).

See [[codebase/sessions-outlive-polaris-under-a-session-host]], [[codebase/never-signal-an-unverified-pid]].
