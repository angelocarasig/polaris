import { createFileRoute } from "@tanstack/react-router";
import { AppLayout } from "~/components/AppLayout";
import { AppError } from "~/components/AppError";
import { pageHead } from "~/lib/page-title";

export const Route = createFileRoute("/actor/$id")({
  head: () => pageHead("Agent"),
  component: AppLayout,
  errorComponent: AppError,
});
