import { render, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { LiveGallery, LiveResults } from "./LiveGallery";
import { buildProofItem } from "~/test-utils";

vi.mock("~/client", async () => {
  const actual = await vi.importActual("~/client");
  return {
    ...(actual as Record<string, unknown>),
    useProofText: () => ({ data: "Bound by asset decoding.", isLoading: false, error: null }),
  };
});

describe("LiveGallery", () => {
  it("waits for the demo and screenshots with a plain note", () => {
    render(<LiveGallery videos={[]} screenshots={[]} />);
    expect(
      screen.getByText("The demo and screenshots appear here as agents register them."),
    ).toBeInTheDocument();
  });

  it("shows the demo and each screenshot with its commit and stale flag", () => {
    render(
      <LiveGallery
        videos={[buildProofItem({ id: "v1", kind: "video", title: "Demo: filter" })]}
        screenshots={[
          buildProofItem({ id: "s1", kind: "screenshot", title: "Filter open", stage: "pilot" }),
          buildProofItem({ id: "s2", kind: "screenshot", title: "Filtered", stale: true }),
        ]}
      />,
    );
    const gallery = within(screen.getByRole("region", { name: "Live proof" }));
    expect(gallery.getByRole("img", { name: "Filter open" })).toBeInTheDocument();
    expect(gallery.getByRole("img", { name: "Filtered" })).toBeInTheDocument();
    expect(gallery.getByText("pilot")).toBeInTheDocument();
    expect(gallery.getAllByText("Stale")).toHaveLength(1);
    expect(
      screen.getByRole("region", { name: "Live proof" }).querySelector("video"),
    ).toHaveAttribute("src", "/api/proof/order-1/v1.mp4");
  });
});

describe("LiveResults", () => {
  it("waits for results with a plain note", () => {
    render(<LiveResults results={[]} />);
    expect(
      screen.getByText(
        "Test runs, performance results and notes appear here as agents register them.",
      ),
    ).toBeInTheDocument();
  });

  it("shows test runs, performance, docs and quality notes", () => {
    render(
      <LiveResults
        results={[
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
          buildProofItem({ id: "q1", kind: "quality", title: "Profile: scroll jank" }),
        ]}
      />,
    );
    const results = within(screen.getByRole("region", { name: "Test results" }));
    expect(results.getByText("Tests: 41 passed")).toBeInTheDocument();
    expect(results.getByText("cold launch")).toBeInTheDocument();
    expect(results.getByText("Docs: 2 files")).toBeInTheDocument();
    expect(results.getByText("Profile: scroll jank")).toBeInTheDocument();
    expect(results.queryByRole("img")).not.toBeInTheDocument();
  });
});
