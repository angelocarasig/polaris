import { useMetrics } from "~/client";
import { TrustMetrics } from "./TrustMetrics";

// TrustSection is the dashboard's trust metrics, measured by the server
// from git, GitHub and Polaris state. The last report stays up, dimmed,
// while the next one is measured.
export function TrustSection() {
  const { data, error, isLoading, isPlaceholderData } = useMetrics();
  return (
    <section aria-label="Trust metrics" className="trust-section">
      <header className="trust-head">
        <h2 className="trust-title">Trust</h2>
        {data && (
          <p className="trust-meta">
            {data.ref} at <code>{data.head.slice(0, 7)}</code> · {data.months.length} months ·
            measured{" "}
            {new Date(data.generated_at).toLocaleTimeString([], {
              hour: "2-digit",
              minute: "2-digit",
            })}
          </p>
        )}
      </header>
      {data && (
        <div className={isPlaceholderData ? "trust-stale" : undefined}>
          <TrustMetrics report={data} />
        </div>
      )}
      {!data && error && <p className="trust-empty">Could not measure: {error.message}</p>}
      {!data && !error && (
        <p className="trust-empty" aria-busy={isLoading}>
          Measuring the history of the base branch…
        </p>
      )}
    </section>
  );
}
