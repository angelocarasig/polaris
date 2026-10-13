import { useCallback, useRef, useState } from "react";
import type { KeyboardEvent, ReactNode } from "react";
import { compact, monthLabel, monthShort, niceTicks } from "./format";

// The plot's frame in pixels. Its width is the card's, measured, so text
// draws at its true size; DEFAULT_W stands in until it is measured.
const DEFAULT_W = 520;
const H = 196;
const TOP = 14;
const BOTTOM = 26;
const LEFT = 40;
const BAR_MAX = 24;
// Right margins: room for the last column, or for direct end labels.
const RIGHT = 16;
const RIGHT_LABELS = 96;

// ── Tooltip ─────────────────────────────────────────────────

interface TipRow {
  color: string;
  name: string;
  value: string;
}

interface Tip {
  // Where it points, in percent of the plot's box.
  x: number;
  y: number;
  label: string;
  value?: string;
  rows?: TipRow[];
}

function Tooltip({ tip }: { tip: Tip }) {
  return (
    <div
      role="tooltip"
      className={`trust-tip ${tip.x > 70 ? "trust-tip-left" : ""}`}
      style={{ left: `${tip.x}%`, top: `${tip.y}%` }}
    >
      {tip.value !== undefined && <strong className="trust-tip-value">{tip.value}</strong>}
      <span className="trust-tip-label">{tip.label}</span>
      {tip.rows && (
        <ul className="trust-tip-rows">
          {tip.rows.map((row) => (
            <li key={row.name}>
              <span
                className="trust-key-line"
                style={{ background: row.color }}
                aria-hidden="true"
              />
              <strong>{row.value}</strong>
              <span>{row.name}</span>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

// HitBand is a mark's hit target: the whole band of its month, bigger than
// the mark, showing the tooltip on hover and on keyboard focus alike.
function HitBand({
  x,
  width,
  label,
  stop,
  onShow,
  onHide,
  onFocus,
}: {
  x: number;
  width: number;
  label: string;
  // The chart's one tab stop; the arrow keys reach the other marks.
  stop: boolean;
  onShow: () => void;
  onHide: () => void;
  onFocus: () => void;
}) {
  return (
    <rect
      x={x}
      y={TOP}
      width={width}
      height={H - TOP - BOTTOM}
      className="trust-hit"
      role="img"
      aria-label={label}
      data-mark=""
      tabIndex={stop ? 0 : -1}
      onPointerEnter={onShow}
      onPointerLeave={onHide}
      onFocus={() => {
        onFocus();
        onShow();
      }}
      onBlur={onHide}
      onKeyDown={moveBetweenMarks}
    />
  );
}

// moveBetweenMarks moves focus to the chart's next or previous mark, or
// its first or last, so a chart is one tab stop that the arrow keys walk.
// Focus shows each mark's tooltip, as hovering does.
function moveBetweenMarks(event: KeyboardEvent<Element>) {
  const marks = [
    ...(event.currentTarget
      .closest("[data-marks]")
      ?.querySelectorAll<HTMLElement | SVGElement>("[data-mark]") ?? []),
  ];
  const at = marks.indexOf(event.currentTarget as HTMLElement | SVGElement);
  const step: Record<string, number> = {
    ArrowRight: at + 1,
    ArrowDown: at + 1,
    ArrowLeft: at - 1,
    ArrowUp: at - 1,
    Home: 0,
    End: marks.length - 1,
  };
  const next = step[event.key];
  if (next === undefined || at === -1) {
    return;
  }
  event.preventDefault();
  marks[Math.max(0, Math.min(marks.length - 1, next))]?.focus();
}

// useTabStop is which of a chart's marks holds its tab stop: the one last
// focused, else the latest.
function useTabStop(last: number): [number, (i: number) => void] {
  const [focused, setFocused] = useState<number | null>(null);
  return [focused ?? last, setFocused];
}

// usePlotWidth is the plot's rendered width in pixels, kept up to date as
// the card resizes.
function usePlotWidth(): [(el: HTMLDivElement | null) => void, number] {
  const [width, setWidth] = useState(DEFAULT_W);
  const observer = useRef<ResizeObserver | null>(null);
  const ref = useCallback((el: HTMLDivElement | null) => {
    observer.current?.disconnect();
    observer.current = null;
    if (!el || typeof ResizeObserver === "undefined") {
      return;
    }
    observer.current = new ResizeObserver(([entry]) => {
      const measured = Math.round(entry.contentRect.width);
      if (measured > 0) {
        setWidth(measured);
      }
    });
    observer.current.observe(el);
  }, []);
  return [ref, width];
}

// ── Frame: gridlines and axes ───────────────────────────────

interface Frame {
  w: number;
  right: number;
  ticks: number[];
  y: (value: number) => number;
  band: number;
  cx: (i: number) => number;
}

function frame({
  count,
  max,
  right,
  width,
}: {
  count: number;
  max: number;
  right: number;
  width: number;
}): Frame {
  const ticks = niceTicks(max);
  const top = ticks.at(-1) ?? 1;
  const plotH = H - TOP - BOTTOM;
  const band = (width - LEFT - right) / Math.max(count, 1);
  return {
    w: width,
    right,
    ticks,
    y: (value) => TOP + plotH - (value / top) * plotH,
    band,
    cx: (i) => LEFT + band * (i + 0.5),
  };
}

function Axes({
  f,
  months,
  format,
}: {
  f: Frame;
  months: string[];
  format?: (v: number) => string;
}) {
  // Every month labelled while they fit; past eight, every other one,
  // counted back from the latest.
  const every = months.length > 8 ? 2 : 1;
  return (
    <g className="trust-axes" aria-hidden="true">
      {f.ticks.map((tick) => (
        <g key={tick}>
          <line
            x1={LEFT}
            x2={f.w - f.right}
            y1={f.y(tick)}
            y2={f.y(tick)}
            className={tick === 0 ? "trust-baseline" : "trust-gridline"}
          />
          <text x={LEFT - 8} y={f.y(tick)} dy="0.32em" textAnchor="end" className="trust-tick">
            {format ? format(tick) : compact(tick)}
          </text>
        </g>
      ))}
      {months.map((month, i) =>
        (months.length - 1 - i) % every === 0 ? (
          <text key={month} x={f.cx(i)} y={H - 8} textAnchor="middle" className="trust-tick">
            {monthShort(month)}
          </text>
        ) : null,
      )}
    </g>
  );
}

interface Box {
  x: number;
  y: number;
  w: number;
  h: number;
}

// columnPath is a column with a 4px rounded data-end, square at the baseline.
function columnPath({ x, y, w, h }: Box): string {
  const r = Math.min(4, w / 2, h);
  return `M${x},${y + h}V${y + r}Q${x},${y} ${x + r},${y}H${x + w - r}Q${x + w},${y} ${x + w},${y + r}V${y + h}Z`;
}

function Plot({
  label,
  children,
  tip,
  width,
  plotRef,
}: {
  label: string;
  children: ReactNode;
  tip: Tip | null;
  width: number;
  plotRef: (el: HTMLDivElement | null) => void;
}) {
  return (
    <div className="trust-plot" ref={plotRef} data-marks="">
      <svg viewBox={`0 0 ${width} ${H}`} role="group" aria-label={label} className="trust-svg">
        {children}
      </svg>
      {tip && <Tooltip tip={tip} />}
    </div>
  );
}

// ── Columns: one series by month ────────────────────────────

export interface ColumnsProps {
  label: string;
  months: string[];
  values: (number | null)[];
  color: string;
  format: (value: number) => string;
  // The axis ticks' format, when not format.
  tickFormat?: (value: number) => string;
  // The tooltip's noun after the month, such as "merged".
  unit?: string;
}

export function Columns({ label, months, values, color, format, tickFormat, unit }: ColumnsProps) {
  const [tip, setTip] = useState<Tip | null>(null);
  const [plotRef, width] = usePlotWidth();
  const f = frame({
    count: months.length,
    max: Math.max(0, ...values.map((v) => v ?? 0)),
    right: RIGHT,
    width,
  });
  const barW = Math.min(BAR_MAX, f.band * 0.56);
  const last = values.findLastIndex((v) => v !== null);
  const lastValue = last === -1 ? null : values[last];
  const [stop, setStop] = useTabStop(months.length - 1);
  return (
    <Plot label={label} tip={tip} width={width} plotRef={plotRef}>
      <Axes f={f} months={months} format={tickFormat ?? format} />
      {months.map((month, i) => {
        const value = values[i];
        if (value === null || value <= 0) {
          return null;
        }
        const y = f.y(value);
        return (
          <path
            key={month}
            d={columnPath({ x: f.cx(i) - barW / 2, y, w: barW, h: f.y(0) - y })}
            fill={color}
          />
        );
      })}
      {lastValue !== null && (
        <text
          x={f.cx(last)}
          y={f.y(lastValue) - 6}
          textAnchor="middle"
          className="trust-value"
          aria-hidden="true"
        >
          {format(lastValue)}
        </text>
      )}
      {months.map((month, i) => {
        const value = values[i];
        const text = value === null ? "no data" : format(value);
        return (
          <HitBand
            key={month}
            x={f.cx(i) - f.band / 2}
            width={f.band}
            label={`${monthLabel(month)}: ${text}`}
            stop={i === stop}
            onFocus={() => setStop(i)}
            onShow={() =>
              setTip({
                x: (f.cx(i) / f.w) * 100,
                y: (f.y(value ?? 0) / H) * 100,
                value: text,
                label:
                  unit && value !== null ? `${monthLabel(month)} · ${unit}` : monthLabel(month),
              })
            }
            onHide={() => setTip(null)}
          />
        );
      })}
    </Plot>
  );
}

// ── Stacked columns: series stacked by month ────────────────

export interface Series {
  name: string;
  color: string;
  values: (number | null)[];
}

// Segments is one month's stack, bottom up, a 2px surface gap between
// segments and the 4px rounded end on the top one.
function Segments({ f, i, series, barW }: { f: Frame; i: number; series: Series[]; barW: number }) {
  const parts = series.filter((s) => (s.values[i] ?? 0) > 0);
  let base = 0;
  return (
    <g>
      {parts.map((s, k) => {
        const value = s.values[i] ?? 0;
        const y0 = f.y(base);
        const y1 = f.y(base + value);
        base += value;
        const x = f.cx(i) - barW / 2;
        if (k === parts.length - 1) {
          return (
            <path key={s.name} d={columnPath({ x, y: y1, w: barW, h: y0 - y1 })} fill={s.color} />
          );
        }
        return (
          <rect
            key={s.name}
            x={x}
            y={y1 + 2}
            width={barW}
            height={Math.max(0, y0 - y1 - 2)}
            fill={s.color}
          />
        );
      })}
    </g>
  );
}

export function StackedColumns({
  label,
  months,
  series,
  unit,
}: {
  label: string;
  months: string[];
  series: Series[];
  unit: string;
}) {
  const [tip, setTip] = useState<Tip | null>(null);
  const [plotRef, width] = usePlotWidth();
  const totals = months.map((_, i) => series.reduce((sum, s) => sum + (s.values[i] ?? 0), 0));
  const sampled = months.map((_, i) => series.some((s) => s.values[i] !== null));
  const f = frame({ count: months.length, max: Math.max(0, ...totals), right: RIGHT, width });
  const barW = Math.min(BAR_MAX, f.band * 0.56);
  const [stop, setStop] = useTabStop(sampled.lastIndexOf(true));
  return (
    <Plot label={label} tip={tip} width={width} plotRef={plotRef}>
      <Axes f={f} months={months} />
      {months.map((month, i) =>
        sampled[i] ? <Segments key={month} f={f} i={i} series={series} barW={barW} /> : null,
      )}
      {months.map((month, i) =>
        sampled[i] ? (
          <HitBand
            key={month}
            x={f.cx(i) - f.band / 2}
            width={f.band}
            label={`${monthLabel(month)}: ${totals[i]} ${unit}`}
            stop={i === stop}
            onFocus={() => setStop(i)}
            onShow={() =>
              setTip({
                x: (f.cx(i) / f.w) * 100,
                y: (f.y(totals[i]) / H) * 100,
                value: `${totals[i]} ${unit}`,
                label: monthLabel(month),
                rows: series
                  .filter((s) => s.values[i] !== null)
                  .map((s) => ({ color: s.color, name: s.name, value: String(s.values[i]) })),
              })
            }
            onHide={() => setTip(null)}
          />
        ) : null,
      )}
    </Plot>
  );
}

// ── Lines: series over months, with a crosshair ─────────────

// linePath draws a series, a gap in the data breaking the line rather
// than bridging it.
function linePath(values: (number | null)[], f: Frame): string {
  let d = "";
  let pen = false;
  for (const [i, value] of values.entries()) {
    if (value === null) {
      pen = false;
      continue;
    }
    d += `${pen ? "L" : "M"}${f.cx(i)},${f.y(value)}`;
    pen = true;
  }
  return d;
}

// readout is a month's values for the tooltip and the hit band's label.
function readout(series: Series[], i: number, format: (v: number) => string) {
  return series.map((s) => {
    const value = s.values[i];
    return { color: s.color, name: s.name, value: value === null ? "—" : format(value) };
  });
}

export function Lines({
  label,
  months,
  series,
  format,
}: {
  label: string;
  months: string[];
  series: Series[];
  format: (value: number) => string;
}) {
  const [hover, setHover] = useState<number | null>(null);
  const [plotRef, width] = usePlotWidth();
  const [stop, setStop] = useTabStop(months.length - 1);
  const max = Math.max(0, ...series.flatMap((s) => s.values.map((v) => v ?? 0)));
  // Direct end labels for two to four series while they stand apart; when
  // lines converge the labels would collide, so the legend and the
  // tooltip carry the names instead of labels nudged off their lines.
  const labelled = frame({ count: months.length, max, right: RIGHT_LABELS, width });
  const ends = series
    .map((s) => s.values.findLast((v) => v !== null))
    .filter((v) => typeof v === "number")
    .map((v) => labelled.y(v))
    .toSorted((a, b) => a - b);
  const endLabels =
    series.length > 1 &&
    series.length <= 4 &&
    ends.every((y, k) => k === 0 || y - ends[k - 1] >= 14);
  const f = endLabels ? labelled : frame({ count: months.length, max, right: RIGHT, width });
  const single = series.length === 1;

  let tip: Tip | null = null;
  if (hover !== null) {
    const rows = readout(series, hover, format);
    tip = {
      x: (f.cx(hover) / f.w) * 100,
      y: 8,
      label: monthLabel(months[hover]),
      ...(single ? { value: rows[0].value } : { rows }),
    };
  }

  return (
    <Plot label={label} tip={tip} width={width} plotRef={plotRef}>
      <Axes f={f} months={months} format={format} />
      {hover !== null && (
        <line
          x1={f.cx(hover)}
          x2={f.cx(hover)}
          y1={TOP}
          y2={H - BOTTOM}
          className="trust-crosshair"
          aria-hidden="true"
        />
      )}
      {series.map((s) => {
        const last = s.values.findLastIndex((v) => v !== null);
        const lastValue = last === -1 ? null : s.values[last];
        const hovered = hover === null ? null : s.values[hover];
        return (
          <g key={s.name} aria-hidden="true">
            <path
              d={linePath(s.values, f)}
              fill="none"
              stroke={s.color}
              strokeWidth={2}
              strokeLinejoin="round"
              strokeLinecap="round"
            />
            {lastValue !== null && (
              <circle
                cx={f.cx(last)}
                cy={f.y(lastValue)}
                r={4}
                fill={s.color}
                className="trust-dot"
              />
            )}
            {hover !== null && hovered !== null && (
              <circle
                cx={f.cx(hover)}
                cy={f.y(hovered)}
                r={4}
                fill={s.color}
                className="trust-dot"
              />
            )}
            {lastValue !== null && endLabels && (
              <text x={f.cx(last) + 10} y={f.y(lastValue)} dy="0.32em" className="trust-end-label">
                {s.name}
              </text>
            )}
            {lastValue !== null && single && (
              <text
                x={f.cx(last)}
                y={f.y(lastValue) - 10}
                textAnchor="middle"
                className="trust-value"
              >
                {format(lastValue)}
              </text>
            )}
          </g>
        );
      })}
      {months.map((month, i) => (
        <HitBand
          key={month}
          x={f.cx(i) - f.band / 2}
          width={f.band}
          label={`${monthLabel(month)}: ${readout(series, i, format)
            .map((row) => (single ? row.value : `${row.name} ${row.value}`))
            .join(", ")}`}
          stop={i === stop}
          onFocus={() => setStop(i)}
          onShow={() => setHover(i)}
          onHide={() => setHover(null)}
        />
      ))}
    </Plot>
  );
}

// ── Bars: horizontal, one per category ──────────────────────

export interface Bar {
  label: string;
  value: number;
  color: string;
  // What the bar's value reads as, such as "$1.50".
  text: string;
}

export function Bars({ bars }: { bars: Bar[] }) {
  const [tip, setTip] = useState<string | null>(null);
  const [stop, setStop] = useTabStop(0);
  const max = Math.max(0, ...bars.map((b) => b.value));
  return (
    <ul className="trust-bars" data-marks="">
      {bars.map((bar, i) => (
        <li key={bar.label} className="trust-bar-row">
          <span className="trust-bar-label">{bar.label}</span>
          <span
            className="trust-bar-track"
            role="img"
            aria-label={`${bar.label}: ${bar.text}`}
            data-mark=""
            tabIndex={i === stop ? 0 : -1}
            onPointerEnter={() => setTip(bar.label)}
            onPointerLeave={() => setTip(null)}
            onFocus={() => {
              setStop(i);
              setTip(bar.label);
            }}
            onBlur={() => setTip(null)}
            onKeyDown={moveBetweenMarks}
          >
            {bar.value > 0 && (
              <span
                className="trust-bar"
                style={{ width: `${(bar.value / max) * 100}%`, background: bar.color }}
              />
            )}
            <span className="trust-bar-value">{bar.text}</span>
            {tip === bar.label && (
              <span role="tooltip" className="trust-tip trust-tip-bar">
                <strong className="trust-tip-value">{bar.text}</strong>
                <span className="trust-tip-label">{bar.label}</span>
              </span>
            )}
          </span>
        </li>
      ))}
    </ul>
  );
}

// ── Card, legend and table ──────────────────────────────────

export interface LegendItem {
  name: string;
  color: string;
  // The key mirrors the mark: a swatch for bars, a short line for lines.
  mark: "rect" | "line";
}

export function Legend({ items }: { items: LegendItem[] }) {
  return (
    <ul className="trust-legend" aria-label="Legend">
      {items.map((item) => (
        <li key={item.name}>
          <span
            className={item.mark === "line" ? "trust-key-line" : "trust-key-rect"}
            style={{ background: item.color }}
            aria-hidden="true"
          />
          <span>{item.name}</span>
        </li>
      ))}
    </ul>
  );
}

export function DataTable({ headers, rows }: { headers: string[]; rows: string[][] }) {
  return (
    <div className="trust-table-wrap">
      <table className="trust-table">
        <thead>
          <tr>
            {headers.map((h) => (
              <th key={h} scope="col">
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => (
            <tr key={row[0]}>
              {headers.map((h, i) => (
                <td key={h}>{row[i]}</td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

// ChartCard is one metric: its title and what it measures, a legend for
// two or more series, and the chart, which a Table button swaps for the
// same values as a table. `empty` replaces both when there is nothing.
export function ChartCard({
  title,
  subtitle,
  legend,
  table,
  empty,
  children,
}: {
  title: string;
  subtitle: string;
  legend?: LegendItem[];
  table: { headers: string[]; rows: string[][] };
  empty?: string;
  children: ReactNode;
}) {
  const [asTable, setAsTable] = useState(false);
  let body: ReactNode = asTable ? (
    <DataTable headers={table.headers} rows={table.rows} />
  ) : (
    children
  );
  if (empty !== undefined) {
    body = <p className="trust-empty">{empty}</p>;
  }
  return (
    <section className="trust-card" aria-label={title}>
      <header className="trust-card-head">
        <div>
          <h3 className="trust-card-title">{title}</h3>
          <p className="trust-card-sub">{subtitle}</p>
        </div>
        {empty === undefined && (
          <button
            type="button"
            className="trust-table-toggle"
            aria-pressed={asTable}
            onClick={() => setAsTable((on) => !on)}
          >
            Table
          </button>
        )}
      </header>
      {empty === undefined && legend && legend.length > 1 && <Legend items={legend} />}
      {body}
    </section>
  );
}
