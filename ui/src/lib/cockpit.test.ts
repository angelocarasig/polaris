import { describe, expect, it } from "vitest";
import { agoLabel, driverStatus, liveProof, rosterTone } from "./cockpit";
import { stageDurationSeconds } from "./workpad";
import { buildDelivery, buildOrder, buildProofItem, buildStage } from "~/test-utils";
import type { ProofView } from "~/client";

const item = (id: string, kind: ProofView["kind"], superseded = false) =>
  buildProofItem({ id, kind, superseded });
const ids = (items: { id: string }[]) => items.map((i) => i.id);

describe("liveProof", () => {
  it("puts recordings under Proof and everything else under Tests", () => {
    const order = buildOrder({
      delivery: buildDelivery({
        proof: [
          item("old-shot", "screenshot", true),
          item("shot", "screenshot"),
          item("demo", "video"),
          item("verify", "tests"),
          item("bench", "perf"),
          item("old-bench", "perf", true),
          item("docs", "docs"),
          item("note", "quality"),
        ],
      }),
    });
    const proof = liveProof(order);
    expect(ids(proof.videos)).toEqual(["demo"]);
    expect(ids(proof.screenshots)).toEqual(["shot"]);
    expect(ids(proof.results)).toEqual(["verify", "bench", "docs", "note"]);
  });

  it("is empty for an order with no delivery yet", () => {
    expect(liveProof(buildOrder({ delivery: undefined }))).toEqual({
      videos: [],
      screenshots: [],
      results: [],
    });
  });
});

describe("driverStatus", () => {
  it("is not started before any stage ran", () => {
    expect(driverStatus(buildOrder({ stages: [buildStage({ status: "pending" })] }))).toBe(
      "not started",
    );
  });

  it("follows the running drive stage, not the last driver's word", () => {
    const order = buildOrder({
      driver: { session_id: "old", status: "done", open: false },
      stages: [buildStage({ status: "running", session_id: "new" })],
    });
    expect(driverStatus(order)).toBe("running");
  });

  it("is what the driver said once no stage runs", () => {
    const order = buildOrder({
      driver: { session_id: "d", status: "done", open: false },
      stages: [buildStage({ status: "completed", session_id: "d" })],
    });
    expect(driverStatus(order)).toBe("done");
  });

  it("is waiting in review while its session is kept open", () => {
    const order = buildOrder({
      status: "in_review",
      driver: { session_id: "d", status: "done", open: true },
      stages: [buildStage({ status: "completed", session_id: "d" })],
    });
    expect(driverStatus(order)).toBe("waiting in review");
    expect(rosterTone(driverStatus(order))).toBe("blocked");
  });

  it("is queued while its kept-open session waits for a slot for the next round", () => {
    const order = buildOrder({
      status: "active",
      driver: { session_id: "d", status: "done", open: true },
      stages: [
        buildStage({ status: "completed", session_id: "d" }),
        buildStage({ status: "pending" }),
      ],
    });
    expect(driverStatus(order)).toBe("queued");
    expect(rosterTone(driverStatus(order))).toBe("queued");
  });
});

describe("rosterTone", () => {
  it("tints agent statuses as themselves", () => {
    for (const status of ["running", "done", "failed", "stopped", "blocked", "queued"]) {
      expect(rosterTone(status)).toBe(status);
    }
  });

  it("tints the driver's stage statuses by what they mean", () => {
    expect(rosterTone("dispatching")).toBe("running");
    expect(rosterTone("completed")).toBe("done");
    expect(rosterTone("review")).toBe("blocked");
    expect(rosterTone("cancelled")).toBe("stopped");
    expect(rosterTone("skipped")).toBe("stopped");
    expect(rosterTone("pending")).toBe("queued");
    expect(rosterTone("not started")).toBe("queued");
  });
});

describe("agoLabel", () => {
  const at = "2026-12-01T09:00:00Z";
  const t = Date.parse(at);

  it("turns over from just now to minutes, hours and days", () => {
    expect(agoLabel(at, t + 59_000)).toBe("just now");
    expect(agoLabel(at, t + 60_000)).toBe("1m ago");
    expect(agoLabel(at, t + 61 * 60_000)).toBe("1h ago");
    expect(agoLabel(at, t + 25 * 3_600_000)).toBe("1d ago");
    expect(agoLabel(undefined, t)).toBe("");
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
