Back to [[plans/120-delivery-model/overview]]

# Plan 120 — Handover Guide

How to hand plan 120 to implementation subagents. The **orchestrator** is the Claude Code session that dispatches phases, reviews their output and merges it. A **phase agent** implements exactly one phase.

## 1. Pre-flight (orchestrator, once)

- [x] The Codex removal is committed (`e891e83`, by the user). Plan 120 is committed on `main` (2026-11-28).
- [ ] The Polaris loop is **paused** (`curl -X POST localhost:3001/api/control -d '{"action":"pause"}'`, done 2026-11-28). Resume it only after phase 15, and pause it again from phase 26 to phase 41 (see the overview's breakage windows).
- [ ] **Stop `pnpm dev`** in the herdr pane before wave 1. The dev server rebuilds on every merge and would run half-migrated code against this repo's state.
- [ ] Prerequisites P1–P4 (see the overview): note which exist. Phases whose runtime check needs a missing prerequisite land on static checks only, and that check is re-run at gate 53 or 54.
- [ ] `go test ./...` baseline: only the schema tests fail (fixed by phase 2).
- Note (from phase 37): run `polaris skills install` only from the **main checkout**. Links made from a worktree point into it and break when it's cleaned up. This repo also links the five library skills into `.polaris/skills/` with relative symlinks, so interactive Claude sessions still see them.

## 2. Waves

Phases in the same wave can run **at the same time**, as long as they're in different lanes. Run at most **4 phase agents at once**. A wave starts only when every phase it depends on is **merged** into `main`. Each phase file's `Depends on` line is the source of truth.

| Wave | Phases (lane) | Notes |
|---|---|---|
| 1 | 1 (L1), 2 (L2), 4 (L3), 11 (any) | All independent |
| 2 | 3 (L2), 5 (A), 8 (B), 12 (any) | |
| 3 | 6 (A), 9 (B) | |
| 4 | 7 (A) | After this, use only the exempt commands on this repo |
| 5 | 10 (A) | |
| 6 | 13 | Waits for every Lane A and B phase |
| 7 | 14 | |
| 8 | 15 | **The orchestrator runs this itself, interactively.** Resume the loop afterwards if you want, but keep it paused before 26. |
| 9 | 16 (C1), 20 (C2), 21 (C3), 27 (D), 32 (E2), 36 (spike) | 21 no longer touches `reducer.go`. 36 runs in the scratchpad, not the repo. Only 4 at once, so 36 can wait. |
| 10 | 17 (C1), 22 (C3), 28 (D) | |
| 11 | 18 (C1), 37 (F), 44 (G1b) | 37 needs 28 merged (both edit cmdmeta and generate) |
| 12 | 19 (C1), 38 (F), 40 (F) | 38 and 40 are separate skill folders; only 38 touches config |
| 13 | 23 (C3), 29 (E1), 39 (F) | 29 waits for 19 (loop dependencies) |
| 14 | 24 (C3), 30 (E1) | |
| 15 | 25 (C3) | 31 would conflict with 25 (reducer, `cook_completion.go`) |
| 16 | 26 (C3) | **Pause the loop** before merging 26 |
| 17 | 31 (E1), 43 (G1) | 43 runs after 26 (`snapshot_builder.go`) |
| 18 | 33 (E3), 46 (G1) | |
| 19 | 34 (E3) | |
| 20 | 35 (E3) | |
| 21 | 41 (F), 45 (G2) | 41 is skill files only |
| 22 | 42 (F), 47 (G1) | |
| 23 | 48 (G2) | After 47 (both edit `polaris.css`) |
| 24 | 49 (G3) | |
| 25 | 50 (G3) | |
| 26 | 51 (G3) | |
| 27 | 52 (H) | |
| 28 | 53 (H) | Needs P2. The orchestrator drives it, with a review agent. |
| 29 | 54 (H) | Needs P1 and P3. Completion gate. |

**Files that must never be edited by two phases at once**, which the lanes enforce:
- `internal/reducer/reducer.go`, `internal/state/state.go`, `internal/ingest/types.go`
- `loop/loop.go`, `loop/loop_cycle_pipeline.go`, `loop/cook_*.go`, `loop/types.go`
- `config/*.go`, `root.go`, `cmdmeta/cmdmeta.go`, `generate/skill_polaris.go`
- `ui/src/client/generated-types.ts`

If two phases in the same wave both need one of these, run them one after the other.

## 3. Dispatching a phase agent

Use the Agent tool with `subagent_type: general-purpose`, **`isolation: "worktree"`** (a Claude Code worktree under `.claude/worktrees/`, which the hook allows), and the model from the phase's **Routing** line (`opus` or `sonnet`). Prompt template:

> You are implementing **phase NN** of plan 120 in the Polaris repo. Your current directory is your own git worktree on a fresh branch from `main`.
>
> Read these first, in full:
> 1. `<brain>/plans/120-delivery-model/overview.md`. `<brain>` is `brain/` before phase 15 and `.polaris/brain/` after it.
> 2. `<brain>/plans/120-delivery-model/handover.md`, section 4 only.
> 3. `<brain>/plans/120-delivery-model/phase-NN-<slug>.md`, which is your scope.
>
> Then follow the skills named in the overview's "Applicable skills" for your phase type (`go-best-practices`, `testing`, `skill-creator`, …).
>
> Implement exactly that phase, following the rules in handover section 4. Finish with the report in section 5.

## 4. Rules for phase agents

1. **Scope:**
   - Change only what your phase file lists, **plus** the tests, fixtures and generated files your change breaks or makes stale.
   - If a cited line number has moved, find the target by its symbol name.
   - If you find something else wrong, note it in your report; don't fix it.
2. **If the plan is wrong:** stop when the phase file's facts don't match the code (a function doesn't exist, a claim is false) in a way that changes the design. Report **BLOCKED** with the evidence. Don't redesign. Small discrepancies that don't change the design (a renamed helper, a moved file) can be adapted, and must be listed under Deviations.
3. **If you're unsure:** if a decision isn't settled by the phase file or overview and different choices would change behaviour, report **BLOCKED** with your proposed answer. Don't guess.
4. **Must pass before you finish:**
   - every command in your phase's Static verification section
   - `go build ./... && go test ./... && go vet ./...`
   - `pnpm run fixtures:loop && pnpm run fixtures:hash`
   - `pnpm --filter polaris-ui typecheck && pnpm --filter polaris-ui test` if you touched `ui/` or generated types

   Run the Runtime verification too, if its prerequisites exist. Otherwise mark it SKIPPED, with the reason.
5. **Commits:**
   - conventional commits: `type(scope): Subject` (subject capitalised, 70 characters or fewer, no trailing period), a blank line, then a body
   - one logical change per commit
   - end each message with the attribution trailer the orchestrator gives you
   - **don't push**
6. **Never:**
   - run raw `git worktree` commands (use `polaris worktree` / the `worktree` skill)
   - start or resume the Polaris loop
   - edit plan files
   - use `--no-verify`, or force-push `main`
   - publish artifacts or contact external services, other than what your phase's runtime check needs (P1 and P2 sandboxes only)
7. **Files:** create and edit them with your file tools, not shell scripts or `sed -i`. Shell is for searching, building, testing and git.

## 5. Phase agent report (required format)

The report has these sections, in order:
- **Status:** DONE, BLOCKED or PARTIAL.
- **Branch:** the branch name.
- **Commits:** each SHA with its subject.
- **Files changed:** the output of `git diff --stat main...HEAD`.
- **Verification:** each command run with PASS or FAIL. For a FAIL, the last 20 lines of output.
- **Runtime check:** PASS, FAIL, or SKIPPED (with the reason).
- **Deviations from the phase file:** a bulleted list with the reason for each, or "none".
- **Blocked on** (only if BLOCKED): the question, the evidence (file:line), and your proposed answer.
- **Follow-ups noticed (not fixed):** a bulleted list.

## 6. Orchestrator: review and merge

For each DONE report:
1. **Check the actual work, not the summary** ([[principles/prove-it-works]]):
   - read `git diff main...<branch>`
   - make sure the changes stay inside the phase's scope
   - re-run the phase's Static verification yourself on the branch
2. **Merge:**
   - rebase the branch onto the current `main`
   - re-run `go test ./... && pnpm run fixtures:loop`
   - fast-forward `main`
   - merge one at a time, even within a wave
3. Tick the phase in the tracker (section 7) and update `brain/todos.md` item 120 if a milestone completes.
4. **BLOCKED:**
   - answer the question if the overview or decisions already settle it
   - if it's a product decision, ask the user
   - then update the phase file and re-dispatch with a fresh agent
5. **After each wave:** run the full Verification list in the overview on `main`.

## 7. Status tracker

| # | Phase | Status |
|---|---|---|
| 1 | archive-upstream-backlog | ✅ |
| 2 | schema-rawmessage-fix | ✅ |
| 3 | remove-stage-groups | ✅ |
| 4 | paths-layout | ✅ |
| 5 | runtime-dir-core | ✅ |
| 6 | runtime-dir-edges | ✅ |
| 7 | config-and-scaffold | ✅ |
| 8 | worktrees-dir | ✅ |
| 9 | worktree-hook | ✅ |
| 10 | skills-path | ✅ |
| 11 | skill-generator-fix | ✅ |
| 12 | agent-preamble | ✅ |
| 13 | fixture-layout | ✅ |
| 14 | migrate-command | ✅ (+ 14b robustness fixes) |
| 15 | dogfood-cutover | ✅ |
| 16 | promotion-as-events | ✅ |
| 17 | control-mutations-as-events | ✅ |
| 18 | reconcile-canonical-only | ✅ |
| 19 | delete-reverse-sync | ✅ |
| 20 | effect-executor | ✅ (+ 20b follow-up error fix) |
| 21 | delivery-state-types | ✅ |
| 22 | stage-kind-registry | ✅ |
| 23 | reducer-pr-lifecycle | ✅ |
| 24 | reducer-review-rounds | ✅ |
| 25 | order-worktree | ✅ (+ 2 fix rounds: bootstrap exemption, exact-name branch delete) |
| 26 | retire-local-merge | ✅ |
| 27 | session-env | ✅ |
| 28 | proof-manifest-cli | ✅ |
| 29 | tracker-interface-local | ✅ |
| 30 | linear-read | ✅ (+ no-op Transition until 31) |
| 31 | linear-write | ✅ (+ branchless guards, narrow not-found, backlog fallback) |
| 32 | github-client | ✅ |
| 33 | external-poller | ✅ (+ rework waits for PR read, rotating budget) |
| 34 | delivery-publish | ✅ (+ URL redaction, non-GitHub warns, publish-gated In Review) |
| 35 | main-advanced | ✅ (+ 2 fix rounds: clone explosion, stuck SyncPending, empty-rebase guard, lease) |
| 36 | simulator-spike | ✅ |
| 37 | skills-library | ✅ |
| 38 | verify-ios-skill | ✅ (+ invalid `[proof.ios]` warns instead of failing) |
| 39 | test-proof-skill | ✅ (+ golden-simulator destination guard) |
| 40 | docs-and-revise-skills | ✅ |
| 41 | land-and-resolve-skills | ✅ (+ loop land-outcome fix, CI cap, head on failure, merge-head check) |
| 42 | schedule-skill-pipeline | ✅ (+ code-only staleness, real event catalog) |
| 43 | ui-delivery-types | ✅ (+ proof SHA injection guard) |
| 44 | proof-media-route | ✅ |
| 45 | review-header-actions | ✅ (+ comment-then-transition, failed action releases round) |
| 46 | review-conversation-and-media | ✅ (+ unknown-kind guard, markdown URL schemes) |
| 47 | files-changed-diff | ✅ (+ 5 MB cap, per-side highlighting, XSS test) |
| 48 | workpad | ✅ |
| 49 | board-view | ✅ |
| 50 | issue-first-navigation | ✅ (+ cards open issue page) |
| 51 | new-issue-dialog | ✅ (+ crash-safe local create, WS read limit) |
| 52 | docs-sweep | ✅ (+ install commands, tap owner, resolve remote check) |
| 53 | e2e-local | ✅ (2 live runs, 8 bugs fixed; see [[codebase/delivery-e2e-local]]) |
| 54 | e2e-ios-linear | ✅ gate passed: 5 live runs, 5 bugs fixed ([[codebase/delivery-e2e-ios]]) |
