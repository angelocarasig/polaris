import { useEffect, useId, useRef, useState } from "react";
import type { ReactNode } from "react";
import { ChevronRight } from "lucide-react";
import { highlightLines } from "./CodeHighlight";
import { diffFileLang, diffFilePath } from "~/lib/parseDiff";
import type { DiffFile, DiffFileStatus, DiffLine } from "~/lib/parseDiff";

// Files with more changed lines than this start collapsed, like GitHub's
// "Load diff", so one generated file cannot bury the rest.
const COLLAPSE_LINES = 600;
// Past this many lines a file renders unhighlighted: starry-night is
// synchronous and would block the page.
const HIGHLIGHT_LINES = 3000;

const STATUS_LABEL: Record<DiffFileStatus, string> = {
  added: "Added",
  deleted: "Deleted",
  modified: "Modified",
  renamed: "Renamed",
  binary: "Binary",
};

const STATUS_LETTER: Record<DiffFileStatus, string> = {
  added: "A",
  deleted: "D",
  modified: "M",
  renamed: "R",
  binary: "B",
};

const MARKER: Record<DiffLine["kind"], string> = { add: "+", del: "-", ctx: " " };

function changedLines(file: DiffFile): number {
  return file.additions + file.deletions;
}

function fileKey(file: DiffFile): string {
  return `${file.oldPath}\u0000${file.newPath}`;
}

// useHighlightedLines highlights a file's lines once, as one block. Until it
// resolves (or for a language without a grammar) it returns null and the
// lines render as plain text.
function useHighlightedLines(code: string, lang: string | undefined): string[] | null {
  const [result, setResult] = useState<{ code: string; lines: string[] | null } | null>(null);

  useEffect(() => {
    if (!lang) {
      return;
    }
    let cancelled = false;
    async function run(language: string) {
      const lines = await highlightLines(code, language);
      if (!cancelled) {
        setResult({ code, lines });
      }
    }
    void run(lang);
    return () => {
      cancelled = true;
    };
  }, [code, lang]);

  return lang && result?.code === code ? result.lines : null;
}

function LineNumber({ value }: { value: number | null }) {
  // The number is drawn from the attribute, so copying a selection copies
  // only code.
  return <td className="diff-num" data-line-number={value ?? undefined} />;
}

// Where a diff line sits in the highlighted text of its side.
interface SideSlot {
  side: "old" | "new";
  index: number;
}

interface DiffSides {
  oldCode: string;
  newCode: string;
  // One slot per line, per hunk, in display order.
  slots: SideSlot[][];
  lineCount: number;
}

// splitSides builds the old side (context and deleted lines) and the new
// side (context and added lines) of a file, each highlighted on its own so
// a deleted line opening a comment or string cannot colour the added lines.
// Context lines take their HTML from the new side.
function splitSides(file: DiffFile): DiffSides {
  const oldLines: string[] = [];
  const newLines: string[] = [];
  const slots: SideSlot[][] = [];
  for (const hunk of file.hunks) {
    const hunkSlots: SideSlot[] = [];
    for (const line of hunk.lines) {
      if (line.kind === "del") {
        hunkSlots.push({ side: "old", index: oldLines.length });
        oldLines.push(line.text);
        continue;
      }
      if (line.kind === "ctx") {
        oldLines.push(line.text);
      }
      hunkSlots.push({ side: "new", index: newLines.length });
      newLines.push(line.text);
    }
    slots.push(hunkSlots);
  }
  return {
    oldCode: oldLines.join("\n"),
    newCode: newLines.join("\n"),
    slots,
    lineCount: Math.max(oldLines.length, newLines.length),
  };
}

function DiffBody({ file }: { file: DiffFile }) {
  const { oldCode, newCode, slots, lineCount } = splitSides(file);
  const lang = lineCount <= HIGHLIGHT_LINES ? diffFileLang(file) : undefined;
  const oldHtml = useHighlightedLines(oldCode, lang);
  const newHtml = useHighlightedLines(newCode, lang);

  if (file.status === "binary") {
    return <p className="diff-note">Binary file not shown.</p>;
  }
  if (file.hunks.length === 0) {
    return (
      <p className="diff-note">
        {file.status === "renamed" ? "File renamed without changes." : "No content changes."}
      </p>
    );
  }

  return (
    <div className="diff-scroll">
      <table className="diff-table">
        <tbody>
          {file.hunks.map((hunk, hunkIndex) => (
            // A hunk header carries its line ranges, so it is unique in a file.
            <HunkRows key={hunk.header} header={hunk.header}>
              {hunk.lines.map((line, lineIndex) => {
                const slot = slots[hunkIndex][lineIndex];
                const lineHtml = (slot.side === "old" ? oldHtml : newHtml)?.[slot.index];
                return (
                  <tr
                    key={`${slot.side}:${slot.index}`}
                    className={`diff-row diff-row-${line.kind}`}
                  >
                    <LineNumber value={line.oldNo} />
                    <LineNumber value={line.newNo} />
                    <td className="diff-code" data-marker={MARKER[line.kind]}>
                      {lineHtml === undefined ? (
                        <span className="diff-text">{line.text}</span>
                      ) : (
                        <span
                          className="diff-text"
                          dangerouslySetInnerHTML={{ __html: lineHtml }}
                        />
                      )}
                      {line.noNewline && (
                        <span
                          className="diff-eof"
                          role="img"
                          aria-label="No newline at end of file"
                          title="No newline at end of file"
                        >
                          ⊘
                        </span>
                      )}
                    </td>
                  </tr>
                );
              })}
            </HunkRows>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function HunkRows({ header, children }: { header: string; children: ReactNode }) {
  return (
    <>
      <tr className="diff-row diff-row-hunk">
        <td className="diff-num" colSpan={2} />
        <td className="diff-code diff-hunk-header">{header}</td>
      </tr>
      {children}
    </>
  );
}

function StatusBadge({ status }: { status: DiffFileStatus }) {
  return (
    <span className={`diff-status diff-status-${status}`} title={STATUS_LABEL[status]}>
      <span aria-hidden="true">{STATUS_LETTER[status]}</span>
      <span className="sr-only">{STATUS_LABEL[status]}</span>
    </span>
  );
}

function ChangeCounts({ file }: { file: DiffFile }) {
  if (file.status === "binary") {
    return <span className="diff-counts diff-counts-muted">bin</span>;
  }
  return (
    <span className="diff-counts">
      <span className="diff-count-add">+{file.additions}</span>
      <span className="diff-count-del">−{file.deletions}</span>
    </span>
  );
}

function FilePath({ file }: { file: DiffFile }) {
  if (file.status === "renamed") {
    return (
      <span className="diff-path" title={`${file.oldPath} → ${file.newPath}`}>
        <span className="diff-path-old">{file.oldPath}</span>
        <span className="diff-path-arrow" aria-label="renamed to">
          →
        </span>
        {file.newPath}
      </span>
    );
  }
  const path = diffFilePath(file);
  return (
    <span className="diff-path" title={path}>
      {path}
    </span>
  );
}

function FileSection({
  file,
  id,
  open,
  onToggle,
  sectionRef,
}: {
  file: DiffFile;
  id: string;
  open: boolean;
  onToggle: () => void;
  sectionRef: (element: HTMLElement | null) => void;
}) {
  const bodyId = `${id}-body`;
  return (
    <section id={id} ref={sectionRef} className="diff-file" aria-label={diffFilePath(file)}>
      <h3 className="diff-file-header">
        <button
          type="button"
          className="diff-file-toggle"
          aria-expanded={open}
          // The body is only rendered while open, so a collapsed toggle
          // points at nothing.
          aria-controls={open ? bodyId : undefined}
          onClick={onToggle}
        >
          <ChevronRight size={14} className="diff-chevron" aria-hidden="true" />
          <StatusBadge status={file.status} />
          <FilePath file={file} />
          <ChangeCounts file={file} />
        </button>
      </h3>
      {open ? (
        <div id={bodyId}>
          <DiffBody file={file} />
        </div>
      ) : (
        changedLines(file) > COLLAPSE_LINES && (
          <p className="diff-note">
            Large diff ({changedLines(file).toLocaleString()} lines) collapsed.
          </p>
        )
      )}
    </section>
  );
}

function FileList({
  files,
  idFor,
  onSelect,
}: {
  files: DiffFile[];
  idFor: (index: number) => string;
  onSelect: (index: number) => void;
}) {
  return (
    <nav className="diff-file-list" aria-label="Changed files">
      <ul>
        {files.map((file, index) => (
          <li key={fileKey(file)}>
            <a
              href={`#${idFor(index)}`}
              className="diff-file-link"
              onClick={(event) => {
                event.preventDefault();
                onSelect(index);
              }}
            >
              <StatusBadge status={file.status} />
              <span className="diff-file-link-path" title={diffFilePath(file)}>
                {diffFilePath(file).split("/").at(-1)}
                <span className="diff-file-link-dir">
                  {diffFilePath(file).split("/").slice(0, -1).join("/")}
                </span>
              </span>
              <ChangeCounts file={file} />
            </a>
          </li>
        ))}
      </ul>
    </nav>
  );
}

function DiffState({ children, tone }: { children: ReactNode; tone?: "error" | "loading" }) {
  return (
    <div className={`diff-state ${tone ? `diff-state-${tone}` : ""}`} role="status">
      {children}
    </div>
  );
}

interface DiffViewerProps {
  files: DiffFile[];
  isLoading?: boolean;
  error?: string;
  // Show the changed-file list beside the diff (the review page's Files
  // changed tab); the narrow context panel leaves it out.
  fileList?: boolean;
  // The server cut the diff at its 5 MB cap.
  truncated?: boolean;
}

export function DiffViewer({
  files,
  isLoading,
  error,
  fileList = false,
  truncated = false,
}: DiffViewerProps) {
  const prefix = useId();
  // Files whose open state the reviewer flipped from its default.
  const [toggled, setToggled] = useState<ReadonlySet<string>>(() => new Set());
  // Each file's section, so the file list can scroll to it.
  const sections = useRef(new Map<string, HTMLElement>());

  if (error) {
    return <DiffState tone="error">{error}</DiffState>;
  }
  if (isLoading) {
    return <DiffState tone="loading">Loading diff…</DiffState>;
  }
  if (files.length === 0) {
    return <DiffState>No changes</DiffState>;
  }

  const idFor = (index: number) => `${prefix}-file-${index}`;
  const isOpen = (file: DiffFile) =>
    toggled.has(fileKey(file)) === changedLines(file) > COLLAPSE_LINES;
  const toggle = (file: DiffFile) => {
    setToggled((current) => {
      const next = new Set(current);
      const key = fileKey(file);
      if (!next.delete(key)) {
        next.add(key);
      }
      return next;
    });
  };
  const select = (index: number) => {
    const file = files[index];
    if (!isOpen(file)) {
      toggle(file);
    }
    const reduceMotion = globalThis.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
    sections.current
      .get(fileKey(file))
      ?.scrollIntoView({ block: "start", behavior: reduceMotion ? "auto" : "smooth" });
  };

  const additions = files.reduce((sum, file) => sum + file.additions, 0);
  const deletions = files.reduce((sum, file) => sum + file.deletions, 0);

  return (
    <div className={`diff-viewer ${fileList ? "diff-viewer-with-list" : ""}`}>
      <div className="diff-summary">
        <span>
          {files.length} {files.length === 1 ? "file" : "files"} changed
        </span>
        <span className="diff-count-add">+{additions.toLocaleString()}</span>
        <span className="diff-count-del">−{deletions.toLocaleString()}</span>
      </div>
      {truncated && (
        <p className="diff-truncated" role="note">
          Diff truncated at 5 MB. The last file shown may be incomplete, and later files are
          missing; see the full diff on the PR.
        </p>
      )}
      {fileList && <FileList files={files} idFor={idFor} onSelect={select} />}
      <div className="diff-files">
        {files.map((file, index) => (
          <FileSection
            key={fileKey(file)}
            file={file}
            id={idFor(index)}
            open={isOpen(file)}
            onToggle={() => toggle(file)}
            sectionRef={(element) => {
              const key = fileKey(file);
              if (element) {
                sections.current.set(key, element);
              } else {
                sections.current.delete(key);
              }
            }}
          />
        ))}
      </div>
    </div>
  );
}
