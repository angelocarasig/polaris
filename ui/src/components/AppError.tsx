import { useState } from "react";
import type { ErrorComponentProps } from "@tanstack/react-router";
import { RotateCcw } from "lucide-react";

export function AppError({ error, reset }: ErrorComponentProps) {
  const [retrying, setRetrying] = useState(false);

  function handleRetry() {
    setRetrying(true);
    reset();
    // If reset doesn't unmount us, stop the spinner after a beat.
    setTimeout(() => setRetrying(false), 2000);
  }

  return (
    <div className="flex flex-col h-full min-h-0">
      <div className="surface-chrome flex items-center justify-between px-10 h-14 border-b border-line shrink-0">
        <h1 className="font-display font-extrabold text-[15px] tracking-[-0.02em] text-fg">
          POLARIS
        </h1>
      </div>

      <div className="canvas-grid flex flex-1 items-center justify-center min-h-0 p-10">
        <div className="bg-surface-raised rounded-[22px] shadow-[var(--elev-2)] p-10 max-w-[480px] w-full animate-fade-in">
          <h2 className="font-display font-extrabold text-2xl tracking-[-0.04em] text-fg mb-2">
            Something broke
          </h2>
          <p className="text-fg-muted text-sm mb-6 text-pretty">
            The dashboard couldn&apos;t load. This usually means the polaris server is down or
            restarting.
          </p>

          <div className="bg-danger-soft rounded-xl px-4 py-3 mb-8 font-mono text-sm text-danger break-all">
            {error.message}
          </div>

          <button
            type="button"
            className="flex items-center gap-2 rounded-full px-5 py-2.5 bg-accent-solid text-on-accent text-sm font-semibold cursor-pointer transition-[background-color,scale] duration-150 hover:bg-[var(--accent-solid-hover)] active:scale-[0.96] disabled:opacity-50 disabled:cursor-not-allowed"
            onClick={handleRetry}
            disabled={retrying}
          >
            <RotateCcw size={14} className={retrying ? "animate-spin" : ""} />
            {retrying ? "retrying..." : "retry"}
          </button>
        </div>
      </div>
    </div>
  );
}
