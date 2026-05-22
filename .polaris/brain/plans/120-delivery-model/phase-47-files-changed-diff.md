Back to [[plans/120-delivery-model/overview]]

# Phase 47 — Files Changed Tab and Review Routing

**Depends on:** 43, 45. **Lane:** G1.

## Goal
A GitHub-style "Files changed" view: a file list, a collapsible section per file and line numbers on both sides. Review selection and tab live in the URL.

## Changes
- **New `ui/src/lib/parseDiff.ts`** (plus a test): a pure parser that splits a patch on `diff --git` headers and handles renames (`-M`), binary files, and new and deleted files.
- **`ui/src/components/DiffViewer.tsx`:**
  - render each file with old and new line numbers, hunk headers and highlighted additions and deletions
  - highlight each file **once**, by language, with `getScopeFromLang` and `CodeHighlight`, not line by line, because `HighlightedCode` is async per block
  - CSS goes in `ui/src/polaris.css`
- **`ui/src/routes/reviews.tsx`** and **`ReviewList.tsx`:**
  - `validateSearch` handles `?order=<id>&tab=conversation|files`, which replaces the index-based tab state at `ReviewList.tsx:79`
  - `tab=conversation` renders phase 46's `<ReviewConversation order={order} />` under phase 45's header. Phase 46 built it but mounted it nowhere.
  - a file list beside the diff, built from `stat`
- **`server/server.go:294`:** the diff endpoint finds the order worktree from canonical `Delivery`, not from `ReadPendingReview`, and diffs `-M <Delivery.BaseSHA or merge-base origin/<base> HEAD>...HEAD`. Local `main` goes stale when merges happen on GitHub.

## Data structures
`DiffFile{OldPath, NewPath, Status(added|deleted|modified|renamed|binary), Hunks[{Header, Lines[{Kind(add|del|ctx), OldNo, NewNo, Text}]}]}`.

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:**
  - parser tests: renames, binary, new, deleted, multiple hunks, "\ No newline at end of file"
  - vitest for switching tabs through the search params
  - a Go test that the diff endpoint uses `BaseSHA`
- **Runtime:** for a real order, every file shows with correct line numbers. Compare a screenshot with the same PR's Files changed page on GitHub.
