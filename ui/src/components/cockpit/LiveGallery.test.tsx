import { render, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { LiveGallery } from "./LiveGallery";
import { buildDelivery, buildOrder, buildProofItem } from "~/test-utils";
import type { ProofView } from "~/client";

vi.mock("~/client", async () => {
  const actual = await vi.importActual("~/client");
  return {
    ...(actual as Record<string, unknown>),
    useProofText: () => ({ data: "Bound by asset decoding.", isLoading: false, error: null }),
  };
});

function orderWith(proof: ProofView[]) {
  return buildOrder({ id: "ALE-12", delivery: buildDelivery({ proof }) });
}

const shot = buildProofItem({ id: "s1", kind: "screenshot", title: "Filter open" });

describe("LiveGallery", () => {
  it("waits for proof with a plain note", () => {
    render(<LiveGallery order={orderWith([])} />);
    expect(
      screen.getByText(
        "Screenshots, the demo, test and performance results appear here as agents register them.",
      ),
    ).toBeInTheDocument();
  });

  it("adds proof as agents register it, and drops what a later run replaced", () => {
    const { rerender } = render(<LiveGallery order={orderWith([shot])} />);
    const gallery = () => screen.getByRole("region", { name: "Live proof" });
    expect(within(gallery()).getByRole("img", { name: "Filter open" })).toBeInTheDocument();

    rerender(
      <LiveGallery
        order={orderWith([
          { ...shot, superseded: true },
          buildProofItem({ id: "s2", kind: "screenshot", title: "Filtered" }),
          buildProofItem({ id: "v1", kind: "video", title: "Demo: filter" }),
          buildProofItem({
            id: "t1",
            kind: "tests",
            title: "Tests: 41 passed",
            meta: { passed: 41, failed: 0 },
          }),
          buildProofItem({
            id: "p1",
            kind: "perf",
            title: "Launch",
            meta: {
              base_sha: "9f8e7d6",
              metrics: [
                {
                  name: "cold launch",
                  unit: "ms",
                  better: "lower",
                  base: 2304,
                  head: 1395,
                  change_pct: -39.45,
                  verdict: "improved",
                },
              ],
            },
          }),
          buildProofItem({ id: "d1", kind: "docs", title: "Docs: 2 files" }),
        ])}
      />,
    );
    expect(within(gallery()).queryByRole("img", { name: "Filter open" })).not.toBeInTheDocument();
    expect(within(gallery()).getByRole("img", { name: "Filtered" })).toBeInTheDocument();
    expect(gallery().querySelector("video")).toHaveAttribute("src", "/api/proof/order-1/v1.mp4");
    expect(within(gallery()).getByText("Tests: 41 passed")).toBeInTheDocument();
    expect(within(gallery()).getByText("cold launch")).toBeInTheDocument();
    // Docs belong to the review, not the live gallery.
    expect(within(gallery()).queryByText("Docs: 2 files")).not.toBeInTheDocument();
  });
});
