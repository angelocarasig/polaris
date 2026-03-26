Back to [[plans/120-delivery-model/overview]]

# Phase 36 — Simulator Capacity Spike (No Product Code)

**Depends on:** nothing. **Lane:** any time before 38.

## Goal
Settle two unverified constraints before building `verify-ios`:
1. How many cloned simulators can each run an AXe flow while recording, at the same time, on this Mac.
2. Whether AXe and `simctl` need a logged-in GUI session.

The answers set the default concurrency for iOS proof stages.

**Known facts:**
- Xcode 27.2 is installed with iOS 27.2 simulators, including one named `Golden`.
- AXe v2.2.0 is at `/opt/homebrew/bin/axe`. Every command needs `--udid`, and `axe record-video` writes H.264 MP4 and stops on SIGINT or SIGTERM.
- `simctl clone <device> <new name>` works.
- From a headless shell **with** a GUI login, `axe screenshot` and `describe-ui` already work.

## Changes
- **A throwaway script in the session scratchpad**, not the repo. For N = 1, 2, 4 and 6:
  1. clone `Golden` N times as `polaris-spike-<i>` and boot them
  2. run a 20-second `axe batch` flow (taps and a type) on each while `axe record-video --fps 15` runs
  3. record wall time, peak RAM (`vm_stat` / `top -l 1`), CPU load and any failures
  4. delete the clones
- **Logged-out test (optional, done by you):** run N = 1 over SSH with the GUI session logged out. If that isn't feasible, record "not tested; assume a GUI login is required".
- **Write the findings** to `<Layout.Brain>/codebase/ios-simulator-capacity.md` (`.polaris/brain/...`, or `brain/...` before phase 15): measured numbers, exact commands, and the recommended `max_concurrency` for iOS proof.

## Data structures
None.

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:** none.
- **Runtime:** the brain note contains measured numbers, not estimates. `xcrun simctl list devices | grep polaris-spike` is empty afterwards.
