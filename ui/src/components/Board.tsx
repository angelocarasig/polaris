import { Link } from "@tanstack/react-router";
import { formatCost, useSuspenseSnapshot } from "~/client";
import type { IssueView } from "~/client";
import {
  BOARD_COLUMNS,
  BOARD_COLUMN_LABEL,
  agentSessionId,
  buildBoard,
  cardKey,
  cardTitle,
  isBlocked,
  latestScreenshot,
  priorityLabel,
  timeAgo,
} from "~/lib/board";
import type { BoardCard, BoardColumn, BoardOrder } from "~/lib/board";
import { useNow } from "~/lib/clock";
import { DRIVE_PHASES, cardProgress, driveHistory, formatDelta, formatSpan } from "~/lib/progress";
import type { History, Indicator, PhaseState, Split } from "~/lib/progress";
import { isReviewOrder, mergedUntestedHead } from "~/lib/reviews";
import { orderCost } from "~/lib/topology";
import { NewIssueButton } from "./NewIssueDialog";
import { ReviewActions } from "./ReviewHeader";
import { TickingText } from "./TickingText";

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

const INDICATOR_LABEL: Record<Indicator, string> = {
  spinner: "Running",
  blocked: "Blocked",
  failed: "Failed",
  queued: "Queued",
  done: "Done",
};

function StatusIcon({ indicator }: { indicator: Indicator }) {
  const label = INDICATOR_LABEL[indicator];
  if (indicator === "done") {
    return (
      <svg
        className="board-status board-status-done"
        viewBox="0 0 12 12"
        role="img"
        aria-label={label}
      >
        <path d="M2.5 6.25 5 8.5l4.5-5" />
      </svg>
    );
  }
  return (
    <span className={`board-status board-status-${indicator}`} role="img" aria-label={label} />
  );
}

const PHASE_STATE_LABEL: Record<PhaseState, string> = {
  done: "done",
  active: "running",
  blocked: "blocked",
  upcoming: "to come",
};

// PhaseBar is the drive pipeline, one segment a phase.
function PhaseBar({ phases }: { phases: PhaseState[] }) {
  return (
    <ol className="board-phases" aria-hidden="true">
      {phases.map((state, index) => {
        const phase = DRIVE_PHASES[index];
        return (
          <li
            key={phase.id}
            className={`board-phase board-phase-${state}`}
            title={`${phase.label}: ${PHASE_STATE_LABEL[state]}`}
          />
        );
      })}
    </ol>
  );
}

// SplitChip compares the run with other orders' average at the same
// point, as a speedrun split: green ahead of par, red behind.
function SplitChip({ split }: { split: Split }) {
  const ahead = split.deltaMs < 0;
  const runs = `${split.samples} ${split.samples === 1 ? "order" : "orders"}`;
  const title = split.live
    ? `${split.label} still running, ${formatSpan(split.deltaMs)} past the average of ${runs}`
    : `${split.label} reached in ${formatSpan(split.actualMs)}, average ${formatSpan(split.parMs)} over ${runs}`;
  return (
    <span
      className={`board-split board-split-${ahead ? "ahead" : "behind"} ${split.live ? "board-split-live" : ""} board-card-raised`}
      title={title}
    >
      <span aria-hidden="true">{ahead ? "▼" : "▲"}</span>
      <span className="sr-only">{ahead ? "Ahead of average by" : "Behind average by"}</span>
      {formatDelta(split.deltaMs)}
    </span>
  );
}

// Progress says where the order is: a status icon, the drive phase or
// stage and who works on it, then the pipeline, how far along it is and
// how that compares with other orders. Live times move with the clock.
function Progress({ order, history }: { order: BoardOrder; history: History }) {
  const now = useNow();
  const progress = cardProgress(order, history, now);
  const live = progress.indicator === "spinner" || progress.indicator === "blocked";
  return (
    <div className={`board-progress board-progress-${progress.indicator}`}>
      <div className="board-progress-head">
        <StatusIcon indicator={progress.indicator} />
        <span className="board-progress-label" title={progress.note || undefined}>
          {progress.label}
        </span>
        {progress.detail && <span className="board-progress-detail">{progress.detail}</span>}
        {progress.elapsedMs !== undefined &&
          (live ? (
            <TickingText className="board-progress-time" text={formatSpan(progress.elapsedMs)} />
          ) : (
            <span className="board-progress-time">{formatSpan(progress.elapsedMs)}</span>
          ))}
      </div>
      {progress.phases && (
        <div className="board-progress-track">
          <PhaseBar phases={progress.phases} />
          {progress.percent !== undefined && (
            <span
              className="board-progress-percent"
              role="progressbar"
              aria-label="Pipeline progress"
              aria-valuemin={0}
              aria-valuemax={100}
              aria-valuenow={progress.percent}
            >
              {progress.percent}%
            </span>
          )}
          {progress.split && <SplitChip split={progress.split} />}
        </div>
      )}
    </div>
  );
}

function OrderCard({
  order,
  history,
  now,
  cost,
}: {
  order: BoardOrder;
  history: History;
  now: number;
  cost: number;
}) {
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

      <Progress order={order} history={history} />

      <div className="board-card-meta">
        {cost > 0 && (
          <span title="What every session of this order has cost">{formatCost(cost)}</span>
        )}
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

function Card({
  card,
  history,
  now,
  costs,
}: {
  card: BoardCard;
  history: History;
  now: number;
  costs: Record<string, number>;
}) {
  if (card.type === "issue") {
    return <IssueCard issue={card.issue} />;
  }
  return (
    <OrderCard order={card.order} history={history} now={now} cost={orderCost(card.order, costs)} />
  );
}

// Board shows the tracker's workflow as columns, one card per issue. The
// tracker owns where an issue sits, so nothing moves by dragging; review
// actions on a card go to the tracker, and the card moves when the poller
// sees the change.
export function Board() {
  const { data: snapshot } = useSuspenseSnapshot();
  const now = Date.parse(snapshot.updated_at);
  const board = buildBoard(snapshot, now);
  const history = driveHistory(snapshot.orders);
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
                      <Card
                        card={card}
                        history={history}
                        now={now}
                        costs={snapshot.session_costs}
                      />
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
