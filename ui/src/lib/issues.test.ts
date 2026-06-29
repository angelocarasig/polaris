import { describe, expect, it } from "vitest";
import { buildDelivery, buildOrder, buildSnapshot } from "~/test-utils";
import { findIssue, issueGroups, systemOrders } from "./issues";

const NOW = Date.parse("2026-11-29T09:00:00Z");

describe("findIssue", () => {
  it("prefers the issue the board shows over a cancelled order with its key", () => {
    const snapshot = buildSnapshot({
      backlog: [{ key: "ENG-1", title: "Try again", state: "todo" }],
      orders: [
        buildOrder({
          id: "o-1",
          status: "cancelled",
          delivery: buildDelivery({ issue: { key: "ENG-1", title: "First try", state: "todo" } }),
        }),
      ],
    });
    const found = findIssue(snapshot, "ENG-1", NOW);
    expect(found?.column).toBe("todo");
    expect(found?.card.type).toBe("issue");
  });

  it("falls back to the latest delivered order the board leaves off", () => {
    const snapshot = buildSnapshot({
      orders: [
        buildOrder({ id: "o-1", status: "cancelled", delivery: buildDelivery() }),
        buildOrder({ id: "o-1b", title: "System", status: "active" }),
      ],
    });
    const found = findIssue(snapshot, "o-1", NOW);
    expect(found?.column).toBeNull();
    expect(found?.card.type === "order" && found.card.order.id).toBe("o-1");
    // Orders with no delivery have no issue page.
    expect(findIssue(snapshot, "o-1b", NOW)).toBeUndefined();
  });
});

describe("issueGroups and systemOrders", () => {
  it("splits delivered orders onto the board and the rest into system work", () => {
    const snapshot = buildSnapshot({
      orders: [
        buildOrder({ id: "a", status: "in_review", delivery: buildDelivery() }),
        buildOrder({ id: "b", status: "active", delivery: buildDelivery() }),
        buildOrder({ id: "schedule", status: "active" }),
      ],
    });
    expect(issueGroups(snapshot, NOW).map((g) => g.column)).toEqual(["in_progress", "in_review"]);
    expect(systemOrders(snapshot).map((o) => o.id)).toEqual(["schedule"]);
  });
});
