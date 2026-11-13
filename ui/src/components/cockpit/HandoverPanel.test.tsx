import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { useState } from "react";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { HandoverPanel, fileView } from "./HandoverPanel";
import type { HandoverView } from "./HandoverPanel";
import { buildAgent, buildDelivery, buildHandover, buildOrder, buildProofItem } from "~/test-utils";
import type { Order } from "~/client";

const mermaidRender = vi.fn(() =>
  Promise.resolve({ svg: '<svg role="img" aria-label="state chart"></svg>' }),
);
vi.mock("mermaid", () => ({ default: { initialize: vi.fn(), render: mermaidRender } }));

vi.mock("~/client", async () => {
  const actual = await vi.importActual("~/client");
  return {
    ...(actual as Record<string, unknown>),
    useProofText: () => ({ data: "Bound by asset decoding.", isLoading: false, error: null }),
  };
});

const CHART =
  "stateDiagram-v2\n  [*] --> Reading\n  Reading --> Zoomed: you pinch out; or tap twice";
const files: Record<string, string> = {
  "/api/orders/ALE-12/handover/plan": "# Plan\n\n1. Add pinch zoom",
  "/api/orders/ALE-12/agents/tutor-1/brief": "# Brief for tutor-1",
  "/api/orders/ALE-12/agents/tutor-1/report": "# Report of tutor-1",
  "/api/orders/ALE-12/agents/reviewer-1/brief": "# Brief for reviewer-1",
  "/api/orders/ALE-12/agents/reviewer-1/report": `# Design review\n\n## State chart\n\n\`\`\`mermaid\n${CHART}\n\`\`\`\n`,
};

const order = buildOrder({
  id: "ALE-12",
  agents: [
    buildAgent({ id: "tutor-1", role: "teacher", skill: "tutor" }),
    buildAgent({ id: "reviewer-1", role: "reviewer", skill: "review-design", status: "done" }),
  ],
  handover: [
    buildHandover("ALE-12", "plan"),
    buildHandover("ALE-12", "brief", "tutor-1"),
    buildHandover("ALE-12", "report", "tutor-1"),
    buildHandover("ALE-12", "brief", "reviewer-1"),
    buildHandover("ALE-12", "report", "reviewer-1"),
  ],
  delivery: buildDelivery({
    proof: [
      buildProofItem({ id: "s1", kind: "screenshot", title: "Reader open" }),
      buildProofItem({ id: "s2", kind: "screenshot", title: "Zoomed in", stale: true }),
      buildProofItem({ id: "s0", kind: "screenshot", title: "Replaced", superseded: true }),
      buildProofItem({ id: "v1", kind: "video", title: "Demo: zoom" }),
      buildProofItem({
        id: "t1",
        kind: "tests",
        title: "verify.sh: 212 passed",
        meta: { passed: 212, failed: 0 },
      }),
      buildProofItem({ id: "q1", kind: "quality", title: "Profile: zoom frame time" }),
    ],
  }),
});

function wrapper({ children }: { children: ReactNode }) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return <QueryClientProvider client={client}>{children}</QueryClientProvider>;
}

function Harness({ initial, of = order }: { initial: HandoverView; of?: Order }) {
  const [view, setView] = useState<HandoverView>(initial);
  return <HandoverPanel order={of} view={view} onView={setView} diff={<p>diff here</p>} />;
}

const tab = (name: string | RegExp) => screen.getByRole("tab", { name });

describe("HandoverPanel", () => {
  beforeEach(() => {
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string) =>
        Promise.resolve(
          url in files
            ? new Response(files[url], { status: 200 })
            : new Response("not found", { status: 404 }),
        ),
      ),
    );
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    mermaidRender.mockClear();
  });

  it("puts the tabs in the order Plan, Briefs, Reports, State, Tests, Proof, Diff", () => {
    render(<Harness initial={{ tab: "plan" }} />, { wrapper });
    expect(screen.getAllByRole("tab").map((t) => t.textContent)).toEqual([
      "Plan",
      "Briefs",
      "Reports",
      "State",
      "Tests",
      "Proof 3",
      "Diff",
    ]);
    // The driver's log is the driver's feed above the panel, not a tab.
    expect(screen.queryByRole("tab", { name: "Log" })).not.toBeInTheDocument();
  });

  it("counts the current screenshots and recordings on the Proof tab", () => {
    const bare = buildOrder({ id: "ALE-13", handover: [] });
    const { rerender } = render(<Harness initial={{ tab: "plan" }} of={bare} />, { wrapper });
    expect(tab("Proof 0")).toBeInTheDocument();
    rerender(<Harness initial={{ tab: "plan" }} />);
    expect(tab("Proof 3")).toBeInTheDocument();
  });

  it("renders the driver's plan", async () => {
    render(<Harness initial={{ tab: "plan" }} />, { wrapper });
    expect(await screen.findByRole("heading", { name: "Plan" })).toBeInTheDocument();
  });

  it("splits the agents' briefs from their reports", async () => {
    render(<Harness initial={{ tab: "briefs" }} />, { wrapper });
    expect(await screen.findByRole("heading", { name: "Brief for tutor-1" })).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Brief"), {
      target: { value: "orders/ALE-12/agents/reviewer-1/brief.md" },
    });
    expect(
      await screen.findByRole("heading", { name: "Brief for reviewer-1" }),
    ).toBeInTheDocument();
    expect(
      within(screen.getByLabelText("Brief"))
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["tutor-1", "reviewer-1"]);

    fireEvent.click(tab("Reports"));
    expect(await screen.findByRole("heading", { name: "Report of tutor-1" })).toBeInTheDocument();
    expect(screen.queryByLabelText("Brief")).not.toBeInTheDocument();
  });

  it("opens a roster file on its own tab", () => {
    expect(fileView(buildHandover("ALE-12", "brief", "tutor-1"))).toEqual({
      tab: "briefs",
      file: "orders/ALE-12/agents/tutor-1/brief.md",
    });
    expect(fileView(buildHandover("ALE-12", "report", "tutor-1"))).toEqual({
      tab: "reports",
      file: "orders/ALE-12/agents/tutor-1/report.md",
    });
  });

  it("draws the design review's state chart with its labels made safe", async () => {
    render(<Harness initial={{ tab: "state" }} />, { wrapper });
    expect(await screen.findByRole("img", { name: "state chart" })).toBeInTheDocument();
    expect(mermaidRender).toHaveBeenCalledWith(
      expect.any(String),
      "stateDiagram-v2\n  [*] --> Reading\n  Reading --> Zoomed: you pinch out#59; or tap twice",
    );
  });

  it("shows test runs and notes under Tests, screenshots and the demo under Proof", () => {
    render(<Harness initial={{ tab: "tests" }} />, { wrapper });
    const panel = () => within(screen.getByRole("tabpanel"));
    expect(panel().getByText("verify.sh: 212 passed")).toBeInTheDocument();
    expect(panel().getByText("Profile: zoom frame time")).toBeInTheDocument();
    expect(panel().queryByRole("img")).not.toBeInTheDocument();

    fireEvent.click(tab("Proof 3"));
    expect(panel().getByRole("img", { name: "Reader open" })).toBeInTheDocument();
    expect(panel().getByRole("img", { name: "Zoomed in" })).toBeInTheDocument();
    expect(panel().queryByRole("img", { name: "Replaced" })).not.toBeInTheDocument();
    expect(panel().getAllByText("Stale")).toHaveLength(1);
    expect(screen.getByRole("tabpanel").querySelector("video")).toBeInTheDocument();
    expect(panel().queryByText("verify.sh: 212 passed")).not.toBeInTheDocument();
  });

  it("shows the diff tab's content", () => {
    render(<Harness initial={{ tab: "diff" }} />, { wrapper });
    expect(screen.getByText("diff here")).toBeInTheDocument();
  });

  it("keeps the last text up while a rewritten file loads", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const ui = (o: typeof order) => (
      <QueryClientProvider client={client}>
        <HandoverPanel order={o} view={{ tab: "plan" }} onView={vi.fn()} diff={null} />
      </QueryClientProvider>
    );
    const { rerender } = render(ui(order));
    expect(await screen.findByRole("heading", { name: "Plan" })).toBeInTheDocument();

    // The driver rewrites plan.md: the snapshot's updated_at moves, and the
    // new text has not arrived yet.
    vi.stubGlobal(
      "fetch",
      vi.fn(() => new Promise<Response>(vi.fn())),
    );
    const rewritten = buildHandover("ALE-12", "plan");
    rewritten.updated_at = "2026-12-01T09:05:00Z";
    rerender(
      ui({
        ...order,
        handover: [...order.handover.filter((f) => f.kind !== "plan"), rewritten],
      }),
    );
    expect(screen.getByRole("heading", { name: "Plan" })).toBeInTheDocument();
    expect(screen.queryByText(/Loading/)).not.toBeInTheDocument();
  });

  it("moves between tabs with the arrow keys, one tab in the tab order", () => {
    render(<Harness initial={{ tab: "plan" }} />, { wrapper });
    expect(tab("Plan")).toHaveAttribute("tabindex", "0");
    expect(tab("Briefs")).toHaveAttribute("tabindex", "-1");

    tab("Plan").focus();
    fireEvent.keyDown(tab("Plan"), { key: "ArrowRight" });
    expect(tab("Briefs")).toHaveAttribute("aria-selected", "true");
    expect(tab("Briefs")).toHaveFocus();
    expect(tab("Briefs")).toHaveAttribute("tabindex", "0");
    expect(tab("Plan")).toHaveAttribute("tabindex", "-1");

    fireEvent.keyDown(tab("Briefs"), { key: "ArrowLeft" });
    fireEvent.keyDown(tab("Plan"), { key: "ArrowLeft" });
    expect(tab("Diff")).toHaveAttribute("aria-selected", "true");
    expect(tab("Diff")).toHaveFocus();
    fireEvent.keyDown(tab("Diff"), { key: "Home" });
    expect(tab("Plan")).toHaveFocus();
    fireEvent.keyDown(tab("Plan"), { key: "End" });
    expect(tab("Diff")).toHaveFocus();
  });

  it("says when a file has not been written yet", () => {
    const bare = buildOrder({ id: "ALE-13", handover: [] });
    render(<HandoverPanel order={bare} view={{ tab: "plan" }} onView={() => {}} diff={null} />, {
      wrapper,
    });
    expect(screen.getByText("The driver has not written plan.md yet.")).toBeInTheDocument();
  });
});
