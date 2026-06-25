import type { IssueView, Order, OrderStatus, ProofView, Snapshot, Stage } from "~/client";
import { isLiveStageStatus } from "~/client/enums";

// The board's columns, in the order the tracker moves an issue through
// them. They match the Linear workflow states Polaris drives.
export const BOARD_COLUMNS = ["todo", "in_progress", "in_review", "merging", "done"] as const;
export type BoardColumn = (typeof BOARD_COLUMNS)[number];

export const BOARD_COLUMN_LABEL: Record<BoardColumn, string> = {
  todo: "Todo",
  in_progress: "In Progress",
  in_review: "In Review",
  merging: "Merging",
  done: "Done",
};

// How long a finished order stays in the Done column.
export const DONE_WINDOW_MS = 7 * 24 * 60 * 60 * 1000;

// Where each order status sits on the board. A failed order keeps its
// branch, PR and tracker issue (in progress in the tracker), and requeue
// resumes it, so it stays In Progress, badged failed. A cancelled order's
// issue is cancelled, which is not a board column.
const ORDER_COLUMN: Record<OrderStatus, BoardColumn | null> = {
  pending: "in_progress",
  active: "in_progress",
  failed: "in_progress",
  in_review: "in_review",
  landing: "merging",
  completed: "done",
  cancelled: null,
};

// An order the board shows: one delivered as a PR. Orders with no
// delivery (scheduling and other system work) have no issue to track.
export type BoardOrder = Order & { delivery: NonNullable<Order["delivery"]> };

export type BoardCard =
  | { type: "issue"; key: string; issue: IssueView }
  | { type: "order"; key: string; order: BoardOrder };

export type Board = Record<BoardColumn, BoardCard[]>;

// orderColumn places an order on the board, or nowhere: an order with no
// delivery, a cancelled one, and one that finished more than DONE_WINDOW_MS
// before `now` (or recorded no end) are left off.
export function orderColumn(order: Order, now: number): BoardColumn | null {
  if (!order.delivery) {
    return null;
  }
  const column = ORDER_COLUMN[order.status];
  if (column !== "done") {
    return column;
  }
  const completed = order.completed_at ? Date.parse(order.completed_at) : Number.NaN;
  if (!Number.isFinite(completed) || now - completed > DONE_WINDOW_MS) {
    return null;
  }
  return "done";
}

function isBoardOrder(order: Order): order is BoardOrder {
  return order.delivery !== undefined;
}

// buildBoard lays the snapshot out as the board: the backlog's issues
// with no order in Todo, then each delivered order in its status's
// column, in queue order. Done lists the most recent completion first.
export function buildBoard(snapshot: Snapshot, now: number): Board {
  const board: Board = { todo: [], in_progress: [], in_review: [], merging: [], done: [] };
  for (const issue of snapshot.backlog) {
    board.todo.push({ type: "issue", key: `issue:${issue.key}`, issue });
  }
  for (const order of snapshot.orders) {
    const column = orderColumn(order, now);
    if (column && isBoardOrder(order)) {
      board[column].push({ type: "order", key: `order:${order.id}`, order });
    }
  }
  board.done.sort((a, b) => completedAt(b) - completedAt(a));
  return board;
}

function completedAt(card: BoardCard): number {
  if (card.type !== "order" || !card.order.completed_at) {
    return 0;
  }
  return Date.parse(card.order.completed_at);
}

// currentStage is the stage a card reports: the one a session is working
// on, else the next to run, else the last one (a finished order's end).
export function currentStage(order: Order): Stage | undefined {
  return (
    order.stages.find((stage) => isLiveStageStatus(stage.status)) ??
    order.stages.find((stage) => stage.status === "pending") ??
    order.stages.at(-1)
  );
}

// agentSessionId is the session a card opens when it has no review page:
// the current stage's, else the latest stage that ran one.
export function agentSessionId(order: Order): string | undefined {
  const current = currentStage(order)?.session_id;
  if (current) {
    return current;
  }
  return order.stages.findLast((stage) => stage.session_id)?.session_id;
}

// latestScreenshot is the newest current screenshot the order registered,
// for the card's thumbnail.
export function latestScreenshot(order: BoardOrder): ProofView | undefined {
  return order.delivery.proof.findLast((item) => item.kind === "screenshot" && !item.superseded);
}

// isBlocked reports an issue the tracker holds back: blocked by other
// issues, or in the blocked state.
export function isBlocked(issue: IssueView): boolean {
  return issue.state === "blocked" || (issue.blocked_by?.length ?? 0) > 0;
}

// cardTitle is what a card is called: the issue's title, else the order's.
export function cardTitle(order: Order): string {
  return order.delivery?.issue?.title || order.title || order.id;
}

// cardKey is the issue key a card shows, else the order ID.
export function cardKey(order: Order): string {
  return order.delivery?.issue?.key ?? order.id;
}

// timeAgo says how long before `now` a moment was, to the coarsest unit:
// "just now", "12m ago", "5h ago", "3d ago".
export function timeAgo(at: string, now: number): string {
  const minutes = Math.floor((now - Date.parse(at)) / 60_000);
  if (!Number.isFinite(minutes) || minutes < 1) {
    return "just now";
  }
  if (minutes < 60) {
    return `${minutes}m ago`;
  }
  const hours = Math.floor(minutes / 60);
  if (hours < 24) {
    return `${hours}h ago`;
  }
  return `${Math.floor(hours / 24)}d ago`;
}

// PRIORITY_LABEL names the tracker priorities, which follow Linear:
// 1 is urgent and 4 is low; 0 means none.
const PRIORITY_LABEL: Record<number, string> = {
  1: "Urgent",
  2: "High",
  3: "Medium",
  4: "Low",
};

export function priorityLabel(priority: number | undefined): string | null {
  if (!priority) {
    return null;
  }
  return PRIORITY_LABEL[priority] ?? `P${priority}`;
}
