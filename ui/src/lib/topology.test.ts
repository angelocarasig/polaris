import { describe, expect, it } from "vitest";
import {
  STEPS,
  agentStep,
  buildLane,
  laneGroups,
  orderCost,
  reach,
  stationState,
  stepPath,
} from "./topology";
import { buildAgent, buildDelivery, buildOrder, buildSnapshot, buildStage } from "~/test-utils";
import type { AgentView } from "~/client";

// at is a minute of the morning the fixtures run in.
function at(minute: number): string {
  return new Date(Date.UTC(2026, 11, 2, 9, minute)).toISOString();
}

// agent is a finished agent named as "<id> <role>/<skill>" whose visits
// began at the given minutes.
function agent(who: string, visits: number[], overrides?: Partial<AgentView>): AgentView {
  const [id, kind] = who.split(" ");
  const [role, skill] = kind.split("/");
  return buildAgent({
    id,
    role,
    skill,
    status: "done",
    visits: visits.map((minute) => at(minute)),
    ...overrides,
  });
}

// A ticket that went through review once and went back to build: the
// teacher was reopened after the auditor and the code reviewer.
const reworked = [
  agent("gatherer-1 gatherer/gather", [0]),
  agent("reviewer-1 reviewer/review-design", [5]),
  agent("teacher-1 teacher/tutor", [10, 40]),
  agent("student-1 student/learn", [12, 41], { spawned_by: "teacher-1" }),
  agent("auditor-1 auditor/audit", [30]),
  agent("reviewer-2 reviewer/review-code", [30]),
];

describe("agentStep", () => {
  it("maps each role to its pipeline step", () => {
    const cases: [string, string, string][] = [
      ["gatherer", "gather", "Gather"],
      ["reviewer", "review-design", "Design"],
      ["teacher", "tutor", "Build"],
      ["student", "learn", "Build"],
      ["auditor", "audit", "Review"],
      ["reviewer", "review-code", "Review"],
      ["pilot", "pilot", "Verify"],
      ["tester", "test", "Verify"],
      ["profiler", "profile", "Verify"],
      ["scribe", "scribe", "Docs"],
      ["chronicler", "chronicle", "Reflect"],
    ];
    for (const [role, skill, step] of cases) {
      const index = agentStep({ role, skill });
      expect(index === undefined ? undefined : STEPS[index], role).toBe(step);
    }
  });

  it("leaves a role outside the pipeline out", () => {
    expect(agentStep({ role: "janitor", skill: "sweep" })).toBeUndefined();
  });
});

describe("stepPath", () => {
  it("orders the visits by time and finds a return from Review to Build", () => {
    const { path, visits, rework } = stepPath(reworked);
    expect(path.map((step) => STEPS[step])).toEqual([
      "Gather",
      "Design",
      "Build",
      "Review",
      "Build",
    ]);
    expect(visits).toEqual([1, 1, 2, 1, 0, 0, 0]);
    expect(rework).toEqual([{ from: 3, to: 2, times: 1 }]);
  });

  it("counts every return, and parallel agents of one step as one visit", () => {
    const { visits, rework } = stepPath([
      agent("teacher-1 teacher/tutor", [0, 20, 40]),
      agent("auditor-1 auditor/audit", [10, 30]),
      agent("reviewer-2 reviewer/review-code", [10, 30]),
      agent("pilot-1 pilot/pilot", [50, 70]),
      agent("tester-1 tester/test", [50]),
      agent("profiler-1 profiler/profile", [51]),
      agent("teacher-2 teacher/tutor", [60]),
    ]);
    expect(visits).toEqual([0, 0, 4, 2, 2, 0, 0]);
    expect(rework).toEqual([
      { from: 3, to: 2, times: 2 },
      { from: 4, to: 2, times: 1 },
    ]);
  });

  it("gives an order with no agents an empty path", () => {
    expect(stepPath([])).toEqual({ path: [], visits: [0, 0, 0, 0, 0, 0, 0], rework: [] });
  });
});

describe("buildLane", () => {
  it("opens the current step with its live agents", () => {
    const order = buildOrder({
      id: "ALE-5",
      status: "active",
      stages: [buildStage({ kind: "drive", status: "running", session_id: "s-driver" })],
      agents: [
        ...reworked.slice(0, 2),
        agent("teacher-1 teacher/tutor", [10, 40], {
          status: "running",
          session_id: "s-teacher",
          model: "claude-opus-5-5",
        }),
        agent("student-1 student/learn", [12, 41], { status: "queued" }),
        ...reworked.slice(4),
      ],
      delivery: buildDelivery({ issue: { key: "ALE-5", title: "Bookmark note", state: "" } }),
    });
    const lane = buildLane(order, {});
    expect(lane.current).toBe(2);
    expect(lane.agents).toEqual([
      {
        id: "teacher-1",
        role: "teacher",
        model: "claude-opus-5-5",
        step: 2,
        dot: "running",
        sessionId: "s-teacher",
      },
      expect.objectContaining({ id: "student-1", step: 2, dot: "waiting" }),
    ]);
    expect(lane.driver).toEqual({ dot: "running", sessionId: "s-driver" });
    expect(lane.link).toEqual({ to: "issue", key: "ALE-5" });
    expect(STEPS.map((_, i) => stationState(lane, i))).toEqual([
      "done",
      "done",
      "current",
      "revisited",
      "todo",
      "todo",
      "todo",
    ]);
    expect(reach(lane)).toBe(2);
  });

  it("stays at the last step visited while the driver runs with no agent live", () => {
    const order = buildOrder({
      status: "active",
      stages: [buildStage({ kind: "drive", status: "running" })],
      agents: reworked.slice(0, 2),
    });
    const lane = buildLane(order, {});
    expect(lane.current).toBe(1);
    expect(lane.agents).toEqual([]);
  });

  it("marks every visited station done once the order finished", () => {
    const order = buildOrder({ status: "completed", done: true, agents: reworked });
    const lane = buildLane(order, {});
    expect(lane.current).toBeUndefined();
    expect(STEPS.map((_, i) => stationState(lane, i))).toEqual([
      "done",
      "done",
      "done",
      "done",
      "todo",
      "todo",
      "todo",
    ]);
    expect(reach(lane)).toBe(3);
  });

  it("sums a finished order in one line", () => {
    const order = buildOrder({
      status: "completed",
      done: true,
      stages: [buildStage({ kind: "drive", status: "completed", session_id: "s-1" })],
      agents: [
        agent("teacher-1 teacher/tutor", [0], {
          session_id: "s-3",
          attempts: [
            { attempt_id: "a0", session_id: "s-2", status: "completed" },
            { attempt_id: "a1", session_id: "s-3", status: "completed" },
          ],
        }),
      ],
      delivery: buildDelivery({
        review_round: 7,
        pr: { number: 4, url: "https://github.com/o/r/pull/4", draft: false },
      }),
    });
    const lane = buildLane(order, { "s-1": 40, "s-2": 20, "s-3": 1.69, other: 99 });
    expect(lane.summary).toBe("merged · 7 review rounds · $61.69");
  });

  it("lists resolve and land stages beside the line", () => {
    const order = buildOrder({
      status: "landing",
      stages: [
        buildStage({ kind: "drive", status: "completed" }),
        buildStage({ kind: "resolve", task_key: "resolve", status: "completed" }),
        buildStage({ kind: "land", task_key: "land", status: "running", session_id: "s-land" }),
      ],
    });
    const lane = buildLane(order, {});
    expect(lane.group).toBe("running");
    expect(lane.stages.map(({ name, dot, live }) => ({ name, dot, live }))).toEqual([
      { name: "resolve", dot: "done", live: false },
      { name: "land", dot: "running", live: true },
    ]);
    expect(lane.current).toBeUndefined();
  });
});

describe("orderCost", () => {
  it("counts each of the order's sessions once", () => {
    const order = buildOrder({
      stages: [
        buildStage({
          session_id: "s-1",
          earlier_attempts: [{ attempt_id: "e", session_id: "s-0", status: "failed" }],
        }),
      ],
      driver: { session_id: "s-1", status: "running", open: false },
      agents: [
        buildAgent({
          session_id: "s-2",
          attempts: [{ attempt_id: "a", session_id: "s-2", status: "running" }],
        }),
      ],
    });
    expect(orderCost(order, { "s-0": 1, "s-1": 2, "s-2": 4, "s-9": 8 })).toBe(7);
  });
});

describe("laneGroups", () => {
  it("groups lanes by status in order, leaves out empty groups and the scheduler", () => {
    const snapshot = buildSnapshot({
      orders: [
        buildOrder({
          id: "schedule",
          stages: [buildStage({ task_key: "schedule", status: "running" })],
        }),
        buildOrder({ id: "ALE-7", status: "pending" }),
        buildOrder({ id: "ALE-1", status: "completed", done: true, completed_at: at(10) }),
        buildOrder({ id: "ALE-5", status: "active" }),
        buildOrder({ id: "ALE-4", status: "completed", done: true, completed_at: at(50) }),
        buildOrder({ id: "ALE-9", status: "failed" }),
      ],
    });
    expect(
      laneGroups(snapshot).map(({ group, lanes }) => [group, lanes.map((lane) => lane.orderId)]),
    ).toEqual([
      ["running", ["ALE-5"]],
      ["waiting", ["ALE-7"]],
      ["done", ["ALE-4", "ALE-1", "ALE-9"]],
    ]);
  });

  it("puts an order in review in its own group", () => {
    const snapshot = buildSnapshot({ orders: [buildOrder({ id: "ALE-3", status: "in_review" })] });
    expect(laneGroups(snapshot).map(({ group }) => group)).toEqual(["review"]);
  });
});
