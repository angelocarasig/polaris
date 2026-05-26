// Hand-written narrow union types for Go string constants.
// Tygo generates `string` for these — these unions provide type safety.

export type LoopState = "running" | "paused" | "draining" | "idle";
export type Health = "green" | "yellow" | "red";
export type TraceFilter = "all" | "tools" | "think" | "ticket";
// proof.Kind in proof/manifest.go; the snapshot's ProofView.kind carries it.
export const PROOF_KINDS = ["video", "screenshot", "tests", "docs", "quality"] as const;
export type ProofKind = (typeof PROOF_KINDS)[number];

// proof.Read does not check Kind, so the snapshot can carry kinds the UI
// does not know. normalizeSnapshot drops them with this guard.
export function isProofKind(value: string): value is ProofKind {
  return PROOF_KINDS.some((kind) => kind === value);
}

// UI-only enums (no Go constants exist).
export type StageStatus = "pending" | "active" | "completed" | "failed" | "cancelled";
export type OrderStatus = "active" | "completed" | "failed" | "failing" | "in_review" | "landing";
