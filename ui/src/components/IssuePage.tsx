import { Link, useParams } from "@tanstack/react-router";
import { ArrowRight } from "lucide-react";
import { useSuspenseSnapshot } from "~/client";
import type { IssueView } from "~/client";
import {
  BOARD_COLUMN_LABEL,
  agentSessionId,
  currentStage,
  isBlocked,
  priorityLabel,
} from "~/lib/board";
import type { BoardColumn, BoardOrder } from "~/lib/board";
import { findIssue } from "~/lib/issues";
import { isReviewOrder } from "~/lib/reviews";
import { stageName } from "~/lib/stages";
import { AgentFeed } from "./AgentFeed";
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

function LatestFeed({ order }: { order: BoardOrder }) {
  const sessionId = agentSessionId(order);
  const stage = currentStage(order);
  return (
    <section className="issue-feed" aria-label="Latest agent feed">
      <div className="issue-section-head">
        <span>Latest agent{stage ? ` · ${stageName(stage)}` : ""}</span>
        {sessionId && (
          <Link to="/actor/$id" params={{ id: sessionId }} className="issue-section-link">
            Open feed
            <ArrowRight size={12} strokeWidth={2} aria-hidden="true" />
          </Link>
        )}
      </div>
      {sessionId ? (
        <div className="feed-container issue-feed-body">
          <AgentFeed key={sessionId} sessionId={sessionId} embedded />
        </div>
      ) : (
        <p className="issue-empty">No agent has run on this issue yet.</p>
      )}
    </section>
  );
}

function OrderBody({ order, now }: { order: BoardOrder; now: number }) {
  return (
    <div className="issue-body">
      <LatestFeed order={order} />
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

// IssuePage is one issue: the header, and for an issue with an order its
// workpad, the latest agent's feed and a way into the review.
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
          <OrderBody order={card.order} now={now} />
        </>
      )}
    </main>
  );
}
