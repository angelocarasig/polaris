import { useEffect, useId, useRef, useState } from "react";
import type { KeyboardEvent } from "react";
import { createPortal } from "react-dom";
import { Expand, X } from "lucide-react";
import type { Mermaid } from "mermaid";
import { sanitiseStateChart } from "~/lib/stateChart";
import { ChartViewport } from "./ChartViewport";

// Mermaid is large and only this tab draws with it, so it loads on first
// use and is set up once.
let mermaidReady: Promise<Mermaid> | undefined;

function loadMermaid() {
  mermaidReady ??= import("mermaid").then(({ default: mermaid }) => {
    mermaid.initialize({
      startOnLoad: false,
      // The chart comes from an agent's report: no scripts, no HTML labels.
      securityLevel: "strict",
      // Without this a chart that fails to parse leaves mermaid's error
      // drawing in a div appended to <body>, under the full-height app: the
      // document grows past the viewport and scrolls, blank below the app.
      suppressErrorRendering: true,
      theme: "base",
      fontFamily: '"JetBrains Mono", ui-monospace, monospace',
      themeVariables: {
        background: "#ffffff",
        primaryColor: "#ffffff",
        primaryTextColor: "#111111",
        primaryBorderColor: "#111111",
        lineColor: "#111111",
        secondaryColor: "#f7f7f8",
        tertiaryColor: "#f2f2f3",
        fontSize: "13px",
      },
    });
    return mermaid;
  });
  return mermaidReady;
}

const LABEL = "state chart";

// FullScreenChart is the chart in an overlay over the whole window, fixed
// so it adds nothing to the document's height. Esc or the close button
// closes it; focus starts on the close button and stays in the overlay.
function FullScreenChart({ svg, onClose }: { svg: string; onClose: () => void }) {
  const dialog = useRef<HTMLDivElement>(null);
  const close = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    close.current?.focus();
  }, []);

  useEffect(() => {
    function onKey(event: globalThis.KeyboardEvent) {
      if (event.key === "Escape") {
        event.preventDefault();
        onClose();
      }
    }
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [onClose]);

  function trapTab(event: KeyboardEvent<HTMLDivElement>) {
    const focusable = [
      ...(dialog.current?.querySelectorAll<HTMLElement>("button, [tabindex='0']") ?? []),
    ];
    const [first] = focusable;
    const last = focusable.at(-1);
    if (event.key !== "Tab" || !first || !last) {
      return;
    }
    if (event.shiftKey && document.activeElement === first) {
      event.preventDefault();
      last.focus();
    } else if (!event.shiftKey && document.activeElement === last) {
      event.preventDefault();
      first.focus();
    }
  }

  return createPortal(
    <div
      ref={dialog}
      className="state-chart-overlay"
      role="dialog"
      aria-modal="true"
      aria-label="State chart, full screen"
      onKeyDown={trapTab}
    >
      <h2 className="state-chart-overlay-title">State chart</h2>
      <ChartViewport
        svg={svg}
        label={LABEL}
        fullScreen
        actions={
          <button
            ref={close}
            type="button"
            aria-label="Close full screen"
            title="Close (Esc)"
            onClick={onClose}
          >
            <X size={14} strokeWidth={2} aria-hidden="true" />
          </button>
        }
      />
    </div>,
    document.body,
  );
}

// StateChart draws a mermaid stateDiagram, the design review's chart of the
// feature's screens and the moves between them. An agent writes the labels,
// so they are sanitised for mermaid's grammar first; a chart that still
// fails shows the error and the source as written. The chart zooms and
// pans, inline and full screen.
export function StateChart({ source }: { source: string }) {
  const id = `state-chart-${useId().replaceAll(":", "")}`;
  const [svg, setSvg] = useState<string | null>(null);
  const [parseError, setParseError] = useState<string | null>(null);
  const [fullScreen, setFullScreen] = useState(false);
  const open = useRef<HTMLButtonElement>(null);
  const wasFullScreen = useRef(false);

  useEffect(() => {
    let cancelled = false;
    async function draw() {
      try {
        const mermaid = await loadMermaid();
        const drawn = await mermaid.render(id, sanitiseStateChart(source));
        if (!cancelled) {
          setSvg(drawn.svg);
          setParseError(null);
        }
      } catch (error: unknown) {
        if (!cancelled) {
          setSvg(null);
          setParseError(error instanceof Error ? error.message : String(error));
        }
      }
    }
    void draw();
    return () => {
      cancelled = true;
    };
  }, [id, source]);

  // Focus goes back to the button that opened full screen.
  useEffect(() => {
    if (wasFullScreen.current && !fullScreen) {
      open.current?.focus();
    }
    wasFullScreen.current = fullScreen;
  }, [fullScreen]);

  if (parseError) {
    return (
      <div className="state-chart">
        <div className="state-chart-error" role="alert">
          <p>The state chart does not parse: {parseError}</p>
          <pre>{source}</pre>
        </div>
      </div>
    );
  }
  if (svg === null) {
    return <div className="state-chart" />;
  }
  // One copy of the chart at a time: mermaid's SVG carries ids its styles
  // and arrowheads refer to, which a second copy would duplicate.
  return (
    <div className="state-chart">
      {fullScreen ? (
        <>
          <p className="state-chart-away">The state chart is open full screen.</p>
          <FullScreenChart svg={svg} onClose={() => setFullScreen(false)} />
        </>
      ) : (
        <ChartViewport
          svg={svg}
          label={LABEL}
          actions={
            <button
              ref={open}
              type="button"
              aria-label="Full screen"
              title="Full screen"
              onClick={() => setFullScreen(true)}
            >
              <Expand size={14} strokeWidth={2} aria-hidden="true" />
            </button>
          }
        />
      )}
    </div>
  );
}
