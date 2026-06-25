import { createFileRoute, redirect } from "@tanstack/react-router";

// The board is the default view.
export const Route = createFileRoute("/")({
  beforeLoad: () => {
    throw redirect({ to: "/board", replace: true });
  },
});
