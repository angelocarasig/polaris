Back to [[archive/plans/15-bootstrap-onboarding/overview]]

# Phase 3: First-Run Setup in `polaris start`

## Goal

`polaris start` detects a fresh project (no `.polaris.toml`, no `brain/`) and scaffolds the minimum structure needed to run. No separate `init` command — first run is just a special case of self-heal.

## Changes

- **`startup/firstrun.go`** (new) — `EnsureProjectStructure(projectDir string) error`
  1. Create `brain/` directory structure if missing: `brain/index.md`, `brain/todos.md` (starter template with section headers and `<!-- next-id: 1 -->`), `brain/principles.md` (empty index), `brain/plans/index.md`
  2. Create `.polaris/` directory if missing (runtime state directory)
  3. Generate minimal `.polaris.toml` if missing — just enough to start. No adapter entries — the agent sets those up later guided by the polaris skill. **Prerequisite**: todo #16 must be resolved first — `config.DefaultConfig()` should default to `claude-opus-5-5` so the scaffold and runtime defaults are consistent. Canonical scaffold:
     ```toml
     autonomy = "review"

     [routing.defaults]
     provider = "claude"
     model = "claude-opus-5-5"

     [skills]
     paths = [".agents/skills"]
     ```
  4. Log what was created so the user/agent can see what happened

- **`root.go`** — call `EnsureProjectStructure` in `PersistentPreRunE` before `config.Load`. The root pre-run is where config loading happens (`root.go:25`), so scaffolding must run there to ensure `.polaris.toml` exists before the loader reads it. Gate on the `start` command only — other commands (e.g., `skills list`, `debug`) should not scaffold.

**Idempotency**: every check is "if not exists, create." Safe to run on already-configured projects — no-op.

**What this does NOT do** (agent handles these):
- Skill installation — agent reads INSTALL.md and copies skills
- Adapter setup — agent reads polaris skill and configures adapters
- Brain injection hook — agent reads polaris skill and installs hooks
- Principle copying — agent offers this when setting up the brain

## Data Structures

- No new types needed. Uses existing `config.Config` and filesystem operations.

## Routing

| Provider | Model | Rationale |
|----------|-------|-----------|
| `codex` | `gpt-5.4` | Mechanical directory/file creation with clear spec |

## Verification

### Static
- `go test ./startup/...` — unit tests for `EnsureProjectStructure`
- Test fresh directory: all expected files created
- Test existing project: no files overwritten
- Generated `.polaris.toml` passes `config.Parse()`

### Runtime
- Run `polaris start --once` in an empty temp directory — should not crash, should create structure with no adapter diagnostics (scaffolded config has no adapter entries)
- Run again — no files recreated, same behavior
