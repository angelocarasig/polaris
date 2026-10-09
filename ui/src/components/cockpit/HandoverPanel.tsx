import { useId, useRef } from "react";
import type { KeyboardEvent, ReactNode } from "react";
import { handoverURL, useHandoverText } from "~/client";
import type { HandoverFile, Order } from "~/client";
import { designReport, driverFile, stateChartSource } from "~/lib/cockpit";
import { MarkdownBody } from "../MarkdownBody";
import { StateChart } from "./StateChart";

export type HandoverTab = "plan" | "log" | "agents" | "chart" | "diff";

// HandoverView is what the panel shows: a tab, and on the agents tab the
// path of the brief or report picked.
export interface HandoverView {
  tab: HandoverTab;
  file?: string;
}

const TABS: { tab: HandoverTab; label: string }[] = [
  { tab: "plan", label: "Plan" },
  { tab: "log", label: "Log" },
  { tab: "agents", label: "Briefs & reports" },
  { tab: "chart", label: "State chart" },
  { tab: "diff", label: "Diff" },
];

function Note({ children }: { children: ReactNode }) {
  return <p className="handover-note">{children}</p>;
}

// HandoverText fetches a handover file and hands its text on, again each
// time the snapshot says the file changed.
function HandoverText({
  order,
  file,
  children,
}: {
  order: Order;
  file: HandoverFile;
  children: (text: string) => ReactNode;
}) {
  const { data, error, isLoading } = useHandoverText(handoverURL(order.id, file), file.updated_at);
  if (error) {
    return (
      <Note>
        Could not load {file.path}: {error.message}
      </Note>
    );
  }
  if (isLoading || data === undefined) {
    return <Note>Loading {file.path}…</Note>;
  }
  return children(data);
}

function Markdown({ order, file }: { order: Order; file: HandoverFile }) {
  return (
    <HandoverText order={order} file={file}>
      {(text) => (
        <article className="handover-doc">
          <MarkdownBody text={text} />
        </article>
      )}
    </HandoverText>
  );
}

function DriverFile({ order, kind }: { order: Order; kind: "plan" | "log" }) {
  const file = driverFile(order, kind);
  if (!file) {
    return <Note>The driver has not written {kind}.md yet.</Note>;
  }
  return <Markdown order={order} file={file} />;
}

function AgentFiles({
  order,
  picked,
  onPick,
}: {
  order: Order;
  picked: string | undefined;
  onPick: (path: string) => void;
}) {
  const files = order.handover.filter((file) => file.agent_id);
  if (files.length === 0) {
    return <Note>No agent has a brief yet.</Note>;
  }
  const file = files.find((f) => f.path === picked) ?? files[0];
  return (
    <>
      <label className="cockpit-select handover-picker">
        <span className="cockpit-select-label">File</span>
        <select
          aria-label="Handover file"
          value={file.path}
          onChange={(event) => onPick(event.target.value)}
        >
          {files.map((f) => (
            <option key={f.path} value={f.path}>
              {f.agent_id} · {f.kind}
            </option>
          ))}
        </select>
      </label>
      <Markdown order={order} file={file} />
    </>
  );
}

function Chart({ order }: { order: Order }) {
  const report = designReport(order);
  if (!report) {
    return <Note>The design review has not reported yet; its state chart appears here.</Note>;
  }
  return (
    <HandoverText order={order} file={report}>
      {(text) => {
        const source = stateChartSource(text);
        return source ? (
          <StateChart source={source} />
        ) : (
          <Note>The design review&rsquo;s report has no state chart.</Note>
        );
      }}
    </HandoverText>
  );
}

// HandoverPanel shows what the order's agents hand each other: the driver's
// plan and log, each agent's brief and report, the design review's state
// chart, and the branch's diff.
export function HandoverPanel({
  order,
  view,
  onView,
  diff,
}: {
  order: Order;
  view: HandoverView;
  onView: (view: HandoverView) => void;
  diff: ReactNode;
}) {
  const prefix = useId();
  const tabs = useRef<Partial<Record<HandoverTab, HTMLButtonElement | null>>>({});

  // moveTab selects and focuses the tab an arrow, Home or End key points
  // at, wrapping around the ends.
  function moveTab(event: KeyboardEvent<HTMLButtonElement>, from: HandoverTab) {
    const at = TABS.findIndex((t) => t.tab === from);
    const step: Record<string, number> = {
      ArrowRight: at + 1,
      ArrowLeft: at - 1,
      Home: 0,
      End: TABS.length - 1,
    };
    const next = step[event.key];
    if (next === undefined) {
      return;
    }
    event.preventDefault();
    const { tab } = TABS[(next + TABS.length) % TABS.length];
    onView({ tab });
    tabs.current[tab]?.focus();
  }
  return (
    <section className="cockpit-card handover" aria-label="Handover">
      <div className="handover-tabs surface-chrome" role="tablist" aria-label="Handover files">
        {TABS.map(({ tab, label }) => (
          <button
            key={tab}
            ref={(el) => {
              tabs.current[tab] = el;
            }}
            type="button"
            role="tab"
            id={`${prefix}-${tab}`}
            aria-selected={view.tab === tab}
            aria-controls={`${prefix}-panel`}
            // Roving tabindex: Tab reaches the selected tab, the arrow keys
            // the others.
            tabIndex={view.tab === tab ? 0 : -1}
            className="handover-tab"
            onClick={() => onView({ tab })}
            onKeyDown={(event) => moveTab(event, tab)}
          >
            {label}
          </button>
        ))}
      </div>
      <div
        className="handover-panel"
        role="tabpanel"
        id={`${prefix}-panel`}
        aria-labelledby={`${prefix}-${view.tab}`}
      >
        {view.tab === "plan" || view.tab === "log" ? (
          <DriverFile key={view.tab} order={order} kind={view.tab} />
        ) : null}
        {view.tab === "agents" ? (
          <AgentFiles
            order={order}
            picked={view.file}
            onPick={(file) => onView({ tab: "agents", file })}
          />
        ) : null}
        {view.tab === "chart" ? <Chart order={order} /> : null}
        {view.tab === "diff" ? diff : null}
      </div>
    </section>
  );
}
