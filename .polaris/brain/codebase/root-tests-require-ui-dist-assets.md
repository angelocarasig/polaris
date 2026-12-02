# Root Tests Require UI Dist Assets

- Root package tests (`go test ./` or `go test ./...`) compile `embed.go`, which includes `all:ui/dist/client`. `internal/cli` tests do not embed and run without the UI.
- In worktrees without built UI assets, Go test fails with: `pattern all:ui/dist/client: no matching files found`.
- Use `pnpm build` (which builds UI then Go) or `pnpm --filter polaris-ui build` before running `go test ./...`.
- Backend-only verification can still run with targeted packages (`go test ./loop ./server`) without building UI assets first.
- The `startup` integration test runs `pnpm --filter polaris-ui build` before `go build` to ensure the embed directory exists.
- Release builds via GoReleaser also need `ui/dist/client` present; CI release workflows must run `pnpm --filter polaris-ui build` before `goreleaser release`.
