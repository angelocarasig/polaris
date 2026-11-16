import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AgentRoster } from "./AgentRoster";
import { buildAgent, buildHandover, buildOrder, buildSession, buildStage } from "~/test-utils";

const mockMutate = vi.fn();

vi.mock("~/client", async () => {
  const actual = await vi.importActual("~/client");
  return {
    ...(actual as Record<string, unknown>),
    useSendControl: () => ({ mutate: mockMutate, isPending: false }),
  };
});

const NOW = Date.parse("2026-12-01T09:30:00Z");

const order = buildOrder({
  id: "ALE-12",
  agents: [
    buildAgent({
      id: "tutor-1",
      role: "teacher",
      skill: "tutor",
      model: "claude-opus-5-5",
      effort: "medium",
      session_id: "s-tutor",
      last_activity: "2026-12-01T09:28:00Z",
      criteria: ["the student's diff passes the tests", "no new asyncAfter"],
    }),
    buildAgent({
      id: "student-1",
      status: "blocked",
      spawned_by: "tutor-1",
      session_id: "s-student",
      resumes: 2,
      last_activity: "2026-12-01T09:29:00Z",
    }),
    buildAgent({ id: "gather-1", role: "gatherer", skill: "gather", status: "done" }),
  ],
  handover: [
    buildHandover("ALE-12", "brief", "tutor-1"),
    buildHandover("ALE-12", "report", "gather-1"),
  ],
});

const sessions = [
  buildSession({ id: "s-tutor", current_action: "Reading the student's diff" }),
  buildSession({ id: "s-student", current_action: "Editing Reader/Zoom.swift" }),
];

function renderRoster() {
  const onSelect = vi.fn();
  const onOpenFile = vi.fn();
  render(
    <AgentRoster
      order={order}
      sessions={sessions}
      selected="driver"
      onSelect={onSelect}
      onOpenFile={onOpenFile}
    />,
  );
  return { onSelect, onOpenFile };
}

function row(id: string): HTMLElement {
  return screen.getByRole("listitem", { name: id });
}

describe("AgentRoster", () => {
  beforeEach(() => {
    mockMutate.mockReset();
    vi.useFakeTimers({ now: NOW });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("tints each row by its status, and the driver by its stage", () => {
    const tones = buildOrder({
      id: "ALE-15",
      stages: [buildStage({ status: "review", session_id: "d" })],
      agents: [
        buildAgent({ id: "a-running", status: "running" }),
        buildAgent({ id: "a-done", status: "done" }),
        buildAgent({ id: "a-failed", status: "failed" }),
        buildAgent({ id: "a-stopped", status: "stopped" }),
        buildAgent({ id: "a-blocked", status: "blocked" }),
        buildAgent({ id: "a-queued", status: "queued" }),
      ],
    });
    render(
      <AgentRoster
        order={tones}
        sessions={[]}
        selected="a-failed"
        onSelect={vi.fn()}
        onOpenFile={vi.fn()}
      />,
    );
    for (const tone of ["running", "done", "failed", "stopped", "blocked", "queued"]) {
      expect(row(`a-${tone}`)).toHaveClass(`roster-tone-${tone}`);
    }
    // A parked drive stage holds the driver: it reads as blocked.
    expect(row("driver")).toHaveClass("roster-row-driver", "roster-tone-blocked");
    expect(row("a-failed")).toHaveClass("roster-row-selected");
    expect(row("driver")).not.toHaveClass("roster-row-selected");
  });

  it("tints a driver that has not started as queued", () => {
    render(
      <AgentRoster
        order={buildOrder({ stages: [buildStage({ status: "pending" })] })}
        sessions={[]}
        selected="driver"
        onSelect={vi.fn()}
        onOpenFile={vi.fn()}
      />,
    );
    expect(row("driver")).toHaveClass("roster-tone-queued", "roster-row-selected");
  });

  it("moves an agent's last activity on as time passes", () => {
    renderRoster();
    const tutor = within(row("tutor-1"));
    expect(tutor.getByText("2m ago")).toBeInTheDocument();
    act(() => {
      vi.advanceTimersByTime(60_000);
    });
    expect(tutor.getByText("3m ago")).toBeInTheDocument();
  });

  it("lists each agent with role, status, model, activity and current action", () => {
    renderRoster();
    const tutor = row("tutor-1");
    expect(within(tutor).getByText("teacher")).toBeInTheDocument();
    expect(within(tutor).getByText("running")).toBeInTheDocument();
    expect(within(tutor).getByText("claude-opus-5-5 · medium")).toBeInTheDocument();
    expect(within(tutor).getByText("2m ago")).toBeInTheDocument();
    expect(within(tutor).getByText("Reading the student's diff")).toBeInTheDocument();
  });

  it("lists a criterion written twice twice, each with its own key", () => {
    const errors = vi.spyOn(console, "error").mockImplementation(vi.fn());
    const twice = buildOrder({
      id: "ALE-14",
      agents: [buildAgent({ id: "tutor-2", criteria: ["builds", "builds"] })],
    });
    render(
      <AgentRoster
        order={twice}
        sessions={[]}
        selected="driver"
        onSelect={vi.fn()}
        onOpenFile={vi.fn()}
      />,
    );
    const tutor = row("tutor-2");
    fireEvent.click(within(tutor).getByText("2 criteria"));
    expect(within(tutor).getAllByText("builds")).toHaveLength(2);
    expect(errors.mock.calls.flat().join(" ")).not.toContain("same key");
    errors.mockRestore();
  });

  it("nests a student under the teacher that spawned it", () => {
    renderRoster();
    expect(within(row("tutor-1")).getByRole("listitem", { name: "student-1" })).toBeInTheDocument();
    expect(within(row("gather-1")).queryByRole("listitem")).not.toBeInTheDocument();
  });

  it("shows criteria and resumes", () => {
    renderRoster();
    const tutor = row("tutor-1");
    fireEvent.click(within(tutor).getByText("2 criteria"));
    expect(within(tutor).getByText("no new asyncAfter")).toBeVisible();
    expect(within(row("student-1")).getByText("resumed 2×")).toBeInTheDocument();
  });

  it("opens an agent's feed, brief and report", () => {
    const { onSelect, onOpenFile } = renderRoster();
    fireEvent.click(within(row("student-1")).getByRole("button", { name: "Feed of student-1" }));
    expect(onSelect).toHaveBeenCalledWith("student-1");
    fireEvent.click(within(row("tutor-1")).getByRole("button", { name: "Brief of tutor-1" }));
    expect(onOpenFile).toHaveBeenCalledWith(order.handover[0]);
    fireEvent.click(within(row("gather-1")).getByRole("button", { name: "Report of gather-1" }));
    expect(onOpenFile).toHaveBeenCalledWith(order.handover[1]);
    // No report yet, no button.
    expect(
      within(row("tutor-1")).queryByRole("button", { name: "Report of tutor-1" }),
    ).not.toBeInTheDocument();
  });

  it("stops a live agent, and offers no stop for a finished one", () => {
    renderRoster();
    fireEvent.click(within(row("student-1")).getByRole("button", { name: "Stop student-1" }));
    expect(mockMutate).toHaveBeenCalledWith({
      action: "agent-stop",
      order_id: "ALE-12",
      agent_id: "student-1",
    });
    expect(
      within(row("gather-1")).queryByRole("button", { name: "Stop gather-1" }),
    ).not.toBeInTheDocument();
  });

  it("says the driver waits in review while its session is kept open", () => {
    const inReview = buildOrder({
      ...order,
      status: "in_review",
      driver: { session_id: "s-driver", status: "done", open: true },
      stages: [buildStage({ status: "completed", session_id: "s-driver" })],
    });
    render(
      <AgentRoster
        order={inReview}
        sessions={sessions}
        selected="driver"
        onSelect={vi.fn()}
        onOpenFile={vi.fn()}
      />,
    );
    expect(within(row("driver")).getByText("waiting in review")).toBeInTheDocument();
    expect(row("driver")).toHaveClass("roster-tone-blocked");
  });

  it("offers no control that drives a done order's agents", () => {
    const done = buildOrder({
      ...order,
      status: "cancelled",
      done: true,
      driver: { session_id: "s-driver", status: "done", open: false },
    });
    render(
      <AgentRoster
        order={done}
        sessions={sessions}
        selected="driver"
        onSelect={vi.fn()}
        onOpenFile={vi.fn()}
      />,
    );
    expect(
      within(row("driver")).getByText("Order done: the driver session has ended."),
    ).toBeInTheDocument();
    expect(
      within(row("student-1")).queryByRole("button", { name: "Stop student-1" }),
    ).not.toBeInTheDocument();
    // Reading stays: the feed, brief and report.
    expect(
      within(row("student-1")).getByRole("button", { name: "Feed of student-1" }),
    ).toBeInTheDocument();
  });
});
