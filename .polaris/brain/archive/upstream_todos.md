# Upstream Todos (archived, not done)

Open items from the upstream noodle roadmap, archived by plan 120 phase 1. Their plans live in `archive/plans/`.

## Remote Dispatchers

69. [ ] Cursor dispatcher — implement CursorBackend (real HTTP client replacing stub), PollingDispatcher + pollingSession (deferred from plan 27 phase 4), webhook receiver endpoint on Polaris's HTTP server for status change notifications, factory wiring in loop/defaults.go. Flow: push worktree branch → launch Cursor Cloud Agent via API → agent pushes to target branch (no PR) → detect completion via webhook or polling → pull target branch back to worktree. [[archive/plans/69-cursor-dispatcher/overview]]

## UI

100. [ ] Add a UI setting to change the run mode (auto/supervised/manual) at runtime. #needs_plan
110. [ ] Chat input enhancements — drag-to-add images, copy/paste images, and `@` autocomplete for files (and possibly actors). #needs_plan
86. [ ] Integrate diffs.com diff-rendering component into the web UI — add a bundled JS diff component (from https://diffs.com/) that renders code changes as inline diffs. Show diffs in two places: (1) inline in the session activity feed alongside each code-change event, collapsed by default with a click-to-expand interaction (avoid noise in the feed), and (2) in a dedicated diff tab/panel that collects all code changes from a session (expanded by default). Ship-ready: fully integrated, styled, and tested. [[archive/plans/86-diffs-integration/overview]]
111. [ ] Allow viewing backlog items in the UI. #needs_plan
118. [ ] Unify Polaris's launch surface so operators can start both interactive sessions and structured work from one place with explicit provider/model/runtime selection, instead of scattering spawn controls across scheduler-only UI affordances. #needs_plan

## Backend

84. [ ] Sub-agent tracking — parse Claude/Codex sub-agent lifecycle into canonical events, build agent tree in snapshots, stream activity to UI, and enable user steering. [[archive/plans/84-subagent-tracking/overview]] — define canonical backend failure classes (hard invariant, recoverable backend, scheduler/cook agent mistake, agent-start unrecoverable vs retryable), map loop/start/dispatcher boundaries, and surface typed recoverability metadata for operators. [[archive/plans/83-error-recoverability-taxonomy/overview]]
85. [ ] Add `.polaris.toml` fsnotify live reload in the running loop with safe apply semantics (debounce, parse/validation gate, partial-apply vs restart-required classification, and observability for rejected reloads). #needs_plan
88. [ ] Sub-agent tracking v2 — add out-of-band ingestion (Codex child sessions + Claude team inbox), harden canonical identity reconciliation, lifecycle-safe bounded pollers, robust `steer-agent` control behavior, and expanded hardening tests. [[archive/plans/88-subagent-tracking-v2/overview]]
115. [ ] Make canonical state + projection the authoritative execution path — route dispatch planning, completion handling, merge advancement, and UI snapshots through `internal/{ingest,reducer,dispatch,projection,snapshot}`; then delete duplicated lifecycle logic that still lives in `loop/`. #needs_plan [[archive/plans/115-canonical-state-convergence/overview]] (phase 7 folded into plan 120, phases 16–19)
116. [ ] Replace filesystem-watch-driven snapshot rebroadcasting with a typed projection/delta stream from the canonical backend so the UI consumes domain state changes rather than raw `.polaris/` file churn. #needs_plan
117. [ ] Introduce a typed operator control plane for HTTP/WebSocket actions (launch, steer, review, mode changes, runtime selection) so server and UI stop depending on generic stringly control payloads. #needs_plan

## Extensibility

96. [ ] Custom dispatcher/runtime plugins — allow users to write their own dispatcher or runtime plugin so they can add a custom VM by implementing Polaris's interface. [[archive/plans/96-101-runtime-plugins/overview]]
101. [ ] Split out Sprites runtime into its own runtime plugin (`polaris-runtime-sprites`). Sprites should not be a built-in default, it should be an installable plugin that uses the custom runtime interface (#96). [[archive/plans/96-101-runtime-plugins/overview]]

## Brainmaxxing

119. [ ] Brainmaxxing autoresearch improvements — curator gate for meditate, structured findings in reflect, new optimize skill for GEPA-inspired skill hill-climbing. [[archive/plans/119-brainmaxxing-autoresearch/overview]]

## Features

90. [ ] Interactive agent sessions — spawn a human-in-the-loop agent session outside the order system for collaborative work (planning, exploration, design decisions) where full automation is wrong. Separate from orders: no order ID, no stage pipeline, no quality/reflect lifecycle. Backend: new control action (not `enqueue`) that spawns a provider session with user-chosen provider/model, streams canonical events, and accepts user messages mid-flight via the existing steering mechanism. Runs on primary checkout by default, opt-in worktree for code-change tasks. UI: web chat panel in Polaris UI — real-time streamed agent output with a user input field for back-and-forth conversation. Launcher placement (replace scheduler feed input vs. new top-level action vs. separate panel) is undecided — design should emerge during planning. Long-term: unify the spawn surface so both structured orders and interactive sessions launch from the same place. [[archive/plans/90-interactive-sessions/overview]]
