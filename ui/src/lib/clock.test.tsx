import { act, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { TICK_MS, useNow } from "./clock";

const START = Date.parse("2026-12-01T09:00:00Z");

let renders = 0;
function Clock({ label }: { label: string }) {
  renders += 1;
  const now = useNow();
  return <span data-testid={label}>{(now - START) / 1000}</span>;
}

function setHidden(hidden: boolean) {
  Object.defineProperty(document, "hidden", { configurable: true, get: () => hidden });
  document.dispatchEvent(new Event("visibilitychange"));
}

function seconds(label: string): number {
  return Number(screen.getByTestId(label).textContent);
}

describe("useNow", () => {
  beforeEach(() => {
    vi.useFakeTimers({ now: START });
    renders = 0;
  });
  afterEach(() => {
    setHidden(false);
    vi.useRealTimers();
  });

  it("ticks once a second", () => {
    render(<Clock label="a" />);
    expect(seconds("a")).toBe(0);
    act(() => {
      vi.advanceTimersByTime(TICK_MS);
    });
    expect(seconds("a")).toBe(1);
    act(() => {
      vi.advanceTimersByTime(3 * TICK_MS);
    });
    expect(seconds("a")).toBe(4);
  });

  it("ticks on the whole second, from a start part way through one", () => {
    vi.setSystemTime(START + 400);
    render(<Clock label="a" />);
    expect(seconds("a")).toBe(0);
    act(() => {
      vi.advanceTimersByTime(600);
    });
    expect(seconds("a")).toBe(1);
  });

  it("drives every reader from one timer", () => {
    render(
      <>
        <Clock label="a" />
        <Clock label="b" />
      </>,
    );
    expect(vi.getTimerCount()).toBe(1);
    act(() => {
      vi.advanceTimersByTime(2 * TICK_MS);
    });
    expect(seconds("a")).toBe(2);
    expect(seconds("b")).toBe(2);
  });

  it("stops when the last reader goes", () => {
    const { unmount } = render(<Clock label="a" />);
    unmount();
    expect(vi.getTimerCount()).toBe(0);
  });

  it("rests while the tab is hidden and catches up when it shows", () => {
    render(<Clock label="a" />);
    act(() => setHidden(true));
    expect(vi.getTimerCount()).toBe(0);
    const before = renders;
    act(() => {
      vi.advanceTimersByTime(10 * TICK_MS);
    });
    expect(renders).toBe(before);
    expect(seconds("a")).toBe(0);

    act(() => setHidden(false));
    expect(seconds("a")).toBe(10);
    act(() => {
      vi.advanceTimersByTime(TICK_MS);
    });
    expect(seconds("a")).toBe(11);
  });
});
