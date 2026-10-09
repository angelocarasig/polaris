import { useState } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { ArrowUp, ArrowDown } from "lucide-react";
import { useSuspenseSnapshot, formatCost, formatDuration } from "~/client";
import type { Snapshot } from "~/client";
import { reviewOrderForSession } from "~/lib/reviews";
import { TrustSection } from "./trust/TrustSection";

type SortKey = "id" | "title" | "status" | "host" | "model" | "duration" | "cost";
type SortDir = "asc" | "desc";

interface SessionRow {
  id: string;
  title: string;
  status: string;
  host: string;
  model: string;
  duration: number;
  cost: number;
}

function deriveSessionRows(snapshot: Snapshot): SessionRow[] {
  const rows: SessionRow[] = [];
  for (const s of [...snapshot.active, ...snapshot.recent]) {
    rows.push({
      id: s.id,
      title: s.title || s.display_name,
      status: s.status,
      host: s.remote_host || "local",
      model: s.model,
      duration: s.duration_seconds,
      cost: s.total_cost_usd,
    });
  }
  return rows;
}

function isCompletedStatus(status: string): boolean {
  const normalized = status.toLowerCase();
  return normalized === "merged" || normalized === "completed" || normalized === "done";
}

function needsReview(snapshot: Snapshot, sessionID: string): boolean {
  return reviewOrderForSession(snapshot, sessionID) !== undefined;
}

function sortRows(rows: SessionRow[], key: SortKey, dir: SortDir): SessionRow[] {
  const sorted = [...rows];
  sorted.sort((a, b) => {
    const av = a[key];
    const bv = b[key];
    if (typeof av === "number" && typeof bv === "number") {
      return dir === "asc" ? av - bv : bv - av;
    }
    const as = String(av);
    const bs = String(bv);
    return dir === "asc" ? as.localeCompare(bs) : bs.localeCompare(as);
  });
  return sorted;
}

function statusClass(status: string): string {
  const s = status.toLowerCase();
  if (s === "running" || s === "starting") {
    return "bg-success-soft text-success";
  }
  if (s === "merged" || s === "completed" || s === "done") {
    return "bg-info-soft text-info";
  }
  if (s === "failed" || s === "error") {
    return "bg-danger-soft text-danger";
  }
  return "bg-surface-sunken text-fg-muted";
}

const COLUMNS: { key: SortKey; label: string }[] = [
  { key: "id", label: "ID" },
  { key: "title", label: "TITLE" },
  { key: "status", label: "STATUS" },
  { key: "host", label: "HOST" },
  { key: "model", label: "MODEL" },
  { key: "duration", label: "DURATION" },
  { key: "cost", label: "COST" },
];

export function Dashboard() {
  const { data: snapshot } = useSuspenseSnapshot();
  const navigate = useNavigate();
  const [sortKey, setSortKey] = useState<SortKey>("id");
  const [sortDir, setSortDir] = useState<SortDir>("asc");

  const rows = sortRows(deriveSessionRows(snapshot), sortKey, sortDir);

  const activeCount = snapshot.active.length;
  const recentCount = snapshot.recent.length;
  const totalCount = activeCount + recentCount;

  function handleSort(key: SortKey) {
    if (key === sortKey) {
      setSortDir(sortDir === "asc" ? "desc" : "asc");
    } else {
      setSortKey(key);
      setSortDir("asc");
    }
  }

  function handleRowClick(row: SessionRow) {
    if (isCompletedStatus(row.status) || needsReview(snapshot, row.id)) {
      navigate({ to: "/reviews" });
      return;
    }
    navigate({ to: "/actor/$id", params: { id: row.id } });
  }

  return (
    <div className="canvas-grid flex flex-col h-full text-fg">
      {/* Header */}
      <header className="feed-header">
        <div className="feed-title">Dashboard</div>
      </header>

      <div className="flex-1 overflow-auto">
        {/* Stats bar */}
        <div className="flex gap-3 px-6 py-5" data-testid="stats-bar">
          <StatCard label="TOTAL" value={totalCount} />
          <StatCard label="ACTIVE" value={activeCount} />
          <StatCard label="COMPLETED" value={recentCount} />
          <StatCard label="COST" value={formatCost(snapshot.total_cost_usd)} />
        </div>

        <TrustSection />

        {/* Session grid */}
        <div className="px-6 pb-6">
          <h2 className="trust-title px-1 pb-3">Sessions</h2>
          <table className="w-full border-separate border-spacing-0 rounded-[22px] bg-surface-raised shadow-[var(--elev-1)] overflow-hidden">
            <thead>
              <tr>
                {COLUMNS.map((col) => (
                  <th
                    key={col.key}
                    onClick={() => handleSort(col.key)}
                    className="text-left px-4 py-3 border-b border-line font-sans font-semibold text-[11px] text-fg-subtle tracking-[0.08em] cursor-pointer select-none hover:text-fg transition-colors duration-150"
                  >
                    {col.label}
                    {sortKey === col.key && (
                      <span
                        className="ml-1 inline-block align-middle"
                        style={{ animation: "scale-in 0.15s cubic-bezier(0.16, 1, 0.3, 1) both" }}
                      >
                        {sortDir === "asc" ? <ArrowUp size={12} /> : <ArrowDown size={12} />}
                      </span>
                    )}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {rows.map((row, i) => (
                <tr
                  key={row.id}
                  onClick={() => handleRowClick(row)}
                  className="[&>td]:border-b [&>td]:border-line last:[&>td]:border-b-0 hover:bg-surface-hover cursor-pointer"
                  style={{
                    transition: "background-color 0.15s cubic-bezier(0.16, 1, 0.3, 1)",
                    animation: "fade-in 0.15s ease-out both",
                    animationDelay: `${Math.min(i, 12) * 25}ms`,
                  }}
                >
                  <td className="px-4 py-3 font-mono text-[13px] text-fg-muted">{row.id}</td>
                  <td className="px-4 py-3 text-sm font-medium max-w-[300px] truncate">
                    {row.title}
                  </td>
                  <td className="px-4 py-3">
                    <span
                      className={`inline-block rounded-full px-2.5 py-0.5 text-xs font-semibold ${statusClass(row.status)}`}
                      data-testid="status-badge"
                    >
                      {row.status}
                    </span>
                  </td>
                  <td className="px-4 py-3 font-mono text-[13px]">{row.host}</td>
                  <td className="px-4 py-3 font-mono text-[13px]">{row.model}</td>
                  <td className="px-4 py-3 font-mono text-[13px] tabular-nums">
                    {formatDuration(row.duration)}
                  </td>
                  <td className="px-4 py-3 font-mono text-[13px] tabular-nums">
                    {formatCost(row.cost)}
                  </td>
                </tr>
              ))}
              {rows.length === 0 && (
                <tr>
                  <td colSpan={7} className="px-4 py-10 text-center text-sm text-fg-subtle">
                    No sessions yet. Polaris runs sessions when the scheduler creates orders from
                    your backlog.
                    <br />
                    <Link to="/onboarding" className="text-accent hover:underline">
                      Learn how the loop works
                    </Link>
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </div>
    </div>
  );
}

function StatCard({ label, value }: { label: string; value: string | number }) {
  return (
    <div className="min-w-[120px] rounded-2xl bg-surface-raised px-4 py-3 shadow-[var(--elev-1)] transition-shadow duration-150 hover:shadow-[var(--elev-2)]">
      <div className="font-mono text-lg font-semibold tracking-tight tabular-nums text-fg">
        {value}
      </div>
      <div className="text-[10px] font-semibold text-fg-subtle uppercase tracking-[0.08em]">
        {label}
      </div>
    </div>
  );
}
