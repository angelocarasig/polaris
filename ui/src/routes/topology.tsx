import { createFileRoute } from "@tanstack/react-router";
import { Topology } from "~/components/Topology";
import { pageHead } from "~/lib/page-title";

export const Route = createFileRoute("/topology")({
  head: () => pageHead("Topology"),
  component: Topology,
});
