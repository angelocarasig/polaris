import type {
  Snapshot,
  Session,
  Order,
  Stage,
  PendingReviewItem,
  DeliveryView,
  ProofView,
} from "~/client";

const EXTENSION: Record<ProofView["kind"], string> = {
  video: ".mp4",
  screenshot: ".png",
  tests: ".md",
  docs: ".md",
  quality: ".md",
};

export function buildProofItem(overrides?: Partial<ProofView>): ProofView {
  const id = overrides?.id ?? `p-${Math.random().toString(36).slice(2, 6)}`;
  const kind = overrides?.kind ?? "screenshot";
  return {
    id,
    kind,
    title: `${kind} ${id}`,
    url: `/api/proof/order-1/${id}${EXTENSION[kind]}`,
    sha: "3f2a9c1d8e7b6a5f4c3d2e1f0a9b8c7d6e5f4a3b",
    stage: "verify",
    stale: false,
    superseded: false,
    ...overrides,
  };
}

export function buildDelivery(overrides?: Partial<DeliveryView>): DeliveryView {
  return {
    branch: "polaris/order-1",
    base_sha: "0a1b2c3d4e5f60718293a4b5c6d7e8f901234567",
    head_sha: "3f2a9c1d8e7b6a5f4c3d2e1f0a9b8c7d6e5f4a3b",
    review_round: 1,
    proof: [],
    ...overrides,
  };
}

export function buildStage(overrides?: Partial<Stage>): Stage {
  return {
    provider: "claude",
    model: "opus",
    status: "pending",
    ...overrides,
  };
}

export function buildOrder(overrides?: Partial<Order>): Order {
  return {
    id: `order-${Math.random().toString(36).slice(2, 8)}`,
    stages: [buildStage()],
    status: "active",
    ...overrides,
  };
}

export function buildSession(overrides?: Partial<Session>): Session {
  const id = overrides?.id ?? `session-${Math.random().toString(36).slice(2, 8)}`;
  return {
    id,
    display_name: id,
    status: "running",
    runtime: "local",
    provider: "claude",
    model: "opus",
    total_cost_usd: 0.42,
    duration_seconds: 120,
    last_activity: new Date().toISOString(),
    current_action: "Edit src/main.ts",
    health: "green",
    context_window_usage_pct: 35,
    retry_count: 0,
    idle_seconds: 0,
    loop_state: "running",
    ...overrides,
  };
}

export function buildReview(overrides?: Partial<PendingReviewItem>): PendingReviewItem {
  const orderId = overrides?.order_id ?? `order-${Math.random().toString(36).slice(2, 8)}`;
  return {
    order_id: orderId,
    stage_index: 0,
    worktree_name: `wt-${orderId}`,
    worktree_path: `/tmp/wt-${orderId}`,
    ...overrides,
  };
}

export function buildSnapshot(overrides?: Partial<Snapshot>): Snapshot {
  return {
    updated_at: new Date().toISOString(),
    loop_state: "running",
    sessions: [],
    active: [],
    recent: [],
    orders: [],
    active_order_ids: [],
    action_needed: [],
    events_by_session: {},
    feed_events: [],
    total_cost_usd: 0,
    pending_reviews: [],
    pending_review_count: 0,
    mode: "supervised",
    max_concurrency: 4,
    warnings: [],
    ...overrides,
  };
}
