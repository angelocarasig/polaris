import type {
  Snapshot,
  EventLine,
  ControlCommand,
  ControlAck,
  ConfigDefaults,
  DiffResponse,
  HandoverFile,
  MetricsReport,
  OrderStatus,
  Stage,
  StageStatus,
} from "./types";
import { isOrderStatus, isProofKind, isReviewAction, isStageKind, isStageStatus } from "./enums";

// Typed wrapper around res.json(). The Go API server is same-origin and
// its JSON shapes are defined alongside the Go structs, so the cast is
// an earned boundary assertion rather than a blind trust of unknown data.
async function jsonBody<T>(res: Response): Promise<T> {
  return (await res.json()) as T;
}

// Go nil slices marshal to null. Normalize at the boundary so downstream
// code never sees null where it expects [].
export function normalizeSnapshot(raw: Snapshot): Snapshot {
  return {
    ...raw,
    sessions: raw.sessions ?? [],
    active: raw.active ?? [],
    recent: raw.recent ?? [],
    orders: (raw.orders ?? []).map((order) => normalizeOrder(order)),
    backlog: raw.backlog ?? [],
    active_order_ids: raw.active_order_ids ?? [],
    action_needed: raw.action_needed ?? [],
    events_by_session: raw.events_by_session ?? {},
    feed_events: raw.feed_events ?? [],
    warnings: raw.warnings ?? [],
    tracker: raw.tracker ?? { provider: "local", label: "" },
    issue_creates: raw.issue_creates ?? [],
  };
}

// warnUnknownStatus flags, in development, a status this UI does not know.
// It reads as pending, which hides the mismatch, so say so in the console.
function warnUnknownStatus(what: "order" | "stage", status: string, orderId: string): void {
  if (import.meta.env.DEV) {
    console.warn(
      `polaris: unknown ${what} status "${status}" on order ${orderId}; showing pending`,
    );
  }
}

// A status or kind added by a newer Polaris reads as pending, or as a work
// stage, so a Record keyed by the union never misses a key.
function normalizeStage(stage: Stage, orderId: string): Stage {
  const { kind, status: raw, ...rest } = stage;
  const known = isStageStatus(raw);
  if (!known) {
    warnUnknownStatus("stage", raw, orderId);
  }
  const status: StageStatus = known ? raw : "pending";
  return {
    ...rest,
    status,
    ...(kind && isStageKind(kind) && { kind }),
  };
}

function normalizeOrder(order: Snapshot["orders"][number]): Snapshot["orders"][number] {
  const { delivery, status: raw } = order;
  const known = isOrderStatus(raw);
  if (!known) {
    warnUnknownStatus("order", raw, order.id);
  }
  const status: OrderStatus = known ? raw : "pending";
  return {
    ...order,
    status,
    stages: (order.stages ?? []).map((stage) => normalizeStage(stage, order.id)),
    agents: order.agents ?? [],
    plan: order.plan ?? [],
    ...(delivery && {
      delivery: {
        ...delivery,
        // A manifest written by a newer Polaris can carry kinds this UI
        // cannot render; drop them here rather than in every component.
        proof: (delivery.proof ?? []).filter((item) => isProofKind(item.kind)),
        // An action this UI does not know reads as none requested.
        review_action:
          delivery.review_action && isReviewAction(delivery.review_action)
            ? delivery.review_action
            : undefined,
      },
    }),
  };
}

export async function fetchSnapshot(signal?: AbortSignal): Promise<Snapshot> {
  const res = await fetch("/api/snapshot", { signal });
  if (!res.ok) {
    const body = await res.text().catch(() => "");
    throw new Error(`fetchSnapshot: ${res.status}${body ? ` — ${body.trim()}` : ""}`);
  }
  return normalizeSnapshot(await jsonBody<Snapshot>(res));
}

export async function fetchSessionEvents(
  sessionId: string,
  after?: string,
  signal?: AbortSignal,
): Promise<EventLine[]> {
  const params = new URLSearchParams();
  if (after) {
    params.set("after", after);
  }
  const qs = params.toString();
  const url = `/api/sessions/${encodeURIComponent(sessionId)}/events${qs ? `?${qs}` : ""}`;
  const res = await fetch(url, { signal });
  if (!res.ok) {
    const body = await res.text().catch(() => "");
    throw new Error(`fetchSessionEvents: ${res.status}${body ? ` — ${body.trim()}` : ""}`);
  }
  return jsonBody<EventLine[]>(res);
}

export async function sendControl(cmd: ControlCommand): Promise<ControlAck> {
  const res = await fetch("/api/control", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(cmd),
  });
  if (!res.ok) {
    const body = await res.text().catch(() => "");
    throw new Error(`sendControl: ${res.status}${body ? ` — ${body.trim()}` : ""}`);
  }
  return jsonBody<ControlAck>(res);
}

export async function fetchConfig(): Promise<ConfigDefaults> {
  const res = await fetch("/api/config");
  if (!res.ok) {
    const body = await res.text().catch(() => "");
    throw new Error(`fetchConfig: ${res.status}${body ? ` — ${body.trim()}` : ""}`);
  }
  return jsonBody<ConfigDefaults>(res);
}

// fetchProofText reads a markdown proof file (docs, quality) from its
// /api/proof/<order>/<file> URL.
export async function fetchProofText(url: string): Promise<string> {
  const res = await fetch(url);
  if (!res.ok) {
    const body = await res.text().catch(() => "");
    throw new Error(`fetchProofText: ${res.status}${body ? ` — ${body.trim()}` : ""}`);
  }
  return res.text();
}

// handoverURL is where the server serves a handover file: the driver's plan
// and log, or one agent's brief or report.
export function handoverURL(
  orderId: string,
  file: Pick<HandoverFile, "kind" | "agent_id">,
): string {
  const order = encodeURIComponent(orderId);
  const kind = encodeURIComponent(file.kind);
  return file.agent_id
    ? `/api/orders/${order}/agents/${encodeURIComponent(file.agent_id)}/${kind}`
    : `/api/orders/${order}/handover/${kind}`;
}

export async function fetchHandover(url: string): Promise<string> {
  const res = await fetch(url);
  if (!res.ok) {
    const body = await res.text().catch(() => "");
    throw new Error(`fetchHandover: ${res.status}${body ? ` — ${body.trim()}` : ""}`);
  }
  return res.text();
}

// fetchMetrics asks the server for the trust metrics, computed on request.
export async function fetchMetrics(): Promise<MetricsReport> {
  const res = await fetch("/api/metrics");
  if (!res.ok) {
    const body = await res.text().catch(() => "");
    throw new Error(`fetchMetrics: ${res.status}${body ? ` — ${body.trim()}` : ""}`);
  }
  return jsonBody<MetricsReport>(res);
}

// fetchOrderHead answers the commit the order branch is at.
export async function fetchOrderHead(orderId: string): Promise<string> {
  const res = await fetch(`/api/orders/${encodeURIComponent(orderId)}/head`);
  if (!res.ok) {
    const body = await res.text().catch(() => "");
    throw new Error(`fetchOrderHead: ${res.status}${body ? ` — ${body.trim()}` : ""}`);
  }
  const { head } = await jsonBody<{ head: string }>(res);
  return head;
}

export async function fetchReviewDiff(reviewId: string): Promise<DiffResponse> {
  const res = await fetch(`/api/reviews/${encodeURIComponent(reviewId)}/diff`);
  if (!res.ok) {
    const body = await res.text().catch(() => "");
    throw new Error(`fetchReviewDiff: ${res.status}${body ? ` — ${body.trim()}` : ""}`);
  }
  return jsonBody<DiffResponse>(res);
}
