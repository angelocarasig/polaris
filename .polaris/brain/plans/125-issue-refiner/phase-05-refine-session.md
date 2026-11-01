Back to [[plans/125-issue-refiner/overview]]

# Phase 5 — Refine session lifecycle in the loop

## Goal

When a draft is `refining`, run one read-only `refine-issue` session for it. Read the result and emit `refined` or `failed`.

## Changes

- New `loop/refine.go`:
  - `spawnRefine`, modelled on `spawnBootstrapIfNeeded`
  - a `refineInFlight` map keyed by request ID (not an order)
  - session name `refine-<id>`
  - the prompt: the raw input, the absolute output path `<runtimeDir>/refine/<id>.json` and the `issue-draft` schema text
- `loop/cook_completion.go`, a completion handler:
  - parse the file with the phase 2 parser
  - on success, emit `refined`
  - otherwise rename the file to `.bad` and emit `failed` with the parse error
  - a valid file counts as success even if the session exited non-zero, as orders-next already does
- `loop/` cycle: a reconcile step.
  - Any `refining` draft with no live session is re-dispatched.
  - The second miss emits `failed` ([[principles/make-operations-idempotent]]).

## Budgets

- Set `MaxTurns` and a dollar cap on the request. They're zero for every session today.
- The values go in config under routing defaults, not hard-coded.
- Requests use the phase 1 `ReadOnly` mode, with the output path as the only writable path.

## Routing

`claude` / `claude-opus-5-5` (Implementation)

## Verification

**Static:** `pnpm check`.

**Runtime:**
- Loop tests with a fake dispatcher cover:
  - success
  - bad JSON (→ `failed` and a `.bad` file)
  - non-zero exit with a valid file (→ `refined`)
  - restart while refining (→ re-dispatch once, then `failed`)
- Run it for real once against a fixture project and check the session can't write outside `refine/`.
