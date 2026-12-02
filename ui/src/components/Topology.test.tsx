import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, within } from "@testing-library/react";
import {
  Outlet,
  RouterProvider,
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
} from "@tanstack/react-router";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { Topology } from "./Topology";
import { buildAgent, buildDelivery, buildOrder, buildSnapshot, buildStage } from "~/test-utils";
import type { Order, Snapshot } from "~/client";

const LONG_TITLE =
  "Reader retry of a cache-skipping reload reuses the cache it was told to skip, so a stale chapter comes back after every pull to refresh";

function at(minute: number): string {
  return new Date(Date.UTC(2026, 11, 2, 9, minute)).toISOString();
}

function ticket(key: string, title: string, overrides: Partial<Order>): Order {
  return buildOrder({
    id: key,
    delivery: buildDelivery({ issue: { key, title, state: "" }, review_round: 0 }),
    ...overrides,
  });
}

// ALE-2 is in review: its auditor and code reviewer run side by side.
const running = ticket("ALE-2", LONG_TITLE, {
  status: "active",
  stages: [buildStage({ kind: "drive", status: "running", session_id: "s-drive-2" })],
  agents: [
    buildAgent({
      id: "gatherer-1",
      role: "gatherer",
      skill: "gather",
      status: "done",
      visits: [at(0)],
    }),
    buildAgent({
      id: "teacher-1",
      role: "teacher",
      skill: "tutor",
      status: "done",
      visits: [at(5)],
    }),
    buildAgent({
      id: "auditor-1",
      role: "auditor",
      skill: "audit",
      model: "claude-opus-5-5",
      status: "running",
      session_id: "s-auditor",
      visits: [at(20)],
    }),
    buildAgent({
      id: "reviewer-2",
      role: "reviewer",
      skill: "review-code",
      model: "claude-opus-5-5",
      status: "queued",
      visits: [at(20)],
    }),
  ],
});

const waiting = ticket("ALE-7", "Clean up per-frame animation timelines", { status: "pending" });

const done = ticket("ALE-4", "User reports of high thermals while using the app", {
  status: "completed",
  done: true,
  completed_at: at(90),
  stages: [buildStage({ kind: "drive", status: "completed", session_id: "s-drive-4" })],
  agents: [
    buildAgent({
      id: "teacher-1",
      role: "teacher",
      skill: "tutor",
      status: "done",
      visits: [at(0), at(40)],
    }),
    buildAgent({
      id: "auditor-1",
      role: "auditor",
      skill: "audit",
      status: "done",
      visits: [at(20)],
    }),
  ],
  delivery: buildDelivery({
    issue: { key: "ALE-4", title: "User reports of high thermals while using the app", state: "" },
    review_round: 7,
    pr: { number: 9, url: "https://github.com/o/r/pull/9", draft: false },
  }),
});

let snapshot: Snapshot = buildSnapshot();

vi.mock("~/client", async () => {
  const actual = await vi.importActual("~/client");
  return {
    ...(actual as Record<string, unknown>),
    useSuspenseSnapshot: () => ({ data: snapshot }),
  };
});

async function renderTopology() {
  const root = createRootRoute({ component: Outlet });
  const topology = createRoute({
    getParentRoute: () => root,
    path: "/topology",
    component: Topology,
  });
  const issue = createRoute({
    getParentRoute: () => root,
    path: "/issues/$key",
    component: () => <p>issue page</p>,
  });
  const actor = createRoute({
    getParentRoute: () => root,
    path: "/actor/$id",
    component: () => <p>agent feed</p>,
  });
  const feed = createRoute({
    getParentRoute: () => root,
    path: "/feed",
    component: () => <p>feed</p>,
  });
  const router = createRouter({
    routeTree: root.addChildren([topology, issue, actor, feed]),
    history: createMemoryHistory({ initialEntries: ["/topology"] }),
  });
  const client = new QueryClient();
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
  return router;
}

function lane(key: string): HTMLElement {
  const found = document.querySelector<HTMLElement>(`[data-lane="${key}"]`);
  if (!found) {
    throw new Error(`lane ${key} not found`);
  }
  return found;
}

beforeEach(() => {
  snapshot = buildSnapshot({
    orders: [done, waiting, running],
    session_costs: { "s-drive-4": 61.69, "s-drive-2": 1.5, "s-auditor": 0.25 },
  });
});

describe("Topology", () => {
  it("groups the lanes by status, with Done folded to one line each", async () => {
    await renderTopology();
    const groups = screen.getAllByRole("region").map((region) => region.getAttribute("aria-label"));
    expect(groups).toEqual(["Running", "Waiting for a driver", "Done"]);

    const folded = lane("ALE-4");
    expect(folded).toHaveClass("topo-lane-folded");
    expect(folded).toHaveTextContent("merged · 7 review rounds · $61.69");
    expect(within(folded).queryByRole("img", { name: /back to/ })).toBeNull();

    const toggle = screen.getByRole("button", { name: "Show lanes" });
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(toggle);
    expect(screen.getByRole("button", { name: "Fold" })).toHaveAttribute("aria-expanded", "true");
    const open = lane("ALE-4");
    expect(open).not.toHaveClass("topo-lane-folded");
    expect(
      within(open).getByRole("img", { name: "No step running; Review back to Build" }),
    ).toBeInTheDocument();
    expect(open.querySelector('[data-count="Build"]')).toHaveTextContent("×2");
    expect(open.querySelector('[data-rework="Review->Build"]')).not.toBeNull();
  });

  it("shows each ticket's key, full title, driver and cost", async () => {
    await renderTopology();
    const live = lane("ALE-2");
    expect(within(live).getByText(LONG_TITLE)).toBeInTheDocument();
    expect(live.textContent).not.toContain("…");
    expect(live).toHaveTextContent("ALE-2");
    expect(live).toHaveTextContent("$1.75 so far");
    expect(within(live).getByRole("img", { name: "driver running" })).toBeInTheDocument();
    expect(within(lane("ALE-7")).getByText("no driver yet")).toBeInTheDocument();
  });

  it("opens the current step with a box per live agent", async () => {
    await renderTopology();
    const live = lane("ALE-2");
    expect(within(live).getByRole("img", { name: "At Review" })).toBeInTheDocument();
    expect(live.querySelector('[data-step="Review"]')).toHaveAttribute("data-state", "current");
    expect(live.querySelector('[data-step="Build"]')).toHaveAttribute("data-state", "done");
    expect(live.querySelector('[data-step="Design"]')).toHaveAttribute("data-state", "todo");

    const auditor = within(live).getByRole("link", { name: "auditor-1 feed" });
    expect(auditor).toHaveTextContent("auditor · opus-5-5");
    expect(within(auditor).getByRole("img", { name: "running" })).toBeInTheDocument();
    const reviewer = within(live).getByText("reviewer-2").closest(".topo-agent");
    expect(reviewer).toHaveTextContent("reviewer · opus-5-5");
    expect(
      within(reviewer as HTMLElement).getByRole("img", { name: "waiting" }),
    ).toBeInTheDocument();
    // Parallel agents share one row under their station.
    expect(auditor.parentElement).toBe(reviewer?.parentElement);
  });

  it("opens the issue page from a lane", async () => {
    const router = await renderTopology();
    fireEvent.click(within(lane("ALE-2")).getByRole("link", { name: /ALE-2/ }));
    expect(await screen.findByText("issue page")).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/issues/ALE-2");
  });

  it("opens an agent's feed from its box", async () => {
    const router = await renderTopology();
    fireEvent.click(screen.getByRole("link", { name: "auditor-1 feed" }));
    expect(await screen.findByText("agent feed")).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/actor/s-auditor");
  });
});

// strayBodyChildren is what <body> holds besides the app's root.
function strayBodyChildren(): string[] {
  return [...document.body.children]
    .filter((child) => child.id !== "root")
    .map((child) => child.outerHTML.slice(0, 120));
}

// The app fills the viewport and only its columns scroll; see
// IssuePage.document.test.tsx. The lanes scroll in their own box, and the
// page leaves nothing in <body> besides the app's root.
describe("the topology leaves nothing under the app", () => {
  it("scrolls the lanes in their own box, folded and open", async () => {
    await renderTopology();
    const scroll = document.querySelector(".topology-scroll");
    expect(scroll?.closest(".topology")).not.toBeNull();
    expect(scroll?.querySelector("[data-lane]")).not.toBeNull();
    expect(strayBodyChildren()).toEqual([]);
    fireEvent.click(screen.getByRole("button", { name: "Show lanes" }));
    expect(strayBodyChildren()).toEqual([]);
  });
});
