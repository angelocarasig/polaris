Back to [[index]]

# Reopening Stopped Agents and Role Models

ALE-1's recovered driver couldn't reuse gatherer-1, which was stopped with no report when the order failed. `agent steer` reopened only `done` agents. Anything else went to `liveAgent`, which refused with "agent gatherer-1 is stopped", and the reducer refused to reopen failed or stopped agents. `agent discard` refused agents on the order branch. So the driver respawned from scratch and lost 15 minutes.

Now:
- `controlAgentSteer` sends every non-live agent to `agent_reopened`. The reducer reopens a failed or stopped agent that ran (has attempts) and has no report. The next session resumes its last Claude session through `reopenedRequest`. The steer is refused while the stopped session is still retiring or orphaned (`sessionStillStopping`), so two processes never resume one conversation.
- Discarding an order-branch agent only marks it `discarded` and logs it. Nothing is removed (`discardOrderBranchAgent`).
- `mergedWorkNote` puts "Your earlier work is merged into the order branch at <short head>; start from there." before a steer or reopen of a sub-branch agent whose branch is an ancestor of the order head. While the order is open, an ended agent's sub-branch worktree that is gone also counts as merged: `removeFinishedAgentWorktrees` removes it, and deletes the branch, only after a merge.
- Role default models: `config.AgentsConfig.RoleDefaults` reads `[agents.roles.<role>] model/effort`, else the built-in role models. `controlAgentSpawn` fills them in when the spawn has none, so `--model` is optional.
- `agent spawn --input` splits one value holding several existing paths (`splitInputs`). A value that exists whole, spaces included, stays whole.

Tests: `loop/agent_lifecycle_test.go`, `config/agent_roles_test.go`, `TestAgentSpawnSplitsAListOfInputs`.
