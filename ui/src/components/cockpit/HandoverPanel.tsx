import { useId, useRef } from "react";
import type { KeyboardEvent, ReactNode } from "react";
import { handoverURL, useHandoverText } from "~/client";
import type { HandoverFile, Order } from "~/client";
import { designReport, driverPlan, liveProof, stateChartSource } from "~/lib/cockpit";
import { MarkdownBody } from "../MarkdownBody";
import { LiveGallery, LiveResults } from "./LiveGallery";
import { StateChart } from "./StateChart";

export type HandoverTab = "plan" | "briefs" | "reports" | "state" | "tests" | "proof" | "diff";

// HandoverView is what the panel shows: a tab, and on the briefs or
// reports tab the path of the file picked.
export interface HandoverView {
  tab: HandoverTab;
  file?: string;
}

// fileView is the view that shows an agent's brief or report.
export function fileView(file: HandoverFile): HandoverView {
  return { tab: file.kind === "brief" ? "briefs" : "reports", file: file.path };
}

const TABS: { tab: HandoverTab; label: string }[] = [
  { tab: "plan", label: "Plan" },
  { tab: "briefs", label: "Briefs" },
  { tab: "reports", label: "Reports" },
  { tab: "state", label: "State" },
  { tab: "tests", label: "Tests" },
  { tab: "proof", label: "Proof" },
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

function Plan({ order }: { order: Order }) {
  const file = driverPlan(order);
  if (!file) {
    return <Note>The driver has not written plan.md yet.</Note>;
  }
  return <Markdown order={order} file={file} />;
}

// AgentFiles shows one agent's brief or report, picked from every agent's
// of that kind; the first until one is picked.
function AgentFiles({
  order,
  kind,
  picked,
  onPick,
}: {
  order: Order;
  kind: "brief" | "report";
  picked: string | undefined;
  onPick: (path: string) => void;
}) {
  const files = order.handover.filter((file) => file.agent_id && file.kind === kind);
  if (files.length === 0) {
    return <Note>No agent has a {kind} yet.</Note>;
  }
  const file = files.find((f) => f.path === picked) ?? files[0];
  return (
    <>
      <label className="cockpit-select handover-picker">
        <span className="cockpit-select-label">Agent</span>
        <select
          aria-label={kind === "brief" ? "Brief" : "Report"}
          value={file.path}
          onChange={(event) => onPick(event.target.value)}
        >
          {files.map((f) => (
            <option key={f.path} value={f.path}>
              {f.agent_id}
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

// HandoverPanel is everything under the driver's feed, one tab at a time:
// the driver's plan, the agents' briefs and reports, the design review's
// state chart, the test and performance results, the screenshots and demo,
// and the branch's diff. The page owns the view, so a snapshot that
// re-renders the panel keeps the tab picked.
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
  const proof = liveProof(order);
  const counts: Partial<Record<HandoverTab, number>> = {
    proof: proof.videos.length + proof.screenshots.length,
  };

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
      <div className="handover-tabs surface-chrome" role="tablist" aria-label="Order details">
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
            {counts[tab] === undefined ? null : (
              <>
                {" "}
                <span className="handover-tab-count">{counts[tab]}</span>
              </>
            )}
          </button>
        ))}
      </div>
      <div
        className="handover-panel"
        role="tabpanel"
        id={`${prefix}-panel`}
        aria-labelledby={`${prefix}-${view.tab}`}
      >
        {view.tab === "plan" ? <Plan order={order} /> : null}
        {view.tab === "briefs" || view.tab === "reports" ? (
          <AgentFiles
            key={view.tab}
            order={order}
            kind={view.tab === "briefs" ? "brief" : "report"}
            picked={view.file}
            onPick={(file) => onView({ tab: view.tab, file })}
          />
        ) : null}
        {view.tab === "state" ? <Chart order={order} /> : null}
        {view.tab === "tests" ? <LiveResults results={proof.results} /> : null}
        {view.tab === "proof" ? (
          <LiveGallery videos={proof.videos} screenshots={proof.screenshots} />
        ) : null}
        {view.tab === "diff" ? diff : null}
      </div>
    </section>
  );
}
