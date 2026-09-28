import type { ReactNode } from "react";
import type { Order, ProofKind, ProofView } from "~/client";
import { MarkdownBody } from "./MarkdownBody";
import {
  DemoVideo,
  DocsChanges,
  PerfTable,
  ProofStamp,
  QualityNotes,
  ScreenshotGallery,
  TestsTable,
  parsePerfMeta,
  parseTestsMeta,
} from "./ProofMedia";

type ProofGroups = Record<ProofKind, ProofView[]>;

// groupCurrentProof buckets the items the server has not superseded by
// kind, keeping manifest order inside each bucket.
function groupCurrentProof(items: ProofView[]): ProofGroups {
  const groups: ProofGroups = {
    video: [],
    screenshot: [],
    tests: [],
    perf: [],
    docs: [],
    quality: [],
  };
  for (const item of items) {
    // normalizeSnapshot drops unknown kinds; this keeps a missed one from
    // throwing on an undefined bucket.
    if (!item.superseded && Object.hasOwn(groups, item.kind)) {
      groups[item.kind].push(item);
    }
  }
  return groups;
}

function failedCount(item: ProofView): number {
  return parseTestsMeta(item.meta)?.failed ?? 0;
}

function regressionCount(item: ProofView): number {
  return parsePerfMeta(item.meta)?.regressions ?? 0;
}

// summaryMarkdown mirrors the PR body's Summary: the scheduler's rationale,
// or the order's plan when there is no rationale.
function summaryMarkdown(order: Order): string | null {
  if (order.rationale?.trim()) {
    return order.rationale;
  }
  const plan = order.plan?.filter((step) => step.trim() !== "") ?? [];
  return plan.length > 0 ? plan.map((step) => `- ${step}`).join("\n") : null;
}

const KIND_LABEL: Record<ProofKind, string> = {
  video: "Video",
  screenshot: "Screenshot",
  tests: "Tests",
  perf: "Performance",
  docs: "Docs",
  quality: "Quality",
};

function Section({
  title,
  count,
  children,
}: {
  title: string;
  count?: number;
  children: ReactNode;
}) {
  return (
    <section className="review-section" aria-label={title}>
      <h2 className="review-section-title">
        {title}
        {count !== undefined && count > 1 && <span className="proof-section-count">{count}</span>}
      </h2>
      {children}
    </section>
  );
}

export function ReviewConversation({ order }: { order: Order }) {
  const proof = (order.delivery?.proof ?? []).filter((item) =>
    Object.hasOwn(KIND_LABEL, item.kind),
  );
  const groups = groupCurrentProof(proof);
  const previous = proof.filter((item) => item.superseded);
  const summary = summaryMarkdown(order);
  // Several tests items (one per stage) put the ones with failures first.
  const tests = groups.tests.toSorted((a, b) => failedCount(b) - failedCount(a));
  // Likewise perf items with a regression come first.
  const perf = groups.perf.toSorted((a, b) => regressionCount(b) - regressionCount(a));

  return (
    <div className="review-conversation">
      {summary !== null && (
        <Section title="Summary">
          <MarkdownBody text={summary} />
        </Section>
      )}

      {previous.length === proof.length && (
        <div className="proof-empty" role="status">
          <span className="proof-empty-title">No proof yet</span>
          <span className="proof-empty-body">
            {previous.length === 0
              ? "Demo video, screenshots, test results and docs show up here once the order's proof stages register them."
              : "Later runs replaced the earlier proof. This round's proof shows up here once its stages register it."}
          </span>
        </div>
      )}

      {groups.video.length > 0 && (
        <Section title="Demo" count={groups.video.length}>
          <div className="proof-stack">
            {groups.video.map((item) => (
              <DemoVideo key={item.id} item={item} />
            ))}
          </div>
        </Section>
      )}

      {groups.screenshot.length > 0 && (
        <Section title="Screenshots" count={groups.screenshot.length}>
          <ScreenshotGallery items={groups.screenshot} />
        </Section>
      )}

      {tests.length > 0 && (
        <Section title="Tests" count={tests.length}>
          <div className="proof-stack">
            {tests.map((item) => (
              <TestsTable key={item.id} item={item} />
            ))}
          </div>
        </Section>
      )}

      {perf.length > 0 && (
        <Section title="Performance" count={perf.length}>
          <div className="proof-stack">
            {perf.map((item) => (
              <PerfTable key={item.id} item={item} />
            ))}
          </div>
        </Section>
      )}

      {groups.docs.length > 0 && (
        <Section title="Docs" count={groups.docs.length}>
          <div className="proof-stack">
            {groups.docs.map((item) => (
              <DocsChanges key={item.id} item={item} />
            ))}
          </div>
        </Section>
      )}

      {groups.quality.length > 0 && (
        <Section title="Quality review" count={groups.quality.length}>
          <div className="proof-stack">
            {groups.quality.map((item) => (
              <QualityNotes key={item.id} item={item} />
            ))}
          </div>
        </Section>
      )}

      {previous.length > 0 && (
        <section className="review-section" aria-label="Previous rounds">
          <details className="proof-previous">
            <summary className="proof-previous-summary">
              Previous rounds
              <span className="proof-section-count">{previous.length}</span>
            </summary>
            <ul className="proof-previous-list">
              {previous.map((item) => (
                <li key={item.id}>
                  <ProofStamp item={item}>
                    <span className="proof-tag">{KIND_LABEL[item.kind]}</span>
                  </ProofStamp>
                  <a
                    className="proof-previous-link"
                    href={item.url}
                    target="_blank"
                    rel="noreferrer"
                  >
                    Open
                  </a>
                </li>
              ))}
            </ul>
          </details>
        </section>
      )}
    </div>
  );
}
