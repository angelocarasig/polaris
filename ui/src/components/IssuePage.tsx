import { useRef, useState } from "react";
import { Link, useParams } from "@tanstack/react-router";
import { ArrowRight } from "lucide-react";
import { useSuspenseSnapshot } from "~/client";
import type { HandoverFile, IssueView, Session, SimulatorsView } from "~/client";
import { BOARD_COLUMN_LABEL, isBlocked, priorityLabel } from "~/lib/board";
import type { BoardColumn, BoardOrder } from "~/lib/board";
import { DRIVER, driverSessionId } from "~/lib/cockpit";
import { findIssue } from "~/lib/issues";
import { isReviewOrder } from "~/lib/reviews";
import { AgentRoster } from "./cockpit/AgentRoster";
import { CockpitFeed } from "./cockpit/CockpitFeed";
import { HandoverPanel } from "./cockpit/HandoverPanel";
import type { HandoverView } from "./cockpit/HandoverPanel";
import { LiveDiff } from "./cockpit/LiveDiff";
import { LiveGallery } from "./cockpit/LiveGallery";
import { SimulatorQueue } from "./cockpit/SimulatorQueue";
import { ReviewHeader } from "./ReviewHeader";
import { Workpad } from "./Workpad";

function Crumbs({ issueKey, column }: { issueKey: string; column: BoardColumn | null }) {
  return (
    <nav className="issue-crumbs" aria-label="Breadcrumb">
      <Link to="/board" className="issue-crumb-link">
        Board
      </Link>
      {column && (
        <>
          <span className="issue-crumb-sep" aria-hidden="true">
            /
          </span>
          <span>{BOARD_COLUMN_LABEL[column]}</span>
        </>
      )}
      <span className="issue-crumb-sep" aria-hidden="true">
        /
      </span>
      <span className="issue-crumb-current" aria-current="page">
        {issueKey}
      </span>
    </nav>
  );
}

// BacklogHeader heads the page of an issue with no order yet.
function BacklogHeader({ issue }: { issue: IssueView }) {
  const priority = priorityLabel(issue.priority);
  const by = issue.blocked_by ?? [];
  return (
    <header className="review-header">
      <div className="review-header-main">
        <div className="review-header-kicker">
          {issue.url ? (
            <a className="review-header-key" href={issue.url} target="_blank" rel="noreferrer">
              {issue.key}
            </a>
          ) : (
            <span className="review-header-key">{issue.key}</span>
          )}
          <span className="review-pill review-pill-neutral">
            {issue.state.replaceAll("_", " ")}
          </span>
          {isBlocked(issue) && (
            <span className="review-pill review-pill-yellow">
              {by.length > 0 ? `Blocked by ${by.join(", ")}` : "Blocked"}
            </span>
          )}
        </div>
        <h1 className="review-header-title">{issue.title}</h1>
        {(priority || (issue.labels?.length ?? 0) > 0) && (
          <ul className="board-card-labels" aria-label="Labels">
            {priority && <li className="board-label board-label-priority">{priority}</li>}
            {issue.labels?.map((label) => (
              <li key={label} className="board-label">
                {label}
              </li>
            ))}
          </ul>
        )}
      </div>
    </header>
  );
}

// feedSession is the session the feed shows for the selected agent.
function feedSession(order: BoardOrder, selected: string): string | undefined {
  return selected === DRIVER
    ? driverSessionId(order)
    : order.agents.find((agent) => agent.id === selected)?.session_id;
}

// OrderBody is the live issue page: the feed of the driver or a chosen
// agent with the live proof under it and the handover files, beside the
// roster, the simulators and the workpad.
function OrderBody({
  order,
  sessions,
  simulators,
  now,
}: {
  order: BoardOrder;
  sessions: Session[];
  simulators: SimulatorsView;
  now: number;
}) {
  const [selected, setSelected] = useState(DRIVER);
  const [view, setView] = useState<HandoverView>({ tab: "plan" });
  const handoverRef = useRef<HTMLDivElement>(null);
  const sessionId = feedSession(order, selected);
  const sharesSimulators = simulators.capacity > 0 || simulators.leases.length > 0;

  function openFile(file: HandoverFile) {
    setView({ tab: "agents", file: file.path });
    handoverRef.current?.scrollIntoView({ block: "start", behavior: "smooth" });
  }

  return (
    <div className="issue-body">
      <div className="cockpit-main">
        <CockpitFeed
          order={order}
          selected={selected}
          onSelect={setSelected}
          action={
            sessionId ? (
              <Link to="/actor/$id" params={{ id: sessionId }} className="issue-section-link">
                Open feed
                <ArrowRight size={12} strokeWidth={2} aria-hidden="true" />
              </Link>
            ) : null
          }
        />
        <LiveGallery order={order} />
        <div ref={handoverRef} className="cockpit-handover">
          <HandoverPanel
            order={order}
            view={view}
            onView={setView}
            diff={<LiveDiff order={order} />}
          />
        </div>
      </div>
      <aside className="issue-side" aria-label="Progress">
        {isReviewOrder(order) && (
          <Link
            to="/reviews"
            search={{ order: order.id }}
            className="review-action-btn review-action-primary issue-review-link"
          >
            Open review
            <ArrowRight size={14} strokeWidth={2} aria-hidden="true" />
          </Link>
        )}
        <AgentRoster
          order={order}
          sessions={sessions}
          selected={selected}
          onSelect={setSelected}
          onOpenFile={openFile}
          now={now}
        />
        {sharesSimulators ? <SimulatorQueue orderId={order.id} simulators={simulators} /> : null}
        {order.stages.length > 0 && (
          <>
            <div className="ctx-section-label">Workpad</div>
            <Workpad order={order} now={now} />
          </>
        )}
      </aside>
    </div>
  );
}

// IssuePage is one issue: the header, and for an issue with an order the
// live page OrderBody lays out and a way into the review.
export function IssuePage() {
  const { key } = useParams({ from: "/issues/$key" });
  const { data: snapshot } = useSuspenseSnapshot();
  const now = Date.parse(snapshot.updated_at);
  const found = findIssue(snapshot, key, now);

  if (!found) {
    return (
      <main className="issue-page">
        <Crumbs issueKey={key} column={null} />
        <div className="issue-missing">
          <p>Issue {key} not found. It may have left the tracker backlog.</p>
          <Link to="/board" className="issue-section-link">
            Back to the board
          </Link>
        </div>
      </main>
    );
  }

  const { card, column } = found;
  return (
    <main className="issue-page">
      <Crumbs issueKey={key} column={column} />
      {card.type === "issue" ? (
        <>
          <BacklogHeader issue={card.issue} />
          <p className="issue-empty">
            No order yet. The scheduler picks this issue up when it next reads the backlog.
          </p>
        </>
      ) : (
        <>
          {/* Keyed so a sent review action's waiting state stays with its order. */}
          <ReviewHeader key={card.order.id} order={card.order} />
          {/* Keyed so the feed's target and the open file reset per issue. */}
          <OrderBody
            key={card.order.id}
            order={card.order}
            sessions={snapshot.sessions}
            simulators={snapshot.simulators}
            now={now}
          />
        </>
      )}
    </main>
  );
}
