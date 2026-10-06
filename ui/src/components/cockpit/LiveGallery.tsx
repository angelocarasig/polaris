import type { Order } from "~/client";
import { galleryItems } from "~/lib/cockpit";
import { DemoVideo, PerfTable, ScreenshotGallery, TestsTable } from "../ProofMedia";

// LiveGallery shows the proof agents register while the order runs: the
// demo, screenshots, then test and performance results, each appearing as
// the snapshot carries it.
export function LiveGallery({ order }: { order: Order }) {
  const { videos, screenshots, results } = galleryItems(order);
  const count = videos.length + screenshots.length + results.length;
  return (
    <section className="cockpit-gallery" aria-label="Live proof">
      <div className="issue-section-head">
        <span>Live proof</span>
        {count > 0 ? <span className="cockpit-card-count">{count} items</span> : null}
      </div>
      {count === 0 ? (
        <p className="cockpit-gallery-empty">
          Screenshots, the demo, test and performance results appear here as agents register them.
        </p>
      ) : (
        <div className="cockpit-gallery-body">
          {videos.length > 0 || screenshots.length > 0 ? (
            <div className="cockpit-gallery-media">
              {videos.map((item) => (
                <DemoVideo key={item.id} item={item} />
              ))}
              {screenshots.length > 0 ? <ScreenshotGallery items={screenshots} /> : null}
            </div>
          ) : null}
          {results.map((item) =>
            item.kind === "perf" ? (
              <PerfTable key={item.id} item={item} />
            ) : (
              <TestsTable key={item.id} item={item} />
            ),
          )}
        </div>
      )}
    </section>
  );
}
