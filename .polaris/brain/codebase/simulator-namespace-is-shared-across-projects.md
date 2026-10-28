Back to [[index]]

# The Simulator Namespace Is Shared Across Projects

Every Polaris project on one Mac sees the same simulators. Clone names carry a short hash of the project root, `polaris-<projhash>-<order>-<holder>`, and anything that deletes simulators by name (the startup sweep, a clone's leftover delete) matches only `polaris-<projhash>-`. Matching on order IDs alone is not enough: order IDs repeat across projects (`42`) and one can be a `-`-prefix of another (`ALE` and `ALE-12`), so a sweep keyed on orders deleted another project's held clones (plan 121 phase 5 review). The golden simulator and the user's own devices (`Golden`, `manual-mihon`) are never touched, and a golden simulator named `polaris-…` is refused in config.

Simulators are leased through `polaris sim acquire|release`; the loop clones and deletes, capped at `[proof.ios] simulators` (default 2). Plan 121 phase 5: [[archive/plans/121-driver-pipeline/phase-05-simulator-lease]]. See also [[codebase/ios-simulator-capacity]].
