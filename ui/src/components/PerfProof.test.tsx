import { render, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { ReviewConversation } from "./ReviewConversation";
import { parsePerfMeta } from "./ProofMedia";
import { buildDelivery, buildOrder, buildProofItem } from "~/test-utils";
import type { ProofView } from "~/client";

vi.mock("~/client", async () => {
  const actual = await vi.importActual("~/client");
  return {
    ...(actual as Record<string, unknown>),
    useProofText: () => ({ data: "Bound by asset decoding.", isLoading: false, error: null }),
  };
});

function renderWith(proof: ProofView[]) {
  const order = buildOrder({ id: "order-1", delivery: buildDelivery({ proof }) });
  return render(<ReviewConversation order={order} />);
}

function perfSection() {
  return screen.getByRole("region", { name: "Performance" });
}

const metric = {
  unit: "ms",
  better: "lower",
  runs: 7,
  threshold_pct: 5,
};

// Meta as `polaris proof add --kind perf` stores it, verdicts included.
const regressedMeta = {
  base_sha: "9f8e7d6c5b",
  regressions: 1,
  metrics: [
    {
      ...metric,
      name: "cold launch",
      base: 2304,
      head: 1395,
      base_iqr: [2295, 2320],
      head_iqr: [1390, 1405],
      base_range: [2280, 2350],
      head_range: [1380, 1420],
      change_pct: -39.45,
      verdict: "improved",
    },
    {
      ...metric,
      name: "scroll frame",
      base: 8,
      head: 9.6,
      base_range: [7.8, 8.2],
      head_range: [9.4, 9.9],
      change_pct: 20,
      verdict: "regressed",
    },
  ],
};

const calmMeta = {
  base_sha: "9f8e7d6c5b",
  regressions: 0,
  metrics: [
    {
      ...metric,
      name: "search",
      base: 100,
      head: 101,
      base_range: [99, 102],
      head_range: [99, 103],
      change_pct: 1,
      verdict: "no measurable difference",
    },
  ],
};

describe("PerfTable", () => {
  it("shows each metric's medians, ranges, change and verdict, flagging a regression", () => {
    renderWith([buildProofItem({ id: "p", kind: "perf", title: "Launch", meta: regressedMeta })]);

    const rows = within(perfSection()).getAllByRole("row").slice(1);
    expect(rows).toHaveLength(2);
    expect(rows[0]).toHaveTextContent("cold launch");
    expect(rows[0]).toHaveTextContent("2304 ms");
    // Each side's interquartile range, which the verdict is judged by,
    // beside its full range.
    expect(rows[0]).toHaveTextContent("IQR 2295–2320");
    expect(rows[0]).toHaveTextContent("IQR 1390–1405");
    expect(rows[0]).toHaveTextContent("range 1380–1420");
    expect(rows[0]).toHaveTextContent("−39.5%");
    expect(rows[0]).toHaveTextContent("Improved");
    expect(rows[1]).toHaveClass("proof-row-fail");
    expect(rows[1]).toHaveTextContent("+20.0%");
    expect(rows[1]).toHaveTextContent("Regressed");
    expect(within(perfSection()).getByText("1 regression")).toBeInTheDocument();
    expect(within(perfSection()).getByText("9f8e7d6")).toBeInTheDocument();
    expect(within(perfSection()).getByText("Bound by asset decoding.")).toBeInTheDocument();
  });

  it("puts perf items with regressions first", () => {
    renderWith([
      buildProofItem({ id: "ok", kind: "perf", title: "Search", meta: calmMeta }),
      buildProofItem({ id: "bad", kind: "perf", title: "Launch", meta: regressedMeta }),
    ]);
    const titles = [...perfSection().querySelectorAll(".proof-stamp-title")].map(
      (t) => t.textContent,
    );
    expect(titles).toEqual(["Launch", "Search"]);
  });

  it("links to the notes when the meta is unreadable", () => {
    renderWith([buildProofItem({ id: "x", kind: "perf", meta: { metrics: "fast" } })]);
    expect(within(perfSection()).getByRole("link", { name: "Open the notes" })).toHaveAttribute(
      "href",
      "/api/proof/order-1/x.md",
    );
  });
});

describe("parsePerfMeta", () => {
  it("drops malformed metrics and keeps a null change", () => {
    const meta = parsePerfMeta({
      base_sha: "abc",
      metrics: [
        {
          name: "errors",
          unit: "count",
          better: "lower",
          runs: 5,
          threshold_pct: 0,
          base: 0,
          head: 2,
          base_range: [0, 0],
          head_range: [1, 3],
          change_pct: null,
          verdict: "regressed",
        },
        { name: "broken", base: "fast" },
      ],
    });
    expect(meta?.metrics).toHaveLength(1);
    expect(meta?.metrics[0]?.changePct).toBeNull();
    expect(meta?.regressions).toBe(1);
  });

  it("rejects meta without metrics", () => {
    expect(parsePerfMeta({ base_sha: "abc" })).toBeNull();
    expect(parsePerfMeta("fast")).toBeNull();
  });
});
