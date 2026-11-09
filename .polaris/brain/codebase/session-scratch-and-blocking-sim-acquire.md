Back to [[index]]

# Session Scratch and Blocking Sim Acquire

Two students in ALE-1 kept their lease ID in the same `/tmp/ale1-student-sim.json`, and verifiers waited on the simulator queue with `sleep 240` loops. Both came from agents having no private place for files and no way to block on a lease within one Bash call.

- **`POLARIS_SCRATCH`**: every order session gets a private directory, made by `Loop.dispatchSession` before the runtime starts it (`ensureScratch`). Agents: `<runtime>/orders/<order>/agents/<agent>/scratch`, shared by the agent's resumes. Stages: `<runtime>/orders/<order>/stages/<index>/scratch`. The scheduler session gets none.
- **`polaris sim acquire --wait`** defaults to 9m, under one 10-minute Bash call. On timeout it prints `{"status":"queued","lease_id",...}` and exits 3 (`exitCodeError`, handled in main.go) and keeps the lease queued. Calling it again resumes the same lease: the `sim_requested` reducer already returns a holder's existing non-failed lease, so the CLI only had to stop releasing on timeout.
- **`polaris sim release`** with no argument releases every lease of the caller (agent, else stage task key), read from the snapshot; skills never store lease IDs. **`polaris sim mine`** prints `udid name` (or `--json`) and exits 1 when nothing is held.

Agents other than the driver still have Claude's 2-minute default Bash timeout, so a skill must pass a longer timeout to the Bash call that blocks on `acquire --wait`.

See also [[codebase/pre-tool-use-hook-enforces-roles-worktrees-and-leases]].
