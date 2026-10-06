import { useEffect, useRef, useState } from "react";
import type { KeyboardEvent, ReactNode } from "react";
import { ChevronLeft, ChevronRight, X } from "lucide-react";
import { useProofText, formatDuration } from "~/client";
import type { ProofView } from "~/client";
import { MarkdownBody } from "./MarkdownBody";

// ── Meta parsing ────────────────────────────────────────────
// ProofView.meta is free-form JSON written by agents through
// `polaris proof add --meta-json`. Nothing about its shape is trusted:
// every field is narrowed here before the UI reads it.

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function readNumber(rec: Record<string, unknown>, key: string): number | null {
  const v = rec[key];
  return typeof v === "number" && Number.isFinite(v) ? v : null;
}

function readString(rec: Record<string, unknown>, key: string): string | null {
  const v = rec[key];
  return typeof v === "string" && v !== "" ? v : null;
}

export interface TestFailure {
  name: string;
  message: string | null;
  file: string | null;
  line: number | null;
}

export interface TestsMeta {
  // false when the item carries only a note (no runner detected).
  counted: boolean;
  passed: number;
  failed: number;
  skipped: number;
  durationS: number | null;
  // null when the runner did not measure coverage; never shown as 0%.
  coveragePct: number | null;
  coverageDeltaPct: number | null;
  runner: string | null;
  note: string | null;
  failures: TestFailure[];
}

function parseFailure(value: unknown): TestFailure | null {
  if (!isRecord(value)) {
    return null;
  }
  const name = readString(value, "name");
  if (name === null) {
    return null;
  }
  return {
    name,
    message: readString(value, "message"),
    file: readString(value, "file"),
    line: readNumber(value, "line"),
  };
}

/** Narrows a tests item's meta (phase 28 schema plus phase 39's runner). */
export function parseTestsMeta(meta: unknown): TestsMeta | null {
  if (!isRecord(meta)) {
    return null;
  }
  const passed = readNumber(meta, "passed");
  const failed = readNumber(meta, "failed");
  const note = readString(meta, "note");
  // A run with no runner registers only a note; anything else needs counts.
  if ((passed === null || failed === null) && note === null) {
    return null;
  }
  const rawFailures = meta.failures;
  const failures = Array.isArray(rawFailures)
    ? rawFailures.map((f) => parseFailure(f)).filter((f) => f !== null)
    : [];
  return {
    counted: passed !== null && failed !== null,
    passed: passed ?? 0,
    failed: failed ?? failures.length,
    skipped: readNumber(meta, "skipped") ?? 0,
    durationS: readNumber(meta, "duration_s"),
    coveragePct: readNumber(meta, "coverage_pct"),
    coverageDeltaPct: readNumber(meta, "coverage_delta_pct"),
    runner: readString(meta, "runner"),
    note,
    failures,
  };
}

export interface PerfMetric {
  name: string;
  unit: string;
  better: string;
  runs: number | null;
  thresholdPct: number | null;
  base: number;
  head: number;
  baseIQR: [number, number] | null;
  headIQR: [number, number] | null;
  baseRange: [number, number] | null;
  headRange: [number, number] | null;
  // null when the base was 0, so no percentage exists.
  changePct: number | null;
  verdict: string | null;
}

export interface PerfMeta {
  baseSHA: string | null;
  metrics: PerfMetric[];
  // Counted from the metrics' verdicts rather than read from the meta.
  regressions: number;
}

function readRange(rec: Record<string, unknown>, key: string): [number, number] | null {
  const v = rec[key];
  if (!Array.isArray(v) || v.length !== 2) {
    return null;
  }
  const [min, max]: unknown[] = v;
  return typeof min === "number" && typeof max === "number" ? [min, max] : null;
}

function parsePerfMetric(value: unknown): PerfMetric | null {
  if (!isRecord(value)) {
    return null;
  }
  const name = readString(value, "name");
  const base = readNumber(value, "base");
  const head = readNumber(value, "head");
  if (name === null || base === null || head === null) {
    return null;
  }
  return {
    name,
    unit: readString(value, "unit") ?? "",
    better: readString(value, "better") ?? "lower",
    runs: readNumber(value, "runs"),
    thresholdPct: readNumber(value, "threshold_pct"),
    base,
    head,
    baseIQR: readRange(value, "base_iqr"),
    headIQR: readRange(value, "head_iqr"),
    baseRange: readRange(value, "base_range"),
    headRange: readRange(value, "head_range"),
    changePct: readNumber(value, "change_pct"),
    verdict: readString(value, "verdict"),
  };
}

/** Narrows a perf item's meta, as `polaris proof add --kind perf` stores it. */
export function parsePerfMeta(meta: unknown): PerfMeta | null {
  if (!isRecord(meta) || !Array.isArray(meta.metrics)) {
    return null;
  }
  const metrics = meta.metrics.map((m) => parsePerfMetric(m)).filter((m) => m !== null);
  if (metrics.length === 0) {
    return null;
  }
  return {
    baseSHA: readString(meta, "base_sha"),
    metrics,
    regressions: metrics.filter((m) => m.verdict === "regressed").length,
  };
}

export interface DocsFile {
  // Unique within one item even when the manifest repeats a path.
  key: string;
  path: string;
  summary: string | null;
}

/** Narrows a docs item's meta: `{files: [{path, summary}]}`. */
export function parseDocsFiles(meta: unknown): DocsFile[] {
  if (!isRecord(meta) || !Array.isArray(meta.files)) {
    return [];
  }
  const files: DocsFile[] = [];
  const seen = new Map<string, number>();
  for (const entry of meta.files) {
    if (!isRecord(entry)) {
      continue;
    }
    const path = readString(entry, "path");
    if (path === null) {
      continue;
    }
    const repeat = seen.get(path) ?? 0;
    seen.set(path, repeat + 1);
    files.push({
      key: repeat === 0 ? path : `${path}#${repeat}`,
      path,
      summary: readString(entry, "summary"),
    });
  }
  return files;
}

// ── Formatting ──────────────────────────────────────────────

export function shortSHA(sha: string): string {
  return sha.slice(0, 7);
}

export function formatCoverage(pct: number | null): string {
  return pct === null ? "—" : `${pct.toFixed(1)}%`;
}

function formatDelta(pct: number): string {
  if (pct === 0) {
    return "±0.0";
  }
  return pct > 0 ? `+${pct.toFixed(1)}` : `−${Math.abs(pct).toFixed(1)}`;
}

const RUNNER_LABEL: Record<string, string> = {
  xcresult: "xcresult",
  gotest: "go test",
  junit: "JUnit",
  none: "no runner",
};

// ── Stamp: title, SHA, stage, stale flag ────────────────────

export function ProofStamp({ item, children }: { item: ProofView; children?: ReactNode }) {
  return (
    <div className="proof-stamp">
      <span className="proof-stamp-title">{item.title}</span>
      <span className="proof-stamp-tags">
        {children}
        {item.stage && <span className="proof-tag">{item.stage}</span>}
        <code className="proof-sha" title={item.sha}>
          {shortSHA(item.sha)}
        </code>
        {item.stale && (
          <span
            className="proof-tag proof-tag-stale"
            title="Code changed after this proof was recorded"
          >
            Stale
          </span>
        )}
      </span>
    </div>
  );
}

function Caption({ text }: { text: string | undefined }) {
  return text ? <p className="proof-caption">{text}</p> : null;
}

// ── Video ───────────────────────────────────────────────────

export function DemoVideo({ item }: { item: ProofView }) {
  return (
    <figure className="proof-item">
      <ProofStamp item={item} />
      {/* preload=metadata fetches the duration only; the proof route serves
          Range requests, so seeking loads just the bytes it needs. */}
      {/* oxlint-disable-next-line jsx-a11y/media-has-caption -- proof videos are silent screen recordings; no caption track exists */}
      <video className="proof-video" controls preload="metadata" src={item.url}>
        <a href={item.url}>Download {item.title}</a>
      </video>
      <Caption text={item.caption} />
    </figure>
  );
}

// ── Screenshots ─────────────────────────────────────────────

export function ScreenshotGallery({ items }: { items: ProofView[] }) {
  const [openIndex, setOpenIndex] = useState<number | null>(null);
  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const open = openIndex === null ? undefined : items[openIndex];

  function close() {
    setOpenIndex(null);
    triggerRef.current?.focus();
  }

  return (
    <>
      <ul className="proof-gallery">
        {items.map((item, i) => (
          <li key={item.id} className="proof-shot">
            <button
              type="button"
              className="proof-shot-button"
              aria-label={`Open screenshot: ${item.title}`}
              onClick={(e) => {
                triggerRef.current = e.currentTarget;
                setOpenIndex(i);
              }}
            >
              <img src={item.url} alt={item.title} loading="lazy" decoding="async" />
            </button>
            <ProofStamp item={item} />
            <Caption text={item.caption} />
          </li>
        ))}
      </ul>
      {open && openIndex !== null && (
        <Lightbox
          item={open}
          position={openIndex + 1}
          count={items.length}
          onClose={close}
          onStep={(delta) => setOpenIndex((items.length + openIndex + delta) % items.length)}
        />
      )}
    </>
  );
}

function Lightbox({
  item,
  position,
  count,
  onClose,
  onStep,
}: {
  item: ProofView;
  position: number;
  count: number;
  onClose: () => void;
  onStep: (delta: number) => void;
}) {
  const dialogRef = useRef<HTMLDivElement>(null);

  // Lock page scroll while the lightbox is open; restore whatever the
  // body had before on close.
  useEffect(() => {
    const { body } = document;
    const previous = body.style.overflow;
    body.style.overflow = "hidden";
    return () => {
      body.style.overflow = previous;
    };
  }, []);
  const multiple = count > 1;

  function handleKeyDown(e: KeyboardEvent<HTMLDivElement>) {
    if (e.key === "Escape") {
      e.preventDefault();
      onClose();
    } else if (e.key === "Tab") {
      trapFocus(e, dialogRef.current);
    } else if (multiple && (e.key === "ArrowLeft" || e.key === "ArrowRight")) {
      e.preventDefault();
      onStep(e.key === "ArrowLeft" ? -1 : 1);
    }
  }

  return (
    <div
      ref={dialogRef}
      className="proof-lightbox"
      role="dialog"
      aria-modal="true"
      aria-label={`Screenshot: ${item.title}`}
      onKeyDown={handleKeyDown}
      onClick={(e) => {
        if (e.target === e.currentTarget) {
          onClose();
        }
      }}
    >
      <figure className="proof-lightbox-figure">
        <img src={item.url} alt={item.title} />
        <figcaption className="proof-lightbox-caption">
          <span>{item.caption ?? item.title}</span>
          {multiple && (
            <span className="proof-lightbox-count">
              {position} / {count}
            </span>
          )}
        </figcaption>
      </figure>
      {multiple && (
        <>
          <button
            type="button"
            className="proof-lightbox-btn proof-lightbox-prev"
            aria-label="Previous screenshot"
            onClick={() => onStep(-1)}
          >
            <ChevronLeft size={20} aria-hidden />
          </button>
          <button
            type="button"
            className="proof-lightbox-btn proof-lightbox-next"
            aria-label="Next screenshot"
            onClick={() => onStep(1)}
          >
            <ChevronRight size={20} aria-hidden />
          </button>
        </>
      )}
      <button
        type="button"
        className="proof-lightbox-btn proof-lightbox-close"
        aria-label="Close"
        onClick={onClose}
        autoFocus
      >
        <X size={18} aria-hidden />
      </button>
    </div>
  );
}

// trapFocus keeps Tab and Shift+Tab cycling inside the open dialog.
function trapFocus(e: KeyboardEvent<HTMLDivElement>, root: HTMLDivElement | null) {
  if (!root) {
    return;
  }
  const focusable = [...root.querySelectorAll<HTMLElement>("button")];
  const first = focusable.at(0);
  const last = focusable.at(-1);
  if (!first || !last) {
    return;
  }
  if (e.shiftKey && document.activeElement === first) {
    e.preventDefault();
    last.focus();
  } else if (!e.shiftKey && document.activeElement === last) {
    e.preventDefault();
    first.focus();
  }
}

// ── Tests ───────────────────────────────────────────────────

function failureLocation(f: TestFailure): string | null {
  if (f.file === null) {
    return null;
  }
  return f.line === null ? f.file : `${f.file}:${f.line}`;
}

export function TestsTable({ item }: { item: ProofView }) {
  const meta = parseTestsMeta(item.meta);
  const runner = meta?.runner ? (RUNNER_LABEL[meta.runner] ?? meta.runner) : null;

  return (
    <div className="proof-item">
      <ProofStamp item={item}>
        {runner && <span className="proof-tag proof-tag-runner">{runner}</span>}
      </ProofStamp>
      {meta === null ? (
        <p className="proof-note">
          No readable results in the meta. <a href={item.url}>Open the report</a>.
        </p>
      ) : (
        <TestsResults meta={meta} />
      )}
      <Caption text={item.caption} />
    </div>
  );
}

function TestsResults({ meta }: { meta: TestsMeta }) {
  const ran = meta.passed + meta.failed + meta.skipped > 0;
  // Failures with details come first, then any failures the meta counts
  // but does not describe, then the passing and skipped totals.
  const undescribed = Math.max(0, meta.failed - meta.failures.length);

  if (!meta.counted) {
    return meta.note ? <p className="proof-note">{meta.note}</p> : null;
  }

  return (
    <>
      <dl className="proof-stats">
        <Stat label="Passed" value={String(meta.passed)} tone="pass" />
        <Stat label="Failed" value={String(meta.failed)} tone={meta.failed > 0 ? "fail" : null} />
        <Stat label="Skipped" value={String(meta.skipped)} tone={null} />
        <Stat
          label="Duration"
          value={meta.durationS === null ? "—" : formatDuration(Math.round(meta.durationS))}
          tone={null}
        />
        <Stat
          label="Coverage"
          value={formatCoverage(meta.coveragePct)}
          detail={
            meta.coveragePct !== null && meta.coverageDeltaPct !== null
              ? formatDelta(meta.coverageDeltaPct)
              : null
          }
          tone={null}
        />
      </dl>
      {meta.note && <p className="proof-note">{meta.note}</p>}
      {ran && (
        <table className="proof-tests-table">
          <thead>
            <tr>
              <th scope="col">Result</th>
              <th scope="col">Test</th>
              <th scope="col">Detail</th>
            </tr>
          </thead>
          <tbody>
            {meta.failures.map((f) => (
              // A name can repeat across packages; the location tells them apart.
              <tr key={`${f.name}@${f.file ?? ""}:${f.line ?? ""}`} className="proof-row-fail">
                <td>
                  <span className="proof-result proof-result-fail">Fail</span>
                </td>
                <td className="proof-test-name">{f.name}</td>
                <td>
                  {failureLocation(f) && (
                    <code className="proof-test-loc">{failureLocation(f)}</code>
                  )}
                  {f.message && <span className="proof-test-msg">{f.message}</span>}
                </td>
              </tr>
            ))}
            {undescribed > 0 && (
              <SummaryRow tone="fail" label="Fail" text={`${undescribed} more failed`} />
            )}
            {meta.passed > 0 && (
              <SummaryRow tone="pass" label="Pass" text={`${meta.passed} passed`} />
            )}
            {meta.skipped > 0 && (
              <SummaryRow tone="skip" label="Skip" text={`${meta.skipped} skipped`} />
            )}
          </tbody>
        </table>
      )}
    </>
  );
}

function Stat({
  label,
  value,
  detail = null,
  tone,
}: {
  label: string;
  value: string;
  detail?: string | null;
  tone: "pass" | "fail" | null;
}) {
  return (
    <div className="proof-stat">
      <dt>{label}</dt>
      <dd className={tone ? `proof-stat-${tone}` : undefined}>
        {value}
        {detail && <span className="proof-stat-detail">{detail}</span>}
      </dd>
    </div>
  );
}

function SummaryRow({
  tone,
  label,
  text,
}: {
  tone: "pass" | "fail" | "skip";
  label: string;
  text: string;
}) {
  return (
    <tr className={`proof-row-${tone}`}>
      <td>
        <span className={`proof-result proof-result-${tone}`}>{label}</span>
      </td>
      <td className="proof-test-name proof-test-summary" colSpan={2}>
        {text}
      </td>
    </tr>
  );
}

// ── Performance ─────────────────────────────────────────────

const VERDICT_LABEL: Record<string, string> = {
  improved: "Improved",
  regressed: "Regressed",
  "worse, within threshold": "Worse, within threshold",
  "no measurable difference": "No measurable difference",
  inconclusive: "Inconclusive",
};

const VERDICT_TONE: Record<string, "pass" | "fail"> = {
  improved: "pass",
  regressed: "fail",
};

// PerfSide is a median with its interquartile range, which the verdict is
// judged by, and its full range.
function PerfSide({
  value,
  unit,
  iqr,
  range,
}: {
  value: number;
  unit: string;
  iqr: [number, number] | null;
  range: [number, number] | null;
}) {
  const spans = [
    iqr ? `IQR ${iqr[0]}–${iqr[1]}` : null,
    range ? `range ${range[0]}–${range[1]}` : null,
  ].filter((span) => span !== null);
  return (
    <>
      {value} {unit}
      {spans.length > 0 && <span className="proof-perf-range">{spans.join(" · ")}</span>}
    </>
  );
}

export function PerfTable({ item }: { item: ProofView }) {
  const meta = parsePerfMeta(item.meta);
  return (
    <div className="proof-item">
      <ProofStamp item={item}>
        {meta?.baseSHA && (
          <span className="proof-tag">
            base <code>{shortSHA(meta.baseSHA)}</code>
          </span>
        )}
        {meta !== null && meta.regressions > 0 && (
          <span className="proof-tag proof-tag-stale">
            {meta.regressions} {meta.regressions === 1 ? "regression" : "regressions"}
          </span>
        )}
      </ProofStamp>
      {meta === null ? (
        <p className="proof-note">
          No readable measurements in the meta. <a href={item.url}>Open the notes</a>.
        </p>
      ) : (
        <table className="proof-tests-table proof-perf-table">
          <thead>
            <tr>
              <th scope="col">Metric</th>
              <th scope="col">Base</th>
              <th scope="col">Head</th>
              <th scope="col">Change</th>
              <th scope="col">Verdict</th>
            </tr>
          </thead>
          <tbody>
            {meta.metrics.map((m) => (
              <tr key={m.name} className={m.verdict === "regressed" ? "proof-row-fail" : undefined}>
                <td className="proof-test-name">
                  {m.name}
                  <span className="proof-perf-detail">
                    {[
                      m.runs === null ? null : `${m.runs} runs`,
                      `${m.better} is better`,
                      m.thresholdPct === null ? null : `threshold ${m.thresholdPct}%`,
                    ]
                      .filter((part) => part !== null)
                      .join(" · ")}
                  </span>
                </td>
                <td>
                  <PerfSide value={m.base} unit={m.unit} iqr={m.baseIQR} range={m.baseRange} />
                </td>
                <td>
                  <PerfSide value={m.head} unit={m.unit} iqr={m.headIQR} range={m.headRange} />
                </td>
                <td>{m.changePct === null ? "—" : `${formatDelta(m.changePct)}%`}</td>
                <td>
                  {m.verdict && (
                    <span
                      className={`proof-result proof-result-${VERDICT_TONE[m.verdict] ?? "skip"}`}
                    >
                      {VERDICT_LABEL[m.verdict] ?? m.verdict}
                    </span>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      <Caption text={item.caption} />
      <ProofMarkdown item={item} />
    </div>
  );
}

// ── Markdown proof (docs, quality) ──────────────────────────

export function ProofMarkdown({ item }: { item: ProofView }) {
  const { data, isLoading, error } = useProofText(item.url);
  if (isLoading) {
    return <p className="proof-note">Loading {item.title}…</p>;
  }
  if (error) {
    return (
      <p className="proof-note proof-note-error">
        Failed to load {item.title}: {error.message}
      </p>
    );
  }
  return data ? <MarkdownBody text={data} /> : null;
}

export function DocsChanges({ item }: { item: ProofView }) {
  const files = parseDocsFiles(item.meta);
  return (
    <div className="proof-item">
      <ProofStamp item={item} />
      {files.length > 0 && (
        <ul className="proof-docs-files">
          {files.map((f) => (
            <li key={f.key}>
              <code>{f.path}</code>
              {f.summary && <span>{f.summary}</span>}
            </li>
          ))}
        </ul>
      )}
      <ProofMarkdown item={item} />
    </div>
  );
}

export function QualityNotes({ item }: { item: ProofView }) {
  return (
    <div className="proof-item">
      <ProofStamp item={item} />
      <ProofMarkdown item={item} />
    </div>
  );
}
