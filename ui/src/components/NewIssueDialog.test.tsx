import { act, fireEvent, render, screen } from "@testing-library/react";
import {
  Outlet,
  RouterProvider,
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
} from "@tanstack/react-router";
import { useSyncExternalStore } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { NewIssueButton, NewIssueProvider } from "./NewIssueDialog";
import { buildSnapshot } from "~/test-utils";
import type { ControlCommand, Snapshot } from "~/client";

const mockMutate = vi.fn();
let mockSnapshot: Snapshot = buildSnapshot();
const listeners = new Set<() => void>();

function setSnapshot(next: Snapshot) {
  mockSnapshot = next;
  for (const listener of listeners) {
    listener();
  }
}

vi.mock("~/client", async () => {
  const actual = await vi.importActual("~/client");
  return {
    ...(actual as Record<string, unknown>),
    useSuspenseSnapshot: () => ({
      data: useSyncExternalStore(
        (listener) => {
          listeners.add(listener);
          return () => listeners.delete(listener);
        },
        () => mockSnapshot,
      ),
    }),
    useSendControl: () => ({ mutate: mockMutate, isPending: false }),
  };
});

const LINEAR = { provider: "linear", label: "polaris" };

async function renderDialogHost(snapshot: Snapshot) {
  mockSnapshot = snapshot;
  const root = createRootRoute({
    component: () => (
      <NewIssueProvider>
        <input aria-label="Elsewhere" />
        <NewIssueButton />
        <Outlet />
      </NewIssueProvider>
    ),
  });
  const home = createRoute({ getParentRoute: () => root, path: "/", component: () => null });
  const issue = createRoute({
    getParentRoute: () => root,
    path: "/issues/$key",
    component: () => <p>issue page</p>,
  });
  const router = createRouter({
    routeTree: root.addChildren([home, issue]),
    history: createMemoryHistory({ initialEntries: ["/"] }),
  });
  render(<RouterProvider router={router} />);
  await act(() => router.load());
  return router;
}

function sentCommand(): ControlCommand & { id: string } {
  expect(mockMutate).toHaveBeenCalledTimes(1);
  return mockMutate.mock.calls[0][0];
}

describe("NewIssueDialog", () => {
  beforeEach(() => {
    mockMutate.mockReset();
    listeners.clear();
  });

  it("opens with c outside text fields and from the board button", async () => {
    await renderDialogHost(buildSnapshot());

    fireEvent.keyDown(screen.getByLabelText("Elsewhere"), { key: "c" });
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    fireEvent.keyDown(document.body, { key: "c", metaKey: true });
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();

    fireEvent.keyDown(document.body, { key: "c" });
    expect(screen.getByRole("dialog", { name: "New issue" })).toBeInTheDocument();
    expect(screen.getByLabelText("Title")).toHaveFocus();

    fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();

    const button = screen.getByRole("button", { name: /New issue/ });
    button.focus();
    fireEvent.click(button);
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(button).toHaveFocus();
  });

  it("refuses an empty title without sending", async () => {
    await renderDialogHost(buildSnapshot());
    fireEvent.click(screen.getByRole("button", { name: /New issue/ }));

    fireEvent.click(screen.getByRole("button", { name: "Create issue" }));

    expect(screen.getByRole("alert")).toHaveTextContent("Give the issue a title");
    expect(screen.getByLabelText("Title")).toHaveAttribute("aria-invalid", "true");
    expect(mockMutate).not.toHaveBeenCalled();
  });

  it("locks the opt-in label and offers priority for Linear only", async () => {
    await renderDialogHost(buildSnapshot({ tracker: LINEAR }));
    fireEvent.click(screen.getByRole("button", { name: /New issue/ }));

    expect(screen.getByText("polaris")).toHaveClass("new-issue-chip-locked");
    expect(screen.queryByRole("button", { name: "Remove label polaris" })).not.toBeInTheDocument();
    expect(screen.getByRole("group", { name: "Priority" })).toBeInTheDocument();
  });

  it("has no locked label or priority for the local tracker", async () => {
    await renderDialogHost(buildSnapshot());
    fireEvent.click(screen.getByRole("button", { name: /New issue/ }));

    expect(document.querySelector(".new-issue-chip-locked")).toBeNull();
    expect(screen.queryByRole("group", { name: "Priority" })).not.toBeInTheDocument();
    const labels = screen.getByLabelText("Labels");
    fireEvent.change(labels, { target: { value: "needs design" } });
    fireEvent.keyDown(labels, { key: "Enter" });
    expect(screen.getByRole("alert")).toHaveTextContent("Local labels use letters, digits");
  });

  it("sends the issue, then shows the created key from the snapshot", async () => {
    const router = await renderDialogHost(buildSnapshot({ tracker: LINEAR }));
    fireEvent.click(screen.getByRole("button", { name: /New issue/ }));

    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "  Add dark mode " } });
    fireEvent.change(screen.getByLabelText("Description"), {
      target: { value: "Follow the **system** setting." },
    });
    const labels = screen.getByLabelText("Labels");
    fireEvent.change(labels, { target: { value: "ui" } });
    fireEvent.keyDown(labels, { key: "Enter" });
    fireEvent.change(labels, { target: { value: "POLARIS" } });
    fireEvent.keyDown(labels, { key: "Enter" });
    expect(screen.getByRole("alert")).toHaveTextContent("already on the issue");
    fireEvent.change(labels, { target: { value: "" } });
    fireEvent.click(screen.getByLabelText("High"));

    fireEvent.keyDown(screen.getByLabelText("Title"), { key: "Enter", metaKey: true });

    const command = sentCommand();
    expect(command).toEqual({
      id: expect.stringMatching(/^issue-[0-9a-f-]{36}$/),
      action: "issue-create",
      title: "Add dark mode",
      description: "Follow the **system** setting.",
      labels: ["ui"],
      priority: 2,
    });
    expect(screen.getByRole("button", { name: "Creating…" })).toBeDisabled();
    expect(screen.getByRole("status")).toHaveTextContent("Filing in Linear…");

    act(() =>
      setSnapshot(
        buildSnapshot({
          tracker: LINEAR,
          issue_creates: [
            { request_id: command.id, status: "pending", error: "linear unavailable" },
          ],
        }),
      ),
    );
    expect(screen.getByRole("status")).toHaveTextContent("Still trying: linear unavailable");

    act(() =>
      setSnapshot(
        buildSnapshot({
          tracker: LINEAR,
          issue_creates: [
            {
              request_id: command.id,
              status: "created",
              key: "ENG-124",
              url: "https://linear.app/acme/issue/ENG-124",
              title: "Add dark mode",
            },
          ],
        }),
      ),
    );
    expect(screen.getByRole("status")).toHaveTextContent(
      "Created ENG-124. It’ll be picked up on the next sync.",
    );
    expect(screen.getByRole("link", { name: "ENG-124" })).toHaveAttribute(
      "href",
      "https://linear.app/acme/issue/ENG-124",
    );
    expect(screen.getByRole("button", { name: "Done" })).toHaveFocus();

    fireEvent.click(screen.getByRole("link", { name: "Open issue page" }));
    await act(() => router.load());
    expect(router.state.location.pathname).toBe("/issues/ENG-124");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("shows the tracker's refusal and lets you try again with a new request", async () => {
    await renderDialogHost(buildSnapshot());
    fireEvent.click(screen.getByRole("button", { name: /New issue/ }));
    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Something" } });
    fireEvent.click(screen.getByRole("button", { name: "Create issue" }));
    const first = sentCommand();

    act(() =>
      setSnapshot(
        buildSnapshot({
          issue_creates: [{ request_id: first.id, status: "failed", error: "local label refused" }],
        }),
      ),
    );
    expect(screen.getByRole("alert")).toHaveTextContent(
      "The tracker refused it. local label refused",
    );
    expect(screen.getByLabelText("Title")).toHaveValue("Something");

    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(mockMutate).toHaveBeenCalledTimes(2);
    expect(mockMutate.mock.calls[1][0].id).not.toBe(first.id);
  });

  it("says so when the send itself fails", async () => {
    mockMutate.mockImplementation((_cmd, opts) =>
      opts.onError(new Error("sendControl: 400 — title is 300 characters")),
    );
    await renderDialogHost(buildSnapshot());
    fireEvent.click(screen.getByRole("button", { name: /New issue/ }));
    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "x" } });
    fireEvent.click(screen.getByRole("button", { name: "Create issue" }));

    expect(screen.getByRole("alert")).toHaveTextContent("Not sent. sendControl: 400");
    expect(screen.getByRole("button", { name: "Create issue" })).toBeEnabled();
  });
});
