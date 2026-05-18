// Hand-written narrow union types for Go string constants.
// Tygo generates `string` for these — these unions provide type safety.

export type LoopState = "running" | "paused" | "draining" | "idle";
export type Health = "green" | "yellow" | "red";
export type TraceFilter = "all" | "tools" | "think" | "ticket";
// proof.Kind in proof/manifest.go; the snapshot's ProofView.kind carries it.
export type ProofKind = "video" | "screenshot" | "tests" | "docs" | "quality";

// UI-only enums (no Go constants exist).
export type StageStatus = "pending" | "active" | "completed" | "failed" | "cancelled";
export type OrderStatus = "active" | "completed" | "failed" | "failing" | "in_review" | "landing";
