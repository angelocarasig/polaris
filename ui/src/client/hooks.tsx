import { createElement, createContext, useContext, useEffect, useSyncExternalStore } from "react";
import {
  keepPreviousData,
  useQuery,
  useSuspenseQuery,
  useQueryClient,
  useMutation,
} from "@tanstack/react-query";
import {
  SNAPSHOT_KEY,
  subscribeSession,
  unsubscribeSession,
  sendWSControl,
  subscribeWSStatus,
  getWSStatus,
} from "./ws";
import type { WSStatus } from "./ws";
import {
  fetchSnapshot,
  fetchSessionEvents,
  sendControl,
  fetchReviewDiff,
  fetchProofText,
  fetchHandover,
  fetchMetrics,
  fetchOrderHead,
} from "./api";
import { chooseNewerSnapshot } from "./snapshot-freshness";
import type {
  Snapshot,
  EventLine,
  ControlCommand,
  ControlAck,
  DiffResponse,
  MetricsReport,
  DeliveryView,
  ChannelId,
} from "./types";

// Connects WS on mount, seeds cache with initial fetch, and keeps
// snapshot data live via WebSocket.
export function useSnapshot() {
  const queryClient = useQueryClient();

  return useQuery<Snapshot>({
    queryKey: SNAPSHOT_KEY,
    queryFn: async ({ signal }) => {
      const incoming = await fetchSnapshot(signal);
      const current = queryClient.getQueryData<Snapshot>(SNAPSHOT_KEY);
      return chooseNewerSnapshot(current, incoming);
    },
    // WS handles updates; only fetch once for initial seed.
    staleTime: Infinity,
    refetchOnMount: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  });
}

// Suspense variant -- throws until the initial snapshot arrives.
// The component calling this must be wrapped in a <Suspense> boundary.
export function useSuspenseSnapshot() {
  const queryClient = useQueryClient();

  return useSuspenseQuery<Snapshot>({
    queryKey: SNAPSHOT_KEY,
    queryFn: async ({ signal }) => {
      const incoming = await fetchSnapshot(signal);
      const current = queryClient.getQueryData<Snapshot>(SNAPSHOT_KEY);
      return chooseNewerSnapshot(current, incoming);
    },
    staleTime: Infinity,
    refetchOnMount: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  });
}

export function useSessionEvents(sessionId: string | undefined, initialData?: EventLine[]) {
  useEffect(() => {
    if (!sessionId) {
      return;
    }
    subscribeSession(sessionId);
    return () => unsubscribeSession(sessionId);
  }, [sessionId]);

  return useQuery<EventLine[]>({
    queryKey: ["sessionEvents", sessionId],
    queryFn: ({ signal }) => (sessionId ? fetchSessionEvents(sessionId, undefined, signal) : []),
    enabled: Boolean(sessionId),
    initialData,
    staleTime: Infinity,
    refetchOnWindowFocus: false,
    refetchOnMount: false,
  });
}

export function useWSStatus(): WSStatus {
  return useSyncExternalStore(subscribeWSStatus, getWSStatus);
}

// The diff of an order's branch is fixed by its base and head commits, so it
// is cached per pair: a revise or rebase moves one and fetches again.
export function useReviewDiff(
  orderId: string,
  delivery: Pick<DeliveryView, "base_sha" | "head_sha">,
) {
  return useQuery<DiffResponse>({
    queryKey: ["review-diff", orderId, delivery.base_sha, delivery.head_sha],
    queryFn: () => fetchReviewDiff(orderId),
    staleTime: Infinity,
  });
}

// useMetrics is the dashboard's trust metrics. They move with merges, not
// seconds, so they are fetched again every few minutes, the last report
// kept on screen meanwhile.
export function useMetrics() {
  return useQuery<MetricsReport>({
    queryKey: ["metrics"],
    queryFn: fetchMetrics,
    staleTime: 60_000,
    refetchInterval: 5 * 60_000,
    placeholderData: keepPreviousData,
  });
}

// useOrderHead polls the commit the order branch is at, every `pollMs`
// while `live`; once the order is over it is fetched once.
export function useOrderHead(orderId: string, live: boolean, pollMs: number) {
  return useQuery<string>({
    queryKey: ["order-head", orderId],
    queryFn: () => fetchOrderHead(orderId),
    refetchInterval: live ? pollMs : false,
    staleTime: live ? 0 : Infinity,
  });
}

// useLiveDiff is the order branch's diff against its base at `head`. Each
// commit is a new head, so the diff is fetched again only after a commit;
// the last diff stays on screen while the next one loads.
export function useLiveDiff(orderId: string, head: string | undefined) {
  return useQuery<DiffResponse>({
    queryKey: ["live-diff", orderId, head],
    queryFn: () => fetchReviewDiff(orderId),
    enabled: head !== undefined,
    staleTime: Infinity,
    placeholderData: keepPreviousData,
  });
}

// useHandoverText fetches a handover file. `version` is the file's
// updated_at from the snapshot, so a rewritten file is fetched again and an
// unchanged one is not. While a new version loads, the last text of the
// same file stays up; another file's never does.
export function useHandoverText(url: string | undefined, version: string) {
  return useQuery<string>({
    queryKey: ["handover", url, version],
    queryFn: () => fetchHandover(url ?? ""),
    enabled: url !== undefined,
    staleTime: Infinity,
    placeholderData: (previous, previousQuery) =>
      previousQuery?.queryKey[1] === url ? previous : undefined,
  });
}

// Proof files are written once under an item ID and never change, so a
// fetched body stays valid for the page's lifetime.
export function useProofText(url: string) {
  return useQuery<string>({
    queryKey: ["proof-text", url],
    queryFn: () => fetchProofText(url),
    staleTime: Infinity,
  });
}

interface ActiveChannelContextValue {
  activeChannel: ChannelId;
  setActiveChannel: (channel: ChannelId) => void;
}

const ActiveChannelContext = createContext<ActiveChannelContextValue | null>(null);

export function ActiveChannelProvider({
  channel,
  onChannelChange,
  children,
}: {
  channel: ChannelId;
  onChannelChange: (channel: ChannelId) => void;
  children: React.ReactNode;
}) {
  return createElement(
    ActiveChannelContext.Provider,
    { value: { activeChannel: channel, setActiveChannel: onChannelChange } },
    children,
  );
}

export function useActiveChannel() {
  const ctx = useContext(ActiveChannelContext);
  if (!ctx) {
    throw new Error("useActiveChannel used outside ActiveChannelProvider");
  }
  return ctx;
}

export function useSendControl() {
  const queryClient = useQueryClient();
  return useMutation<ControlAck, Error, ControlCommand>({
    mutationFn: async (cmd) => {
      const cmdWithID: ControlCommand = {
        ...cmd,
        id: cmd.id ?? `ui-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
      };
      try {
        return await sendWSControl(cmdWithID);
      } catch {
        return sendControl(cmdWithID);
      }
    },
    onSuccess: () => {
      // When WS is connected, snapshot pushes are authoritative and arrive
      // after control processing. Invalidating here can race and overwrite a
      // newer WS snapshot with an older HTTP response.
      if (getWSStatus() !== "connected") {
        queryClient.invalidateQueries({ queryKey: SNAPSHOT_KEY });
      }
    },
  });
}
