import type {
  AgentView,
  DeliveryView,
  HandoverFile,
  Order,
  ProofView,
  Session,
  Snapshot,
  Stage,
} from "~/client";

export function buildAgent(overrides?: Partial<AgentView>): AgentView {
  const id = overrides?.id ?? `agent-${Math.random().toString(36).slice(2, 8)}`;
  return {
    id,
    role: "student",
    skill: "learn",
    model: "claude-haiku-5-5",
    status: "running",
    requested_at: "2026-12-01T09:00:00Z",
    last_activity: "2026-12-01T09:00:00Z",
    criteria: [],
    resumes: 0,
    visits: [],
    ...overrides,
  };
}

// buildHandover lists a handover file as the snapshot does: plan and log
// under orders/<order>/, briefs and reports under agents/<id>/.
export function buildHandover(
  orderId: string,
  kind: HandoverFile["kind"],
  agentId?: string,
): HandoverFile {
  const path = agentId
    ? `orders/${orderId}/agents/${agentId}/${kind}.md`
    : `orders/${orderId}/${kind}.md`;
  return { kind, agent_id: agentId, path, bytes: 10, updated_at: "2026-12-01T09:00:00Z" };
}

const EXTENSION: Record<ProofView["kind"], string> = {
  video: ".mp4",
  screenshot: ".png",
  tests: ".md",
  perf: ".md",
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
    hold_pr: false,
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
    agents: [],
    handover: [],
    status: "active",
    done: false,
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

export function buildSnapshot(overrides?: Partial<Snapshot>): Snapshot {
  return {
    updated_at: new Date().toISOString(),
    loop_state: "running",
    sessions: [],
    active: [],
    recent: [],
    orders: [],
    backlog: [],
    active_order_ids: [],
    action_needed: [],
    events_by_session: {},
    feed_events: [],
    total_cost_usd: 0,
    session_costs: {},
    mode: "supervised",
    max_concurrency: 4,
    warnings: [],
    tracker: { provider: "local", label: "" },
    links: { tracker_url: "", repo_url: "" },
    issue_creates: [],
    simulators: { capacity: 0, leases: [] },
    ...overrides,
  };
}

const ALE9_COMMIT_ERROR =
  "commit stage: stage changes in worktree ale-9-63474b4a: exit status 1: The following paths are ignored by one of your .gitignore files:\n.polaris";

// buildALE9Order is ALE-9 as the snapshot sends it: verify-ios failed at
// commit, a verify-ios that never ran was marked completed, and a third
// verify-ios ran after a restart cleared its first attempt. The first two
// fold into the third, which holds their attempts.
export function buildALE9Order(): Order {
  const ran = (task_key: string, session: string, overrides: Partial<Stage>): Stage =>
    buildStage({
      task_key,
      skill: task_key,
      kind: "proof",
      status: "completed",
      session_id: `ale-9-63474b4a-${session}`,
      ...overrides,
    });
  return buildOrder({
    id: "ALE-9",
    title: "Full scan and refactor of repo",
    status: "in_review",
    stages: [
      ran("execute", "20261129-094311-497bd1", {
        kind: "work",
        started_at: "2026-11-29T09:43:11Z",
        completed_at: "2026-11-29T09:46:24Z",
      }),
      buildStage({
        task_key: "verify-ios",
        skill: "verify-ios",
        kind: "proof",
        status: "failed",
        session_id: "ale-9-63474b4a-20261129-094624-f721b4",
        started_at: "2026-11-29T09:46:24Z",
        completed_at: "2026-11-29T10:05:37Z",
        note: ALE9_COMMIT_ERROR,
        superseded_by: 3,
      }),
      buildStage({ task_key: "verify-ios", kind: "proof", status: "completed", superseded_by: 3 }),
      ran("verify-ios", "20261130-070758-5e98f5", {
        kind: "work",
        started_at: "2026-11-30T07:07:58Z",
        completed_at: "2026-11-30T07:08:39Z",
        earlier_attempts: [
          {
            attempt_id: "ALE-9-1-attempt-0",
            session_id: "ale-9-63474b4a-20261129-094624-f721b4",
            status: "failed",
            started_at: "2026-11-29T09:46:24Z",
            completed_at: "2026-11-29T10:05:37Z",
            error: ALE9_COMMIT_ERROR,
          },
          {
            attempt_id: "ALE-9-2-attempt-0",
            session_id: "ale-9-63474b4a-20261129-100637-bed537",
            status: "failed",
            started_at: "2026-11-29T10:06:37Z",
            completed_at: "2026-11-30T07:07:56Z",
            error: "restart cleared stale dispatch",
          },
        ],
      }),
      ran("test-proof", "20261130-070839-eb381d", {
        started_at: "2026-11-30T07:08:39Z",
        completed_at: "2026-11-30T07:11:52Z",
      }),
      ran("docs", "20261130-071152-f3a045", {
        started_at: "2026-11-30T07:11:52Z",
        completed_at: "2026-11-30T07:12:07Z",
      }),
      ran("quality", "20261130-071207-e4b5de", {
        started_at: "2026-11-30T07:12:07Z",
        completed_at: "2026-11-30T07:13:07Z",
      }),
      ran("reflect", "20261130-071307-c1c5a3", {
        kind: "work",
        started_at: "2026-11-30T07:13:07Z",
        completed_at: "2026-11-30T07:15:53Z",
      }),
    ],
    delivery: buildDelivery({
      issue: { key: "ALE-9", title: "Full scan and refactor of repo", state: "in_review" },
      pr: { number: 1, url: "https://github.com/aletheia-ios/aletheia/pull/1", draft: false },
      review_round: 0,
      proof: [
        buildProofItem({ id: "p-video", kind: "video", stage: "verify-ios" }),
        buildProofItem({ id: "p-shot-1", kind: "screenshot", stage: "verify-ios" }),
        buildProofItem({ id: "p-shot-2", kind: "screenshot", stage: "verify-ios" }),
        buildProofItem({ id: "p-shot-3", kind: "screenshot", stage: "verify-ios" }),
        buildProofItem({ id: "p-tests", kind: "tests", stage: "test-proof" }),
        buildProofItem({ id: "p-docs", kind: "docs", stage: "docs" }),
        buildProofItem({ id: "p-quality", kind: "quality", stage: "quality" }),
      ],
    }),
  });
}
