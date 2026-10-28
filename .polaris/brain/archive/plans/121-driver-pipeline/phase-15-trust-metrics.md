Back to [[plans/121-driver-pipeline/overview]]

# Phase 15 — Trust Metrics Dashboard

**Depends on:** 3.

## Goal
The talk's charts for this project (pstack gap #8), on the existing Dashboard page.

## Metrics
All computed by Go from git, GitHub and Polaris state, with no new tracking store:
- PRs merged per month
- revert rate (`Revert "…"` commits, or reverted SHAs)
- lint-rule count over time (from the `[enforce]` configs in history)
- comment count over time (from the comment check)
- ratchet counts
- tickets by outcome
- median ticket time
- tokens or cost per ticket, split into verification versus generation by role (talk F7)

## Tests
- Metric functions on fixture git repos.
- Dashboard component tests.
