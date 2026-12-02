// Package generate produces auto-generated files from source metadata.
package generate

//go:generate go run ./cmd/gen-skill

// GenerateSkillContent returns the full SKILL.md content for the polaris skill.
// The content is static — editorial structure (grouped CLI tables, usage
// examples) doesn't benefit from code generation. The generator exists so CI
// can verify the checked-in snapshot matches this source of truth.
func GenerateSkillContent() (string, error) {
	return skillContent, nil
}

var skillContent = `---
name: polaris
description: >-
  Operate the Polaris CLI — explain commands, find flags, create/edit .polaris/config.toml config.
  Also covers writing skills for Polaris: the orders pipeline, task-type schedule fields,
  stage composition, and the orders-next.json schema. Use when running polaris commands,
  editing .polaris/config.toml, writing or updating a skill's schedule field, authoring new
  task-type skills, or asking "how to run polaris", "polaris help", "configure polaris".
---

# Polaris

Skills that run themselves. Write skills with a ` + "`" + `schedule:` + "`" + ` field describing when they should run. Polaris's scheduler agent reads those descriptions, writes orders, and the loop spawns agents in isolated worktrees to do the work.

## How the Loop Works

1. **Brief** — Polaris gathers project state into ` + "`.polaris/state/mise.json`" + ` (backlog, active agents, history, capacity, registered skills)
2. **Schedule** — the scheduler agent reads mise, writes ` + "`.polaris/state/orders-next.json`" + `
3. **Dispatch** — Polaris promotes each order with one stage, ` + "`drive`" + `, and starts its driver session (Opus, high effort)
4. **Drive** — the driver runs the order's role agents through ` + "`polaris agent`" + ` in the order's worktree and sub-branches, then runs ` + "`polaris order ready`" + `. Commit messages are one line, ` + "`<type>: <subject>`" + `, with no AI attribution (see the ` + "`ai-attribution`" + ` skill); Polaris removes trailers and bodies before it pushes
5. **Review** — Polaris opens the order's PR with its proof; approval (tracker state Merging) adds a ` + "`land`" + ` stage that squash-merges it, rework (Rework) re-enters the driver with the review comments as requirements

## Skills

A skill is a directory with a ` + "`SKILL.md`" + `. The body is the agent's instructions. The frontmatter is metadata.

**General skills** (no ` + "`schedule:`" + `) are invoked directly by agents. Examples: ` + "`ai-attribution`" + `, ` + "`debugging`" + `.

**Scheduled skills** (with ` + "`schedule:`" + `) run autonomously. The scheduler reads the ` + "`schedule:`" + ` value as prose and uses judgment to decide when conditions are met.

` + "```yaml" + `
---
name: review
description: Reviews an order's diff and proof.
schedule: "Follow-up stage after implement. Cross-provider review preferred."
---
` + "```" + `

Skills live in ` + "`.polaris/skills/`" + ` by default, then the shared ` + "`~/.polaris/skills/`" + `. Paths in ` + "`skills.paths`" + ` are searched in order; first match wins.

For the full guide on writing skills, orders, and schedule fields, see [references/skill-authoring.md](references/skill-authoring.md).

## Configuration

Polaris reads ` + "`.polaris/config.toml`" + ` in the project. Scaffolded on first ` + "`polaris start`" + `. Most projects only need:

` + "```toml" + `
mode = "supervised"  # auto | supervised | manual

[routing.defaults]
provider = "claude"
model = "claude-opus-5-5"

[skills]
paths = [".polaris/skills", "~/.polaris/skills"]
` + "```" + `

Full config reference: [references/configuration.md](references/configuration.md)

## CLI

All commands accept ` + "`--project-dir`" + ` (default: current directory, env: ` + "`POLARIS_PROJECT_DIR`" + `).

### Core

| Command | Description |
|---------|-------------|
| ` + "`polaris start`" + ` | Start the polaris loop |
| ` + "`polaris start --once`" + ` | Run one scheduling cycle and exit |
| ` + "`polaris status`" + ` | Show runtime status (active agents, queue depth, loop state) |
| ` + "`polaris reset`" + ` | Clear all runtime state (refuses if loop is running) |
| ` + "`polaris migrate`" + ` | Print the plan to convert a legacy project (root config file, ` + "`.agents/`" + `, ` + "`brain/`" + `, ` + "`.worktrees/`" + `) to the ` + "`.polaris/`" + ` layout |
| ` + "`polaris migrate --apply`" + ` | Execute that plan (refuses while a Polaris lock is held or from a linked worktree) |

### Skills & Schemas

| Command | Description |
|---------|-------------|
| ` + "`polaris skills`" + ` | List resolved skills |
| ` + "`polaris skills list`" + ` | List all resolved skills |
| ` + "`polaris skills install`" + ` | Link each skill in ` + "`<project>/library/skills`" + ` into ` + "`~/.polaris/skills`" + ` as an absolute symlink. Re-running changes nothing; refuses if a real folder or another link has the same name |
| ` + "`polaris skills install --from <dir>`" + ` | Link from another skills library |
| ` + "`polaris schema <target>`" + ` | Print schema docs for a target |
| ` + "`polaris schema list`" + ` | List available schema targets (` + "`mise`" + `, ` + "`orders`" + `, ` + "`status`" + `) |

### Worktrees

| Command | Description |
|---------|-------------|
| ` + "`polaris worktree create <name>`" + ` | Create a new linked worktree |
| ` + "`polaris worktree create <name> --from <ref>`" + ` | Create from a specific branch or commit |
| ` + "`polaris worktree exec <name> <command...>`" + ` | Run a command inside a worktree (CWD-safe) |
| ` + "`polaris worktree merge <name>`" + ` | Merge a worktree branch into integration branch |
| ` + "`polaris worktree merge <name> --into <branch>`" + ` | Merge into a specific target branch |
| ` + "`polaris worktree list`" + ` | List all worktrees with merge status |
| ` + "`polaris worktree prune`" + ` | Remove merged and patch-equivalent worktrees |
| ` + "`polaris worktree cleanup <name>`" + ` | Remove a worktree without merging |
| ` + "`polaris worktree cleanup <name> --force`" + ` | Remove even with unmerged commits |
| ` + "`polaris worktree hook`" + ` | Run worktree session hook (used internally) |

### Events

| Command | Description |
|---------|-------------|
| ` + "`polaris event emit <type>`" + ` | Emit an external event into the loop |
| ` + "`polaris event emit <type> --payload <json>`" + ` | Emit with a JSON payload |
| ` + "`polaris event emit <type> --session <id>`" + ` | Emit to a specific session's event log |

### Proof

Run inside an agent session: these read ` + "`POLARIS_ORDER_ID`" + ` and write to the main project's ` + "`.polaris/state/proof/<order>/`" + `, never to canonical state.

| Command | Description |
|---------|-------------|
| ` + "`polaris proof add <file> --kind <kind> --title <title>`" + ` | Copy a file into the order's proof directory and append it to ` + "`manifest.json`" + `. Kinds: ` + "`video`" + `, ` + "`screenshot`" + `, ` + "`tests`" + `, ` + "`perf`" + `, ` + "`docs`" + `, ` + "`quality`" + ` |
| ` + "`polaris proof add <file> ... --caption <text>`" + ` | Add a caption |
| ` + "`polaris proof add <file> ... --meta-json <file\\|->`" + ` | Attach kind-specific metadata (a JSON object; ` + "`-`" + ` reads stdin) |
| ` + "`polaris proof add <file> ... --stage <task_key>`" + ` | Override the stage (default: ` + "`POLARIS_TASK_KEY`" + `) |
| ` + "`polaris proof list`" + ` | Print the current order's proof manifest |
| ` + "`polaris proof list --order <id>`" + ` | Print another order's manifest |
| ` + "`polaris proof config --json`" + ` | Print ` + "`ios`" + `, ` + "`flows_dir`" + `, ` + "`flows_tracked`" + `, ` + "`state_dir`" + `, ` + "`proof_dir`" + `, ` + "`baseline_dir`" + `, ` + "`remote`" + `, ` + "`base`" + `, ` + "`enforce`" + `, ` + "`order_base`" + ` and ` + "`feature_map`" + ` for skill scripts |
| ` + "`polaris proof map path <screen>`" + ` | Print the steps from the feature map's start (or ` + "`--from <screen>`" + `) to a screen: gesture, trigger and the screen reached |
| ` + "`polaris proof map check`" + ` | Fail naming each broken screen or edge in the feature map |

Relative paths resolve from the directory you run the command in. Each item is stamped with the worktree's ` + "`HEAD`" + ` and gets ` + "`meta.dirty = true`" + ` when the worktree has uncommitted changes, so commit before registering proof. Videos and screenshots must be 10 MB or less; ` + "`docs`" + `, ` + "`quality`" + ` and ` + "`perf`" + ` take a markdown file.

Meta schemas: ` + "`tests`" + ` takes ` + "`{passed, failed, skipped, duration_s, coverage_pct, coverage_delta_pct?, failures: [{name, message, file, line}]}`" + ` and is refused without ` + "`passed`" + ` and ` + "`failed`" + ` counts, unless it is a single ` + "`{check: pass|fail}`" + `; ` + "`perf`" + ` takes ` + "`{base_sha, metrics: [{name, unit, better, runs, threshold_pct, base, head, base_iqr, head_iqr, base_range, head_range, base_runs, head_runs}]}`" + ` (at least 5 runs a side, each run recorded; Polaris adds each metric's ` + "`change_pct`" + ` and ` + "`verdict`" + `, and ` + "`regressions`" + `); ` + "`docs`" + ` takes ` + "`{files: [{path, summary}]}`" + `.

### Agents

A driver acts on its order's role agents only through these. They read ` + "`POLARIS_ORDER_ID`" + ` (or ` + "`--order`" + `). Every command that changes anything sends the loop a control command and prints its ack as JSON; a refusal also exits non-zero.

| Command | Description |
|---------|-------------|
| ` + "`polaris agent spawn --role <r> --skill <s> --goal <g>`" + ` | Queue an agent; Polaris writes its brief from ` + "`--goal`" + `, ` + "`--criterion`" + `, ` + "`--input`" + `, ` + "`--constraint`" + `, ` + "`--scope`" + ` (each repeatable; one ` + "`--input`" + ` may also list existing paths separated by commas, newlines or spaces), ` + "`--report-format`" + ` and ` + "`--brief <notes file>`" + `. ` + "`--model`" + ` and ` + "`--effort`" + ` default to the role's (` + "`[agents.roles.<role>]`" + `, else gatherer, scribe, chronicler, tester and pilot on Sonnet, student on Haiku, the rest on Opus). Also ` + "`--id`" + ` (default ` + "`<role>-<n>`" + `), ` + "`--branch sub`" + ` for a sub-branch worktree, ` + "`--allow-markdown`" + `. At most 5 live agents per order, and one writer (student, tester, scribe, chronicler, pilot) on the order branch; spawn more writers with ` + "`--branch sub`" + ` |
| ` + "`polaris agent status [id]`" + ` | The agents with status, last activity, current action and report path |
| ` + "`polaris agent steer <id> <message>`" + ` | Send a message into a running agent's session; a finished agent, or a failed or stopped one that never reported, is reopened with it, resuming its last conversation on its branch, and must report again. A sub-branch agent whose work is already merged is told where it now is |
| ` + "`polaris agent stop <id> [--reason <text>]`" + ` | Stop an agent and its session |
| ` + "`polaris agent watch [--min 30s --max 9m] [--since <token>] [--agent <id>]`" + ` | Wait once (at most 9 minutes) for an agent to change status or stall, or print ` + "`nothing_changed`" + `; call it again in a loop. Each watch carries on from the last (the loop saves its ` + "`token`" + `, one per watcher: the driver's, or the calling agent's; ` + "`--since`" + ` overrides it), so it keeps backing off and reports nothing twice. ` + "`--agent`" + ` watches only the agents named |
| ` + "`polaris agent merge <id>`" + ` | Merge an agent's sub-branch into the order branch; a conflict lists the files |
| ` + "`polaris agent discard <id> [--force] [--reject]`" + ` | Remove a failed or stopped agent's sub-branch and worktree, unmerged, and log it; ` + "`--reject`" + ` does so for a done agent's unmerged work. Order ready stops counting its commits. An agent on the order branch is only marked discarded: nothing is removed |
| ` + "`polaris agent report --summary <file> [--blocked]`" + ` | Register the calling agent's report (` + "`POLARIS_AGENT_ID`" + `) |
| ` + "`polaris order ready`" + ` | The driver's last step: its drive stage completes when its session ends, and the order goes to review. A driver session that ends without it fails the stage |
| ` + "`polaris order timeline [--order <id>] [--json]`" + ` | Polaris's own account of the order, read from the runtime directory (no running loop needed): each agent's sessions, resumes, reopens, active and idle time, cost and how it ended; cost by role; stage runs; failures; steers; restarts and reattaches; gaps over 5 minutes with no activity and what was in flight; simulator lease waits; enforcement denials; verification runs; failed effects; loop warnings and events |

A failed or stopped agent can be spawned again under the same ID; it keeps its earlier sessions. When the order ends, its live agents stop.

An agent is done only once it has run ` + "`polaris agent report`" + `. A stop hook keeps it working until then; a session that still ends cleanly without a report is resumed with "goal not met yet" and its criteria, up to 3 times; then the agent fails. The same hook keeps a driver working until it has run ` + "`polaris order ready`" + `.

Handover documents live in ` + "`.polaris/state/orders/<order>/`" + `: the driver's ` + "`plan.md`" + ` and append-only decision ` + "`log.md`" + `, and ` + "`agents/<agent>/brief.md`" + ` and ` + "`report.md`" + ` for each agent.

### Simulators

Every order shares ` + "`[proof.ios] simulators`" + ` (default 2) clones of the golden simulator. Never clone, boot or delete simulators yourself: lease one.

| Command | Description |
|---------|-------------|
| ` + "`polaris sim acquire --wait`" + ` | Lease a simulator for the calling agent (` + "`POLARIS_AGENT_ID`" + `, or the stage's ` + "`POLARIS_TASK_KEY`" + `) and print ` + "`{status: \"held\", lease_id, udid, name}`" + ` once Polaris has cloned it. Queues behind other orders when all are taken. When ` + "`--timeout`" + ` (default 9m) runs out it prints ` + "`{status: \"queued\", lease_id}`" + ` and exits 3, keeping its place: run it again to keep waiting |
| ` + "`polaris sim acquire`" + ` | Lease or queue without waiting; prints the lease's status and the holder it waits behind |
| ` + "`polaris sim mine [--json]`" + ` | Print the caller's held simulator (` + "`udid name`" + `); exits 1 when it holds none |
| ` + "`polaris sim release [lease]`" + ` | Release every lease the caller holds (or the one named); Polaris deletes the clone |
| ` + "`polaris issue create --title <t> --description-file <f> --label polaris --backlog --wait`" + ` | File a tracker issue through the loop; ` + "`--backlog`" + ` puts it where Polaris does not schedule it (Linear's backlog state, the local ` + "`## Parked`" + ` section), and ` + "`--wait`" + ` prints its key and URL |

A lease ends with its holder: when the agent or stage ends, Polaris releases it and deletes the clone. Run ` + "`xcodebuild test`" + ` with ` + "`-parallel-testing-enabled NO`" + `, so it uses the leased simulator rather than cloning its own.

### Jobs

A Bash call ends after 10 minutes. Run anything longer (a build, a full test run, a capture) as a job, which outlives the call that starts it, and wait on it in later calls.

| Command | Description |
|---------|-------------|
| ` + "`polaris job run --name <n> [--timeout <d>] -- <command> [args...]`" + ` | Start the command detached, in the caller's directory with its whole environment; output goes to ` + "`$POLARIS_SCRATCH/jobs/<n>/output.log`" + `. Prints ` + "`{name, status: running, log}`" + `. Refuses a name still running. Use ` + "`sh -c '...'`" + ` for pipes. ` + "`--timeout`" + ` kills it after that long (exit 124) |
| ` + "`polaris job wait <n> [--timeout 5m]`" + ` | Wait for it to end; prints ` + "`{name, status, exit_code, log, tail}`" + ` (the last 40 lines). Exit 0 done, 1 failed, 3 still running: call it again. Never kills the job |
| ` + "`polaris job status <n>`" + `, ` + "`polaris job stop <n>`" + `, ` + "`polaris job list`" + ` | Read a job, stop it and everything it started, list the caller's jobs |

### Enforcement

Polaris installs Claude Code hooks in every local Claude session it starts. After each Edit or Write they run ` + "`[enforce]`" + ` ` + "`format`" + `, then ` + "`lint`" + `, on the file, and a lint failure comes back to the agent as a blocking message. A Write that creates a markdown file is refused unless ` + "`allow_markdown`" + ` is set, the session has ` + "`POLARIS_ALLOW_MD=1`" + `, or the file is under ` + "`.polaris/state/`" + `.

Only student and tester agents, and stages without a role (resolve, land), write source files (` + "`[enforce] source_extensions`" + `). The driver and every other role are refused Write, Edit, MultiEdit and NotebookEdit on them, and Bash commands that obviously write them (redirection, ` + "`tee`" + `, ` + "`cp`" + `/` + "`mv`" + `/` + "`install`" + ` onto or into them, ` + "`sed -i`" + `, ` + "`perl -i`" + `, scripts that open them for writing). Every session is refused ` + "`git worktree add|move|remove|prune`" + `, and any command naming a simulator it does not lease (` + "`xcodebuild -destination id=|name=`" + `, ` + "`xcrun simctl <verb> <device>`" + `, ` + "`axe --udid`" + `, another holder's udid anywhere). Each refusal is recorded in the order's ` + "`enforce.ndjson`" + `. Every session has a private scratch directory in ` + "`$POLARIS_SCRATCH`" + ` for logs, results and temporary files.

| Command | Description |
|---------|-------------|
| ` + "`polaris enforce hook <event>`" + ` | Handle a ` + "`pre-tool-use`" + ` or ` + "`post-tool-use`" + ` hook event from stdin (used by the session hooks) |
| ` + "`polaris enforce ratchet`" + ` | Count each ` + "`[[enforce.ratchet]]`" + ` pattern and fail when one occurs more often than at the order's base commit |
| ` + "`polaris enforce ratchet --base <sha>`" + ` | Compare with a specific commit |
| ` + "`polaris enforce ratchet --order <id>`" + ` | Compare with another order's base commit |
| ` + "`polaris enforce commits [--base <sha>]`" + ` | Fail when a commit since the order's base breaks the one-line format or mentions AI |

Full CLI reference: docs/reference/cli.md

## Troubleshooting

1. **"fatal config diagnostics prevent start"** — Check ` + "`.polaris/config.toml`" + ` against ` + "`polaris schema`" + `.
2. **Empty backlog** — The local tracker reads numbered ` + "`N. [ ] title`" + ` lines from ` + "`.polaris/todos.md`" + `; check that ` + "`backlog`" + ` in ` + "`.polaris/state/mise.json`" + ` lists them.
3. **Stale worktrees** — ` + "`polaris worktree list`" + `, then ` + "`polaris worktree prune`" + `.

## References

- [references/skill-authoring.md](references/skill-authoring.md) — writing skills: pipeline, orders schema, schedule fields, stage composition, full examples
- [references/configuration.md](references/configuration.md) — full .polaris/config.toml config reference
- docs/concepts/scheduling.md — how the loop schedules and dispatches work
- docs/concepts/skills.md — skill discovery, composition, scheduled vs general
- docs/concepts/runtimes.md — process, sprites, and runtime routing
`
