import { describe, expect, it } from "vitest";
import { driverStatus } from "./cockpit";
import { stageDurationSeconds } from "./workpad";
import { buildOrder, buildStage } from "~/test-utils";

describe("driverStatus", () => {
  it("is not started before any stage ran", () => {
    expect(driverStatus(buildOrder({ stages: [buildStage({ status: "pending" })] }))).toBe(
      "not started",
    );
  });

  it("follows the running drive stage, not the last driver's word", () => {
    const order = buildOrder({
      driver: { session_id: "old", status: "done" },
      stages: [buildStage({ status: "running", session_id: "new" })],
    });
    expect(driverStatus(order)).toBe("running");
  });

  it("is what the driver said once no stage runs", () => {
    const order = buildOrder({
      driver: { session_id: "d", status: "done" },
      stages: [buildStage({ status: "completed", session_id: "d" })],
    });
    expect(driverStatus(order)).toBe("done");
  });
});

describe("stageDurationSeconds", () => {
  it("times a requeued live stage to now, ignoring its last run's end", () => {
    const stage = buildStage({
      status: "running",
      started_at: "2026-12-01T11:11:43Z",
      completed_at: "2026-12-01T11:11:21Z",
    });
    expect(stageDurationSeconds(stage, Date.parse("2026-12-01T11:13:43Z"))).toBe(120);
  });
});
