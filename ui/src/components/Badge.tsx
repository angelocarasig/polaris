const BADGE_CLASS: Record<string, string> = {
  execute: "bg-success-soft text-success",
  review: "bg-warning-soft text-warning",
  reflect: "bg-danger-soft text-danger",
  schedule: "bg-accent-soft text-accent",
  plan: "bg-info-soft text-info",
};

export function Badge({ type }: { type: string }) {
  const cls = BADGE_CLASS[type] ?? "bg-surface-sunken text-fg-muted";
  return (
    <span
      className={`font-mono text-[0.6875rem] font-semibold rounded-full px-2.5 py-0.5 inline-block animate-scale-in transition-colors duration-150 ${cls}`}
    >
      {type}
    </span>
  );
}
