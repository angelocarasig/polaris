import type { ReactNode } from "react";
import type { ControlCommand, Order } from "~/client";
import { currentStage } from "~/lib/board";
import { DRIVER, DRIVER_ENDED, driverSessionId } from "~/lib/cockpit";
import { stageName } from "~/lib/stages";
import { AgentFeed } from "../AgentFeed";

interface Target {
  sessionId: string | undefined;
  steer?: (prompt: string) => ControlCommand;
  stop?: ControlCommand;
  placeholder?: string;
}

// target is how the feed reaches the selected agent: the driver is a cook
// session the loop steers by session ID; an order's agent goes through the
// loop's agent commands, which also reopen a finished one, as its input
// says.
function target(order: Order, selected: string): Target {
  if (selected === DRIVER) {
    return { sessionId: driverSessionId(order) };
  }
  const agent = order.agents.find((a) => a.id === selected);
  return {
    sessionId: agent?.session_id,
    steer: (prompt) => ({ action: "agent-steer", order_id: order.id, agent_id: selected, prompt }),
    stop: { action: "agent-stop", order_id: order.id, agent_id: selected },
    placeholder: agent?.status === "done" ? `Send to reopen ${selected}` : undefined,
  };
}

// CockpitFeed is the issue page's feed: the driver's by default, or any of
// the order's agents', with the input steering whichever is shown. A done
// order's feed is read-only: its driver session has ended.
export function CockpitFeed({
  order,
  selected,
  onSelect,
  action,
}: {
  order: Order;
  // DRIVER or an agent ID.
  selected: string;
  onSelect: (agentId: string) => void;
  // Shown at the end of the header, such as a link to the full feed.
  action?: ReactNode;
}) {
  const { sessionId, steer, stop, placeholder } = target(order, selected);
  const stage = currentStage(order);
  const title =
    selected === DRIVER
      ? `Latest agent${stage ? ` · ${stageName(stage)}` : ""}`
      : `Feed: ${selected}`;
  return (
    <section className="issue-feed cockpit-feed" aria-label="Latest agent feed">
      <div className="issue-section-head">
        <span>{title}</span>
        <span className="cockpit-feed-tools">
          <label className="cockpit-select">
            <span className="cockpit-select-label">{order.done ? "Feed" : "Steer"}</span>
            <select
              aria-label="Steer target"
              value={selected}
              onChange={(event) => onSelect(event.target.value)}
            >
              <option value={DRIVER}>driver</option>
              {order.agents.map((agent) => (
                <option key={agent.id} value={agent.id}>
                  {agent.id} · {agent.role}
                </option>
              ))}
            </select>
          </label>
          {action}
        </span>
      </div>
      {sessionId ? (
        <div className="feed-container issue-feed-body">
          <AgentFeed
            key={sessionId}
            sessionId={sessionId}
            embedded
            steer={steer}
            stop={stop}
            placeholder={placeholder}
            readOnly={order.done ? DRIVER_ENDED : undefined}
          />
        </div>
      ) : (
        <p className="issue-empty">
          {selected === DRIVER
            ? "No agent has run on this issue yet."
            : `${selected} has not started; it has no feed yet.`}
        </p>
      )}
    </section>
  );
}
