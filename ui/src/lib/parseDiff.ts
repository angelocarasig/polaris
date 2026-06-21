// A pure parser for the unified diff the review endpoint serves: git diff -M
// with a/ and b/ prefixes. It splits the patch on `diff --git` headers and
// keeps old and new line numbers for every line.

export type DiffFileStatus = "added" | "deleted" | "modified" | "renamed" | "binary";

export type DiffLineKind = "add" | "del" | "ctx";

export interface DiffLine {
  kind: DiffLineKind;
  // Null on the side the line is not on: an added line has no old number.
  oldNo: number | null;
  newNo: number | null;
  text: string;
  // The line is the last in its file, with no trailing newline.
  noNewline: boolean;
}

export interface DiffHunk {
  header: string;
  lines: DiffLine[];
}

export interface DiffFile {
  oldPath: string;
  newPath: string;
  status: DiffFileStatus;
  hunks: DiffHunk[];
  additions: number;
  deletions: number;
}

const FILE_HEADER = "diff --git ";
const HUNK_HEADER = /^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@/;
const DEV_NULL = "/dev/null";

const C_ESCAPES: Record<string, string> = {
  a: "\u0007",
  b: "\b",
  f: "\f",
  n: "\n",
  r: "\r",
  t: "\t",
  v: "\v",
  '"': '"',
  "\\": "\\",
};

// unquote reverses git's C-style quoting of unusual paths ("a/caf\303\251").
// Octal escapes are UTF-8 bytes, so they are collected and decoded together.
function unquote(value: string): string {
  if (!value.startsWith('"') || !value.endsWith('"') || value.length < 2) {
    return value;
  }
  const body = value.slice(1, -1);
  const bytes: number[] = [];
  const encoder = new TextEncoder();
  for (let i = 0; i < body.length; i++) {
    const ch = body[i];
    if (ch !== "\\" || i + 1 >= body.length) {
      bytes.push(...encoder.encode(ch));
      continue;
    }
    const next = body[i + 1];
    const octal = /^[0-7]{3}/.exec(body.slice(i + 1, i + 4));
    if (octal) {
      bytes.push(Number.parseInt(octal[0], 8));
      i += 3;
    } else {
      bytes.push(...encoder.encode(C_ESCAPES[next] ?? next));
      i += 1;
    }
  }
  return new TextDecoder().decode(new Uint8Array(bytes));
}

function stripPrefix(path: string, prefix: "a/" | "b/"): string {
  return path.startsWith(prefix) ? path.slice(prefix.length) : path;
}

// markerPath reads the path from a ---/+++ line. git ends the path with a
// tab when it contains a space; /dev/null marks a missing side.
function markerPath(rest: string, prefix: "a/" | "b/"): string | null {
  const raw = unquote(rest.endsWith("\t") ? rest.slice(0, -1) : rest);
  return raw === DEV_NULL ? null : stripPrefix(raw, prefix);
}

// headerPaths reads both paths from `diff --git a/<old> b/<new>`. Unquoted
// paths may contain spaces, so equal paths are found by length; renames and
// other cases are settled by the rename and ---/+++ lines that follow.
function headerPaths(rest: string): [string, string] {
  if (rest.startsWith('"')) {
    const match = /^("(?:[^"\\]|\\.)*")\s+(.+)$/.exec(rest);
    if (match) {
      return [stripPrefix(unquote(match[1]), "a/"), stripPrefix(unquote(match[2]), "b/")];
    }
  }
  const half = (rest.length - 1) / 2;
  if (Number.isInteger(half) && rest.startsWith("a/") && rest.slice(half + 1).startsWith("b/")) {
    const oldPath = rest.slice(2, half);
    const newPath = rest.slice(half + 3);
    if (oldPath === newPath) {
      return [oldPath, newPath];
    }
  }
  const split = rest.indexOf(" b/");
  if (split > 0) {
    return [stripPrefix(rest.slice(0, split), "a/"), unquote(rest.slice(split + 3))];
  }
  return [rest, rest];
}

interface FileDraft {
  oldPath: string;
  newPath: string;
  added: boolean;
  deleted: boolean;
  renamed: boolean;
  binary: boolean;
  hunks: DiffHunk[];
  additions: number;
  deletions: number;
}

function finish(draft: FileDraft): DiffFile {
  let status: DiffFileStatus = "modified";
  if (draft.binary) {
    status = "binary";
  } else if (draft.added) {
    status = "added";
  } else if (draft.deleted) {
    status = "deleted";
  } else if (draft.renamed && draft.oldPath !== draft.newPath) {
    status = "renamed";
  }
  return {
    oldPath: draft.oldPath,
    newPath: draft.newPath,
    status,
    hunks: draft.hunks,
    additions: draft.additions,
    deletions: draft.deletions,
  };
}

export function parseDiff(patch: string): DiffFile[] {
  const files: DiffFile[] = [];
  const lines = patch.split("\n");
  // A trailing newline leaves one empty element that is not a line.
  if (lines.at(-1) === "") {
    lines.pop();
  }

  let draft: FileDraft | null = null;
  let hunk: DiffHunk | null = null;
  let oldNo = 0;
  let newNo = 0;
  let oldLeft = 0;
  let newLeft = 0;

  for (const line of lines) {
    if (line.startsWith(FILE_HEADER)) {
      if (draft) {
        files.push(finish(draft));
      }
      const [oldPath, newPath] = headerPaths(line.slice(FILE_HEADER.length));
      draft = {
        oldPath,
        newPath,
        added: false,
        deleted: false,
        renamed: false,
        binary: false,
        hunks: [],
        additions: 0,
        deletions: 0,
      };
      hunk = null;
      oldLeft = 0;
      newLeft = 0;
      continue;
    }
    if (!draft) {
      continue;
    }

    const header = HUNK_HEADER.exec(line);
    if (header) {
      oldNo = Number(header[1]);
      newNo = Number(header[3]);
      oldLeft = header[2] === undefined ? 1 : Number(header[2]);
      newLeft = header[4] === undefined ? 1 : Number(header[4]);
      hunk = { header: line, lines: [] };
      draft.hunks.push(hunk);
      continue;
    }

    if (hunk && line.startsWith("\\")) {
      // "\ No newline at end of file" marks the line before it.
      const last = hunk.lines.at(-1);
      if (last) {
        last.noNewline = true;
      }
      continue;
    }

    if (hunk && (oldLeft > 0 || newLeft > 0)) {
      const [marker] = line;
      const text = line.slice(1);
      if (marker === "+") {
        hunk.lines.push({ kind: "add", oldNo: null, newNo, text, noNewline: false });
        newNo++;
        newLeft--;
        draft.additions++;
      } else if (marker === "-") {
        hunk.lines.push({ kind: "del", oldNo, newNo: null, text, noNewline: false });
        oldNo++;
        oldLeft--;
        draft.deletions++;
      } else {
        // A context line; an empty one may have lost its leading space.
        hunk.lines.push({ kind: "ctx", oldNo, newNo, text, noNewline: false });
        oldNo++;
        newNo++;
        oldLeft--;
        newLeft--;
      }
      continue;
    }

    // Extended header lines, before the first hunk.
    if (line.startsWith("new file mode")) {
      draft.added = true;
    } else if (line.startsWith("deleted file mode")) {
      draft.deleted = true;
    } else if (line.startsWith("rename from ")) {
      draft.renamed = true;
      draft.oldPath = unquote(line.slice("rename from ".length));
    } else if (line.startsWith("rename to ")) {
      draft.renamed = true;
      draft.newPath = unquote(line.slice("rename to ".length));
    } else if (line.startsWith("Binary files ") || line === "GIT binary patch") {
      draft.binary = true;
    } else if (line.startsWith("--- ")) {
      const path = markerPath(line.slice(4), "a/");
      if (path === null) {
        draft.added = true;
      } else {
        draft.oldPath = path;
      }
    } else if (line.startsWith("+++ ")) {
      const path = markerPath(line.slice(4), "b/");
      if (path === null) {
        draft.deleted = true;
      } else {
        draft.newPath = path;
      }
    }
  }
  if (draft) {
    files.push(finish(draft));
  }
  return files;
}

// diffFilePath is the path a file is shown under: its new path, or the old
// one for a deleted file.
export function diffFilePath(file: DiffFile): string {
  return file.status === "deleted" ? file.oldPath : file.newPath;
}

const EXTENSION_LANG: Record<string, string> = {
  ts: "ts",
  tsx: "ts",
  mts: "ts",
  cts: "ts",
  js: "js",
  jsx: "js",
  mjs: "js",
  cjs: "js",
  go: "go",
  py: "python",
  sh: "sh",
  bash: "sh",
  json: "json",
  css: "css",
  html: "html",
  rs: "rust",
  rb: "ruby",
};

// diffFileLang picks the highlighting language from the file extension, for
// getScopeFromLang. Unknown extensions are not highlighted.
export function diffFileLang(file: DiffFile): string | undefined {
  const name = diffFilePath(file).split("/").at(-1) ?? "";
  const dot = name.lastIndexOf(".");
  if (dot <= 0) {
    return undefined;
  }
  return EXTENSION_LANG[name.slice(dot + 1).toLowerCase()];
}
