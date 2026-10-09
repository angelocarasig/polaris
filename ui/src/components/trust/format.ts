// SERIES are the categorical slots, in fixed order: the dataviz reference
// palette, validated on the white chart surface (adjacent CVD ΔE ≥ 9.1).
// The slots below 3:1 contrast ride with direct labels and every chart's
// table view. A ninth series folds into "Other"; hues are never cycled.
export const SERIES = [
  "#2a78d6",
  "#eb6834",
  "#1baf7a",
  "#eda100",
  "#e87ba4",
  "#008300",
  "#6250d6",
  "#e34948",
] as const;

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

// monthLabel is "Oct 2026" for "2026-10".
export function monthLabel(month: string): string {
  const [year, m] = month.split("-");
  return `${MONTHS[Number(m) - 1] ?? m} ${year}`;
}

// monthShort is "Oct" for "2026-10", or "Jan ’26" at a year's start so the
// axis says which year it is in.
export function monthShort(month: string): string {
  const [year, m] = month.split("-");
  const name = MONTHS[Number(m) - 1] ?? m;
  return m === "01" ? `${name} ’${year.slice(2)}` : name;
}

// formatHours is a ticket time: "45m", "12h", "1d 6h".
export function formatHours(hours: number): string {
  if (hours < 1) {
    return `${Math.round(hours * 60)}m`;
  }
  if (hours < 24) {
    return `${Math.round(hours)}h`;
  }
  const days = Math.floor(hours / 24);
  const rest = Math.round(hours - days * 24);
  return rest === 0 ? `${days}d` : `${days}d ${rest}h`;
}

// formatUSD is dollars to the cent.
export function formatUSD(usd: number): string {
  return `$${usd.toFixed(2)}`;
}

// formatPct is a percentage with at most one decimal: "32%", "6.7%".
export function formatPct(pct: number, places = 1): string {
  return `${Number(pct.toFixed(places))}%`;
}

// compact is an axis tick: 0, 950, 1.2K.
export function compact(value: number): string {
  if (Math.abs(value) >= 1000) {
    return `${Number((value / 1000).toFixed(1))}K`;
  }
  return `${Number(value.toFixed(1))}`;
}

// niceTicks are three clean ticks from 0 up to at least max.
export function niceTicks(max: number): number[] {
  if (max <= 0) {
    return [0, 1];
  }
  const rough = max / 2;
  const magnitude = 10 ** Math.floor(Math.log10(rough));
  const step = [1, 2, 2.5, 5, 10].map((m) => m * magnitude).find((s) => s >= rough) ?? rough;
  return [0, step, step * 2];
}
