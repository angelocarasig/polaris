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
| `--kind` | string | — | Proof kind: `video`, `screenshot`, `tests`, `docs` or `quality` |
| `--title` | string | — | Short title shown in the PR and review UI (required) |
| `--caption` | string | — | Optional caption |
| `--meta-json` | string | — | JSON object file with kind-specific metadata, or `-` for stdin |
| `--stage` | string | `$POLARIS_TASK_KEY` | Stage task key |

Videos and screenshots must be 10 MB or less. `docs` and `quality` take a markdown file.

### `polaris proof list`

Print the order's proof manifest as JSON.

```
polaris proof list [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--order` | string | `$POLARIS_ORDER_ID` | Order ID |

### `polaris proof config`

Print proof directories and settings for skill scripts: `ios` (the `[proof.ios]` section, or null), `flows_dir`, `state_dir`, `proof_dir` (null outside a session), `baseline_dir`, and the `[github]` `remote` and `base`.

```
polaris proof config [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool | `false` | Print as JSON |

---

## `polaris enforce`

The checks Polaris enforces in agent sessions. See [`[enforce]`](/reference/configuration#enforce).

### `polaris enforce hook`

Handle one Claude Code hook event, `pre-tool-use` or `post-tool-use`, read as JSON from stdin. Polaris passes these hooks to every local Claude session it starts, through `--settings`, so you don't run this yourself.

- `pre-tool-use` refuses a Write that creates a markdown file, unless `allow_markdown` is set, the session has `POLARIS_ALLOW_MD=1`, or the file is under `.polaris/state/`.
- `post-tool-use` runs `format`, then `lint`, on the file an Edit or Write touched when it matches `format_glob` or `lint_glob`, in the session's working directory. When either fails, its output goes back to the agent as a blocking message. When they run past 110 seconds together, the edit stands unchecked and the agent is told, without a block.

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
