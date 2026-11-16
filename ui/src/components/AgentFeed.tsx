import { useCallback, useMemo, useRef, useState } from "react";
import { useSuspenseSnapshot, useSessionEvents, useSendControl, formatCost } from "~/client";
import type { ControlCommand, Session } from "~/client";
import { Link } from "@tanstack/react-router";
import { ArrowLeft } from "lucide-react";
import { cardKey } from "~/lib/board";
import { DRIVER_ENDED } from "~/lib/cockpit";
import { reviewOrderForSession } from "~/lib/reviews";
import { ReviewBanner } from "./ReviewBanner";
import { Tooltip } from "./Tooltip";
import { StreamingDelta } from "./StreamingDelta";
import { groupConsecutiveTools } from "./group-tools";
import { VirtualizedFeed } from "./VirtualizedFeed";

function statusColor(status: string): string {
  if (status === "running") {
    return "var(--success)";
  }
  if (status === "failed") {
    return "var(--danger)";
  }
  return "var(--fg-muted)";
}

function AgentHeader({
  session,
  cost,
  issueKey,
  onStopAll,
  isPending,
}: {
  session: Session;
  // The session's own cost, finished or live.
  cost: number;
  // The issue the session works on, linked back to its page.
  issueKey: string | undefined;
  // Stops every session; undefined hides the button, as on a read-only feed.
  onStopAll: (() => void) | undefined;
  isPending: boolean;
}) {
  const color = statusColor(session.status);
  return (
    <header className="feed-header">
      <div className="feed-title">
        {issueKey !== undefined && (
          <Link
            to="/issues/$key"
            params={{ key: issueKey }}
            className="feed-issue-link"
            title={`Back to ${issueKey}`}
          >
            <ArrowLeft size={12} strokeWidth={2} aria-hidden="true" />
            {issueKey}
          </Link>
        )}
        {session.display_name}
        {session.task_key && <span className="feed-badge badge-task">{session.task_key}</span>}
        <span className="feed-badge">{session.model}</span>
        <span className="feed-badge" style={{ color, boxShadow: `inset 0 0 0 1px ${color}` }}>
          {session.status}
        </span>
      </div>
      <div className="feed-actions">
        <span
          style={{
            fontFamily: "var(--font-mono)",
            fontSize: 12,
            fontVariantNumeric: "tabular-nums",
            color: "var(--fg-subtle)",
          }}
        >
          {formatCost(cost)}
        </span>
        {onStopAll && (
          <button
            type="button"
            className="feed-action-btn stop-btn"
            onClick={onStopAll}
            disabled={isPending}
          >
            Stop All
          </button>
        )}
      </div>
    </header>
  );
}

// steerSession steers a cook session, such as the driver, by its ID.
function steerSession(sessionId: string) {
  return (prompt: string): ControlCommand => ({ action: "steer", target: sessionId, prompt });
}

// AgentFeed is one agent session's live feed with its steering input. On
// its own it links back to the session's issue and shows the review banner;
// the issue page embeds it (`embedded`) and already has both. The input
// steers the session as a cook; an order's agent passes `steer` and `stop`
// to go through the loop's agent commands instead, and `placeholder` to say
// what sending does, such as reopening a finished agent. `readOnly` makes
// the feed only a record, as for a done order: no input and no control
// that drives the agent, with `readOnly` said in their place. The feed of a
// done order's stage session is read-only without it.
export function AgentFeed({
  sessionId,
  embedded = false,
  steer = steerSession(sessionId),
  stop = { action: "stop", name: sessionId },
  placeholder = "Enter instructions or critique...",
  readOnly,
}: {
  sessionId: string;
  embedded?: boolean;
  steer?: (prompt: string) => ControlCommand;
  stop?: ControlCommand;
  placeholder?: string;
  readOnly?: string;
}) {
  const { data: snapshot } = useSuspenseSnapshot();
  const initialEvents = snapshot.events_by_session[sessionId];
  const { data: events = [] } = useSessionEvents(sessionId, initialEvents);
  const { mutate: send, isPending: isControlPending } = useSendControl();
  const [input, setInput] = useState("");
  const textareaRef = useRef<HTMLTextAreaElement>(null);

  const resizeTextarea = useCallback(() => {
    const el = textareaRef.current;
    if (!el) {
      return;
    }
    el.style.height = "auto";
    el.style.height = `${el.scrollHeight}px`;
  }, []);

  const session = snapshot.sessions.find((s) => s.id === sessionId);
  const activeSession = snapshot.active.find((s) => s.id === sessionId && s.status === "running");
  const isSessionThinking =
    snapshot.loop_state === "running" && Boolean(activeSession?.current_action?.trim());
  const reviewOrder = reviewOrderForSession(snapshot, sessionId);

  const items = useMemo(() => groupConsecutiveTools(events), [events]);

  function handleSubmit() {
    const prompt = input.trim();
    if (!prompt) {
      return;
    }
    send(steer(prompt));
    setInput("");
    if (textareaRef.current) {
      textareaRef.current.style.height = "auto";
    }
  }

  function handleKeyDown(e: React.KeyboardEvent) {
    if (e.key === "Enter" && !e.shiftKey) {
      e.preventDefault();
      handleSubmit();
    }
  }

  function handleStopAll() {
    send({ action: "stop-all" });
  }

  function handleStop() {
    send(stop);
  }

  // Find the order_id for this session by matching session_id on stages.
  const orderForSession = snapshot.orders.find((o) =>
    o.stages.some((s) => s.session_id === sessionId),
  );
  // A done order's sessions have ended: their feeds are only a record.
  const note = readOnly ?? (orderForSession?.done ? DRIVER_ENDED : undefined);

  function handleForceComplete() {
    if (orderForSession) {
      send({ action: "advance", order_id: orderForSession.id });
    }
  }

  if (!session) {
    return (
      <div className="feed-container" style={{ alignItems: "center", justifyContent: "center" }}>
        <span
          style={{
            color: "var(--fg-subtle)",
            fontSize: 14,
          }}
        >
          Session not found
        </span>
      </div>
    );
  }

  return (
    <>
      <AgentHeader
        session={session}
        cost={snapshot.session_costs[sessionId] ?? session.total_cost_usd}
        issueKey={!embedded && orderForSession?.delivery ? cardKey(orderForSession) : undefined}
        onStopAll={note === undefined ? handleStopAll : undefined}
        isPending={isControlPending}
      />

      <div className="feed-watermark">POLARIS</div>

      <VirtualizedFeed
        items={items}
        tail={isSessionThinking ? <StreamingDelta sessionId={sessionId} /> : undefined}
      />

      {!embedded && reviewOrder && <ReviewBanner key={reviewOrder.id} order={reviewOrder} />}

      {note === undefined ? (
        <SteerInput
          isSessionThinking={isSessionThinking}
          isControlPending={isControlPending}
          placeholder={placeholder}
          input={input}
          textareaRef={textareaRef}
          onInput={(value) => {
            setInput(value);
            resizeTextarea();
          }}
          onKeyDown={handleKeyDown}
          onStop={handleStop}
          onForceComplete={orderForSession ? handleForceComplete : undefined}
          onSubmit={handleSubmit}
        />
      ) : (
        <p className="input-area feed-read-only" role="note">
          {note}
        </p>
      )}
    </>
  );
}

// SteerInput is a feed's input: the message box and the controls that drive
// the session.
function SteerInput({
  isSessionThinking,
  isControlPending,
  placeholder,
  input,
  textareaRef,
  onInput,
  onKeyDown,
  onStop,
  onForceComplete,
  onSubmit,
}: {
  isSessionThinking: boolean;
  isControlPending: boolean;
  placeholder: string;
  input: string;
  textareaRef: React.RefObject<HTMLTextAreaElement | null>;
  onInput: (value: string) => void;
  onKeyDown: (e: React.KeyboardEvent) => void;
  onStop: () => void;
  // Marks the session's order complete; undefined when it has none.
  onForceComplete: (() => void) | undefined;
  onSubmit: () => void;
}) {
  return (
    <div className="input-area">
      <div className="input-label">
        {isSessionThinking ? (
          <>
            <span className="thinking-dots" role="status" aria-label="Agent is thinking">
              <span className="thinking-dot" />
              <span className="thinking-dot" />
              <span className="thinking-dot" />
            </span>
            Thinking…
          </>
        ) : (
          "Steer this agent..."
        )}
      </div>
      <div className="input-row">
        <div className="input-row-field">
          <textarea
            ref={textareaRef}
            value={input}
            onChange={(e) => onInput(e.target.value)}
            onKeyDown={onKeyDown}
            placeholder={placeholder}
            rows={1}
            aria-label="Agent instructions"
          />
          <div className="input-hint">
            <kbd>Enter</kbd>
            <span>send</span>
            <kbd>Shift+Enter</kbd>
            <span>newline</span>
          </div>
        </div>
        <div className="input-row-actions">
          {isSessionThinking && (
            <button type="button" className="btn-stop" onClick={onStop} disabled={isControlPending}>
              {isControlPending ? "Stopping…" : "Stop"}
            </button>
          )}
          {onForceComplete && (
            <Tooltip content="Marks this order as complete and notifies the scheduler">
              <button
                type="button"
                className="btn-complete"
                onClick={onForceComplete}
                disabled={isControlPending}
              >
                {isControlPending ? "Completing…" : "Mark Complete"}
              </button>
            </Tooltip>
          )}
          <button
            type="button"
            className="btn-submit"
            onClick={onSubmit}
            disabled={isControlPending || !input.trim()}
          >
            Send
          </button>
        </div>
      </div>
    </div>
  );
}
