import { render, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { SimulatorQueue } from "./SimulatorQueue";
import type { SimulatorsView } from "~/client";

const lease = (
  over: Partial<SimulatorsView["leases"][number]>,
): SimulatorsView["leases"][number] => ({
  lease_id: "sim-1",
  order_id: "ALE-12",
  holder: "pilot-1",
  name: "polaris-ab12-ALE-12-pilot-1",
  status: "held",
  udid: "U1",
  error: "",
  requested_at: "2026-12-01T09:00:00Z",
  granted_at: "2026-12-01T09:01:00Z",
  behind: "",
  summary: "",
  ...over,
});

describe("SimulatorQueue", () => {
  it("shows the shared simulators in use, this order's first, and who waits behind whom", () => {
    render(
      <SimulatorQueue
        orderId="ALE-12"
        simulators={{
          capacity: 2,
          leases: [
            lease({ lease_id: "sim-2", order_id: "ALE-13", holder: "tester-1", status: "held" }),
            lease({}),
            lease({
              lease_id: "sim-3",
              order_id: "ALE-12",
              holder: "tester-1",
              status: "waiting",
              behind: "ALE-13/tester-1",
              granted_at: "",
            }),
          ],
        }}
      />,
    );
    const queue = screen.getByRole("region", { name: "Simulators" });
    expect(within(queue).getByText("2 of 2 in use · 1 waiting")).toBeInTheDocument();
    const rows = within(queue).getAllByRole("listitem");
    expect(rows[0]).toHaveTextContent("pilot-1");
    expect(rows[0]).toHaveTextContent("holds a simulator");
    expect(rows[1]).toHaveTextContent("tester-1");
    expect(rows[1]).toHaveTextContent("waiting behind ALE-13/tester-1");
    expect(rows[2]).toHaveTextContent("ALE-13/tester-1");
  });

  it("is quiet when no order holds a simulator", () => {
    render(<SimulatorQueue orderId="ALE-12" simulators={{ capacity: 2, leases: [] }} />);
    expect(screen.getByText("0 of 2 in use")).toBeInTheDocument();
  });
});
