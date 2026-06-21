import { describe, expect, it, vi, beforeEach } from "vitest";
import { fetchSnapshot, fetchConfig, fetchReviewDiff, sendControl } from "./api";

const mockFetch = vi.fn();
vi.stubGlobal("fetch", mockFetch);

beforeEach(() => {
  mockFetch.mockReset();
});

function jsonResponse(data: unknown, status = 200) {
  return Response.json(data, {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

describe("fetchSnapshot", () => {
  it("fetches and returns snapshot data", async () => {
    const data = { loop_state: "running", sessions: [] };
    mockFetch.mockResolvedValue(jsonResponse(data));

    const result = await fetchSnapshot();
    // normalizeSnapshot fills in missing array fields with defaults.
    expect(result).toMatchObject(data);
    expect(mockFetch).toHaveBeenCalledWith("/api/snapshot", { signal: undefined });
  });

  it("throws on non-OK response", async () => {
    mockFetch.mockResolvedValue(jsonResponse({}, 500));
    await expect(fetchSnapshot()).rejects.toThrow("fetchSnapshot: 500");
  });

  it("keeps delivery views and defaults missing proof to empty", async () => {
    const delivery = {
      branch: "pol-7-add-login",
      base_sha: "base",
      head_sha: "head",
      pr: { number: 42, url: "https://github.com/o/r/pull/42", draft: true },
      issue: { key: "POL-7", title: "Add login", state: "in_review" },
      review_round: 1,
    };
    const data = {
      orders: [
        { id: "POL-7", status: "in_review", stages: [], delivery },
        { id: "plain", status: "active", stages: [] },
      ],
    };
    mockFetch.mockResolvedValue(jsonResponse(data));

    const result = await fetchSnapshot();
    expect(result.orders[0]?.delivery).toEqual({ ...delivery, proof: [] });
    expect(result.orders[1]).not.toHaveProperty("delivery");
  });

  it("drops proof items of kinds the UI does not know", async () => {
    const item = { url: "/api/proof/o/x", sha: "abc", title: "t", stale: false, superseded: false };
    const data = {
      orders: [
        {
          id: "o",
          status: "in_review",
          stages: [],
          delivery: {
            branch: "b",
            base_sha: "base",
            head_sha: "head",
            review_round: 1,
            proof: [
              { ...item, id: "a", kind: "audio" },
              { ...item, id: "s", kind: "screenshot" },
            ],
          },
        },
      ],
    };
    mockFetch.mockResolvedValue(jsonResponse(data));

    const result = await fetchSnapshot();
    expect(result.orders[0]?.delivery?.proof.map((p) => p.id)).toEqual(["s"]);
  });

  it("keeps known review actions and drops unknown ones", async () => {
    const delivery = {
      branch: "b",
      base_sha: "base",
      head_sha: "head",
      review_round: 1,
      proof: [],
    };
    const data = {
      orders: [
        {
          id: "a",
          status: "in_review",
          stages: [],
          delivery: { ...delivery, review_action: "approve" },
        },
        {
          id: "b",
          status: "in_review",
          stages: [],
          delivery: { ...delivery, review_action: "merge" },
        },
      ],
    };
    mockFetch.mockResolvedValue(jsonResponse(data));

    const result = await fetchSnapshot();
    expect(result.orders.map((o) => o.delivery?.review_action)).toEqual(["approve", undefined]);
  });
});

describe("fetchConfig", () => {
  it("fetches and returns config", async () => {
    const data = { provider: "claude", model: "opus", mode: "supervised", task_types: [] };
    mockFetch.mockResolvedValue(jsonResponse(data));

    const result = await fetchConfig();
    expect(result).toEqual(data);
    expect(mockFetch).toHaveBeenCalledWith("/api/config");
  });

  it("throws on non-OK response", async () => {
    mockFetch.mockResolvedValue(jsonResponse({}, 403));
    await expect(fetchConfig()).rejects.toThrow("fetchConfig: 403");
  });
});

describe("fetchReviewDiff", () => {
  it("fetches diff for a review", async () => {
    const data = { diff: "--- a/file\n+++ b/file", truncated: false };
    mockFetch.mockResolvedValue(jsonResponse(data));

    const result = await fetchReviewDiff("order-1");
    expect(result).toEqual(data);
    expect(mockFetch).toHaveBeenCalledWith("/api/reviews/order-1/diff");
  });

  it("encodes the review id", async () => {
    mockFetch.mockResolvedValue(jsonResponse({ diff: "", truncated: false }));
    await fetchReviewDiff("order/1");
    expect(mockFetch).toHaveBeenCalledWith("/api/reviews/order%2F1/diff");
  });
});

describe("sendControl", () => {
  it("sends a control command via POST", async () => {
    const ack = { id: "1", action: "pause", status: "ok", at: "2025-01-01T00:00:00Z" };
    mockFetch.mockResolvedValue(jsonResponse(ack));

    const result = await sendControl({ action: "pause" });
    expect(result).toEqual(ack);
    expect(mockFetch).toHaveBeenCalledWith("/api/control", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ action: "pause" }),
    });
  });

  it("throws on non-OK response", async () => {
    mockFetch.mockResolvedValue(jsonResponse({}, 400));
    await expect(sendControl({ action: "pause" })).rejects.toThrow("sendControl: 400");
  });
});
