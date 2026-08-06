---
id: 121
created: 2026-12-01
status: active
---

# Plan 121 — Driver Pipeline: One Driver per Ticket, Role Agents, Enforcement in Code

## Context

Plan 120 delivered one fixed pipeline per ticket (execute → verify-ios → test-proof → docs → quality → reflect). Live use on Aletheia showed:
- It's rigid. Every ticket runs the same stages.
- Agents write prose (brain notes, `// MARK:` conventions) instead of enforcing anything.
- The issue page misreports what ran.

Plan 121 replaces the fixed pipeline. Each ticket gets a **driver agent** that runs a team of role agents, defines the pipeline after research and review, and stays steerable by the user.

**Source of truth:** the user's "All Code Is Slop: Best Practices" artifact (https://claude.ai/artifact/KYkkVTRxk48RJN4RwTgaSq), from poteto's talk:
- Corrections become code: architecture, then types, then lint rules with root-cause error messages, then tests. Prose comes last.
- About 99% of comments are banned. **Exception, from the user: Swift file header comments ("Created by …") stay.**
- No unsolicited markdown.
- No quick fixes.
- Verification gets the biggest budget and produces reviewable artifacts.
- A feature map plus a CLI driver for runtime verification.
- Don't automate a bad loop.

Every skill in this plan passes the artifact's section 6 checklist.

**Skills:** adapt pstack (`github.com/cursor/plugins/tree/main/pstack`, MIT) where one fits; cardea's `panel`, `comment-audit` and `ux-writing` where pstack has none. Polaris began as noodle, poteto's repo, so pstack's `principle-*` skills match the brain principles already here.

**Handover:** read [[plans/121-driver-pipeline/handover]] before dispatching any phase.

## Decisions (user, 2026-11-30 to 2026-12-01)

| Decision | Choice |
|---|---|
| Orchestration | **The driver is a long-running Claude session per ticket** that makes the decisions. The Go loop is the enforcement layer underneath: worktrees, caps, the simulator lease, commit sanitising, PR, tracker and UI state. The driver acts only through `polaris` CLI primitives. |
| Autonomy | Fully autonomous. The user steers the driver (and any agent) from the issue page. There is no plan-approval gate. |
| Goal mechanism | Every agent works to a goal: Claude Code's "keep working until the goal is met" if it works headless (phase 6 spike), otherwise the Polaris equivalent. The driver checks its agents starting every 30s, backing off exponentially to every 10 min, and unblocks stalled ones. |
| Concurrency | At most **3 tickets** (drivers) at once. At most **6 agents per driver**. A **global simulator lease of 2**, shared by all drivers through Polaris, which queues requests and shows who's waiting. |
| Handover docs | Markdown briefs and reports per agent in `.polaris/state/orders/<id>/`. Local, never committed, shown on the issue page. |
| Merging | Unchanged: the user approves, `land` squash-merges and Linear goes to Done. |
| Old pipeline | Deleted, with no backward compatibility. `land`, `resolve`, `schedule` and `ai-attribution` stay. `revise` is replaced by the driver re-entering on Rework. |
| Learnings | **Code is the source of truth.** Chronicler turns lessons and steers into lint rules or checks, plus Linear cleanup tickets in Backlog for existing violations. The project brain is retired for delivery projects. |
| Docs | Scribe updates only the docs the change made wrong, wherever they already live. Where docs should live is still open; no new docs location for now. |

## Pipeline

```
driver (drive) ─ owns the ticket; steerable; writes plan.md after step 2
 1 gatherer (gather)            → gather.md
 2 reviewer (review-design)     → design-review.md + statechart; panel of 3 personas inside
 3 teacher (tutor) ⇄ student (learn)  ×1–3 pairs, each pair on a sub-branch; driver merges
 4 auditor (audit) ‖ reviewer (review-code)   findings → fix rounds via step 3
 5 pilot (pilot) ‖ tester (test) ‖ profiler (profile)   driver picks; artifacts → UI
 6 scribe (scribe)
 7 chronicler (chronicle)      corrections → checks + cleanup tickets
 → driver: `polaris order ready` → PR published, In Review → user approves → land
 Rework → driver re-enters at step 3 with the comments as requirements
```

| Role | Skill | Model | Effort |
|---|---|---|---|
| driver | `drive` | claude-opus-5-5 | high |
| gatherer | `gather` | claude-opus-5-5 | medium |
| reviewer | `review-design`, `review-code` | claude-opus-5-5 | medium |
| teacher | `tutor` | claude-opus-5-5 | medium |
| student | `learn` | claude-haiku-5-5 | low |
| auditor | `audit` | claude-opus-5-5 | medium |
| pilot | `pilot` | claude-opus-5-5 | medium |
| tester | `test` | claude-sonnet-5-5 | medium |
| profiler | `profile` | claude-sonnet-5-5 | medium |
| scribe | `scribe` | claude-sonnet-5-5 | medium |
| chronicler | `chronicle` | claude-sonnet-5-5 | medium |

Panel personas (ux-designer, average user, power user) run as subagents inside `review-design`.

## Phases

| # | Phase | Depends on |
|---|---|---|
| 1 | [[plans/121-driver-pipeline/phase-01-truthful-issue-page]] | — |
| 2 | [[plans/121-driver-pipeline/phase-02-session-enforcement-hooks]] | — |
| 3 | [[plans/121-driver-pipeline/phase-03-order-agents-model]] | — |
| 4 | [[plans/121-driver-pipeline/phase-04-agent-cli]] | 3 |
| 5 | [[plans/121-driver-pipeline/phase-05-simulator-lease]] | 3 |
| 6 | [[plans/121-driver-pipeline/phase-06-handover-and-goals]] | 4 |
| 7 | [[plans/121-driver-pipeline/phase-07-driver-stage]] | 4, 5, 6 |
| 8 | [[plans/121-driver-pipeline/phase-08-gather-and-design-review]] | 7 |
| 9 | [[plans/121-driver-pipeline/phase-09-tutor-learn-pairs]] | 7 |
| 10 | [[plans/121-driver-pipeline/phase-10-audit-and-code-review]] | 2, 7 |
| 11 | [[plans/121-driver-pipeline/phase-11-pilot]] | 5, 7 |
| 12 | [[plans/121-driver-pipeline/phase-12-test-and-profile]] | 7 |
| 13 | [[plans/121-driver-pipeline/phase-13-scribe-and-chronicle]] | 7 |
| 14 | [[plans/121-driver-pipeline/phase-14-live-issue-page]] | 1, 6, 7 |
| 15 | [[plans/121-driver-pipeline/phase-15-trust-metrics]] | 3 |
| 16 | [[plans/121-driver-pipeline/phase-16-gate]] | all |

## Constraints

- **Principles:**
  - [[principles/encode-lessons-in-structure]]: the whole plan.
  - [[principles/fix-root-causes]]: no quick fixes.
  - [[principles/prove-it-works]]: verification artifacts.
  - [[principles/boundary-discipline]]: the driver acts only through CLI primitives, and the Go loop owns invariants.
  - [[principles/subtract-before-you-add]]: delete the old pipeline.
- **Alternatives considered for orchestration:**
  1. The Go loop decides the pipeline. Rejected: rigid, the status quo.
  2. The driver spawns raw `claude` processes itself. Rejected: it bypasses caps, worktrees, the lease, sanitising and UI state.
  3. **Chosen:** the driver decides, and Polaris primitives execute and enforce.
- **No backward compatibility** (repo rule).
- **Commits:** one line, no attribution (`ai-attribution`).
- **Cross-platform:** POSIX shell or Go.
