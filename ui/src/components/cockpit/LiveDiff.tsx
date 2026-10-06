import { useLiveDiff, useOrderHead } from "~/client";
import type { Order } from "~/client";
import { parseDiff } from "~/lib/parseDiff";
import { DiffViewer } from "../DiffViewer";
import { shortSHA } from "../ProofMedia";

// HEAD_POLL_MS is how often a running order's branch head is checked. The
// check is one rev-parse; the diff is fetched again only when it moved.
const HEAD_POLL_MS = 5000;

// LiveDiff is the order branch's diff against its base, fetched again each
// time an agent commits while the order runs.
export function LiveDiff({ order, pollMs = HEAD_POLL_MS }: { order: Order; pollMs?: number }) {
  const live = order.status === "active";
  const head = useOrderHead(order.id, live, pollMs);
  const diff = useLiveDiff(order.id, head.data);
  const base = order.delivery?.base_sha;

  return (
    <div className="live-diff">
      <p className="live-diff-range">
        {base ? <code>{shortSHA(base)}</code> : "base"}
        <span aria-hidden="true">…</span>
        {head.data ? <code>{shortSHA(head.data)}</code> : "HEAD"}
        {live ? <span className="live-diff-live">follows new commits</span> : null}
      </p>
      <DiffViewer
        files={diff.data ? parseDiff(diff.data.diff) : []}
        isLoading={head.isLoading || (diff.isLoading && !diff.data)}
        error={(head.error ?? diff.error)?.message}
        truncated={diff.data?.truncated}
      />
    </div>
  );
}
