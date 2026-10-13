import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { TrustMetrics } from "./TrustMetrics";
import type { MetricsReport } from "~/client";

const report: MetricsReport = {
  generated_at: "2026-12-01T09:00:00Z",
  ref: "main",
  head: "7c41e09ab2d3f4e5a6b7c8d9e0f1a2b3c4d5e6f7",
  months: ["2026-10", "2026-11"],
  merged_prs: [
    { month: "2026-10", value: 4 },
    { month: "2026-11", value: 7 },
  ],
  reverts: [
    { month: "2026-10", commits: 10, reverts: 1 },
    { month: "2026-11", commits: 20, reverts: 1 },
  ],
  lint_rules: [
    {
      month: "2026-10",
      sha: "a1",
      sources: [
        { source: "swift-format", count: 12 },
        { source: "ratchet", count: 3 },
      ],
    },
    {
      month: "2026-11",
      sha: "b2",
      sources: [
        { source: "swift-format", count: 12 },
        { source: "swiftlint", count: 2 },
        { source: "ratchet", count: 5 },
      ],
    },
  ],
  comments: [
    { month: "2026-10", sha: "a1", count: 412 },
    { month: "2026-11", sha: "b2", count: 388 },
  ],
  ratchets: [
    {
      month: "2026-10",
      sha: "a1",
      counts: [
        { name: "asyncAfter", count: 9 },
        { name: "Task.sleep", count: 4 },
      ],
    },
    {
      month: "2026-11",
      sha: "b2",
      counts: [
        { name: "asyncAfter", count: 6 },
        { name: "Task.sleep", count: 4 },
      ],
    },
  ],
  tickets: {
    outcomes: [
      { outcome: "merged", count: 11 },
      { outcome: "closed", count: 1 },
      { outcome: "cancelled", count: 0 },
      { outcome: "failed", count: 2 },
      { outcome: "in_review", count: 3 },
      { outcome: "in_progress", count: 2 },
    ],
    median_hours: 30,
    monthly: [
      { month: "2026-10", tickets: 4, median_hours: 41 },
      { month: "2026-11", tickets: 7, median_hours: null },
    ],
    cost: {
      tickets: 2,
      roles: [
        { role: "driver", class: "generation", total_usd: 3, per_ticket_usd: 1.5 },
        { role: "student", class: "generation", total_usd: 1.25, per_ticket_usd: 0.625 },
        { role: "reviewer", class: "verification", total_usd: 1.5, per_ticket_usd: 0.75 },
        { role: "land", class: "verification", total_usd: 0.5, per_ticket_usd: 0.25 },
      ],
      classes: [
        { class: "generation", total_usd: 4.25, per_ticket_usd: 2.125, share_pct: 68 },
        { class: "verification", total_usd: 2, per_ticket_usd: 1, share_pct: 32 },
      ],
    },
  },
  warnings: [],
  measuring: 0,
};

function card(name: string) {
  return within(screen.getByRole("region", { name }));
}

function tableOf(name: string) {
  fireEvent.click(card(name).getByRole("button", { name: "Table" }));
  return card(name).getByRole("table");
}

function rowsOf(table: HTMLElement): string[][] {
  return within(table)
    .getAllByRole("row")
    .slice(1)
    .map((row) =>
      within(row)
        .getAllByRole("cell")
        .map((cell) => cell.textContent ?? ""),
    );
}

describe("TrustMetrics", () => {
  it("leads with the headline figures", () => {
    render(<TrustMetrics report={report} />);
    // All four cover the report's window, and say so.
    const figures = within(screen.getByRole("list", { name: "Headline figures, last 2 months" }));
    expect(screen.getByText("Last 2 months")).toBeInTheDocument();
    expect(figures.getByText("Median ticket time").nextSibling).toHaveTextContent("1d 6h");
    expect(figures.getByText("Revert rate").nextSibling).toHaveTextContent("6.7%");
    expect(figures.getByText("Cost per merged ticket").nextSibling).toHaveTextContent("$3.13");
    expect(figures.getByText("Spent on verification").nextSibling).toHaveTextContent("32%");
  });

  it("charts PRs merged per month, each value in its table", () => {
    render(<TrustMetrics report={report} />);
    expect(rowsOf(tableOf("PRs merged per month"))).toEqual([
      ["Oct 2026", "4"],
      ["Nov 2026", "7"],
    ]);
  });

  it("charts the revert rate with its counts", () => {
    render(<TrustMetrics report={report} />);
    expect(rowsOf(tableOf("Revert rate"))).toEqual([
      ["Oct 2026", "10.0%", "1 of 10"],
      ["Nov 2026", "5.0%", "1 of 20"],
    ]);
  });

  it("stacks lint rules by the config that holds them, with a legend", () => {
    render(<TrustMetrics report={report} />);
    const rules = card("Lint rules");
    for (const source of ["swift-format", "swiftlint", "ratchet"]) {
      expect(
        within(rules.getByRole("list", { name: "Legend" })).getByText(source),
      ).toBeInTheDocument();
    }
    expect(rowsOf(tableOf("Lint rules"))).toEqual([
      ["Oct 2026", "12", "0", "3", "15"],
      ["Nov 2026", "12", "2", "5", "19"],
    ]);
  });

  it("charts comments and each ratchet pattern over time", () => {
    render(<TrustMetrics report={report} />);
    expect(rowsOf(tableOf("Comments in the code"))).toEqual([
      ["Oct 2026", "412"],
      ["Nov 2026", "388"],
    ]);
    expect(rowsOf(tableOf("Ratchet counts"))).toEqual([
      ["Oct 2026", "9", "4"],
      ["Nov 2026", "6", "4"],
    ]);
  });

  it("counts tickets by outcome and times merged ones by month", () => {
    render(<TrustMetrics report={report} />);
    expect(rowsOf(tableOf("Tickets by outcome"))).toEqual([
      ["Merged", "11"],
      ["Closed", "1"],
      ["Cancelled", "0"],
      ["Failed", "2"],
      ["In review", "3"],
      ["In progress", "2"],
    ]);
    expect(rowsOf(tableOf("Median ticket time by month"))).toEqual([
      ["Oct 2026", "1d 17h", "4"],
      ["Nov 2026", "—", "7"],
    ]);
  });

  it("splits cost per merged ticket into generation and verification by role", () => {
    render(<TrustMetrics report={report} />);
    const cost = card("Cost per merged ticket by role");
    const legend = within(cost.getByRole("list", { name: "Legend" }));
    expect(legend.getByText("Generation · $2.13 · 68%")).toBeInTheDocument();
    expect(legend.getByText("Verification · $1.00 · 32%")).toBeInTheDocument();
    expect(rowsOf(tableOf("Cost per merged ticket by role"))).toEqual([
      ["driver", "Generation", "$1.50", "$3.00"],
      ["student", "Generation", "$0.63", "$1.25"],
      ["reviewer", "Verification", "$0.75", "$1.50"],
      ["land", "Verification", "$0.25", "$0.50"],
    ]);
  });

  it("shows a mark's value on hover and focus", () => {
    render(<TrustMetrics report={report} />);
    const merged = card("PRs merged per month");
    fireEvent.pointerEnter(merged.getByRole("img", { name: "Nov 2026: 7" }));
    expect(merged.getByRole("tooltip")).toHaveTextContent("7Nov 2026");
    fireEvent.pointerLeave(merged.getByRole("img", { name: "Nov 2026: 7" }));
    expect(merged.queryByRole("tooltip")).not.toBeInTheDocument();
  });

  it("is one tab stop per chart, the arrow keys moving between its marks", () => {
    render(<TrustMetrics report={report} />);
    const merged = card("PRs merged per month");
    const marks = merged.getAllByRole("img");
    // The latest month is the chart's one tab stop.
    expect(marks.filter((m) => m.getAttribute("tabindex") === "0")).toEqual([
      merged.getByRole("img", { name: "Nov 2026: 7" }),
    ]);
    const nov = merged.getByRole("img", { name: "Nov 2026: 7" });
    act(() => nov.focus());
    expect(merged.getByRole("tooltip")).toHaveTextContent("7Nov 2026");
    fireEvent.keyDown(nov, { key: "ArrowLeft" });
    const oct = merged.getByRole("img", { name: "Oct 2026: 4" });
    expect(oct).toHaveFocus();
    expect(oct).toHaveAttribute("tabindex", "0");
    expect(nov).toHaveAttribute("tabindex", "-1");
    expect(merged.getByRole("tooltip")).toHaveTextContent("4Oct 2026");
    fireEvent.keyDown(oct, { key: "End" });
    expect(nov).toHaveFocus();

    // Bars too: one stop, the arrows moving down the list.
    const outcomes = card("Tickets by outcome");
    const bars = outcomes.getAllByRole("img");
    expect(bars.filter((b) => b.getAttribute("tabindex") === "0")).toHaveLength(1);
    act(() => bars[0].focus());
    fireEvent.keyDown(bars[0], { key: "ArrowDown" });
    expect(bars[1]).toHaveFocus();
    expect(outcomes.getByRole("tooltip")).toHaveTextContent("1Closed");
  });

  it("says how many months are still being measured", () => {
    render(<TrustMetrics report={{ ...report, measuring: 3 }} />);
    expect(screen.getByRole("status")).toHaveTextContent(
      "Measuring 3 months of history; their charts fill in as each is done.",
    );
  });

  it("names what it could not measure, and still shows the rest", () => {
    render(
      <TrustMetrics
        report={{
          ...report,
          merged_prs: null,
          warnings: ["GitHub: gh: HTTP 401: Bad credentials"],
        }}
      />,
    );
    expect(screen.getByRole("note")).toHaveTextContent("GitHub: gh: HTTP 401: Bad credentials");
    expect(
      card("PRs merged per month").getByText("No data: see the note above."),
    ).toBeInTheDocument();
    expect(rowsOf(tableOf("Comments in the code"))).toHaveLength(2);
  });
});
