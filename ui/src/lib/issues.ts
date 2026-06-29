import type { Order, Snapshot } from "~/client";
import { BOARD_COLUMNS, buildBoard, cardKey } from "./board";
import type { BoardCard, BoardColumn, BoardOrder } from "./board";

// issueKey is the key an issue page is reached by: the tracker key of a
// backlog issue, else the order's card key.
export function issueKey(card: BoardCard): string {
  return card.type === "issue" ? card.issue.key : cardKey(card.order);
}

export interface IssueGroup {
  column: BoardColumn;
  cards: BoardCard[];
}

// issueGroups lists the board's issues by column, in board order, leaving
// out empty columns. The sidebar shows the board this way.
export function issueGroups(snapshot: Snapshot, now: number): IssueGroup[] {
  const board = buildBoard(snapshot, now);
  return BOARD_COLUMNS.map((column) => ({ column, cards: board[column] })).filter(
    (group) => group.cards.length > 0,
  );
}

// systemOrders lists the orders with no delivery: scheduling, meditation
// and other work that has no tracker issue, in queue order.
export function systemOrders(snapshot: Snapshot): Order[] {
  return snapshot.orders.filter((order) => order.delivery === undefined);
}

export interface FoundIssue {
  card: BoardCard;
  // The column the issue sits in, or null for an order the board leaves
  // off (cancelled, or done more than a week ago).
  column: BoardColumn | null;
}

// findIssue resolves an issue page's key. The issue the board shows wins;
// otherwise the latest delivered order with that key, so a cancelled or
// long-finished issue still has a page.
export function findIssue(snapshot: Snapshot, key: string, now: number): FoundIssue | undefined {
  const board = buildBoard(snapshot, now);
  for (const column of BOARD_COLUMNS) {
    const card = board[column].find((c) => issueKey(c) === key);
    if (card) {
      return { card, column };
    }
  }
  const order = snapshot.orders.findLast(
    (o): o is BoardOrder => o.delivery !== undefined && cardKey(o) === key,
  );
  if (!order) {
    return undefined;
  }
  return { card: { type: "order", key: `order:${order.id}`, order }, column: null };
}
