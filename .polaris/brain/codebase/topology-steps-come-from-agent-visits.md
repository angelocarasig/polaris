Back to [[index]]

# Topology Steps Come From Agent Visits

The topology (`ui/src/lib/topology.ts`, `ui/src/components/Topology.tsx`) draws each order as a lane through the drive pipeline's seven steps. Nothing in the state records which step a driver is at; the UI reads it off the order's agents.

- **Role to step:** gatherer Gather; reviewer with `review-design` Design, any other reviewer Review; teacher and student Build; auditor Review; pilot, tester, profiler Verify; scribe Docs; chronicler Reflect. A new role needs a line in `agentStep`.
- **Visits, not attempts.** An agent's attempts include sessions resumed after ending without a report and retries after a crash; counting those would draw false rework whenever a student's resume starts after a review began. `AgentView.visits` (from `state.AgentNode.Visits`) lists only the first session and each reopen, plus the request of a queued agent, and is what the path is built from.
- **Rework** is a visit to an earlier step than the one before it, after collapsing consecutive visits to one step. `state.NextAttemptKind` is the one classifier of first/resume/reopen/retry; the timeline uses it too.
- Resolve, land and other non-drive stages are not steps: they show as chips beside the line. The driver's dot comes from the latest drive stage while it is live, else from `order.driver`, which is only set once the driver ran `order ready`.
