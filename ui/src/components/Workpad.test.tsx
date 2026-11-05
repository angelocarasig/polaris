import { act, fireEvent, render, screen, within } from "@testing-library/react";
import {
  Outlet,
  RouterProvider,
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
} from "@tanstack/react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { Workpad } from "./Workpad";
import { UNCONFIRMED_AFTER_MS } from "./ReviewHeader";
import { validateReviewSearch } from "~/lib/reviews";
import {
  buildALE9Order,
  buildDelivery,
  buildOrder,
  buildProofItem,
  buildStage,
} from "~/test-utils";
import type { Order } from "~/client";

const mockMutate = vi.fn();

vi.mock("~/client", async () => {
  const actual = await vi.importActual("~/client");
  return {
    ...(actual as Record<string, unknown>),
    useSendControl: () => ({ mutate: mockMutate, isPending: false }),
  };
});

const T0 = Date.parse("2026-11-29T09:00:00Z");
function at(minutes: number): string {
  return new Date(T0 + minutes * 60_000).toISOString();
}
const NOW = T0 + 30 * 60_000;

const delivery = buildDelivery({
  issue: {
    key: "ENG-7",
    title: "Add login",
    state: "in_progress",
    url: "https://linear.app/x/ENG-7",
  },
  pr: { number: 42, url: "https://github.com/x/y/pull/42", draft: true },
});

// renderWorkpad mounts the workpad in a memory router, so proof chips
// resolve their links to the review page and attempts to their feeds.
async function renderWorkpad(order: Order) {
  const root = createRootRoute({ component: Outlet });
  const index = createRoute({
    getParentRoute: () => root,
    path: "/",
    component: () => <Workpad order={order} />,
  });
  const reviews = createRoute({
    getParentRoute: () => root,
    path: "/reviews",
    validateSearch: validateReviewSearch,
    component: () => null,
  });
  const actor = createRoute({
    getParentRoute: () => root,
    path: "/actor/$id",
    component: () => null,
  });
  const router = createRouter({
    routeTree: root.addChildren([index, reviews, actor]),
    history: createMemoryHistory({ initialEntries: ["/"] }),
  });
  render(<RouterProvider router={router} />);
  await act(() => router.load());
  return router;
}

function rowFor(name: string): HTMLElement {
  const row = screen.getByText(name, { selector: ".workpad-name" }).closest("li");
  if (!row) {
    throw new Error(`no workpad row for ${name}`);
  }
  return row;
}

describe("Workpad", () => {
  beforeEach(() => {
    mockMutate.mockReset();
    // Only the clock: the router's loading keeps its real timers.
    vi.useFakeTimers({ now: NOW, toFake: ["Date"] });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("times a running stage live, a second at a time, and a done one not", () => {
    vi.useFakeTimers({ now: NOW });
    render(
      <Workpad
        order={buildOrder({
          stages: [
            buildStage({
              task_key: "execute",
              status: "completed",
              started_at: at(0),
              completed_at: at(12),
            }),
            buildStage({ task_key: "verify-ios", status: "running", started_at: at(29) }),
          ],
        })}
      />,
    );
    const verify = within(rowFor("verify-ios"));
    expect(verify.getByText("1m")).toBeInTheDocument();
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(verify.getByText("1m 1s")).toBeInTheDocument();
    act(() => {
      vi.advanceTimersByTime(4000);
    });
    expect(verify.getByText("1m 5s")).toBeInTheDocument();
    expect(within(rowFor("execute")).getByText("12m")).toBeInTheDocument();
  });

  it("lists an active order's stages with status, kind and time", async () => {
    await renderWorkpad(
      buildOrder({
        id: "o-1",
        delivery,
        stages: [
          buildStage({
            task_key: "execute",
            status: "completed",
            started_at: at(0),
            completed_at: at(12),
          }),
          buildStage({
            task_key: "verify-ios",
            kind: "proof",
            status: "running",
            started_at: at(20),
          }),
          buildStage({ task_key: "docs", kind: "proof", status: "pending" }),
        ],
      }),
    );

    expect(screen.getByRole("link", { name: "ENG-7" })).toHaveAttribute(
      "href",
      "https://linear.app/x/ENG-7",
    );
    expect(screen.getByRole("link", { name: /PR #42/ })).toHaveAttribute(
      "href",
      "https://github.com/x/y/pull/42",
    );
    expect(screen.getByText("1/3")).toBeInTheDocument();

    const execute = within(rowFor("execute"));
    expect(execute.getByText("Done")).toBeInTheDocument();
    expect(execute.getByText("12m")).toBeInTheDocument();
    expect(execute.queryByText("Work")).not.toBeInTheDocument();

    const verify = within(rowFor("verify-ios"));
    expect(verify.getByText("Proof")).toBeInTheDocument();
    expect(verify.getByText("Running")).toBeInTheDocument();
    // A running stage is timed up to now.
    expect(verify.getByText("10m")).toBeInTheDocument();

    expect(within(rowFor("docs")).getByText("Pending")).toBeInTheDocument();
    expect(screen.queryByRole("listitem", { name: /Review round/ })).not.toBeInTheDocument();
  });

  it("marks review round 2 before its drive stage, with proof on the latest run", async () => {
    const proof = [
      buildProofItem({ id: "old", kind: "screenshot", stage: "verify-ios", superseded: true }),
      buildProofItem({ id: "s1", kind: "screenshot", stage: "verify-ios" }),
      buildProofItem({ id: "s2", kind: "screenshot", stage: "verify-ios", stale: true }),
      buildProofItem({ id: "t1", kind: "tests", stage: "test-proof" }),
    ];
    const router = await renderWorkpad(
      buildOrder({
        id: "o-2",
        status: "in_review",
        delivery: { ...delivery, review_round: 2, proof },
        stages: [
          buildStage({ task_key: "drive", kind: "drive", status: "completed", started_at: at(0) }),
          buildStage({
            task_key: "verify-ios",
            kind: "proof",
            status: "completed",
            started_at: at(5),
          }),
          buildStage({
            task_key: "drive",
            kind: "drive",
            status: "completed",
            review_round: 2,
            started_at: at(10),
          }),
          buildStage({
            task_key: "verify-ios",
            kind: "proof",
            status: "completed",
            review_round: 2,
            started_at: at(15),
          }),
          buildStage({
            task_key: "test-proof",
            kind: "proof",
            status: "completed",
            review_round: 2,
            started_at: at(20),
          }),
        ],
      }),
    );

    const items = screen
      .getAllByRole("listitem")
      .filter((li) => li.parentElement?.tagName === "OL");
    const round = screen.getByRole("listitem", { name: "Review round 2" });
    expect(round).toHaveTextContent("Round 2");
    // The separator sits right before the rework drive stage; the first
    // drive stage, round 0, has none.
    expect(items[items.indexOf(round) + 1]).toHaveTextContent("drive");
    expect(screen.getAllByRole("listitem", { name: /Review round/ })).toHaveLength(1);
    expect(screen.getByText("Round 2", { selector: ".workpad-meta" })).toBeInTheDocument();

    // The first verify-ios run's proof was superseded; only the rerun has chips.
    const [firstVerify, secondVerify] = screen
      .getAllByText("verify-ios", { selector: ".workpad-name" })
      .map((el) => el.closest("li"));
    expect(firstVerify?.querySelector(".workpad-proof")).toBeNull();
    const chip = within(secondVerify ?? document.body).getByRole("link", { name: /Screenshots/ });
    expect(chip).toHaveTextContent("Screenshots2stale");
    expect(chip).toHaveAttribute("href", "/reviews?order=o-2&tab=conversation");

    fireEvent.click(within(rowFor("test-proof")).getByRole("link", { name: "Tests" }));
    await vi.waitFor(() => {
      expect(router.state.location.pathname).toBe("/reviews");
    });
    expect(router.state.location.search).toEqual({ order: "o-2", tab: "conversation" });
  });

  it("shows a landing order's land stage, with proof opening its file before review", async () => {
    await renderWorkpad(
      buildOrder({
        id: "o-3",
        status: "landing",
        delivery: {
          ...delivery,
          proof: [buildProofItem({ id: "q1", kind: "quality", stage: "quality" })],
        },
        stages: [
          buildStage({ task_key: "execute", status: "completed", started_at: at(0) }),
          buildStage({ task_key: "quality", status: "completed", started_at: at(20) }),
          buildStage({ task_key: "land", kind: "land", status: "dispatching", started_at: at(29) }),
        ],
      }),
    );

    const land = within(rowFor("land"));
    expect(land.getByText("Land")).toBeInTheDocument();
    expect(land.getByText("Starting")).toBeInTheDocument();
    expect(rowFor("land")).toHaveClass("workpad-item-live");
    expect(within(rowFor("quality")).getByRole("link", { name: "Quality" })).toHaveAttribute(
      "href",
      "/api/proof/order-1/q1.md",
    );
  });

  it("says a finished stage waits for the order-branch writer", async () => {
    await renderWorkpad(
      buildOrder({
        stages: [
          buildStage({
            task_key: "execute",
            status: "running",
            waiting_for_writer: "student-1",
            started_at: at(0),
          }),
        ],
      }),
    );
    const execute = within(rowFor("execute"));
    expect(execute.getByText("Waiting for writer student-1")).toBeInTheDocument();
    expect(execute.queryByText("Running")).not.toBeInTheDocument();
  });

  it("shows a failed stage's error", async () => {
    await renderWorkpad(
      buildOrder({
        stages: [
          buildStage({
            task_key: "execute",
            status: "failed",
            note: "exit status 1",
            started_at: at(0),
            completed_at: at(0.5),
          }),
          buildStage({ task_key: "docs", status: "cancelled" }),
        ],
      }),
    );

    const execute = within(rowFor("execute"));
    expect(execute.getByText("Failed")).toBeInTheDocument();
    expect(execute.getByText("exit status 1")).toBeInTheDocument();
    expect(execute.getByText("30s")).toBeInTheDocument();
    expect(within(rowFor("docs")).getByText("Cancelled")).toBeInTheDocument();
    expect(screen.queryByRole("group", { name: "Parked for review" })).not.toBeInTheDocument();
  });

  it("shows a parked stage's blocking message and advances it", async () => {
    await renderWorkpad(
      buildOrder({
        id: "o-5",
        stages: [
          buildStage({
            task_key: "execute",
            status: "review",
            note: "blocked by stage message: needs an API key",
            started_at: at(0),
            completed_at: at(5),
          }),
        ],
      }),
    );

    const parked = within(screen.getByRole("group", { name: "Parked for review" }));
    expect(parked.getByText("blocked by stage message: needs an API key")).toBeInTheDocument();
    expect(within(rowFor("execute")).getByText("Parked")).toBeInTheDocument();
    // A park records no working time.
    expect(within(rowFor("execute")).queryByText("5m")).not.toBeInTheDocument();

    fireEvent.click(parked.getByRole("button", { name: "Advance" }));
    expect(mockMutate).toHaveBeenCalledWith(
      { action: "advance", order_id: "o-5" },
      expect.anything(),
    );
    expect(parked.getByRole("button", { name: "Advancing…" })).toBeDisabled();
    expect(parked.getByRole("button", { name: "Cancel order" })).toBeDisabled();
  });

  it("asks before cancelling a parked stage's order", async () => {
    await renderWorkpad(
      buildOrder({ id: "o-6", stages: [buildStage({ task_key: "execute", status: "review" })] }),
    );

    const parked = within(screen.getByRole("group", { name: "Parked for review" }));
    expect(parked.getByText("Parked for review with no message.")).toBeInTheDocument();
    fireEvent.click(parked.getByRole("button", { name: "Cancel order" }));
    expect(mockMutate).not.toHaveBeenCalled();
    expect(parked.getByText("Cancel the whole order and stop its stages?")).toBeInTheDocument();

    fireEvent.click(parked.getByRole("button", { name: "Cancel order" }));
    expect(mockMutate).toHaveBeenCalledWith({ action: "skip", order_id: "o-6" }, expect.anything());
  });

  it("folds ALE-9's failed and never-ran verify-ios into the run that finished", async () => {
    await renderWorkpad(buildALE9Order());

    expect(screen.getAllByText("verify-ios", { selector: ".workpad-name" })).toHaveLength(1);
    expect(screen.getByText("6/6")).toBeInTheDocument();

    const verify = within(rowFor("verify-ios"));
    expect(verify.getByText("Done")).toBeInTheDocument();
    expect(verify.getByText("41s")).toBeInTheDocument();
    expect(verify.getByRole("link", { name: "Video" })).toBeInTheDocument();
    expect(verify.getByRole("link", { name: /Screenshots/ })).toHaveTextContent("Screenshots3");

    const history = verify.getByRole("group", { name: "Earlier attempts" });
    expect(history).not.toHaveAttribute("open");
    expect(within(history).getByText(/2 earlier attempts failed/)).toBeInTheDocument();
    const attempts = within(history).getAllByRole("listitem");
    expect(attempts).toHaveLength(2);
    expect(attempts[0]).toHaveTextContent(/commit stage: stage changes/);
    expect(attempts[1]).toHaveTextContent("restart cleared stale dispatch");
    expect(within(attempts[1]).getByRole("link", { name: "Open feed" })).toHaveAttribute(
      "href",
      "/actor/ale-9-63474b4a-20261129-100637-bed537",
    );
    expect(screen.getAllByRole("group", { name: "Earlier attempts" })).toHaveLength(1);
  });

  it("never shows a stage that did not run as done, timed or proved", async () => {
    await renderWorkpad(
      buildOrder({
        id: "o-8",
        delivery: {
          ...delivery,
          review_round: 1,
          proof: [
            buildProofItem({ id: "s1", kind: "screenshot", stage: "verify-ios" }),
            buildProofItem({ id: "d1", kind: "docs", stage: "docs" }),
          ],
        },
        stages: [
          buildStage({
            task_key: "verify-ios",
            kind: "proof",
            status: "completed",
            session_id: "s-verify",
            started_at: at(0),
            completed_at: at(4),
          }),
          buildStage({ task_key: "docs", kind: "proof", status: "skipped" }),
          buildStage({
            task_key: "drive",
            kind: "drive",
            status: "running",
            review_round: 1,
            started_at: at(10),
          }),
          buildStage({ task_key: "verify-ios", kind: "proof", status: "pending", review_round: 1 }),
        ],
      }),
    );

    const docs = within(rowFor("docs"));
    expect(docs.getByText("Skipped")).toBeInTheDocument();
    expect(docs.queryByText("Done")).not.toBeInTheDocument();
    expect(rowFor("docs").querySelector(".workpad-duration")).toBeEmptyDOMElement();
    expect(rowFor("docs").querySelector(".workpad-proof")).toBeNull();

    // Round 0's screenshots stay on the run that made them, not on the
    // round 1 verify-ios that has not started.
    const [ran, pending] = screen
      .getAllByText("verify-ios", { selector: ".workpad-name" })
      .map((el) => el.closest("li"));
    expect(
      within(ran ?? document.body).getByRole("link", { name: "Screenshots" }),
    ).toBeInTheDocument();
    expect(pending?.querySelector(".workpad-proof")).toBeNull();
    expect(within(pending ?? document.body).getByText("Pending")).toBeInTheDocument();
  });

  it("leaves skipped stages out of the progress count", async () => {
    await renderWorkpad(
      buildOrder({
        id: "o-9",
        delivery,
        stages: [
          buildStage({
            task_key: "execute",
            status: "completed",
            started_at: at(0),
            completed_at: at(5),
          }),
          buildStage({ task_key: "docs", kind: "proof", status: "skipped" }),
          buildStage({ task_key: "quality", kind: "proof", status: "pending" }),
        ],
      }),
    );

    // One of the two stages that run is done; the skipped docs stage never ran.
    expect(screen.getByText("1/2", { selector: ".workpad-progress" })).toBeInTheDocument();
    expect(within(rowFor("docs")).getByText("Skipped")).toBeInTheDocument();
  });

  it("brings the buttons back when the loop refuses or never acts", async () => {
    await renderWorkpad(
      buildOrder({ id: "o-7", stages: [buildStage({ task_key: "execute", status: "review" })] }),
    );
    const parked = within(screen.getByRole("group", { name: "Parked for review" }));

    mockMutate.mockImplementationOnce((_cmd, opts) => {
      opts.onSuccess({
        id: "x",
        action: "advance",
        status: "error",
        message: "order busy",
        at: "",
      });
    });
    fireEvent.click(parked.getByRole("button", { name: "Advance" }));
    expect(parked.getByRole("alert")).toHaveTextContent("order busy");
    expect(parked.getByRole("button", { name: "Advance" })).toBeEnabled();

    vi.useFakeTimers();
    fireEvent.click(parked.getByRole("button", { name: "Advance" }));
    expect(parked.getByRole("button", { name: "Advancing…" })).toBeDisabled();
    act(() => {
      vi.advanceTimersByTime(UNCONFIRMED_AFTER_MS);
    });
    expect(parked.getByRole("alert")).toHaveTextContent("no change after sending");
    expect(parked.getByRole("button", { name: "Advance" })).toBeEnabled();
  });
});
