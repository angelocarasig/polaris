import { isLiveStageStatus } from "~/client/enums";
import { shownStages } from "~/lib/stages";
import type { Snapshot, Session, Order, LoopState, OrderStatus, StageStatus } from "~/client";

interface TreeNodeBase {
  name: string;
  children?: TreeNodeData[];
}

export interface SchedulerNodeData extends TreeNodeBase {
  type: "scheduler";
  status: LoopState;
}

export interface OrderNodeData extends TreeNodeBase {
  type: "order";
  status: OrderStatus;
}

export interface StageNodeData extends TreeNodeBase {
  type: "stage";
  status: StageStatus;
  cost?: number;
  model?: string;
  currentAction?: string;
  sessionId?: string;
}

// Each node carries the status of its own kind: the loop's state for the
// scheduler, an order status, or a stage status.
export type TreeNodeData = SchedulerNodeData | OrderNodeData | StageNodeData;

// isNodeActive marks the nodes where work is happening now: a running
// loop, an order being worked on or landed, and a stage holding a session.
export function isNodeActive(data: TreeNodeData): boolean {
  if (data.type === "scheduler") {
    return data.status === "running";
  }
  if (data.type === "order") {
    return data.status === "active" || data.status === "landing";
  }
  return isLiveStageStatus(data.status);
}

export function snapshotToHierarchy(snapshot: Snapshot): TreeNodeData {
  return {
    name: "Scheduler",
    type: "scheduler",
    status: snapshot.loop_state,
    children: snapshot.orders.map((order) => orderToNode(order, snapshot.sessions)),
  };
}

function orderToNode(order: Order, sessions: Session[]): OrderNodeData {
  return {
    name: order.title || order.id,
    type: "order",
    status: order.status,
    children: shownStages(order.stages).map(({ stage }): StageNodeData => {
      const session = stage.session_id
        ? sessions.find((s) => s.id === stage.session_id)
        : undefined;
      return {
        name: stage.task_key || "stage",
        type: "stage",
        status: stage.status,
        cost: session?.total_cost_usd,
        model: session?.model,
        currentAction: session?.current_action,
        sessionId: stage.session_id,
      };
    }),
  };
}
