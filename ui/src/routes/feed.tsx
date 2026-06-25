import { createFileRoute } from "@tanstack/react-router";
import { AppLayout } from "~/components/AppLayout";
import { AppError } from "~/components/AppError";

// The scheduler's live feed. Agent feeds live at /actor/$id.
export const Route = createFileRoute("/feed")({
  component: AppLayout,
  errorComponent: AppError,
});
