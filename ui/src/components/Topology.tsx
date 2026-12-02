import { useLayoutEffect, useRef, useState } from "react";
import { Link } from "@tanstack/react-router";
import { formatCost, useSuspenseSnapshot } from "~/client";
import {
  LANE_GROUPS,
  LANE_GROUP_LABEL,
  STEPS,
  laneGroups,
  loopDot,
  reach,
  shortModel,
  stationState,
} from "~/lib/topology";
import type { Dot, Lane, LaneAgent, LaneGroup, LaneGroupView } from "~/lib/topology";

// The lanes' geometry, in pixels. Stations sit a fixed distance apart, so
// the screen grows down as tickets come, never across: about 1180px wide.
const STATION_GAP = 104;
const RAIL_PAD = 28;
const RAIL_WIDTH = RAIL_PAD * 2 + STATION_GAP * (STEPS.length - 1);
const RAIL_Y = 20;
// A rail with rework arcs is taller, to draw them under the line.
const RAIL_HEIGHT = 40;
const RAIL_HEIGHT_REWORK = 52;
const AGENT_WIDTH = 168;
const AGENT_GAP = 8;
// The driver's column, left of the rail; --topo-driver in polaris.css.
const LANE_DRIVER_WIDTH = 96;

function stationX(step: number): number {
  return RAIL_PAD + step * STATION_GAP;
}

function Dot({ dot, label }: { dot: Dot; label?: string }) {
  return <span className={`topo-dot topo-dot-${dot}`} role="img" aria-label={label ?? dot} />;
}

// Rail draws a lane's transit line: its seven stations coloured up to where
// the driver is, a count over each visited more than once, and an arc back
// for every return to an earlier step.
function Rail({ lane }: { lane: Lane }) {
  const end = reach(lane);
  const waiting = lane.group === "waiting";
  const height = lane.steps.rework.length > 0 ? RAIL_HEIGHT_REWORK : RAIL_HEIGHT;
  return (
    <svg
      className="topo-rail"
      width={RAIL_WIDTH}
      height={height}
      viewBox={`0 0 ${RAIL_WIDTH} ${height}`}
      role="img"
      aria-label={railLabel(lane)}
    >
      {STEPS.slice(1).map((step, i) => (
        <line
          key={step}
          className={`topo-rail-segment ${!waiting && i + 1 <= end ? "reached" : ""}`}
          x1={stationX(i)}
          x2={stationX(i + 1)}
          y1={RAIL_Y}
          y2={RAIL_Y}
        />
      ))}
      {lane.steps.rework.map(({ from, to, times }) => {
        const x1 = stationX(from);
        const x2 = stationX(to);
        const depth = Math.min(height - RAIL_Y - 4, 12 + (from - to) * 4);
        return (
          <path
            key={`${from}-${to}`}
            className="topo-rework"
            data-rework={`${STEPS[from]}->${STEPS[to]}`}
            d={`M${x1},${RAIL_Y + 6} C${x1},${RAIL_Y + depth} ${x2},${RAIL_Y + depth} ${x2},${RAIL_Y + 6}`}
          >
            <title>{`${STEPS[from]} back to ${STEPS[to]}${times > 1 ? ` ×${times}` : ""}`}</title>
          </path>
        );
      })}
      {STEPS.map((step, i) => {
        const state = waiting ? "todo" : stationState(lane, i);
        const visits = lane.steps.visits[i];
        return (
          <g key={step} className={`topo-station ${state}`} data-step={step} data-state={state}>
            <circle cx={stationX(i)} cy={RAIL_Y} r={state === "current" ? 8 : 6} />
            {visits > 1 && (
              <text
                className="topo-count"
                x={stationX(i)}
                y={RAIL_Y - 12}
                textAnchor="middle"
                data-count={step}
              >
                ×{visits}
              </text>
            )}
          </g>
        );
      })}
    </svg>
  );
}

function railLabel(lane: Lane): string {
  if (lane.group === "waiting") {
    return "Not started";
  }
  const parts = [lane.current === undefined ? "No step running" : `At ${STEPS[lane.current]}`];
  for (const { from, to, times } of lane.steps.rework) {
    parts.push(`${STEPS[from]} back to ${STEPS[to]}${times > 1 ? ` ${times} times` : ""}`);
  }
  return parts.join("; ");
}

// placeAgents lays the live agents out under their stations, side by side
// when parallel, kept inside the lane and clear of each other.
function placeAgents(agents: LaneAgent[]): { left: number; agents: LaneAgent[] }[] {
  const bySteps = new Map<number, LaneAgent[]>();
  for (const agent of agents) {
    bySteps.set(agent.step, [...(bySteps.get(agent.step) ?? []), agent]);
  }
  const placed: { left: number; agents: LaneAgent[] }[] = [];
  let right = Number.NEGATIVE_INFINITY;
  for (const step of [...bySteps.keys()].toSorted((a, b) => a - b)) {
    const list = bySteps.get(step) ?? [];
    const width = list.length * AGENT_WIDTH + (list.length - 1) * AGENT_GAP;
    const centred = stationX(step) - width / 2;
    const left = Math.max(centred, right + AGENT_GAP, -LANE_DRIVER_WIDTH);
    placed.push({ left, agents: list });
    right = left + width;
  }
  return placed;
}

function AgentBox({ agent }: { agent: LaneAgent }) {
  const body = (
    <>
      <span className="topo-agent-head">
        <Dot dot={agent.dot} />
        <span className="topo-agent-name">{agent.id}</span>
      </span>
      <span className="topo-agent-meta">
        {agent.role} · {shortModel(agent.model)}
      </span>
    </>
  );
  const className = `topo-agent topo-agent-${agent.dot}`;
  if (!agent.sessionId) {
    return (
      <span className={className} style={{ width: AGENT_WIDTH }}>
        {body}
      </span>
    );
  }
  return (
    <Link
      to="/actor/$id"
      params={{ id: agent.sessionId }}
      className={className}
      style={{ width: AGENT_WIDTH }}
      aria-label={`${agent.id} feed`}
    >
      {body}
    </Link>
  );
}

function LaneTitle({ lane }: { lane: Lane }) {
  const text = (
    <>
      <span className="topo-key">{lane.key}</span>
      <span className="topo-title">{lane.title}</span>
    </>
  );
  if (lane.link?.to === "issue") {
    return (
      <Link to="/issues/$key" params={{ key: lane.link.key }} className="topo-lane-link">
        {text}
      </Link>
    );
  }
  if (lane.link?.to === "feed") {
    return (
      <Link to="/actor/$id" params={{ id: lane.link.sessionId }} className="topo-lane-link">
        {text}
      </Link>
    );
  }
  return <span className="topo-lane-link">{text}</span>;
}

// laneMeta is what a lane says beside its title: the cost so far, its
// review round, that it waits for a slot, or how it ended.
function laneMeta(lane: Lane): string {
  const meta: Record<LaneGroup, string> = {
    running: `${formatCost(lane.cost)} so far`,
    review: `round ${lane.reviewRound} · ${formatCost(lane.cost)}`,
    waiting: "waiting for a driver slot",
    done: lane.summary,
  };
  return meta[lane.group];
}

function driverLabel(lane: Lane): string {
  return lane.group === "waiting" ? "no driver yet" : "driver";
}

function LaneRow({ lane }: { lane: Lane }) {
  const groups = placeAgents(lane.agents);
  return (
    <li className={`topo-lane topo-lane-${lane.group}`} data-lane={lane.key}>
      <div className="topo-lane-head">
        <LaneTitle lane={lane} />
        <span className="topo-lane-meta">{laneMeta(lane)}</span>
      </div>
      <div className="topo-lane-body">
        <span className="topo-driver" style={{ width: LANE_DRIVER_WIDTH }}>
          <span
            className="topo-anchor"
            data-edge-anchor={lane.orderId}
            data-edge-group={lane.group}
          >
            <Dot dot={lane.driver.dot} label={`driver ${lane.driver.dot}`} />
          </span>
          {driverLabel(lane)}
        </span>
        <div className="topo-track" style={{ width: RAIL_WIDTH }}>
          <Rail lane={lane} />
          {groups.length > 0 && (
            <div className="topo-agents" style={{ width: RAIL_WIDTH }}>
              {groups.map(({ left, agents }) => (
                <div key={agents[0].step} className="topo-agent-group" style={{ left }}>
                  {agents.map((agent) => (
                    <AgentBox key={agent.id} agent={agent} />
                  ))}
                </div>
              ))}
            </div>
          )}
        </div>
        {lane.stages.length > 0 && (
          <ul className="topo-stages" aria-label="Other stages">
            {lane.stages.map((stage) => (
              <li key={stage.key}>
                {stage.sessionId ? (
                  <Link
                    to="/actor/$id"
                    params={{ id: stage.sessionId }}
                    className="topo-stage"
                    aria-label={`${stage.name} feed`}
                  >
                    <Dot dot={stage.dot} />
                    {stage.name}
                  </Link>
                ) : (
                  <span className="topo-stage">
                    <Dot dot={stage.dot} />
                    {stage.name}
                  </span>
                )}
              </li>
            ))}
          </ul>
        )}
      </div>
    </li>
  );
}

// FoldedLane is a finished ticket in one line.
function FoldedLane({ lane }: { lane: Lane }) {
  return (
    <li className="topo-lane topo-lane-folded" data-lane={lane.key}>
      <span className="topo-anchor" data-edge-anchor={lane.orderId} data-edge-group={lane.group}>
        <Dot dot={lane.driver.dot} label={`driver ${lane.driver.dot}`} />
      </span>
      <LaneTitle lane={lane} />
      <span className="topo-lane-meta">{lane.summary}</span>
    </li>
  );
}

function Group({
  view,
  folded,
  onToggle,
}: {
  view: LaneGroupView;
  folded: boolean;
  onToggle?: () => void;
}) {
  const label = LANE_GROUP_LABEL[view.group];
  return (
    <section className="topo-group" aria-label={label}>
      <h2 className="topo-group-head">
        <span>{label}</span>
        <span className="topo-group-count">{view.lanes.length}</span>
        {onToggle && (
          <button type="button" className="topo-fold" aria-expanded={!folded} onClick={onToggle}>
            {folded ? "Show lanes" : "Fold"}
          </button>
        )}
      </h2>
      <ul className="topo-lanes">
        {view.lanes.map((lane) =>
          folded ? (
            <FoldedLane key={lane.orderId} lane={lane} />
          ) : (
            <LaneRow key={lane.orderId} lane={lane} />
          ),
        )}
      </ul>
    </section>
  );
}

interface Edge {
  key: string;
  group: LaneGroup;
  d: string;
}

// useSchedulerEdges measures where the scheduler box and each lane's driver
// sit inside `board` and draws a curve from one to the other.
function useSchedulerEdges(
  board: React.RefObject<HTMLDivElement | null>,
  scheduler: React.RefObject<HTMLAnchorElement | null>,
  layoutKey: string,
): Edge[] {
  const [edges, setEdges] = useState<Edge[]>([]);
  useLayoutEffect(() => {
    const root = board.current;
    const from = scheduler.current;
    if (!root || !from) {
      return;
    }
    const measure = () => {
      const base = root.getBoundingClientRect();
      const start = from.getBoundingClientRect();
      const x1 = start.right - base.left;
      const y1 = start.top + start.height / 2 - base.top;
      const next: Edge[] = [];
      for (const anchor of root.querySelectorAll<HTMLElement>("[data-edge-anchor]")) {
        // The edge meets the lane's left side, level with its driver.
        const rect = anchor.getBoundingClientRect();
        const lane = anchor.closest(".topo-lane")?.getBoundingClientRect() ?? rect;
        const x2 = lane.left - base.left;
        const y2 = rect.top + rect.height / 2 - base.top;
        const mx = x1 + (x2 - x1) / 2;
        next.push({
          key: anchor.dataset.edgeAnchor ?? "",
          group: laneGroupOf(anchor.dataset.edgeGroup),
          d: `M${x1},${y1} C${mx},${y1} ${mx},${y2} ${x2},${y2}`,
        });
      }
      setEdges(next);
    };
    measure();
    if (typeof ResizeObserver === "undefined") {
      return;
    }
    const observer = new ResizeObserver(measure);
    observer.observe(root);
    return () => observer.disconnect();
  }, [board, scheduler, layoutKey]);
  return edges;
}

function laneGroupOf(value: string | undefined): LaneGroup {
  return LANE_GROUPS.find((group) => group === value) ?? "waiting";
}

export function Topology() {
  const { data: snapshot } = useSuspenseSnapshot();
  const [doneOpen, setDoneOpen] = useState(false);
  const board = useRef<HTMLDivElement>(null);
  const scheduler = useRef<HTMLAnchorElement>(null);
  const groups = laneGroups(snapshot);
  const layoutKey = `${snapshot.updated_at}:${doneOpen}`;
  const edges = useSchedulerEdges(board, scheduler, layoutKey);
  const drivers = groups.find((view) => view.group === "running")?.lanes.length ?? 0;

  return (
    <div className="topology canvas-grid">
      <div className="topology-scroll">
        <div className="topology-board" ref={board}>
          <svg className="topo-edges" aria-hidden="true">
            {edges.map((edge) => (
              <path key={edge.key} className={`topo-edge topo-edge-${edge.group}`} d={edge.d} />
            ))}
          </svg>
          <div className="topo-steps" aria-hidden="true">
            <div className="topo-steps-row" style={{ width: RAIL_WIDTH }}>
              {STEPS.map((step, i) => (
                <span key={step} style={{ left: stationX(i) }}>
                  {step}
                </span>
              ))}
            </div>
          </div>
          <div className="topo-columns">
            <div className="topo-scheduler-column">
              <Link to="/feed" className="topo-scheduler" ref={scheduler}>
                <span className="topo-agent-head">
                  <Dot
                    dot={loopDot(snapshot.loop_state)}
                    label={`scheduler ${snapshot.loop_state}`}
                  />
                  <span className="topo-agent-name">Scheduler</span>
                </span>
                <span className="topo-agent-meta">
                  {drivers} of {snapshot.max_concurrency} drivers
                </span>
              </Link>
            </div>
            <div className="topo-groups">
              {groups.length === 0 && <p className="topo-empty">No tickets yet.</p>}
              {groups.map((view) =>
                view.group === "done" ? (
                  <Group
                    key={view.group}
                    view={view}
                    folded={!doneOpen}
                    onToggle={() => setDoneOpen((open) => !open)}
                  />
                ) : (
                  <Group key={view.group} view={view} folded={false} />
                ),
              )}
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}
