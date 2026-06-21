import { act, fireEvent, render, screen, within } from "@testing-library/react";
import {
  Outlet,
  RouterProvider,
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
} from "@tanstack/react-router";
import { useSyncExternalStore } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ReviewList } from "./ReviewList";
import { validateReviewSearch } from "~/lib/reviews";
import { buildDelivery, buildOrder, buildSnapshot, buildStage } from "~/test-utils";
import type { Order } from "~/client";

let mockSnapshot = buildSnapshot();
let mockDiff = "";
let mockTruncated = false;
// The snapshot is an external store, so replacing it re-renders like a live
// snapshot update.
const snapshotListeners = new Set<() => void>();
function setSnapshot(next: typeof mockSnapshot) {
  mockSnapshot = next;
  for (const listener of snapshotListeners) {
    listener();
  }
}
function subscribeSnapshot(listener: () => void) {
  snapshotListeners.add(listener);
  return () => snapshotListeners.delete(listener);
}
const mockMutate = vi.fn();
const mockUseReviewDiff = vi.fn();

vi.mock("~/client", async () => {
  const actual = await vi.importActual("~/client");
  return {
    ...(actual as Record<string, unknown>),
    useSuspenseSnapshot: () => ({
      data: useSyncExternalStore(subscribeSnapshot, () => mockSnapshot),
    }),
    useSendControl: () => ({ mutate: mockMutate, isPending: false }),
    useReviewDiff: (...args: unknown[]) => {
      mockUseReviewDiff(...args);
      return {
        data: { diff: mockDiff, truncated: mockTruncated },
        isLoading: false,
        error: null,
      };
    },
  };
});

const LOGIN_DIFF = [
  "diff --git a/login.go b/login.go",
  "new file mode 100644",
  "--- /dev/null",
  "+++ b/login.go",
  "@@ -0,0 +1,2 @@",
  "+package login",
  "+",
  "diff --git a/README.md b/README.md",
  "--- a/README.md",
  "+++ b/README.md",
  "@@ -1 +1 @@",
  "-# Old",
  "+# New",
  "",
].join("\n");

function inReview(id: string, key: string, title: string): Order {
  return buildOrder({
    id,
    title,
    status: "in_review",
    rationale: `Why ${title}`,
    stages: [buildStage({ status: "completed" })],
    delivery: buildDelivery({
      issue: { key, title, state: "in_review" },
      pr: { number: 7, url: "https://github.com/x/y/pull/7", draft: false },
    }),
  });
}

// renderAt mounts the review page in a memory router at url, so tabs and
// order selection go through real search params.
async function renderAt(url: string) {
  const root = createRootRoute({ component: Outlet });
  const reviews = createRoute({
    getParentRoute: () => root,
    path: "/reviews",
    validateSearch: validateReviewSearch,
    component: ReviewList,
  });
  const router = createRouter({
    routeTree: root.addChildren([reviews]),
    history: createMemoryHistory({ initialEntries: [url] }),
  });
  const view = render(<RouterProvider router={router} />);
  await router.load();
  return { router, view };
}

describe("ReviewList", () => {
  beforeEach(() => {
    mockMutate.mockReset();
    mockUseReviewDiff.mockReset();
    mockSnapshot = buildSnapshot();
    mockDiff = "";
    mockTruncated = false;
  });

  it("lists only orders in review from the delivery view", async () => {
    mockSnapshot = buildSnapshot({
      orders: [
        inReview("o-1", "ENG-1", "Show login errors"),
        buildOrder({ id: "o-active", status: "active" }),
        // In review without delivery data is not a PR to review.
        buildOrder({ id: "o-bare", status: "in_review" }),
      ],
    });

    await renderAt("/reviews");

    expect(
      await screen.findByRole("heading", { level: 1, name: "Show login errors" }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("tablist", { name: "Orders in review" })).not.toBeInTheDocument();
  });

  it("shows an empty state with nothing in review", async () => {
    mockSnapshot = buildSnapshot({ orders: [buildOrder({ status: "active" })] });

    await renderAt("/reviews");

    expect(await screen.findByText(/Nothing to review/)).toBeInTheDocument();
  });

  it("opens the conversation under the header by default", async () => {
    mockSnapshot = buildSnapshot({ orders: [inReview("o-1", "ENG-1", "First")] });

    await renderAt("/reviews");

    const conversation = await screen.findByRole("tab", { name: "Conversation" });
    expect(conversation).toHaveAttribute("aria-selected", "true");
    const panel = screen.getByRole("tabpanel");
    expect(within(panel).getByRole("region", { name: "Summary" })).toHaveTextContent("Why First");
  });

  it("switches tabs through the search params", async () => {
    mockDiff = LOGIN_DIFF;
    mockSnapshot = buildSnapshot({ orders: [inReview("o-1", "ENG-1", "First")] });

    const { router } = await renderAt("/reviews");

    const files = await screen.findByRole("tab", { name: /Files changed/ });
    // The count comes from the parsed diff, fetched for either tab.
    expect(files).toHaveTextContent("2");
    fireEvent.click(files);

    expect(await screen.findByRole("navigation", { name: "Changed files" })).toBeInTheDocument();
    expect(router.state.location.search).toEqual({ order: "o-1", tab: "files" });
    expect(screen.getByRole("region", { name: "login.go" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "README.md" })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Summary" })).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("tab", { name: "Conversation" }));

    expect(await screen.findByRole("region", { name: "Summary" })).toBeInTheDocument();
    expect(router.state.location.search).toEqual({ order: "o-1", tab: "conversation" });
  });

  it("shows a banner when the server truncated the diff", async () => {
    mockDiff = LOGIN_DIFF;
    mockTruncated = true;
    mockSnapshot = buildSnapshot({ orders: [inReview("o-1", "ENG-1", "First")] });

    await renderAt("/reviews?tab=files");

    expect(await screen.findByRole("note")).toHaveTextContent("Diff truncated at 5 MB");
  });

  it("shows no truncation banner for a whole diff", async () => {
    mockDiff = LOGIN_DIFF;
    mockSnapshot = buildSnapshot({ orders: [inReview("o-1", "ENG-1", "First")] });

    await renderAt("/reviews?tab=files");

    expect(await screen.findByRole("navigation", { name: "Changed files" })).toBeInTheDocument();
    expect(screen.queryByRole("note")).not.toBeInTheDocument();
  });

  it("opens the order and tab the URL names", async () => {
    mockSnapshot = buildSnapshot({
      orders: [inReview("o-1", "ENG-1", "First"), inReview("o-2", "ENG-2", "Second")],
    });

    await renderAt("/reviews?order=o-2&tab=files");

    expect(await screen.findByRole("heading", { level: 1, name: "Second" })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: /Files changed/ })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(mockUseReviewDiff).toHaveBeenCalledWith(
      "o-2",
      expect.objectContaining({ head_sha: expect.any(String) }),
    );
  });

  it("ignores an unknown tab", async () => {
    mockSnapshot = buildSnapshot({ orders: [inReview("o-1", "ENG-1", "First")] });

    await renderAt("/reviews?tab=commits");

    expect(await screen.findByRole("tab", { name: "Conversation" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
  });

  it("selects orders through the URL and falls back when one leaves review", async () => {
    const first = inReview("o-1", "ENG-1", "First");
    const second = inReview("o-2", "ENG-2", "Second");
    mockSnapshot = buildSnapshot({ orders: [first, second] });

    const { router } = await renderAt("/reviews?tab=files");
    fireEvent.click(await screen.findByRole("tab", { name: "ENG-2" }));

    expect(await screen.findByRole("heading", { level: 1, name: "Second" })).toBeInTheDocument();
    // Switching orders keeps the open tab.
    expect(router.state.location.search).toEqual({ order: "o-2", tab: "files" });

    act(() => setSnapshot(buildSnapshot({ orders: [first] })));

    expect(await screen.findByRole("heading", { level: 1, name: "First" })).toBeInTheDocument();
  });

  it("approves with the new review action", async () => {
    mockSnapshot = buildSnapshot({ orders: [inReview("o-1", "ENG-1", "First")] });

    await renderAt("/reviews");
    fireEvent.click(await screen.findByRole("button", { name: "Approve" }));

    expect(mockMutate).toHaveBeenCalledWith(
      { action: "review-approve", order_id: "o-1", value: "1" },
      expect.anything(),
    );
  });
});
