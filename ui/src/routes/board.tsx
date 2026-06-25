import { createFileRoute } from "@tanstack/react-router";
import { Board } from "~/components/Board";
import { AppError } from "~/components/AppError";

export const Route = createFileRoute("/board")({
  component: Board,
  errorComponent: AppError,
});
