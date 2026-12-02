import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import {
  Outlet,
  RouterProvider,
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
} from "@tanstack/react-router";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { Board } from "./Board";
import { NewIssueProvider } from "./NewIssueDialog";
import { validateReviewSearch } from "~/lib/reviews";
import {
  buildAgent,
  buildDelivery,
  buildOrder,
  buildProofItem,
  buildSnapshot,
  buildStage,
} from "~/test-utils";
import type { Snapshot } from "~/client";

const mockMutate = vi.fn();
let mockSnapshot: Snapshot = buildSnapshot();

vi.mock("~/client", async () => {
  const actual = await vi.importActual("~/client");
  return {
    ...(actual as Record<string, unknown>),
    useSuspenseSnapshot: () => ({ data: mockSnapshot }),
    useSendControl: () => ({ mutate: mockMutate, isPending: false }),
  };
});

const NOW = "2026-11-29T09:00:00Z";

function boardSnapshot(): Snapshot {
  return buildSnapshot({
    updated_at: NOW,
    backlog: [
      {
        key: "ENG-10",
        title: "Add dark mode",
        state: "todo",
        labels: ["polaris", "ui"],
        priority: 2,
        blocked_by: ["ENG-7"],
        url: "https://linear.app/x/ENG-10",
      },
    ],
    orders: [
      buildOrder({
        id: "ENG-7",
        status: "active",
        stages: [
          buildStage({ task_key: "execute", status: "completed", session_id: "s-exec" }),
          buildStage({
            task_key: "verify-ios",
            status: "running",
            kind: "proof",
            session_id: "s-verify",
          }),
        ],
        delivery: buildDelivery({
          issue: { key: "ENG-7", title: "Add login", state: "in_progress" },
          pr: { number: 42, url: "https://github.com/x/y/pull/42", draft: true },
          proof: [
            buildProofItem({ id: "old", kind: "screenshot", url: "/api/proof/ENG-7/old.png" }),
            buildProofItem({
              id: "new",
              kind: "screenshot",
              title: "Login screen",
              url: "/api/proof/ENG-7/new.png",
            }),
          ],
        }),
      }),
      buildOrder({
        id: "ENG-8",
        status: "in_review",
        stages: [buildStage({ task_key: "docs", status: "completed" })],
        delivery: buildDelivery({
          issue: { key: "ENG-8", title: "Fix logout", state: "in_review" },
          pr: { number: 43, url: "https://github.com/x/y/pull/43", draft: false },
          review_round: 2,
        }),
      }),
      buildOrder({
        id: "ENG-9",
        status: "landing",
        stages: [buildStage({ task_key: "land", status: "running", kind: "land" })],
        delivery: buildDelivery({
          issue: { key: "ENG-9", title: "Bump deps", state: "merging" },
        }),
      }),
      buildOrder({
        id: "ENG-5",
        status: "completed",
        completed_at: "2026-11-29T04:00:00Z",
        stages: [buildStage({ task_key: "land", status: "completed", kind: "land" })],
        delivery: buildDelivery({ issue: { key: "ENG-5", title: "Ship it", state: "done" } }),
      }),
      buildOrder({
        id: "ENG-6",
        status: "failed",
        stages: [buildStage({ task_key: "execute", status: "failed" })],
        delivery: buildDelivery({ issue: { key: "ENG-6", title: "Broken", state: "in_progress" } }),
      }),
      buildOrder({ id: "schedule", status: "active", title: "Schedule" }),
    ],
  });
}

async function renderBoard(snapshot: Snapshot) {
  mockSnapshot = snapshot;
  const root = createRootRoute({
    component: () => (
      <NewIssueProvider>
        <Outlet />
      </NewIssueProvider>
    ),
  });
  const board = createRoute({ getParentRoute: () => root, path: "/board", component: Board });
  const reviews = createRoute({
    getParentRoute: () => root,
    path: "/reviews",
    validateSearch: validateReviewSearch,
    component: () => null,
  });
  const actor = createRoute({
    getParentRoute: () => root,
    path: "/actor/$id",
    component: () => null,
  });
  const issue = createRoute({
    getParentRoute: () => root,
    path: "/issues/$key",
    component: () => null,
  });
  const router = createRouter({
    routeTree: root.addChildren([board, reviews, actor, issue]),
    history: createMemoryHistory({ initialEntries: ["/board"] }),
  });
  render(<RouterProvider router={router} />);
  await act(() => router.load());
  return router;
}

function column(name: string) {
  return within(screen.getByRole("region", { name: new RegExp(`^${name}`) }));
}

function card(name: RegExp) {
  return within(screen.getByRole("article", { name }));
}

describe("Board", () => {
  beforeEach(() => {
    mockMutate.mockReset();
  });

  it("opens the New issue dialog from the header", async () => {
    await renderBoard(boardSnapshot());

    const header = within(screen.getByRole("banner"));
    fireEvent.click(header.getByRole("button", { name: /New issue/ }));
    expect(screen.getByRole("dialog", { name: "New issue" })).toBeInTheDocument();
  });

  it("shows each issue in its tracker column", async () => {
    await renderBoard(boardSnapshot());

    expect(column("Todo").getByRole("article", { name: /ENG-10/ })).toBeInTheDocument();
    const inProgress = column("In Progress");
    expect(inProgress.getByRole("article", { name: /ENG-7/ })).toBeInTheDocument();
    expect(inProgress.getByRole("article", { name: /ENG-6/ })).toBeInTheDocument();
    expect(column("In Review").getByRole("article", { name: /ENG-8/ })).toBeInTheDocument();
    expect(column("Merging").getByRole("article", { name: /ENG-9/ })).toBeInTheDocument();
    expect(column("Done").getByRole("article", { name: /ENG-5/ })).toBeInTheDocument();
    // System orders with no delivery stay off the board.
    expect(screen.queryByRole("article", { name: /Schedule/ })).not.toBeInTheDocument();
    expect(screen.getByText("6 issues")).toBeInTheDocument();
  });

  it("shows a card's stage, kind, PR, round, thumbnail and badges", async () => {
    await renderBoard(boardSnapshot());

    const active = card(/ENG-7/);
    expect(active.getByText("verify-ios")).toBeInTheDocument();
    expect(active.getByRole("img", { name: "Running" })).toHaveClass("board-status-spinner");
    expect(active.getByRole("link", { name: /#42/ })).toHaveAttribute(
      "href",
      "https://github.com/x/y/pull/42",
    );
    expect(active.getByRole("img", { name: "Login screen" })).toHaveAttribute(
      "src",
      "/api/proof/ENG-7/new.png",
    );
    expect(active.getByRole("link", { name: "Add login" })).toHaveAttribute(
      "href",
      "/issues/ENG-7",
    );
    expect(active.getByRole("link", { name: "Feed" })).toHaveAttribute("href", "/actor/s-verify");
    expect(active.getByRole("link", { name: "Feed" }).parentElement).toHaveClass(
      "board-card-raised",
    );
    expect(active.queryByRole("link", { name: "Review" })).not.toBeInTheDocument();
    // No session has run on the failed order's stage, so no feed to open.
    expect(card(/ENG-6/).queryByRole("link", { name: "Feed" })).not.toBeInTheDocument();

    expect(card(/ENG-8/).getByText("Round 2")).toBeInTheDocument();
    expect(card(/ENG-6/).getByText("Failed")).toHaveClass("board-progress-label");
    expect(card(/ENG-6/).getByRole("img", { name: "Failed" })).toBeInTheDocument();
    expect(card(/ENG-5/).getByText("5h ago")).toBeInTheDocument();

    const todo = card(/ENG-10/);
    expect(todo.getByText("Blocked")).toHaveAttribute("title", "Blocked by ENG-7");
    // Raised above the card's stretched link, so its tooltip can show.
    expect(todo.getByText("Blocked")).toHaveClass("board-card-raised");
    expect(todo.getByText("High")).toBeInTheDocument();
    expect(todo.getByText("ui")).toBeInTheDocument();
  });

  it("shows a driven order's phase, progress and split against earlier orders", async () => {
    const snapshot = boardSnapshot();
    const earlier = buildOrder({
      id: "ENG-1",
      status: "completed",
      completed_at: "2026-11-20T10:00:00Z",
      stages: [
        buildStage({
          kind: "drive",
          status: "completed",
          started_at: "2026-11-20T09:00:00Z",
          completed_at: "2026-11-20T10:00:00Z",
        }),
      ],
      agents: [
        buildAgent({
          skill: "gather",
          status: "done",
          requested_at: "2026-11-20T09:00:00Z",
          last_activity: "2026-11-20T09:20:00Z",
        }),
      ],
      delivery: buildDelivery({ issue: { key: "ENG-1", title: "Earlier", state: "done" } }),
    });
    const driving = buildOrder({
      id: "ENG-11",
      status: "active",
      stages: [
        buildStage({ kind: "drive", status: "running", started_at: "2026-11-29T08:00:00Z" }),
      ],
      agents: [
        buildAgent({
          skill: "gather",
          role: "gatherer",
          status: "done",
          requested_at: "2026-11-29T08:00:00Z",
          last_activity: "2026-11-29T08:05:00Z",
        }),
        buildAgent({
          skill: "review-design",
          role: "reviewer",
          status: "running",
          requested_at: "2026-11-29T08:06:00Z",
        }),
      ],
      delivery: buildDelivery({ issue: { key: "ENG-11", title: "Driven", state: "in_progress" } }),
    });
    snapshot.orders = [...snapshot.orders, earlier, driving];
    await renderBoard(snapshot);

    const active = card(/ENG-11/);
    expect(active.getByText("Design")).toHaveClass("board-progress-label");
    expect(active.getByText("reviewer")).toBeInTheDocument();
    expect(active.getByRole("img", { name: "Running" })).toBeInTheDocument();
    expect(active.getByRole("progressbar", { name: "Pipeline progress" })).toBeInTheDocument();
    // Gather ended 5m in against the 20m it took before.
    expect(active.getByText("Ahead of average by").parentElement).toHaveAttribute(
      "title",
      "Gather reached in 5m, average 20m over 1 order",
    );
    // No Drive pill or stage name repeats on the card.
    expect(active.queryByText("Drive")).not.toBeInTheDocument();
  });

  it("shows Land failed only on orders that have not merged", async () => {
    const snapshot = boardSnapshot();
    snapshot.orders = snapshot.orders.map((order) =>
      (order.id === "ENG-5" || order.id === "ENG-8") && order.delivery
        ? { ...order, delivery: { ...order.delivery, last_land_error: "unaddressed_comments" } }
        : order,
    );
    await renderBoard(snapshot);

    expect(card(/ENG-8/).getByText("Land failed")).toBeInTheDocument();
    expect(card(/ENG-5/).queryByText("Land failed")).not.toBeInTheDocument();
  });

  it("warns on a completed card that merged at an unproven head", async () => {
    const snapshot = boardSnapshot();
    snapshot.orders = snapshot.orders.map((order) =>
      order.id === "ENG-5" && order.delivery
        ? { ...order, delivery: { ...order.delivery, last_land_error: "merged_untested_head" } }
        : order,
    );
    await renderBoard(snapshot);

    const done = card(/ENG-5/);
    expect(done.getByText("Unproven head")).toHaveClass("board-card-meta-warning");
    expect(done.getByText("Unproven head")).toHaveAttribute(
      "title",
      "The PR merged at a commit other than the one Polaris proved",
    );
    expect(done.queryByText("Land failed")).not.toBeInTheDocument();
  });

  it("offers Approve and Request changes only on In Review cards", async () => {
    await renderBoard(boardSnapshot());

    expect(screen.getAllByRole("button", { name: "Approve" })).toHaveLength(1);
    const review = card(/ENG-8/);
    expect(review.getByRole("link", { name: "Fix logout" })).toHaveAttribute(
      "href",
      "/issues/ENG-8",
    );
    expect(review.getByRole("link", { name: "Review" })).toHaveAttribute(
      "href",
      "/reviews?order=ENG-8",
    );
    expect(review.queryByRole("button", { name: "Close" })).not.toBeInTheDocument();

    fireEvent.click(review.getByRole("button", { name: "Approve" }));
    expect(mockMutate).toHaveBeenCalledWith(
      { action: "review-approve", order_id: "ENG-8", value: "2" },
      expect.anything(),
    );
  });

  it("opens the rework comment from an In Review card", async () => {
    await renderBoard(boardSnapshot());

    const review = card(/ENG-8/);
    fireEvent.click(review.getByRole("button", { name: "Request changes" }));
    fireEvent.change(review.getByLabelText("Comment posted on the PR"), {
      target: { value: "Handle the expired session" },
    });
    fireEvent.click(review.getByRole("button", { name: "Send for rework" }));
    expect(mockMutate).toHaveBeenCalledWith(
      {
        action: "review-rework",
        order_id: "ENG-8",
        value: "2",
        prompt: "Handle the expired session",
      },
      expect.anything(),
    );
  });

  it("links a Todo card to its issue page", async () => {
    const router = await renderBoard(boardSnapshot());

    const todo = card(/ENG-10/);
    const link = todo.getByRole("link", { name: "Add dark mode" });
    expect(link).toHaveAttribute("href", "/issues/ENG-10");
    // A backlog issue has no order, so no review or feed shortcuts.
    expect(todo.queryByRole("link", { name: "Feed" })).not.toBeInTheDocument();

    fireEvent.click(link);
    await waitFor(() => expect(router.state.location.pathname).toBe("/issues/ENG-10"));
  });

  it("says so when a column is empty", async () => {
    await renderBoard(buildSnapshot({ updated_at: NOW }));
    expect(column("Todo").getByText("No issues waiting")).toBeInTheDocument();
    expect(column("Done").getByText("Nothing finished this week")).toBeInTheDocument();
  });
});
