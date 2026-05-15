Back to [[plans/120-delivery-model/overview]]

# Phase 46 — Review Conversation Tab and Proof Media

**Depends on:** 43, 44. **Lane:** G1 (can run in parallel with 47).

## Goal
A "Conversation" tab that mirrors the PR body:
- summary
- demo video player
- screenshot gallery
- tests table (failures first)
- docs changes
- quality notes

Every proof item shows its SHA and is flagged if `Stale`. Superseded items collapse under "Previous rounds".

Use `make-interfaces-feel-better` and `react-best-practices`.

## Changes
- **New `ui/src/components/ReviewConversation.tsx`:** sections built from `DeliveryView.Proof` items that are not `superseded`. Phase 43 has no `Current` field: it groups items by (kind, stage) and registration SHA, and also supersedes items older than the stage's latest attempt that registered proof. The summary, docs and quality notes render through the existing `MarkdownBody` (`MarkdownBody.tsx:70`).
- **New `ui/src/components/ProofMedia.tsx`:**
  - `<video controls preload="metadata">` with `/api/proof/...` URLs
  - a screenshot gallery with a keyboard-accessible lightbox
  - `TestsTable`, which renders from the `tests` Meta (phase 28 schema), not from markdown. Phase 39 emits `coverage_pct: null` when coverage wasn't measured (show "—", not 0%) and an extra `runner` key (`xcresult`, `gotest`, `junit` or `none`) worth showing as a label.
- **`ui/src/test-utils.ts`:** add `buildProofItem` and `buildDelivery`.
- **`ui/src/polaris.css`:** styles alongside the existing `.review-*` rules (around `:1978`).

## Data structures
None beyond the generated types.

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:** vitest:
  - every proof kind renders
  - a `Stale` badge shows
  - superseded items are collapsed
  - an empty manifest shows a clear "No proof yet" state
  - the tests table lists failures first
- **Runtime:** for a real `in_review` order, the video plays and seeks, the lightbox opens, and the tests table matches the PR body. Take a screenshot.
