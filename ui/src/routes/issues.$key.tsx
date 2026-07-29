import { createFileRoute } from "@tanstack/react-router";
import { IssuePage } from "~/components/IssuePage";
import { AppError } from "~/components/AppError";
import { pageHead } from "~/lib/page-title";

// One tracker issue: its order's header, workpad and latest agent feed.
export const Route = createFileRoute("/issues/$key")({
  head: ({ params }) => pageHead(params.key),
  component: IssuePage,
  errorComponent: AppError,
});
