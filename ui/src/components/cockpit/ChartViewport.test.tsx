import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { ChartViewport, fitView, zoomAt } from "./ChartViewport";

const SVG = '<svg viewBox="0 0 800 400" width="100%" style="max-width: 800px;"></svg>';

const zoom = () => screen.getByRole("status", { name: "Zoom" });
const chart = () => screen.getByRole("img", { name: "state chart" });

describe("ChartViewport", () => {
  it("zooms in and out with the buttons, resizing the SVG, and fits back", () => {
    render(<ChartViewport svg={SVG} label="state chart" />);
    // jsdom has no layout, so the chart opens at 100%.
    expect(zoom()).toHaveTextContent("100%");
    expect(chart().style.width).toBe("800px");

    fireEvent.click(screen.getByRole("button", { name: "Zoom in" }));
    expect(zoom()).toHaveTextContent("125%");
    // The SVG is drawn larger, not scaled as a picture.
    expect(chart().style.width).toBe("1000px");
    expect(chart().style.height).toBe("500px");

    fireEvent.click(screen.getByRole("button", { name: "Zoom out" }));
    fireEvent.click(screen.getByRole("button", { name: "Zoom out" }));
    expect(zoom()).toHaveTextContent("80%");

    fireEvent.click(screen.getByRole("button", { name: "Fit to width" }));
    expect(zoom()).toHaveTextContent("100%");
  });

  it("zooms with Ctrl or Cmd and the wheel, and leaves a plain wheel to the page inline", () => {
    render(<ChartViewport svg={SVG} label="state chart" />);
    const viewport = screen.getByRole("group", { name: /state chart/ });

    const plain = new WheelEvent("wheel", { deltaY: 100, bubbles: true, cancelable: true });
    viewport.dispatchEvent(plain);
    expect(plain.defaultPrevented).toBe(false);
    expect(zoom()).toHaveTextContent("100%");

    fireEvent.wheel(viewport, { deltaY: -50, ctrlKey: true });
    expect(zoom()).toHaveTextContent("165%");
    fireEvent.wheel(viewport, { deltaY: 50, metaKey: true });
    expect(zoom()).toHaveTextContent("100%");
  });

  it("zooms and fits from the keyboard", () => {
    render(<ChartViewport svg={SVG} label="state chart" />);
    const viewport = screen.getByRole("group", { name: /state chart/ });
    fireEvent.keyDown(viewport, { key: "+" });
    expect(zoom()).toHaveTextContent("125%");
    fireEvent.keyDown(viewport, { key: "0" });
    expect(zoom()).toHaveTextContent("100%");
  });
});

describe("zoomAt", () => {
  it("keeps the point zoomed about where it was", () => {
    const view = zoomAt({ scale: 1, x: 10, y: 20 }, 2, { x: 110, y: 120 });
    expect(view).toEqual({ scale: 2, x: -90, y: -80 });
  });

  it("stops at the scale's bounds", () => {
    expect(zoomAt({ scale: 1, x: 0, y: 0 }, 100, { x: 0, y: 0 }).scale).toBe(8);
    expect(zoomAt({ scale: 1, x: 0, y: 0 }, 0, { x: 0, y: 0 }).scale).toBe(0.1);
  });
});

describe("fitView", () => {
  it("fits a wide chart to the width and centres it down a taller box", () => {
    expect(fitView({ width: 2000, height: 500 }, { width: 1032, height: 600 })).toEqual({
      scale: 0.5,
      x: 16,
      y: 175,
    });
  });

  it("grows a small chart no more than twice its size", () => {
    expect(fitView({ width: 100, height: 50 }, { width: 1032, height: 0 }).scale).toBe(2);
  });
});
