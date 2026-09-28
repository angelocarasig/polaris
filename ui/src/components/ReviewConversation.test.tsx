import { fireEvent, render, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { ReviewConversation } from "./ReviewConversation";
import { parseTestsMeta, parseDocsFiles, formatCoverage } from "./ProofMedia";
import { buildDelivery, buildOrder, buildProofItem, buildSnapshot } from "~/test-utils";
import { normalizeSnapshot } from "~/client";
import type { ProofView } from "~/client";

vi.mock("~/client", async () => {
  const actual = await vi.importActual("~/client");
  return {
    ...(actual as Record<string, unknown>),
    useProofText: (url: string) => ({
      data: `# Notes from ${url}`,
      isLoading: false,
      error: null,
    }),
  };
});

function renderWith(proof: ProofView[], rationale?: string) {
  const order = buildOrder({ id: "order-1", rationale, delivery: buildDelivery({ proof }) });
  return render(<ReviewConversation order={order} />);
}

function section(name: string) {
  return screen.getByRole("region", { name });
}

const testsMeta = {
  passed: 41,
  failed: 2,
  skipped: 3,
  duration_s: 12.4,
  coverage_pct: null,
  runner: "gotest",
  failures: [
    { name: "TestLogin", message: "want 200, got 500", file: "auth/login_test.go", line: 42 },
    { name: "TestLogout", message: "timeout", file: "auth/logout_test.go", line: 7 },
  ],
};

describe("ReviewConversation", () => {
  // JSON.parse stands in for the wire: the kind is not one the UI knows.
  const unknownKind: ProofView = JSON.parse(
    '{"id":"aud","kind":"audio","title":"Audio clip","url":"/api/proof/order-1/aud.m4a","sha":"abc1234","stale":false,"superseded":false}',
  );

  it("renders a snapshot with an unknown proof kind without that item", () => {
    const snapshot = normalizeSnapshot(
      buildSnapshot({
        orders: [
          buildOrder({
            id: "order-1",
            delivery: buildDelivery({
              proof: [unknownKind, buildProofItem({ kind: "screenshot", title: "Home" })],
            }),
          }),
        ],
      }),
    );
    const [order] = snapshot.orders;
    if (!order) {
      throw new Error("order missing from snapshot");
    }
    render(<ReviewConversation order={order} />);
    expect(section("Screenshots")).toHaveTextContent("Home");
    expect(screen.queryByText("Audio clip")).not.toBeInTheDocument();
  });

  it("skips an unknown kind that reaches the component unnormalized", () => {
    renderWith([unknownKind, buildProofItem({ kind: "screenshot", title: "Home" })]);
    expect(screen.queryByText("Audio clip")).not.toBeInTheDocument();
    expect(section("Screenshots")).toHaveTextContent("Home");
  });

  it("shows a clear empty state when the manifest has no proof", () => {
    renderWith([]);
    expect(screen.getByRole("status")).toHaveTextContent("No proof yet");
  });

  it("shows the empty state when the order is not delivered as a PR", () => {
    render(<ReviewConversation order={buildOrder()} />);
    expect(screen.getByText("No proof yet")).toBeInTheDocument();
  });

  it("renders every proof kind in PR body order", () => {
    const { container } = renderWith(
      [
        buildProofItem({ id: "q", kind: "quality", title: "Quality review" }),
        buildProofItem({ id: "d", kind: "docs", title: "Docs update" }),
        buildProofItem({ id: "p", kind: "perf", title: "Launch time" }),
        buildProofItem({ id: "t", kind: "tests", title: "Unit tests", meta: testsMeta }),
        buildProofItem({ id: "s", kind: "screenshot", title: "Login screen" }),
        buildProofItem({ id: "v", kind: "video", title: "Demo run" }),
      ],
      "Adds a login flow.",
    );

    const titles = [...container.querySelectorAll(".review-section-title")].map(
      (h) => h.textContent,
    );
    expect(titles).toEqual([
      "Summary",
      "Demo",
      "Screenshots",
      "Tests",
      "Performance",
      "Docs",
      "Quality review",
    ]);
    expect(screen.queryByText("No proof yet")).not.toBeInTheDocument();

    const video = section("Demo").querySelector("video");
    expect(video).toHaveAttribute("src", "/api/proof/order-1/v.mp4");
    expect(video).toHaveAttribute("preload", "metadata");
    expect(video).toHaveAttribute("controls");

    expect(
      within(section("Screenshots")).getByRole("img", { name: "Login screen" }),
    ).toHaveAttribute("src", "/api/proof/order-1/s.png");
    expect(within(section("Tests")).getByRole("table")).toBeInTheDocument();
    expect(within(section("Docs")).getByText("Docs update")).toBeInTheDocument();
    expect(
      within(section("Quality review")).getByText("Quality review", {
        selector: ".proof-stamp-title",
      }),
    ).toBeInTheDocument();
  });

  it("stamps every item with its short SHA and flags stale ones", () => {
    renderWith([
      buildProofItem({ id: "a", kind: "screenshot", title: "Fresh", sha: "aaaaaaa1111" }),
      buildProofItem({
        id: "b",
        kind: "screenshot",
        title: "Old",
        sha: "bbbbbbb2222",
        stale: true,
      }),
    ]);

    expect(screen.getByText("aaaaaaa")).toHaveAttribute("title", "aaaaaaa1111");
    expect(screen.getByText("bbbbbbb")).toBeInTheDocument();
    const stale = screen.getAllByText("Stale");
    expect(stale).toHaveLength(1);
    expect(stale[0]?.closest(".proof-shot")).toHaveTextContent("Old");
  });

  it("collapses superseded items under Previous rounds", () => {
    renderWith([
      buildProofItem({ id: "old", kind: "video", title: "First demo", superseded: true }),
      buildProofItem({ id: "new", kind: "video", title: "Second demo" }),
    ]);

    const demo = section("Demo");
    expect(within(demo).getByText("Second demo")).toBeInTheDocument();
    expect(within(demo).queryByText("First demo")).not.toBeInTheDocument();

    const details = section("Previous rounds").querySelector("details");
    expect(details).not.toHaveAttribute("open");
    expect(within(section("Previous rounds")).getByText("First demo")).toBeInTheDocument();
    expect(within(section("Previous rounds")).getByRole("link", { name: "Open" })).toHaveAttribute(
      "href",
      "/api/proof/order-1/old.mp4",
    );
  });

  it("explains the empty state when every item was superseded", () => {
    renderWith([buildProofItem({ kind: "tests", superseded: true, meta: testsMeta })]);
    expect(screen.getByRole("status")).toHaveTextContent(/Later runs replaced/);
    expect(screen.queryByRole("region", { name: "Tests" })).not.toBeInTheDocument();
  });

  it("falls back to the plan for the summary", () => {
    const order = buildOrder({ plan: ["Add login", "Add logout"], delivery: buildDelivery() });
    const { container } = render(<ReviewConversation order={order} />);
    expect(container.querySelector(".review-section-title")).toHaveTextContent("Summary");
  });
});

describe("TestsTable", () => {
  it("lists failures before passing and skipped totals", () => {
    renderWith([buildProofItem({ kind: "tests", title: "Unit tests", meta: testsMeta })]);

    const rows = within(section("Tests")).getAllByRole("row").slice(1);
    expect(rows.map((r) => r.querySelector(".proof-result")?.textContent)).toEqual([
      "Fail",
      "Fail",
      "Pass",
      "Skip",
    ]);
    expect(rows[0]).toHaveTextContent("TestLogin");
    expect(rows[0]).toHaveTextContent("auth/login_test.go:42");
    expect(rows[0]).toHaveTextContent("want 200, got 500");
    expect(rows[2]).toHaveTextContent("41 passed");
  });

  it("shows unmeasured coverage as a dash and labels the runner", () => {
    renderWith([buildProofItem({ kind: "tests", meta: testsMeta })]);
    const tests = section("Tests");
    expect(within(tests).getByText("Coverage").nextElementSibling).toHaveTextContent("—");
    expect(within(tests).getByText("go test")).toBeInTheDocument();
  });

  it("puts tests items with failures first", () => {
    renderWith([
      buildProofItem({
        id: "ok",
        kind: "tests",
        title: "Green suite",
        meta: { passed: 5, failed: 0 },
      }),
      buildProofItem({ id: "bad", kind: "tests", title: "Red suite", meta: testsMeta }),
    ]);
    const titles = [...section("Tests").querySelectorAll(".proof-stamp-title")].map(
      (t) => t.textContent,
    );
    expect(titles).toEqual(["Red suite", "Green suite"]);
  });

  it("links to the report when the meta is unreadable", () => {
    renderWith([buildProofItem({ id: "x", kind: "tests", meta: { passed: "lots" } })]);
    expect(within(section("Tests")).getByRole("link", { name: "Open the report" })).toHaveAttribute(
      "href",
      "/api/proof/order-1/x.md",
    );
  });
});

describe("ScreenshotGallery lightbox", () => {
  const shots = [
    buildProofItem({ id: "s1", kind: "screenshot", title: "Home", caption: "Home screen" }),
    buildProofItem({ id: "s2", kind: "screenshot", title: "Settings" }),
  ];

  it("opens on click, steps with the arrow keys and closes on Escape", () => {
    renderWith(shots);
    const trigger = screen.getByRole("button", { name: "Open screenshot: Home" });
    fireEvent.click(trigger);

    const dialog = screen.getByRole("dialog", { name: "Screenshot: Home" });
    expect(within(dialog).getByRole("button", { name: "Close" })).toHaveFocus();
    expect(dialog).toHaveTextContent("1 / 2");

    fireEvent.keyDown(dialog, { key: "ArrowRight" });
    expect(screen.getByRole("dialog", { name: "Screenshot: Settings" })).toHaveTextContent("2 / 2");

    fireEvent.keyDown(screen.getByRole("dialog"), { key: "ArrowRight" });
    expect(screen.getByRole("dialog", { name: "Screenshot: Home" })).toBeInTheDocument();

    fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(trigger).toHaveFocus();
  });

  it("keeps Tab focus inside the dialog", () => {
    renderWith(shots);
    fireEvent.click(screen.getByRole("button", { name: "Open screenshot: Home" }));
    const dialog = screen.getByRole("dialog");
    const close = within(dialog).getByRole("button", { name: "Close" });
    const prev = within(dialog).getByRole("button", { name: "Previous screenshot" });

    fireEvent.keyDown(close, { key: "Tab" });
    expect(prev).toHaveFocus();
    fireEvent.keyDown(prev, { key: "Tab", shiftKey: true });
    expect(close).toHaveFocus();
  });

  it("closes on a backdrop click", () => {
    renderWith(shots);
    fireEvent.click(screen.getByRole("button", { name: "Open screenshot: Settings" }));
    fireEvent.click(screen.getByRole("dialog"));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("locks page scroll while open and restores it on close", () => {
    document.body.style.overflow = "auto";
    renderWith(shots);
    fireEvent.click(screen.getByRole("button", { name: "Open screenshot: Home" }));
    expect(document.body.style.overflow).toBe("hidden");

    fireEvent.keyDown(screen.getByRole("dialog"), { key: "ArrowRight" });
    expect(document.body.style.overflow).toBe("hidden");

    fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
    expect(document.body.style.overflow).toBe("auto");
    document.body.style.overflow = "";
  });
});

describe("proof meta parsing", () => {
  it("narrows tests meta and drops malformed failures", () => {
    const meta = parseTestsMeta({
      passed: 1,
      failed: 1,
      coverage_pct: 81.25,
      coverage_delta_pct: -0.5,
      failures: [{ name: "TestA" }, { message: "no name" }, "junk"],
    });
    expect(meta?.failures).toEqual([{ name: "TestA", message: null, file: null, line: null }]);
    expect(meta?.coveragePct).toBe(81.25);
    expect(meta?.coverageDeltaPct).toBe(-0.5);
    expect(meta?.runner).toBeNull();
  });

  it("accepts a note-only tests meta", () => {
    expect(parseTestsMeta({ note: "no test runner detected", runner: "none" })).toMatchObject({
      counted: false,
      note: "no test runner detected",
    });
  });

  it("rejects non-object meta", () => {
    expect(parseTestsMeta(null)).toBeNull();
    expect(parseTestsMeta("passed")).toBeNull();
    expect(parseTestsMeta([1, 2])).toBeNull();
  });

  it("formats coverage, keeping null distinct from zero", () => {
    expect(formatCoverage(null)).toBe("—");
    expect(formatCoverage(0)).toBe("0.0%");
  });

  it("narrows docs files", () => {
    expect(
      parseDocsFiles({ files: [{ path: "README.md", summary: "Usage" }, { summary: "x" }, null] }),
    ).toEqual([{ key: "README.md", path: "README.md", summary: "Usage" }]);
    expect(parseDocsFiles({ files: "README.md" })).toEqual([]);
  });

  it("keys docs files uniquely when a path repeats", () => {
    const files = parseDocsFiles({
      files: [{ path: "README.md" }, { path: "README.md" }, { path: "docs/a.md" }],
    });
    expect(files.map((f) => f.key)).toEqual(["README.md", "README.md#1", "docs/a.md"]);
  });
});

describe("docs and quality markdown", () => {
  it("renders docs files from meta and the markdown body", () => {
    renderWith([
      buildProofItem({
        id: "d1",
        kind: "docs",
        meta: { files: [{ path: "docs/login.md", summary: "New login guide" }] },
      }),
    ]);
    const docs = section("Docs");
    expect(within(docs).getByText("docs/login.md")).toBeInTheDocument();
    expect(within(docs).getByText("New login guide")).toBeInTheDocument();
    expect(docs).toHaveTextContent("Notes from /api/proof/order-1/d1.md");
  });
});
