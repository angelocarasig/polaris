import { useSyncExternalStore } from "react";

// TICK_MS is how often the shared clock moves.
export const TICK_MS = 1000;

// One clock serves every live timer on the page: a single timeout, started
// by the first reader and stopped by the last, that ticks on the whole
// second so every timer turns over together. It rests while the tab is
// hidden and catches up the moment the tab shows again.
const listeners = new Set<() => void>();
let current = Date.now();
let timer: ReturnType<typeof setTimeout> | undefined;

function emit() {
  current = Date.now();
  for (const listener of listeners) {
    listener();
  }
}

function schedule() {
  timer = setTimeout(
    () => {
      emit();
      schedule();
    },
    TICK_MS - (Date.now() % TICK_MS),
  );
}

function start() {
  if (timer === undefined && !document.hidden) {
    schedule();
  }
}

function stop() {
  clearTimeout(timer);
  timer = undefined;
}

function onVisibility() {
  if (document.hidden) {
    stop();
    return;
  }
  emit();
  start();
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  if (listeners.size === 1) {
    document.addEventListener("visibilitychange", onVisibility);
    start();
  }
  return () => {
    listeners.delete(listener);
    if (listeners.size === 0) {
      stop();
      document.removeEventListener("visibilitychange", onVisibility);
    }
  };
}

// snapshot is the last tick's time. With no reader the clock is not
// ticking, so the first reader gets the current whole second: fresh, and the
// same on each call within it.
function snapshot(): number {
  if (listeners.size === 0) {
    const now = Date.now();
    current = now - (now % TICK_MS);
  }
  return current;
}

// useNow is the time now in milliseconds, moving once a second. Read it in
// the smallest component that shows a live time, so only that re-renders.
export function useNow(): number {
  return useSyncExternalStore(subscribe, snapshot, snapshot);
}
