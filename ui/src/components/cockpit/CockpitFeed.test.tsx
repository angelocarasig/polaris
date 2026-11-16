import { fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { CockpitFeed } from "./CockpitFeed";
import { buildAgent, buildOrder, buildSession, buildSnapshot, buildStage } from "~/test-utils";
import type { Order, Snapshot } from "~/client";

const mockMutate = vi.fn();
let mockSnapshot: Snapshot = buildSnapshot();

vi.mock("~/client", async () => {
  const actual = await vi.importActual("~/client");
  return {
    ...(actual as Record<string, unknown>),
    useSuspenseSnapshot: () => ({ data: mockSnapshot }),
    useSendControl: () => ({ mutate: mockMutate, isPending: false }),
    useSessionEvents: () => ({ data: [] }),
  };
});

const order = buildOrder({
  id: "ALE-12",
  driver: { session_id: "s-driver", status: "running", open: false },
  stages: [
    buildStage({ task_key: "drive", kind: "drive", status: "running", session_id: "s-driver" }),
  ],
  agents: [
    buildAgent({ id: "tutor-1", role: "teacher", session_id: "s-tutor" }),
    buildAgent({ id: "student-1", session_id: "s-student", spawned_by: "tutor-1" }),
  ],
});

function Harness({ shown }: { shown: Order }) {
  const [selected, setSelected] = useState("driver");
  return <CockpitFeed order={shown} selected={selected} onSelect={setSelected} />;
}

function send(text: string) {
  fireEvent.change(screen.getByLabelText("Agent instructions"), { target: { value: text } });
  fireEvent.click(screen.getByRole("button", { name: "Send" }));
}

describe("CockpitFeed", () => {
  beforeEach(() => {
    mockMutate.mockReset();
    mockSnapshot = buildSnapshot({
      orders: [order],
      sessions: [
        buildSession({ id: "s-driver", display_name: "driver" }),
        buildSession({ id: "s-tutor", display_name: "tutor" }),
        buildSession({ id: "s-student", display_name: "student" }),
      ],
    });
  });

  it("steers the driver by default", () => {
    render(<Harness shown={order} />);
    expect(screen.getByLabelText("Steer target")).toHaveValue("driver");
    send("Use the store, not a singleton");
    expect(mockMutate).toHaveBeenCalledWith({
      action: "steer",
      target: "s-driver",
      prompt: "Use the store, not a singleton",
    });
  });

  it("steers a chosen agent through the loop's agent steer", () => {
    render(<Harness shown={order} />);
    fireEvent.change(screen.getByLabelText("Steer target"), { target: { value: "student-1" } });
    expect(screen.getByText("Feed: student-1")).toBeInTheDocument();
    send("Keep the old API");
    expect(mockMutate).toHaveBeenCalledWith({
      action: "agent-steer",
      order_id: "ALE-12",
      agent_id: "student-1",
      prompt: "Keep the old API",
    });
  });

  it("says steering a finished agent reopens it", () => {
    const finished = buildOrder({
      ...order,
      agents: [buildAgent({ id: "student-1", status: "done", session_id: "s-student" })],
    });
    mockSnapshot = buildSnapshot({
      orders: [finished],
      sessions: [buildSession({ id: "s-student", display_name: "student", status: "exited" })],
    });
    render(<CockpitFeed order={finished} selected="student-1" onSelect={vi.fn()} />);
    expect(screen.getByLabelText("Agent instructions")).toHaveAttribute(
      "placeholder",
      "Send to reopen student-1",
    );
  });

  it("keeps steering the driver while it waits in review", () => {
    const inReview = buildOrder({
      ...order,
      status: "in_review",
      driver: { session_id: "s-driver", status: "done", open: true },
      stages: [
        buildStage({
          task_key: "drive",
          kind: "drive",
          status: "completed",
          session_id: "s-driver",
        }),
      ],
    });
    mockSnapshot = buildSnapshot({
      orders: [inReview],
      sessions: [buildSession({ id: "s-driver", display_name: "driver", status: "exited" })],
    });
    render(<CockpitFeed order={inReview} selected="driver" onSelect={vi.fn()} />);
    send("Rename the label to Zoom");
    expect(mockMutate).toHaveBeenCalledWith({
      action: "steer",
      target: "s-driver",
      prompt: "Rename the label to Zoom",
    });
  });

  it("makes a done order's feed read-only", () => {
    const done = buildOrder({
      ...order,
      status: "completed",
      done: true,
      driver: { session_id: "s-driver", status: "done", open: false },
      stages: [
        buildStage({
          task_key: "drive",
          kind: "drive",
          status: "completed",
          session_id: "s-driver",
        }),
      ],
    });
    mockSnapshot = buildSnapshot({
      orders: [done],
      sessions: [
        buildSession({ id: "s-driver", display_name: "driver", status: "exited" }),
        buildSession({ id: "s-tutor", display_name: "tutor", status: "exited" }),
      ],
    });
    render(<Harness shown={done} />);
    expect(screen.getByRole("note")).toHaveTextContent("Order done: the driver session has ended.");
    expect(screen.queryByLabelText("Agent instructions")).not.toBeInTheDocument();
    for (const name of ["Send", "Stop All", "Stop", "Mark Complete"]) {
      expect(screen.queryByRole("button", { name })).not.toBeInTheDocument();
    }
    // An agent's feed is read-only too.
    fireEvent.change(screen.getByLabelText("Steer target"), { target: { value: "tutor-1" } });
    expect(screen.getByRole("note")).toHaveTextContent("Order done: the driver session has ended.");
    expect(screen.queryByLabelText("Agent instructions")).not.toBeInTheDocument();
    expect(mockMutate).not.toHaveBeenCalled();
  });

  it("says so when the chosen agent has no session yet", () => {
    const queued = buildOrder({
      ...order,
      agents: [buildAgent({ id: "student-2", status: "queued" })],
    });
    mockSnapshot = buildSnapshot({ orders: [queued] });
    render(<CockpitFeed order={queued} selected="student-2" onSelect={() => {}} />);
    expect(screen.getByText("student-2 has not started; it has no feed yet.")).toBeInTheDocument();
  });
});
