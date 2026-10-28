Back to [[plans/121-driver-pipeline/overview]]

# Phase 5 — Global Simulator Lease

**Depends on:** 3.

## Goal
All drivers share 2 simulators through Polaris, never by negotiating with each other.

## Changes
- Config `[proof.ios] simulators = 2`.
- **`polaris sim acquire --agent ID [--wait]`:** returns a lease `{lease_id, udid}`, the agent's `polaris-<order>-<agent>` clone of the golden simulator, or queues the request.
- **`polaris sim release LEASE`:** deletes the clone.
- **Leases live in canonical state**, so they survive a restart.
  - Polaris reclaims the lease of an agent that ends.
  - On startup it reclaims leases whose agent is gone, and deletes orphan `polaris-*` clones that hold no lease.
- **Before cloning:** a disk-space check (refuse under 20 GB free, with a clear message) and `xcrun simctl delete unavailable`.
- **Snapshot:** leases and the queue ("ALE-12/pilot waiting, behind ALE-9/pilot").
- **Skill scripts:**
  - verify-ios-derived scripts (now pilot's, phase 11) call `acquire` and `release`.
  - `xcodebuild test` runs with `-parallel-testing-enabled NO`.

## Tests
- Lease reducer: cap, queue order, reclaim on agent end, restart reclaim.
- Disk check with a fake `df`.
