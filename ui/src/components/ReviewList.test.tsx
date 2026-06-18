import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ReviewList } from "./ReviewList";
import { buildDelivery, buildOrder, buildSnapshot, buildStage } from "~/test-utils";
import type { Order } from "~/client";

let mockSnapshot = buildSnapshot();
const mockMutate = vi.fn();

vi.mock("~/client", async () => {
  const actual = await vi.importActual("~/client");
  return {
    ...(actual as Record<string, unknown>),
    useSuspenseSnapshot: () => ({ data: mockSnapshot }),
    useSendControl: () => ({ mutate: mockMutate, isPending: false }),
    useReviewDiff: () => ({ data: { diff: "", stat: "" }, isLoading: false, error: undefined }),
  };
});

function inReview(id: string, key: string, title: string): Order {
  return buildOrder({
    id,
    title,
    status: "in_review",
    stages: [buildStage({ status: "completed" })],
    delivery: buildDelivery({
      issue: { key, title, state: "in_review" },
      pr: { number: 7, url: "https://github.com/x/y/pull/7", draft: false },
    }),
  });
}

describe("ReviewList", () => {
  beforeEach(() => {
    mockMutate.mockReset();
    mockSnapshot = buildSnapshot();
  });

  it("lists only orders in review from the delivery view", () => {
    mockSnapshot = buildSnapshot({
      orders: [
        inReview("o-1", "ENG-1", "Show login errors"),
        buildOrder({ id: "o-active", status: "active" }),
        // In review without delivery data is not a PR to review.
        buildOrder({ id: "o-bare", status: "in_review" }),
      ],
    });

    render(<ReviewList />);

    expect(screen.getByRole("heading", { name: "Show login errors" })).toBeInTheDocument();
    expect(screen.queryByRole("tablist")).not.toBeInTheDocument();
  });

  it("shows an empty state with nothing in review", () => {
    mockSnapshot = buildSnapshot({ orders: [buildOrder({ status: "active" })] });

    render(<ReviewList />);

    expect(screen.getByText(/Nothing to review/)).toBeInTheDocument();
  });

  it("keeps a valid selection when reviews shrink", () => {
    const first = inReview("o-1", "ENG-1", "First");
    const second = inReview("o-2", "ENG-2", "Second");
    mockSnapshot = buildSnapshot({ orders: [first, second] });

    const view = render(<ReviewList />);
    fireEvent.click(screen.getByRole("tab", { name: "ENG-2" }));
    expect(screen.getByRole("heading", { name: "Second" })).toBeInTheDocument();

    mockSnapshot = buildSnapshot({ orders: [first] });
    view.rerender(<ReviewList />);

    expect(screen.getByRole("heading", { name: "First" })).toBeInTheDocument();
  });

  it("approves with the new review action", () => {
    mockSnapshot = buildSnapshot({ orders: [inReview("o-1", "ENG-1", "First")] });

    render(<ReviewList />);
    fireEvent.click(screen.getByRole("button", { name: "Approve" }));

    expect(mockMutate).toHaveBeenCalledWith(
      { action: "review-approve", order_id: "o-1", value: "1" },
      expect.anything(),
    );
  });
});
