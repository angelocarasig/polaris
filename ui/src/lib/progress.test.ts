import { describe, expect, it } from "vitest";
import { buildAgent, buildOrder, buildStage } from "~/test-utils";
import type { AgentView, Order } from "~/client";
import { cardProgress, driveHistory, formatDelta, formatSpan, parFor } from "./progress";

const BASE = Date.parse("2026-12-01T09:00:00Z");
const MIN = 60_000;

function at(minutes: number): string {
  return new Date(BASE + minutes * MIN).toISOString();
}

// The drive skill's role for each skill the tests run.
const ROLE: Record<string, string> = {
  gather: "gatherer",
  "review-design": "reviewer",
  tutor: "teacher",
  learn: "student",
  audit: "auditor",
  test: "tester",
  scribe: "scribe",
  chronicle: "chronicler",
};

// ended is an agent that ran from `from` to `to` minutes after BASE.
function ended(skill: string, from: number, to: number): AgentView {
  return buildAgent({
    skill,
    role: ROLE[skill],
    status: "done",
    requested_at: at(from),
    started_at: at(from),
    last_activity: at(to),
    attempts: [
      {
        attempt_id: `${skill}-${from}`,
        status: "done",
        started_at: at(from),
        completed_at: at(to),
      },
    ],
  });
}

function live(skill: string, from: number, status = "running"): AgentView {
  return buildAgent({
    skill,
    role: ROLE[skill],
    status,
    requested_at: at(from),
    started_at: at(from),
  });
}

// finishedOrder ran its whole first drive in `total` minutes, each phase
// taking an equal share.
function finishedOrder(id: string, total: number): Order {
  const step = total / 7;
  const skills = ["gather", "review-design", "tutor", "audit", "test", "scribe", "chronicle"];
  return buildOrder({
    id,
    status: "completed",
    stages: [
      buildStage({
        kind: "drive",
        status: "completed",
        started_at: at(0),
        completed_at: at(total),
      }),
    ],
    agents: skills.map((skill, i) => ended(skill, i * step, (i + 1) * step)),
  });
}

function driving(agents: AgentView[], overrides?: Partial<Order>): Order {
  return buildOrder({
    id: "ENG-1",
    status: "active",
    stages: [buildStage({ kind: "drive", status: "running", started_at: at(0) })],
    agents,
    ...overrides,
  });
}

// Two earlier orders: 70 and 140 minutes, so par is 15 minutes a phase.
const HISTORY = driveHistory([finishedOrder("OLD-1", 70), finishedOrder("OLD-2", 140)]);

describe("driveHistory and parFor", () => {
  it("averages the cumulative time to each phase's end over other orders", () => {
    const par = parFor(HISTORY, "ENG-1");
    expect(par.phases[0]).toEqual({ ms: 15 * MIN, samples: 2 });
    expect(par.phases[6]).toEqual({ ms: 105 * MIN, samples: 2 });
    expect(par.total).toEqual({ ms: 105 * MIN, samples: 2 });
    // An order is never compared with itself.
    expect(parFor(HISTORY, "OLD-1").total).toEqual({ ms: 140 * MIN, samples: 1 });
  });

  it("leaves out drives that have not finished", () => {
    expect(driveHistory([driving([ended("gather", 0, 5)])])).toEqual([]);
  });
});

describe("cardProgress", () => {
  it("shows the phase the live agents work on, with who works on it", () => {
    const order = driving([
      ended("gather", 0, 10),
      ended("review-design", 10, 25),
      live("tutor", 26),
      live("learn", 27),
    ]);
    const progress = cardProgress(order, HISTORY, BASE + 30 * MIN);

    expect(progress.indicator).toBe("spinner");
    expect(progress.label).toBe("Build");
    expect(progress.detail).toBe("teacher, student");
    expect(progress.phases).toEqual([
      "done",
      "done",
      "active",
      "upcoming",
      "upcoming",
      "upcoming",
      "upcoming",
    ]);
    // Two phases done, Build 4 of its 15 average minutes in.
    expect(progress.percent).toBe(Math.round(((2 + 4 / 15) / 7) * 100));
    expect(progress.elapsedMs).toBe(30 * MIN);
    // Design ended at 25m against a 30m par: 5m ahead.
    expect(progress.split).toMatchObject({ label: "Design", deltaMs: -5 * MIN, live: false });
  });

  it("turns the split live and behind once the running phase passes par", () => {
    const order = driving([
      ended("gather", 0, 10),
      ended("review-design", 10, 25),
      live("tutor", 26),
    ]);
    const { split } = cardProgress(order, HISTORY, BASE + 52 * MIN);
    expect(split).toMatchObject({ label: "Build", deltaMs: 7 * MIN, live: true });
  });

  it("goes red when a live agent is blocked on the driver", () => {
    const order = driving([
      ended("gather", 0, 10),
      live("tutor", 11),
      live("learn", 12, "blocked"),
    ]);
    const progress = cardProgress(order, HISTORY, BASE + 20 * MIN);
    expect(progress.indicator).toBe("blocked");
    expect(progress.detail).toBe("student blocked");
    // Design was passed over, and Build is held by the blocked student.
    expect(progress.phases?.slice(0, 3)).toEqual(["done", "done", "blocked"]);
  });

  it("says the driver is judging between phases, and planning before any", () => {
    const judging = cardProgress(driving([ended("gather", 0, 10)]), HISTORY, BASE + 12 * MIN);
    expect(judging).toMatchObject({
      indicator: "spinner",
      label: "Gather",
      detail: "driver judging",
    });

    const planning = cardProgress(driving([]), HISTORY, BASE + MIN);
    expect(planning).toMatchObject({ indicator: "spinner", label: "Planning", percent: 0 });
  });

  it("counts a rework round's skipped steps as done and gives it no split", () => {
    const order = driving([ended("gather", 0, 10), live("tutor", 200)], {
      stages: [
        buildStage({
          kind: "drive",
          status: "completed",
          started_at: at(0),
          completed_at: at(100),
        }),
        buildStage({ kind: "drive", status: "running", review_round: 1, started_at: at(190) }),
      ],
    });
    const progress = cardProgress(order, HISTORY, BASE + 205 * MIN);
    expect(progress.phases?.slice(0, 3)).toEqual(["done", "done", "active"]);
    expect(progress.split).toBeUndefined();
  });

  it("times a finished drive against the average total", () => {
    const order = { ...finishedOrder("ENG-1", 91), status: "in_review" as const };
    const progress = cardProgress(order, HISTORY, BASE + 300 * MIN);
    expect(progress).toMatchObject({
      indicator: "done",
      label: "Ready for review",
      percent: 100,
      elapsedMs: 91 * MIN,
    });
    expect(progress.split).toMatchObject({ label: "Total", deltaMs: -14 * MIN });
  });

  it("names the phase a failed order stopped in", () => {
    const order = buildOrder({
      status: "failed",
      stages: [
        buildStage({ kind: "drive", status: "failed", started_at: at(0), note: "agent crashed" }),
      ],
      agents: [ended("gather", 0, 10), ended("audit", 40, 50)],
    });
    expect(cardProgress(order, HISTORY, BASE)).toMatchObject({
      indicator: "failed",
      label: "Failed",
      detail: "in Review",
      note: "agent crashed",
    });
  });

  it("reports a live land or resolve stage by what it does", () => {
    const landing = buildOrder({
      status: "landing",
      stages: [buildStage({ kind: "land", status: "running", task_key: "land" })],
    });
    expect(cardProgress(landing, HISTORY, BASE)).toMatchObject({
      indicator: "spinner",
      label: "Landing",
    });
    const parked = buildOrder({
      status: "active",
      stages: [buildStage({ kind: "resolve", status: "review", note: "conflict in a.go" })],
    });
    expect(cardProgress(parked, HISTORY, BASE)).toMatchObject({
      indicator: "blocked",
      label: "Resolving conflicts",
      detail: "needs you",
      note: "conflict in a.go",
    });
  });

  it("queues an order no stage has started", () => {
    const order = buildOrder({ status: "pending", stages: [buildStage({ kind: "drive" })] });
    expect(cardProgress(order, HISTORY, BASE)).toMatchObject({
      indicator: "queued",
      label: "Queued",
    });
  });
});

describe("formatSpan and formatDelta", () => {
  it("rounds to the coarsest useful unit", () => {
    expect(formatSpan(45_000)).toBe("45s");
    expect(formatSpan(12 * MIN)).toBe("12m");
    expect(formatSpan(65 * MIN)).toBe("1h05m");
    expect(formatDelta(4 * MIN)).toBe("+4m");
    expect(formatDelta(-2 * MIN)).toBe("−2m");
  });
});
