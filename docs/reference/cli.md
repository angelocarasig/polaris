# CLI Reference

All commands accept the global `--project-dir` flag. When omitted, Polaris uses the current directory (or the `POLARIS_PROJECT_DIR` environment variable).

## Global flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--project-dir` | string | current directory | Project directory. Also settable via `POLARIS_PROJECT_DIR` |

---

## `polaris start`

Start the polaris loop. Spawns agent sessions and manages the full lifecycle.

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

List resolved skills.

```
polaris skills
```

### `polaris skills list`

List all resolved skills.

```
polaris skills list
```

---

## `polaris schema`

Print generated schema docs for Polaris runtime contracts. Takes an optional target argument.

```
polaris schema [target]
```

### `polaris schema list`

List available schema targets.

```
polaris schema list
```

---

## `polaris worktree`

Manage linked git worktrees. Polaris uses worktrees to isolate concurrent agent sessions so they don't conflict on the working tree.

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

Merge a worktree branch into a target branch.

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

## `polaris reset`

Clear all runtime state. Removes and recreates the runtime directory.

Refuses to run if Polaris is currently running (checks the lock file).

```
polaris reset
```
