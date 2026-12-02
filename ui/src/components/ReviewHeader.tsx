import { useEffect, useId, useState } from "react";
import { Github } from "lucide-react";
import { formatCost, useSendControl } from "~/client";
import type { ControlCommand, ReviewAction } from "~/client";
import type { BoardOrder } from "~/lib/board";
import { isReviewOrder, mergedUntestedHead } from "~/lib/reviews";
import type { ReviewOrder } from "~/lib/reviews";
import { LinearIcon } from "./BrandIcons";

// How long a sent action may go unconfirmed by the snapshot before the
// header stops waiting. The loop applies controls within a cycle (about a
// second); a longer silence means it refused the action.
export const UNCONFIRMED_AFTER_MS = 15_000;

const ACTION_LABEL: Record<ReviewAction, string> = {
  approve: "Approve",
  rework: "Request changes",
  close: "Close",
};

const TRACKER_STATE_TONE: Record<string, string> = {
  in_review: "accent",
  merging: "green",
  done: "green",
  rework: "yellow",
  in_progress: "blue",
  cancelled: "red",
  blocked: "red",
};

function stateLabel(state: string): string {
  return state.replaceAll("_", " ");
}

function shortSHA(sha: string): string {
  return sha.slice(0, 7);
}

interface SentAction {
  action: ReviewAction;
  round: number;
}

// useReviewActions sends the review controls for one order and tracks the
// "sent to tracker" state. The loop records the action on the order once it
// applies the control, and the snapshot carries it from then on, so a reload
// keeps the waiting state; the local copy only bridges the second before
// that snapshot arrives.
function useReviewActions(order: ReviewOrder) {
  const { mutate: send, isPending } = useSendControl();
  const round = order.delivery.review_round;
  const [sent, setSent] = useState<SentAction | null>(null);
  const [unconfirmed, setUnconfirmed] = useState<ReviewAction | null>(null);

  const confirmed = order.delivery.review_action;
  // Once the loop has recorded the action the snapshot owns the waiting
  // state, so a failed effect that releases the round ends it at once.
  if (confirmed && sent) {
    setSent(null);
  }
  const localWaiting = sent !== null && sent.round === round ? sent.action : undefined;
  const waitingFor = confirmed ?? localWaiting;

  useEffect(() => {
    if (!localWaiting || confirmed) {
      return;
    }
    const timer = globalThis.setTimeout(() => {
      setSent(null);
      setUnconfirmed(localWaiting);
    }, UNCONFIRMED_AFTER_MS);
    return () => globalThis.clearTimeout(timer);
  }, [localWaiting, confirmed]);

  function act(action: ReviewAction, comment = "") {
    const value = String(round);
    const commands = {
      approve: { action: "review-approve", order_id: order.id, value },
      rework: { action: "review-rework", order_id: order.id, value, prompt: comment },
      close: { action: "review-close", order_id: order.id, value },
    } satisfies Record<ReviewAction, ControlCommand>;
    setUnconfirmed(null);
    setSent({ action, round });
    send(commands[action], {
      onError: () => {
        setSent(null);
        setUnconfirmed(action);
      },
    });
  }

  return { act, waitingFor, unconfirmed, isPending };
}

// availability mirrors the loop's checks, so a button is only live when the
// loop would accept it: approve moves the tracker issue, rework comments on
// the PR and moves the issue (with no PR, as when it is held, the comment
// goes to the driver as a steer instead), and close needs an issue or a PR
// to close.
function availability(order: ReviewOrder) {
  const hasIssue = order.delivery.issue !== undefined;
  const hasPR = order.delivery.pr !== undefined;
  const rework = hasPR && !hasIssue ? "No tracker issue to send back" : null;
  let approve: string | null = null;
  if (!hasIssue) {
    approve = "No tracker issue to move to Merging";
  } else if (order.delivery.hold_pr) {
    approve = "The PR is held; turn on Raise PR first";
  }
  return {
    approve,
    rework,
    close: hasIssue || hasPR ? null : "No tracker issue or PR to close",
  } satisfies Record<ReviewAction, string | null>;
}

const ALL_ACTIONS: readonly ReviewAction[] = ["approve", "rework", "close"];

// ReviewActions is the reviewer's buttons for one order in review. The
// review header shows every action; a board card offers a subset in a
// compact layout.
export function ReviewActions({
  order,
  actions = ALL_ACTIONS,
  compact = false,
}: {
  order: ReviewOrder;
  actions?: readonly ReviewAction[];
  compact?: boolean;
}) {
  const { act, waitingFor, unconfirmed, isPending } = useReviewActions(order);
  const [mode, setMode] = useState<"idle" | "rework" | "close">("idle");
  const [comment, setComment] = useState("");
  const commentId = useId();
  const blocked = availability(order);
  const { pr } = order.delivery;

  const wrapperClass = compact
    ? "review-header-actions review-actions-compact"
    : "review-header-actions";

  if (waitingFor) {
    return (
      <div className={wrapperClass}>
        <div className="review-waiting" role="status">
          <span className="review-waiting-dot" aria-hidden="true" />
          <span className="review-waiting-text">
            Sent to tracker, waiting for sync…
            <span className="review-waiting-detail">
              {ACTION_LABEL[waitingFor]} · round {order.delivery.review_round}
            </span>
          </span>
        </div>
      </div>
    );
  }

  const disabled = isPending;

  function sendRework() {
    const text = comment.trim();
    if (!text) {
      return;
    }
    act("rework", text);
    setComment("");
    setMode("idle");
  }

  return (
    <div className={wrapperClass}>
      {order.delivery.review_action_error && (
        <p className="review-header-alert" role="alert">
          <strong>The last review action failed.</strong> {order.delivery.review_action_error}. You
          can try again.
        </p>
      )}
      {unconfirmed && (
        <p className="review-header-alert" role="alert">
          {ACTION_LABEL[unconfirmed]} was not confirmed by the loop. It may have refused it; check
          the loop log.
        </p>
      )}

      {mode === "rework" && (
        <div className="review-rework">
          <label htmlFor={commentId} className="review-meta-label">
            Comment posted on the PR
          </label>
          <textarea
            id={commentId}
            className="review-feedback-input review-rework-input"
            placeholder="What needs to change?"
            rows={3}
            value={comment}
            onChange={(e) => setComment(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
                e.preventDefault();
                sendRework();
              }
              if (e.key === "Escape") {
                setMode("idle");
              }
            }}
            autoFocus
          />
          <div className="review-action-row">
            <button
              type="button"
              className="review-action-btn review-action-outline"
              onClick={() => setMode("idle")}
            >
              Cancel
            </button>
            <button
              type="button"
              className="review-action-btn review-action-primary"
              onClick={sendRework}
              disabled={disabled || comment.trim() === ""}
            >
              Send for rework
            </button>
          </div>
        </div>
      )}

      {mode === "close" && (
        <div className="review-confirm" role="group" aria-label="Confirm close">
          <p className="review-confirm-text">
            Cancel the tracker issue{pr ? ` and close PR #${pr.number}` : ""}?
          </p>
          <div className="review-action-row">
            <button
              type="button"
              className="review-action-btn review-action-outline"
              onClick={() => setMode("idle")}
              autoFocus
            >
              Keep open
            </button>
            <button
              type="button"
              className="review-action-btn review-action-danger"
              onClick={() => {
                act("close");
                setMode("idle");
              }}
              disabled={disabled}
            >
              Close
            </button>
          </div>
        </div>
      )}

      {mode === "idle" && (
        <div className="review-action-row">
          {actions.includes("approve") && (
            <button
              type="button"
              className="review-action-btn review-action-primary"
              onClick={() => act("approve")}
              disabled={disabled || blocked.approve !== null}
              title={blocked.approve ?? "Move the issue to Merging; Polaris lands the PR"}
            >
              Approve
            </button>
          )}
          {actions.includes("rework") && (
            <button
              type="button"
              className="review-action-btn review-action-outline"
              onClick={() => setMode("rework")}
              disabled={disabled || blocked.rework !== null}
              title={blocked.rework ?? "Comment on the PR and move the issue to Rework"}
            >
              Request changes
            </button>
          )}
          {actions.includes("close") && (
            <button
              type="button"
              className="review-action-btn review-action-danger"
              onClick={() => setMode("close")}
              disabled={disabled || blocked.close !== null}
              title={blocked.close ?? "Cancel the issue and close the PR"}
            >
              Close
            </button>
          )}
        </div>
      )}
    </div>
  );
}

// PublishError is mounted only while the order has a publish error. The
// loop clears the error when it accepts the retry, so a later failure
// mounts it afresh with the button live again. The loop retries a publish
// only for an order in review, so only that offers the button.
function PublishError({ order, error }: { order: BoardOrder; error: string }) {
  const { mutate: send, isPending } = useSendControl();
  const [retried, setRetried] = useState(false);
  return (
    <div className="review-header-alert review-header-alert-row" role="alert">
      <span>
        <strong>Publishing the PR failed.</strong> {error}
      </span>
      {isReviewOrder(order) && (
        <button
          type="button"
          className="review-action-btn review-action-outline review-action-compact"
          onClick={() => {
            setRetried(true);
            send({ action: "retry-publish", order_id: order.id });
          }}
          disabled={isPending || retried}
        >
          {retried ? "Retrying…" : "Retry publish"}
        </button>
      )}
    </div>
  );
}

const HOLD_LOCKED_STATUSES = new Set(["landing", "completed", "failed", "cancelled"]);

// holdLockedReason says why the Raise PR switch can't change, mirroring the
// loop: a hold applies only until the PR is published, and only to a live
// order.
function holdLockedReason(order: BoardOrder): string | null {
  if (HOLD_LOCKED_STATUSES.has(order.status)) {
    return "The order is no longer running";
  }
  const { pr, hold_pr } = order.delivery;
  if (!hold_pr && pr && !pr.draft) {
    return "The PR is already raised";
  }
  return null;
}

// RaisePRSwitch turns the order's PR hold off (raise, the default) or on.
// Held, the work stays on the local branch: the diff, proof and agents
// still show here, and turning the switch on raises the PR. The local
// value bridges the second before the snapshot reflects the change.
export function RaisePRSwitch({ order }: { order: BoardOrder }) {
  const { mutate: send, isPending } = useSendControl();
  const [wanted, setWanted] = useState<boolean | null>(null);
  const raise = !order.delivery.hold_pr;
  if (wanted !== null && wanted === raise) {
    setWanted(null);
  }
  useEffect(() => {
    if (wanted === null) {
      return;
    }
    // The loop refused it: show the snapshot's value again.
    const timer = globalThis.setTimeout(() => setWanted(null), UNCONFIRMED_AFTER_MS);
    return () => globalThis.clearTimeout(timer);
  }, [wanted]);
  const checked = wanted ?? raise;
  const locked = holdLockedReason(order);
  const title =
    locked ??
    (checked
      ? "Polaris raises a PR once the work is ready. Turn off to keep it local."
      : "The work stays local. Turn on to raise the PR.");

  return (
    <label className="raise-pr-switch" title={title}>
      <input
        type="checkbox"
        role="switch"
        className="raise-pr-switch-input"
        checked={checked}
        disabled={locked !== null || isPending || wanted !== null}
        onChange={(e) => {
          const next = e.target.checked;
          setWanted(next);
          send(
            { action: "pr-hold", order_id: order.id, value: next ? "off" : "on" },
            { onError: () => setWanted(null) },
          );
        }}
      />
      <span className="raise-pr-switch-track" aria-hidden="true" />
      <span className="raise-pr-switch-label">Raise PR</span>
    </label>
  );
}

// IssueKey links the tracker issue, marked with the tracker's icon when it
// is Linear.
function IssueKey({ issue }: { issue: NonNullable<BoardOrder["delivery"]["issue"]> }) {
  const icon = issue.provider === "linear" && <LinearIcon className="review-header-key-icon" />;
  if (!issue.url) {
    return (
      <span className="review-header-key">
        {icon}
        {issue.key}
      </span>
    );
  }
  return (
    <a
      className="review-header-key"
      href={issue.url}
      target="_blank"
      rel="noreferrer"
      title={issue.provider === "linear" ? "Open the issue in Linear" : undefined}
    >
      {icon}
      {issue.key}
    </a>
  );
}

// PRStatus shows whether the order's PR is a draft or ready (the kicker
// links the PR itself), or that it is held or not opened yet.
function PRStatus({ pr, held }: { pr: BoardOrder["delivery"]["pr"]; held: boolean }) {
  if (pr) {
    return (
      <span className={`review-pill ${pr.draft ? "review-pill-neutral" : "review-pill-green"}`}>
        {pr.draft ? "Draft" : "Ready"}
      </span>
    );
  }
  if (held) {
    return <span className="review-pill review-pill-neutral">Held, kept local</span>;
  }
  return <span className="review-header-muted">Not opened</span>;
}

// ReviewHeader heads the review page and the issue page: the tracker
// issue, the PR and where the order stands, plus the reviewer's actions
// while the order is in review. cost is what every session of the order
// has cost so far.
export function ReviewHeader({ order, cost }: { order: BoardOrder; cost: number }) {
  const { delivery } = order;
  const { issue, pr } = delivery;
  const title = issue?.title || order.title || order.id;
  const tone = issue ? (TRACKER_STATE_TONE[issue.state] ?? "neutral") : "neutral";

  return (
    <header className="review-header">
      <div className="review-header-main">
        <div className="review-header-kicker">
          {issue ? (
            <IssueKey issue={issue} />
          ) : (
            <span className="review-header-key review-header-key-muted">No tracker issue</span>
          )}
          {pr && (
            <>
              <span className="review-header-sep" aria-hidden="true">
                |
              </span>
              <a
                className="review-header-key review-header-pr"
                href={pr.url}
                target="_blank"
                rel="noreferrer"
                title="Open the PR on GitHub"
              >
                <Github
                  className="review-header-key-icon"
                  size={14}
                  strokeWidth={1.75}
                  aria-hidden
                />
                #{pr.number}
              </a>
            </>
          )}
          {issue?.state && (
            <span className={`review-pill review-pill-${tone}`}>{stateLabel(issue.state)}</span>
          )}
          {order.status === "failed" && (
            <span className="review-pill review-pill-red">Order failed</span>
          )}
          {order.status === "cancelled" && (
            <span className="review-pill review-pill-neutral">Order cancelled</span>
          )}
        </div>

        <h1 className="review-header-title">{title}</h1>

        <dl className="review-header-meta">
          <div>
            <dt>PR</dt>
            <dd>
              <PRStatus pr={pr} held={delivery.hold_pr} />
              <RaisePRSwitch order={order} />
            </dd>
          </div>
          <div>
            <dt>Branch</dt>
            <dd className="review-header-mono">{delivery.branch}</dd>
          </div>
          <div>
            <dt>Round</dt>
            <dd className="review-header-mono">{delivery.review_round}</dd>
          </div>
          {delivery.head_sha && (
            <div>
              <dt>Head</dt>
              <dd className="review-header-mono" title={delivery.head_sha}>
                {shortSHA(delivery.head_sha)}
              </dd>
            </div>
          )}
          <div>
            <dt>Cost</dt>
            <dd className="review-header-mono">{formatCost(cost)}</dd>
          </div>
        </dl>

        {mergedUntestedHead(delivery) ? (
          <p className="review-header-alert review-header-alert-warning" role="status">
            <strong>Merged at an unproven head:</strong> the PR merged at a commit other than the
            one Polaris tested and proved. Check the merged change on the base branch.
          </p>
        ) : (
          delivery.last_land_error && (
            <p className="review-header-alert" role="alert">
              <strong>Landing failed:</strong> {delivery.last_land_error}
            </p>
          )
        )}
        {delivery.last_publish_error && (
          <PublishError order={order} error={delivery.last_publish_error} />
        )}
      </div>

      {isReviewOrder(order) && <ReviewActions order={order} />}
    </header>
  );
}
