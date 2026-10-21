import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Sidebar } from "./Sidebar";
import {
  buildALE9Order,
  buildSnapshot,
  buildOrder,
  buildStage,
  buildSession,
  buildDelivery,
} from "../test-utils";
import type { Snapshot, ChannelId, StageStatus } from "~/client";

const mockSetActiveChannel = vi.fn();
const mockNavigate = vi.fn();
let mockActiveChannel: ChannelId = { type: "scheduler" };
let mockSnapshot: Snapshot = buildSnapshot();
let mockPathname = "/";

vi.mock("~/client", async () => {
  const actual = await vi.importActual("~/client");
  return {
    ...(actual as object),
    useSuspenseSnapshot: () => ({ data: mockSnapshot }),
    useWSStatus: () => "connected" as const,
    useActiveChannel: () => ({
      activeChannel: mockActiveChannel,
      setActiveChannel: mockSetActiveChannel,
    }),
  };
});

// The router's Link, reduced to the href it would build.
vi.mock("@tanstack/react-router", () => ({
  useLocation: () => ({ pathname: mockPathname }),
  useNavigate: () => mockNavigate,
  Link: ({
    to,
    params,
    search,
    children,
    className,
    "aria-current": ariaCurrent,
  }: {
    to: string;
    params?: Record<string, string>;
    search?: Record<string, string>;
    children: React.ReactNode;
    className?: string;
    "aria-current"?: "page";
  }) => {
    let href = to;
    for (const [name, value] of Object.entries(params ?? {})) {
      href = href.replace(`$${name}`, value);
    }
    if (search) {
      href += `?${new URLSearchParams(search).toString()}`;
    }
    return (
      <a href={href} className={className} aria-current={ariaCurrent}>
        {children}
      </a>
    );
  },
}));

beforeEach(() => {
  mockActiveChannel = { type: "scheduler" };
  mockSnapshot = buildSnapshot();
  mockPathname = "/";
  mockSetActiveChannel.mockClear();
  mockNavigate.mockClear();
});

const NOW = "2026-11-29T09:00:00Z";

function issueSnapshot(): Snapshot {
  return buildSnapshot({
    updated_at: NOW,
    backlog: [{ key: "ENG-10", title: "Add dark mode", state: "todo" }],
    orders: [
      buildOrder({
        id: "ENG-8",
        status: "in_review",
        stages: [buildStage({ task_key: "execute", status: "completed", session_id: "s-8" })],
        delivery: buildDelivery({
          issue: { key: "ENG-8", title: "Fix logout", state: "in_review" },
        }),
      }),
      buildOrder({
        id: "ENG-7",
        status: "active",
        stages: [
          buildStage({ task_key: "execute", status: "completed", session_id: "s-exec" }),
          buildStage({ task_key: "verify-ios", status: "running", session_id: "s-verify" }),
          buildStage({ task_key: "docs", status: "pending" }),
        ],
        delivery: buildDelivery({
          issue: { key: "ENG-7", title: "Add login", state: "in_progress" },
        }),
      }),
      buildOrder({
        id: "ENG-5",
        status: "completed",
        completed_at: "2026-11-29T04:00:00Z",
        stages: [buildStage({ task_key: "land", status: "completed" })],
        delivery: buildDelivery({ issue: { key: "ENG-5", title: "Ship it", state: "done" } }),
      }),
      buildOrder({
        id: "ENG-4",
        status: "cancelled",
        stages: [buildStage({ task_key: "execute", status: "cancelled" })],
        delivery: buildDelivery({ issue: { key: "ENG-4", title: "Dropped", state: "cancelled" } }),
      }),
      buildOrder({
        id: "meditate-1",
        title: "Meditate on the brain",
        status: "active",
        stages: [buildStage({ task_key: "meditate", status: "running", session_id: "s-med" })],
      }),
    ],
  });
}

function group(name: string) {
  return within(screen.getByRole("region", { name }));
}

describe("Sidebar", () => {
  it("renders nav links", () => {
    render(<Sidebar />);
    expect(screen.getByText("Dashboard")).toBeInTheDocument();
    expect(screen.getByText("Live Feed")).toBeInTheDocument();
    expect(screen.getByText("Topology")).toBeInTheDocument();
  });

  it("labels the footer cost as the total of every session", () => {
    mockSnapshot = buildSnapshot({ total_cost_usd: 6.59 });
    render(<Sidebar />);
    expect(screen.getByText("Total Cost")).toBeInTheDocument();
    expect(screen.getByText("$6.59")).toBeInTheDocument();
    expect(screen.queryByText("Session Cost")).not.toBeInTheDocument();
  });

  it("renders scheduler channel item", () => {
    render(<Sidebar />);
    expect(screen.getByText("Scheduler")).toBeInTheDocument();
  });

  it("groups issues by board column, in board order", () => {
    mockSnapshot = issueSnapshot();
    render(<Sidebar />);

    const issues = within(screen.getByRole("region", { name: /^Issues/ }));
    const headings = issues.getAllByRole("heading", { level: 3 }).map((h) => h.textContent);
    expect(headings).toEqual(["Todo1", "In Progress1", "In Review1", "Done1"]);
    expect(group("Todo").getByText("Add dark mode")).toBeInTheDocument();
    expect(group("In Progress").getByText("Add login")).toBeInTheDocument();
    expect(group("In Review").getByText("Fix logout")).toBeInTheDocument();
    expect(group("Done").getByText("Ship it")).toBeInTheDocument();
    // A cancelled order is off the board, so off the sidebar too.
    expect(screen.queryByText("Dropped")).not.toBeInTheDocument();
  });

  it("links each issue to its page", () => {
    mockSnapshot = issueSnapshot();
    render(<Sidebar />);

    expect(screen.getByRole("link", { name: /ENG-7\s*Add login/ })).toHaveAttribute(
      "href",
      "/issues/ENG-7",
    );
    expect(screen.getByRole("link", { name: /ENG-10\s*Add dark mode/ })).toHaveAttribute(
      "href",
      "/issues/ENG-10",
    );
    // A backlog issue has no order, so no stages to show.
    expect(group("Todo").queryByRole("button")).not.toBeInTheDocument();
  });

  it("expands an issue to its stages, linking each to its agent's feed", async () => {
    mockSnapshot = issueSnapshot();
    render(<Sidebar />);
    const user = userEvent.setup();

    const inProgress = group("In Progress");
    // An issue with a live stage starts expanded; one without starts shut.
    const toggle = inProgress.getByRole("button", { name: "Hide stages of ENG-7" });
    expect(toggle).toHaveAttribute("aria-expanded", "true");
    expect(
      group("In Review").getByRole("button", { name: "Show stages of ENG-8" }),
    ).toHaveAttribute("aria-expanded", "false");
    expect(inProgress.getByRole("link", { name: "execute 1" })).toHaveAttribute(
      "href",
      "/actor/s-exec",
    );
    expect(inProgress.getByRole("link", { name: "verify-ios 2" })).toHaveAttribute(
      "href",
      "/actor/s-verify",
    );
    // A stage that has not run has no feed to open.
    expect(inProgress.queryByRole("link", { name: "docs 3" })).not.toBeInTheDocument();
    expect(inProgress.getByText("docs 3")).toBeInTheDocument();

    await user.click(toggle);
    expect(inProgress.getByRole("button", { name: "Show stages of ENG-7" })).toHaveAttribute(
      "aria-expanded",
      "false",
    );
    expect(inProgress.getByText("execute 1").closest(".tree-stages")).toHaveAttribute("inert");
  });

  it("folds a stage a later stage re-ran into the one that re-ran it", () => {
    mockSnapshot = buildSnapshot({ updated_at: NOW, orders: [buildALE9Order()] });
    render(<Sidebar />);
    const review = group("In Review");
    // One verify-ios row, numbered by the rows shown, linking to the run
    // that finished.
    expect(review.getAllByText(/^verify-ios/)).toHaveLength(1);
    expect(review.getByRole("link", { name: "verify-ios 2" })).toHaveAttribute(
      "href",
      "/actor/ale-9-63474b4a-20261130-070758-5e98f5",
    );
    expect(review.getByRole("link", { name: "test-proof 3" })).toBeInTheDocument();
  });

  it("offers Review under an issue in review", async () => {
    mockSnapshot = issueSnapshot();
    render(<Sidebar />);
    const user = userEvent.setup();

    await user.click(screen.getByRole("button", { name: "Show stages of ENG-8" }));
    expect(group("In Review").getByRole("link", { name: "Review" })).toHaveAttribute(
      "href",
      "/reviews?order=ENG-8",
    );
    expect(group("In Progress").queryByRole("link", { name: "Review" })).not.toBeInTheDocument();
  });

  it("puts orders with no issue under System", () => {
    mockSnapshot = issueSnapshot();
    render(<Sidebar />);

    const system = within(screen.getByRole("region", { name: /^System/ }));
    expect(system.getByText("Scheduler")).toBeInTheDocument();
    expect(system.getByText("Meditate on the brain")).toBeInTheDocument();
    expect(system.getByRole("link", { name: "meditate 1" })).toHaveAttribute(
      "href",
      "/actor/s-med",
    );
    const issues = within(screen.getByRole("region", { name: /^Issues/ }));
    expect(issues.queryByText("Meditate on the brain")).not.toBeInTheDocument();
  });

  it("highlights the issue whose page is open", () => {
    mockSnapshot = issueSnapshot();
    mockPathname = "/issues/ENG-5";
    render(<Sidebar />);

    const link = screen.getByRole("link", { name: /ENG-5\s*Ship it/ });
    expect(link).toHaveAttribute("aria-current", "page");
    expect(link.parentElement?.className).toContain("active");
  });

  it("highlights the issue whose agent's feed is open", () => {
    mockSnapshot = issueSnapshot();
    mockPathname = "/actor/s-exec";
    mockActiveChannel = { type: "agent", sessionId: "s-exec" };
    render(<Sidebar />);

    expect(
      screen.getByRole("link", { name: /ENG-7\s*Add login/ }).parentElement?.className,
    ).toContain("active");
    expect(group("In Progress").getByRole("link", { name: "execute 1" })).toHaveAttribute(
      "aria-current",
      "page",
    );
  });

  it("shows an empty state with no issues", () => {
    render(<Sidebar />);
    expect(screen.getByText(/No issues yet/)).toBeInTheDocument();
  });

  it("renders repeated stage signatures as distinct indexed labels", async () => {
    mockSnapshot = buildSnapshot({
      orders: [
        buildOrder({
          id: "order-dup",
          title: "Duplicate signature order",
          status: "active",
          stages: [
            buildStage({ status: "completed", task_key: "execute" }),
            buildStage({ status: "completed", task_key: "execute" }),
            buildStage({ status: "pending", task_key: "execute" }),
            buildStage({ status: "pending", task_key: "execute" }),
          ],
        }),
      ],
    });
    render(<Sidebar />);
    const user = userEvent.setup();
    await user.click(screen.getByText("Duplicate signature order"));
    expect(screen.getByText("execute 1")).toBeInTheDocument();
    expect(screen.getByText("execute 2")).toBeInTheDocument();
    expect(screen.getByText("execute 3")).toBeInTheDocument();
    expect(screen.getByText("execute 4")).toBeInTheDocument();
  });

  it("shows schedule bootstrap order in sidebar during bootstrap session", () => {
    mockSnapshot = buildSnapshot({
      sessions: [
        buildSession({
          id: "bootstrap-schedule-123",
          task_key: "schedule",
          status: "running",
        }),
      ],
      orders: [
        buildOrder({
          id: "schedule",
          title: "scheduling tasks based on your backlog",
          status: "active",
          stages: [buildStage({ status: "pending", task_key: "schedule" })],
        }),
      ],
    });

    render(<Sidebar />);
    expect(screen.getByText("Bootstrapping schedule skill")).toBeInTheDocument();
  });

  it("shows schedule bootstrap order in sidebar while bootstrap is pending", () => {
    mockSnapshot = buildSnapshot({
      loop_state: "running",
      sessions: [],
      orders: [
        buildOrder({
          id: "schedule",
          title: "scheduling tasks based on your backlog",
          status: "active",
          stages: [buildStage({ status: "pending", task_key: "schedule" })],
        }),
      ],
    });

    render(<Sidebar />);
    expect(screen.getByText("Bootstrapping schedule skill")).toBeInTheDocument();
  });

  it("hides schedule-only orders once the schedule skill has run", () => {
    mockSnapshot = buildSnapshot({
      sessions: [buildSession({ id: "sched-1", task_key: "schedule", status: "completed" })],
      orders: [
        buildOrder({
          id: "schedule",
          title: "scheduling tasks based on your backlog",
          status: "active",
          stages: [buildStage({ status: "pending", task_key: "schedule" })],
        }),
      ],
    });

    render(<Sidebar />);
    expect(screen.queryByText("scheduling tasks based on your backlog")).not.toBeInTheDocument();
  });

  it("navigates to the scheduler feed when Scheduler clicked", async () => {
    mockActiveChannel = { type: "agent", sessionId: "s1" };
    render(<Sidebar />);
    const user = userEvent.setup();
    await user.click(screen.getByText("Scheduler"));
    expect(mockNavigate).toHaveBeenCalledWith({ to: "/feed" });
  });

  it("links a system stage to its agent's feed", async () => {
    mockSnapshot = buildSnapshot({
      orders: [
        buildOrder({
          id: "order-1",
          title: "Test order",
          status: "active",
          stages: [buildStage({ status: "completed", task_key: "execute", session_id: "s1" })],
        }),
      ],
    });
    render(<Sidebar />);
    const user = userEvent.setup();
    await user.click(screen.getByText("Test order"));
    expect(screen.getByRole("link", { name: "execute 1" })).toHaveAttribute("href", "/actor/s1");
  });

  it("links the bootstrap schedule stage to the bootstrap session", async () => {
    mockSnapshot = buildSnapshot({
      sessions: [
        buildSession({
          id: "bootstrap-schedule-123",
          task_key: "schedule",
          status: "running",
        }),
      ],
      orders: [
        buildOrder({
          id: "schedule",
          title: "scheduling tasks based on your backlog",
          status: "active",
          stages: [buildStage({ status: "pending", task_key: "schedule" })],
        }),
      ],
    });

    render(<Sidebar />);
    const user = userEvent.setup();
    await user.click(screen.getByText("Bootstrapping schedule skill"));
    expect(screen.getByRole("link", { name: "schedule 1" })).toHaveAttribute(
      "href",
      "/actor/bootstrap-schedule-123",
    );
  });

  it("highlights the bootstrap order while its session's feed is open", () => {
    mockActiveChannel = { type: "agent", sessionId: "bootstrap-schedule-123" };
    mockPathname = "/actor/bootstrap-schedule-123";
    mockSnapshot = buildSnapshot({
      sessions: [
        buildSession({
          id: "bootstrap-schedule-123",
          task_key: "schedule",
          status: "running",
        }),
      ],
      orders: [
        buildOrder({
          id: "schedule",
          title: "scheduling tasks based on your backlog",
          status: "active",
          stages: [buildStage({ status: "pending", task_key: "schedule" })],
        }),
      ],
    });

    render(<Sidebar />);
    expect(screen.getByText("Bootstrapping schedule skill").closest("button")?.className).toContain(
      "active",
    );
  });

  it("shows a stage with a status it does not know as pending", async () => {
    // The snapshot is outside data; a status newer than the UI must not crash it.
    const unknown: StageStatus = JSON.parse('"paused"');
    mockSnapshot = buildSnapshot({
      orders: [
        buildOrder({
          id: "order-new",
          title: "Order from a newer loop",
          stages: [buildStage({ status: unknown, task_key: "execute" })],
        }),
      ],
    });
    render(<Sidebar />);
    const user = userEvent.setup();
    await user.click(screen.getByText("Order from a newer loop"));
    expect(screen.getByText("execute 1").closest(".tree-stage")?.className).toContain(
      "stage-pending",
    );
  });

  it("links to the Linear board and GitHub repository in new tabs", () => {
    mockSnapshot = buildSnapshot({
      links: {
        tracker_url: "https://linear.app/acme/team/ENG",
        repo_url: "https://github.com/acme/app",
      },
    });
    render(<Sidebar />);
    const nav = screen.getByRole("navigation", { name: "Project links" });
    const linear = within(nav).getByRole("link", { name: /Open the Linear board/ });
    expect(linear).toHaveAttribute("href", "https://linear.app/acme/team/ENG");
    expect(linear).toHaveTextContent("Linear");
    const github = within(nav).getByRole("link", { name: /Open the GitHub repository/ });
    expect(github).toHaveAttribute("href", "https://github.com/acme/app");
    expect(github).toHaveTextContent("GitHub");
    for (const link of [linear, github]) {
      expect(link).toHaveAttribute("target", "_blank");
      expect(link).toHaveAttribute("rel", "noopener noreferrer");
    }
  });

  it("hides a project link whose address is empty", () => {
    mockSnapshot = buildSnapshot({
      links: { tracker_url: "", repo_url: "https://github.com/acme/app" },
    });
    render(<Sidebar />);
    expect(screen.queryByRole("link", { name: /Linear/ })).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: /GitHub/ })).toBeInTheDocument();
  });

  it("shows no project links without addresses", () => {
    render(<Sidebar />);
    expect(screen.queryByRole("navigation", { name: "Project links" })).not.toBeInTheDocument();
  });

  it("displays total cost in footer", () => {
    mockSnapshot = buildSnapshot({ total_cost_usd: 3.45 });
    render(<Sidebar />);
    expect(screen.getByText("$3.45")).toBeInTheDocument();
  });

  it("highlights active nav link", () => {
    mockPathname = "/feed";
    render(<Sidebar />);
    const liveFeed = screen.getByText("Live Feed");
    const link = liveFeed.closest("a");
    expect(link?.className).toContain("active");
  });

  it("links the board first and highlights it on /board", () => {
    mockPathname = "/board";
    render(<Sidebar />);
    const links = screen.getAllByRole("link");
    expect(links[0]).toHaveTextContent("Board");
    expect(links[0]).toHaveAttribute("href", "/board");
    expect(links[0]?.className).toContain("active");
    expect(screen.getByText("Live Feed").closest("a")?.className).not.toContain("active");
  });

  it("highlights the scheduler only on its feed", () => {
    mockPathname = "/board";
    const view = render(<Sidebar />);
    expect(screen.getByText("Scheduler").closest("button")?.className).not.toContain("active");

    mockPathname = "/feed";
    view.rerender(<Sidebar />);
    expect(screen.getByText("Scheduler").closest("button")?.className).toContain("active");
  });

  it("navigates to the scheduler feed when Scheduler clicked from the board", async () => {
    mockPathname = "/board";
    render(<Sidebar />);
    const user = userEvent.setup();
    await user.click(screen.getByText("Scheduler"));
    expect(mockNavigate).toHaveBeenCalledWith({ to: "/feed" });
  });

  it("renders logo mark", () => {
    const { container } = render(<Sidebar />);
    expect(container.querySelector(".logo-mark")).toBeTruthy();
  });

  it("renders agent avatar for scheduler", () => {
    const { container } = render(<Sidebar />);
    const avatar = container.querySelector(".agent-avatar");
    expect(avatar).toBeTruthy();
    expect(avatar?.textContent).toBe("S");
  });
});
