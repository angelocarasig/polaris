import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import {
  Outlet,
  RouterProvider,
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  useParams,
} from "@tanstack/react-router";
import { useSyncExternalStore } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { AgentFeed } from "./AgentFeed";
import { IssuePage } from "./IssuePage";
import { validateReviewSearch } from "~/lib/reviews";
import {
  buildALE9Order,
  buildDelivery,
  buildOrder,
  buildProofItem,
  buildSession,
  buildSnapshot,
  buildStage,
} from "~/test-utils";
import type { Snapshot } from "~/client";

let mockSnapshot: Snapshot = buildSnapshot();
const mockMutate = vi.fn();
// pushSnapshot stands in for the websocket: the page re-renders with a new
// snapshot, as when the server sends one.
const snapshotListeners = new Set<() => void>();
function pushSnapshot(next: Snapshot) {
  mockSnapshot = next;
  act(() => {
    for (const notify of snapshotListeners) {
      notify();
    }
  });
}
function subscribeSnapshot(notify: () => void) {
  snapshotListeners.add(notify);
  return () => snapshotListeners.delete(notify);
}

vi.mock("~/client", async () => {
  const actual = await vi.importActual("~/client");
  return {
    ...(actual as Record<string, unknown>),
    useSuspenseSnapshot: () => ({
      data: useSyncExternalStore(subscribeSnapshot, () => mockSnapshot),
    }),
    useSendControl: () => ({ mutate: mockMutate, isPending: false }),
    useSessionEvents: () => ({ data: [] }),
  };
});

const NOW = "2026-11-29T09:00:00Z";

function issueSnapshot(): Snapshot {
  return buildSnapshot({
    updated_at: NOW,
    sessions: [
      buildSession({ id: "s-exec", display_name: "execute agent", task_key: "execute" }),
      buildSession({ id: "s-docs", display_name: "docs agent", task_key: "docs" }),
    ],
    backlog: [
      {
        key: "ENG-10",
        title: "Add dark mode",
        state: "todo",
        labels: ["ui"],
        priority: 2,
        blocked_by: ["ENG-7"],
      },
    ],
    orders: [
      buildOrder({
        id: "ENG-7",
        status: "active",
        stages: [
          buildStage({
            task_key: "execute",
            status: "running",
            session_id: "s-exec",
            started_at: "2026-11-29T08:50:00Z",
          }),
          buildStage({ task_key: "docs", status: "pending" }),
        ],
        delivery: buildDelivery({
          issue: { key: "ENG-7", title: "Add login", state: "in_progress" },
          pr: { number: 42, url: "https://github.com/x/y/pull/42", draft: true },
        }),
      }),
      buildOrder({
        id: "ENG-8",
        status: "in_review",
        stages: [buildStage({ task_key: "docs", status: "completed", session_id: "s-docs" })],
        delivery: buildDelivery({
          issue: { key: "ENG-8", title: "Fix logout", state: "in_review" },
          pr: { number: 43, url: "https://github.com/x/y/pull/43", draft: false },
        }),
      }),
      buildOrder({
        id: "ENG-4",
        status: "cancelled",
        stages: [buildStage({ task_key: "execute", status: "cancelled" })],
        delivery: buildDelivery({ issue: { key: "ENG-4", title: "Dropped", state: "cancelled" } }),
      }),
    ],
  });
}

function ActorFeed() {
  const { id } = useParams({ strict: false });
  return id ? <AgentFeed sessionId={id} /> : null;
}

async function renderAt(path: string) {
  const root = createRootRoute({ component: Outlet });
  const issue = createRoute({
    getParentRoute: () => root,
    path: "/issues/$key",
    component: IssuePage,
  });
  const actor = createRoute({
    getParentRoute: () => root,
    path: "/actor/$id",
    component: ActorFeed,
  });
  const board = createRoute({ getParentRoute: () => root, path: "/board", component: () => null });
  const reviews = createRoute({
    getParentRoute: () => root,
    path: "/reviews",
    validateSearch: validateReviewSearch,
    component: () => null,
  });
  const router = createRouter({
    routeTree: root.addChildren([issue, reviews, board, actor]),
    history: createMemoryHistory({ initialEntries: [path] }),
  });
  render(<RouterProvider router={router} />);
  await act(() => router.load());
  return router;
}

function renderIssue(key: string) {
  return renderAt(`/issues/${key}`);
}

describe("IssuePage", () => {
  beforeEach(() => {
    mockSnapshot = issueSnapshot();
    mockMutate.mockReset();
  });

  it("shows an active issue's header, workpad and latest agent feed", async () => {
    await renderIssue("ENG-7");

    const crumbs = within(screen.getByRole("navigation", { name: "Breadcrumb" }));
    expect(crumbs.getByRole("link", { name: "Board" })).toHaveAttribute("href", "/board");
    expect(crumbs.getByText("In Progress")).toBeInTheDocument();

    expect(screen.getByRole("heading", { level: 1, name: "Add login" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "#42" })).toHaveAttribute(
      "href",
      "https://github.com/x/y/pull/42",
    );
    expect(screen.getByRole("region", { name: "Workpad" })).toBeInTheDocument();

    const feed = within(screen.getByRole("region", { name: "Latest agent feed" }));
    expect(feed.getByText("Latest agent · execute")).toBeInTheDocument();
    expect(feed.getByText("execute agent")).toBeInTheDocument();
    expect(feed.getByRole("link", { name: "Open feed" })).toHaveAttribute("href", "/actor/s-exec");
    // The page is the issue, so the embedded feed has no link back to it.
    expect(feed.queryByRole("link", { name: /ENG-7/ })).not.toBeInTheDocument();
    // Not in review: no review actions and no review link.
    expect(screen.queryByRole("button", { name: "Approve" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Open review" })).not.toBeInTheDocument();
  });

  it("links an issue in review to its review, with the actions shown once", async () => {
    await renderIssue("ENG-8");

    expect(screen.getByRole("link", { name: "Open review" })).toHaveAttribute(
      "href",
      "/reviews?order=ENG-8",
    );
    // The header carries the actions, so the embedded feed drops its banner.
    expect(screen.getAllByRole("button", { name: "Approve" })).toHaveLength(1);
    expect(screen.queryByText("Ready for review")).not.toBeInTheDocument();
  });

  it("shows a backlog issue with no order yet", async () => {
    await renderIssue("ENG-10");

    expect(screen.getByRole("heading", { level: 1, name: "Add dark mode" })).toBeInTheDocument();
    expect(screen.getByText("Blocked by ENG-7")).toBeInTheDocument();
    expect(screen.getByText("High")).toBeInTheDocument();
    expect(screen.getByText(/No order yet/)).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Workpad" })).not.toBeInTheDocument();
  });

  it("still opens an issue the board leaves off", async () => {
    await renderIssue("ENG-4");

    expect(screen.getByRole("heading", { level: 1, name: "Dropped" })).toBeInTheDocument();
    expect(screen.getByText("Order cancelled")).toBeInTheDocument();
    expect(screen.getByText(/No agent has run/)).toBeInTheDocument();
  });

  it("shows ALE-9's latest agent and one row per stage that ran", async () => {
    mockSnapshot = buildSnapshot({ updated_at: NOW, orders: [buildALE9Order()] });
    await renderIssue("ALE-9");

    const feed = within(screen.getByRole("region", { name: "Latest agent feed" }));
    expect(feed.getByText("Latest agent · reflect")).toBeInTheDocument();
    expect(feed.getByRole("link", { name: "Open feed" })).toHaveAttribute(
      "href",
      "/actor/ale-9-63474b4a-20261130-071307-c1c5a3",
    );
    expect(screen.queryByText(/No agent has run/)).not.toBeInTheDocument();

    const workpad = within(screen.getByRole("region", { name: "Workpad" }));
    expect(
      workpad.getAllByText(/./, { selector: ".workpad-name" }).map((el) => el.textContent),
    ).toEqual(["execute", "verify-ios", "test-proof", "docs", "quality", "reflect"]);
  });

  it("keeps the tab picked when a new snapshot arrives", async () => {
    const withProof = (count: number): Snapshot => {
      const snap = issueSnapshot();
      const [order, ...rest] = snap.orders;
      const proof = Array.from({ length: count }, (_, i) =>
        buildProofItem({ id: `s${i}`, kind: "screenshot", title: `Shot ${i}` }),
      );
      return {
        ...snap,
        orders: [{ ...order, delivery: buildDelivery({ ...order.delivery, proof }) }, ...rest],
      };
    };
    mockSnapshot = withProof(1);
    await renderIssue("ENG-7");

    const tabs = within(screen.getByRole("tablist", { name: "Order details" }));
    fireEvent.click(tabs.getByRole("tab", { name: "Proof 1" }));
    expect(tabs.getByRole("tab", { name: "Proof 1" })).toHaveAttribute("aria-selected", "true");

    pushSnapshot(withProof(2));
    expect(tabs.getByRole("tab", { name: "Proof 2" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("img", { name: "Shot 1" })).toBeInTheDocument();
  });

  it("goes from the issue to a stage's feed and back", async () => {
    const router = await renderIssue("ENG-7");

    fireEvent.click(screen.getByRole("link", { name: "Open feed" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/actor/s-exec"));
    const back = await screen.findByRole("link", { name: /ENG-7/ });

    fireEvent.click(back);
    await waitFor(() => expect(router.state.location.pathname).toBe("/issues/ENG-7"));
    expect(await screen.findByRole("heading", { level: 1, name: "Add login" })).toBeInTheDocument();
  });

  it("gives a system agent's feed no issue link", async () => {
    mockSnapshot = buildSnapshot({
      sessions: [buildSession({ id: "s-med", display_name: "meditate agent" })],
      orders: [
        buildOrder({
          id: "meditate",
          stages: [buildStage({ status: "running", session_id: "s-med" })],
        }),
      ],
    });
    await renderAt("/actor/s-med");

    expect(screen.getByText("meditate agent")).toBeInTheDocument();
    expect(screen.queryByRole("link")).not.toBeInTheDocument();
  });

  it("points back to the board for an unknown issue", async () => {
    await renderIssue("ENG-99");

    expect(screen.getByText(/Issue ENG-99 not found/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Back to the board" })).toHaveAttribute(
      "href",
      "/board",
    );
  });
});
