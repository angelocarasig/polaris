Back to [[plans/120-delivery-model/overview]]

# Phase 15 — Dogfood Cutover: Migrate This Repo

**Depends on:** 14, and every earlier phase. **Lane:** serial. Run interactively, with the Polaris loop and `pnpm dev` stopped.

## Goal
Move this repo to the new layout and fix every content reference that migrate deliberately doesn't touch. The Polaris loop can resume after this phase.

## Changes
1. Rebuild `bin/polaris` (`go build -o ./bin/polaris .`), then run `go run . migrate --apply`, and commit that as its own commit.
2. **Content fixes** (a second commit):
   - **`adapters/main.go:67,113,147,190,222`:** the defaults become `.polaris/todos.md` and `.polaris/brain/plans/`. Otherwise backlog-sync returns empty until phase 29 replaces it.
   - **`generate/cmd/gen-skill/main.go:25`:** outPath becomes `.polaris/skills/polaris/SKILL.md`. In `generate/skill_polaris_test.go:72`, add `.polaris.toml` and `.agents/skills` to the removed contracts.
   - **`.github/workflows/test.yml:46`:** the snapshot path becomes `.polaris/skills/polaris/SKILL.md`.
   - **`.claude/settings.json`:**
     - hook commands use `$CLAUDE_PROJECT_DIR/.polaris/hooks/...`
     - fix the existing bug where the PostToolUse `matcher` is matched against tool names, so `"brain/"` never fires: use `"Write|Edit|MultiEdit"`
     - `auto-index-brain.sh` exits 0 unless `jq -r .tool_input.file_path` contains `/.polaris/brain/`
   - **`.polaris/hooks/inject-brain.sh` and `auto-index-brain.sh`:** read `.polaris/brain/`.
   - **`scripts/lint-arch.sh:5,42,104`, `scripts/mark-done.sh:4-6`, `scripts/sandbox.sh`, `CLAUDE.md:7,12`:** the new paths.
   - **Skill text in about 22 `.polaris/skills/*` files:** `brain/` → `.polaris/brain/`, `.agents/skills` → `.polaris/skills`, `.worktrees` → `.polaris/worktrees`. This includes the `todo` and `refine` skills, which edit todos directly.
   - **The plan itself** moves to `.polaris/brain/plans/120-delivery-model/` through migrate. Wikilinks still resolve, because the brain root moved with it.

## Data structures
None.

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:**
  - `go test ./... && pnpm run fixtures:loop && pnpm run fixtures:hash && sh scripts/lint-arch.sh`
  - `pnpm generate && git diff --exit-code .polaris/skills/polaris/SKILL.md`
  - `git grep -n -E '(^|[^.])brain/todos|\.agents/skills|\.worktrees/' -- ':!.polaris/brain/archive' ':!CHANGELOG.md'` returns nothing important (review what's left)
- **Runtime:**
  - start a fresh Claude Code session in the repo: `inject-brain` runs, and `/plan` is listed
  - edit a brain note: the index updates
  - `go run . skills list` shows `.polaris/skills`
  - `go run . start --once` (loop paused afterwards) writes only into `.polaris/state/`, and `mise.json` shows backlog item 120
