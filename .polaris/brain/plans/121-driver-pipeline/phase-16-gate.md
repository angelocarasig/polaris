Back to [[plans/121-driver-pipeline/overview]]

# Phase 16 — Gate

**Depends on:** all.

## Steps
1. **An end-to-end loop test with the fake runtime:**
   - one ticket's driver runs gather, review-design, 2 pairs (one merge conflict, then resolve), audit with one finding and a fix round, review-code, and pilot, test and profile
   - then scribe, chronicle with one cleanup issue, and `order ready`, which leads to the PR
   - also: a user steer that changes the plan, a stalled agent unblocked by `watch`, the 6-agent cap, 3 concurrent tickets, and a simulator queue with the 2-lease cap
2. **A live run on `polaris-sandbox`** (Go and web, local tracker), on a small UI ticket with Playwright pilot proof. Visible on the issue page: the roster, live diff, gallery and steer.
3. **A live run on Aletheia**, ticket "Codify the house style": a full `.swift-format` config and SwiftLint with the no-comments rule (Swift header excepted), enforced in `pre-push`, with cleanup issues filed. The real PR is reviewed by the user.
4. **An independent review**, then the results note `codebase/driver-pipeline-gate.md`.
