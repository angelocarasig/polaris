// Package cmdmeta defines CLI command metadata shared between root command
// wiring and the polaris skill generator. This is the single source of truth
// for command names and descriptions.
package cmdmeta

// Flag describes a CLI flag.
type Flag struct {
	Name    string // long name (e.g. "once")
	Short   string // short name (e.g. "o"), empty if none
	Type    string // "bool", "string", "int", "float64", "[]string"
	Default string // default value as string, empty if zero
	Desc    string // description
}

// Command describes a CLI command or subcommand.
type Command struct {
	Name        string
	Short       string
	Flags       []Flag
	Subcommands []Command
}

// Commands returns the full command tree metadata.
func Commands() []Command {
	return []Command{
		{Name: "start", Short: "Run the scheduling loop", Flags: []Flag{
			{Name: "once", Type: "bool", Desc: "Run one scheduling cycle and exit"},
		}},
		{Name: "version", Short: "Print polaris version"},
		{Name: "status", Short: "Show compact runtime status"},
		{Name: "skills", Short: "List resolved skills", Subcommands: []Command{
			{Name: "list", Short: "List all resolved skills"},
			{Name: "install", Short: "Link the shared skills library into ~/.polaris/skills, removing links to deleted skills", Flags: []Flag{
				{Name: "from", Type: "string", Desc: "Skills library to link from (default: <project>/library/skills)"},
			}},
			{Name: "path", Short: "Print the folder a skill resolves to"},
		}},
		{Name: "schema", Short: "Print generated schema docs for Polaris runtime contracts", Subcommands: []Command{
			{Name: "list", Short: "List available schema targets"},
		}},
		{Name: "worktree", Short: "Manage linked git worktrees", Subcommands: []Command{
			{Name: "create", Short: "Create a new linked worktree", Flags: []Flag{
				{Name: "from", Type: "string", Desc: "Branch or commit to base the new worktree on (default: HEAD)"},
			}},
			{Name: "exec", Short: "Run command inside worktree (CWD-safe)"},
			{Name: "merge", Short: "Merge a worktree branch into a target branch", Flags: []Flag{
				{Name: "into", Type: "string", Desc: "Target branch to merge into (default: integration branch)"},
			}},
			{Name: "cleanup", Short: "Remove a worktree without merging", Flags: []Flag{
				{Name: "force", Type: "bool", Desc: "Remove even when unmerged commits exist"},
			}},
			{Name: "list", Short: "List all worktrees with merge status"},
			{Name: "prune", Short: "Remove merged and patch-equivalent worktrees"},
			{Name: "hook", Short: "Run worktree session hook"},
		}},
		{Name: "event", Short: "Manage loop events", Subcommands: []Command{
			{Name: "emit", Short: "Emit an external event", Flags: []Flag{
				{Name: "payload", Type: "string", Desc: "Event payload as JSON"},
				{Name: "session", Type: "string", Desc: "Session ID (writes to session event log instead of loop event log)"},
			}},
		}},
		{Name: "proof", Short: "Register and inspect an order's proof", Subcommands: []Command{
			{Name: "add", Short: "Copy a proof file into the order's proof directory and record it", Flags: []Flag{
				{Name: "kind", Type: "string", Desc: "Proof kind: video, screenshot, tests, perf, docs or quality"},
				{Name: "title", Type: "string", Desc: "Short title shown in the PR and review UI"},
				{Name: "caption", Type: "string", Desc: "Optional caption"},
				{Name: "meta-json", Type: "string", Desc: "JSON object file with kind-specific metadata, or - for stdin"},
				{Name: "stage", Type: "string", Desc: "Stage task key (default: $POLARIS_TASK_KEY)"},
			}},
			{Name: "list", Short: "Print the order's proof manifest", Flags: []Flag{
				{Name: "order", Type: "string", Desc: "Order ID (default: $POLARIS_ORDER_ID)"},
			}},
			{Name: "config", Short: "Print proof directories and settings for skill scripts", Flags: []Flag{
				{Name: "json", Type: "bool", Desc: "Print as JSON"},
			}},
			{Name: "map", Short: "Read the project's feature map of screens and the actions between them", Subcommands: []Command{
				{Name: "path", Short: "Print the steps from the map's start, or another screen, to a screen", Flags: []Flag{
					{Name: "from", Type: "string", Desc: "Screen to start from (default: the map's start)"},
					{Name: "allow-system", Type: "bool", Desc: "Also take steps that need something outside the app"},
					{Name: "map", Type: "string", Desc: "Feature map file (default: [proof] feature_map, or the one tracked *screens.json)"},
					{Name: "json", Type: "bool", Desc: "Print as JSON"},
				}},
				{Name: "check", Short: "Fail naming each broken screen or edge in the feature map", Flags: []Flag{
					{Name: "map", Type: "string", Desc: "Feature map file (default: [proof] feature_map, or the one tracked *screens.json)"},
				}},
			}},
		}},
		{Name: "agent", Short: "Run an order's role agents: the driver's way to act", Subcommands: []Command{
			{Name: "spawn", Short: "Queue an agent for the order", Flags: []Flag{
				{Name: "order", Type: "string", Desc: "Order ID (default: $POLARIS_ORDER_ID)"},
				{Name: "role", Type: "string", Desc: "Agent role, such as student or tester"},
				{Name: "skill", Type: "string", Desc: "Skill the agent runs"},
				{Name: "model", Type: "string", Desc: "Model the agent runs on (default: the role's, from [agents.roles.<role>] or built in)"},
				{Name: "effort", Type: "string", Desc: "Reasoning effort: low, medium or high (default: the role's, from [agents.roles.<role>])"},
				{Name: "branch", Type: "string", Default: "order", Desc: "order to work on the order branch, sub for a sub-branch in a worktree of its own"},
				{Name: "id", Type: "string", Desc: "Agent ID (default: <role>-<n>)"},
				{Name: "goal", Type: "string", Desc: "The condition the agent works toward"},
				{Name: "criterion", Type: "[]string", Desc: "A success criterion; repeat for each"},
				{Name: "input", Type: "[]string", Desc: "A path the agent reads first, such as an earlier report; repeat for each, or list existing paths in one value"},
				{Name: "constraint", Type: "[]string", Desc: "Something the agent must not do; repeat for each"},
				{Name: "scope", Type: "[]string", Desc: "A file or area the agent works in; repeat for each"},
				{Name: "report-format", Type: "string", Desc: "What the report holds (default: a summary with each criterion met or not)"},
				{Name: "brief", Type: "string", Desc: "A file whose text the brief ends with, as notes"},
				{Name: "allow-markdown", Type: "bool", Desc: "Let the agent create new markdown files"},
			}},
			{Name: "status", Short: "Print the order's agents, or one agent, as JSON", Flags: []Flag{
				{Name: "order", Type: "string", Desc: "Order ID (default: $POLARIS_ORDER_ID)"},
			}},
			{Name: "steer", Short: "Send a message into a running agent's session, or reopen an ended one with it", Flags: []Flag{
				{Name: "order", Type: "string", Desc: "Order ID (default: $POLARIS_ORDER_ID)"},
			}},
			{Name: "stop", Short: "Stop an agent and its session", Flags: []Flag{
				{Name: "order", Type: "string", Desc: "Order ID (default: $POLARIS_ORDER_ID)"},
				{Name: "reason", Type: "string", Desc: "Why the agent is stopped"},
			}},
			{Name: "watch", Short: "Wait once for an agent to change status or stall, backing off across calls", Flags: []Flag{
				{Name: "order", Type: "string", Desc: "Order ID (default: $POLARIS_ORDER_ID)"},
				{Name: "min", Type: "string", Default: "30s", Desc: "First call's wait"},
				{Name: "max", Type: "string", Default: "9m", Desc: "Longest wait of one call, at most 9m"},
				{Name: "since", Type: "string", Desc: "The token the last watch printed, to carry on from it"},
				{Name: "agent", Type: "string", Desc: "Watch only this agent; repeat for each (default: all the order's agents)"},
			}},
			{Name: "merge", Short: "Merge an agent's sub-branch into the order branch", Flags: []Flag{
				{Name: "order", Type: "string", Desc: "Order ID (default: $POLARIS_ORDER_ID)"},
			}},
			{Name: "discard", Short: "Give up a failed or stopped agent: remove its sub-branch and worktree, unmerged, or only mark it on the order branch", Flags: []Flag{
				{Name: "order", Type: "string", Desc: "Order ID (default: $POLARIS_ORDER_ID)"},
				{Name: "force", Type: "bool", Desc: "Drop the worktree's uncommitted changes too"},
				{Name: "reject", Type: "bool", Desc: "Reject a done agent's unmerged work and discard it"},
			}},
			{Name: "report", Short: "Register the calling agent's report", Flags: []Flag{
				{Name: "order", Type: "string", Desc: "Order ID (default: $POLARIS_ORDER_ID)"},
				{Name: "id", Type: "string", Desc: "Agent ID (default: $POLARIS_AGENT_ID)"},
				{Name: "summary", Type: "string", Desc: "The report: what the agent did and found"},
				{Name: "blocked", Type: "bool", Desc: "The agent cannot go on without the driver"},
			}},
		}},
		{Name: "order", Short: "Act on an order as a whole: the driver's last step", Subcommands: []Command{
			{Name: "ready", Short: "Finish the order: its drive stage completes and its PR goes to review", Flags: []Flag{
				{Name: "order", Type: "string", Desc: "Order ID (default: $POLARIS_ORDER_ID)"},
			}},
			{Name: "timeline", Short: "Print Polaris's own account of an order: agents, sessions, time, cost, failures and idle gaps", Flags: []Flag{
				{Name: "order", Type: "string", Desc: "Order ID (default: $POLARIS_ORDER_ID)"},
				{Name: "json", Type: "bool", Desc: "Print JSON instead of markdown"},
			}},
		}},
		{Name: "job", Short: "Run a long command detached, outliving the calling shell, and wait on it", Subcommands: []Command{
			{Name: "run", Short: "Start a command as a named job; its output goes to $POLARIS_SCRATCH/jobs/<name>/output.log", Flags: []Flag{
				{Name: "name", Type: "string", Desc: "Job name (required)"},
				{Name: "timeout", Type: "duration", Desc: "Kill the job when it runs longer (default: no limit)"},
			}},
			{Name: "wait", Short: "Wait for a job to end; exit 0 done, 1 failed, 3 still running (the job keeps running)", Flags: []Flag{
				{Name: "timeout", Type: "duration", Default: "9m0s", Desc: "How long to wait"},
			}},
			{Name: "status", Short: "Print a job's status as JSON"},
			{Name: "stop", Short: "Stop a job and everything it started"},
			{Name: "list", Short: "List the caller's jobs"},
		}},
		{Name: "issue", Short: "File tracker issues", Subcommands: []Command{
			{Name: "create", Short: "File a tracker issue through the loop, such as a cleanup in the backlog", Flags: []Flag{
				{Name: "title", Type: "string", Desc: "Issue title (required)"},
				{Name: "description", Type: "string", Desc: "Issue description, markdown"},
				{Name: "description-file", Type: "string", Desc: "Read the description from this file, or - for stdin"},
				{Name: "label", Type: "[]string", Desc: "Label to add; repeat for more"},
				{Name: "backlog", Type: "bool", Desc: "File it in the tracker's backlog, which Polaris does not schedule"},
				{Name: "request-id", Type: "string", Desc: "Request ID that makes a repeat file nothing new (default: from the order, title and description)"},
				{Name: "wait", Type: "bool", Desc: "Wait until the tracker files it, then print its key and URL"},
				{Name: "timeout", Type: "duration", Default: "2m0s", Desc: "How long --wait waits"},
			}},
		}},
		{Name: "sim", Short: "Lease a clone of the golden simulator, shared by every order", Subcommands: []Command{
			{Name: "acquire", Short: "Lease a simulator, or queue for one", Flags: []Flag{
				{Name: "order", Type: "string", Desc: "Order ID (default: $POLARIS_ORDER_ID)"},
				{Name: "agent", Type: "string", Desc: "Agent that holds the simulator (default: $POLARIS_AGENT_ID)"},
				{Name: "stage", Type: "string", Desc: "Stage that holds the simulator, outside an agent (default: $POLARIS_TASK_KEY)"},
				{Name: "wait", Type: "bool", Desc: "Wait until the simulator is cloned, then print its udid"},
				{Name: "timeout", Type: "string", Default: "9m", Desc: "How long --wait waits; the lease stays queued after it (exit 3)"},
			}},
			{Name: "release", Short: "Release a lease, or with none every lease the caller holds, and delete its simulator", Flags: []Flag{
				{Name: "order", Type: "string", Desc: "Order ID (default: $POLARIS_ORDER_ID)"},
				{Name: "agent", Type: "string", Desc: "Agent that holds the simulator (default: $POLARIS_AGENT_ID)"},
				{Name: "stage", Type: "string", Desc: "Stage that holds the simulator, outside an agent (default: $POLARIS_TASK_KEY)"},
			}},
			{Name: "mine", Short: "Print the simulator the caller holds, or fail when it holds none", Flags: []Flag{
				{Name: "order", Type: "string", Desc: "Order ID (default: $POLARIS_ORDER_ID)"},
				{Name: "agent", Type: "string", Desc: "Agent that holds the simulator (default: $POLARIS_AGENT_ID)"},
				{Name: "stage", Type: "string", Desc: "Stage that holds the simulator, outside an agent (default: $POLARIS_TASK_KEY)"},
				{Name: "json", Type: "bool", Desc: "Print {status, lease_id, udid, name}"},
			}},
		}},
		{Name: "enforce", Short: "Run the checks Polaris enforces in agent sessions", Subcommands: []Command{
			{Name: "hook", Short: "Handle a Claude Code hook event (pre-tool-use or post-tool-use) from stdin"},
			{Name: "commits", Short: "Fail when a commit since the base breaks the one-line format or mentions AI", Flags: []Flag{
				{Name: "base", Type: "string", Desc: "Commit to check from (default: the order's base commit)"},
				{Name: "order", Type: "string", Desc: "Order whose base commit to check from (default: $POLARIS_ORDER_ID)"},
			}},
			{Name: "ratchet", Short: "Fail when a quick-fix pattern occurs more often than at the base commit", Flags: []Flag{
				{Name: "base", Type: "string", Desc: "Commit to compare with (default: the order's base commit)"},
				{Name: "order", Type: "string", Desc: "Order whose base commit to compare with (default: $POLARIS_ORDER_ID)"},
			}},
		}},
		{Name: "reset", Short: "Clear all runtime state"},
		{Name: "migrate", Short: "Convert a legacy project to the .polaris/ layout", Flags: []Flag{
			{Name: "apply", Type: "bool", Desc: "Execute the migration plan instead of only printing it"},
		}},
	}
}

// Short returns the Short description for a command by name path.
// For top-level: Short("start"). For sub: Short("plan", "create").
func Short(names ...string) string {
	cmds := Commands()
	for i, name := range names {
		for _, cmd := range cmds {
			if cmd.Name == name {
				if i == len(names)-1 {
					return cmd.Short
				}
				cmds = cmd.Subcommands
				break
			}
		}
	}
	return ""
}
