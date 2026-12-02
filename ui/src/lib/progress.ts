import type { AgentView, Order, Stage } from "~/client";
import { isLiveStageStatus } from "~/client/enums";
import { currentStage } from "./board";
import { stageName } from "./stages";

// DRIVE_PHASES are the drive skill's pipeline steps, in order, with the
// skills of the agents that run each. They mirror the pipeline table in
// library/skills/drive/SKILL.md; an agent of another skill is in no phase.
export const DRIVE_PHASES = [
  { id: "gather", label: "Gather", skills: ["gather"] },
  { id: "design", label: "Design", skills: ["review-design"] },
  { id: "build", label: "Build", skills: ["tutor", "learn"] },
  { id: "review", label: "Review", skills: ["audit", "review-code"] },
  { id: "verify", label: "Verify", skills: ["pilot", "test", "profile"] },
  { id: "docs", label: "Docs", skills: ["scribe"] },
  { id: "chronicle", label: "Chronicle", skills: ["chronicle"] },
] as const;

const PHASE_OF_SKILL = new Map<string, number>(
  DRIVE_PHASES.flatMap((phase, index) => phase.skills.map((skill) => [skill, index] as const)),
);

// The agent statuses of an agent still at work; the rest have ended.
const LIVE_AGENT = new Set(["queued", "running", "blocked"]);

// PhaseState is how a phase stands in a run: finished (or passed over, as
// the steps a rework round skips), being worked on, held by a blocked
// agent, or still to come.
export type PhaseState = "done" | "active" | "blocked" | "upcoming";

// Indicator is the card's status icon.
export type Indicator = "spinner" | "blocked" | "failed" | "queued" | "done";

// Split compares how long the order took to reach the end of a phase with
// how long other orders took on average, as a speedrun's splits do: a
// negative delta is ahead of par. A live split is the phase still running,
// already past its par.
export interface Split {
  label: string;
  deltaMs: number;
  actualMs: number;
  parMs: number;
  samples: number;
  live: boolean;
}

// CardProgress is everything a board card says about where its order is.
export interface CardProgress {
  indicator: Indicator;
  label: string;
  detail?: string;
  // A longer explanation for the label's tooltip, such as a failure.
  note?: string;
  // The drive pipeline's phases, when the order runs one.
  phases?: PhaseState[];
  percent?: number;
  // How long the current drive run has taken, or took.
  elapsedMs?: number;
  split?: Split;
}

interface PhaseSpan {
  start: number;
  // Unset while an agent of the phase is live.
  end?: number;
  live: AgentView[];
  blocked: boolean;
}

// DriveRun is one round's drive: its stages (a restarted driver adds one)
// and the agents they spawned.
interface DriveRun {
  round: number;
  start: number;
  // Set once the round's last drive stage completed.
  end?: number;
  live: boolean;
  spans: (PhaseSpan | null)[];
}

function parse(at: string | undefined): number {
  return at ? Date.parse(at) : Number.NaN;
}

function stageStart(stage: Stage): number {
  const starts = [stage.started_at, ...(stage.earlier_attempts ?? []).map((a) => a.started_at)]
    .map((at) => parse(at))
    .filter((at) => Number.isFinite(at));
  return starts.length > 0 ? Math.min(...starts) : Number.NaN;
}

function agentStart(agent: AgentView): number {
  return parse(agent.started_at ?? agent.requested_at);
}

// agentEnd is when an ended agent finished: its last session's end, else
// its last activity.
function agentEnd(agent: AgentView): number {
  const last = agent.attempts?.at(-1)?.completed_at;
  const end = parse(last);
  return Number.isFinite(end) ? end : parse(agent.last_activity);
}

function phaseSpans(agents: AgentView[]): (PhaseSpan | null)[] {
  return DRIVE_PHASES.map((_, index) => {
    const members = agents.filter((agent) => PHASE_OF_SKILL.get(agent.skill) === index);
    if (members.length === 0) {
      return null;
    }
    const live = members.filter((agent) => LIVE_AGENT.has(agent.status));
    return {
      start: Math.min(...members.map((agent) => agentStart(agent))),
      end: live.length > 0 ? undefined : Math.max(...members.map((agent) => agentEnd(agent))),
      live,
      blocked: live.some((agent) => agent.status === "blocked"),
    };
  });
}

// driveRun is the order's drive in a review round: from its first drive
// stage's start, with the agents requested from then until the round's
// drive completed. Undefined when the round has no started drive stage.
function driveRun(order: Order, round: number): DriveRun | undefined {
  const stages = order.stages.filter(
    (stage) => stage.kind === "drive" && (stage.review_round ?? 0) === round,
  );
  const starts = stages.map((stage) => stageStart(stage)).filter((at) => Number.isFinite(at));
  if (starts.length === 0) {
    return undefined;
  }
  const start = Math.min(...starts);
  const last = stages.at(-1);
  const live = stages.some((stage) => isLiveStageStatus(stage.status));
  const end = !live && last?.status === "completed" ? parse(last.completed_at) : Number.NaN;
  const agents = order.agents.filter((agent) => {
    const at = agentStart(agent);
    return at >= start && (!Number.isFinite(end) || at <= end);
  });
  return {
    round,
    start,
    end: Number.isFinite(end) ? end : undefined,
    live,
    spans: phaseSpans(agents),
  };
}

function latestDriveRound(order: Order): number | undefined {
  const drive = order.stages.findLast((stage) => stage.kind === "drive");
  return drive ? (drive.review_round ?? 0) : undefined;
}

// RunTimes are the cumulative times of a finished first-round drive: from
// its start to the end of each phase it ran, and to its end.
interface RunTimes {
  orderId: string;
  phases: (number | null)[];
  total: number;
}

// Par is the average cumulative time to the end of each phase, and to the
// end of the drive, over other orders' finished first rounds.
export interface Par {
  phases: ({ ms: number; samples: number } | null)[];
  total: { ms: number; samples: number } | null;
}

// History holds every finished first-round drive the snapshot knows, the
// runs a card is compared with. Later rounds start part-way through the
// pipeline, so they are never compared.
export type History = RunTimes[];

export function driveHistory(orders: Order[]): History {
  const out: History = [];
  for (const order of orders) {
    const run = driveRun(order, 0);
    if (!run || run.end === undefined) {
      continue;
    }
    out.push({
      orderId: order.id,
      phases: run.spans.map((span) => (span?.end === undefined ? null : span.end - run.start)),
      total: run.end - run.start,
    });
  }
  return out;
}

function mean(values: number[]): { ms: number; samples: number } | null {
  if (values.length === 0) {
    return null;
  }
  return { ms: values.reduce((sum, v) => sum + v, 0) / values.length, samples: values.length };
}

// parFor is the par an order is compared with: every other order's run.
export function parFor(history: History, orderId: string): Par {
  const others = history.filter((run) => run.orderId !== orderId);
  return {
    phases: DRIVE_PHASES.map((_, index) =>
      mean(others.map((run) => run.phases[index]).filter((ms): ms is number => ms !== null)),
    ),
    total: mean(others.map((run) => run.total)),
  };
}

function phaseStates(run: DriveRun): PhaseState[] {
  const reached = run.spans.findLastIndex((span) => span !== null);
  return run.spans.map((span, index) => {
    if (span && span.live.length > 0) {
      return span.blocked ? "blocked" : "active";
    }
    if (span || index < reached) {
      return "done";
    }
    return "upcoming";
  });
}

// runPercent counts a done phase whole and a live one by how far into its
// average length it is (at most 90%), or half with no par; the run is 100%
// once its drive completed.
function runPercent(run: DriveRun, par: Par, now: number): number {
  if (run.end !== undefined) {
    return 100;
  }
  let sum = 0;
  for (const [index, state] of phaseStates(run).entries()) {
    const span = run.spans[index];
    if (state === "done") {
      sum += 1;
    } else if (span && state !== "upcoming") {
      const parEnd = par.phases[index]?.ms;
      const parStart = index > 0 ? (par.phases[index - 1]?.ms ?? 0) : 0;
      const length = parEnd === undefined ? 0 : parEnd - parStart;
      sum += length > 0 ? Math.min(0.9, (now - span.start) / length) : 0.5;
    }
  }
  return Math.round((sum / DRIVE_PHASES.length) * 100);
}

// runSplit is the split a card shows: the run's total once it finished;
// else the live phase once it is past par; else the last phase that ended.
// Only first rounds have one, and only with par to compare against.
function runSplit(run: DriveRun, par: Par, now: number): Split | undefined {
  if (run.round !== 0) {
    return undefined;
  }
  if (run.end !== undefined) {
    if (!par.total) {
      return undefined;
    }
    const actual = run.end - run.start;
    return {
      label: "Total",
      actualMs: actual,
      parMs: par.total.ms,
      deltaMs: actual - par.total.ms,
      samples: par.total.samples,
      live: false,
    };
  }
  const elapsed = now - run.start;
  for (let i = run.spans.length - 1; i >= 0; i--) {
    const span = run.spans[i];
    const phasePar = par.phases[i];
    if (!span || span.live.length === 0 || !phasePar || elapsed <= phasePar.ms) {
      continue;
    }
    return {
      label: DRIVE_PHASES[i].label,
      actualMs: elapsed,
      parMs: phasePar.ms,
      deltaMs: elapsed - phasePar.ms,
      samples: phasePar.samples,
      live: true,
    };
  }
  for (let i = run.spans.length - 1; i >= 0; i--) {
    const end = run.spans[i]?.end;
    const phasePar = par.phases[i];
    if (end === undefined || !phasePar) {
      continue;
    }
    const actual = end - run.start;
    return {
      label: DRIVE_PHASES[i].label,
      actualMs: actual,
      parMs: phasePar.ms,
      deltaMs: actual - phasePar.ms,
      samples: phasePar.samples,
      live: false,
    };
  }
  return undefined;
}

function roles(agents: AgentView[]): string {
  return [...new Set(agents.map((agent) => agent.role))].join(", ");
}

// driveProgress says where a live drive run is: the phase its live agents
// work on (the earliest, as a fix round reopening a teacher holds the rest
// back), or, with none live, the driver judging the last phase that ended.
function driveProgress(
  order: Order,
  run: DriveRun,
  { par, now }: { par: Par; now: number },
): CardProgress {
  const base = {
    phases: phaseStates(run),
    percent: runPercent(run, par, now),
    elapsedMs: now - run.start,
    split: runSplit(run, par, now),
  };
  const liveIndex = run.spans.findIndex((span) => span !== null && span.live.length > 0);
  if (liveIndex !== -1) {
    const { [liveIndex]: span } = run.spans;
    const blocked = span?.live.filter((agent) => agent.status === "blocked") ?? [];
    const { label } = DRIVE_PHASES[liveIndex];
    if (blocked.length > 0) {
      return {
        ...base,
        indicator: "blocked",
        label,
        detail: `${roles(blocked)} blocked`,
        note: `${roles(blocked)} waiting on the driver`,
      };
    }
    return { ...base, indicator: "spinner", label, detail: roles(span?.live ?? []) };
  }
  const lastIndex = run.spans.findLastIndex((span) => span !== null);
  if (lastIndex === -1) {
    return { ...base, indicator: "spinner", label: "Planning", detail: "driver" };
  }
  const stage = currentStage(order);
  if (stage?.status === "review") {
    return {
      ...base,
      indicator: "blocked",
      label: DRIVE_PHASES[lastIndex].label,
      detail: "needs you",
      note: stage.note,
    };
  }
  return {
    ...base,
    indicator: "spinner",
    label: DRIVE_PHASES[lastIndex].label,
    detail: "driver judging",
  };
}

// The labels of stages that are not a drive, by kind.
const STAGE_LABEL: Record<string, string> = {
  land: "Landing",
  resolve: "Resolving conflicts",
};

// stageProgress reports a live stage that is not a drive: a land, a
// conflict resolve, or a work or proof stage of an order with no driver.
function stageLabel(stage: Stage): string {
  return STAGE_LABEL[stage.kind ?? ""] ?? stageName(stage);
}

function stageProgress(stage: Stage): CardProgress {
  const label = stageLabel(stage);
  if (stage.status === "review") {
    return { indicator: "blocked", label, detail: "needs you", note: stage.note };
  }
  return { indicator: "spinner", label };
}

// The labels of orders whose work is handed over, by order status.
const FINISHED_LABEL: Partial<Record<Order["status"], string>> = {
  in_review: "Ready for review",
  landing: "Landing",
  completed: "Merged",
};

// cardProgress is what a board card says about where its order is, at
// `now`, compared with the other orders in history.
export function cardProgress(order: Order, history: History, now: number): CardProgress {
  const par = parFor(history, order.id);
  const round = latestDriveRound(order);
  const run = round === undefined ? undefined : driveRun(order, round);
  const live = order.stages.find((stage) => isLiveStageStatus(stage.status));

  if (live && live.kind !== "drive") {
    return stageProgress(live);
  }
  if (run?.live) {
    return driveProgress(order, run, { par, now });
  }
  if (order.status === "failed") {
    const failed = order.stages.findLast((stage) => stage.status === "failed");
    const reached = run?.spans.findLastIndex((span) => span !== null) ?? -1;
    return {
      indicator: "failed",
      label: "Failed",
      detail: reached === -1 ? undefined : `in ${DRIVE_PHASES[reached].label}`,
      note: failed?.note,
      phases: run ? phaseStates(run) : undefined,
    };
  }
  const finished = FINISHED_LABEL[order.status];
  if (!finished || !run || run.end === undefined) {
    if (finished) {
      return { indicator: "done", label: finished };
    }
    // A queued drive needs no naming: the phases say where it stands.
    const next = order.stages.find((stage) => stage.status === "pending");
    return {
      indicator: "queued",
      label: "Queued",
      detail: next && next.kind !== "drive" ? stageLabel(next) : undefined,
      phases: run ? phaseStates(run) : undefined,
    };
  }
  // The drive finished: the order is in review, landing or merged.
  const first = round === 0 ? run : driveRun(order, 0);
  return {
    indicator: "done",
    label: finished,
    phases: DRIVE_PHASES.map(() => "done"),
    percent: 100,
    elapsedMs: first?.end === undefined ? undefined : first.end - first.start,
    split: first ? runSplit(first, par, now) : undefined,
  };
}

// formatSpan is a length of time to the coarsest useful unit: "45s",
// "12m", "1h05m".
export function formatSpan(ms: number): string {
  const seconds = Math.round(Math.abs(ms) / 1000);
  if (seconds < 60) {
    return `${seconds}s`;
  }
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) {
    return `${minutes}m`;
  }
  return `${Math.floor(minutes / 60)}h${String(minutes % 60).padStart(2, "0")}m`;
}

// formatDelta is a split's delta, signed: "+4m" behind par, "−2m" ahead.
export function formatDelta(ms: number): string {
  return `${ms > 0 ? "+" : "−"}${formatSpan(ms)}`;
}
