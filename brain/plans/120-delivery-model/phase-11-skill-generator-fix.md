Back to [[plans/120-delivery-model/overview]]

# Phase 11 — Make the Skill Generator Match the Committed Skill (Fix CI)

**Depends on:** nothing. **Lane:** any time.

## Goal
CI fails at "Check skill snapshot".

**Root cause (verified):** the committed `.agents/skills/polaris/SKILL.md` was hand-edited. Line 58 links `references/configuration.md`, whereas `generate/skill_polaris.go:71` emits a URL, and the trigger phrases in the description differ too. Both files still contain broken `poteto.github.io` URLs.

Make the generator the source of truth again. The output path doesn't move here: the root `.gitignore` line `.polaris/*` would hide a `.polaris/skills` output until phase 15, so the path move belongs to phase 15.

## Changes
- **`generate/skill_polaris.go`:**
  - emit the hand-edited content (the `references/configuration.md` link and the fuller description)
  - replace every `poteto.github.io/polaris` URL with a repo-relative docs path, such as `docs/reference/cli.md`. The fork has no hosted docs site.
- **`generate/skill_polaris_test.go:72`:** add `.polaris.toml` and `.agents/skills` to `TestGeneratedSkillNoRemovedContracts`'s removed list only in phase 15. Here, add a test that the output contains no `poteto.github.io`.
- **Regenerate** `.agents/skills/polaris/SKILL.md`.

## Data structures
None.

## Routing
Implementation · `claude` · `claude-sonnet-5-5`

## Verification
- **Static:** `go test ./generate/ && pnpm generate && git diff --exit-code .agents/skills/polaris/SKILL.md`.
- **Runtime:** the `Test` workflow passes on a pushed branch. Check with `gh run list -R angelocarasig/polaris -L 1`.
