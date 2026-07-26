import type { LoopState as LoopStateType } from "~/client";
import { useWSStatus } from "~/client";

export function LoopState({ state }: { state: LoopStateType }) {
  const wsStatus = useWSStatus();
  const disconnected = wsStatus === "disconnected";
  const label = disconnected ? "disconnected" : state;

  return (
    <span
      className={`flex items-center gap-[6px] rounded-full px-2.5 py-1 font-semibold ${
        disconnected ? "bg-danger-soft text-danger" : "bg-success-soft text-success"
      }`}
    >
      <span
        className={`w-1.5 h-1.5 rounded-full ${
          disconnected ? "bg-danger-solid" : "bg-success-solid animate-pulse-dot"
        }`}
      />
      {label}
    </span>
  );
}
