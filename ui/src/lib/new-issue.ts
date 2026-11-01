import type { ControlCommand, IssueCreateView, TrackerView } from "~/client";

// The tracker's limits on a new issue, as tracker.NormalizeCreate checks
// them on the server. Lengths count characters (code points), as Go counts
// runes.
export const TITLE_MAX = 256;
export const DESCRIPTION_MAX = 10_000;
export const LABELS_MAX = 10;
export const LABEL_MAX = 64;

// A local label becomes a #tag in todos.md, which only holds these.
const LOCAL_LABEL = /^[A-Za-z0-9_-]+$/;

// Priorities follow Linear: 0 is none, 1 urgent to 4 low.
export const PRIORITIES = [
  { value: 0, label: "None" },
  { value: 1, label: "Urgent" },
  { value: 2, label: "High" },
  { value: 3, label: "Medium" },
  { value: 4, label: "Low" },
] as const;
export type Priority = (typeof PRIORITIES)[number]["value"];

export interface IssueDraft {
  title: string;
  description: string;
  labels: string[];
  priority: Priority;
  // raisePR off files the issue with HOLD_PR_LABEL, so its order keeps the
  // work local until the PR is raised from the issue page.
  raisePR: boolean;
}

// HOLD_PR_LABEL is the label that starts an issue's order with its PR held.
export const HOLD_PR_LABEL = "no-pr";

export const EMPTY_DRAFT: IssueDraft = {
  title: "",
  description: "",
  labels: [],
  priority: 0,
  raisePR: true,
};

export function charCount(text: string): number {
  return [...text].length;
}

// oneLine collapses whitespace, line breaks included, as the server does: a
// title is always one line.
export function oneLine(text: string): string {
  return text.trim().split(/\s+/u).filter(Boolean).join(" ");
}

export function isLinear(tracker: TrackerView): boolean {
  return tracker.provider === "linear";
}

// optInLabel is the label every new issue carries so the loop picks it up,
// or null when the tracker takes every issue (local).
export function optInLabel(tracker: TrackerView): string | null {
  return isLinear(tracker) && tracker.label ? tracker.label : null;
}

function sameLabel(a: string, b: string): boolean {
  return a.toLowerCase() === b.toLowerCase();
}

// labelError says why label can't be added to labels, or null.
export function labelError(label: string, labels: string[], tracker: TrackerView): string | null {
  const name = label.trim();
  if (!name) {
    return null;
  }
  if (charCount(name) > LABEL_MAX) {
    return `Labels are at most ${LABEL_MAX} characters`;
  }
  const locked = optInLabel(tracker);
  if (labels.some((l) => sameLabel(l, name)) || (locked && sameLabel(locked, name))) {
    return `“${name}” is already on the issue`;
  }
  if (labels.length >= LABELS_MAX) {
    return `At most ${LABELS_MAX} labels`;
  }
  if (!isLinear(tracker) && !LOCAL_LABEL.test(name)) {
    return "Local labels use letters, digits, - and _";
  }
  return null;
}

export type DraftErrors = Partial<Record<"title" | "description", string>>;

// validateDraft mirrors the server's checks, so the dialog refuses what the
// server would before sending it.
export function validateDraft(draft: IssueDraft): DraftErrors {
  const errors: DraftErrors = {};
  const title = oneLine(draft.title);
  if (!title) {
    errors.title = "Give the issue a title";
  } else if (charCount(title) > TITLE_MAX) {
    errors.title = `Titles are at most ${TITLE_MAX} characters`;
  }
  if (charCount(draft.description.trim()) > DESCRIPTION_MAX) {
    errors.description = `Descriptions are at most ${DESCRIPTION_MAX.toLocaleString("en-US")} characters`;
  }
  return errors;
}

// createCommand is the issue-create control for a draft. The opt-in label
// is not sent: the tracker always adds it.
export function createCommand(requestId: string, draft: IssueDraft, tracker: TrackerView) {
  const description = draft.description.trim();
  const labels =
    draft.raisePR || draft.labels.includes(HOLD_PR_LABEL)
      ? draft.labels
      : [...draft.labels, HOLD_PR_LABEL];
  const command: ControlCommand = {
    id: requestId,
    action: "issue-create",
    title: oneLine(draft.title),
    ...(description && { description }),
    ...(labels.length > 0 && { labels }),
    ...(isLinear(tracker) && draft.priority > 0 && { priority: draft.priority }),
  };
  return command;
}

export function newRequestId(): string {
  return `issue-${crypto.randomUUID()}`;
}

export function findCreate(
  creates: readonly IssueCreateView[],
  requestId: string,
): IssueCreateView | undefined {
  return creates.find((c) => c.request_id === requestId);
}
