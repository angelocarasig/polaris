import { createFileRoute } from "@tanstack/react-router";
import { Dashboard } from "~/components/Dashboard";
import { pageHead } from "~/lib/page-title";

export const Route = createFileRoute("/dashboard")({
  head: () => pageHead("Dashboard"),
  component: Dashboard,
});
