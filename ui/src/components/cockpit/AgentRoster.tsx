import { useState } from "react";
import { useSendControl } from "~/client";
import type { HandoverFile, Order, Session } from "~/client";
import { useNow } from "~/lib/clock";
import {
  DRIVER,
  DRIVER_ENDED,
  agentFile,
  agoLabel,
  driverStatus,
  isLiveAgent,
  rosterTone,
  rosterTree,
} from "~/lib/cockpit";
import type { RosterNode } from "~/lib/cockpit";
import { TickingText } from "../TickingText";

interface RosterProps {
  order: Order;
  sessions: Session[];
  // The agent whose feed the page shows; DRIVER for the driver.
  selected: string;
  onSelect: (agentId: string) => void;
  onOpenFile: (file: HandoverFile) => void;
}

// rowClass names a roster row's status tint, and marks the one whose feed
// the page shows.
function rowClass(status: string, selected: boolean, driver = false): string {
  return [
    "roster-row",
    driver ? "roster-row-driver" : "",
    `roster-tone-${rosterTone(status)}`,
    selected ? "roster-row-selected" : "",
  ]
    .filter(Boolean)
    .join(" ");
}

// Ago is how long ago an agent last acted, kept current by the shared
// clock; only it re-renders as time passes.
function Ago({ iso }: { iso: string | undefined }) {
  return <TickingText className="roster-ago" text={agoLabel(iso, useNow())} />;
}

function Criteria({ criteria }: { criteria: string[] }) {
  const [open, setOpen] = useState(false);
  if (criteria.length === 0) {
    return null;
  }
  return (
    <div className="roster-criteria">
      <button
        type="button"
        className="roster-chip roster-chip-toggle"
        aria-expanded={open}
        onClick={() => setOpen((was) => !was)}
      >
        {criteria.length} {criteria.length === 1 ? "criterion" : "criteria"}
      </button>
      {open ? (
        <ol className="roster-criteria-list">
          {criteria.map((criterion, i) => (
            // A brief may repeat a criterion; its place in the list keeps
            // each key unique.
            // oxlint-disable-next-line react/no-array-index-key -- the list is the brief's, in order, and never reorders
            <li key={`${i}:${criterion}`}>{criterion}</li>
          ))}
        </ol>
      ) : null}
    </div>
  );
}

function AgentRow({ node, props }: { node: RosterNode; props: RosterProps }) {
  const { agent, children } = node;
  const { order, sessions, selected, onSelect, onOpenFile } = props;
  const { mutate: send, isPending } = useSendControl();
  const action = agent.session_id
    ? sessions.find((session) => session.id === agent.session_id)?.current_action
    : undefined;
  const brief = agentFile(order, agent.id, "brief");
  const report = agentFile(order, agent.id, "report");
  const model = agent.effort ? `${agent.model} · ${agent.effort}` : agent.model;

  return (
    <li aria-label={agent.id} className={rowClass(agent.status, selected === agent.id)}>
      <div className="roster-card">
        <div className="roster-head">
          <span className="roster-dot" aria-hidden="true" />
          <span className="roster-id">{agent.id}</span>
          <span className="roster-role">{agent.role}</span>
          <span className="roster-status">{agent.status}</span>
        </div>
        <div className="roster-meta">
          <span>{model}</span>
          <Ago iso={agent.last_activity} />
        </div>
        {action ? <p className="roster-action">{action}</p> : null}
        {agent.goal ? <p className="roster-goal">{agent.goal}</p> : null}
        <div className="roster-tags">
          <Criteria criteria={agent.criteria} />
          {agent.resumes > 0 ? (
            <span
              className="roster-chip"
              title="Sessions started again after one ended without a report"
            >
              resumed {agent.resumes}×
            </span>
          ) : null}
        </div>
        <div className="roster-actions">
          <button
            type="button"
            className="roster-btn"
            aria-label={`Feed of ${agent.id}`}
            aria-pressed={selected === agent.id}
            onClick={() => onSelect(agent.id)}
          >
            Feed
          </button>
          {brief ? (
            <button
              type="button"
              className="roster-btn"
              aria-label={`Brief of ${agent.id}`}
              onClick={() => onOpenFile(brief)}
            >
              Brief
            </button>
          ) : null}
          {report ? (
            <button
              type="button"
              className="roster-btn"
              aria-label={`Report of ${agent.id}`}
              onClick={() => onOpenFile(report)}
            >
              Report
            </button>
          ) : null}
          {isLiveAgent(agent) && !order.done ? (
            <button
              type="button"
              className="roster-btn roster-btn-stop"
              aria-label={`Stop ${agent.id}`}
              disabled={isPending}
              onClick={() => send({ action: "agent-stop", order_id: order.id, agent_id: agent.id })}
            >
              Stop
            </button>
          ) : null}
        </div>
      </div>
      {children.length > 0 ? (
        <ul className="roster-children">
          {children.map((child) => (
            <AgentRow key={child.agent.id} node={child} props={props} />
          ))}
        </ul>
      ) : null}
    </li>
  );
}

function DriverRow({
  order,
  selected,
  onSelect,
}: Pick<RosterProps, "order" | "selected" | "onSelect">) {
  const status = driverStatus(order);
  return (
    <li aria-label={DRIVER} className={rowClass(status, selected === DRIVER, true)}>
      <div className="roster-card">
        <div className="roster-head">
          <span className="roster-dot" aria-hidden="true" />
          <span className="roster-id">driver</span>
          <span className="roster-status">{status}</span>
        </div>
        {order.done ? <p className="roster-action">{DRIVER_ENDED}</p> : null}
        <div className="roster-actions">
          <button
            type="button"
            className="roster-btn"
            aria-label="Feed of driver"
            aria-pressed={selected === DRIVER}
            onClick={() => onSelect(DRIVER)}
          >
            Feed
          </button>
        </div>
      </div>
    </li>
  );
}

// AgentRoster is the order's driver and agents, live: each agent nested
// under the agent that spawned it, with its status, model, what it is doing
// now, its criteria and resumes, and ways into its feed, brief and report.
export function AgentRoster(props: RosterProps) {
  const { order, selected, onSelect } = props;
  const tree = rosterTree(order.agents);
  const live = order.agents.filter(isLiveAgent).length;
  return (
    <section className="cockpit-card roster" aria-label="Agents">
      <header className="cockpit-card-head">
        <span>Agents</span>
        <span className="cockpit-card-count">
          {live} live · {order.agents.length} total
        </span>
      </header>
      <ul className="roster-list">
        <DriverRow order={order} selected={selected} onSelect={onSelect} />
        {tree.map((node) => (
          <AgentRow key={node.agent.id} node={node} props={props} />
        ))}
      </ul>
    </section>
  );
}
