Back to [[plans/120-delivery-model/overview]]

# Phase 44 — Proof Media Route

**Depends on:** 4, 28. **Lane:** G1b.

## Goal
The local UI can play proof videos with seeking and show screenshots, safely.

## Changes
- **`server/server.go`:** register `GET /api/proof/{order}/{file}` next to the routes at `:92-98`.
  - Known orders come from canonical state, loaded from `s.runtimeDir` with the same reader `handleSnapshot` uses.
  - `{file}` must equal `filepath.Base(file)`.
  - Open it through `os.OpenRoot(Layout.ProofState(order))`. go.mod targets 1.25 and `OpenRoot` exists since 1.24.
  - Serve it with `http.ServeContent`, which handles Range requests, so the video can seek.
  - Allowed extensions: mp4, png, jpg, jpeg, gif, md, json, each with an explicit Content-Type.
  - Set `X-Content-Type-Options: nosniff`.
- **`server/server_test.go`:** use the existing `testServer(t)` helper (`:28`). Cases:
  - `..`, encoded `%2e%2e`, an absolute path, and a symlink pointing out of the folder
  - an unknown order and a bad extension
  - a Range request (expects 206 and the right bytes)

  ServeMux cleans `..` with a 301, so traversal tests assert "not 200 and no file bytes", not a specific status code.

## Data structures
None.

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:** `go test ./server/...`.
- **Runtime:** `curl -sI -H 'Range: bytes=0-99' localhost:<port>/api/proof/<order>/<id>.mp4` returns 206 with `video/mp4`. The video seeks in the browser.
