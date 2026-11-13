import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen } from "@testing-library/react";
import {
  Outlet,
  RouterProvider,
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
} from "@tanstack/react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { IssuePage } from "./IssuePage";
import {
  buildAgent,
  buildDelivery,
  buildHandover,
  buildOrder,
  buildProofItem,
  buildSnapshot,
} from "~/test-utils";
import type { Order, Snapshot } from "~/client";

// The app fills the viewport and only its columns scroll. Anything a page
// leaves in <body> besides the app's root sits under it and makes the
// document taller than the window: the whole page then scrolls, blank
// below the app. This renders the order page through the tabs that draw
// with third-party code (mermaid's state chart, the proof's media) and
// checks <body> holds only the root.

const PASSING = "stateDiagram-v2\n  [*] --> Reading\n  Reading --> Zoomed: you pinch out";
const FAILING = "stateDiagram-v2\n  Reading --> --> Zoomed";

// chartOrder is an order whose design review reported a state chart, the
// one in reports below, and left proof.
function chartOrder(key: string): Order {
  return buildOrder({
    id: key,
    agents: [buildAgent({ id: "reviewer-1", skill: "review-design", status: "done" })],
    handover: [buildHandover(key, "report", "reviewer-1")],
    delivery: buildDelivery({
      issue: { key, title: `Chart ${key}`, state: "in_progress" },
      proof: [
        buildProofItem({ id: "s1", kind: "screenshot", title: "Reader open" }),
        buildProofItem({ id: "v1", kind: "video", title: "Demo: zoom" }),
        buildProofItem({ id: "t1", kind: "tests", title: "212 passed" }),
      ],
    }),
  });
}

const snapshot: Snapshot = buildSnapshot({
  orders: [chartOrder("ALE-1"), chartOrder("ALE-2")],
});
const reports: Record<string, string> = {
  "/api/orders/ALE-1/agents/reviewer-1/report": `# Design review\n\n\`\`\`mermaid\n${PASSING}\n\`\`\`\n`,
  "/api/orders/ALE-2/agents/reviewer-1/report": `# Design review\n\n\`\`\`mermaid\n${FAILING}\n\`\`\`\n`,
};

vi.mock("~/client", async () => {
  const actual = await vi.importActual("~/client");
  return {
    ...(actual as Record<string, unknown>),
    useSuspenseSnapshot: () => ({ data: snapshot }),
    useSendControl: () => ({ mutate: vi.fn(), isPending: false }),
    useSessionEvents: () => ({ data: [] }),
  };
});

// jsdom has no layout; mermaid measures its labels with these.
function stubSvgLayout() {
  const proto = globalThis.SVGElement.prototype as SVGElement & {
    getBBox?: () => DOMRect;
    getComputedTextLength?: () => number;
  };
  proto.getBBox = () => new DOMRect(0, 0, 80, 16);
  proto.getComputedTextLength = () => 80;
}

async function renderIssue(key: string) {
  const root = createRootRoute({ component: Outlet });
  const issue = createRoute({
    getParentRoute: () => root,
    path: "/issues/$key",
    component: IssuePage,
  });
  const router = createRouter({
    routeTree: root.addChildren([issue]),
    history: createMemoryHistory({ initialEntries: [`/issues/${key}`] }),
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  // The app's root, as index.html has it.
  const container = document.createElement("div");
  container.id = "root";
  document.body.append(container);
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
    { container },
  );
  await act(() => router.load());
}

// strayBodyChildren is what <body> holds besides the app's root.
function strayBodyChildren(): string[] {
  return [...document.body.children]
    .filter((child) => child.id !== "root")
    .map((child) => child.outerHTML.slice(0, 120));
}

describe("the order page leaves nothing under the app", () => {
  beforeEach(() => {
    stubSvgLayout();
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string) =>
        Promise.resolve(
          url in reports
            ? new Response(reports[url], { status: 200 })
            : new Response("not found", { status: 404 }),
        ),
      ),
    );
  });
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("draws a chart that parses, then shows the proof", async () => {
    await renderIssue("ALE-1");
    fireEvent.click(screen.getByRole("tab", { name: "State" }));
    const chart = await screen.findByRole("img", { name: "state chart" }, { timeout: 5000 });
    expect(chart).toBeVisible();
    expect(strayBodyChildren()).toEqual([]);

    // Full screen is the one portal: fixed over the window while open.
    fireEvent.click(screen.getByRole("button", { name: "Full screen" }));
    expect(strayBodyChildren()).toEqual([
      expect.stringContaining('<div class="state-chart-overlay" role="dialog"'),
    ]);
    fireEvent.keyDown(document, { key: "Escape" });
    expect(strayBodyChildren()).toEqual([]);

    fireEvent.click(screen.getByRole("tab", { name: /^Proof/ }));
    expect(await screen.findByText("Reader open")).toBeInTheDocument();
    expect(strayBodyChildren()).toEqual([]);
  });

  it("shows a chart that fails as written, then shows the proof", async () => {
    await renderIssue("ALE-2");
    fireEvent.click(screen.getByRole("tab", { name: "State" }));
    expect(await screen.findByRole("alert", {}, { timeout: 5000 })).toHaveTextContent(
      /does not parse/,
    );
    expect(strayBodyChildren()).toEqual([]);

    fireEvent.click(screen.getByRole("tab", { name: /^Proof/ }));
    expect(await screen.findByText("Reader open")).toBeInTheDocument();
    expect(strayBodyChildren()).toEqual([]);
  });
});
