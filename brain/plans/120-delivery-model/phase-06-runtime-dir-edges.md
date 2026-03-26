Back to [[plans/120-delivery-model/overview]]

# Phase 6 — Runtime Dir: Edge Callers and the Server Fallback

**Depends on:** 5. **Lane:** A.

## Goal
Finish moving the runtime dir, and remove the dangerous `".polaris"` fallback in the server.

`server/ws_hub.go:198` walks its folder recursively and adds every new subfolder (`:226-229`). Pointed at `.polaris/`, it would watch every worktree's whole file tree.

## Changes
- **`main.go:291`:** the repair dispatcher's runtime dir comes from `paths.New(root).State`.
- **`server/server.go`:** `New(opts Options) (*Server, error)` returns `errors.New("server: RuntimeDir is required")` when it's empty. Delete the fallback at `:60`. Update the callers: `cmd_start.go:157`, `server/server_test.go:34,710`.
- **`startup/firstrun.go:17`:** create `.polaris/state/`. The rest of the scaffold is phase 7.

## Data structures
None.

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:** `go test ./server/... ./startup/... .`, plus a new server test asserting that `New` with an empty `RuntimeDir` returns the error.
- **Runtime:** start the UI server against a temp repo and create a directory tree under `.polaris/worktrees/x`. The number of websocket snapshot broadcasts doesn't change. Count them in the server log or with a test websocket client.
