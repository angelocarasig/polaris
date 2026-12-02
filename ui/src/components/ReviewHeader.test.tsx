import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ReviewHeader, UNCONFIRMED_AFTER_MS } from "./ReviewHeader";
import { buildDelivery, buildOrder, buildStage } from "~/test-utils";
import type { DeliveryView } from "~/client";
import { isReviewOrder } from "~/lib/reviews";
import type { ReviewOrder } from "~/lib/reviews";

const mockMutate = vi.fn();

vi.mock("~/client", async () => {
  const actual = await vi.importActual("~/client");
  return {
    ...(actual as Record<string, unknown>),
    useSendControl: () => ({ mutate: mockMutate, isPending: false }),
  };
});

function reviewOrder(delivery?: Partial<DeliveryView>): ReviewOrder {
  const order = buildOrder({
    id: "o-1",
    title: "order title",
    status: "in_review",
    stages: [buildStage({ status: "completed" })],
    delivery: buildDelivery({
      issue: {
        key: "ENG-1",
        title: "Show login errors",
        state: "in_review",
        url: "https://linear.app/x/issue/ENG-1",
      },
      pr: { number: 42, url: "https://github.com/x/y/pull/42", draft: false },
      ...delivery,
    }),
  });
  if (!isReviewOrder(order)) {
    throw new Error("order not in review");
  }
  return order;
}

describe("ReviewHeader", () => {
  beforeEach(() => {
    mockMutate.mockReset();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("links the issue and a ready PR", () => {
    render(<ReviewHeader order={reviewOrder()} cost={0} />);

    expect(screen.getByRole("heading", { name: "Show login errors" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "ENG-1" })).toHaveAttribute(
      "href",
      "https://linear.app/x/issue/ENG-1",
    );
    expect(screen.getByText("in review")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "#42" })).toHaveAttribute(
      "href",
      "https://github.com/x/y/pull/42",
    );
    expect(screen.getByText("Ready")).toBeInTheDocument();
    expect(screen.getByText("polaris/order-1")).toBeInTheDocument();
    expect(screen.getByText("3f2a9c1")).toBeInTheDocument();
  });

  it("marks a Linear issue and its PR in the kicker, split by a bar", () => {
    const view = render(
      <ReviewHeader
        order={reviewOrder({
          issue: {
            key: "ENG-1",
            title: "Show login errors",
            state: "in_review",
            url: "https://linear.app/x/issue/ENG-1",
            provider: "linear",
          },
        })}
        cost={0}
      />,
    );

    const kicker = view.container.querySelector(".review-header-kicker");
    expect(kicker?.querySelectorAll("svg")).toHaveLength(2);
    expect(kicker).toHaveTextContent("ENG-1|#42");
    expect(screen.getByRole("link", { name: "ENG-1" })).toHaveAttribute(
      "title",
      "Open the issue in Linear",
    );
  });

  it("shows no Linear icon for another tracker", () => {
    const view = render(<ReviewHeader order={reviewOrder()} cost={0} />);

    const issueLink = screen.getByRole("link", { name: "ENG-1" });
    expect(issueLink.querySelector("svg")).toBeNull();
    expect(view.container.querySelector(".review-header-pr svg")).not.toBeNull();
  });

  it("marks a draft PR", () => {
    render(
      <ReviewHeader
        order={reviewOrder({
          pr: { number: 42, url: "https://github.com/x/y/pull/42", draft: true },
        })}
        cost={0}
      />,
    );

    expect(screen.getByText("Draft")).toBeInTheDocument();
    expect(screen.queryByText("Ready")).not.toBeInTheDocument();
  });

  it("shows the review round and sends it with each action", () => {
    render(<ReviewHeader order={reviewOrder({ review_round: 2 })} cost={0} />);

    expect(screen.getByText("Round").nextSibling).toHaveTextContent("2");
    fireEvent.click(screen.getByRole("button", { name: "Approve" }));

    expect(mockMutate).toHaveBeenCalledWith(
      { action: "review-approve", order_id: "o-1", value: "2" },
      expect.anything(),
    );
  });

  it("shows what the order has cost", () => {
    render(<ReviewHeader order={reviewOrder()} cost={3.126} />);

    expect(screen.getByText("Cost").nextSibling).toHaveTextContent("$3.13");
  });

  it("shows the last land error", () => {
    render(<ReviewHeader order={reviewOrder({ last_land_error: "ci_failed" })} cost={0} />);

    expect(screen.getByRole("alert")).toHaveTextContent("Landing failed: ci_failed");
  });

  it("explains a merge at an unproven head as a warning, not a land failure", () => {
    render(
      <ReviewHeader order={reviewOrder({ last_land_error: "merged_untested_head" })} cost={0} />,
    );

    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.queryByText(/Landing failed/)).not.toBeInTheDocument();
    const warning = screen.getByText("Merged at an unproven head:").closest("p");
    expect(warning).toHaveClass("review-header-alert-warning");
    expect(warning).toHaveTextContent("other than the one Polaris tested and proved");
    expect(warning).not.toHaveTextContent("merged_untested_head");
  });

  it("waits for sync between the click and the snapshot", () => {
    vi.useFakeTimers();
    const view = render(<ReviewHeader order={reviewOrder()} cost={0} />);

    fireEvent.click(screen.getByRole("button", { name: "Approve" }));
    expect(screen.getByRole("status")).toHaveTextContent("Sent to tracker, waiting for sync…");
    expect(screen.queryByRole("button", { name: "Approve" })).not.toBeInTheDocument();

    // The loop recorded the action: the snapshot keeps the waiting state,
    // past the local timeout and across a reload.
    view.rerender(<ReviewHeader order={reviewOrder({ review_action: "approve" })} cost={0} />);
    act(() => {
      vi.advanceTimersByTime(UNCONFIRMED_AFTER_MS + 1);
    });
    expect(screen.getByRole("status")).toHaveTextContent("Approve · round 1");
  });

  it("stops waiting and shows the error when a review effect failed", () => {
    const view = render(<ReviewHeader order={reviewOrder()} cost={0} />);
    fireEvent.click(screen.getByRole("button", { name: "Request changes" }));
    fireEvent.change(screen.getByLabelText("Comment posted on the PR"), {
      target: { value: "Rename the flag" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Send for rework" }));
    view.rerender(<ReviewHeader order={reviewOrder({ review_action: "rework" })} cost={0} />);
    expect(screen.getByRole("status")).toHaveTextContent("Request changes · round 1");

    // The comment failed for good: the loop released the round.
    view.rerender(
      <ReviewHeader
        order={reviewOrder({ review_action_error: "rework: comment on PR #42: HTTP 502" })}
        cost={0}
      />,
    );

    expect(screen.queryByRole("status")).not.toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent(
      "The last review action failed. rework: comment on PR #42: HTTP 502",
    );
    expect(screen.getByRole("button", { name: "Request changes" })).toBeEnabled();
  });

  it("restores the waiting state from the snapshot", () => {
    render(<ReviewHeader order={reviewOrder({ review_action: "close" })} cost={0} />);

    expect(screen.getByRole("status")).toHaveTextContent("Sent to tracker, waiting for sync…");
    expect(screen.getByRole("status")).toHaveTextContent("Close · round 1");
  });

  it("stops waiting when the loop never confirms", () => {
    vi.useFakeTimers();
    render(<ReviewHeader order={reviewOrder()} cost={0} />);

    fireEvent.click(screen.getByRole("button", { name: "Approve" }));
    act(() => {
      vi.advanceTimersByTime(UNCONFIRMED_AFTER_MS + 1);
    });

    expect(screen.queryByRole("status")).not.toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent("Approve was not confirmed by the loop");
    expect(screen.getByRole("button", { name: "Approve" })).toBeEnabled();
  });

  it("requires a comment to request changes", () => {
    render(<ReviewHeader order={reviewOrder()} cost={0} />);

    fireEvent.click(screen.getByRole("button", { name: "Request changes" }));
    const send = screen.getByRole("button", { name: "Send for rework" });
    expect(send).toBeDisabled();

    fireEvent.change(screen.getByLabelText("Comment posted on the PR"), {
      target: { value: "  Rename the flag  " },
    });
    fireEvent.click(send);

    expect(mockMutate).toHaveBeenCalledWith(
      { action: "review-rework", order_id: "o-1", value: "1", prompt: "Rename the flag" },
      expect.anything(),
    );
  });

  it("confirms before closing", () => {
    render(<ReviewHeader order={reviewOrder()} cost={0} />);

    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(mockMutate).not.toHaveBeenCalled();
    expect(screen.getByText("Cancel the tracker issue and close PR #42?")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(mockMutate).toHaveBeenCalledWith(
      { action: "review-close", order_id: "o-1", value: "1" },
      expect.anything(),
    );
  });

  it("disables actions the loop would refuse", () => {
    render(<ReviewHeader order={reviewOrder({ issue: undefined, pr: undefined })} cost={0} />);

    expect(screen.getByText("No tracker issue")).toBeInTheDocument();
    expect(screen.getByText("Not opened")).toBeInTheDocument();
    for (const name of ["Approve", "Close"]) {
      expect(screen.getByRole("button", { name })).toBeDisabled();
    }
    // With no PR, the comment goes to the driver.
    expect(screen.getByRole("button", { name: "Request changes" })).toBeEnabled();
  });

  it("sends changes on a held order to its driver", () => {
    render(<ReviewHeader order={reviewOrder({ pr: undefined, hold_pr: true })} cost={0} />);
    fireEvent.click(screen.getByRole("button", { name: "Request changes" }));
    fireEvent.change(screen.getByPlaceholderText("What needs to change?"), {
      target: { value: "Zoom past 400% too" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Send for rework" }));
    expect(mockMutate).toHaveBeenCalledWith(
      { action: "review-rework", order_id: "o-1", value: "1", prompt: "Zoom past 400% too" },
      expect.anything(),
    );
  });

  it("offers a retry when publishing failed", () => {
    render(<ReviewHeader order={reviewOrder({ last_publish_error: "gh: HTTP 502" })} cost={0} />);

    expect(screen.getByRole("alert")).toHaveTextContent("Publishing the PR failed. gh: HTTP 502");
    fireEvent.click(screen.getByRole("button", { name: "Retry publish" }));

    expect(mockMutate).toHaveBeenCalledWith({ action: "retry-publish", order_id: "o-1" });
    expect(screen.getByRole("button", { name: "Retrying…" })).toBeDisabled();
  });

  it("holds a PR not yet raised, and raises it again", () => {
    const { rerender } = render(<ReviewHeader order={reviewOrder({ pr: undefined })} cost={0} />);
    const toggle = screen.getByRole("switch", { name: "Raise PR" });
    expect(toggle).toBeChecked();

    fireEvent.click(toggle);
    expect(mockMutate).toHaveBeenCalledWith(
      { action: "pr-hold", order_id: "o-1", value: "on" },
      expect.anything(),
    );

    rerender(<ReviewHeader order={reviewOrder({ pr: undefined, hold_pr: true })} cost={0} />);
    expect(screen.getByText("Held, kept local")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Approve" })).toBeDisabled();
    fireEvent.click(screen.getByRole("switch", { name: "Raise PR" }));
    expect(mockMutate).toHaveBeenLastCalledWith(
      { action: "pr-hold", order_id: "o-1", value: "off" },
      expect.anything(),
    );
  });

  it("locks the switch once the PR is raised", () => {
    render(<ReviewHeader order={reviewOrder()} cost={0} />);

    expect(screen.getByRole("switch", { name: "Raise PR" })).toBeDisabled();
  });
});
