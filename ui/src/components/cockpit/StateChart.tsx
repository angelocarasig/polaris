import { useEffect, useId, useRef, useState } from "react";
import type { Mermaid } from "mermaid";

// Mermaid is large and only this tab draws with it, so it loads on first
// use and is set up once.
let mermaidReady: Promise<Mermaid> | undefined;

function loadMermaid() {
  mermaidReady ??= import("mermaid").then(({ default: mermaid }) => {
    mermaid.initialize({
      startOnLoad: false,
      // The chart comes from an agent's report: no scripts, no HTML labels.
      securityLevel: "strict",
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

// StateChart draws a mermaid stateDiagram, the design review's chart of the
// feature's screens and the moves between them.
export function StateChart({ source }: { source: string }) {
  const id = `state-chart-${useId().replaceAll(":", "")}`;
  const ref = useRef<HTMLDivElement>(null);
  const [parseError, setParseError] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    async function draw() {
      try {
        const mermaid = await loadMermaid();
        const { svg } = await mermaid.render(id, source);
        const el = ref.current;
        if (cancelled || !el) {
          return;
        }
        el.innerHTML = svg;
        const chart = el.querySelector("svg");
        chart?.setAttribute("role", "img");
        chart?.setAttribute("aria-label", "state chart");
        setParseError(null);
      } catch (error: unknown) {
        if (!cancelled) {
          setParseError(error instanceof Error ? error.message : String(error));
        }
      }
    }
    void draw();
    return () => {
      cancelled = true;
    };
  }, [id, source]);

  return (
    <div className="state-chart">
      {parseError ? (
        <div className="state-chart-error" role="alert">
          <p>The state chart does not parse: {parseError}</p>
          <pre>{source}</pre>
        </div>
      ) : null}
      <div ref={ref} className="state-chart-canvas" hidden={parseError !== null} />
    </div>
  );
}
