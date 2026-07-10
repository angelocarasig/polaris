import type { DeliveryView, Order, Snapshot } from "~/client";

// An order waiting on the reviewer: every stage finished, its PR is up, and
// the tracker decides what happens next.
export type ReviewOrder = Order & { status: "in_review"; delivery: DeliveryView };

export function isReviewOrder(order: Order): order is ReviewOrder {
  return order.status === "in_review" && order.delivery !== undefined;
}

// MERGED_UNTESTED_HEAD is the last_land_error of an order whose PR merged at
// a head other than the one Polaris proved. The merge stands, so it is a
// warning, not a land failure.
export const MERGED_UNTESTED_HEAD = "merged_untested_head";

export function mergedUntestedHead(delivery: DeliveryView): boolean {
  return delivery.last_land_error === MERGED_UNTESTED_HEAD;
}

export const REVIEW_TABS = ["conversation", "files"] as const;
export type ReviewTab = (typeof REVIEW_TABS)[number];

// ReviewSearch is the review page's URL state: which order is open, and
// which of its tabs. Both are optional, so a plain link to /reviews opens
// the first order's conversation.
export interface ReviewSearch {
  order?: string;
  tab?: ReviewTab;
}

function isReviewTab(value: unknown): value is ReviewTab {
  return REVIEW_TABS.some((tab) => tab === value);
}

// validateReviewSearch reads ?order=<id>&tab=conversation|files, dropping
// values it does not recognise.
export function validateReviewSearch(search: Record<string, unknown>): ReviewSearch {
  // The router parses search values as JSON, so an all-digit ID arrives as
  // a number.
  const order = typeof search.order === "number" ? String(search.order) : search.order;
  return {
    order: typeof order === "string" && order !== "" ? order : undefined,
    tab: isReviewTab(search.tab) ? search.tab : undefined,
  };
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
