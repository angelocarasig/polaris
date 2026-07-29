import { Suspense, useMemo, useCallback, useEffect } from "react";
import {
  createRootRoute,
  HeadContent,
  Outlet,
  useLocation,
  useNavigate,
} from "@tanstack/react-router";
import { QueryClient, QueryClientProvider, useQueryClient } from "@tanstack/react-query";
import { ActiveChannelProvider } from "~/client";
import { connectWS } from "~/client/ws";
import type { ChannelId } from "~/client";
import { NewIssueProvider } from "~/components/NewIssueDialog";
import { Sidebar } from "~/components/Sidebar";
import { pageTitle } from "~/lib/page-title";
import "~/app.css";

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: Infinity,
      refetchOnWindowFocus: false,
    },
  },
});

function RootComponent() {
  const { pathname } = useLocation();
  const navigate = useNavigate();

  const activeChannel: ChannelId = useMemo(() => {
    if (pathname.startsWith("/actor/")) {
      return { type: "agent", sessionId: pathname.slice("/actor/".length) };
    }
    return { type: "scheduler" };
  }, [pathname]);

  const setActiveChannel = useCallback(
    (channel: ChannelId) => {
      if (channel.type === "scheduler") {
        navigate({ to: "/feed" });
      } else {
        navigate({ to: "/actor/$id", params: { id: channel.sessionId } });
      }
    },
    [navigate],
  );

  if (pathname === "/onboarding") {
    return <Outlet />;
  }

  return (
    <ActiveChannelProvider channel={activeChannel} onChannelChange={setActiveChannel}>
      <WSConnectionBridge />
      <Suspense fallback={<div className="surface-chrome h-screen bg-surface" />}>
        <NewIssueProvider>
          <div className="app-layout h-screen">
            <Sidebar />
            <Outlet />
          </div>
        </NewIssueProvider>
      </Suspense>
    </ActiveChannelProvider>
  );
}

function WSConnectionBridge() {
  const qc = useQueryClient();
  useEffect(() => connectWS(qc), [qc]);
  return null;
}

export const Route = createRootRoute({
  // Child routes override the title with their own page name.
  head: () => ({
    meta: [
      { title: pageTitle() },
      { name: "description", content: "Polaris: agents deliver tracker issues as reviewed PRs." },
    ],
  }),
  component: () => (
    <QueryClientProvider client={queryClient}>
      <HeadContent />
      <RootComponent />
    </QueryClientProvider>
  ),
});
