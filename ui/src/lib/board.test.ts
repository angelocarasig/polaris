import { describe, expect, it } from "vitest";
import {
  agentSessionId,
  buildBoard,
  currentStage,
  latestScreenshot,
  orderColumn,
  priorityLabel,
  timeAgo,
  DONE_WINDOW_MS,
} from "./board";
import type { BoardOrder } from "./board";
import type { OrderStatus } from "~/client";
import { ORDER_STATUSES } from "~/client/enums";
import { buildDelivery, buildOrder, buildProofItem, buildSnapshot, buildStage } from "~/test-utils";

const NOW = Date.parse("2026-11-29T09:00:00Z");
const HOUR = 60 * 60 * 1000;

function iso(ms: number): string {
  return new Date(ms).toISOString();
}

function deliveryOrder(overrides: Parameters<typeof buildOrder>[0] = {}): BoardOrder {
  const order = buildOrder({ delivery: buildDelivery(), ...overrides });
  if (!order.delivery) {
    throw new Error("order has no delivery");
  }
  return { ...order, delivery: order.delivery };
}

describe("orderColumn", () => {
  it("places each order status in its column", () => {
    const want: Record<OrderStatus, string | null> = {
      pending: "in_progress",
      active: "in_progress",
      failed: "in_progress",
      in_review: "in_review",
      landing: "merging",
      completed: "done",
      cancelled: null,
    };
    for (const status of ORDER_STATUSES) {
      const order = deliveryOrder({ status, completed_at: iso(NOW - HOUR) });
      expect([status, orderColumn(order, NOW)]).toEqual([status, want[status]]);
    }
  });

  it("keeps a completed order in Done for seven days", () => {
    const at = (ms: number) =>
      orderColumn(deliveryOrder({ status: "completed", completed_at: iso(ms) }), NOW);
    expect(at(NOW - DONE_WINDOW_MS + HOUR)).toBe("done");
    expect(at(NOW - DONE_WINDOW_MS - HOUR)).toBeNull();
    expect(orderColumn(deliveryOrder({ status: "completed" }), NOW)).toBeNull();
  });

  it("leaves orders with no delivery off the board", () => {
    expect(orderColumn(buildOrder({ status: "active" }), NOW)).toBeNull();
  });
});

describe("buildBoard", () => {
  it("puts backlog issues in Todo and orders in their columns, newest Done first", () => {
    const snapshot = buildSnapshot({
      backlog: [
        { key: "ENG-1", title: "First", state: "todo" },
        { key: "ENG-2", title: "Second", state: "todo" },
      ],
      orders: [
        deliveryOrder({ id: "a", status: "active" }),
        buildOrder({ id: "schedule", status: "active" }),
        deliveryOrder({ id: "r", status: "in_review" }),
        deliveryOrder({ id: "l", status: "landing" }),
        deliveryOrder({ id: "old", status: "completed", completed_at: iso(NOW - 3 * HOUR) }),
        deliveryOrder({ id: "new", status: "completed", completed_at: iso(NOW - HOUR) }),
        deliveryOrder({ id: "x", status: "cancelled" }),
      ],
    });

    const board = buildBoard(snapshot, NOW);
    expect(board.todo.map((card) => card.key)).toEqual(["issue:ENG-1", "issue:ENG-2"]);
    expect(board.in_progress.map((card) => card.key)).toEqual(["order:a"]);
    expect(board.in_review.map((card) => card.key)).toEqual(["order:r"]);
    expect(board.merging.map((card) => card.key)).toEqual(["order:l"]);
    expect(board.done.map((card) => card.key)).toEqual(["order:new", "order:old"]);
  });
});

describe("currentStage and agentSessionId", () => {
  it("reports the live stage, else the next pending one, else the last", () => {
    const live = buildOrder({
      stages: [
        buildStage({ task_key: "execute", status: "completed", session_id: "s1" }),
        buildStage({ task_key: "verify", status: "dispatching", session_id: "s2" }),
        buildStage({ task_key: "docs", status: "pending" }),
      ],
    });
    expect(currentStage(live)?.task_key).toBe("verify");
    expect(agentSessionId(live)).toBe("s2");

    const between = buildOrder({
      stages: [
        buildStage({ task_key: "execute", status: "completed", session_id: "s1" }),
        buildStage({ task_key: "docs", status: "pending" }),
      ],
    });
    expect(currentStage(between)?.task_key).toBe("docs");
    expect(agentSessionId(between)).toBe("s1");

    const finished = buildOrder({
      stages: [
        buildStage({ task_key: "execute", status: "completed" }),
        buildStage({ task_key: "land", status: "completed", kind: "land" }),
      ],
    });
    expect(currentStage(finished)?.task_key).toBe("land");
    expect(agentSessionId(finished)).toBeUndefined();
  });
});

describe("latestScreenshot", () => {
  it("picks the newest screenshot that is not superseded", () => {
    const order = deliveryOrder({
      delivery: buildDelivery({
        proof: [
          buildProofItem({ id: "a", kind: "screenshot" }),
          buildProofItem({ id: "b", kind: "screenshot" }),
          buildProofItem({ id: "c", kind: "screenshot", superseded: true }),
          buildProofItem({ id: "v", kind: "video" }),
        ],
      }),
    });
    expect(latestScreenshot(order)?.id).toBe("b");
  });
});

describe("labels", () => {
  it("names priorities and relative times", () => {
    expect([0, 1, 2, 3, 4, 7, undefined].map((priority) => priorityLabel(priority))).toEqual([
      null,
      "Urgent",
      "High",
      "Medium",
      "Low",
      "P7",
      null,
    ]);
    expect(timeAgo(iso(NOW - 30_000), NOW)).toBe("just now");
    expect(timeAgo(iso(NOW - 12 * 60_000), NOW)).toBe("12m ago");
    expect(timeAgo(iso(NOW - 5 * HOUR), NOW)).toBe("5h ago");
    expect(timeAgo(iso(NOW - 50 * HOUR), NOW)).toBe("2d ago");
  });
});
