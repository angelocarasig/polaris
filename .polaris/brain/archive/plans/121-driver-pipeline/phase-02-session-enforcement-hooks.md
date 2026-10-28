Back to [[plans/121-driver-pipeline/overview]]

# Phase 2 — Enforcement Hooks in Every Agent Session

**Depends on:** none.

## Goal
Move rules from prose to enforcement at the harness level (pstack gap #3). Polaris launches every agent, so it installs Claude Code hooks into each session.

## Changes
- New config section `[enforce]`:
  - `format` and `lint`: commands run after edits, with `{files}` substituted. Empty means skip.
  - `ratchet`: a list of `{name, pattern, glob}`.
  - `allow_markdown`: a bool, default false.
- **Session hooks**, written through the session's `--settings` JSON, the way Polaris already passes settings:
  - **PostToolUse on Edit/Write:** run `format`, then `lint`, on the touched files. Feed lint errors back to the agent as a blocking message.
  - **PreToolUse on Write of a new `*.md` file:** deny unless `allow_markdown` is set or the brief allows it (env `POLARIS_ALLOW_MD=1`, set per agent by the driver). Handover files under `.polaris/state/` are always allowed.
- **Quick-fix ratchet** (pstack gap #5):
  - `polaris enforce ratchet` counts each pattern across the repo and compares with `.polaris/state/ratchet.json`, the baseline from the order's base commit.
  - It fails when a count went up. The auditor and `pre-push` can run it.
  - Seed patterns for Swift: `asyncAfter`, `Task.sleep`, `try?` with a discarded result.
- The hook scripts are POSIX sh, or the `polaris` binary itself (`polaris enforce hook <event>`, which reads stdin JSON). Prefer the binary.

## Tests
- Hook handler unit tests: a lint failure blocks; a new `.md` is denied, and allowed with the env or flag; a state file is allowed.
- Ratchet count, compare and fail.
- Config parse.
