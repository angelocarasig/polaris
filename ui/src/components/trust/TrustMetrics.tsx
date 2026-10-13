import type { MetricsReport } from "~/client";
import { Bars, ChartCard, Columns, Lines, StackedColumns } from "./charts";
import type { Series } from "./charts";
import { SERIES, formatHours, formatPct, formatUSD, monthLabel } from "./format";

const OUTCOME_LABEL: Record<string, string> = {
  merged: "Merged",
  closed: "Closed",
  cancelled: "Cancelled",
  failed: "Failed",
  in_review: "In review",
  in_progress: "In progress",
};

const CLASS_LABEL: Record<string, string> = {
  generation: "Generation",
  verification: "Verification",
  other: "Other",
};

// Generation and verification keep their slots on every chart they meet.
const CLASS_COLOR: Record<string, string> = {
  generation: SERIES[0],
  verification: SERIES[1],
  other: SERIES[2],
};

// RULE_SOURCES is the order lint configs stack in, bottom up, so a source
// keeps its slot whichever others a project has.
const RULE_SOURCES = ["swift-format", "swiftlint", "eslint/oxlint", "golangci-lint", "ratchet"];

// MAX_LINES is how many series a line chart draws before folding the rest
// into "Other": the palette's eight slots.
const MAX_LINES = SERIES.length;

const NO_GITHUB = "No data: see the note above.";

// bySample lays sampled values along the report's months, null where the
// month has no sample.
function bySample<T extends { month: string }>(
  months: string[],
  samples: T[],
  value: (s: T) => number,
): (number | null)[] {
  const at = new Map(samples.map((s) => [s.month, value(s)]));
  return months.map((m) => at.get(m) ?? null);
}

function Figures({ report }: { report: MetricsReport }) {
  const { tickets } = report;
  const merged = tickets.outcomes.find((o) => o.outcome === "merged")?.count ?? 0;
  const commits = report.reverts.reduce((sum, r) => sum + r.commits, 0);
  const reverts = report.reverts.reduce((sum, r) => sum + r.reverts, 0);
  const perTicket = tickets.cost.classes.reduce((sum, c) => sum + c.per_ticket_usd, 0);
  const verification = tickets.cost.classes.find((c) => c.class === "verification");
  const figures = [
    {
      label: "Median ticket time",
      value: tickets.median_hours === null ? "—" : formatHours(tickets.median_hours),
      note: `${merged} merged ${merged === 1 ? "ticket" : "tickets"}, created to merged`,
    },
    {
      label: "Revert rate",
      value: commits === 0 ? "—" : formatPct((reverts / commits) * 100),
      note: `${reverts} of ${commits} commits on ${report.ref}`,
    },
    {
      label: "Cost per merged ticket",
      value: tickets.cost.tickets === 0 ? "—" : formatUSD(perTicket),
      note: `over ${tickets.cost.tickets} merged ${tickets.cost.tickets === 1 ? "ticket" : "tickets"}`,
    },
    {
      label: "Spent on verification",
      value: verification ? formatPct(verification.share_pct) : "—",
      note: verification
        ? `${formatUSD(verification.per_ticket_usd)} a ticket`
        : "no merged tickets yet",
    },
  ];
  // Every figure covers the report's window: the tickets merged and the
  // commits made in it.
  const span = `${report.months.length} ${report.months.length === 1 ? "month" : "months"}`;
  return (
    <>
      <p className="trust-window">Last {span}</p>
      <ul className="trust-figures" aria-label={`Headline figures, last ${span}`}>
        {figures.map((f) => (
          <li key={f.label} className="trust-figure">
            <span className="trust-figure-label">{f.label}</span>
            <span className="trust-figure-value">{f.value}</span>
            <span className="trust-figure-note">{f.note}</span>
          </li>
        ))}
      </ul>
    </>
  );
}

function DeliveryCards({ report }: { report: MetricsReport }) {
  const { months, tickets } = report;
  const merged = report.merged_prs;
  const outcomeTotal = tickets.outcomes.reduce((sum, o) => sum + o.count, 0);
  const monthly = months.map(
    (m) => tickets.monthly.find((t) => t.month === m)?.median_hours ?? null,
  );
  const { cost } = tickets;
  return (
    <>
      <ChartCard
        title="PRs merged per month"
        subtitle={`Into ${report.ref}, from GitHub`}
        empty={merged === null ? NO_GITHUB : undefined}
        table={{
          headers: ["Month", "Merged"],
          rows: (merged ?? []).map((m) => [monthLabel(m.month), String(m.value)]),
        }}
      >
        <Columns
          label="PRs merged per month"
          months={months}
          values={bySample(months, merged ?? [], (m) => m.value)}
          color={SERIES[0]}
          format={String}
          unit="merged"
        />
      </ChartCard>
      <ChartCard
        title="Median ticket time by month"
        subtitle="From the order's creation to its last run, by the month it merged"
        empty={tickets.monthly.every((m) => m.tickets === 0) ? "No merged tickets yet." : undefined}
        table={{
          headers: ["Month", "Median", "Merged tickets"],
          rows: tickets.monthly.map((m) => [
            monthLabel(m.month),
            m.median_hours === null ? "—" : formatHours(m.median_hours),
            String(m.tickets),
          ]),
        }}
      >
        <Columns
          label="Median ticket time by month"
          months={months}
          values={monthly}
          color={SERIES[0]}
          format={formatHours}
          tickFormat={(v) => `${v}h`}
        />
      </ChartCard>
      <ChartCard
        title="Tickets by outcome"
        subtitle="Every tracked issue Polaris took on"
        empty={outcomeTotal === 0 ? "No tickets yet." : undefined}
        table={{
          headers: ["Outcome", "Tickets"],
          rows: tickets.outcomes.map((o) => [
            OUTCOME_LABEL[o.outcome] ?? o.outcome,
            String(o.count),
          ]),
        }}
      >
        <Bars
          bars={tickets.outcomes.map((o) => ({
            label: OUTCOME_LABEL[o.outcome] ?? o.outcome,
            value: o.count,
            color: SERIES[0],
            text: String(o.count),
          }))}
        />
      </ChartCard>
      <ChartCard
        title="Cost per merged ticket by role"
        subtitle="Each session's cost, by the role that ran it"
        empty={cost.tickets === 0 ? "No merged tickets yet." : undefined}
        legend={cost.classes.map((c) => ({
          name: `${CLASS_LABEL[c.class] ?? c.class} · ${formatUSD(c.per_ticket_usd)} · ${formatPct(c.share_pct)}`,
          color: CLASS_COLOR[c.class] ?? SERIES[2],
          mark: "rect" as const,
        }))}
        table={{
          headers: ["Role", "Class", "Per ticket", "Total"],
          rows: cost.roles.map((r) => [
            r.role,
            CLASS_LABEL[r.class] ?? r.class,
            formatUSD(r.per_ticket_usd),
            formatUSD(r.total_usd),
          ]),
        }}
      >
        <Bars
          bars={cost.roles.map((r) => ({
            label: r.role,
            value: r.per_ticket_usd,
            color: CLASS_COLOR[r.class] ?? SERIES[2],
            text: formatUSD(r.per_ticket_usd),
          }))}
        />
      </ChartCard>
    </>
  );
}

// ratchetSeries is one line per pattern, in the order they first appear,
// past MAX_LINES folded into "Other".
function ratchetSeries(report: MetricsReport): Series[] {
  const names: string[] = [];
  for (const sample of report.ratchets) {
    for (const c of sample.counts) {
      if (!names.includes(c.name)) {
        names.push(c.name);
      }
    }
  }
  const kept = names.length > MAX_LINES ? names.slice(0, MAX_LINES - 1) : names;
  const series: Series[] = kept.map((name, i) => ({
    name,
    color: SERIES[i],
    values: bySample(
      report.months,
      report.ratchets,
      (s) => s.counts.find((c) => c.name === name)?.count ?? 0,
    ),
  }));
  if (kept.length < names.length) {
    const folded = new Set(names.slice(kept.length));
    series.push({
      name: "Other",
      color: SERIES[MAX_LINES - 1],
      values: bySample(report.months, report.ratchets, (s) =>
        s.counts.filter((c) => folded.has(c.name)).reduce((sum, c) => sum + c.count, 0),
      ),
    });
  }
  return series;
}

function GuardrailCards({ report }: { report: MetricsReport }) {
  const { months } = report;
  const rate = report.reverts.map((r) => (r.commits === 0 ? null : (r.reverts / r.commits) * 100));
  const present = new Set(report.lint_rules.flatMap((s) => s.sources.map((c) => c.source)));
  const sources = [
    ...RULE_SOURCES.filter((s) => present.has(s)),
    ...[...present].filter((s) => !RULE_SOURCES.includes(s)),
  ];
  const ruleSeries: Series[] = sources.map((source) => ({
    name: source,
    color: SERIES[Math.max(0, RULE_SOURCES.indexOf(source)) % SERIES.length],
    values: bySample(
      months,
      report.lint_rules,
      (s) => s.sources.find((c) => c.source === source)?.count ?? 0,
    ),
  }));
  const ratchets = ratchetSeries(report);
  const noCommits = "No commits on the base branch in this window.";
  return (
    <>
      <ChartCard
        title="Revert rate"
        subtitle={`Commits on ${report.ref} that revert another`}
        empty={report.reverts.every((r) => r.commits === 0) ? noCommits : undefined}
        table={{
          headers: ["Month", "Rate", "Reverts"],
          rows: report.reverts.map((r) => [
            monthLabel(r.month),
            r.commits === 0 ? "—" : `${((r.reverts / r.commits) * 100).toFixed(1)}%`,
            `${r.reverts} of ${r.commits}`,
          ]),
        }}
      >
        <Lines
          label="Revert rate"
          months={months}
          series={[{ name: "Revert rate", color: SERIES[0], values: rate }]}
          format={(v) => formatPct(v)}
        />
      </ChartCard>
      <ChartCard
        title="Lint rules"
        subtitle="Rules the configs turn on, at each month's last commit"
        empty={report.lint_rules.length === 0 ? noCommits : undefined}
        legend={ruleSeries.map((s) => ({ name: s.name, color: s.color, mark: "rect" as const }))}
        table={{
          headers: ["Month", ...sources, "Total"],
          rows: report.lint_rules.map((s) => {
            const counts = sources.map(
              (source) => s.sources.find((c) => c.source === source)?.count ?? 0,
            );
            return [
              monthLabel(s.month),
              ...counts.map(String),
              String(counts.reduce((a, b) => a + b, 0)),
            ];
          }),
        }}
      >
        <StackedColumns label="Lint rules" months={months} series={ruleSeries} unit="rules" />
      </ChartCard>
      <ChartCard
        title="Comments in the code"
        subtitle="Comment lines the audit's comment check finds"
        empty={report.comments.length === 0 ? "Not measured: see the note above." : undefined}
        table={{
          headers: ["Month", "Comments"],
          rows: report.comments.map((s) => [monthLabel(s.month), String(s.count)]),
        }}
      >
        <Lines
          label="Comments in the code"
          months={months}
          series={[
            {
              name: "Comments",
              color: SERIES[0],
              values: bySample(months, report.comments, (s) => s.count),
            },
          ]}
          format={String}
        />
      </ChartCard>
      <ChartCard
        title="Ratchet counts"
        subtitle="Quick fixes the ratchet keeps from growing"
        empty={ratchets.length === 0 ? noCommits : undefined}
        legend={ratchets.map((s) => ({ name: s.name, color: s.color, mark: "line" as const }))}
        table={{
          headers: ["Month", ...ratchets.map((s) => s.name)],
          rows: report.ratchets.map((sample) => [
            monthLabel(sample.month),
            ...ratchets.map((s) => String(s.values[months.indexOf(sample.month)] ?? 0)),
          ]),
        }}
      >
        <Lines label="Ratchet counts" months={months} series={ratchets} format={String} />
      </ChartCard>
    </>
  );
}

// TrustMetrics is the dashboard's case for trusting the loop: what it
// delivers and what it costs, then the guardrails around the code.
export function TrustMetrics({ report }: { report: MetricsReport }) {
  return (
    <div className="trust">
      {report.measuring > 0 && (
        <p role="status" className="trust-measuring">
          Measuring {report.measuring} {report.measuring === 1 ? "month" : "months"} of history;
          their charts fill in as each is done.
        </p>
      )}
      {report.warnings.length > 0 && (
        <div role="note" className="trust-note">
          <span className="trust-note-title">Not everything could be measured</span>
          <ul>
            {report.warnings.map((w) => (
              <li key={w}>{w}</li>
            ))}
          </ul>
        </div>
      )}
      <Figures report={report} />
      <h3 className="trust-group">Delivery</h3>
      <div className="trust-grid">
        <DeliveryCards report={report} />
      </div>
      <h3 className="trust-group">Guardrails</h3>
      <div className="trust-grid">
        <GuardrailCards report={report} />
      </div>
    </div>
  );
}
