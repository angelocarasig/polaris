# CLI Reference

All commands accept the global `--project-dir` flag. When omitted, Polaris uses the `POLARIS_PROJECT_DIR` environment variable, then the current directory. Agent sessions run with `POLARIS_PROJECT_DIR` set to the main project, so `polaris` calls from an order's worktree reach the main project's `.polaris/`.

## Global flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--project-dir` | string | current directory | Project directory. Also settable via `POLARIS_PROJECT_DIR` |
| `--version` | bool | `false` | Print the Polaris version |

On a project that still has the legacy root config file and no `.polaris/config.toml`, `start`, `status`, `reset`, `event`, `skills` and `proof` refuse to run and point you at `polaris migrate`.

---

## `polaris start`

Start the polaris loop. Spawns agent sessions and manages the full lifecycle.

On first run it creates `.polaris/` with `config.toml`, `.gitignore`, `skills/` and `proof/flows/`. When the project has a github.com remote, it checks `gh` (2.99 or newer, logged in, push access) before starting; with `[tracker.linear]`, it checks the Linear API key.

Auto-starts a web server on port 3000 (configurable via `[server]`). Opens a browser unless `POLARIS_NO_BROWSER=1` is set.

```
polaris start [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--once` | bool | `false` | Run one scheduling cycle and exit |

---

## `polaris status`

Show compact runtime status. Prints active agent count, orders queue depth, and polaris loop state (running, paused, draining, or idle).

```
polaris status
```

---

## `polaris skills`

Inspect and install skills.

### `polaris skills list`

List all resolved skills.

```
polaris skills list
```

### `polaris skills install`

Link each skill folder in a skills library into `~/.polaris/skills` as an absolute symlink. Re-running it changes nothing. It refuses, listing the conflicts, when a real folder or a different link already has a skill's name.

```
polaris skills install [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--from` | string | `<project>/library/skills` | Skills library to link from |

Outside the Polaris repository, pass `--from <polaris checkout>/library/skills`.

### `polaris skills path`

Print the folder a skill resolves to, the first match in `[skills] paths`, so one skill's scripts can call another's. The chronicler runs the tester's `at-commit.sh` as `"$(polaris skills path test)/scripts/at-commit.sh"`.

```
polaris skills path <skill>
```

---

## `polaris proof`

Register and inspect an order's proof. Agents call these inside a session: they read `POLARIS_ORDER_ID` and write only proof files under `.polaris/state/proof/<order>/`, never Polaris's state.

### `polaris proof add`

Copy a proof file into the order's proof directory and record it in its `manifest.json`. Each item is stamped with the worktree's `HEAD`, and marked dirty when the worktree has uncommitted changes, so commit before registering proof.

```
polaris proof add <file> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--kind` | string | — | Proof kind: `video`, `screenshot`, `tests`, `perf`, `docs` or `quality` |
| `--title` | string | — | Short title shown in the PR and review UI (required) |
| `--caption` | string | — | Optional caption |
| `--meta-json` | string | — | JSON object file with kind-specific metadata, or `-` for stdin |
| `--stage` | string | `$POLARIS_TASK_KEY` | Stage task key |

Videos and screenshots must be 10 MB or less. `docs`, `quality` and `perf` take a markdown file.

Any item's meta may set `replaces`: the ID, or a list of IDs, of earlier items of the same order it replaces, as when a note is rewritten or a run is registered again. Each must exist. A replaced item stays in the manifest, but the PR body shows only what replaced it. A tests row is also replaced by a later run of the same group and name without it.

A `quality` note's meta may set `section` to `summary`: the latest such note is the PR body's Summary, in place of the order's rationale, and is left out of Notes.

A `screenshot` item's meta places it in the PR body's screenshot tables: `{screen, group, side | step, result, note, commit, section}`. `screen` is the row in plain words and `group` its section. A shot is one side of a pair, `side` `main` or `branch`, shown in the Main and Branch columns, or one frame of a sequence, `step` 1 to 8, shown in a table of its own. `result` is the row's badge: `identical`, `minor-difference`, `existing-bug`, `works`, `changed` or `broken`; `note` is one short sentence under it. `commit` is the commit the shot's build came from when it isn't the one the item is stamped with, such as a main shot's base. All are optional together, but a shot that sets any must name its `screen` and one of `side` and `step`. A shot with none is shown on a row of its own, its caption as the note, and only while no current screenshot carries row meta. A shot with row meta is shown until a later shot of the same place (section, group, screen, and side or step) or a `replaces` takes it; loose shots without row meta show only the stage's latest registering agent's. `section` `performance` moves a pair out of Screenshots into the Performance section, under its table in a folded "Show the Instruments traces" table: the profiler's capture of a measuring tool, such as the Instruments window for the base and for head. A performance shot must have a `side`.

A `tests` item's meta also places it in the tests table: `group` (`unit`, `ui` or `app`), `name` (the row), `note`, and for one check with no counts, `check` (`pass` or `fail`).

A `perf` item's meta is what the profiler measured at the base commit and at head: `{base_sha, statistic, metrics: [{name, label, unit, better, runs, threshold_pct, base, head, base_iqr, head_iqr, base_range, head_range, base_runs, head_runs}]}`. `better` is `lower` or `higher`, `base` and `head` are medians, each `_iqr` is `[q1, q3]` and each range is `[min, max]`. `base_runs` and `head_runs` are the runs themselves (the profiler's `bench.sh` writes them), and the medians, quartiles and ranges must be theirs. Polaris refuses a metric with fewer than 5 runs, missing runs, a name used twice, no threshold or one over 50%, or figures that don't nest, and judges each one: `change_pct` against the base, and a `verdict`, by the interquartile ranges, so one outlier run cannot hide a change:

- `no measurable difference`: the ranges overlap and the change is within the threshold, or both sides are 0
- `regressed`: head is worse by more than the threshold, or worse at all from a base of 0
- `worse, within threshold`: worse, the ranges apart, within the threshold
- `inconclusive`: better past the threshold, but the ranges overlap
- `improved`: better, with the ranges apart

`regressions` counts the regressed metrics; the review page lists items with a regression first. The PR body shows each metric's last measurement in one table, under its `label` (a plain name; derived from `name` when empty), with `statistic` (what each number is, such as "Slowest 5% of frames (p95)") in the line under it.

### `polaris proof list`

Print the order's proof manifest as JSON.

```
polaris proof list [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--order` | string | `$POLARIS_ORDER_ID` | Order ID |

### `polaris proof config`

Print proof directories and settings for skill scripts: `ios` (the `[proof.ios]` section, or null), `flows_dir`, `flows_tracked` (whether git tracks the flows folder, so flows are committed on the branch; false when the project's `.gitignore` keeps it out and flows live only in `flows_dir`), `state_dir`, `proof_dir` (null outside a session), `baseline_dir`, the `[github]` `remote` and `base`, `enforce`: the `[enforce]` `format` and `lint` commands with their `format_glob` and `lint_glob`, which the auditor runs over a change, `order_base`, the session order's recorded base commit (null outside a session or before the order has one), and `feature_map`, the feature map's path relative to the checkout: `[proof] feature_map`, else the one tracked `*screens.json` (null when there is none, or several and none configured, with a warning on stderr).

```
polaris proof config [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool | `false` | Print as JSON |

### `polaris proof map path`

Print the fewest steps from the feature map's start to a screen: each step's gesture, its trigger, and the screen it reaches with that screen's title. The start is the map's `start`, else its one screen nothing leads to. Steps with the `system` gesture, which need something outside the app, are skipped unless `--allow-system`. An unknown screen names the ones that look like it. The map is read from the session's worktree (`$POLARIS_WORKTREE`), or the checkout polaris runs in.

```
polaris proof map path <screen> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--from` | string | the map's start | Screen to start from |
| `--allow-system` | bool | `false` | Also take steps that need something outside the app |
| `--map` | string | `[proof] feature_map` | Feature map file, relative to the current directory |
| `--json` | bool | `false` | Print `map`, `from`, `to` and `steps` (`from`, `to`, `trigger`, `gesture`, `title`) as JSON |

### `polaris proof map check`

Read the feature map and print its screen and edge counts and its start, or fail naming every problem: a screen listed twice or without an id, an edge or start naming a screen the map lacks, an edge with no trigger.

```
polaris proof map check [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--map` | string | `[proof] feature_map` | Feature map file, relative to the current directory |

---

## `polaris agent`

An order's driver session acts on its role agents through these commands. Each takes `--order`, which defaults to `$POLARIS_ORDER_ID`. A command that changes anything writes a control command that the running loop applies, waits up to 60 seconds for the loop's answer, and prints it as JSON: `{"id", "action", "status", "message", "result"}`. When the loop refuses, the command also exits non-zero with the loop's message. If no answer arrives, check that `polaris start` is running for the project.

An order runs at most 6 live (queued, running or blocked) agents. At most one of them may be a writer on the order branch: an agent with the `student`, `tester`, `scribe`, `chronicler` or `pilot` role, or any role Polaris does not know. The read-only roles `gatherer`, `reviewer`, `auditor`, `teacher` and `profiler` share the order branch freely. A second writer is refused with the live writer's name, and must be spawned with `--branch sub`. When the order ends, its live agents are stopped. A failed or stopped agent can be spawned again under the same ID, and it keeps its earlier sessions.

### `polaris agent spawn`

Queue an agent. The loop writes its brief to `.polaris/state/orders/<order>/agents/<agent>/brief.md`. The brief holds the goal, success criteria, inputs, constraints, scope and report format, with the text of `--brief` as notes. Requesting an agent that is live or done again changes nothing, its brief included.

The loop starts the agent's session on its next cycle, with `POLARIS_ORDER_ID`, `POLARIS_AGENT_ID`, `POLARIS_ROLE`, `POLARIS_BRIEF`, `GH_REPO` and the [enforcement hooks](#polaris-enforce). Its first message names the brief, the goal and the criteria.

An agent is done only once it has run `polaris agent report`. When its session ends cleanly without a report, Polaris resumes the Claude conversation (`claude --resume`) with "Goal not met yet" and the criteria. After 3 such resumes the agent fails. A session that crashes fails the agent at once.

```
polaris agent spawn --role <role> --skill <skill> --goal <goal> [flags]
```

Without `--model`, the agent runs on its role's model: `[agents.roles.<role>] model` in the [configuration](/reference/configuration#agents-roles), else the built-in one (gatherer, scribe, chronicler, tester and pilot on `claude-sonnet-5-5`; student on `claude-haiku-5-5`; driver, teacher, reviewer, auditor and profiler on `claude-opus-5-5`). A role with neither needs `--model`. `--effort` defaults to the role's configured `effort`.

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--role` | string | — | Agent role, such as `student` or `tester` (required) |
| `--skill` | string | — | Skill the agent runs (required) |
| `--model` | string | the role's | Model it runs on |
| `--goal` | string | — | The condition the agent works toward (required) |
| `--criterion` | string, repeatable | — | A success criterion |
| `--input` | string, repeatable | — | A path the agent reads first, such as an earlier agent's report. One value may list several existing paths separated by commas, newlines or spaces; a value that names an existing path, spaces included, stays whole |
| `--constraint` | string, repeatable | — | Something the agent must not do |
| `--scope` | string, repeatable | — | A file or area the agent works in |
| `--report-format` | string | a summary with each criterion met or not | What the report holds |
| `--brief` | string | — | A file whose text ends the brief, as notes |
| `--effort` | string | the role's | Reasoning effort: `low`, `medium` or `high` |
| `--branch` | string | `order` | `order` works on the order branch in the order's worktree; `sub` works on `<order-branch>--<id>` in a worktree of its own |
| `--id` | string | `<role>-<n>` | Agent ID: lowercase letters, digits and dashes |
| `--allow-markdown` | bool | `false` | Let the agent create new markdown files |

### `polaris agent status`

Print the order's agents as a JSON list, or one agent with `polaris agent status <id>`: role, skill, model, status, session, branch, worktree, goal, report path, last activity and the session's current action.

### `polaris agent steer`

Send a message into a running agent's session. Steering a finished (`done`) agent reopens it instead: it is queued again, counting against the order's 6 agents, and its next session resumes its conversation on the same branch with the message as its prompt. Its report no longer counts, so it must report again. A teacher sends its student corrections this way. Only the agent's spawner (an agent that runs `polaris agent spawn` is recorded as its new agent's `spawned_by`) or the driver may reopen it. A discarded agent cannot be reopened. A failed or stopped agent that ran but never reported is reopened the same way, resuming its last Claude session (once that session has ended); one that reported, or never started, is spawned again instead. A sub-branch agent whose work is already merged into the order branch (its worktree removed with it) gets its message prefixed with "Your earlier work is merged into the order branch at <short head>; start from there." The caller is read from `POLARIS_AGENT_ID`, which any session can set, so this check guards cooperating agents against mistakes; it is not security.

```
polaris agent steer <id> <message>
```

### `polaris agent stop`

Stop an agent. The loop stops its session.

```
polaris agent stop <id> [--reason <text>]
```

### `polaris agent watch`

Wait once, then print what happened: `{"changed": [{"id", "from", "to"}], "stalled": [{"id", "idle_seconds"}], "blocked_waiting": [{"id", "idle_seconds"}], "waited_seconds"}`, or `"nothing_changed": true` when the wait passed quietly. An agent stalls when it has had no activity for longer than the call's wait. A blocked agent waits on the driver, so it is reported, under `blocked_waiting`, only once it has waited longer than `--max`. With no live agents it returns at once with `"no_live_agents": true`. This is one check-in of the driver's loop: the driver calls it again until something happens.

One call never waits longer than `--max`, which is 9 minutes at most, so it fits in one Bash call of a driver session (Polaris gives drivers a 10-minute Bash timeout).

`--agent <id>`, repeated, watches only those agents, as a teacher watches its student.

Every result carries a `token`, which the loop saves before the call returns: the driver's in `.polaris/state/orders/<order>/watch.json`, and an agent's (a watch run with `POLARIS_AGENT_ID` set) beside its brief in `agents/<id>/watch.json`, so neither takes the other's changes as seen. The next watch starts from the saved token, or from `--since <token>` when given, and carries on where the last left off:
- It reports at once any status change made between the two calls.
- It waits twice as long as the last call, from `--min` up to `--max`, so repeated calls keep backing off.
- It does not report again an agent the last watch reported, until the agent shows new activity or `--max` has passed since the report.

```
polaris agent watch [--min 30s] [--max 9m] [--since <token>] [--agent <id>]...
```

### `polaris agent merge`

Merge an agent's sub-branch into the order branch, in the order's worktree, with a merge commit. The result holds the new `head`. A conflict aborts the merge, leaves the worktree as it was, and lists the conflicting files in `result.conflicts`, so the driver can start a resolve.

```
polaris agent merge <id>
```

### `polaris agent discard`

Give up a failed or stopped agent's sub-branch work: remove its worktree, delete its branch, and log it in the order's `log.md`. Order ready then stops counting its commits as unmerged. A done agent's unmerged work is discarded only with `--reject`, the driver rejecting finished work. An agent on the order branch has no worktree or branch of its own: it is only marked discarded and logged, and its commits stay on the order branch (a done one still needs `--reject`). It refuses a live agent (stop it first), work already merged into the order branch, one whose stopped session is still leaving its worktree, and a worktree with uncommitted changes unless `--force`.

```
polaris agent discard <id> [--force] [--reject]
```

### `polaris agent report`

Register the calling agent's report. The summary is copied to `.polaris/state/orders/<order>/agents/<agent>/report.md`, beside its brief, so it outlives the agent's worktree. `--blocked` marks an agent that cannot go on without the driver.

```
polaris agent report --summary <file> [--blocked] [--id <agent>]
```

---

## `polaris order`

### `polaris order ready`

The driver's last step. It tells the loop the order is done: the drive stage completes when the driver's turn ends, and the delivery flow publishes the PR and moves the tracker issue to In Review. The driver's session stays open, idle, while the order is in review: a steer from the issue page reaches it with its whole conversation and sends the order back to work in a new review round, as does Request changes on an order with no PR. Polaris ends the session once the order is done (merged, cancelled or closed, or its issue marked done with no PR). A driver session that ends without `polaris order ready` fails its drive stage. The order defaults to `$POLARIS_ORDER_ID`. Like the agent commands, it prints the loop's answer as JSON and exits non-zero on a refusal, saying why. It refuses an order with no running drive stage, an order with a live agent, one whose sub-branch agent has commits not merged into the order branch (it names the `polaris agent merge` to run), and one with no proof registered since its drive stage began. Once it is recorded, the order takes no new agent and reopens none until a later round's driver starts; a drive stage whose session ends with an agent still live fails.

```
polaris order ready [--order <id>]
```

### `polaris order timeline`

Print Polaris's own account of an order, as markdown (or JSON with `--json`, whose field names are stable). It reads only the runtime directory, so it works inside an agent session and without `polaris start`: canonical state, each session's `meta.json`, `canonical.ndjson` and `events.ndjson`, `control-ack.ndjson`, `loop-events.ndjson`, the order's `log.md` and `loop.ndjson` (the loop's warnings naming the order and the sessions it reattached after a restart). It reports:

- each agent's role, model and effort, sessions (resumed, reopened, retried), start and end, active and idle time, cost, whether its report is on disk, and how it ended; and the cost by role, the driver included
- each stage's sessions, including those of a run a requeue dropped from state
- failures (sessions that failed or were cancelled, commands the loop refused), steers and reopens, restarts and reattaches
- gaps of 5 minutes or more with no recorded activity, with what each open session was doing before the gap
- simulator leases and how long each waited, enforcement denials the hooks recorded, verification runs (`verify.sh` and test commands), failed effects, loop warnings and loop events

A session's time is active until it starts waiting (`polaris agent watch`, `polaris job wait`, `polaris sim acquire`, `sleep`, or the end of a turn), and idle until its next event. A running session's cost is reported when its turn ends.

```
polaris order timeline [--order <id>] [--json]
```

---

## `polaris job`

A Bash call in an agent session ends after 10 minutes. `polaris job` runs a longer command (a build, a full test run, a capture) detached from the call that starts it, in a session of its own, so later calls can wait on it. Jobs live in the caller's scratch directory, `$POLARIS_SCRATCH/jobs/<name>/` (an agent without `POLARIS_SCRATCH` uses `.polaris/state/orders/<order>/agents/<agent>/scratch/`): `job.json`, `output.log` (stdout and stderr), and `exit.json` (`{"exit_code", "ended_at", "timed_out", "stopped"}`) once it ends.

### `polaris job run`

Start the command in the caller's directory with its whole environment, and print `{"name", "status": "running", "log"}`. It refuses a name that is still running; a finished job of the same name is replaced. The command runs as given, without a shell: use `sh -c '...'` for pipes and redirection. `--timeout` kills the job's process group once it has run that long and records exit code 124.

```
polaris job run --name <name> [--timeout <duration>] -- <command> [args...]
```

### `polaris job wait`

Wait until the job ends, at most `--timeout` (default 9m, so it fits one Bash call), and print `{"name", "status", "exit_code", "log", "tail"}` with the last 40 lines of output. It exits 0 when the job is done with exit code 0, 1 when it failed (a non-zero exit, a timeout or a stop), and 3 when it is still running: call it again. It never stops the job.

```
polaris job wait <name> [--timeout 9m]
```

### `polaris job status`, `polaris job stop`, `polaris job list`

`status` prints a job as JSON. `stop` asks the job's process group to stop, kills it after 10 seconds, and prints the job once it has ended. `list` prints the caller's jobs.

```
polaris job status <name>
polaris job stop <name>
polaris job list
```

---

## `polaris sim`

Lease a clone of the [`[proof.ios]`](/reference/configuration#proof-ios) golden simulator. Every order on the machine shares `simulators` of them (default 2), so agents and stages never clone, boot-share or delete simulators themselves.

A lease belongs to an agent, or outside agents to the order's running stage. The loop gives free slots to waiting leases in request order. For each lease it checks there is at least 20 GB of free disk, runs `xcrun simctl delete unavailable`, and clones the golden simulator as `polaris-<project>-<order>-<holder>`. `<project>` is a short hash of the project folder, so two projects never share a clone name. The golden simulator is only ever cloned.

Leases live in canonical state, so they survive a restart. A lease ends when it is released, or when its holder ends: the agent finishes, fails or is stopped, the stage stops running, or the order ends. Polaris then deletes the clone. At startup it also deletes this project's clones (`polaris-<project>-…`) that hold no lease, and fails a held lease whose clone was deleted by hand. Other projects' clones and all other simulators are left alone.

### `polaris sim acquire`

Lease a simulator, or queue for one. Without `--wait` it prints the loop's answer: `{"lease_id", "status", "name", "udid", "behind"}`, where `status` is `waiting`, `cloning`, `held` or `failed` and `behind` names the holder ahead in the queue. Acquiring again while the lease lasts answers with the same lease.

With `--wait` it waits until the clone is ready and prints `{"status": "held", "lease_id", "udid", "name"}`. It fails if the clone fails (with the reason, such as too little disk) or the lease is reclaimed. When `--timeout` runs out it prints `{"status": "queued", "lease_id", "lease_status", "behind"}` and exits 3. The lease stays queued, so running `acquire --wait` again resumes the same request in the same place; the default 9 minutes fits in one 10-minute Bash call.

```
polaris sim acquire [--wait] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--agent` | string | `$POLARIS_AGENT_ID` | Agent that holds the simulator |
| `--stage` | string | `$POLARIS_TASK_KEY` | Stage that holds it, when not run by an agent |
| `--order` | string | `$POLARIS_ORDER_ID` | Order ID |
| `--wait` | bool | `false` | Wait until the simulator is cloned |
| `--timeout` | duration | `9m` | How long `--wait` waits; the lease stays queued after it |

### `polaris sim release`

Release a lease. Polaris deletes its clone. Without a lease it releases every lease the caller holds, queued or held, and prints `{"released": [lease IDs]}`; holding none releases nothing. The caller is `--agent`, `--stage` and `--order`, by default the session's `POLARIS_AGENT_ID`, `POLARIS_TASK_KEY` and `POLARIS_ORDER_ID`.

```
polaris sim release [lease] [flags]
```

### `polaris sim mine`

Print the simulator the caller holds, as `<udid> <name>`, or with `--json` as `{"status": "held", "lease_id", "udid", "name"}`. It fails (exit 1) when the caller holds none, naming a queued lease and the holder it waits behind. Takes the same `--agent`, `--stage` and `--order` as `release`.

```
polaris sim mine [--json] [flags]
```

---

## `polaris issue`

### `polaris issue create`

File a tracker issue through the running loop, as the New issue dialog does. With `--backlog` it lands where Polaris does not schedule it until someone moves it on: Linear's backlog state (a team with none is refused), or the local tracker's `## Parked` section. The chronicler files an order's cleanup issue this way. Inside an order, the request ID comes from the order, the title, the description, the labels and `--backlog`, so running the same command again files nothing new. A refusal is kept under its request ID: fix the request and pass a new `--request-id` to retry.

```
polaris issue create --title <title> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--title` | string | — | Issue title (required) |
| `--description` | string | — | Issue description, markdown |
| `--description-file` | string | — | Read the description from this file, or `-` for stdin |
| `--label` | string | — | Label to add; repeat for more |
| `--backlog` | bool | `false` | File it in the tracker's backlog, which Polaris does not schedule |
| `--request-id` | string | from the order, title, description, labels and `--backlog` | Request ID that makes a repeat file nothing new |
| `--wait` | bool | `false` | Wait until the tracker files it, then print `{request_id, key, url, title}` |
| `--timeout` | duration | `2m0s` | How long `--wait` waits; the request stays queued after it |

Without `--wait` it prints `{request_id, status: "requested"}`. A refused issue (an unknown Linear label, say) fails with the tracker's reason.

---

## `polaris enforce`

The checks Polaris enforces in agent sessions. See [`[enforce]`](/reference/configuration#enforce).

### `polaris enforce hook`

Handle one Claude Code hook event, `pre-tool-use`, `post-tool-use` or `stop`, read as JSON from stdin. Polaris passes these hooks to every local Claude session it starts, through `--settings`, so you don't run this yourself.

- `pre-tool-use` refuses a Write that creates a markdown file, unless `allow_markdown` is set, the session has `POLARIS_ALLOW_MD=1`, or the file is under `.polaris/state/`. It refuses source files (`source_extensions`) to every role but `student` and `tester`: the driver (`POLARIS_ROLE=driver`) and every other agent role get no Write, Edit, MultiEdit or NotebookEdit on them, and no Bash command that obviously writes one: redirection or `tee` into it, `cp`, `mv`, `install` or `ln` onto or into it, `sed -i`, `perl -i`, or a Python, Node or Ruby script that opens one for writing. Stages without a role, such as resolve and land, still write source. Every session is refused `git worktree add`, `move`, `remove` and `prune`: Polaris owns worktrees. In an order, a Bash command that names a simulator the caller does not lease is refused: the device of `xcrun simctl` (including `booted`), `xcodebuild -destination` `id=` or `name=`, `axe --udid`, or another holder's udid or clone name anywhere in the command. Each reason says what to do instead. Each refusal is appended to the order's `.polaris/state/orders/<order>/enforce.ndjson` as `{at, order_id, agent_id, role, task_key, stage_index, session_id, tool, rule, target, reason}`, with `rule` one of `source-write`, `git-worktree`, `simulator` and `new-markdown`. Commands are read as text, so a script or a variable the hook cannot see passes.
- `post-tool-use` runs `format`, then `lint`, on the file an Edit or Write touched when it matches `format_glob` or `lint_glob`, in the session's working directory. When either fails, its output goes back to the agent as a blocking message. When they run past 110 seconds together, the edit stands unchecked and the agent is told, without a block.
- `stop` keeps an agent (`POLARIS_AGENT_ID`) that is live and has not run `polaris agent report` from ending its turn: it blocks the stop with "Goal not met yet", the agent's goal and criteria. It also keeps a driver, the session of an order's running `drive` stage, from ending its turn until `polaris order ready` has been recorded for that session, with "Order not ready yet". It lets every other session stop, and a session already continuing because of a stop hook (`stop_hook_active`), so Claude Code's own cap on continuations holds. An agent whose session still ends without a report is resumed by the loop, at most 3 times.

```
polaris enforce hook <event>
```

### `polaris enforce ratchet`

Count each `[[enforce.ratchet]]` pattern in the working tree (tracked files and untracked files git doesn't ignore) and at a base commit, and fail when a count went up. The output lists each pattern's counts and, for one that rose, every matching line in the files whose count rose. The base commit's counts are kept in `.polaris/state/ratchet.json`, per commit and pattern.

```
polaris enforce ratchet [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--base` | string | the order's base commit | Commit to compare with |
| `--order` | string | `$POLARIS_ORDER_ID` | Order whose base commit to compare with |

It counts the directory in `POLARIS_WORKTREE`, else the one you run it in.

### `polaris enforce commits`

Check the message of every commit since a base commit against the rules Polaris writes commits with: one line, `<type>: <lowercase subject>` with no trailing period, at most 71 characters, and no AI mention. It prints each commit that breaks them, with why, and fails when there is any.

```
polaris enforce commits [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--base` | string | the order's base commit | Commit to check from |
| `--order` | string | `$POLARIS_ORDER_ID` | Order whose base commit to check from |

It checks the repository in `POLARIS_WORKTREE`, else the one you run it in.

---

## `polaris schema`

Print generated schema docs for Polaris runtime contracts. Takes a target argument: `mise`, `orders` or `status`.

```
polaris schema <target>
```

### `polaris schema list`

List available schema targets.

```
polaris schema list
```

---

## `polaris worktree`

Manage linked git worktrees. Polaris gives each order its own worktree under `.polaris/worktrees/`. These commands are for agents and people working outside the loop.

### `polaris worktree create`

Create a new linked worktree.

```
polaris worktree create <name> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--from` | string | `HEAD` | Branch or commit to base the new worktree on |

### `polaris worktree exec`

Run a command inside a worktree. Sets the working directory to the worktree path before executing.

```
polaris worktree exec <name> <command...>
```

### `polaris worktree merge`

Merge a worktree branch into a target branch. The loop never uses this: delivery orders merge through their PR.

```
polaris worktree merge <name> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--into` | string | integration branch | Target branch to merge into |

### `polaris worktree cleanup`

Remove a worktree without merging.

```
polaris worktree cleanup <name> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--force` | bool | `false` | Remove even when unmerged commits exist |

### `polaris worktree list`

List all worktrees with merge status.

```
polaris worktree list
```

### `polaris worktree prune`

Remove merged and patch-equivalent worktrees.

```
polaris worktree prune
```

### `polaris worktree hook`

Run worktree session hook. Used internally by agent sessions.

```
polaris worktree hook
```

---

## `polaris event`

Manage polaris loop events.

### `polaris event emit`

Emit an external event into the polaris loop or a specific session.

```
polaris event emit <type> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--payload` | string | — | Event payload as JSON |
| `--session` | string | — | Session ID. When set, writes to the session event log instead of the polaris loop event log |

---

## `polaris migrate`

Convert a project from the legacy layout (a root config file, `.agents/`, `brain/` and a root worktrees folder) to the `.polaris/` layout. Without `--apply` it only prints the plan. With `--apply` it holds the instance lock, so no loop can start midway, runs each step, then checks nothing remains.

```
polaris migrate [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--apply` | bool | `false` | Execute the migration plan instead of only printing it |

---

## `polaris reset`

Clear all runtime state. Removes and recreates `.polaris/state/`, which includes every order's proof and the local tracker's saved states (`tracker-local.json`). Branches, worktrees and PRs are left alone.

Refuses to run if Polaris is currently running (checks the lock file).

```
polaris reset
```

---

## `polaris version`

Print the Polaris version.

```
polaris version
```
