// Hand-written narrow union types for Go string constants.
// Tygo generates `string` for these — these unions provide type safety.

export type LoopState = "running" | "paused" | "draining" | "idle";
export type Health = "green" | "yellow" | "red";
export type TraceFilter = "all" | "tools" | "think" | "ticket";
// proof.Kind in proof/manifest.go; the snapshot's ProofView.kind carries it.
export const PROOF_KINDS = ["video", "screenshot", "tests", "perf", "docs", "quality"] as const;
export type ProofKind = (typeof PROOF_KINDS)[number];

// proof.Read does not check Kind, so the snapshot can carry kinds the UI
// does not know. normalizeSnapshot drops them with this guard.
export function isProofKind(value: string): value is ProofKind {
  return PROOF_KINDS.some((kind) => kind === value);
}

// state.ReviewAction in internal/state/delivery.go: what the reviewer asked
// for in the current round, while the tracker has not answered yet.
export const REVIEW_ACTIONS = ["approve", "rework", "close"] as const;
export type ReviewAction = (typeof REVIEW_ACTIONS)[number];

export function isReviewAction(value: string): value is ReviewAction {
  return REVIEW_ACTIONS.some((action) => action === value);
}

// state.StageLifecycleStatus in internal/state/state.go; the snapshot sends
// canonical stage statuses unchanged. `review` is a stage parked for a human.
export const STAGE_STATUSES = [
  "pending",
  "dispatching",
  "running",
  "review",
  "completed",
  "failed",
  "skipped",
  "cancelled",
] as const;
export type StageStatus = (typeof STAGE_STATUSES)[number];

export function isStageStatus(value: string): value is StageStatus {
  return STAGE_STATUSES.some((status) => status === value);
}

// A stage a session is working on: dispatched, running, or parked with its
// session kept for the human. Mirrors stageHoldsActiveSession in
// internal/snapshot/snapshot_builder.go.
export function isLiveStageStatus(status: StageStatus): boolean {
  return status === "dispatching" || status === "running" || status === "review";
}

// state.StageKind in internal/state/delivery.go. The snapshot omits the
// kind for work stages.
export const STAGE_KINDS = ["work", "proof", "drive", "land", "resolve"] as const;
export type StageKind = (typeof STAGE_KINDS)[number];

export function isStageKind(value: string): value is StageKind {
  return STAGE_KINDS.some((kind) => kind === value);
}

// state.OrderLifecycleStatus in internal/state/state.go; the snapshot sends
// canonical order statuses unchanged.
export const ORDER_STATUSES = [
  "pending",
  "active",
  "in_review",
  "landing",
  "completed",
  "failed",
  "cancelled",
] as const;
export type OrderStatus = (typeof ORDER_STATUSES)[number];

export function isOrderStatus(value: string): value is OrderStatus {
  return ORDER_STATUSES.some((status) => status === value);
}
