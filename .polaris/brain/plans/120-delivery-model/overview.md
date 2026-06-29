---
id: 120
created: 2026-11-28
revised: 2026-11-28 (handover review, round 2)
status: active
---

# Plan 120 — Delivery Model: `.polaris/` Layout, Tracker, PR Review With Proof

## Context

Polaris today merges each stage's worktree straight into local `main`. You review each stage separately, and the only evidence you get is a `git diff`. The backlog is a markdown file read by shell adapter scripts. Polaris files are spread across the project root.

The target, modelled on OpenAI Symphony + Linear:

- **One tracker issue = one order = one branch = one PR.**
- Every stage commits to the order branch.
- Proof stages produce a demo video and screenshots (AXe), test results (xcresult / `go test -json` / JUnit) and docs updates. They're registered with `polaris proof add` and attached to the PR with `gh --attach`.
- You review the PR, in GitHub or in Polaris's PR-style review page.
- **Approval and rework are tracker states:** `Merging` approves, `Rework` requests changes, with PR comments as feedback. GitHub doesn't let a PR's author approve their own PR (confirmed), and Polaris uses your account.
- On approval, a `land` agent rebases, re-checks and squash-merges. Go confirms the merge from GitHub's PR state.
- When `main` moves, open orders are rebased and re-proved, so **you never review out-of-date proof**.
- A Symphony-style board, issue-first navigation and a "New issue" dialog make Polaris the cockpit.
- Everything Polaris-specific lives in one self-contained `.polaris/` folder.

**Handover:** read [[plans/120-delivery-model/handover]] before dispatching any phase.

## Decisions (user, 2026-11-28)

| Decision | Choice |
|---|---|
| Who merges | **Agent, Symphony-style.** A `land` stage runs after approval. Only GitHub's PR state can mark an order merged. |
| Approval signal | Tracker state: Linear `Merging` / `Rework`, or the same states in `.polaris/state/tracker-local.json` for the local tracker. Polaris UI buttons set these states. |
| Upstream backlog | Archived (phase 1). Plan 115 phase 7 is folded into phases 16–19. |
| Proof scope v1 | iOS (AXe) + tests + docs. Web proof comes later, behind the same manifest. |
| Layout migration | Clean break. A one-time `polaris migrate` command; no fallback reads. |
| Brain edits | Inside the order's PR. `reflect` runs in the pipeline; a standalone `meditate` order gets its own PR through the normal path. There's no `no_delivery` bypass. |
| Board UI | Yes: Milestone 7b (phases 49–51). |
| End-to-end gates | Phase 53 (local tracker, Go sandbox repo), then phase 54 (Linear + iOS on an Aletheia fork). |
| Defaults (recommended) | The draft PR opens after the first stage commit. Delivery orders run on the `process` runtime only. |
| Mode semantics (default; change if wanted) | **auto:** Polaris approves an order as soon as it reaches review, without waiting for the tracker (phases 26, 33). **supervised** (the default): waits for your tracker or UI approval. **manual:** additionally needs you to start dispatch (existing gate). |
| Failed delivery orders | Kept, not archived. They keep their branch, PR and tracker link, show as failed on the board, and `requeue` resumes on the same branch (phase 18). |

## Target layout

- `.polaris/.gitignore`: ignores `state/` and `worktrees/`.
- `.polaris/config.toml`: replaces `.polaris.toml`. Adds the `[tracker.linear]`, `[github]`, `[proof.ios]` and `[polling]` sections.
- `.polaris/skills/`: project-specific skills, which override library skills.
- `.polaris/hooks/`: Claude Code hook scripts (this repo).
- `.polaris/proof/flows/`: AXe flows, plus an optional `pr-body.md`.
- `.polaris/brain/`: learnings and plans.
- `.polaris/todos.md`: the local tracker backlog.
- `.polaris/state/`: runtime state (gitignored): mise, orders, sessions, `proof/<order>/`, `tracker-local.json`, `derived/`.
- `.polaris/worktrees/`: one worktree per active order (gitignored).
- `library/skills/` (this repo only): version-controlled shared skills, linked into `~/.polaris/skills` by `polaris skills install`.

## Scope

**In scope:**
- **Layout:** `.polaris/` and `polaris migrate`, including this repo's cutover.
- **State:** finishing canonical-state convergence (deleting the legacy reverse sync); the effect executor; delivery state and review rounds; `stage_kind`; one worktree per order; retiring the loop's local merge.
- **Agents and proof:** environment variables for agent sessions; the proof manifest and CLI.
- **Integrations:** `Tracker` with `local` and `linear` implementations, replacing the adapters; a `gh` client; the external poller; publish; reacting when `main` moves.
- **Skills:** the skills library, plus `verify-ios`, `test-proof`, `docs`, `revise`, `land`, `resolve`, and the updated `schedule`, `quality` and `reflect`.
- **UI:** the PR-style review UI, the workpad, the board, issue-first navigation and the new-issue dialog.
- **Cleanup and proof:** removing stage `group`; the schema generator fix; fixing the skill generator and CI; a docs sweep; two end-to-end gates.

**Out of scope (follow-up todos):**
- web proof (Playwright)
- Linear webhooks
- GitHub Enterprise Server
- multi-repo orders
- parallel stages within an order
- delivery on the `sprites` and `cursor` runtimes (they fail fast with a clear error)
- drag-and-drop on the board
- Codex provider changes

## Constraints and Alternatives

1. **Approval signal.**
   - (a) GitHub "Approve": impossible, because authors can't approve their own PRs.
   - (b) A PR label: no state machine.
   - **(c) Tracker state: chosen.**
2. **Merger.**
   - (a) Go.
   - **(b) Agent `land`: chosen.**
   - (c) You.
3. **Worktree shape.**
   - **(a) One reused worktree per order: chosen.** Stages are already serialized, and groups are removed.
   - (b) A branch per stage, fast-forwarded into the order branch.
4. **Tracker integration.**
   - (a) Shell adapters plus a status action.
   - **(b) A typed `Tracker` with `local` and `linear` implementations: chosen.**
   - (c) MCP.
5. **External ingress.**
   - (a) Webhooks: a local machine has no public endpoint.
   - **(b) Polling every 30s: chosen.**
6. **Proof registration.**
   - (a) A prompt convention.
   - **(b) A `polaris proof add` CLI and manifest: chosen.**
7. **Legacy `orders.json`.**
   - (a) Keep the reverse sync. Verified to wipe new statuses and stage fields (`canonical_checkpoint.go:314,324`).
   - **(b) Delete it: chosen** (phases 16–19).
8. **Shared skills.**
   - (a) Only in `~/.polaris/skills`, unversioned.
   - (b) Copied into each project.
   - **(c) `library/skills/` in this repo, linked into `~/.polaris/skills` by `polaris skills install`: chosen.**
9. **Synthesized stages.**
   - (a) Give `revise`, `land` and `resolve` a fake `schedule:`.
   - **(b) Add a `stage_kind` field, registered but not schedulable: chosen** (phase 22).
10. **Merge detection.**
    - (a) Git ancestry: fails for squash merges.
    - **(b) GitHub PR state: chosen.**

## Invariants (protect in every phase)

- Only reducer handlers change order or stage status. Each new event is registered in `internal/ingest/types.go`; unregistered types are silently ignored at `reducer.go:39`.
- An order branch is never deleted while its order is non-terminal. Cleanup of non-terminal orders uses `KeepBranch`.
- An external event applies at most once per (order, review round, status). Deduplication comes from persisted state checks, never from an in-memory index.
- `in_review` is neither busy nor terminal. It isn't archived as failed, and it can't be amended.
- Canonical state is changed only on the loop's main goroutine. Pollers and executors communicate over channels drained in `runCycleMaintenance`.
- Media is never committed to git. It lives under `state/proof/` and is uploaded with `gh --attach`.
- **CLIs called by agents never write canonical state.** They write files: the proof manifest and events.
- **Only the reducer adds effects to the ledger.** Control handlers and the poller emit events whose handlers add effects. Effects for one order run one at a time, in order. Results come back as `effect_completed` / `effect_failed`, plus an optional follow-up event (phase 20).
- **`Delivery.HeadSHA` is set only by local events** (`stage_completed`, `rebase_completed`). GitHub observations never set it.
- `go test ./...` and `pnpm run fixtures:loop` pass at the end of **every** phase. Each phase updates the tests it breaks.

## Breakage windows

Per [[principles/outcome-oriented-execution]]:

- **This repo's own loop:**
  - stays **paused** from the start of implementation until phase 15 finishes the cutover
  - stays paused again from phase 26 (local merge retired) until phase 41 (`land`) lands, because delivery orders end `in_review` with nothing to publish or land them yet
  - implementation runs through subagents in Claude Code worktrees, never through the Polaris loop
- **Phases 7–14:** the code expects the new layout while this repo is still on the old one. Only the exempt commands are used on this repo in that window: `version`, `migrate`, `schema`, `worktree` (including the hook).
- **Never acceptable:** a red `go test ./...` or `fixtures:loop` at the end of a phase, or corrupted canonical state.

## Prerequisites (provided by you)

| ID | What | Needed by |
|---|---|---|
| P1 | A Linear test team with workflow states **Todo, In Progress, In Review, Merging, Rework, Done, Canceled**, a `polaris` label, and a personal API key exported as `LINEAR_API_KEY` | runtime checks in 30, 31, 51; gate 54 |
|  | **Status (2026-11-29):** `LINEAR_API_KEY` is set in `~/.zprofile` and verified (viewer Angelo Carasig). User decision: use the existing **Aletheia** team (`ALE`) and delete every test issue and PR after gate 54 passes. Still missing on `ALE`: the **Merging** and **Rework** states and the `polaris` label. | |
| P2 | A sandbox GitHub repo under `angelocarasig` (a small Go module with tests), with push access; `gh` logged in as angelocarasig (already active). **Exists (2026-11-29):** private `angelocarasig/polaris-sandbox`, cloned at `~/Repositories/polaris-sandbox` (`textutil` package with tests). | runtime checks in 32–35, 40, 41, 45; gate 53 |
| P3 | A fork of Aletheia under `angelocarasig` (it already has accessibility identifiers, shared schemes and tests), cloned locally | runtime checks in 38, 39; gate 54 |
|  | **Status (2026-11-29):** forking is disabled on the `aletheia-ios` org, so P3 is a private **copy**: `angelocarasig/aletheia-polaris-test` (`main` from upstream `5385c6b`), cloned at `~/Repositories/aletheia-polaris-test`. Push to `upstream` is disabled. Project `Aletheia.xcodeproj`, shared scheme `Aletheia`, bundle ID `moe.aletheia`. The P1 states and label were created on Linear team `ALE`: Merging `55e2814f…`, Rework `4c8e4f04…`, label polaris `c6f9b012…`. **Cleanup after gate 54:** delete the test issues and PRs, the repo copy, and (if the user wants) the two states and the label. | |
| P4 | A GUI login session on this Mac during iOS proof runs, unless phase 36 shows it isn't needed | 36, 38, 54 |

A phase whose runtime check needs a missing prerequisite can still land on its static checks. Its runtime check is then re-run at the gate.

## Principles applied

- **[[principles/subtract-before-you-add]]:** archive, remove groups, the reverse sync, the adapters, the local merge and pending reviews *before* building replacements.
- **[[principles/foundational-thinking]]:** `paths.Layout`, `OrderDeliveryNode`, `StageKind` and the proof `Manifest` come first.
- **[[principles/redesign-from-first-principles]]:** delivery is the one path for every order that changes files.
- **[[principles/migrate-callers-then-delete-legacy-apis]]:** a clean-break layout, and deletions in phases 19, 26, 29 and 45.
- **[[principles/make-operations-idempotent]]:** migrate, publish, the poller, effects and tracker writes all converge when re-run.
- **[[principles/serialize-shared-state-mutations]]:** one goroutine changes state, and phases that edit the same files run in serial lanes.
- **[[principles/boundary-discipline]]:** Linear, `gh` and config are validated at their clients.
- **[[principles/encode-lessons-in-structure]]:** the proof CLI, `stage_kind`, the hook regex, and session environment variables instead of prompt conventions.
- **[[principles/prove-it-works]]:** the proof stages, plus gates 53 and 54.
- **[[principles/exhaust-the-design-space]]:** the alternatives above.
- **[[principles/never-block-on-the-human]]:** the only human gate is review.
- **[[principles/experience-first]]:** the PR-style review and the board.

## Applicable skills

**Installed:**
- `go-best-practices`, `testing`, `debugging`: Go phases
- `react-best-practices`, `ts-best-practices`, `make-interfaces-feel-better`, `frontend-design`: phases 43–51
- `skill-creator`: 22, 37–42
- `worktree`: 8, 9, 14, 25

**Candidates, not installed** (read them in full before adopting):
- `alleneubank/claude-code@axe-ios-simulator`: 38
- `nesszer/linear-cli@linear-api` or `anthropics/claude-tag-plugins@linear-api`: 30–31
- `openai/skills@gh-address-comments`: 40
- `openai/skills@gh-fix-ci`: 41

## Phases

**Milestone 1 — Subtract and fix**
1. [[plans/120-delivery-model/phase-01-archive-upstream-backlog]]
2. [[plans/120-delivery-model/phase-02-schema-rawmessage-fix]]
3. [[plans/120-delivery-model/phase-03-remove-stage-groups]]

**Milestone 2 — `.polaris/` layout**
4. [[plans/120-delivery-model/phase-04-paths-layout]]
5. [[plans/120-delivery-model/phase-05-runtime-dir-core]]
6. [[plans/120-delivery-model/phase-06-runtime-dir-edges]]
7. [[plans/120-delivery-model/phase-07-config-and-scaffold]]
8. [[plans/120-delivery-model/phase-08-worktrees-dir]]
9. [[plans/120-delivery-model/phase-09-worktree-hook]]
10. [[plans/120-delivery-model/phase-10-skills-path]]
11. [[plans/120-delivery-model/phase-11-skill-generator-fix]]
12. [[plans/120-delivery-model/phase-12-agent-preamble]]
13. [[plans/120-delivery-model/phase-13-fixture-layout]]
14. [[plans/120-delivery-model/phase-14-migrate-command]]
15. [[plans/120-delivery-model/phase-15-dogfood-cutover]]

**Milestone 3 — Canonical state convergence**
16. [[plans/120-delivery-model/phase-16-promotion-as-events]]
17. [[plans/120-delivery-model/phase-17-control-mutations-as-events]]
18. [[plans/120-delivery-model/phase-18-reconcile-canonical-only]]
19. [[plans/120-delivery-model/phase-19-delete-reverse-sync]]
20. [[plans/120-delivery-model/phase-20-effect-executor]]

**Milestone 4 — Delivery state**
21. [[plans/120-delivery-model/phase-21-delivery-state-types]]
22. [[plans/120-delivery-model/phase-22-stage-kind-registry]]
23. [[plans/120-delivery-model/phase-23-reducer-pr-lifecycle]]
24. [[plans/120-delivery-model/phase-24-reducer-review-rounds]]
25. [[plans/120-delivery-model/phase-25-order-worktree]]
26. [[plans/120-delivery-model/phase-26-retire-local-merge]]

**Milestone 5 — Agent environment, proof, tracker and GitHub**
27. [[plans/120-delivery-model/phase-27-session-env]]
28. [[plans/120-delivery-model/phase-28-proof-manifest-cli]]
29. [[plans/120-delivery-model/phase-29-tracker-interface-local]]
30. [[plans/120-delivery-model/phase-30-linear-read]]
31. [[plans/120-delivery-model/phase-31-linear-write]]
32. [[plans/120-delivery-model/phase-32-github-client]]
33. [[plans/120-delivery-model/phase-33-external-poller]]
34. [[plans/120-delivery-model/phase-34-delivery-publish]]
35. [[plans/120-delivery-model/phase-35-main-advanced]]

**Milestone 6 — Skills**
36. [[plans/120-delivery-model/phase-36-simulator-spike]]
37. [[plans/120-delivery-model/phase-37-skills-library]]
38. [[plans/120-delivery-model/phase-38-verify-ios-skill]]
39. [[plans/120-delivery-model/phase-39-test-proof-skill]]
40. [[plans/120-delivery-model/phase-40-docs-and-revise-skills]]
41. [[plans/120-delivery-model/phase-41-land-and-resolve-skills]]
42. [[plans/120-delivery-model/phase-42-schedule-skill-pipeline]]

**Milestone 7 — Review UI**
43. [[plans/120-delivery-model/phase-43-ui-delivery-types]]
44. [[plans/120-delivery-model/phase-44-proof-media-route]]
45. [[plans/120-delivery-model/phase-45-review-header-actions]]
46. [[plans/120-delivery-model/phase-46-review-conversation-and-media]]
47. [[plans/120-delivery-model/phase-47-files-changed-diff]]
48. [[plans/120-delivery-model/phase-48-workpad]]

**Milestone 7b — Board (Symphony-style)**
49. [[plans/120-delivery-model/phase-49-board-view]]
50. [[plans/120-delivery-model/phase-50-issue-first-navigation]]
51. [[plans/120-delivery-model/phase-51-new-issue-dialog]]

**Milestone 8 — Wrap-up and gates**
52. [[plans/120-delivery-model/phase-52-docs-sweep]]
53. [[plans/120-delivery-model/phase-53-e2e-local]]
54. [[plans/120-delivery-model/phase-54-e2e-ios-linear]]

Each phase file states its exact dependencies. The order of waves and lanes is in [[plans/120-delivery-model/handover]].

## Verification

Run at the end of every phase that touches code, and in full at plan completion:

- `go build ./... && go test ./... && go vet ./...`
- `go vet -tags e2e ./e2e/`
- `pnpm run fixtures:loop && pnpm run fixtures:hash`
- `sh scripts/lint-arch.sh`
- `pnpm --filter polaris-ui typecheck && pnpm --filter polaris-ui test` (UI or generated types touched)
- `pnpm generate && git diff --exit-code <generated polaris skill path>` (`pnpm generate` runs only gen-skill; tygo comes from `pnpm --filter polaris-ui generate:types` after phase 43)
- `pnpm docs:build` (docs touched)

**Baseline as of 2026-11-28:** `TestRunSchemaOrdersOutputsMarkdown` and `TestRenderMarkdownOrders`, `TestRenderPromptJSONOrders` and `TestValidateSpecCoverage` (in `internal/schemadoc`) fail until phase 2. CI fails on the skill snapshot until phase 11.

**Completion:** phase 54 passes.
