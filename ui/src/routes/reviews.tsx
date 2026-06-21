import { createFileRoute } from "@tanstack/react-router";
import { ReviewList } from "~/components/ReviewList";
import { AppError } from "~/components/AppError";
import { validateReviewSearch } from "~/lib/reviews";

export const Route = createFileRoute("/reviews")({
  validateSearch: validateReviewSearch,
  component: ReviewList,
  errorComponent: AppError,
});
