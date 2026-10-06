import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { LiveDiff } from "./LiveDiff";
import { buildDelivery, buildOrder } from "~/test-utils";

const diffFor = (file: string) => ({
  diff: `diff --git a/${file} b/${file}\nnew file mode 100644\n--- /dev/null\n+++ b/${file}\n@@ -0,0 +1 @@\n+let zoom = 2\n`,
  truncated: false,
});

let head = "h1";
function respond(url: string): Response {
  if (url === "/api/orders/ALE-12/head") {
    return Response.json({ head });
  }
  if (url === "/api/reviews/ALE-12/diff") {
    return Response.json(diffFor(head === "h1" ? "Zoom.swift" : "Pan.swift"));
  }
  return new Response("not found", { status: 404 });
}
const fetchMock = vi.fn((url: string) => Promise.resolve(respond(url)));

function wrapper({ children }: { children: ReactNode }) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return <QueryClientProvider client={client}>{children}</QueryClientProvider>;
}

const order = buildOrder({
  id: "ALE-12",
  status: "active",
  delivery: buildDelivery({ base_sha: "b0b0b0b" }),
});

describe("LiveDiff", () => {
  beforeEach(() => {
    head = "h1";
    fetchMock.mockClear();
    vi.stubGlobal("fetch", fetchMock);
  });
  afterEach(() => vi.unstubAllGlobals());

  it("fetches the diff again when an agent commits to the order branch", async () => {
    render(<LiveDiff order={order} pollMs={20} />, { wrapper });
    expect(await screen.findByText("Zoom.swift")).toBeInTheDocument();
    const diffCalls = () =>
      fetchMock.mock.calls.filter(([url]) => url === "/api/reviews/ALE-12/diff").length;
    expect(diffCalls()).toBe(1);

    head = "h2";
    expect(await screen.findByText("Pan.swift")).toBeInTheDocument();
    await waitFor(() => expect(diffCalls()).toBe(2));
  });

  it("stops polling once the order is over", async () => {
    render(<LiveDiff order={{ ...order, status: "completed" }} pollMs={20} />, { wrapper });
    expect(await screen.findByText("Zoom.swift")).toBeInTheDocument();
    await new Promise((resolve) => {
      setTimeout(resolve, 100);
    });
    const headCalls = fetchMock.mock.calls.filter(
      ([url]) => url === "/api/orders/ALE-12/head",
    ).length;
    expect(headCalls).toBe(1);
  });
});
