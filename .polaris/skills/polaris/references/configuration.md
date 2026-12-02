# Configuration Reference

Polaris reads `.polaris/config.toml` in the project. The first `polaris start` writes a minimal one; every key has a default. Unknown and removed keys print a `config warning` and are ignored.

## Minimal config

```toml
mode = "supervised"

[routing.defaults]
provider = "claude"
model = "claude-opus-5-5"
```

## `mode`

Controls human oversight: `auto` (Polaris approves each PR as it reaches review), `supervised` (default; every PR waits for your approval), `manual` (scheduling and dispatch also wait for you).

```toml
mode = "supervised"
```

## `[routing.defaults]`

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `provider` | string | `"claude"` | Agent provider (`"claude"`, `"codex"`) |
| `model` | string | `"claude-opus-5-5"` | Model identifier |

## `[skills]`

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `paths` | string[] | `[".polaris/skills", "~/.polaris/skills"]` | Directories to scan for SKILL.md files; first match wins |

## `[concurrency]`

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `max_concurrency` | int | `3` | Tickets (orders) run at once; an order's role agents don't count, each order runs at most 5 live agents |

## `[agents.claude]`

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `path` | string | `""` | Path to Claude CLI binary |
| `args` | string[] | `[]` | Extra CLI arguments for every invocation |

## `[agents.codex]`

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `path` | string | `""` | Path to Codex CLI binary |
| `args` | string[] | `[]` | Extra CLI arguments for every invocation |

## `[tracker.linear]`

Makes Linear the backlog. Without `team` or `project`, the backlog is the local tracker, `.polaris/todos.md`.

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `team` | string | — | Team key, e.g. `"ENG"`. Set this or `project`; both is fatal |
| `project` | string | — | Project slug ID |
| `label` | string | `"polaris"` | Opt-in label: only labelled issues are scheduled |
| `eligible_states` | string[] | `["Todo"]` | Linear state names Polaris schedules from |
| `api_key_env` | string | `"LINEAR_API_KEY"` | Env var with a personal API key; only `polaris start` reads it |

`[tracker.linear.states]` maps a normalized state (`todo`, `in_progress`, `in_review`, `merging`, `rework`, `done`, `cancelled`) to the workspace's Linear state name when it differs. The team needs the custom states **Merging** (approve) and **Rework** (request changes).

```toml
[tracker.linear]
team = "ENG"

[tracker.linear.states]
merging = "Ready to Merge"
```

## `[github]`

Delivery to GitHub is on when the git remote `remote` names is on github.com; then `gh` 2.99+ must be logged in with push access.

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `remote` | string | `"origin"` | Remote order branches are pushed to |
| `base` | string | `"main"` | Branch PRs target and orders rebase onto |
| `draft_pr_on_start` | bool | `true` | Open a draft PR after the first stage commit |

`polaris proof config --json` reports `remote` and `base` for skill scripts.

## `[polling]`

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `interval` | duration | `"30s"` | How often to read tracker and GitHub state; at least `"5s"` |

## `[enforce]`

Checks Polaris runs in every local Claude session it starts, as Claude Code hooks passed with `--settings`.

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `format` | string | `""` | Run after each Edit or Write, `{files}` replaced by the touched file (shell-quoted); empty skips |
| `format_glob` | string | `""` | Run `format` only on matching files; empty means all |
| `lint` | string | `""` | Run after `format`; a failure blocks the agent with the output; empty skips |
| `lint_glob` | string | `""` | Run `lint` only on matching files, e.g. `"*.swift"`; empty means all |
| `allow_markdown` | bool | `false` | Let agents create new markdown files. Otherwise refused unless `POLARIS_ALLOW_MD=1` or under `.polaris/state/` |
| `source_extensions` | array of strings | common source extensions | Files only student and tester agents (and role-less stages) may write, e.g. `[".swift", ".go"]`; the driver and other roles are refused |
| `ratchet` | array of tables | Swift seeds | `{name, pattern, glob}` entries `polaris enforce ratchet` counts; `ratchet = []` counts nothing |

`pattern` is a Go regular expression, matched per line. A glob without a slash matches file names (`"*.swift"`); one with a slash matches paths from the repository root segment by segment, with `**` for any number of directories (`"App/**/*.swift"`). A malformed `format_glob` or `lint_glob` turns its command off with a warning. The seeds are `asyncAfter`, `Task.sleep` and `discarded try?` in `*.swift`. `polaris enforce ratchet` fails when a count is higher than at the order's base commit.

`format` and `lint` share 110 s per edit; on timeout the edit stands unchecked and the agent is told, without a block. A `--settings` in `[agents.claude] args` is merged with the hooks into one `--settings`.

```toml
[enforce]
lint = "swiftlint lint --strict {files}"
```

## `[runtime]`

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `default` | string | `"process"` | Default runtime: `"process"`, `"sprites"`, or `"cursor"`. Delivery orders need `process`; `"sprites"` prints a warning |

### `[runtime.sprites]`

Cloud sandboxes via sprites.dev. Not supported for delivery orders.

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `token_env` | string | `"SPRITES_TOKEN"` | Env var for Sprites API token |
| `base_url` | string | `""` | Custom API base URL |
| `sprite_name` | string | `""` | Name prefix for spawned instances |
| `git_token_env` | string | `"GITHUB_TOKEN"` | Env var for git auth |
| `max_concurrent` | int | `50` | Maximum concurrent sprite sessions |

### `[runtime.cursor]`

Parsed, but not wired to dispatch.

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `api_key_env` | string | `"CURSOR_API_KEY"` | Env var for Cursor API key |
| `base_url` | string | `""` | Custom API base URL |
| `repository` | string | `""` | Repository identifier |
| `max_concurrent` | int | `10` | Maximum concurrent Cursor sessions |

## `[server]`

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `port` | int | `3000` | Web UI server port |
| `enabled` | bool | auto | Start server (auto-starts in interactive terminals when omitted) |

## `[proof.ios]`

Turns on iOS proof by the `pilot` agent. Omit it in projects without an iOS app. It needs exactly one of `workspace` and `project`, and `scheme`; otherwise Polaris prints a `proof.ios` config warning and ignores the section. Flows always come from `.polaris/proof/flows/`.

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `workspace` | string | — | `.xcworkspace` path, relative to the project root (or set `project`) |
| `project` | string | — | `.xcodeproj` path, relative to the project root (or set `workspace`) |
| `scheme` | string | required | Shared scheme to build |
| `bundle_id` | string | from build settings | App bundle ID; when empty, `PRODUCT_BUNDLE_IDENTIFIER` from `xcodebuild -showBuildSettings` |
| `golden_simulator` | string | `"Golden"` | Simulator Polaris clones for each lease as `polaris-<project hash>-<order>-<holder>`; never modified; must not start with `polaris-` |
| `simulators` | int | `2` | Clones that may exist at once across every order; further `polaris sim acquire` leases queue |
| `signing` | string | `"adhoc"` | Simulator build signing for the `pilot` and `test` skills: `"adhoc"` (`CODE_SIGN_IDENTITY=-`, keeps entitlements such as App Groups) or `"none"` (`CODE_SIGNING_ALLOWED=NO`) |

```toml
[proof.ios]
workspace = "App.xcworkspace"
scheme = "App"
```

Run at most 2 iOS proof stages at once per Mac (each boots its own simulator; 4 swaps heavily, 6 fails). There is no per-skill limit yet, so keep `concurrency.max_concurrency` low on iOS projects. `polaris proof config --json` prints this section for skill scripts.

## Removed keys

`[adapters]` (use the local tracker or `[tracker.linear]`), `[routing.tags]`, `[recovery]`, `[monitor]`, `concurrency.max_cooks` (use `max_concurrency`), `concurrency.max_completion_overflow`, `concurrency.merge_backpressure_threshold`, `concurrency.shutdown_timeout`, `runtime.process.max_concurrent` (use `max_concurrency`). Each prints a warning and is ignored.
