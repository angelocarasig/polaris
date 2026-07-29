import { useState } from "react";
import {
  useActiveChannel,
  useSuspenseSnapshot,
  useWSStatus,
  formatCost,
  isLiveStageStatus,
} from "~/client";
import type { Order, Session, Stage, StageStatus } from "~/client";
import { BOARD_COLUMN_LABEL, cardTitle } from "~/lib/board";
import type { BoardCard } from "~/lib/board";
import { issueGroups, issueKey, systemOrders } from "~/lib/issues";
import { isReviewOrder, reviewOrders } from "~/lib/reviews";
import { keyedStages } from "~/lib/stages";
import { Link, useLocation, useNavigate } from "@tanstack/react-router";
import {
  LayoutGrid,
  SquareKanban,
  User,
  Network,
  BadgeCheck,
  Play,
  Pause,
  SkipForward,
  Check,
  X,
  Square,
  ChevronRight,
  Github,
  KanbanSquare,
  ArrowUpRight,
} from "lucide-react";
import { OverflowTooltip } from "./OverflowTooltip";

const stageStatusIcon: Record<StageStatus, { icon: React.ReactNode; cls: string }> = {
  pending: { icon: <Square size={11} />, cls: "stage-pending" },
  dispatching: { icon: <Play size={12} strokeWidth={2.25} />, cls: "stage-active" },
  running: { icon: <Play size={12} strokeWidth={2.25} />, cls: "stage-active" },
  review: { icon: <Pause size={12} strokeWidth={2.25} />, cls: "stage-active" },
  completed: { icon: <Check size={11} />, cls: "stage-done" },
  failed: { icon: <X size={11} />, cls: "stage-done" },
  skipped: { icon: <SkipForward size={11} />, cls: "stage-pending" },
  cancelled: { icon: <Square size={11} />, cls: "stage-pending" },
};

function ConnectionDot() {
  const status = useWSStatus();
  let cls = "idle";
  if (status === "connected") {
    cls = "active";
  } else if (status === "connecting") {
    cls = "thinking";
  }
  return <div className={`status-dot ${cls}`} role="status" aria-label={`Connection: ${status}`} />;
}

function NavLink({
  to,
  label,
  active,
  icon,
}: {
  to: string;
  label: string;
  active: boolean;
  icon: React.ReactNode;
}) {
  return (
    <Link
      to={to}
      className={`nav-item ${active ? "active" : ""}`}
      aria-current={active ? "page" : undefined}
    >
      {icon}
      {label}
    </Link>
  );
}

// ExternalLink opens one of the project's pages elsewhere in a new tab.
function ExternalLink({
  href,
  label,
  description,
  icon,
}: {
  href: string;
  label: string;
  description: string;
  icon: React.ReactNode;
}) {
  return (
    <a
      href={href}
      target="_blank"
      rel="noopener noreferrer"
      className="sidebar-link"
      aria-label={`${description} (opens in a new tab)`}
      title={href}
    >
      {icon}
      <span className="sidebar-link-label">{label}</span>
      <ArrowUpRight className="sidebar-link-external" size={12} strokeWidth={2} aria-hidden />
    </a>
  );
}

// ProjectLinks are quick links to the project's Linear board and GitHub
// repository; each shows only when the snapshot has its address.
function ProjectLinks({ trackerUrl, repoUrl }: { trackerUrl: string; repoUrl: string }) {
  if (!trackerUrl && !repoUrl) {
    return null;
  }
  return (
    <nav className="sidebar-links" aria-label="Project links">
      {trackerUrl && (
        <ExternalLink
          href={trackerUrl}
          label="Linear"
          description="Open the Linear board"
          icon={
            <KanbanSquare className="sidebar-link-icon" size={14} strokeWidth={1.75} aria-hidden />
          }
        />
      )}
      {repoUrl && (
        <ExternalLink
          href={repoUrl}
          label="GitHub"
          description="Open the GitHub repository"
          icon={<Github className="sidebar-link-icon" size={14} strokeWidth={1.75} aria-hidden />}
        />
      )}
    </nav>
  );
}

function statusLabel(status: ReturnType<typeof useWSStatus>): string {
  if (status === "connected") {
    return "running";
  }
  if (status === "connecting") {
    return "connecting";
  }
  return "offline";
}

function isScheduleOnlyOrder(order: { stages: { task_key?: string }[] }): boolean {
  return (
    order.stages.length > 0 &&
    order.stages.every((s) => s.task_key?.toLowerCase().trim() === "schedule")
  );
}

function isScheduleStage(stage: { task_key?: string }): boolean {
  return stage.task_key?.toLowerCase().trim() === "schedule";
}

// issueKeyFromPath is the key of the issue page at `pathname`, if it is one.
function issueKeyFromPath(pathname: string): string | undefined {
  if (!pathname.startsWith("/issues/")) {
    return undefined;
  }
  const raw = pathname.slice("/issues/".length);
  try {
    return decodeURIComponent(raw);
  } catch {
    return raw;
  }
}

// stageSessionId is the session whose feed a stage opens: its own, else,
// for a schedule stage while the schedule skill bootstraps, the bootstrap
// session.
function stageSessionId(stage: Stage, bootstrapSession?: Session): string | undefined {
  if (stage.session_id) {
    return stage.session_id;
  }
  return isScheduleStage(stage) ? bootstrapSession?.id : undefined;
}

// stageIcon looks a stage's status up, falling back to pending: the
// snapshot is outside data, and a status newer than this UI must not crash
// the sidebar.
function stageIcon(status: StageStatus): { icon: React.ReactNode; cls: string } {
  return Object.hasOwn(stageStatusIcon, status) ? stageStatusIcon[status] : stageStatusIcon.pending;
}

function hasLiveStage(order: Order): boolean {
  return order.stages.some((s) => isLiveStageStatus(s.status));
}

// StageList is an expanded order's stages, each linking to its agent's
// feed, then "Review" while the order is in review. `bootstrapSession`
// stands in for a schedule stage's session while the schedule skill
// bootstraps.
function StageList({
  order,
  open,
  activeSessionId,
  bootstrapSession,
}: {
  order: Order;
  open: boolean;
  activeSessionId: string | undefined;
  bootstrapSession?: Session;
}) {
  return (
    // Collapsed stages stay mounted so opening fades them in; inert keeps
    // them out of the tab order and the accessibility tree meanwhile.
    <div className={`tree-stages ${open ? "open" : ""}`} inert={!open}>
      {keyedStages(order.stages).map(({ key, stage, index }) => {
        const sessionId = stageSessionId(stage, bootstrapSession);
        const info = stageIcon(stage.status);
        const label = `${stage.task_key || stage.skill || "Stage"} ${index + 1}`;
        const content = (
          <>
            <span className="tree-icon">{info.icon}</span>
            <OverflowTooltip className="tree-stage-label" text={label} />
          </>
        );
        if (!sessionId) {
          return (
            <span key={key} className={`tree-stage ${info.cls}`}>
              {content}
            </span>
          );
        }
        const current = sessionId === activeSessionId;
        return (
          <Link
            key={key}
            to="/actor/$id"
            params={{ id: sessionId }}
            className={`tree-stage ${info.cls} stage-clickable ${current ? "stage-current" : ""}`}
            aria-current={current ? "page" : undefined}
          >
            {content}
          </Link>
        );
      })}
      {isReviewOrder(order) && (
        <Link
          to="/reviews"
          search={{ order: order.id }}
          className="tree-stage stage-review stage-clickable"
        >
          <span className="tree-icon">
            <BadgeCheck size={12} strokeWidth={2} />
          </span>
          <span className="tree-stage-label">Review</span>
        </Link>
      )}
    </div>
  );
}

// IssueRow is one board card in the sidebar: the issue's key and title,
// linking to its page, with a toggle for its order's stages.
function IssueRow({
  card,
  open,
  active,
  activeSessionId,
  onToggle,
}: {
  card: BoardCard;
  open: boolean;
  active: boolean;
  activeSessionId: string | undefined;
  onToggle: () => void;
}) {
  const key = issueKey(card);
  const order = card.type === "order" ? card.order : undefined;
  const title = card.type === "order" ? cardTitle(card.order) : card.issue.title;
  const live = order !== undefined && hasLiveStage(order);
  return (
    <li className="tree-issue">
      <div
        className={`tree-order tree-issue-row ${active ? "active" : ""} ${live ? "has-active-stage" : ""}`}
      >
        {order ? (
          <button
            type="button"
            className="tree-toggle"
            onClick={onToggle}
            aria-expanded={open}
            aria-label={`${open ? "Hide" : "Show"} stages of ${key}`}
          >
            <ChevronRight className={`tree-chevron ${open ? "open" : ""}`} size={14} />
          </button>
        ) : (
          <span className="tree-toggle" aria-hidden="true" />
        )}
        <Link
          to="/issues/$key"
          params={{ key }}
          className="tree-issue-link"
          aria-current={active ? "page" : undefined}
        >
          <span className="tree-issue-key">{key}</span>
          <OverflowTooltip className="tree-issue-title" text={title} />
        </Link>
        {live && <div className="status-dot active" />}
      </div>
      {order && <StageList order={order} open={open} activeSessionId={activeSessionId} />}
    </li>
  );
}

// Sidebar is the app's navigation: the views, then every issue on the
// board grouped by column, then the system work no issue tracks.
export function Sidebar() {
  const { data: snapshot } = useSuspenseSnapshot();
  const { activeChannel } = useActiveChannel();
  const { pathname } = useLocation();
  const navigate = useNavigate();
  const reviewCount = reviewOrders(snapshot).length;
  const [expandedOrders, setExpandedOrders] = useState<Set<string>>(() => {
    const initial = new Set<string>();
    for (const order of snapshot.orders) {
      if (hasLiveStage(order)) {
        initial.add(order.id);
      }
    }
    return initial;
  });

  function toggleOrder(orderId: string) {
    setExpandedOrders((prev) => {
      const next = new Set(prev);
      if (next.has(orderId)) {
        next.delete(orderId);
      } else {
        next.add(orderId);
      }
      return next;
    });
  }

  const now = Date.parse(snapshot.updated_at);
  const groups = issueGroups(snapshot, now);
  const issueCount = groups.reduce((sum, group) => sum + group.cards.length, 0);
  const activeIssueKey = issueKeyFromPath(pathname);
  const activeSessionId = activeChannel.type === "agent" ? activeChannel.sessionId : undefined;

  const isSchedulerActive = activeChannel.type === "scheduler" && pathname === "/feed";
  const isFeedRoute = pathname === "/feed" || pathname.startsWith("/actor/");
  const wsStatus = useWSStatus();
  const currentStatusLabel = statusLabel(wsStatus);
  const schedulerRunning = snapshot.sessions.some(
    (s) => isScheduleStage(s) && s.status === "running",
  );
  const hasSchedulerSession = snapshot.sessions.some(isScheduleStage);
  const bootstrapScheduleSession = snapshot.sessions.find(
    (s) => s.id.toLowerCase().startsWith("bootstrap-schedule") && s.status === "running",
  );
  const bootstrapping =
    bootstrapScheduleSession !== undefined ||
    (snapshot.loop_state === "running" &&
      !hasSchedulerSession &&
      snapshot.orders.some(isScheduleOnlyOrder));
  const system = systemOrders(snapshot).filter((o) => bootstrapping || !isScheduleOnlyOrder(o));

  // isOrderActive reports an order one of whose stages' feeds is open,
  // counting the bootstrap session a bootstrapping schedule stage stands on.
  function isOrderActive(order: Order, bootstrapSession?: Session): boolean {
    return (
      activeSessionId !== undefined &&
      order.stages.some((s) => stageSessionId(s, bootstrapSession) === activeSessionId)
    );
  }

  return (
    <aside className="sidebar">
      <div className="sidebar-header">
        <div className="logo-mark" />
        <span>POLARIS</span>
        <span className="header-status">
          <ConnectionDot /> {currentStatusLabel}
        </span>
      </div>

      <nav className="sidebar-nav" aria-label="Main navigation">
        <NavLink
          to="/board"
          label="Board"
          active={pathname === "/board"}
          icon={<SquareKanban className="nav-icon" size={16} strokeWidth={1.5} />}
        />
        <NavLink
          to="/dashboard"
          label="Dashboard"
          active={pathname === "/dashboard"}
          icon={<LayoutGrid className="nav-icon" size={16} strokeWidth={1.5} />}
        />
        <NavLink
          to="/feed"
          label="Live Feed"
          active={isFeedRoute}
          icon={<User className="nav-icon" size={16} strokeWidth={1.5} />}
        />
        <NavLink
          to="/topology"
          label="Topology"
          active={pathname === "/topology"}
          icon={<Network className="nav-icon" size={16} strokeWidth={1.5} />}
        />
        <NavLink
          to="/reviews"
          label={`Reviews${reviewCount ? ` (${reviewCount})` : ""}`}
          active={pathname === "/reviews"}
          icon={<BadgeCheck className="nav-icon" size={16} strokeWidth={1.5} />}
        />
      </nav>

      <div className="agent-tree">
        <section aria-labelledby="sidebar-issues">
          <h2 id="sidebar-issues" className="section-label tree-section-label">
            Issues <span className="section-count">{issueCount}</span>
          </h2>
          {groups.length === 0 && (
            <div className="orders-empty">
              No issues yet. Issues appear here once the scheduler reads your backlog.
            </div>
          )}
          {groups.map(({ column, cards }) => (
            <section
              key={column}
              className={`tree-group tree-group-${column}`}
              aria-label={BOARD_COLUMN_LABEL[column]}
            >
              <h3 className="tree-group-head">
                <span className="tree-group-dot" aria-hidden="true" />
                {BOARD_COLUMN_LABEL[column]}
                <span className="tree-group-count">{cards.length}</span>
              </h3>
              <ul className="tree-group-list">
                {cards.map((card) => {
                  const order = card.type === "order" ? card.order : undefined;
                  return (
                    <IssueRow
                      key={card.key}
                      card={card}
                      open={order !== undefined && expandedOrders.has(order.id)}
                      active={
                        activeIssueKey === issueKey(card) ||
                        (order !== undefined && isOrderActive(order))
                      }
                      activeSessionId={activeSessionId}
                      onToggle={() => order && toggleOrder(order.id)}
                    />
                  );
                })}
              </ul>
            </section>
          ))}
        </section>

        <section aria-labelledby="sidebar-system">
          <h2 id="sidebar-system" className="section-label tree-section-label">
            System <span className="section-count">{system.length}</span>
          </h2>
          <button
            type="button"
            className={`agent-item manager ${isSchedulerActive ? "active" : ""}`}
            onClick={() => navigate({ to: "/feed" })}
          >
            <div className="agent-avatar">S</div>
            <div className="agent-info">
              <span className="agent-name">Scheduler</span>
              <span className="agent-meta-line">
                {schedulerRunning ? "MONITORING THE SITUATION" : "IDLE"}
              </span>
            </div>
            <div className={`status-dot ${wsStatus === "connected" ? "active" : "idle"}`} />
          </button>
          <ul className="tree-group-list">
            {system.map((order) => {
              const isExpanded = expandedOrders.has(order.id);
              const live = hasLiveStage(order);
              const isBootstrapOrder =
                bootstrapping &&
                order.id.toLowerCase().trim() === "schedule" &&
                isScheduleOnlyOrder(order);
              const label = isBootstrapOrder
                ? "Bootstrapping schedule skill"
                : order.title || order.id;
              const bootstrapSession = isBootstrapOrder ? bootstrapScheduleSession : undefined;
              return (
                <li key={order.id}>
                  <button
                    type="button"
                    className={`tree-order ${isOrderActive(order, bootstrapSession) ? "active" : ""} ${live ? "has-active-stage" : ""}`}
                    onClick={() => toggleOrder(order.id)}
                    aria-expanded={isExpanded}
                  >
                    <ChevronRight
                      className={`tree-chevron ${isExpanded ? "open" : ""}`}
                      size={14}
                    />
                    <OverflowTooltip className="tree-label" text={label} />
                    {live && <div className="status-dot active" />}
                  </button>
                  <StageList
                    order={order}
                    open={isExpanded}
                    activeSessionId={activeSessionId}
                    bootstrapSession={bootstrapSession}
                  />
                </li>
              );
            })}
          </ul>
        </section>
      </div>

      <ProjectLinks trackerUrl={snapshot.links.tracker_url} repoUrl={snapshot.links.repo_url} />

      <div className="sidebar-footer">
        <span className="footer-label">Session Cost</span>
        <span className="footer-value">{formatCost(snapshot.total_cost_usd)}</span>
      </div>
    </aside>
  );
}
