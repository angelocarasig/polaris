import { createFileRoute } from "@tanstack/react-router";
import { TreeView } from "~/components/TreeView";
import { pageHead } from "~/lib/page-title";

export const Route = createFileRoute("/topology")({
  head: () => pageHead("Topology"),
  component: TreeView,
});
