import { Link, useSearch } from "@tanstack/react-router";
import { useSuspenseSnapshot, useReviewDiff } from "~/client";
import { reviewOrders } from "~/lib/reviews";
import { orderCost } from "~/lib/topology";
import type { ReviewOrder, ReviewTab } from "~/lib/reviews";
import { parseDiff } from "~/lib/parseDiff";
import type { DiffFile } from "~/lib/parseDiff";
import { DiffViewer } from "./DiffViewer";
import { ReviewConversation } from "./ReviewConversation";
import { ReviewHeader } from "./ReviewHeader";

function reviewTabLabel(order: ReviewOrder): string {
  const { issue } = order.delivery;
  return issue?.key || order.title || order.id;
}

function ReviewTabs({
  order,
  tab,
  files,
}: {
  order: ReviewOrder;
  tab: ReviewTab;
  files: DiffFile[] | undefined;
}) {
  const tabs: { id: ReviewTab; label: string; count?: number }[] = [
    { id: "conversation", label: "Conversation" },
    { id: "files", label: "Files changed", count: files?.length },
  ];
  return (
    <div className="review-view-tabs" role="tablist" aria-label="Review">
      {tabs.map((t) => (
        <Link
          key={t.id}
          to="/reviews"
          search={{ order: order.id, tab: t.id }}
          role="tab"
          id={`review-tab-${t.id}`}
          aria-selected={t.id === tab}
          aria-controls="review-tab-panel"
          className={`review-view-tab ${t.id === tab ? "active" : ""}`}
        >
          {t.label}
          {t.count !== undefined && <span className="review-view-tab-count">{t.count}</span>}
        </Link>
      ))}
    </div>
  );
}

function ReviewReport({ order, tab, cost }: { order: ReviewOrder; tab: ReviewTab; cost: number }) {
  // Fetched on either tab, so Files changed can show its count.
  const { data, isLoading, error } = useReviewDiff(order.id, order.delivery);
  const files = data ? parseDiff(data.diff) : undefined;

  return (
    <main className="review-report">
      <ReviewHeader order={order} cost={cost} />
      <ReviewTabs order={order} tab={tab} files={files} />
      <div id="review-tab-panel" role="tabpanel" aria-labelledby={`review-tab-${tab}`}>
        {tab === "conversation" ? (
          <ReviewConversation order={order} />
        ) : (
          <section className="review-section review-files" aria-label="Files changed">
            <DiffViewer
              files={files ?? []}
              isLoading={isLoading}
              error={error?.message}
              truncated={data?.truncated}
              fileList
            />
          </section>
        )}
      </div>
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
  const search = useSearch({ from: "/reviews" });
  const reviews = reviewOrders(snapshot);
  const tab = search.tab ?? "conversation";

  // Open the order the URL names while it is still in review; otherwise
  // fall back to the first order waiting.
  const order = reviews.find((r) => r.id === search.order) ?? reviews[0];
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
        <div className="review-tab-bar" role="tablist" aria-label="Orders in review">
          {reviews.map((r) => (
            <Link
              key={r.id}
              to="/reviews"
              search={{ order: r.id, tab }}
              role="tab"
              aria-selected={r.id === order.id}
              className={`review-tab ${r.id === order.id ? "active" : ""}`}
            >
              {reviewTabLabel(r)}
            </Link>
          ))}
        </div>
      )}
      {/* Keyed so a sent action's waiting state stays with its order. */}
      <ReviewReport
        key={order.id}
        order={order}
        tab={tab}
        cost={orderCost(order, snapshot.session_costs)}
      />
    </div>
  );
}
