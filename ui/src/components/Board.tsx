import { Link } from "@tanstack/react-router";
import { useSuspenseSnapshot } from "~/client";
import type { IssueView, StageKind, StageStatus } from "~/client";
import {
  BOARD_COLUMNS,
  BOARD_COLUMN_LABEL,
  agentSessionId,
  buildBoard,
  cardKey,
  cardTitle,
  currentStage,
  isBlocked,
  latestScreenshot,
  priorityLabel,
  timeAgo,
} from "~/lib/board";
import type { BoardCard, BoardColumn, BoardOrder } from "~/lib/board";
import { isReviewOrder, mergedUntestedHead } from "~/lib/reviews";
import { stageName } from "~/lib/stages";
import { NewIssueButton } from "./NewIssueDialog";
import { ReviewActions } from "./ReviewHeader";

const STAGE_STATUS: Record<StageStatus, { label: string; tone: string }> = {
  pending: { label: "Up next", tone: "pending" },
  dispatching: { label: "Starting", tone: "live" },
  running: { label: "Running", tone: "live" },
  review: { label: "Parked", tone: "parked" },
  completed: { label: "Done", tone: "done" },
  failed: { label: "Failed", tone: "failed" },
  skipped: { label: "Skipped", tone: "muted" },
  cancelled: { label: "Cancelled", tone: "muted" },
};

const KIND_LABEL: Record<StageKind, string> = {
  work: "Work",
  proof: "Proof",
  revise: "Revise",
  land: "Land",
  resolve: "Resolve",
};

const COLUMN_EMPTY: Record<BoardColumn, string> = {
  todo: "No issues waiting",
  in_progress: "Nothing in progress",
  in_review: "Nothing to review",
  merging: "Nothing landing",
  done: "Nothing finished this week",
};

function Labels({ issue }: { issue: IssueView }) {
  const priority = priorityLabel(issue.priority);
  const labels = issue.labels ?? [];
  if (!priority && labels.length === 0) {
    return null;
  }
  return (
    <ul className="board-card-labels" aria-label="Labels">
      {priority && <li className="board-label board-label-priority">{priority}</li>}
      {labels.map((label) => (
        <li key={label} className="board-label">
          {label}
        </li>
      ))}
    </ul>
  );
}

function BlockedBadge({ issue }: { issue: IssueView }) {
  const by = issue.blocked_by ?? [];
  return (
    <span
      className="board-badge board-badge-blocked board-card-raised"
      title={by.length > 0 ? `Blocked by ${by.join(", ")}` : "Blocked in the tracker"}
    >
      Blocked
    </span>
  );
}

// CardTitle is the card's main link, stretched over the whole card: the
// issue's page.
function CardTitle({ issueKey, title }: { issueKey: string; title: string }) {
  return (
    <Link to="/issues/$key" params={{ key: issueKey }} className="board-card-link">
      {title}
    </Link>
  );
}

function IssueCard({ issue }: { issue: IssueView }) {
  return (
    <article
      className="board-card board-card-issue board-card-linked"
      aria-label={`${issue.key} ${issue.title}`}
    >
      <div className="board-card-top">
        {issue.url ? (
          <a
            className="board-card-key board-card-raised"
            href={issue.url}
            target="_blank"
            rel="noreferrer"
          >
            {issue.key}
          </a>
        ) : (
          <span className="board-card-key">{issue.key}</span>
        )}
        {isBlocked(issue) && <BlockedBadge issue={issue} />}
      </div>
      <h3 className="board-card-title">
        <CardTitle issueKey={issue.key} title={issue.title} />
      </h3>
      <Labels issue={issue} />
    </article>
  );
}

// CardLinks are an order card's shortcuts past its issue page: the review
// while the order is in review, and the current agent's feed.
function CardLinks({ order }: { order: BoardOrder }) {
  const sessionId = agentSessionId(order);
  const review = isReviewOrder(order);
  if (!review && !sessionId) {
    return null;
  }
  return (
    <span className="board-card-links board-card-raised">
      {review && (
        <Link to="/reviews" search={{ order: order.id }} className="board-card-shortcut">
          Review
        </Link>
      )}
      {sessionId && (
        <Link to="/actor/$id" params={{ id: sessionId }} className="board-card-shortcut">
          Feed
        </Link>
      )}
    </span>
  );
}

function StageLine({ order }: { order: BoardOrder }) {
  const stage = currentStage(order);
  if (!stage) {
    return null;
  }
  const status = STAGE_STATUS[stage.status];
  const kind = stage.kind ?? "work";
  return (
    <div className={`board-card-stage board-card-stage-${status.tone}`}>
      <span className={`board-dot board-dot-${status.tone}`} aria-hidden="true" />
      <span className="board-card-stage-name" title={stageName(stage)}>
        {stageName(stage)}
      </span>
      {kind !== "work" && <span className="board-card-kind">{KIND_LABEL[kind]}</span>}
      <span className="board-card-stage-status">{status.label}</span>
    </div>
  );
}

function OrderCard({ order, now }: { order: BoardOrder; now: number }) {
  const { delivery } = order;
  const { issue, pr } = delivery;
  const shot = latestScreenshot(order);
  const reviewOrder = isReviewOrder(order) ? order : null;

  return (
    <article
      className={`board-card board-card-linked ${order.status === "failed" ? "board-card-failed" : ""}`}
      aria-label={`${cardKey(order)} ${cardTitle(order)}`}
    >
      <div className="board-card-top">
        {issue?.url ? (
          <a
            className="board-card-key board-card-raised"
            href={issue.url}
            target="_blank"
            rel="noreferrer"
          >
            {cardKey(order)}
          </a>
        ) : (
          <span className="board-card-key">{cardKey(order)}</span>
        )}
        {order.status === "failed" && (
          <span className="board-badge board-badge-failed">Failed</span>
        )}
        {issue && isBlocked(issue) && <BlockedBadge issue={issue} />}
        {pr && (
          <a
            className="board-card-pr board-card-raised"
            href={pr.url}
            target="_blank"
            rel="noreferrer"
            title={pr.draft ? "Draft PR" : "PR ready for review"}
          >
            #{pr.number}
            {pr.draft && <span className="board-card-pr-draft">draft</span>}
          </a>
        )}
      </div>

      <h3 className="board-card-title">
        <CardTitle issueKey={cardKey(order)} title={cardTitle(order)} />
      </h3>

      {shot && (
        <img
          className="board-card-thumb"
          src={shot.url}
          alt={shot.title}
          loading="lazy"
          decoding="async"
        />
      )}

      <StageLine order={order} />

      <div className="board-card-meta">
        {delivery.review_round > 0 && <span>Round {delivery.review_round}</span>}
        {order.completed_at && order.status === "completed" && (
          <span>{timeAgo(order.completed_at, now)}</span>
        )}
        {mergedUntestedHead(delivery) ? (
          <span
            className="board-card-meta-warning"
            title="The PR merged at a commit other than the one Polaris proved"
          >
            Unproven head
          </span>
        ) : (
          // A completed order merged: an earlier land failure no longer applies.
          delivery.last_land_error &&
          order.status !== "completed" && <span className="board-card-meta-error">Land failed</span>
        )}
        <CardLinks order={order} />
      </div>

      {reviewOrder && (
        <div className="board-card-actions board-card-raised">
          <ReviewActions order={reviewOrder} actions={["approve", "rework"]} compact />
        </div>
      )}
    </article>
  );
}

function Card({ card, now }: { card: BoardCard; now: number }) {
  if (card.type === "issue") {
    return <IssueCard issue={card.issue} />;
  }
  return <OrderCard order={card.order} now={now} />;
}

// Board shows the tracker's workflow as columns, one card per issue. The
// tracker owns where an issue sits, so nothing moves by dragging; review
// actions on a card go to the tracker, and the card moves when the poller
// sees the change.
export function Board() {
  const { data: snapshot } = useSuspenseSnapshot();
  const now = Date.parse(snapshot.updated_at);
  const board = buildBoard(snapshot, now);
  const total = BOARD_COLUMNS.reduce((sum, column) => sum + board[column].length, 0);

  return (
    <main className="board" aria-labelledby="board-title">
      <header className="board-header">
        <h1 id="board-title" className="board-title">
          Board
        </h1>
        <span className="board-summary">
          {total} {total === 1 ? "issue" : "issues"}
        </span>
        <div className="board-header-actions">
          <NewIssueButton />
        </div>
      </header>
      <div className="board-columns">
        {BOARD_COLUMNS.map((column) => {
          const cards = board[column];
          const headingId = `board-column-${column}`;
          return (
            <section
              key={column}
              className={`board-column board-column-${column}`}
              aria-labelledby={headingId}
            >
              <h2 id={headingId} className="board-column-head">
                <span className="board-column-dot" aria-hidden="true" />
                {BOARD_COLUMN_LABEL[column]}
                <span className="board-column-count">{cards.length}</span>
              </h2>
              {cards.length === 0 ? (
                <p className="board-column-empty">{COLUMN_EMPTY[column]}</p>
              ) : (
                <ol className="board-column-list">
                  {cards.map((card) => (
                    <li key={card.key}>
                      <Card card={card} now={now} />
                    </li>
                  ))}
                </ol>
              )}
            </section>
          );
        })}
      </div>
    </main>
  );
}
