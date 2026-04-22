# Configuration Reference

Polaris reads `.polaris/config.toml` in the project. When no config file exists, `polaris start` uses sensible defaults.

## Minimal config

```toml
[routing.defaults]
provider = "claude"
model = "claude-opus-5-5"

[skills]
paths = [".polaris/skills"]
```

## `mode`

Controls human oversight level: `auto` (full automation), `supervised` (human approves merges), `manual` (human triggers everything).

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
| `paths` | string[] | `[".polaris/skills", "~/.polaris/skills"]` | Directories to scan for SKILL.md files |

## `[concurrency]`

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `max_concurrency` | int | `4` | Maximum concurrent agent sessions |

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

## `[runtime]`

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `default` | string | `"process"` | Default runtime: `"process"`, `"sprites"`, or `"cursor"` |

### `[runtime.process]`

Local process runtime. Runs agent CLIs as child processes.

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `max_concurrent` | int | `4` | Maximum concurrent process sessions |

### `[runtime.sprites]`

Cloud sandboxes via sprites.dev.

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `token_env` | string | `"SPRITES_TOKEN"` | Env var for Sprites API token |
| `base_url` | string | `""` | Custom API base URL |
| `sprite_name` | string | `""` | Name prefix for spawned instances |
| `git_token_env` | string | `"GITHUB_TOKEN"` | Env var for git auth |
| `max_concurrent` | int | `50` | Maximum concurrent sprite sessions |

### `[runtime.cursor]`

Cloud runtime using Cursor background agents.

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

Turns on the `verify-ios` proof stage. Omit it in projects without an iOS app. It needs exactly one of `workspace` and `project`, and `scheme`; otherwise Polaris prints a `proof.ios` config warning and ignores the section. Flows always come from `.polaris/proof/flows/`.

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `workspace` | string | — | `.xcworkspace` path, relative to the project root (or set `project`) |
| `project` | string | — | `.xcodeproj` path, relative to the project root (or set `workspace`) |
| `scheme` | string | required | Shared scheme to build |
| `bundle_id` | string | from build settings | App bundle ID; when empty, `PRODUCT_BUNDLE_IDENTIFIER` from `xcodebuild -showBuildSettings` |
| `golden_simulator` | string | `"Golden"` | Simulator each order clones as `polaris-<order>`; never modified |

```toml
[proof.ios]
workspace = "App.xcworkspace"
scheme = "App"
```

Run at most 2 iOS proof stages at once per Mac (each boots its own simulator; 4 swaps heavily, 6 fails). There is no per-skill limit yet, so keep `concurrency.max_concurrency` low on iOS projects. `polaris proof config --json` prints this section for skill scripts.

## `[adapters.<name>]`

Adapters bridge external systems into the backlog. See `docs/concepts/adapters.md` for the full guide.

| Field | Type | Description |
|-------|------|-------------|
| `skill` | string | Skill name this adapter extends |
| `scripts` | map | Named shell commands (`sync`, `add`, `done`, `edit`) |

```toml
[adapters.backlog]
skill = "backlog"

[adapters.backlog.scripts]
sync = "adapters/backlog-sync"
add = "adapters/backlog-add"
done = "adapters/backlog-done"
edit = "adapters/backlog-edit"
```
