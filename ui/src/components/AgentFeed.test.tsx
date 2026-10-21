import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen } from "@testing-library/react";
import { AgentFeed } from "./AgentFeed";
import { buildSession, buildSnapshot } from "../test-utils";
import type { Snapshot } from "~/client";

let mockSnapshot: Snapshot = buildSnapshot();

vi.mock("~/client", async () => {
  const actual = await vi.importActual("~/client");
  return {
    ...(actual as Record<string, unknown>),
    useSuspenseSnapshot: () => ({ data: mockSnapshot }),
    useSendControl: () => ({ mutate: vi.fn(), isPending: false }),
    useSessionEvents: () => ({ data: [] }),
  };
});

vi.mock("@tanstack/react-router", () => ({
  Link: ({ to, children }: { to: string; children: React.ReactNode }) => (
    <a href={to}>{children}</a>
  ),
}));

beforeEach(() => {
  mockSnapshot = buildSnapshot();
});

describe("AgentFeed header cost", () => {
  it("shows its own finished session's cost, not the total or nothing", () => {
    // The live gate's driver: finished, so its row in the session list
    // carries no live cost; its meta.json recorded $1.17.
    const driver = buildSession({ id: "7-driver", status: "completed", total_cost_usd: 0 });
    mockSnapshot = buildSnapshot({
      sessions: [driver],
      recent: [driver],
      total_cost_usd: 6.59,
      session_costs: { "7-driver": 1.17, "pilot-1-a0": 1.02 },
    });

    render(<AgentFeed sessionId="7-driver" />);

    expect(screen.getByText("$1.17")).toBeInTheDocument();
    expect(screen.queryByText("$6.59")).not.toBeInTheDocument();
    expect(screen.queryByText("<$0.01")).not.toBeInTheDocument();
  });
});
