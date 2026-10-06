import { describe, expect, it } from "vitest";
import { isNodeActive, snapshotToHierarchy } from "./tree-utils";
import type { StageNodeData, TreeNodeData } from "./tree-utils";
import { buildALE9Order, buildSnapshot, buildOrder, buildSession, buildStage } from "~/test-utils";

function must<T>(value: T | undefined, message: string): T {
  if (value === undefined) {
    throw new Error(message);
  }
  return value;
}

function stageNode(value: TreeNodeData | undefined, message: string): StageNodeData {
  const node = must(value, message);
  if (node.type !== "stage") {
    throw new Error(`${message}: got a ${node.type} node`);
  }
  return node;
}

describe("snapshotToHierarchy", () => {
  it("folds a stage a later stage re-ran into the one that re-ran it", () => {
    const tree = snapshotToHierarchy(buildSnapshot({ orders: [buildALE9Order()] }));
    const order = must(tree.children?.[0], "missing ALE-9");
    const names = (order.children ?? []).map((node) => node.name);
    expect(names).toEqual(["execute", "verify-ios", "test-proof", "docs", "quality", "reflect"]);
  });

  it("returns scheduler root with no children for empty snapshot", () => {
    const snapshot = buildSnapshot();
    const tree = snapshotToHierarchy(snapshot);

    expect(tree.name).toBe("Scheduler");
    expect(tree.type).toBe("scheduler");
    expect(tree.children).toEqual([]);
  });

  it("transforms snapshot with 2 orders into correct tree structure", () => {
    const session1 = buildSession({ id: "s1", model: "opus", total_cost_usd: 1.23 });
    const session2 = buildSession({ id: "s2", model: "sonnet", current_action: "Write tests" });
    const snapshot = buildSnapshot({
      orders: [
        buildOrder({
          id: "o1",
          title: "Fix auth",
          status: "active",
          stages: [
            buildStage({ task_key: "execute", status: "running", session_id: "s1" }),
            buildStage({ task_key: "quality", status: "pending" }),
          ],
        }),
        buildOrder({
          id: "o2",
          title: "Add logging",
          status: "active",
          stages: [buildStage({ task_key: "execute", status: "running", session_id: "s2" })],
        }),
      ],
      sessions: [session1, session2],
    });

    const tree = snapshotToHierarchy(snapshot);

    expect(tree.name).toBe("Scheduler");
    expect(tree.children).toHaveLength(2);

    const order1 = must(tree.children?.[0], "missing first order");
    expect(order1.name).toBe("Fix auth");
    expect(order1.type).toBe("order");
    expect(order1.status).toBe("active");
    expect(order1.children).toHaveLength(2);

    const stage1 = stageNode(order1.children?.[0], "missing first stage");
    expect(stage1.name).toBe("execute");
    expect(stage1.type).toBe("stage");
    expect(stage1.status).toBe("running");
    expect(stage1.cost).toBe(1.23);
    expect(stage1.model).toBe("opus");

    const stage2 = stageNode(order1.children?.[1], "missing second stage");
    expect(stage2.name).toBe("quality");
    expect(stage2.status).toBe("pending");
    expect(stage2.cost).toBeUndefined();

    const order2 = must(tree.children?.[1], "missing second order");
    expect(order2.name).toBe("Add logging");
    expect(order2.children).toHaveLength(1);
    expect(stageNode(order2.children?.[0], "missing order2 stage").currentAction).toBe(
      "Write tests",
    );
  });

  it("uses order id when title is missing", () => {
    const snapshot = buildSnapshot({
      orders: [buildOrder({ id: "o-abc", title: undefined })],
    });
    const tree = snapshotToHierarchy(snapshot);
    expect(must(tree.children?.[0], "missing fallback order").name).toBe("o-abc");
  });

  it("uses 'stage' as fallback name when task_key is missing", () => {
    const snapshot = buildSnapshot({
      orders: [
        buildOrder({
          stages: [buildStage({ task_key: undefined })],
        }),
      ],
    });
    const tree = snapshotToHierarchy(snapshot);
    expect(
      must(
        must(tree.children?.[0], "missing fallback stage order").children?.[0],
        "missing fallback stage",
      ).name,
    ).toBe("stage");
  });

  it("attaches session data to stages with session_id", () => {
    const session = buildSession({
      id: "sess-1",
      total_cost_usd: 5.67,
      model: "haiku",
      current_action: "Reading file",
    });
    const snapshot = buildSnapshot({
      orders: [
        buildOrder({
          stages: [buildStage({ session_id: "sess-1", status: "running" })],
        }),
      ],
      sessions: [session],
    });

    const stage = stageNode(
      must(snapshotToHierarchy(snapshot).children?.[0], "missing session order").children?.[0],
      "missing session stage",
    );
    expect(stage.cost).toBe(5.67);
    expect(stage.model).toBe("haiku");
    expect(stage.currentAction).toBe("Reading file");
    expect(stage.sessionId).toBe("sess-1");
  });

  it("keeps stage sessionId even when session details are missing", () => {
    const snapshot = buildSnapshot({
      orders: [
        buildOrder({
          stages: [buildStage({ session_id: "actor-42", status: "running" })],
        }),
      ],
      sessions: [],
    });

    const stage = stageNode(
      must(snapshotToHierarchy(snapshot).children?.[0], "missing actor order").children?.[0],
      "missing actor stage",
    );
    expect(stage.sessionId).toBe("actor-42");
  });
});

describe("isNodeActive", () => {
  it("highlights every live stage status, including dispatching and parked", () => {
    const stages = (
      [
        "pending",
        "dispatching",
        "running",
        "review",
        "completed",
        "failed",
        "skipped",
        "cancelled",
      ] as const
    ).map((status) => isNodeActive({ type: "stage", name: "s", status }));
    expect(stages).toEqual([false, true, true, true, false, false, false, false]);
  });

  it("highlights orders being worked on or landed, and a running loop", () => {
    const orders = (
      ["pending", "active", "in_review", "landing", "completed", "failed", "cancelled"] as const
    ).map((status) => isNodeActive({ type: "order", name: "o", status }));
    expect(orders).toEqual([false, true, false, true, false, false, false]);
    expect(isNodeActive({ type: "scheduler", name: "S", status: "running" })).toBe(true);
    expect(isNodeActive({ type: "scheduler", name: "S", status: "paused" })).toBe(false);
  });
});
