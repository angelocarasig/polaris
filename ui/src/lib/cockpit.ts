import type { AgentView, HandoverFile, Order, ProofView } from "~/client";
import { isLiveStageStatus } from "~/client/enums";
import { agentSessionId } from "./board";

// DRIVER is the steer target that means the order's driver (its latest
// stage agent on an order with none), which the loop steers as a cook
// session rather than as one of the order's agents.
export const DRIVER = "driver";

// driverSessionId is the session the page shows and steers by default: the
// driver's, else the latest stage agent's, as on an order with no driver.
export function driverSessionId(order: Order): string | undefined {
  return order.driver?.session_id || agentSessionId(order);
}

// driverStatus is how the driver stands: its live stage's status while one runs,
// else what it said when it finished (order.driver is only set then), else
// how its last stage ended. "not started" before any stage ran.
export function driverStatus(order: Order): string {
  const live = order.stages.find((stage) => isLiveStageStatus(stage.status));
  if (live) {
    return live.status;
  }
  if (order.driver) {
    return order.driver.status;
  }
  return order.stages.findLast((stage) => stage.session_id)?.status ?? "not started";
}

// RosterTone is how a roster row is tinted: one per way an agent or the
// driver can stand.
export type RosterTone = "running" | "done" | "failed" | "stopped" | "blocked" | "queued";

const ROSTER_TONE: Record<string, RosterTone> = {
  // Agent and driver statuses.
  queued: "queued",
  running: "running",
  blocked: "blocked",
  done: "done",
  failed: "failed",
  stopped: "stopped",
  // Stage statuses the driver takes while its stage is live or after.
  pending: "queued",
  dispatching: "running",
  review: "blocked",
  completed: "done",
  skipped: "stopped",
  cancelled: "stopped",
  "not started": "queued",
};

// rosterTone is the tint of a row with an agent's or the driver's status;
// a status it does not know reads as queued.
export function rosterTone(status: string): RosterTone {
  return ROSTER_TONE[status] ?? "queued";
}

// LIVE_AGENT are the agent statuses the loop can still stop.
const LIVE_AGENT = new Set(["queued", "running", "blocked"]);

export function isLiveAgent(agent: AgentView): boolean {
  return LIVE_AGENT.has(agent.status);
}

export interface RosterNode {
  agent: AgentView;
  children: RosterNode[];
}

// rosterTree nests each agent under the agent that spawned it, such as a
// student under its teacher, keeping the order they were requested in. An
// agent whose spawner is not on the order sits at the top.
export function rosterTree(agents: AgentView[]): RosterNode[] {
  const nodes = new Map(agents.map((agent) => [agent.id, { agent, children: [] as RosterNode[] }]));
  const roots: RosterNode[] = [];
  for (const agent of agents) {
    const node = nodes.get(agent.id);
    if (!node) {
      continue;
    }
    const parent = agent.spawned_by ? nodes.get(agent.spawned_by) : undefined;
    if (parent && parent !== node) {
      parent.children.push(node);
    } else {
      roots.push(node);
    }
  }
  return roots;
}

// agentFile finds an agent's brief or report among the order's handover
// files; none until the agent's folder has one.
export function agentFile(
  order: Order,
  agentId: string,
  kind: "brief" | "report",
): HandoverFile | undefined {
  return order.handover.find((file) => file.agent_id === agentId && file.kind === kind);
}

// driverFile finds the driver's plan or log.
export function driverFile(order: Order, kind: "plan" | "log"): HandoverFile | undefined {
  return order.handover.find((file) => !file.agent_id && file.kind === kind);
}

// designReport is the report of the order's latest design review, which
// holds the feature's state chart.
export function designReport(order: Order): HandoverFile | undefined {
  const reviewers = order.agents.filter((agent) => agent.skill === "review-design");
  for (const reviewer of reviewers.toReversed()) {
    const report = agentFile(order, reviewer.id, "report");
    if (report) {
      return report;
    }
  }
  return undefined;
}

const MERMAID_BLOCK = /```mermaid[^\n]*\n([\s\S]*?)\n```/g;

// stateChartSource is the first stateDiagram in a design review's report,
// the mermaid source between its fences; undefined when it has none.
export function stateChartSource(markdown: string): string | undefined {
  for (const match of markdown.matchAll(MERMAID_BLOCK)) {
    const source = match[1].trim();
    if (source.startsWith("stateDiagram")) {
      return source;
    }
  }
  return undefined;
}

// GALLERY_KINDS are the proof the issue page shows while the order runs:
// what an agent saw and measured. Docs and quality notes belong to the
// review.
const GALLERY_KINDS = new Set<ProofView["kind"]>(["video", "screenshot", "tests", "perf"]);

export interface GalleryItems {
  videos: ProofView[];
  screenshots: ProofView[];
  results: ProofView[];
}

// galleryItems sorts the order's current proof into the live gallery's
// rows; proof a later run replaced is left out.
export function galleryItems(order: Order): GalleryItems {
  const out: GalleryItems = { videos: [], screenshots: [], results: [] };
  for (const item of order.delivery?.proof ?? []) {
    if (item.superseded || !GALLERY_KINDS.has(item.kind)) {
      continue;
    }
    if (item.kind === "video") {
      out.videos.push(item);
    } else if (item.kind === "screenshot") {
      out.screenshots.push(item);
    } else {
      out.results.push(item);
    }
  }
  return out;
}

// agoLabel is how long before `now` an ISO time was, coarsely.
export function agoLabel(iso: string | undefined, now: number): string {
  const at = iso ? Date.parse(iso) : Number.NaN;
  if (Number.isNaN(at)) {
    return "";
  }
  const seconds = Math.max(0, Math.round((now - at) / 1000));
  if (seconds < 60) {
    return "just now";
  }
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) {
    return `${minutes}m ago`;
  }
  const hours = Math.floor(minutes / 60);
  return hours < 24 ? `${hours}h ago` : `${Math.floor(hours / 24)}d ago`;
}
