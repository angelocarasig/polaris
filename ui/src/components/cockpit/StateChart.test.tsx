import { fireEvent, render, screen, within } from "@testing-library/react";
import { beforeAll, describe, expect, it } from "vitest";
import { StateChart } from "./StateChart";

const CHART = "stateDiagram-v2\n  [*] --> Reading\n  Reading --> Zoomed: you pinch out";

describe("StateChart", () => {
  beforeAll(() => {
    // jsdom has no layout; mermaid measures its labels with these.
    const proto = globalThis.SVGElement.prototype as SVGElement & {
      getBBox?: () => DOMRect;
      getComputedTextLength?: () => number;
    };
    proto.getBBox = () => new DOMRect(0, 0, 80, 16);
    proto.getComputedTextLength = () => 80;
  });

  it("shows a chart that does not parse as written, and leaves nothing under the page", async () => {
    const source = "stateDiagram-v2\n  Reading --> --> Zoomed";
    render(<StateChart source={source} />);

    const alert = await screen.findByRole("alert", {}, { timeout: 5000 });
    expect(alert).toHaveTextContent(/The state chart does not parse/);
    expect(alert.querySelector("pre")).toHaveTextContent("Reading --> --> Zoomed");
    // Mermaid draws its error into a div appended to <body>; left there,
    // it grows the document past the full-height app.
    expect(document.body.querySelector("[id^='dstate-chart']")).toBeNull();
    expect(document.body.children).toHaveLength(1);
  });

  it("opens full screen over the page and closes with Esc or the close button", async () => {
    render(<StateChart source={CHART} />);
    await screen.findByRole("img", { name: "state chart" }, { timeout: 5000 });
    const open = screen.getByRole("button", { name: "Full screen" });

    fireEvent.click(open);
    const dialog = screen.getByRole("dialog", { name: "State chart, full screen" });
    // Portalled to <body> and fixed, beside the app rather than in it.
    expect(dialog.parentElement).toBe(document.body);
    // One copy of the chart, in the overlay: its ids stay unique.
    expect(screen.getAllByRole("img", { name: "state chart" })).toHaveLength(1);
    expect(within(dialog).getByRole("img", { name: "state chart" })).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Close full screen" })).toHaveFocus();

    fireEvent.keyDown(document, { key: "Escape" });
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Full screen" })).toHaveFocus();

    fireEvent.click(screen.getByRole("button", { name: "Full screen" }));
    fireEvent.click(screen.getByRole("button", { name: "Close full screen" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(screen.getByRole("img", { name: "state chart" })).toBeInTheDocument();
  });

  it("zooms the full-screen chart on its own controls", async () => {
    render(<StateChart source={CHART} />);
    await screen.findByRole("img", { name: "state chart" }, { timeout: 5000 });
    fireEvent.click(screen.getByRole("button", { name: "Full screen" }));
    const dialog = within(screen.getByRole("dialog"));
    const before = dialog.getByRole("status", { name: "Zoom" }).textContent;
    fireEvent.click(dialog.getByRole("button", { name: "Zoom in" }));
    expect(dialog.getByRole("status", { name: "Zoom" }).textContent).not.toBe(before);
  });
});
