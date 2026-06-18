import type { ReviewOrder } from "~/lib/reviews";
import { ReviewActions } from "./ReviewHeader";

// ReviewBanner sits under an agent's feed when the order it worked on is in
// review, with the same actions as the review page.
export function ReviewBanner({ order }: { order: ReviewOrder }) {
  const { issue, pr, review_round: round } = order.delivery;
  const parts = [issue?.key, pr ? `PR #${pr.number}` : null, `round ${round}`].filter(Boolean);

  return (
    <div className="review-banner">
      <div className="review-banner-heading">
        <span className="review-banner-label">Ready for review</span>
        <span className="review-banner-meta">{parts.join(" · ")}</span>
      </div>
      <ReviewActions order={order} />
    </div>
  );
}
