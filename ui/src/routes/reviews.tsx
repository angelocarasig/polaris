import { createFileRoute } from "@tanstack/react-router";
import { ReviewList } from "~/components/ReviewList";
import { AppError } from "~/components/AppError";
import { validateReviewSearch } from "~/lib/reviews";
import { pageHead } from "~/lib/page-title";

export const Route = createFileRoute("/reviews")({
  validateSearch: validateReviewSearch,
  head: ({ match }) => pageHead("Reviews", match.search.order),
  component: ReviewList,
  errorComponent: AppError,
});
