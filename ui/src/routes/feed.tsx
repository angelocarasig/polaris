import { createFileRoute } from "@tanstack/react-router";
import { AppLayout } from "~/components/AppLayout";
import { AppError } from "~/components/AppError";
import { pageHead } from "~/lib/page-title";

// The scheduler's live feed. Agent feeds live at /actor/$id.
export const Route = createFileRoute("/feed")({
  head: () => pageHead("Live Feed"),
  component: AppLayout,
  errorComponent: AppError,
});
