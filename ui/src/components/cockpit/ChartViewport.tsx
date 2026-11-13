import { useEffect, useLayoutEffect, useRef, useState } from "react";
import type { KeyboardEvent, PointerEvent, ReactNode } from "react";
import { Minus, Plus } from "lucide-react";

const MIN_SCALE = 0.1;
const MAX_SCALE = 8;
const STEP = 1.25;
// Fitting a small chart to the width blows it up; past twice its size it
// stops growing.
const MAX_FIT = 2;
const PAD = 16;
// The inline box is as tall as the fitted chart, within these bounds.
const INLINE_MIN = 320;
const INLINE_MAX = 560;
const PAN_KEY = 48;
const WHEEL_CAP = 50;

export interface View {
  scale: number;
  x: number;
  y: number;
}

interface Size {
  width: number;
  height: number;
}

function clampScale(scale: number): number {
  return Math.min(MAX_SCALE, Math.max(MIN_SCALE, scale));
}

interface Point {
  x: number;
  y: number;
}

// zoomAt scales the view about a point of the viewport, which stays put.
export function zoomAt(view: View, scale: number, at: Point): View {
  const next = clampScale(scale);
  const k = next / view.scale;
  return { scale: next, x: at.x - (at.x - view.x) * k, y: at.y - (at.y - view.y) * k };
}

// pointIn is where a pointer is within an element.
function pointIn(el: Element, clientX: number, clientY: number): Point {
  const rect = el.getBoundingClientRect();
  return { x: clientX - rect.left, y: clientY - rect.top };
}

// fitView scales the chart to the box's width and centres it; a chart
// shorter than the box is centred down it too.
export function fitView(chart: Size, box: Size): View {
  const width = box.width - 2 * PAD;
  const scale = width > 0 ? clampScale(Math.min(width / chart.width, MAX_FIT)) : 1;
  return {
    scale,
    x: Math.max(PAD, (box.width - chart.width * scale) / 2),
    y: Math.max(PAD, (box.height - chart.height * scale) / 2),
  };
}

// chartSize is the size mermaid drew the chart at, from its viewBox.
function chartSize(svg: SVGSVGElement): Size {
  const [width, height] = (svg.getAttribute("viewBox") ?? "")
    .split(/[\s,]+/)
    .slice(2)
    .map(Number);
  return width > 0 && height > 0 ? { width, height } : { width: 400, height: 300 };
}

// ChartViewport shows an SVG chart that zooms and pans: the buttons, + − 0
// on the keyboard, Ctrl or Cmd with the wheel, a trackpad pinch, and a
// drag. It opens fitted to its width. The SVG is resized, not transformed
// as a picture, so text stays sharp at any zoom. Inline, a plain wheel
// scrolls the page past it; full screen, it pans the chart.
export function ChartViewport({
  svg,
  label,
  fullScreen = false,
  actions,
}: {
  svg: string;
  label: string;
  fullScreen?: boolean;
  actions?: ReactNode;
}) {
  const viewport = useRef<HTMLDivElement>(null);
  const canvas = useRef<HTMLDivElement>(null);
  const drag = useRef<{ id: number; x: number; y: number; from: View } | null>(null);
  // The scale a Safari pinch starts from.
  const scale = useRef(1);
  const [size, setSize] = useState<Size | null>(null);
  const [view, setView] = useState<View>({ scale: 1, x: PAD, y: PAD });
  const [height, setHeight] = useState<number>();
  const [dragging, setDragging] = useState(false);

  function fit(chart: Size) {
    const box = viewport.current;
    if (!box) {
      return;
    }
    if (fullScreen) {
      setView(fitView(chart, { width: box.clientWidth, height: box.clientHeight }));
      return;
    }
    const fitted = fitView(chart, { width: box.clientWidth, height: 0 });
    const tall = Math.round(chart.height * fitted.scale + 2 * PAD);
    const boxHeight = Math.min(INLINE_MAX, Math.max(INLINE_MIN, tall));
    setHeight(boxHeight);
    setView(fitView(chart, { width: box.clientWidth, height: boxHeight }));
  }

  // Draw the chart, then fit it.
  useLayoutEffect(() => {
    const el = canvas.current;
    if (!el) {
      return;
    }
    el.innerHTML = svg;
    const chart = el.querySelector("svg");
    if (!chart) {
      return;
    }
    chart.setAttribute("role", "img");
    chart.setAttribute("aria-label", label);
    // Mermaid sizes the chart to its container; the viewport sizes it here.
    chart.removeAttribute("width");
    chart.style.removeProperty("max-width");
    const natural = chartSize(chart);
    setSize(natural);
    fit(natural);
    // fit reads the box on open only; the chart is drawn once per source.
    // oxlint-disable-next-line react-hooks/exhaustive-deps
  }, [svg, label]);

  useLayoutEffect(() => {
    scale.current = view.scale;
    const chart = canvas.current?.querySelector("svg");
    if (!chart || !size) {
      return;
    }
    chart.style.width = `${size.width * view.scale}px`;
    chart.style.height = `${size.height * view.scale}px`;
  }, [size, view.scale]);

  // A wheel listener that may cancel the page's scroll cannot be passive,
  // which React's onWheel is.
  useEffect(() => {
    const el = viewport.current;
    if (!el) {
      return;
    }
    const box: HTMLDivElement = el;
    let pinchFrom = 1;
    function onWheel(event: WheelEvent) {
      const unit = event.deltaMode === 1 ? 16 : 1;
      if (event.ctrlKey || event.metaKey) {
        // A trackpad pinch arrives as a wheel with ctrlKey set.
        event.preventDefault();
        const at = pointIn(box, event.clientX, event.clientY);
        // A pinch sends small deltas, a mouse wheel ~100 a notch: capped,
        // a notch zooms by about 1.6 and a pinch follows the fingers.
        const delta = Math.max(-WHEEL_CAP, Math.min(WHEEL_CAP, event.deltaY * unit));
        const factor = Math.exp(-delta * 0.01);
        setView((v) => zoomAt(v, v.scale * factor, at));
      } else if (fullScreen) {
        event.preventDefault();
        setView((v) => ({ ...v, x: v.x - event.deltaX * unit, y: v.y - event.deltaY * unit }));
      }
    }
    // Safari reports a trackpad pinch as gesture events with a scale.
    function onGestureStart(event: Event) {
      event.preventDefault();
      pinchFrom = scale.current;
    }
    function onGestureChange(event: Event) {
      event.preventDefault();
      const pinch = event as Event & { scale: number; clientX: number; clientY: number };
      const at = pointIn(box, pinch.clientX, pinch.clientY);
      setView((v) => zoomAt(v, pinchFrom * pinch.scale, at));
    }
    box.addEventListener("wheel", onWheel, { passive: false });
    box.addEventListener("gesturestart", onGestureStart);
    box.addEventListener("gesturechange", onGestureChange);
    return () => {
      box.removeEventListener("wheel", onWheel);
      box.removeEventListener("gesturestart", onGestureStart);
      box.removeEventListener("gesturechange", onGestureChange);
    };
  }, [fullScreen]);

  function zoomBy(factor: number) {
    const box = viewport.current;
    const centre = { x: (box?.clientWidth ?? 0) / 2, y: (box?.clientHeight ?? 0) / 2 };
    setView((v) => zoomAt(v, v.scale * factor, centre));
  }

  function reset() {
    if (size) {
      fit(size);
    }
  }

  function onPointerDown(event: PointerEvent<HTMLDivElement>) {
    if (event.button !== 0) {
      return;
    }
    event.currentTarget.setPointerCapture(event.pointerId);
    drag.current = { id: event.pointerId, x: event.clientX, y: event.clientY, from: view };
    setDragging(true);
  }

  function onPointerMove(event: PointerEvent<HTMLDivElement>) {
    const start = drag.current;
    if (!start || start.id !== event.pointerId) {
      return;
    }
    setView({
      ...start.from,
      x: start.from.x + event.clientX - start.x,
      y: start.from.y + event.clientY - start.y,
    });
  }

  function onPointerUp(event: PointerEvent<HTMLDivElement>) {
    if (drag.current?.id === event.pointerId) {
      drag.current = null;
      setDragging(false);
    }
  }

  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    const moves: Record<string, () => void> = {
      "+": () => zoomBy(STEP),
      "=": () => zoomBy(STEP),
      "-": () => zoomBy(1 / STEP),
      "0": reset,
      ArrowLeft: () => setView((v) => ({ ...v, x: v.x + PAN_KEY })),
      ArrowRight: () => setView((v) => ({ ...v, x: v.x - PAN_KEY })),
      ArrowUp: () => setView((v) => ({ ...v, y: v.y + PAN_KEY })),
      ArrowDown: () => setView((v) => ({ ...v, y: v.y - PAN_KEY })),
    };
    const move = moves[event.key];
    if (move && !event.ctrlKey && !event.metaKey && !event.altKey) {
      event.preventDefault();
      move();
    }
  }

  return (
    <div className="state-chart-frame">
      <div className="state-chart-toolbar" role="toolbar" aria-label="Chart view">
        <button
          type="button"
          aria-label="Zoom out"
          title="Zoom out (−)"
          onClick={() => zoomBy(1 / STEP)}
        >
          <Minus size={14} strokeWidth={2} aria-hidden="true" />
        </button>
        <output className="state-chart-zoom" aria-label="Zoom">
          {Math.round(view.scale * 100)}%
        </output>
        <button type="button" aria-label="Zoom in" title="Zoom in (+)" onClick={() => zoomBy(STEP)}>
          <Plus size={14} strokeWidth={2} aria-hidden="true" />
        </button>
        <button
          type="button"
          className="state-chart-fit"
          aria-label="Fit to width"
          title="Fit to width (0)"
          onClick={reset}
        >
          Fit
        </button>
        {actions}
      </div>
      <div
        ref={viewport}
        className={dragging ? "state-chart-viewport is-dragging" : "state-chart-viewport"}
        style={fullScreen ? undefined : { height }}
        role="group"
        // oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- the chart pans and zooms from the keyboard
        tabIndex={0}
        aria-label={`${label}: drag to pan, Ctrl or Cmd and scroll to zoom`}
        onPointerDown={onPointerDown}
        onPointerMove={onPointerMove}
        onPointerUp={onPointerUp}
        onPointerCancel={onPointerUp}
        onKeyDown={onKeyDown}
      >
        <div
          ref={canvas}
          className="state-chart-canvas"
          style={{ transform: `translate(${view.x}px, ${view.y}px)` }}
        />
      </div>
    </div>
  );
}
