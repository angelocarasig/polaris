import { fireEvent, render, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { DiffViewer } from "./DiffViewer";
import { highlightLines } from "./CodeHighlight";
import { parseDiff } from "~/lib/parseDiff";

const PATCH = [
  "diff --git a/main.go b/main.go",
  "--- a/main.go",
  "+++ b/main.go",
  "@@ -10,3 +10,3 @@ func main() {",
  " \ta := 1",
  "-\tb := 2",
  "+\tb := 3",
  " \treturn",
  "diff --git a/logo.png b/logo.png",
  "Binary files a/logo.png and b/logo.png differ",
  "diff --git a/src/a.ts b/src/lib/a.ts",
  "similarity index 100%",
  "rename from src/a.ts",
  "rename to src/lib/a.ts",
  "",
].join("\n");

function bigPatch(lines: number): string {
  const body = Array.from({ length: lines }, (_, i) => `+line ${i + 1}`);
  return [
    "diff --git a/gen.txt b/gen.txt",
    "new file mode 100644",
    "--- /dev/null",
    "+++ b/gen.txt",
    `@@ -0,0 +1,${lines} @@`,
    ...body,
    "",
  ].join("\n");
}

// rowSummary reads a diff row as [kind class, old number, new number].
function rowSummary(row: HTMLElement): (string | null)[] {
  const [oldNo, newNo] = [...row.querySelectorAll<HTMLElement>(".diff-num")].map(
    (cell) => cell.dataset.lineNumber ?? null,
  );
  return [row.className.split(" ").at(-1) ?? null, oldNo, newNo];
}

describe("DiffViewer", () => {
  it("shows each file with old and new line numbers and hunk headers", () => {
    render(<DiffViewer files={parseDiff(PATCH)} />);

    const file = screen.getByRole("region", { name: "main.go" });
    expect(within(file).getByText("@@ -10,3 +10,3 @@ func main() {")).toBeInTheDocument();
    const rows = [...file.querySelectorAll<HTMLElement>("tr.diff-row:not(.diff-row-hunk)")];
    expect(rows.map((row) => rowSummary(row))).toEqual([
      ["diff-row-ctx", "10", "10"],
      ["diff-row-del", "11", null],
      ["diff-row-add", null, "11"],
      ["diff-row-ctx", "12", "12"],
    ]);
    expect(screen.getByText("3 files changed")).toBeInTheDocument();
  });

  it("explains binary files and renames without content", () => {
    render(<DiffViewer files={parseDiff(PATCH)} />);

    expect(
      within(screen.getByRole("region", { name: "logo.png" })).getByText("Binary file not shown."),
    ).toBeInTheDocument();
    const renamed = screen.getByRole("region", { name: "src/lib/a.ts" });
    expect(within(renamed).getByText("src/a.ts")).toBeInTheDocument();
    expect(within(renamed).getByText("File renamed without changes.")).toBeInTheDocument();
  });

  it("collapses and expands a file", () => {
    render(<DiffViewer files={parseDiff(PATCH)} />);

    const toggle = within(screen.getByRole("region", { name: "main.go" })).getByRole("button");
    expect(toggle).toHaveAttribute("aria-expanded", "true");
    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByText("@@ -10,3 +10,3 @@ func main() {")).not.toBeInTheDocument();
    fireEvent.click(toggle);
    expect(screen.getByText("@@ -10,3 +10,3 @@ func main() {")).toBeInTheDocument();
  });

  it("starts large files collapsed and opens them from the file list", () => {
    render(<DiffViewer files={parseDiff(bigPatch(700))} fileList />);

    const file = screen.getByRole("region", { name: "gen.txt" });
    // jsdom has no scrollIntoView.
    const scrollIntoView = vi.fn();
    file.scrollIntoView = scrollIntoView;
    expect(within(file).getByRole("button")).toHaveAttribute("aria-expanded", "false");
    expect(within(file).getByText(/Large diff \(700 lines\) collapsed/)).toBeInTheDocument();

    const list = screen.getByRole("navigation", { name: "Changed files" });
    fireEvent.click(within(list).getByRole("link", { name: /gen\.txt/ }));

    expect(within(file).getByRole("button")).toHaveAttribute("aria-expanded", "true");
    expect(scrollIntoView).toHaveBeenCalled();
  });

  it("shows loading, error and empty states", () => {
    const { rerender } = render(<DiffViewer files={[]} isLoading />);
    expect(screen.getByRole("status")).toHaveTextContent("Loading diff");
    rerender(<DiffViewer files={[]} error="worktree no longer available" />);
    expect(screen.getByRole("status")).toHaveTextContent("worktree no longer available");
    rerender(<DiffViewer files={[]} />);
    expect(screen.getByRole("status")).toHaveTextContent("No changes");
  });

  it("highlights a file by its language", async () => {
    const { container } = render(<DiffViewer files={parseDiff(PATCH)} />);

    // Starry-night tokens arrive asynchronously, once per file. Loading the
    // grammars can take over a second while the rest of the suite runs.
    await vi.waitFor(
      () => {
        expect(
          container.querySelector(".diff-row-add .diff-text span[class^='pl-']"),
        ).not.toBeNull();
      },
      { timeout: 5000 },
    );
  });
});

function patchFor(path: string, lines: string[]): string {
  return [
    `diff --git a/${path} b/${path}`,
    `--- a/${path}`,
    `+++ b/${path}`,
    `@@ -1,1 +1,${lines.length} @@`,
    ...lines,
    "",
  ].join("\n");
}

const HOSTILE = ["<img src=x onerror=alert(1)>", "</span><script>alert(1)</script>"];

describe("DiffViewer safety and highlighting", () => {
  it.each([
    ["unhighlighted", "notes.txt"],
    ["highlighted", "main.go"],
  ])("renders markup in %s code as text", async (_label, path) => {
    const lines = [" package main", ...HOSTILE.map((text) => `+${text}`)];
    const { container } = render(<DiffViewer files={parseDiff(patchFor(path, lines))} />);

    if (path.endsWith(".go")) {
      // Wait for the highlighted HTML, so the injected path is what is checked.
      await vi.waitFor(() => {
        expect(container.querySelector(".diff-text span[class^='pl-']")).not.toBeNull();
      });
    }
    expect(container.querySelector("img, script")).toBeNull();
    const texts = [...container.querySelectorAll(".diff-row-add .diff-text")].map(
      (cell) => cell.textContent,
    );
    expect(texts).toEqual(HOSTILE);
  });

  it("highlights the old and new sides separately", async () => {
    // A deleted line opening a block comment must not turn the added and
    // context lines after it into comment.
    const patch = [
      "diff --git a/main.go b/main.go",
      "--- a/main.go",
      "+++ b/main.go",
      "@@ -1,2 +1,2 @@",
      "-/* opened",
      "+x := 1",
      " y := 2",
      "",
    ].join("\n");
    const { container } = render(<DiffViewer files={parseDiff(patch)} />);

    const row = (kind: string) => container.querySelector(`.diff-row-${kind} .diff-text`);
    await vi.waitFor(() => {
      expect(row("del")?.querySelector(".pl-c")).not.toBeNull();
    });
    expect(row("add")?.querySelector(".pl-c")).toBeNull();
    expect(row("ctx")?.querySelector(".pl-c")).toBeNull();
    expect(row("add")).toHaveTextContent("x := 1");
  });

  it("points aria-controls only at a rendered body", () => {
    render(<DiffViewer files={parseDiff(PATCH)} />);

    const toggle = within(screen.getByRole("region", { name: "main.go" })).getByRole("button");
    const controls = toggle.getAttribute("aria-controls");
    expect(controls).toBeTruthy();
    // useId values hold characters a CSS #id selector would need escaped.
    expect(document.querySelector(`[id="${controls}"]`)).not.toBeNull();

    fireEvent.click(toggle);
    expect(toggle).not.toHaveAttribute("aria-controls");
  });
});

describe("highlightLines", () => {
  it("returns one HTML string per line, splitting tokens across lines", async () => {
    const lines = await highlightLines("/* a\nb */\nx := 1", "go");
    expect(lines).toHaveLength(3);
    // The comment is cut into one span per line.
    expect(lines?.[0]).toMatch(/^<span class="pl-c">.*a<\/span>$/);
    expect(lines?.[1]).toMatch(/^<span class="pl-c">b .*<\/span>$/);
  });

  it("returns null for languages it does not highlight", async () => {
    expect(await highlightLines("plain", "txt")).toBeNull();
  });
});
