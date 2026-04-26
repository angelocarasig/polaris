Back to [[plans/120-delivery-model/overview]]

# Phase 24 — Reducer: Review Rounds (Approve, Rework, Land Outcome)

**Depends on:** 22, 23. **Lane:** C3.

## Goal
Model the human gate as pure state changes. Rework never fails an order. Landing failures send the order back to review, or to a `resolve` stage.

## Changes
- **`internal/reducer/reducer.go`:**
  - **`review_approved_external`** `{order_id, review_round, head_sha}`. Applies only if the status is `in_review` **and** `review_round == Delivery.ReviewRound`. It runs `SynthesizeLand` and moves the order to `landing`.
  - **`review_rework_external`** `{order_id, review_round, head_sha, feedback_summary}`. Same checks. It runs `SynthesizeRework`, moves the order to `active`, increments `Delivery.ReviewRound`, and records `LastExternalState` and `LastExternalRound`.
  - **`SynthesizeRework`** (a pure function) appends:
    1. `{Kind: revise, TaskKey: "revise", Skill: "revise", ExtraPrompt: "round N · PR #<PRNumber> · feedback since <ReviewRequestedAt RFC3339> · <summary>", ReviewRound: n+1}`. Write the timestamp in **UTC** (`ReviewRequestedAt.UTC().Format(time.RFC3339)`), because the `revise` skill compares it as a string (from the phase 40 review). The whole `extra_prompt` stays within 1000 runes (`orders.go:259`), so the summary is trimmed to fit, and `revise` re-reads the full comments from GitHub using the PR number and timestamp.
    2. Clones of every stage with `Kind == proof` (any round 0 stage), reset to pending with no attempts.
  - **`SynthesizeLand`** appends `{Kind: land, TaskKey: "land", Skill: "land"}`.
  - **`SynthesizeResolve`** appends `{Kind: resolve, TaskKey: "resolve", Skill: "resolve"}`, followed by clones of the proof stages.
  - **`reduceStageFailed`** for a `Kind == land` stage reads the `land_outcome` from the stage's final message:
    - `conflict`: append `resolve` and set the order `active`
    - anything else (`ci_failed`, `unaddressed_comments`, unknown):
      - set the order `in_review`, record `Delivery.LastLandError`, **increment `Delivery.ReviewRound`** and set `ReviewRequestedAt = event time`
      - emit `tracker_transition{in_review}` and `publish_pr`

      The tracker still saying "Merging" from before can't re-approve, because the status change happened before the new `ReviewRequestedAt` (phase 33's stale guard).

    In both cases the order doesn't fail and no cleanup effect is emitted.
- **How `land_outcome` reaches the reducer:**
  - add an optional `Outcome string` to `StageMessagePayload` (`event/types.go:47-59`)
  - the `land` skill reports it with `polaris event emit stage_message --payload '{"message":…,"blocking":false,"outcome":"conflict"}'`, then exits non-zero
  - when the loop handles the failure, it reads the session's last stage message (the same reader as `cook_completion.go:430-444`) and copies `outcome` into the `stage_failed` payload as `land_outcome`
- **Requeue rule (from the phase 23 review):** `order_requeued` rejects a `cancelled` order with `Delivery` set. Its branch is queued for deletion and its PR is closed. A `failed` delivery order stays requeueable on its existing branch (overview default). Add a reducer test for both cases.
- **Keep** the existing `stage_review_approved` and `stage_review_changes_requested` handlers until phase 45 migrates their callers (`control_review.go:37,146`).
- **`internal/ingest/types.go`:** register the two new events.

## Data structures
Synthesis functions in their own file, `internal/reducer/synthesis.go`, tested directly.

## Routing
Architecture / judgment · `claude` · `claude-opus-5-5`

## Verification
- **Static:** table tests for these sequences:
  - approve, then the land stage completes, then `pr_merged`, then completed
  - rework twice, then approve
  - land conflict, then resolve, then proof, then back in review
  - land `ci_failed`, then `in_review` with `LastLandError`
  - a duplicate approve for an old round is ignored
  - rework arriving while `active` is ignored
  - after a land failure, an approval for the **old** round is ignored, so it can't loop

  Tests build `Kind: proof` stages directly; real skills set `Kind` only from phase 37. `tracker_transition` is only emitted here; its handler arrives in phase 31.
- **Runtime:** none yet.
