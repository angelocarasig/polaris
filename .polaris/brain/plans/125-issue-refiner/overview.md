---
id: 125
created: 2026-12-01
status: active
---

# Plan 125 — Issue Refiner and Open Questions Gate

## Context

"New issue" in the UI files the user's text into Linear word for word (`NewIssueDialog` → `issue-create` control → `EventIssueCreateRequested` → `tracker_create` effect). A short request like "refactor the reader module, SOLID, minimal comments" reaches the driver as-is, so every stage has to guess at scope, constraints and acceptance criteria.

This plan adds two linked features:

1. **Refiner.** Before anything is filed, a read-only `refine-issue` session explores the project and turns the input into a structured ticket. The user reviews the draft in the UI, then edits, regenerates or accepts it. Only an accepted draft is filed.
2. **Open questions gate.** Questions the refiner wouldn't decide go on the ticket. At promotion they become structured state on the order. Every reviewer, agent or human, can **answer**, **add**, **dismiss** (with a reason) or **defer** (leave it for a later reviewer). Nothing may still be open when the order finishes: this is a hard gate, enforced in code.

## Ticket template (rendered into the Linear description)

Summary · Context · Goals · Non-goals · Constraints · Proposed approach · Acceptance criteria · Risks · Open questions · collapsed Original request.

Fixed rules:
- An acceptance criterion must be checkable.
- The refiner never decides something the user left open. Those decisions go in Open questions.
- The original text is always kept, verbatim, in a collapsed section.
- A draft sized L or bigger carries a suggested split into sub-issues.

## Question lifecycle

States are `open`, `answered` and `dismissed`. Answered and dismissed are terminal.

| Action  | Who | Effect |
|---------|-----|--------|
| answer  | reviewer agent or human | open → answered, with the answer text |
| add     | reviewer agent or human | new open question |
| dismiss | reviewer agent or human | open → dismissed, with a required reason ("not applicable", "out of scope") |
| defer   | reviewer agent | stays open; adds a note saying why it was passed on |

"End" means every exit from the pipeline: `polaris order ready`, human approve (UI or tracker Merging) and the no-PR done path. Each one refuses while any question is `open`.

## Scope

**In:**
- Read-only dispatch mode
- Draft schema and its renderer
- The `refine-issue` skill
- Draft state, its events and the refine session lifecycle
- Draft controls and snapshot view
- The dialog's review step and a "Refine" toggle (off = file as written)
- Question state seeded from the issue description
- The `polaris question` CLI for reviewers
- Questions in reviewer briefs
- The three completion guards
- Answering questions in the UI review panel

**Out:**
- Actually creating the suggested sub-issues (v1 shows the split only)
- Mirroring question status back into the Linear description or workpad
- Refining from the CLI (`polaris issue create` stays as written)
- Codex as a refine provider: refine refuses non-Claude routing loudly for now
- The web path dropping `Backlog` and the CLI lacking `--priority`: pre-existing gaps, logged as a todo, not fixed here

## Constraints and design decisions

**Where refinement happens.**
- (a) An LLM call from the server. No repo access, so it can't explore.
- (b) File raw, then let an order stage rewrite the Linear issue. The user never reviews before filing, and a bad ticket is already public.
- (c) **Chosen:** a one-off read-only session before filing, modelled on the bootstrap session (its own in-flight handle, not an order).
- Accepting reuses `EventIssueCreateRequested` with the **same request ID**, so the existing `create:<id>` ledger effect and Linear's derived issue UUID keep filing idempotent ([[principles/make-operations-idempotent]]).

**Draft status.** Issue-create status today is only derived from the ledger. A draft needs real canonical state (`IssueDrafts`), not a new status string bolted onto the ledger view ([[principles/redesign-from-first-principles]]).

**Read-only enforcement.**
- Today every session runs with `bypassPermissions` and no tool restriction.
- The refine session gets a tool allowlist (read and search tools, plus Write) and an enforce hook that confines Write to the one draft path.
- This is structural, not a "please don't edit" line in the prompt ([[principles/encode-lessons-in-structure]]).

**Where questions live.**
- (a) Only as markdown checkboxes in Linear, parsed on every read. Fragile, and the tracker becomes the state store.
- (b) The proof manifest. Wrong owner: it isn't reducer state.
- (c) **Chosen:** `OrderNode.Questions`, seeded once at promotion from the description's "Open questions" section, then changed only through reducer events.

**Who is a reviewer.** Polaris has no typed reviewer. The question controls check the caller's `AgentNode.Role == "reviewer"`, and the human gets the same actions through UI controls. The driver can't answer or dismiss; it has to send the question to a reviewer. That keeps "reviewer decides" true.

**The gate.**
- It goes in `unfinishedWork` (the existing `order ready` refusal, which comes back to the driver with an actionable error), and in `reduceReviewApprovedExternal` and `finishCompleted`, so neither human approve nor Done can get past it ([[principles/boundary-discipline]]).
- A blocked approve must say why in the UI. It must not silently do nothing.

**No compat.** No `omitempty` shims. Snapshot changes regenerate UI types ([[codebase/snapshot-changes-regenerate-ui-types]]).

**Experience.** The default path stays one dialog. The skip toggle sits beside the raise-PR switch ([[principles/experience-first]]).

## Applicable skills

- `go-best-practices`: all Go phases
- `testing`: every phase (TDD, fixtures)
- `react-best-practices`, `ts-best-practices`, `frontend-design`, `make-interfaces-feel-better`: UI phases
- `skill-creator`: phases 3 and 11 (skill authoring)
- `polaris`: skill frontmatter (refine-issue has no `schedule` and no `stage_kind`)

## Phases

Part A, refiner:
1. [[plans/125-issue-refiner/phase-01-read-only-dispatch]]
2. [[plans/125-issue-refiner/phase-02-draft-schema]]
3. [[plans/125-issue-refiner/phase-03-refine-issue-skill]]
4. [[plans/125-issue-refiner/phase-04-draft-state]]
5. [[plans/125-issue-refiner/phase-05-refine-session]]
6. [[plans/125-issue-refiner/phase-06-draft-controls]]
7. [[plans/125-issue-refiner/phase-07-draft-snapshot]]
8. [[plans/125-issue-refiner/phase-08-dialog-review-step]]

Part B, open questions:

9. [[plans/125-issue-refiner/phase-09-question-state]]
10. [[plans/125-issue-refiner/phase-10-question-cli]]
11. [[plans/125-issue-refiner/phase-11-reviewer-briefs]]
12. [[plans/125-issue-refiner/phase-12-completion-gate]]
13. [[plans/125-issue-refiner/phase-13-ui-questions]]

Part B depends only on the "Open questions" markdown format fixed in phase 2. It can start once phase 2 lands.

## Verification

- `pnpm check` passes after every phase. Use `pnpm build`, not bare `go build`.
- End to end ([[principles/prove-it-works]]):
  1. Run `polaris start` on a fixture project and enter the sample request ("refactor of the reader module in entirety…") with Refine on.
  2. See the draft and edit one field; Accept files exactly one Linear issue whose description matches the template.
  3. The order seeds its questions. A reviewer agent answers one, defers one and adds one.
  4. `polaris order ready` refuses while one is open and names it.
  5. Resolve it in the UI; ready and approve then succeed.
- Restart the loop while a draft is refining. It converges: it re-dispatches or fails loudly, and never hangs in `refining`.
