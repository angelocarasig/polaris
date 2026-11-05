import { useEffect, useState } from "react";
import { Link } from "@tanstack/react-router";
import { formatDuration, useSendControl } from "~/client";
import type { Order, ProofKind, Stage, StageAttempt, StageKind, StageStatus } from "~/client";
import { isLiveStageStatus } from "~/client/enums";
import { useNow } from "~/lib/clock";
import { isReviewOrder } from "~/lib/reviews";
import {
  attemptDurationSeconds,
  earlierAttemptsSummary,
  stageDurationSeconds,
  workpadRows,
} from "~/lib/workpad";
import type { ProofChip, WorkpadStageRow } from "~/lib/workpad";
import { UNCONFIRMED_AFTER_MS } from "./ReviewHeader";
import { TickingText } from "./TickingText";

const STATUS: Record<StageStatus, { label: string; tone: string }> = {
  pending: { label: "Pending", tone: "pending" },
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
  drive: "Drive",
  land: "Land",
  resolve: "Resolve",
};

const PROOF_LABEL: Record<ProofKind, string> = {
  video: "Video",
  screenshot: "Screenshots",
  tests: "Tests",
  perf: "Performance",
  docs: "Docs",
  quality: "Quality",
};

// ProofChips link each kind of a stage's proof to the review page's
// Conversation tab. Until the order is in review there is no review page
// for it, so a chip opens its newest file instead.
function ProofChips({ order, chips }: { order: Order; chips: ProofChip[] }) {
  const inReview = isReviewOrder(order);
  return (
    <ul className="workpad-proof" aria-label="Proof">
      {chips.map((chip) => {
        const label = (
          <>
            {PROOF_LABEL[chip.kind]}
            {chip.count > 1 && <span className="workpad-proof-count">{chip.count}</span>}
            {chip.stale && <span className="workpad-proof-stale">stale</span>}
          </>
        );
        const className = `workpad-chip ${chip.stale ? "workpad-chip-stale" : ""}`;
        const title = chip.stale
          ? "Made before the order's latest code change"
          : `${PROOF_LABEL[chip.kind]} proof`;
        return (
          <li key={chip.kind}>
            {inReview ? (
              <Link
                to="/reviews"
                search={{ order: order.id, tab: "conversation" }}
                className={className}
                title={title}
              >
                {label}
              </Link>
            ) : (
              <a
                href={chip.url}
                target="_blank"
                rel="noreferrer"
                className={className}
                title={title}
              >
                {label}
              </a>
            )}
          </li>
        );
      })}
    </ul>
  );
}

// ParkedStage is mounted while a stage waits for a human, so a sent action
// stays pending until the snapshot moves the stage on and unmounts it.
function ParkedStage({ orderId, note }: { orderId: string; note?: string }) {
  const { mutate: send } = useSendControl();
  const [sent, setSent] = useState<"advance" | "skip" | null>(null);
  const [confirmSkip, setConfirmSkip] = useState(false);
  const [failed, setFailed] = useState<string | null>(null);

  // The loop applies a control within a cycle. A stage still parked well
  // after that means the loop refused it, so the buttons come back.
  useEffect(() => {
    if (!sent) {
      return;
    }
    const timer = globalThis.setTimeout(() => {
      setSent(null);
      setFailed("no change after sending; check the loop log");
    }, UNCONFIRMED_AFTER_MS);
    return () => globalThis.clearTimeout(timer);
  }, [sent]);

  function act(action: "advance" | "skip") {
    setFailed(null);
    setSent(action);
    send(
      { action, order_id: orderId },
      {
        onSuccess: (ack) => {
          if (ack.status === "error") {
            setSent(null);
            setFailed(ack.message || "the control was refused");
          }
        },
        onError: (err) => {
          setSent(null);
          setFailed(err.message);
        },
      },
    );
  }

  return (
    <div className="workpad-parked" role="group" aria-label="Parked for review">
      <span className="workpad-parked-label">Waiting for you</span>
      <p className="workpad-parked-note">{note || "Parked for review with no message."}</p>
      {failed && (
        <p className="workpad-parked-error" role="alert">
          The loop did not act on it: {failed}.
        </p>
      )}
      {confirmSkip ? (
        <div className="workpad-parked-confirm">
          <p className="workpad-parked-question">Cancel the whole order and stop its stages?</p>
          <div className="review-action-row">
            <button
              type="button"
              className="review-action-btn review-action-outline review-action-compact"
              onClick={() => setConfirmSkip(false)}
              autoFocus
            >
              Keep
            </button>
            <button
              type="button"
              className="review-action-btn review-action-danger review-action-compact"
              onClick={() => {
                setConfirmSkip(false);
                act("skip");
              }}
            >
              Cancel order
            </button>
          </div>
        </div>
      ) : (
        <div className="review-action-row">
          <button
            type="button"
            className="review-action-btn review-action-primary review-action-compact"
            onClick={() => act("advance")}
            disabled={sent !== null}
            title="Mark this stage done and run the next one"
          >
            {sent === "advance" ? "Advancing…" : "Advance"}
          </button>
          <button
            type="button"
            className="review-action-btn review-action-danger review-action-compact"
            onClick={() => setConfirmSkip(true)}
            disabled={sent !== null}
            title="Cancel the order"
          >
            {sent === "skip" ? "Cancelling…" : "Cancel order"}
          </button>
        </div>
      )}
    </div>
  );
}

const ATTEMPT_STATUS: Record<string, string> = {
  launching: "Starting",
  running: "Running",
  completed: "Done",
  failed: "Failed",
  cancelled: "Cancelled",
};

// EarlierAttempts folds the runs before a stage's last attempt into one
// closed line with the newest error, so a retry does not read as two
// stages. Opened, it lists every run, oldest first.
function EarlierAttempts({ attempts }: { attempts: StageAttempt[] }) {
  const lastError = attempts.findLast((attempt) => attempt.error)?.error;
  return (
    <details className="workpad-attempts" role="group" aria-label="Earlier attempts">
      <summary className="workpad-attempts-summary">
        <span>{earlierAttemptsSummary(attempts)}</span>
        {lastError && <span className="workpad-attempts-error">: {lastError}</span>}
      </summary>
      <ol className="workpad-attempts-list">
        {attempts.map((attempt) => {
          const seconds = attemptDurationSeconds(attempt);
          return (
            <li key={attempt.attempt_id} className="workpad-attempt">
              <div className="workpad-attempt-head">
                <span className="workpad-attempt-status">
                  {ATTEMPT_STATUS[attempt.status] ?? attempt.status}
                </span>
                {seconds !== null && (
                  <span className="workpad-duration">{formatDuration(seconds)}</span>
                )}
                {attempt.session_id && (
                  <Link
                    to="/actor/$id"
                    params={{ id: attempt.session_id }}
                    className="workpad-attempt-link"
                  >
                    Open feed
                  </Link>
                )}
              </div>
              {attempt.error && <p className="workpad-note workpad-note-failed">{attempt.error}</p>}
            </li>
          );
        })}
      </ol>
    </details>
  );
}

// StageDuration is how long a finished stage's last attempt took.
function StageDuration({ stage }: { stage: Stage }) {
  const seconds = stageDurationSeconds(stage, Number.NaN);
  return (
    <span className="workpad-duration">{seconds === null ? "" : formatDuration(seconds)}</span>
  );
}

// LiveStageDuration times a live stage up to now, a second at a time. It
// alone reads the clock, so the tick re-renders only this.
function LiveStageDuration({ stage }: { stage: Stage }) {
  const seconds = stageDurationSeconds(stage, useNow());
  return seconds === null ? (
    <span className="workpad-duration" />
  ) : (
    <TickingText className="workpad-duration" text={formatDuration(seconds)} />
  );
}

function StageRow({ order, row }: { order: Order; row: WorkpadStageRow }) {
  const { stage } = row;
  const status = STATUS[stage.status];
  return (
    <li className={`workpad-item workpad-item-${status.tone}`}>
      <div className="workpad-item-head">
        <span className={`workpad-dot workpad-dot-${status.tone}`} aria-hidden="true" />
        <span className="workpad-name" title={row.name}>
          {row.name}
        </span>
        {row.kind !== "work" && <span className="workpad-kind">{KIND_LABEL[row.kind]}</span>}
        <span className="workpad-status">{stage.waiting_for_writer ? "Held" : status.label}</span>
        {isLiveStageStatus(stage.status) ? (
          <LiveStageDuration stage={stage} />
        ) : (
          <StageDuration stage={stage} />
        )}
      </div>
      {stage.waiting_for_writer && (
        <p className="workpad-note">Waiting for writer {stage.waiting_for_writer}</p>
      )}
      {stage.status === "failed" && stage.note && (
        <p className="workpad-note workpad-note-failed">{stage.note}</p>
      )}
      {stage.status === "review" && <ParkedStage orderId={order.id} note={stage.note} />}
      {row.proof.length > 0 && <ProofChips order={order} chips={row.proof} />}
      {row.earlierAttempts.length > 0 && <EarlierAttempts attempts={row.earlierAttempts} />}
    </li>
  );
}

// Workpad is an order's progress checklist: each stage with its kind,
// status, time and proof, and a round marker before each rework drive stage. It
// matches the workpad comment Polaris keeps on the tracker issue. A running
// stage's time moves every second.
export function Workpad({ order }: { order: Order }) {
  if (order.stages.length === 0) {
    return null;
  }
  const rows = workpadRows(order);
  const { delivery } = order;
  const issue = delivery?.issue;
  const pr = delivery?.pr;
  // A skipped stage completed no run, so it is neither done nor still to
  // do: progress counts only the stages that run.
  const stageRows = rows
    .filter((row): row is WorkpadStageRow => row.type === "stage")
    .filter(({ stage }) => stage.status !== "skipped");
  const done = stageRows.filter(({ stage }) => stage.status === "completed").length;

  return (
    <section className="workpad" aria-label="Workpad">
      <div className="workpad-header">
        {issue &&
          (issue.url ? (
            <a className="workpad-link" href={issue.url} target="_blank" rel="noreferrer">
              {issue.key}
            </a>
          ) : (
            <span className="workpad-link">{issue.key}</span>
          ))}
        {pr && (
          <a className="workpad-link" href={pr.url} target="_blank" rel="noreferrer">
            PR #{pr.number}
            {pr.draft && <span className="workpad-link-detail">draft</span>}
          </a>
        )}
        {delivery && delivery.review_round > 0 && (
          <span className="workpad-meta">Round {delivery.review_round}</span>
        )}
        <span className="workpad-meta workpad-progress">
          {done}/{stageRows.length}
        </span>
      </div>
      <ol className="workpad-list">
        {rows.map((row) =>
          row.type === "round" ? (
            <li key={row.key} className="workpad-round" aria-label={`Review round ${row.round}`}>
              <span>Round {row.round}</span>
            </li>
          ) : (
            <StageRow key={row.key} order={order} row={row} />
          ),
        )}
      </ol>
    </section>
  );
}
