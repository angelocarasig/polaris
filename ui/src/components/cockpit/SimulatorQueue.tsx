import type { SimLeaseView, SimulatorsView } from "~/client";

// IN_USE are the lease statuses that take one of the shared simulators.
const IN_USE = new Set(["held", "cloning"]);

function describe(lease: SimLeaseView): string {
  switch (lease.status) {
    case "held": {
      return "holds a simulator";
    }
    case "cloning": {
      return "is cloning a simulator";
    }
    case "waiting": {
      return lease.behind ? `waiting behind ${lease.behind}` : "waiting";
    }
    case "failed": {
      return lease.error ? `failed: ${lease.error}` : "failed";
    }
    default: {
      return lease.status;
    }
  }
}

// SimulatorQueue is the simulators every order shares: who holds one, who
// waits and behind whom, this order's agents first.
export function SimulatorQueue({
  orderId,
  simulators,
}: {
  orderId: string;
  simulators: SimulatorsView;
}) {
  const inUse = simulators.leases.filter((lease) => IN_USE.has(lease.status)).length;
  const waiting = simulators.leases.filter((lease) => lease.status === "waiting").length;
  const rank = (lease: SimLeaseView) =>
    (lease.order_id === orderId ? 0 : 2) + (IN_USE.has(lease.status) ? 0 : 1);
  const leases = simulators.leases.toSorted((a, b) => rank(a) - rank(b));
  return (
    <section className="cockpit-card sims" aria-label="Simulators">
      <header className="cockpit-card-head">
        <span>Simulators</span>
        <span className="cockpit-card-count">
          {inUse} of {simulators.capacity} in use{waiting > 0 ? ` · ${waiting} waiting` : ""}
        </span>
      </header>
      {leases.length > 0 ? (
        <ul className="sims-list">
          {leases.map((lease) => {
            const own = lease.order_id === orderId;
            return (
              <li
                key={lease.lease_id}
                className={`sims-row sims-${lease.status} ${own ? "sims-own" : ""}`}
                title={lease.name}
              >
                <span className="sims-dot" aria-hidden="true" />
                <span className="sims-holder">
                  {own ? lease.holder : `${lease.order_id}/${lease.holder}`}
                </span>
                <span className="sims-state">{describe(lease)}</span>
              </li>
            );
          })}
        </ul>
      ) : null}
    </section>
  );
}
