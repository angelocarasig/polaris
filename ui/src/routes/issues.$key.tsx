import { createFileRoute } from "@tanstack/react-router";
import { IssuePage } from "~/components/IssuePage";
import { AppError } from "~/components/AppError";

// One tracker issue: its order's header, workpad and latest agent feed.
export const Route = createFileRoute("/issues/$key")({
  component: IssuePage,
  errorComponent: AppError,
});
