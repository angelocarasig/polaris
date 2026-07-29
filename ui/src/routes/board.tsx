import { createFileRoute } from "@tanstack/react-router";
import { Board } from "~/components/Board";
import { AppError } from "~/components/AppError";
import { pageHead } from "~/lib/page-title";

export const Route = createFileRoute("/board")({
  head: () => pageHead("Board"),
  component: Board,
  errorComponent: AppError,
});
