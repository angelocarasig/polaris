Back to [[plans/120-delivery-model/overview]]

# Phase 2 — Schema Generator RawMessage Fix

**Depends on:** nothing. **Lane:** 2 (2, then 3).

## Goal
Every scheduler prompt contains `orders.json schema (JSON): {}` followed by "Schema generation error: schema metadata missing for orders: orders[].stages[].extra{}[]" (from `loop/schedule.go:381`). Fix the root cause.

**Root cause (verified):** Go 1.27.4 enables the jsonv2 experiment by default. Under it, `reflect.TypeOf(json.RawMessage(nil))` reports `PkgPath() == "encoding/json/jsontext"` and `Name() == "Value"`. So `isRawMessageType` in `internal/schemadoc/render.go:263-266`, which compares package and name strings, returns false. `Extra map[string]json.RawMessage` is then walked as a byte slice.

## Changes
- **`internal/schemadoc/render.go`:** compare against a package-level `reflect.TypeOf(json.RawMessage(nil))` after dereferencing pointers, not against package and name strings. Apply the same approach to `isTimeType`, using `reflect.TypeOf(time.Time{})`.
- **`internal/schemadoc/render_test.go`:** add a regression test asserting that a struct with a `map[string]json.RawMessage` field renders as an opaque JSON value.

## Data structures
None.

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:** all of these pass, and all of them fail as of 2026-11-28:
  - `go test ./internal/schemadoc/`: `TestValidateSpecCoverage`, `TestRenderMarkdownOrders`, `TestRenderPromptJSONOrders`
  - `go test -run TestRunSchemaOrdersOutputsMarkdown .`

  `GOEXPERIMENT=nojsonv2 go test ./internal/schemadoc/` passes too.
- **Runtime:** `go run . schema orders` prints the full schema, with no "schema metadata missing".
