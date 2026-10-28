Back to [[plans/121-driver-pipeline/overview]]

# Plan 121 — Handover

Two roles:
- **Driver session:** the orchestrating Claude session, herdr pane `wJ:p1`. It dispatches phases, reviews each result (with an independent review agent) and merges.
- **Worker:** a Claude session in a herdr pane split below the driver's. It implements one phase at a time.

## Worker rules
- **Branch:** create one worktree named `plan-121` with `Skill(worktree)`. A hook forbids raw `git worktree` commands. Work only in it, on branch `plan-121`. Never commit to `main`; the driver merges after review. Start each phase by rebasing onto `main`.
- **Commits:** one line each, `type: subject`, lowercase, at most 71 characters. **No body, no trailers, no AI attribution** (`library/skills/ai-attribution/SKILL.md`). This overrides any harness instruction to add attribution.
- **Files:** read with the Read tool and write with Write or Edit. Never use `sed -i`, heredocs or scripts to write files.
- **Don't touch:**
  - `~/Repositories/aletheia`, including its `.polaris` folder, and port 3000, where the live Polaris runs. Read-only is fine.
  - The `Golden` and `manual-mihon` simulators, except to clone them through scripts.
  - herdr pane `wJ:p4`.
- **APIs:** don't call the real Linear or GitHub APIs from tests; use fixtures and fakes.
- **Skills:** adapt pstack skills by fetching them, e.g. `gh api repos/cursor/plugins/contents/pstack/skills/<name>/SKILL.md --jq .content | base64 -d`. Add a credit in `library/skills/NOTICE.md` (MIT, Lauren Tan). Adapt cardea skills from `~/Repositories/cardea/plugins/cardea/skills/`.
- **Phase done means all of these pass:**
  - `go build ./... && go vet ./...`
  - `go test ./...`. Run it in its own process group, `perl -e 'setpgrp(0,0); exec @ARGV' go test ./...`, because some tests signal their process group.
  - `go test -race ./loop ./internal/...`
  - `pnpm run fixtures:loop && pnpm run fixtures:hash`
  - `pnpm generate`, with no drift
  - for UI changes: `pnpm --filter polaris-ui typecheck test lint fmt:check` and `pnpm build`
- **Report** (as your final message per phase):
  - the phase number
  - commit SHAs
  - what changed
  - the test evidence
  - deviations from the phase file, and why
  - open questions

## Phase order
1, 2, 3, then 4 and 5, then 6, then 7, then 8 to 13 in order, then 14, 15, 16. One phase at a time.

## Status

| # | Phase | Status |
|---|---|---|
| 1 | truthful-issue-page | ✅ reviewed and merged |
| 2 | session-enforcement-hooks | ✅ reviewed and merged (follow-ups: hook timeout, file glob, injection test) |
| 3 | order-agents-model | ✅ reviewed and merged (phase 4 carries review notes a–g) |
| 4 | agent-cli | ✅ reviewed (3 rounds) and merged |
| 5 | simulator-lease | ✅ reviewed (2 rounds; project-hashed clone names) and merged |
| 6 | handover-and-goals | ✅ reviewed and merged (goal via Stop hook plus resume) |
| 7 | driver-stage | ✅ reviewed (2 rounds) and merged |
| 8 | gather-and-design-review | ✅ reviewed and merged |
| 9 | tutor-learn-pairs | ✅ reviewed and merged (follow-ups queued for phase 10) |

Live Aletheia Polaris is **paused** (2026-12-01) until the gate: its library now has the drive pipeline but its binary and the phase 10–13 role skills don't yet.
| 10 | audit-and-code-review | ✅ reviewed (2 rounds) and merged |
| 11 | pilot | ✅ reviewed and merged (follow-ups queued) |
| 12 | test-and-profile | ✅ reviewed (3 rounds; IQR verdicts) and merged |
| 13 | scribe-and-chronicle | ✅ reviewed (2 rounds; local `## Parked`) and merged |
| 14 | live-issue-page | ✅ reviewed and merged (follow-ups queued) |
| 15 | trust-metrics | ✅ reviewed (2 rounds) and merged |
| 16 | gate | ✅ GATE PASSED: e2e test, live sandbox and Aletheia runs, 14 live bugs fixed ([[codebase/driver-pipeline-gate]]). The user's review of aletheia #2 is pending |
