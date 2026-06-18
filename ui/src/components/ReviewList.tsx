import { useState } from "react";
import { useSuspenseSnapshot, useReviewDiff } from "~/client";
import { reviewOrders } from "~/lib/reviews";
import type { ReviewOrder } from "~/lib/reviews";
import { DiffViewer } from "./DiffViewer";
import { ReviewHeader } from "./ReviewHeader";

function reviewTabLabel(order: ReviewOrder): string {
  const { issue } = order.delivery;
  return issue?.key || order.title || order.id;
}

function ReviewReport({ order }: { order: ReviewOrder }) {
  const { data, isLoading, error } = useReviewDiff(order.id);

  return (
    <main className="review-report">
      <ReviewHeader order={order} />
      <section className="review-section">
        <h2 className="review-section-title">Generated Diff</h2>
        <DiffViewer
          diff={data?.diff ?? ""}
          stat={data?.stat ?? ""}
          isLoading={isLoading}
          error={error?.message}
        />
      </section>
    </main>
  );
}

function EmptyReviews() {
  return (
    <main className="review-report">
      <header className="feed-header">
        <div className="feed-title">Reviews</div>
      </header>
      <div className="review-empty">
        Nothing to review. Orders appear here when their PR is ready for review.
      </div>
    </main>
  );
}

export function ReviewList() {
  const { data: snapshot } = useSuspenseSnapshot();
  const reviews = reviewOrders(snapshot);
  const [selectedId, setSelectedId] = useState<string | null>(null);

  // Keep the selection while its order is still in review; otherwise fall
  // back to the first order waiting.
  const order = reviews.find((r) => r.id === selectedId) ?? reviews[0];
  if (!order) {
    return (
      <div className="flex flex-col h-full overflow-hidden">
        <EmptyReviews />
      </div>
    );
  }

  return (
    <div className="flex flex-col h-full overflow-hidden">
      {reviews.length > 1 && (
        <div className="review-tab-bar" role="tablist">
          {reviews.map((r) => (
            <button
              key={r.id}
              type="button"
              role="tab"
              aria-selected={r.id === order.id}
              className={`review-tab ${r.id === order.id ? "active" : ""}`}
              onClick={() => setSelectedId(r.id)}
            >
              {reviewTabLabel(r)}
            </button>
          ))}
        </div>
      )}
      {/* Keyed so a sent action's waiting state stays with its order. */}
      <ReviewReport key={order.id} order={order} />
    </div>
  );
}
