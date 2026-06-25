import { render, screen, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ContextPanel } from "./ContextPanel";
import { buildDelivery, buildOrder, buildSession, buildSnapshot, buildStage } from "../test-utils";

let mockSnapshot = buildSnapshot();
let mockActiveChannel: { type: "scheduler" } | { type: "agent"; sessionId: string } = {
  type: "scheduler",
};

vi.mock("~/client", async () => {
  const actual = await vi.importActual("~/client");
  return {
    ...(actual as Record<string, unknown>),
    useSuspenseSnapshot: () => ({ data: mockSnapshot }),
    useActiveChannel: () => ({
      activeChannel: mockActiveChannel,
      setActiveChannel: vi.fn(),
    }),
    useReviewDiff: () => ({ data: undefined, isLoading: false, error: undefined }),
  };
});

describe("ContextPanel", () => {
  beforeEach(() => {
    const session = buildSession({ id: "actor-1", worktree_name: "wt-actor-1" });
    mockSnapshot = buildSnapshot({ sessions: [session] });
    mockActiveChannel = { type: "agent", sessionId: session.id };
  });

  it("renders the session worktree in the agent stats area", () => {
    render(<ContextPanel />);

    expect(screen.getByText("Worktree")).toBeInTheDocument();
    expect(screen.getByText("wt-actor-1")).toBeInTheDocument();
  });

  it("shows the session's order as a workpad linking its issue and PR", () => {
    const session = buildSession({ id: "actor-1" });
    mockSnapshot = buildSnapshot({
      sessions: [session],
      orders: [
        buildOrder({
          id: "o-1",
          delivery: buildDelivery({
            issue: {
              key: "ENG-7",
              title: "Add login",
              state: "in_progress",
              url: "https://t/ENG-7",
            },
            pr: { number: 42, url: "https://github.com/x/y/pull/42", draft: true },
          }),
          stages: [
            buildStage({ task_key: "execute", status: "completed" }),
            buildStage({ task_key: "verify-ios", status: "running", session_id: "actor-1" }),
          ],
        }),
      ],
    });

    render(<ContextPanel />);

    const workpad = within(screen.getByRole("region", { name: "Workpad" }));
    expect(workpad.getByRole("link", { name: "ENG-7" })).toHaveAttribute("href", "https://t/ENG-7");
    expect(workpad.getByRole("link", { name: /PR #42/ })).toHaveAttribute(
      "href",
      "https://github.com/x/y/pull/42",
    );
    expect(workpad.getByText("verify-ios")).toBeInTheDocument();
    expect(workpad.getByText("Running")).toBeInTheDocument();
  });
});
