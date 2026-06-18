import type { DeliveryView, Order, Snapshot } from "~/client";

// An order waiting on the reviewer: every stage finished, its PR is up, and
// the tracker decides what happens next.
export type ReviewOrder = Order & { status: "in_review"; delivery: DeliveryView };

export function isReviewOrder(order: Order): order is ReviewOrder {
  return order.status === "in_review" && order.delivery !== undefined;
}

// reviewOrders lists the orders in review, in snapshot (queue) order.
export function reviewOrders(snapshot: Snapshot): ReviewOrder[] {
  return snapshot.orders.filter(isReviewOrder);
}

// reviewOrderForSession finds the order in review that one of the session's
// stages belongs to.
export function reviewOrderForSession(
  snapshot: Snapshot,
  sessionId: string,
): ReviewOrder | undefined {
  return reviewOrders(snapshot).find((order) =>
    order.stages.some((stage) => stage.session_id === sessionId),
  );
}
