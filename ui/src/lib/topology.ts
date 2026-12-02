import type {
  AgentView,
  LoopState,
  Order,
  OrderStatus,
  Snapshot,
  Stage,
  StageStatus,
} from "~/client";
import { isLiveStageStatus } from "~/client/enums";
import { formatCost } from "~/client/format";
import { cardKey } from "./board";
import { shownStages, stageName } from "./stages";

// The topology draws each ticket as a lane: the scheduler hands it a
// driver, and the driver runs the drive pipeline's steps in order. Every
// step is one or more role agents; see library/skills/drive/SKILL.md.
export const STEPS = ["Gather", "Design", "Build", "Review", "Verify", "Docs", "Reflect"] as const;
export type Step = (typeof STEPS)[number];

// agentStep is the pipeline step an agent's role works in, or undefined for
// a role outside the pipeline. A reviewer reviews the design (step 2) or
// the code (step 4), as its skill says.
export function agentStep(agent: Pick<AgentView, "role" | "skill">): number | undefined {
  if (agent.role === "reviewer") {
    return agent.skill === "review-design" ? 1 : 3;
  }
  return ROLE_STEP.get(agent.role);
}

const ROLE_STEP = new Map<string, number>([
  ["gatherer", 0],
  ["teacher", 2],
  ["student", 2],
  ["auditor", 3],
  ["pilot", 4],
  ["tester", 4],
  ["profiler", 4],
  ["scribe", 5],
  ["chronicler", 6],
]);

export interface Rework {
  // The step the driver was at, and the earlier step it went back to.
  from: number;
  to: number;
  // How many times it went from `from` back to `to`.
  times: number;
}

export interface StepPath {
  // The steps in the order the driver visited them; a step visited twice
  // in a row is one visit.
  path: number[];
  // Per step, how many times it was visited.
  visits: number[];
  // Each return to an earlier step, by its from and to steps.
  rework: Rework[];
}

// stepPath orders every visit of the order's agents by when it began and
// reads off the steps the driver went through. A visit to an earlier step
// than the one before it is rework: an auditor followed by a teacher is a
// return from Review to Build.
export function stepPath(agents: AgentView[]): StepPath {
  const starts: { at: number; step: number; seq: number }[] = [];
  for (const [seq, agent] of agents.entries()) {
    const step = agentStep(agent);
    if (step === undefined) {
      continue;
    }
    for (const visit of agent.visits) {
      starts.push({ at: Date.parse(visit), step, seq });
    }
  }
  starts.sort((a, b) => a.at - b.at || a.seq - b.seq);
  const path: number[] = [];
  for (const { step } of starts) {
    if (path.at(-1) !== step) {
      path.push(step);
    }
  }
  const visits = STEPS.map((_, step) => path.filter((s) => s === step).length);
  const rework: Rework[] = [];
  for (let i = 1; i < path.length; i++) {
    const from = path[i - 1];
    const to = path[i];
    if (to >= from) {
      continue;
    }
    const seen = rework.find((r) => r.from === from && r.to === to);
    if (seen) {
      seen.times++;
    } else {
      rework.push({ from, to, times: 1 });
    }
  }
  return { path, visits, rework };
}

// The lane groups, top to bottom. A failed order ended as a done one did:
// its driver stopped, and nothing runs until it is requeued.
export const LANE_GROUPS = ["running", "waiting", "review", "done"] as const;
export type LaneGroup = (typeof LANE_GROUPS)[number];

export const LANE_GROUP_LABEL: Record<LaneGroup, string> = {
  running: "Running",
  waiting: "Waiting for a driver",
  review: "In review",
  done: "Done",
};

const ORDER_GROUP: Record<OrderStatus, LaneGroup> = {
  active: "running",
  landing: "running",
  pending: "waiting",
  in_review: "review",
  completed: "done",
  cancelled: "done",
  failed: "done",
};

// The status dots: the app's colours for running, waiting, done, failed
// and not started.
export type Dot = "running" | "waiting" | "done" | "failed" | "idle";

export function loopDot(state: LoopState): Dot {
  if (state === "running") {
    return "running";
  }
  return state === "idle" ? "idle" : "waiting";
}

// AGENT_DOT is the dot of a driver or agent status; a stopped one, or a
// status this UI does not know, is idle.
const AGENT_DOT = new Map<string, Dot>([
  ["running", "running"],
  ["queued", "waiting"],
  ["blocked", "waiting"],
  ["done", "done"],
  ["failed", "failed"],
]);

function agentDot(status: string): Dot {
  return AGENT_DOT.get(status) ?? "idle";
}

const STAGE_DOT: Record<StageStatus, Dot> = {
  pending: "idle",
  dispatching: "running",
  running: "running",
  review: "waiting",
  completed: "done",
  failed: "failed",
  skipped: "idle",
  cancelled: "idle",
};

function stageDot(stage: Stage): Dot {
  return STAGE_DOT[stage.status];
}

export interface LaneAgent {
  id: string;
  role: string;
  model: string;
  step: number;
  // Running, or waiting: queued for a session or blocked on the driver.
  dot: "running" | "waiting";
  sessionId?: string;
}

// A stage that is not the driver's pipeline: a resolve or land stage, or
// the work stage of an order no driver runs.
export interface LaneStage {
  key: string;
  name: string;
  dot: Dot;
  live: boolean;
  sessionId?: string;
}

export interface Lane {
  orderId: string;
  // The ticket's key, or the order's ID when it has no tracker issue.
  key: string;
  title: string;
  status: OrderStatus;
  group: LaneGroup;
  // Where the lane's title link goes: the issue page, or for an order with
  // no tracker issue the feed of its live stage.
  link: { to: "issue"; key: string } | { to: "feed"; sessionId: string } | null;
  driver: { dot: Dot; sessionId?: string };
  cost: number;
  steps: StepPath;
  // The step the driver is at now; undefined when it is at none: not
  // started, or finished.
  current?: number;
  // The live agents, each under its step's station.
  agents: LaneAgent[];
  stages: LaneStage[];
  reviewRound: number;
  // A finished order in one line: how it ended, its rounds, its cost.
  summary: string;
}

// orderCost sums the cost of every session the order ran: its stages'
// attempts, its driver and its agents' attempts, each once.
export function orderCost(order: Order, costs: Record<string, number>): number {
  const ids = new Set<string>();
  const add = (id?: string) => {
    if (id) {
      ids.add(id);
    }
  };
  for (const stage of order.stages) {
    add(stage.session_id);
    for (const attempt of stage.earlier_attempts ?? []) {
      add(attempt.session_id);
    }
  }
  add(order.driver?.session_id);
  for (const agent of order.agents) {
    add(agent.session_id);
    for (const attempt of agent.attempts ?? []) {
      add(attempt.session_id);
    }
  }
  let total = 0;
  for (const id of ids) {
    total += costs[id] ?? 0;
  }
  return total;
}

// outcome is how a finished order ended: a completed one with a PR merged
// it.
function outcome(order: Order): string {
  if (order.status === "completed") {
    return order.delivery?.pr ? "merged" : "done";
  }
  return order.status.replaceAll("_", " ");
}

function plural(n: number, word: string): string {
  return `${n} ${word}${n === 1 ? "" : "s"}`;
}

export function laneSummary(order: Order, cost: number): string {
  const parts = [outcome(order)];
  const rounds = order.delivery?.review_round ?? 0;
  if (rounds > 0) {
    parts.push(plural(rounds, "review round"));
  }
  parts.push(formatCost(cost));
  return parts.join(" · ");
}

// isScheduleOnly marks the scheduler's own order: the scheduler box draws
// it, so it has no lane.
function isScheduleOnly(order: Order): boolean {
  return (
    order.stages.length > 0 &&
    order.stages.every((stage) => stage.task_key?.toLowerCase().trim() === "schedule")
  );
}

function driverOf(order: Order): Lane["driver"] {
  const drive = order.stages.findLast((stage) => stage.kind === "drive");
  const sessionId = order.driver?.session_id ?? drive?.session_id;
  if (order.status === "pending") {
    return { dot: "idle", sessionId };
  }
  if (drive && isLiveStageStatus(drive.status)) {
    return { dot: stageDot(drive), sessionId };
  }
  if (order.driver) {
    return { dot: agentDot(order.driver.status), sessionId };
  }
  return { dot: drive ? stageDot(drive) : "idle", sessionId };
}

function laneLink(order: Order, stages: LaneStage[]): Lane["link"] {
  if (order.delivery) {
    return { to: "issue", key: cardKey(order) };
  }
  const session = stages.find((stage) => stage.live)?.sessionId ?? stages.at(-1)?.sessionId;
  return session ? { to: "feed", sessionId: session } : null;
}

export function buildLane(order: Order, costs: Record<string, number>): Lane {
  const steps = stepPath(order.agents);
  const agents: LaneAgent[] = [];
  let latest = { at: Number.NEGATIVE_INFINITY, step: -1 };
  for (const agent of order.agents) {
    const step = agentStep(agent);
    const dot = agentDot(agent.status);
    if (step === undefined || (dot !== "running" && dot !== "waiting")) {
      continue;
    }
    agents.push({
      id: agent.id,
      role: agent.role,
      model: agent.model,
      step,
      dot,
      sessionId: agent.session_id,
    });
    const at = Date.parse(agent.visits.at(-1) ?? agent.requested_at);
    if (at > latest.at) {
      latest = { at, step };
    }
  }
  const stages: LaneStage[] = shownStages(order.stages)
    .filter(({ stage }) => stage.kind !== "drive" && !isScheduleStage(stage))
    .map(({ key, stage }) => ({
      key,
      name: stageName(stage),
      dot: stageDot(stage),
      live: isLiveStageStatus(stage.status),
      sessionId: stage.session_id,
    }));
  const group = ORDER_GROUP[order.status];
  let current: number | undefined;
  if (latest.step >= 0) {
    current = latest.step;
  } else if (group === "running" && !stages.some((stage) => stage.live)) {
    current = steps.path.at(-1);
  }
  const cost = orderCost(order, costs);
  return {
    orderId: order.id,
    key: cardKey(order),
    title: order.delivery?.issue?.title || order.title || order.id,
    status: order.status,
    group,
    link: laneLink(order, stages),
    driver: driverOf(order),
    cost,
    steps,
    current,
    agents,
    stages,
    reviewRound: order.delivery?.review_round ?? 0,
    summary: laneSummary(order, cost),
  };
}

function isScheduleStage(stage: Stage): boolean {
  return stage.task_key?.toLowerCase().trim() === "schedule";
}

export interface LaneGroupView {
  group: LaneGroup;
  lanes: Lane[];
}

// laneGroups lays the snapshot's orders out as lanes, grouped by status in
// LANE_GROUPS order and queue order within a group. Groups with no lanes
// are left out. Done lists the most recently finished first.
export function laneGroups(snapshot: Snapshot): LaneGroupView[] {
  const lanes = snapshot.orders
    .filter((order) => !isScheduleOnly(order))
    .map((order) => ({ order, lane: buildLane(order, snapshot.session_costs) }));
  return LANE_GROUPS.map((group) => {
    const inGroup = lanes.filter(({ lane }) => lane.group === group);
    if (group === "done") {
      inGroup.sort((a, b) => finished(b.order) - finished(a.order));
    }
    return { group, lanes: inGroup.map(({ lane }) => lane) };
  }).filter(({ lanes: list }) => list.length > 0);
}

function finished(order: Order): number {
  const at = order.completed_at ? Date.parse(order.completed_at) : Number.NaN;
  return Number.isFinite(at) ? at : 0;
}

export type StationState = "done" | "current" | "revisited" | "todo";

// stationState says how a lane draws a step's station: done before the
// driver's step, the driver's step itself, visited earlier but ahead of a
// driver gone back to rework, or not reached. With no current step every
// visited station is done.
export function stationState(lane: Pick<Lane, "steps" | "current">, step: number): StationState {
  const visited = lane.steps.visits[step] > 0;
  if (lane.current === step) {
    return "current";
  }
  if (lane.current === undefined || step < lane.current) {
    return visited ? "done" : "todo";
  }
  return visited ? "revisited" : "todo";
}

// reach is the furthest station the lane's line is coloured to: the
// driver's step, else the furthest visited one; -1 for none.
export function reach(lane: Pick<Lane, "steps" | "current">): number {
  if (lane.current !== undefined) {
    return lane.current;
  }
  return lane.steps.visits.findLastIndex((n) => n > 0);
}

// shortModel drops the provider prefix a model ID carries, so the agent's
// box shows "opus-5-5", not "claude-opus-5-5".
export function shortModel(model: string): string {
  return model.replace(/^claude-/, "");
}
