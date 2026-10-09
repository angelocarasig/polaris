import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { HandoverPanel } from "./HandoverPanel";
import type { HandoverView } from "./HandoverPanel";
import { buildAgent, buildHandover, buildOrder } from "~/test-utils";

const mermaidRender = vi.fn(() =>
  Promise.resolve({ svg: '<svg role="img" aria-label="state chart"></svg>' }),
);
vi.mock("mermaid", () => ({ default: { initialize: vi.fn(), render: mermaidRender } }));

const CHART = "stateDiagram-v2\n  [*] --> Reading\n  Reading --> Zoomed: you pinch out";
const files: Record<string, string> = {
  "/api/orders/ALE-12/handover/plan": "# Plan\n\n1. Add pinch zoom",
  "/api/orders/ALE-12/handover/log": "- 09:00 started",
  "/api/orders/ALE-12/agents/tutor-1/brief": "# Brief for tutor-1",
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
    buildHandover("ALE-12", "log"),
    buildHandover("ALE-12", "brief", "tutor-1"),
    buildHandover("ALE-12", "report", "reviewer-1"),
  ],
});

function wrapper({ children }: { children: ReactNode }) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return <QueryClientProvider client={client}>{children}</QueryClientProvider>;
}

function Harness({ initial }: { initial: HandoverView }) {
  const [view, setView] = useState<HandoverView>(initial);
  return <HandoverPanel order={order} view={view} onView={setView} diff={<p>diff here</p>} />;
}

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

  it("renders the driver's plan, then the log", async () => {
    render(<Harness initial={{ tab: "plan" }} />, { wrapper });
    expect(await screen.findByRole("heading", { name: "Plan" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Log" }));
    expect(await screen.findByText("09:00 started")).toBeInTheDocument();
  });

  it("renders a chosen agent's brief or report", async () => {
    render(<Harness initial={{ tab: "agents" }} />, { wrapper });
    fireEvent.change(screen.getByLabelText("Handover file"), {
      target: { value: "orders/ALE-12/agents/tutor-1/brief.md" },
    });
    expect(await screen.findByRole("heading", { name: "Brief for tutor-1" })).toBeInTheDocument();
  });

  it("draws the design review's state chart", async () => {
    render(<Harness initial={{ tab: "chart" }} />, { wrapper });
    expect(await screen.findByRole("img", { name: "state chart" })).toBeInTheDocument();
    expect(mermaidRender).toHaveBeenCalledWith(expect.any(String), CHART);
  });

  it("shows the diff tab's content", () => {
    render(<Harness initial={{ tab: "diff" }} />, { wrapper });
    expect(screen.getByText("diff here")).toBeInTheDocument();
  });

  it("keeps the last text up while a rewritten file loads", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const ui = (o: typeof order) => (
      <QueryClientProvider client={client}>
        <HandoverPanel order={o} view={{ tab: "log" }} onView={vi.fn()} diff={null} />
      </QueryClientProvider>
    );
    const { rerender } = render(ui(order));
    expect(await screen.findByText("09:00 started")).toBeInTheDocument();

    // The driver appends to log.md: the snapshot's updated_at moves, and the
    // new text has not arrived yet.
    vi.stubGlobal(
      "fetch",
      vi.fn(() => new Promise<Response>(vi.fn())),
    );
    const appended = buildHandover("ALE-12", "log");
    appended.updated_at = "2026-12-01T09:05:00Z";
    rerender(
      ui({
        ...order,
        handover: [...order.handover.filter((f) => f.kind !== "log"), appended],
      }),
    );
    expect(screen.getByText("09:00 started")).toBeInTheDocument();
    expect(screen.queryByText(/Loading/)).not.toBeInTheDocument();
  });

  it("moves between tabs with the arrow keys, one tab in the tab order", () => {
    render(<Harness initial={{ tab: "plan" }} />, { wrapper });
    const tab = (name: string) => screen.getByRole("tab", { name });
    expect(tab("Plan")).toHaveAttribute("tabindex", "0");
    expect(tab("Log")).toHaveAttribute("tabindex", "-1");

    tab("Plan").focus();
    fireEvent.keyDown(tab("Plan"), { key: "ArrowRight" });
    expect(tab("Log")).toHaveAttribute("aria-selected", "true");
    expect(tab("Log")).toHaveFocus();
    expect(tab("Log")).toHaveAttribute("tabindex", "0");
    expect(tab("Plan")).toHaveAttribute("tabindex", "-1");

    fireEvent.keyDown(tab("Log"), { key: "ArrowLeft" });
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
