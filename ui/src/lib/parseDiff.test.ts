import { describe, expect, it } from "vitest";
import { diffFileLang, diffFilePath, parseDiff } from "./parseDiff";

// Patches in the shape git diff -M --src-prefix=a/ --dst-prefix=b/ emits.
const MULTI_HUNK = [
  "diff --git a/multi.txt b/multi.txt",
  "index 1111111..2222222 100644",
  "--- a/multi.txt",
  "+++ b/multi.txt",
  "@@ -1,5 +1,5 @@",
  " 1",
  " 2",
  "-3",
  "+three",
  " 4",
  " 5",
  "@@ -25,6 +25,7 @@ func tail() {",
  " 25",
  " 26",
  "-27",
  "+twenty-seven",
  "+twenty-seven-and-a-half",
  " 28",
  " 29",
  " 30",
  "",
].join("\n");

const NEW_FILE = [
  "diff --git a/added.go b/added.go",
  "new file mode 100644",
  "index 0000000..ce01362",
  "--- /dev/null",
  "+++ b/added.go",
  "@@ -0,0 +1,2 @@",
  "+package added",
  "+",
  "",
].join("\n");

const DELETED_FILE = [
  "diff --git a/gone.txt b/gone.txt",
  "deleted file mode 100644",
  "index 5b6aef3..0000000",
  "--- a/gone.txt",
  "+++ /dev/null",
  "@@ -1 +0,0 @@",
  "-keep",
  "",
].join("\n");

const RENAME_WITH_CHANGES = [
  "diff --git a/old name.txt b/new name.txt",
  "similarity index 88%",
  "rename from old name.txt",
  "rename to new name.txt",
  "index 3a2e8f1..a7d0e4b 100644",
  "--- a/old name.txt\t",
  "+++ b/new name.txt\t",
  "@@ -6,3 +6,4 @@ f",
  " f",
  " g",
  " h",
  "+x",
  "",
].join("\n");

const PURE_RENAME = [
  "diff --git a/src/a.ts b/src/lib/a.ts",
  "similarity index 100%",
  "rename from src/a.ts",
  "rename to src/lib/a.ts",
  "",
].join("\n");

const BINARY = [
  "diff --git a/img.png b/img.png",
  "new file mode 100644",
  "index 0000000..d7e6f3a",
  "Binary files /dev/null and b/img.png differ",
  "",
].join("\n");

const NO_NEWLINE = [
  "diff --git a/tail.txt b/tail.txt",
  "index 1111111..2222222 100644",
  "--- a/tail.txt",
  "+++ b/tail.txt",
  "@@ -1 +1 @@",
  "-tail",
  String.raw`\ No newline at end of file`,
  "+tail end",
  String.raw`\ No newline at end of file`,
  "",
].join("\n");

describe("parseDiff", () => {
  it("returns no files for an empty patch", () => {
    expect(parseDiff("")).toEqual([]);
  });

  it("numbers both sides across multiple hunks", () => {
    const [file] = parseDiff(MULTI_HUNK);
    expect(file).toMatchObject({
      oldPath: "multi.txt",
      newPath: "multi.txt",
      status: "modified",
      additions: 3,
      deletions: 2,
    });
    expect(file.hunks).toHaveLength(2);

    const [first, second] = file.hunks;
    expect(first.header).toBe("@@ -1,5 +1,5 @@");
    expect(first.lines.map((l) => [l.kind, l.oldNo, l.newNo, l.text])).toEqual([
      ["ctx", 1, 1, "1"],
      ["ctx", 2, 2, "2"],
      ["del", 3, null, "3"],
      ["add", null, 3, "three"],
      ["ctx", 4, 4, "4"],
      ["ctx", 5, 5, "5"],
    ]);

    expect(second.header).toBe("@@ -25,6 +25,7 @@ func tail() {");
    expect(second.lines.map((l) => [l.kind, l.oldNo, l.newNo])).toEqual([
      ["ctx", 25, 25],
      ["ctx", 26, 26],
      ["del", 27, null],
      ["add", null, 27],
      ["add", null, 28],
      ["ctx", 28, 29],
      ["ctx", 29, 30],
      ["ctx", 30, 31],
    ]);
  });

  it("marks a new file as added", () => {
    const [file] = parseDiff(NEW_FILE);
    expect(file).toMatchObject({ oldPath: "added.go", newPath: "added.go", status: "added" });
    // The empty added line keeps its own number.
    expect(file.hunks[0].lines.map((l) => [l.kind, l.newNo, l.text])).toEqual([
      ["add", 1, "package added"],
      ["add", 2, ""],
    ]);
  });

  it("marks a deleted file as deleted and shows it under its old path", () => {
    const [file] = parseDiff(DELETED_FILE);
    expect(file).toMatchObject({ status: "deleted", deletions: 1, additions: 0 });
    expect(diffFilePath(file)).toBe("gone.txt");
    expect(file.hunks[0].lines).toEqual([
      { kind: "del", oldNo: 1, newNo: null, text: "keep", noNewline: false },
    ]);
  });

  it("reads renames with spaces in their paths, with and without changes", () => {
    const [renamed, pure] = parseDiff(RENAME_WITH_CHANGES + PURE_RENAME);
    expect(renamed).toMatchObject({
      oldPath: "old name.txt",
      newPath: "new name.txt",
      status: "renamed",
      additions: 1,
    });
    expect(renamed.hunks[0].lines.at(-1)).toMatchObject({ kind: "add", newNo: 9, text: "x" });

    expect(pure).toMatchObject({
      oldPath: "src/a.ts",
      newPath: "src/lib/a.ts",
      status: "renamed",
      hunks: [],
    });
  });

  it("marks binary files and keeps their path", () => {
    const [file] = parseDiff(BINARY);
    expect(file).toMatchObject({ newPath: "img.png", status: "binary", hunks: [] });
  });

  it("flags lines followed by a no-newline marker", () => {
    const [file] = parseDiff(NO_NEWLINE);
    expect(file.hunks[0].lines).toEqual([
      { kind: "del", oldNo: 1, newNo: null, text: "tail", noNewline: true },
      { kind: "add", oldNo: null, newNo: 1, text: "tail end", noNewline: true },
    ]);
  });

  it("splits a patch into files on diff --git headers", () => {
    const files = parseDiff(
      [MULTI_HUNK, NEW_FILE, DELETED_FILE, RENAME_WITH_CHANGES, BINARY, NO_NEWLINE].join(""),
    );
    expect(files.map((f) => [diffFilePath(f), f.status])).toEqual([
      ["multi.txt", "modified"],
      ["added.go", "added"],
      ["gone.txt", "deleted"],
      ["new name.txt", "renamed"],
      ["img.png", "binary"],
      ["tail.txt", "modified"],
    ]);
  });

  it("does not read hunk content as file headers", () => {
    const patch = [
      "diff --git a/notes.md b/notes.md",
      "--- a/notes.md",
      "+++ b/notes.md",
      "@@ -1,2 +1,2 @@",
      "--- a/old",
      "+++ b/new",
      " ",
      "",
    ].join("\n");
    const [file] = parseDiff(patch);
    expect(file.newPath).toBe("notes.md");
    expect(file.hunks[0].lines.map((l) => [l.kind, l.text])).toEqual([
      ["del", "-- a/old"],
      ["add", "++ b/new"],
      ["ctx", ""],
    ]);
  });

  it("unquotes paths git quotes", () => {
    const patch = [
      String.raw`diff --git "a/caf\303\251.txt" "b/caf\303\251.txt"`,
      "new file mode 100644",
      "--- /dev/null",
      String.raw`+++ "b/caf\303\251.txt"`,
      "@@ -0,0 +1 @@",
      "+x",
      "",
    ].join("\n");
    expect(parseDiff(patch)[0]).toMatchObject({ newPath: "café.txt", status: "added" });
  });
});

describe("diffFileLang", () => {
  it("maps known extensions and leaves others plain", () => {
    const [go] = parseDiff(NEW_FILE);
    const [txt] = parseDiff(MULTI_HUNK);
    expect(diffFileLang(go)).toBe("go");
    expect(diffFileLang(txt)).toBeUndefined();
  });
});
