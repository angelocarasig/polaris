# Polaris Architecture & Vision

## Elevator Pitch

Polaris is an open-source agent orchestration framework written in Go. The core insight is that agents already know how to read and write files — so the entire system's API is just files. Skills (markdown files with YAML frontmatter) are the only extension point. An LLM decides what to work on, other LLMs do the work and prove it, and a human reviews one PR per tracker issue.

## The Three Big Ideas

### 1. Everything is a file

Everything Polaris-specific lives in one `.polaris/` folder: `config.toml`, `skills/`, `brain/`, `todos.md`, `proof/flows/`, plus gitignored `state/` (mise, canonical state, sessions, proof) and `worktrees/`. There's no SDK, no RPC protocol. An agent can read `state/mise.json` and understand the system because it's just JSON. Agents coordinate by writing files (orders, proof manifests, events), not by calling APIs.

### 2. Skills as the only extension point

A skill is a markdown file (`SKILL.md`) that tells an agent how to do something. A `schedule:` field makes it a task type the scheduler can place in orders; a `stage_kind:` field gives it a delivery role. No plugin system, no hooks API, no custom Go code. Shared delivery skills live in `library/skills/` and are linked into `~/.polaris/skills` by `polaris skills install`.

### 3. LLM judgment / Go mechanics split

Go handles everything deterministic: the loop, the reducer, file watching, session spawning, worktrees, tracker and GitHub I/O, merge detection. LLMs handle judgment: what to work on, the coding, proving and reviewing it, landing it. Go never merges a PR; the `land` agent does, and Go confirms the merge from GitHub's PR state.

---

## Architecture Walkthrough

### The Main Loop (`loop/loop.go`)

The core is a single Go event loop that runs cycles. Only this goroutine changes canonical state.

**Maintenance phase** (`runCycleMaintenance`):

1. **Check registry errors** — bail if the skill registry has failed 3+ consecutive times
2. **Monitor pass** — session health
3. **Drain completions** — process finished sessions (stage commit, proof, outcome)
4. **Process control commands** — from `control.ndjson`
5. **Drain completions again** — catch completions triggered by control commands
6. **Drain external observations** — tracker and GitHub state from the poller, as reducer events
7. **Drain effects** — results of effect handlers (`effect_completed` / `effect_failed` plus follow-up events)

**Main pipeline**:

8. **Rebuild skill registry** if stale
9. **Build cycle brief** — `state/mise.json`, with the backlog read from the tracker
10. **Prepare orders** — promote `orders-next.json` (strict compact format), normalize, bootstrap or inject a schedule order when needed
11. **Plan and spawn** — next pending stage per order, within concurrency limits
12. **Flush, publish, stamp** — persist state, update the UI snapshot, write `status.json`

### The Work Orders Model

**One tracker issue = one order = one branch = one PR.** An order is a pipeline of stages run one at a time in the order's own worktree (`.polaris/worktrees/`), each committing to the order branch. No LLM runs between stages.

```
Order "ENG-42" (tracker issue ENG-42)    branch eng-42-<title> (polaris/<id>-<title> without a tracker key)
  Status: active
  ├── Stage 0: execute     [completed]   commit
  ├── Stage 1: test-proof  [running]     commit + tests proof
  ├── Stage 2: docs        [pending]
  ├── Stage 3: quality     [pending]
  └── Stage 4: reflect     [pending]
```

**Order statuses:** `pending`, `active`, `in_review`, `landing`, `completed`, `failed`, `cancelled`. `in_review` and `landing` are neither busy nor terminal.

**Stage statuses:** `pending`, `dispatching`, `running`, `review`, `completed`, `failed`, `skipped`, `cancelled`.

**Stage kinds:** `work`, `proof`, `revise`, `land`, `resolve`. Proof stages re-run after every rework round and rebase. `revise`, `land` and `resolve` are added only by the reducer, never scheduled.

A failed delivery order keeps its branch, PR and tracker link; `requeue` resumes it on the same branch. The scheduler sees failures as events and decides recovery.

### The Data Flow

```
tracker (todos.md | Linear) --> mise.json --> [Schedule Agent] --> orders-next.json
                                                                        |
                                                              loop validates, promotes
                                                                        v
                                          order branch + worktree, stages run in turn
                                          (draft PR after first commit, push per stage,
                                           proof registered with `polaris proof add`)
                                                                        |
                                                           last stage completes
                                                                        v
                                                  publish PR body + media, mark ready,
                                                  issue -> In Review     [in_review]
                                                                        |
                        ┌───────────────────────────────┬───────────────┴─────────────┐
                        v                               v                             v
             Merging (human, or auto mode)     Rework + PR comments           Close
                        |                               |                             |
               add `land` stage [landing]      add `revise` stage, then        close PR,
               rebase, checks, CI, threads,    re-run proof stages,            issue cancelled
               gh pr merge --squash            back to in_review
                        |
          poller sees GitHub PR merged --> order completed, issue Done, branch deleted
          land outcome conflict --> add `resolve`, re-prove, back to review
          land outcome ci_failed / unaddressed_comments --> back to review
```

**Mise** ("mise en place") is the context-gathering step: backlog, active sessions, recent history and events, capacity, task types, routing. The schedule agent reads it and writes full orders with all stages laid out upfront; the order ID is the tracker issue ID.

**Cooks** run in the order's worktree, never the primary checkout. Context flows through the order branch: each stage starts from the previous stage's commits. Polaris commits whatever a stage leaves uncommitted.

**Proof** is registered through `polaris proof add` into `state/proof/<order>/manifest.json`. Media never enters git; `gh --attach` uploads it into the PR body. Each item is stamped with the HEAD it proves.

### Merge

There is no local merge. The loop never writes to `main`.

- **Who merges:** the `land` agent, after approval. It rebases onto the PR's base, pushes with a lease, runs the tests, waits for CI (fixing failures at most twice), refuses while a review thread is unresolved, then `gh pr merge --squash --match-head-commit`. It reports exactly one outcome: `merged`, `conflict`, `ci_failed` or `unaddressed_comments`.
- **What marks it merged:** only GitHub's PR state, seen by the poller. A land report is never trusted on its own. A PR merged at a head Polaris didn't prove is flagged.
- **`Delivery.HeadSHA`** is set only by local events (`stage_completed`, `rebase_completed`), never by GitHub observations.
- **Main advancing:** when the base moves, the reducer plans `rebase_order` for every open order. A clean rebase of an order with proof re-runs its proof stages; a conflict adds a `resolve` stage. You never review out-of-date proof.
- `polaris worktree merge` and the merge lock remain for agents and people working outside the loop.

### Review

Approval is a tracker state, not a GitHub review (an author can't approve their own PR, and Polaris opens PRs as you).

- **Signals:** Linear `Merging` / `Rework`, or the same states in `state/tracker-local.json` for the local tracker.
- **Review UI actions** (control commands): `review-approve` (tracker → Merging), `review-rework` (PR comment, then tracker → Rework), `review-close` (tracker → cancelled, close PR), `retry-publish` (re-run a failed publish). Each emits `review_action_requested`; the reducer plans effects; the poller observes the result and moves the order.
- **Rounds:** each Rework starts a new review round. External events apply at most once per (order, round, status), deduplicated from persisted state.
- **Mode:** `auto` approves an order as soon as it reaches review; `supervised` (default) waits for you; `manual` also gates scheduling and dispatch.

### Effects and External I/O

- **Only the reducer adds effects** to the ledger. Control handlers and the poller emit events whose handlers add effects.
- Effect handlers (tracker transitions, workpad, PR link; draft PR, push, publish, PR comment, close, delete branch, rebase) run off the main goroutine, one at a time per order and lane (tracker writes in one lane, GitHub and git work in the other), and report back over channels drained in `runCycleMaintenance`. A tracker backoff defers an effect to the tracker's retry time without using its attempts; see [[codebase/linear-request-budget]].
- The **external poller** reads tracker and GitHub every `[polling] interval` (30s) and turns changes, including those missed while Polaris was down, into reducer events.
- **CLIs called by agents never write canonical state.** They write proof files and events.

### Key Go Packages

| Package | Responsibility |
|---------|---------------|
| `.` (root) | `main` only: embeds `VERSION` and `ui/dist/client` and hands them to `internal/cli` |
| `internal/cli/` | The cobra command tree (`cmd_*.go`), `start` boundary checks and exit codes |
| `loop/` | Main cycle, stage lifecycle, effect handlers, external poller |
| `internal/reducer/` | Deterministic state transitions: PR lifecycle, review rounds, rebases; plans effects |
| `internal/state/` | Canonical state model (`OrderNode`, `StageNode`, `OrderDeliveryNode`) |
| `internal/ingest/` | Event types and idempotency (unregistered types are ignored) |
| `internal/orderx/` | Order/stage types, compact orders-next format, atomic I/O |
| `internal/taskreg/` | Task registry: skills with `schedule:` or `stage_kind:` |
| `internal/mode/` | Mode gates (`CanSchedule`, `CanDispatch`, `CanAutoApprove`) and epochs |
| `internal/paths/` | The `.polaris/` layout |
| `internal/projection/`, `internal/snapshot/` | Files, UI snapshots and WebSocket deltas from canonical state |
| `internal/migrate/` | `polaris migrate` from the legacy layout |
| `tracker/` | `Tracker` interface; `tracker/local` (todos.md), `tracker/linear` |
| `github/` | Typed `gh` client: push, PR create/edit/ready/close/comment, PR state |
| `delivery/` | PR body and tracker workpad rendering |
| `proof/` | Proof manifest and validation |
| `mise/` | Context gathering (brief builder) |
| `dispatcher/` | Session lifecycle, skill bundling, prompt composition, session env |
| `runtime/` | Runtime abstraction (`process`, `sprites`) |
| `skill/` | Skill resolution and frontmatter parsing |
| `worktree/` | Order branches and worktrees, rebase, review diffs |
| `monitor/` | Session health |
| `event/`, `parse/`, `stamp/` | NDJSON event logs, provider event parsing, timestamps |
| `server/` | Web UI backend with WebSocket streaming and proof media |
| `config/` | `.polaris/config.toml` loading and validation |
| `startup/` | First-run `.polaris/` scaffold |

### Skills

The minimal autonomous system is still two skills (`schedule`, `execute`), plus the library's `land`, `revise` and `resolve` to act on review. The library pipeline is `plan` (for `needs-plan`), `execute`, `verify-ios` (with `[proof.ios]`), `test-proof`, `docs`, `quality`, `reflect`. Each skill gets `POLARIS_SKILL_DIR` so it can run its own `scripts/`.

### The Brain (Self-Improvement)

`.polaris/brain/` is an Obsidian vault. `reflect` runs as the last stage of every delivery order and commits its notes on the order branch, so brain edits are reviewed in the same PR as the change. A standalone `meditate` order gets its own PR. "Encode lessons in structure": a lint rule, a frontmatter flag or a runtime check beats a textual instruction.

### Web UI

React + TypeScript + TanStack Router, embedded in the Go binary. The server streams snapshot updates over WebSockets. Navigation is issue-first: a Symphony-style board of tracker issues by state is the default view, each issue has a page with its workpad (stages, notes, PR), and a New issue dialog files issues through the tracker. The PR-style review page has a conversation tab with proof media (demo video, screenshots, tests, docs, quality) and a Files changed diff, with Approve, Request changes, Close and Retry publish actions.

---

## Design Essentials

### Concurrency Model

One worktree and branch per order; stages within an order are serialized, orders run in parallel up to `max_concurrency`. An order branch is never deleted while its order is non-terminal. Only the main goroutine changes canonical state; pollers and effect handlers communicate over channels.

### Crash Safety

- **Orders promotion:** schedule writes `orders-next.json`; the loop promotes by order ID and skips duplicates. Stage status is persisted before spawning, so restart + adoption reconciles orphaned stages.
- **Effects** are recorded in the ledger and retried on restart; handlers are idempotent (re-publish edits the same PR, a draft PR that exists is reused).
- **Session adoption:** on startup, adopt sessions whose PIDs are still alive.
- **Control commands:** append-only `control.ndjson` with `flock()`, idempotent replay, acks in `control-ack.ndjson`.

### Cost and Runaway Protection

- **Schedule-skip:** only spawn the scheduler when needed.
- **Scheduler-driven recovery:** no automatic retry; the LLM decides.
- **Bounded landing:** `land` fixes CI at most twice and has a CI timeout (`LAND_CI_TIMEOUT`).
- **Health monitoring:** stuck detection and context budget warnings.
- **Control commands:** `pause`, `resume`, `drain`, `skip`, `kill`, `stop`, `stop-all`, `steer`, `mode`, `enqueue`, `requeue`, `edit-item`, `reorder`, `set-max-concurrency`, `advance`, `add-stage`, `park-review`, `review-approve`, `review-rework`, `review-close`, `retry-publish`, `issue-create`.

### Provider Integration

Go doesn't talk to LLMs directly. Polaris spawns provider CLIs (`claude`, `codex`) as child processes. The `stamp` sidecar produces `raw.ndjson` + `canonical.ndjson`; `parse/` normalizes provider formats.

Prompts are assembled at dispatch: preamble + skill bundle (`SKILL.md` + `references/*.md`) + task prompt. Sessions get `POLARIS_PROJECT_DIR`, `POLARIS_ORDER_ID`, `POLARIS_STAGE_INDEX`, `POLARIS_TASK_KEY`, `POLARIS_SKILL_DIR`, `POLARIS_WORKTREE` and (process runtime) `POLARIS_SESSION_ID`.

Runtimes: `process` (default; the only one delivery orders support), `sprites` (remote VMs; rejected for delivery at stage completion, with a startup warning when it's the default), `cursor` (parsed, not wired). Default model: `claude-opus-5-5`.

### Skill Hot-Reload

Four-layer defense: (1) fsnotify watcher → registry rebuild, (2) check at dispatch → force rebuild, (3) `NormalizeAndValidateOrders` strips unknown task types, (4) bootstrap fallback if the schedule skill is missing (3 attempts, then degrade).

A missing skill is degraded operation, not a crash.
