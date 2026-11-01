import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
} from "react";
import type { KeyboardEvent as ReactKeyboardEvent, ReactNode } from "react";
import { Link } from "@tanstack/react-router";
import { Lock, Plus, X } from "lucide-react";
import { useSendControl, useSuspenseSnapshot } from "~/client";
import type { IssueCreateView, TrackerView } from "~/client";
import {
  DESCRIPTION_MAX,
  EMPTY_DRAFT,
  HOLD_PR_LABEL,
  PRIORITIES,
  TITLE_MAX,
  charCount,
  createCommand,
  findCreate,
  isLinear,
  labelError,
  newRequestId,
  oneLine,
  optInLabel,
  validateDraft,
} from "~/lib/new-issue";
import type { IssueDraft, Priority } from "~/lib/new-issue";
import { MarkdownBody } from "./MarkdownBody";

// How long a sent issue may go without showing up in the snapshot before
// the dialog says the loop may not be running. The loop applies controls
// within a cycle (about a second).
export const UNSEEN_AFTER_MS = 15_000;

interface NewIssueContextValue {
  open: () => void;
}

const NewIssueContext = createContext<NewIssueContextValue | null>(null);

export function useNewIssue(): NewIssueContextValue {
  const ctx = useContext(NewIssueContext);
  if (!ctx) {
    throw new Error("useNewIssue used outside NewIssueProvider");
  }
  return ctx;
}

// isTypingTarget reports whether a key press belongs to a text field, where
// a shortcut letter is just a letter.
function isTypingTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) {
    return false;
  }
  const tag = target.tagName;
  return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || target.isContentEditable;
}

// NewIssueProvider owns the New issue dialog: anything inside can open it,
// and pressing "c" outside a text field does too. Closing it returns focus
// to whatever opened it.
export function NewIssueProvider({ children }: { children: ReactNode }) {
  const [isOpen, setIsOpen] = useState(false);
  const opener = useRef<HTMLElement | null>(null);

  const open = useCallback(() => {
    opener.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    setIsOpen(true);
  }, []);
  const value = useMemo(() => ({ open }), [open]);

  function close() {
    setIsOpen(false);
    opener.current?.focus();
    opener.current = null;
  }

  useEffect(() => {
    if (isOpen) {
      return;
    }
    function onKeyDown(e: KeyboardEvent) {
      if (e.key !== "c" || e.repeat || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) {
        return;
      }
      if (isTypingTarget(e.target) || document.querySelector("[aria-modal='true']")) {
        return;
      }
      e.preventDefault();
      open();
    }
    globalThis.addEventListener("keydown", onKeyDown);
    return () => globalThis.removeEventListener("keydown", onKeyDown);
  }, [isOpen, open]);

  return (
    <NewIssueContext value={value}>
      {children}
      {isOpen && <NewIssueDialog onClose={close} />}
    </NewIssueContext>
  );
}

export function NewIssueButton() {
  const { open } = useNewIssue();
  return (
    <button
      type="button"
      className="new-issue-trigger"
      onClick={open}
      aria-keyshortcuts="c"
      title="New issue (C)"
    >
      <Plus size={13} strokeWidth={2.25} aria-hidden="true" />
      New issue
      <kbd className="new-issue-kbd" aria-hidden="true">
        C
      </kbd>
    </button>
  );
}

const FOCUSABLE =
  'a[href], button:not([disabled]), input:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

// trapTab keeps Tab and Shift+Tab inside the dialog.
function trapTab(e: ReactKeyboardEvent<HTMLElement>) {
  if (e.key !== "Tab") {
    return;
  }
  const items = [...e.currentTarget.querySelectorAll<HTMLElement>(FOCUSABLE)];
  const [first] = items;
  const last = items.at(-1);
  if (!first || !last) {
    return;
  }
  if (e.shiftKey && document.activeElement === first) {
    e.preventDefault();
    last.focus();
  } else if (!e.shiftKey && document.activeElement === last) {
    e.preventDefault();
    first.focus();
  }
}

// Sent is a submitted request: its id is how the snapshot reports it.
interface Sent {
  requestId: string;
  title: string;
}

// NewIssueDialog files a tracker issue through the loop. The loop applies
// the issue-create control within a cycle and the snapshot then reports the
// request: pending while the tracker files it, then created with its key,
// or failed with why.
export function NewIssueDialog({ onClose }: { onClose: () => void }) {
  const { data: snapshot } = useSuspenseSnapshot();
  const { tracker } = snapshot;
  const { mutate: send, isPending } = useSendControl();
  const [draft, setDraft] = useState<IssueDraft>(EMPTY_DRAFT);
  const [sent, setSent] = useState<Sent | null>(null);
  const [sendError, setSendError] = useState<string | null>(null);
  const [showErrors, setShowErrors] = useState(false);
  const [unseen, setUnseen] = useState(false);
  const titleId = useId();

  const create = sent ? findCreate(snapshot.issue_creates, sent.requestId) : undefined;
  const created = create?.status === "created" ? create : undefined;
  const failed = create?.status === "failed" ? create : undefined;
  const waiting = sent !== null && !created && !failed;

  useEffect(() => {
    if (!sent || create) {
      return;
    }
    const timer = globalThis.setTimeout(() => setUnseen(true), UNSEEN_AFTER_MS);
    return () => globalThis.clearTimeout(timer);
  }, [sent, create]);

  const errors = validateDraft(draft);
  const invalid = Object.keys(errors).length > 0;
  let submitLabel = "Create issue";
  if (waiting) {
    submitLabel = "Creating…";
  } else if (failed) {
    submitLabel = "Try again";
  }

  function submit() {
    if (waiting || isPending) {
      return;
    }
    if (invalid) {
      setShowErrors(true);
      return;
    }
    const requestId = newRequestId();
    setSendError(null);
    setUnseen(false);
    setSent({ requestId, title: oneLine(draft.title) });
    send(createCommand(requestId, draft, tracker), {
      onError: (err) => {
        setSent(null);
        setSendError(err.message);
      },
    });
  }

  function startAnother() {
    setDraft(EMPTY_DRAFT);
    setSent(null);
    setShowErrors(false);
  }

  function onKeyDown(e: ReactKeyboardEvent<HTMLDivElement>) {
    if (e.key === "Escape") {
      e.preventDefault();
      onClose();
      return;
    }
    if (e.key === "Enter" && (e.metaKey || e.ctrlKey) && !created) {
      e.preventDefault();
      submit();
      return;
    }
    trapTab(e);
  }

  return (
    <div
      className="new-issue-backdrop"
      role="presentation"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) {
          onClose();
        }
      }}
    >
      <div
        className="new-issue-dialog"
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        onKeyDown={onKeyDown}
      >
        <header className="new-issue-head">
          <h2 id={titleId} className="new-issue-heading">
            New issue
          </h2>
          <span className="new-issue-tracker">{isLinear(tracker) ? "Linear" : "todos.md"}</span>
          <button type="button" className="new-issue-close" onClick={onClose} aria-label="Close">
            <X size={14} aria-hidden="true" />
          </button>
        </header>

        {created ? (
          <CreatedView create={created} onAnother={startAnother} onClose={onClose} />
        ) : (
          <form
            className="new-issue-form"
            noValidate
            onSubmit={(e) => {
              e.preventDefault();
              submit();
            }}
          >
            <fieldset className="new-issue-fields" disabled={waiting}>
              <TitleField
                value={draft.title}
                error={showErrors ? errors.title : undefined}
                onChange={(title) => setDraft((d) => ({ ...d, title }))}
              />
              <DescriptionField
                value={draft.description}
                error={showErrors ? errors.description : undefined}
                onChange={(description) => setDraft((d) => ({ ...d, description }))}
              />
              <LabelsField
                labels={draft.labels}
                tracker={tracker}
                onChange={(labels) => setDraft((d) => ({ ...d, labels }))}
              />
              {isLinear(tracker) && (
                <PriorityField
                  value={draft.priority}
                  onChange={(priority) => setDraft((d) => ({ ...d, priority }))}
                />
              )}
              <RaisePRField
                value={draft.raisePR}
                onChange={(raisePR) => setDraft((d) => ({ ...d, raisePR }))}
              />
            </fieldset>

            <Status
              sent={sent}
              create={create}
              unseen={unseen}
              sendError={sendError}
              tracker={tracker}
            />

            <footer className="new-issue-foot">
              <span className="new-issue-hint">
                <kbd className="new-issue-kbd">⌘</kbd>
                <kbd className="new-issue-kbd">↵</kbd> to create
              </span>
              <button type="button" className="new-issue-btn new-issue-btn-ghost" onClick={onClose}>
                Cancel
              </button>
              <button
                type="submit"
                className="new-issue-btn new-issue-btn-primary"
                disabled={waiting || isPending}
              >
                {submitLabel}
              </button>
            </footer>
          </form>
        )}
      </div>
    </div>
  );
}

function FieldError({ id, message }: { id: string; message?: string }) {
  if (!message) {
    return null;
  }
  return (
    <p id={id} className="new-issue-error" role="alert">
      {message}
    </p>
  );
}

// Counter shows how much room is left once a field nears its limit.
function Counter({ used, max }: { used: number; max: number }) {
  if (used < max * 0.8) {
    return null;
  }
  return (
    <span className={`new-issue-counter ${used > max ? "new-issue-counter-over" : ""}`}>
      {used.toLocaleString("en-US")}/{max.toLocaleString("en-US")}
    </span>
  );
}

function TitleField({
  value,
  error,
  onChange,
}: {
  value: string;
  error?: string;
  onChange: (value: string) => void;
}) {
  const id = useId();
  const errorId = `${id}-error`;
  return (
    <div className="new-issue-field">
      <div className="new-issue-label-row">
        <label htmlFor={id} className="new-issue-label">
          Title
        </label>
        <Counter used={charCount(oneLine(value))} max={TITLE_MAX} />
      </div>
      <input
        id={id}
        className="new-issue-input new-issue-title"
        // oxlint-disable-next-line jsx-a11y/no-autofocus -- the dialog opens to type a title
        autoFocus
        placeholder="What needs doing?"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        aria-invalid={error ? true : undefined}
        aria-describedby={error ? errorId : undefined}
        required
      />
      <FieldError id={errorId} message={error} />
    </div>
  );
}

function DescriptionField({
  value,
  error,
  onChange,
}: {
  value: string;
  error?: string;
  onChange: (value: string) => void;
}) {
  const [preview, setPreview] = useState(false);
  const id = useId();
  const errorId = `${id}-error`;
  const hasText = value.trim() !== "";
  return (
    <div className="new-issue-field">
      <div className="new-issue-label-row">
        <label htmlFor={id} className="new-issue-label">
          Description
        </label>
        <span className="new-issue-optional">Markdown</span>
        <Counter used={charCount(value.trim())} max={DESCRIPTION_MAX} />
        <button
          type="button"
          className="new-issue-toggle"
          aria-pressed={preview}
          disabled={!hasText && !preview}
          onClick={() => setPreview((p) => !p)}
        >
          {preview ? "Edit" : "Preview"}
        </button>
      </div>
      {preview ? (
        <div className="new-issue-preview">
          <MarkdownBody text={value} />
        </div>
      ) : (
        <textarea
          id={id}
          className="new-issue-input new-issue-description"
          placeholder="Context, acceptance criteria, links…"
          rows={6}
          value={value}
          onChange={(e) => onChange(e.target.value)}
          aria-invalid={error ? true : undefined}
          aria-describedby={error ? errorId : undefined}
        />
      )}
      <FieldError id={errorId} message={error} />
    </div>
  );
}

function LabelsField({
  labels,
  tracker,
  onChange,
}: {
  labels: string[];
  tracker: TrackerView;
  onChange: (labels: string[]) => void;
}) {
  const [text, setText] = useState("");
  const [error, setError] = useState<string | null>(null);
  const id = useId();
  const hintId = `${id}-hint`;
  const locked = optInLabel(tracker);

  function add() {
    const name = text.trim();
    if (!name) {
      return;
    }
    const problem = labelError(name, labels, tracker);
    if (problem) {
      setError(problem);
      return;
    }
    onChange([...labels, name]);
    setText("");
    setError(null);
  }

  return (
    <div className="new-issue-field">
      <label htmlFor={id} className="new-issue-label">
        Labels
      </label>
      <div className="new-issue-chips">
        {locked && (
          <span
            className="new-issue-chip new-issue-chip-locked"
            title="Every new issue carries this label so Polaris picks it up"
          >
            <Lock size={10} strokeWidth={2.5} aria-hidden="true" />
            {locked}
            <span className="sr-only"> (required, so Polaris picks the issue up)</span>
          </span>
        )}
        {labels.map((label) => (
          <span key={label} className="new-issue-chip">
            {label}
            <button
              type="button"
              className="new-issue-chip-remove"
              aria-label={`Remove label ${label}`}
              onClick={() => onChange(labels.filter((l) => l !== label))}
            >
              <X size={10} strokeWidth={2.5} aria-hidden="true" />
            </button>
          </span>
        ))}
        <input
          id={id}
          className="new-issue-chip-input"
          placeholder={labels.length === 0 ? "Add a label…" : ""}
          value={text}
          aria-describedby={hintId}
          aria-invalid={error ? true : undefined}
          onChange={(e) => {
            setText(e.target.value);
            setError(null);
          }}
          onKeyDown={(e) => {
            if (e.key === "Enter" || e.key === ",") {
              if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
                return;
              }
              e.preventDefault();
              add();
            } else if (e.key === "Backspace" && text === "" && labels.length > 0) {
              onChange(labels.slice(0, -1));
            }
          }}
          onBlur={add}
        />
      </div>
      {error ? (
        <p id={hintId} className="new-issue-error" role="alert">
          {error}
        </p>
      ) : (
        <p id={hintId} className="new-issue-help">
          {locked
            ? `Press Enter to add. Labels must already exist in Linear.`
            : "Press Enter to add. Saved as #tags in todos.md."}
        </p>
      )}
    </div>
  );
}

function PriorityField({
  value,
  onChange,
}: {
  value: Priority;
  onChange: (value: Priority) => void;
}) {
  const name = useId();
  return (
    <fieldset className="new-issue-field new-issue-priority">
      <legend className="new-issue-label">Priority</legend>
      <div className="new-issue-segments">
        {PRIORITIES.map((p) => (
          <label key={p.value} className="new-issue-segment">
            <input
              type="radio"
              name={name}
              value={p.value}
              checked={value === p.value}
              onChange={() => onChange(p.value)}
            />
            <span>{p.label}</span>
          </label>
        ))}
      </div>
    </fieldset>
  );
}

// RaisePRField chooses whether the issue's order raises a PR once the work
// is ready. Off, the issue is filed with HOLD_PR_LABEL and the work stays
// local; the issue page's switch raises it later.
function RaisePRField({ value, onChange }: { value: boolean; onChange: (value: boolean) => void }) {
  return (
    <div className="new-issue-field">
      <label className="raise-pr-switch new-issue-raise-pr">
        <input
          type="checkbox"
          role="switch"
          className="raise-pr-switch-input"
          checked={value}
          onChange={(e) => onChange(e.target.checked)}
        />
        <span className="raise-pr-switch-track" aria-hidden="true" />
        <span className="raise-pr-switch-label">Raise PR when ready</span>
      </label>
      <p className="new-issue-help">
        {value
          ? "Polaris opens a PR once the work is ready."
          : `Filed with the ${HOLD_PR_LABEL} label: the work stays local and shows on the issue page until you raise the PR there.`}
      </p>
    </div>
  );
}

function Status({
  sent,
  create,
  unseen,
  sendError,
  tracker,
}: {
  sent: Sent | null;
  create?: IssueCreateView;
  unseen: boolean;
  sendError: string | null;
  tracker: TrackerView;
}) {
  if (sendError) {
    return (
      <p className="new-issue-status new-issue-status-error" role="alert">
        <strong>Not sent.</strong> {sendError}
      </p>
    );
  }
  if (create?.status === "failed") {
    return (
      <p className="new-issue-status new-issue-status-error" role="alert">
        <strong>The tracker refused it.</strong> {create.error}
      </p>
    );
  }
  if (!sent) {
    return null;
  }
  const where = isLinear(tracker) ? "Linear" : "todos.md";
  let detail = `Filing in ${where}…`;
  if (create?.error) {
    detail = `Still trying: ${create.error}`;
  } else if (!create && unseen) {
    detail = "The loop hasn't picked this up yet. Is polaris start running?";
  }
  return (
    <p className="new-issue-status" role="status">
      <span className="new-issue-spinner" aria-hidden="true" />
      {detail}
    </p>
  );
}

function CreatedView({
  create,
  onAnother,
  onClose,
}: {
  create: IssueCreateView;
  onAnother: () => void;
  onClose: () => void;
}) {
  const key = create.key ?? "";
  return (
    <div className="new-issue-created" role="status">
      <span className="new-issue-created-mark" aria-hidden="true" />
      <p className="new-issue-created-text">
        Created{" "}
        {create.url && /^https?:\/\//.test(create.url) ? (
          <a href={create.url} target="_blank" rel="noreferrer" className="new-issue-created-key">
            {key}
          </a>
        ) : (
          <span className="new-issue-created-key">{key}</span>
        )}
        . It’ll be picked up on the next sync.
      </p>
      {create.title && <p className="new-issue-created-title">{create.title}</p>}
      <footer className="new-issue-foot">
        {key && (
          <Link
            to="/issues/$key"
            params={{ key }}
            className="new-issue-btn new-issue-btn-ghost new-issue-foot-start"
            onClick={onClose}
          >
            Open issue page
          </Link>
        )}
        <button type="button" className="new-issue-btn new-issue-btn-ghost" onClick={onAnother}>
          Create another
        </button>
        <button
          type="button"
          className="new-issue-btn new-issue-btn-primary"
          onClick={onClose}
          // oxlint-disable-next-line jsx-a11y/no-autofocus -- moves focus to the result
          autoFocus
        >
          Done
        </button>
      </footer>
    </div>
  );
}
