# Configuration

Polaris is configured through `.polaris/config.toml`. The first `polaris start` writes a minimal one. Every value has a default, so a missing key never stops Polaris. Unknown and removed keys produce a `config warning` on startup and are ignored.

## Minimal config

The scaffolded config sets the mode and routing defaults:

```toml
mode = "supervised"

[routing.defaults]
provider = "claude"
model = "claude-opus-5-5"
```

## Full reference

### `mode`

Controls human oversight level. See [Modes](/concepts/modes).

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `mode` | string | `"supervised"` | Autonomy mode: `"auto"`, `"supervised"`, or `"manual"` |

```toml
mode = "supervised"
```

---

### `[routing]`

Controls which agent provider and model are used for skill execution.

#### `[routing.defaults]`

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `provider` | string | `"claude"` | Agent provider: `"claude"` or `"codex"` |
| `model` | string | `"claude-opus-5-5"` | Model identifier passed to the provider |

```toml
[routing.defaults]
provider = "claude"
model = "claude-opus-5-5"
```

### `[skills]`

Configures where Polaris discovers skill definitions. Earlier paths win. See [Skills](/concepts/skills#skill-discovery).

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `paths` | string[] | `[".polaris/skills", "~/.polaris/skills"]` | Directories to scan for SKILL.md files |

```toml
[skills]
paths = [".polaris/skills", "~/.polaris/skills"]
```

---

### `[concurrency]`

Controls parallel execution limits.

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `max_concurrency` | int | `3` | How many tickets (orders) run at once. An order's role agents don't count toward it: each order runs at most 5 live agents |

```toml
[concurrency]
max_concurrency = 3
```

::: warning Cost
Each session consumes tokens independently. `max_concurrency = 3` means up to three tickets at once, and each can run up to five agents besides its own session. Start with `max_concurrency = 1` or `2` while you're learning the system, then scale up once you've seen the cost per ticket on your workload.
:::

---

### `[agents]`

Configures paths and arguments for agent CLI binaries. Each sub-table names a provider.

#### `[agents.claude]`

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `path` | string | `""` | Path to the Claude CLI binary or directory |
| `args` | string[] | `[]` | Additional CLI arguments passed on every invocation |

```toml
[agents.claude]
path = "~/.claude"
args = ["--dangerously-skip-permissions", "--verbose"]
```

A `--settings` in `args`, a JSON object or a settings file path, is merged with the [`[enforce]`](#enforce) hooks into the one `--settings` a local session gets: your settings and hooks stay, and the enforcement hooks are added after yours. Give `--settings` at most once.

#### `[agents.codex]`

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `path` | string | `""` | Path to the Codex CLI binary or directory |
| `args` | string[] | `[]` | Additional CLI arguments passed on every invocation |

```toml
[agents.codex]
path = "~/.codex"
args = ["--full-auto"]
```

#### `[agents.roles]`

The model and reasoning effort an order's driver and role agents run on. One table per role. A role's model and effort win over `--model` and `--effort` on `polaris agent spawn`, which only fill what the role leaves unset.

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `model` | string | the role's built-in model | Model for agents of the role |
| `effort` | string | the role's built-in effort | `low`, `medium`, `high`, `xhigh` or `max`; anything else is dropped with a warning |

Built-in roles:

| Role | Model | Effort |
|------|-------|--------|
| `driver`, `teacher`, `reviewer`, `auditor` | `claude-opus-5-5` | `medium` |
| `gatherer` | `claude-opus-5-5` | `low` |
| `profiler`, `pilot` | `claude-sonnet-5-5` | `medium` |
| `tester` | `claude-sonnet-5-5` | `low` |
| `student`, `scribe`, `chronicler` | `claude-haiku-5-5` | `low` |

A role with neither a table nor a built-in model needs `--model`.

```toml
[agents.roles.gatherer]
model = "claude-opus-5-5"
effort = "high"
```

---

### `[tracker.linear]`

Makes a Linear team or project the backlog. Without `team` or `project`, Polaris uses the local tracker, `.polaris/todos.md`. See [Tracker](/concepts/tracker).

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `team` | string | — | Team key, e.g. `"ENG"`. Set this or `project`, not both |
| `project` | string | — | Project slug ID. Set this or `team`, not both |
| `label` | string | `"polaris"` | Only issues with this label are scheduled |
| `eligible_states` | string[] | `["Todo"]` | Linear state names Polaris schedules from |
| `api_key_env` | string | `"LINEAR_API_KEY"` | Environment variable holding a personal API key. Only `polaris start` reads it |

Setting both `team` and `project` is a fatal diagnostic: `polaris start` refuses to run.

#### `[tracker.linear.states]`

Maps a normalized state to your workspace's Linear state name, when it isn't the conventional one. Keys: `todo`, `in_progress`, `in_review`, `merging`, `rework`, `done`, `cancelled`. Other keys, empty names and names claimed by two keys produce a warning and are ignored.

```toml
[tracker.linear]
team = "ENG"

[tracker.linear.states]
merging = "Ready to Merge"
```

---

### `[github]`

Controls how delivery orders reach GitHub, through `git` and `gh`. Delivery to GitHub is on when the project has the git remote `remote` names and it points at github.com. Then `gh` must be 2.99 or newer, logged in to github.com, with push access to the repository, or `polaris start` stops with the fix. Without such a remote, orders still run on their branches and wait in review, but there is no PR to land.

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `remote` | string | `"origin"` | Git remote order branches are pushed to |
| `base` | string | `"main"` | Branch PRs target and orders rebase onto |
| `draft_pr_on_start` | bool | `true` | Open a draft PR after an order's first stage commit. When `false`, the PR opens when the order reaches review |

```toml
[github]
remote = "origin"
base = "main"
draft_pr_on_start = true
```

`polaris proof config --json` reports `remote` and `base` for skill scripts such as `land` and `resolve`.

---

### `[polling]`

How often Polaris reads tracker and GitHub state for its delivery orders: review decisions, PR merges, and the base branch moving.

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `interval` | duration string | `"30s"` | A Go duration such as `"30s"` or `"2m"`. Values under `"5s"` are raised to 5 seconds |

```toml
[polling]
interval = "30s"
```

---

### `[proof]`

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `feature_map` | string | the one tracked `*screens.json` | The feature map: a JSON file of the app's screens (`nodes`) and the user actions between them (`edges`, each with `from`, `to`, `trigger` and `gesture`), and optionally the `start` screen. Relative to the project root. Empty means the one `*screens.json` file git tracks; with several, set this. A path outside the project prints a `proof.feature_map` warning and is ignored. The `gather` and `pilot` agents route with it through [`polaris proof map`](/reference/cli#polaris-proof-map-path), and a UI change updates it |

```toml
[proof]
feature_map = "Demos/ScreenMap/screens.json"
```

---

### `[proof.ios]`

Turns on iOS proof: the `pilot` agent builds the app, runs a demo flow from `.polaris/proof/flows/` on a cloned simulator, and attaches the video and screenshots to the PR. When the official AXe skill is in neither your skills (`$CLAUDE_CONFIG_DIR/skills` when that is set, `~/.claude/skills` otherwise) nor the project's `.claude/skills`, `polaris start` warns, naming the fix: `axe init --client claude`. Omit it in projects without an iOS app. The section needs exactly one of `workspace` and `project`, and `scheme`. Otherwise Polaris prints a `proof.ios` config warning and ignores the section, so the project still starts without iOS proof.

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `workspace` | string | — | `.xcworkspace` path, relative to the project root. Set this or `project` |
| `project` | string | — | `.xcodeproj` path, relative to the project root. Set this or `workspace` |
| `scheme` | string | — | Shared Xcode scheme to build (required) |
| `bundle_id` | string | from build settings | App bundle ID. When empty, read from `PRODUCT_BUNDLE_IDENTIFIER` in `xcodebuild -showBuildSettings` |
| `golden_simulator` | string | `"Golden"` | Simulator Polaris clones for each lease, as `polaris-<project hash>-<order>-<holder>`. Polaris never boots, changes or deletes it. Its name must not start with `polaris-` |
| `simulators` | int | `2` | How many clones may exist at once, across every order; further leases wait in request order. See [`polaris sim`](/reference/cli#polaris-sim) |
| `signing` | string | `"adhoc"` | How the `pilot` and `test` skills sign simulator builds. `"adhoc"` signs with `CODE_SIGN_IDENTITY=-`, so entitlements such as App Groups are embedded and the app and its test host can launch. `"none"` builds with `CODE_SIGNING_ALLOWED=NO`, for projects that can't be signed ad hoc |

```toml
[proof.ios]
workspace = "App.xcworkspace"
scheme = "App"
```

`pilot` also needs [AXe](https://github.com/cameroncooke/AXe) 2.2 or newer and `ffmpeg` on `PATH`.

::: warning Simulator capacity
Every simulator is a leased clone, and `simulators` caps how many exist at once across every order. Keep it at 2 on one Mac: on a 32 GB machine, 4 pushed swap up by 6 GB and 6 failed.
:::

An optional `.polaris/proof/pr-body.md` replaces the PR description's section layout. It's a Go template over the sections `Summary`, `Ticket`, `Demo`, `Screenshots`, `Tests`, `Perf`, `Docs` and `Notes`. Polaris always ends the body with its hidden `<!-- polaris:pr-body -->` marker. The default layout is:

```
{{.Summary}}{{.Ticket}}{{.Demo}}{{.Screenshots}}{{.Tests}}{{.Perf}}{{.Docs}}{{.Notes}}
```

The body is plain ASCII, shows only the current proof, and links each commit inside the PR (or, for the base, on the base branch); a commit that is neither is left out. Polaris writes it once the PR exists and its media are uploaded, so the links can name the PR.

---

### `[enforce]`

Checks Polaris runs inside every local Claude session it starts, as Claude Code hooks passed with `--settings`, plus the patterns `polaris enforce ratchet` keeps from growing. See [`polaris enforce`](/reference/cli#polaris-enforce).

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `format` | string | `""` | Shell command run after each Edit or Write, with `{files}` replaced by the touched file, shell-quoted. Empty skips it |
| `format_glob` | string | `""` | Run `format` only on files this glob matches. Empty means every file |
| `lint` | string | `""` | Shell command run after `format`. When it fails, its output goes back to the agent as a blocking message. Empty skips it |
| `lint_glob` | string | `""` | Run `lint` only on files this glob matches, such as `"*.swift"` for SwiftLint. Empty means every file |
| `allow_markdown` | bool | `false` | Let agents create new markdown files. Without it, a Write that creates one is refused, unless the session has `POLARIS_ALLOW_MD=1` or the file is under `.polaris/state/` |
| `source_extensions` | array of strings | `.swift .m .mm .h .hpp .c .cc .cpp .go .rs .kt .kts .java .scala .cs .dart .ts .tsx .js .jsx .mjs .cjs .vue .svelte .py .rb .php .ipynb` | Files only student and tester agents, and stages without a role such as resolve and land, may write. The driver and every other role are refused writing them, with the file tools or obvious Bash writes. `source_extensions = []` refuses nothing |
| `ratchet` | array of tables | the Swift seeds | Patterns `polaris enforce ratchet` counts. `ratchet = []` counts nothing |

Globs, here and in the ratchet, follow one rule. A glob without a slash matches the file name in any directory: `"*.swift"`. A glob with a slash matches the path from the repository root (for hooks, from the session's working directory), one segment at a time: `*`, `?` and `[...]` stay inside a segment, and a `**` segment matches any number of directories, including none. So `"App/**/*.swift"` matches `App/Reader.swift` and `App/Screens/Reader/View.swift`, and `"App/*.swift"` matches only the first. A malformed `format_glob` or `lint_glob` turns its command off with a config warning, rather than running it on every file.

`format` and `lint` share 110 seconds per edit. A check that runs out of time does not block the agent: its process group is killed, the edit stands unchecked, and the agent is told to run the check itself. Claude Code kills the hook itself after 120 seconds.

Each `[[enforce.ratchet]]` entry has a unique `name`, a Go regular expression `pattern` (matched per line: `^` and `$` match at line breaks), and a `glob`. An entry missing a field, or with a bad pattern or glob, is ignored with a config warning.

Without `ratchet`, Polaris counts three Swift quick fixes: `asyncAfter` (`\.asyncAfter\(`), `Task.sleep` (`Task\.sleep\(`), and `discarded try?` (a line starting with `try?` or `_ = try?`).

```toml
[enforce]
format = "swiftformat {files}"
lint = "swiftlint lint --strict {files}"

[[enforce.ratchet]]
name = "asyncAfter"
pattern = '\.asyncAfter\('
glob = "*.swift"
```

---

### `[runtime]`

Controls which runtime executes agent sessions and per-runtime settings. See [Runtimes](/concepts/runtimes).

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `default` | string | `"process"` | Default runtime kind: `"process"`, `"sprites"` or `"cursor"` |

```toml
[runtime]
default = "process"
```

::: warning Delivery needs `process`
Delivery orders run on the `process` runtime only. With `default = "sprites"`, Polaris prints a `runtime.default` warning at startup, because sprites stages of a delivery order fail when the session completes.
:::

#### `[runtime.sprites]`

Cloud runtime using [Sprites](https://sprites.dev) sandboxed environments.

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `token_env` | string | `"SPRITES_TOKEN"` | Environment variable name for the Sprites API token |
| `base_url` | string | `""` | Custom API base URL (leave empty for default) |
| `sprite_name` | string | `""` | Name prefix for spawned sprite instances |
| `git_token_env` | string | `"GITHUB_TOKEN"` | Environment variable name for the Git token used by sprites |
| `max_concurrent` | int | `50` | Maximum concurrent sprite sessions |

#### `[runtime.cursor]`

Accepted by the config parser for Cursor background agents, but not wired to dispatch yet.

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `api_key_env` | string | `"CURSOR_API_KEY"` | Environment variable name for the Cursor API key |
| `base_url` | string | `""` | Custom API base URL |
| `repository` | string | `""` | Repository identifier |
| `max_concurrent` | int | `10` | Maximum concurrent Cursor sessions |

---

### `[server]`

Controls the web UI server.

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `port` | int | `3000` | Port for the web UI server |
| `enabled` | bool | auto | Whether to start the server. When omitted, it starts in interactive terminals |

```toml
[server]
port = 3000
enabled = true
```

## Removed keys

These keys are no longer read. Polaris warns and ignores them:

| Key | Replacement |
|-----|-------------|
| `[adapters]` | The local tracker (`.polaris/todos.md`) or `[tracker.linear]` |
| `[routing.tags]` | The scheduler sets routing per stage |
| `[recovery]`, `[monitor]` | Fixed defaults |
| `concurrency.max_cooks` | `concurrency.max_concurrency` |
| `concurrency.max_completion_overflow`, `concurrency.merge_backpressure_threshold`, `concurrency.shutdown_timeout` | Fixed internal defaults |
| `runtime.process.max_concurrent` | `concurrency.max_concurrency`: each ticket runs a driver and at most 5 agents |

## Common configurations

### Local development with Claude

Minimal setup for a single developer using Claude and the local tracker:

```toml
mode = "supervised"

[routing.defaults]
provider = "claude"
model = "claude-opus-5-5"

[agents.claude]
path = "~/.claude"

[concurrency]
max_concurrency = 2
```

### Linear and iOS proof

An iOS app whose backlog lives in Linear. The repository's [`examples/ios-linear`](https://github.com/angelocarasig/polaris/tree/main/examples/ios-linear) has the full `.polaris/` folder.

```toml
[routing.defaults]
provider = "claude"
model = "claude-opus-5-5"

[concurrency]
max_concurrency = 2

[tracker.linear]
team = "ENG"

[proof.ios]
project = "App.xcodeproj"
scheme = "App"
```
