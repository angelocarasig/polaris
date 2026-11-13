import type { ProofView } from "~/client";
import {
  DemoVideo,
  DocsChanges,
  PerfTable,
  QualityNotes,
  ScreenshotGallery,
  TestsTable,
} from "../ProofMedia";

// LiveGallery is the Proof tab: the demo and the screenshots agents
// register while the order runs, each appearing as the snapshot carries it.
export function LiveGallery({
  videos,
  screenshots,
}: {
  videos: ProofView[];
  screenshots: ProofView[];
}) {
  if (videos.length === 0 && screenshots.length === 0) {
    return (
      <p className="cockpit-gallery-empty">
        The demo and screenshots appear here as agents register them.
      </p>
    );
  }
  return (
    <section className="cockpit-gallery-body" aria-label="Live proof">
      <div className="cockpit-gallery-media">
        {videos.map((item) => (
          <DemoVideo key={item.id} item={item} />
        ))}
        {screenshots.length > 0 ? <ScreenshotGallery items={screenshots} /> : null}
      </div>
    </section>
  );
}

function Result({ item }: { item: ProofView }) {
  switch (item.kind) {
    case "perf": {
      return <PerfTable item={item} />;
    }
    case "docs": {
      return <DocsChanges item={item} />;
    }
    case "quality": {
      return <QualityNotes item={item} />;
    }
    default: {
      return <TestsTable item={item} />;
    }
  }
}

// LiveResults is the Tests tab: the proof that is not a recording, such as
// test runs, performance measurements and docs and quality notes.
export function LiveResults({ results }: { results: ProofView[] }) {
  if (results.length === 0) {
    return (
      <p className="cockpit-gallery-empty">
        Test runs, performance results and notes appear here as agents register them.
      </p>
    );
  }
  return (
    <section className="cockpit-gallery-body" aria-label="Test results">
      {results.map((item) => (
        <Result key={item.id} item={item} />
      ))}
    </section>
  );
}
