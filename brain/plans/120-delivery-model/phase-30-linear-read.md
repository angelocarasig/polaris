Back to [[plans/120-delivery-model/overview]]

# Phase 30 — Linear Tracker: Read

**Depends on:** 29. **Lane:** E1.

## Goal
List and fetch opted-in Linear issues and map them to `Issue`. These facts come from Linear's schema (`linear/linear` `packages/sdk/src/schema.graphql`) and its developer docs.

## Changes
- **New `tracker/linear/client.go`** (`Client{BaseURL, HTTP, APIKey}`):
  - `POST https://api.linear.app/graphql`
  - header `Authorization: <key>`, with **no** "Bearer" prefix for personal keys
- **Listing issues:**

  ```graphql
  issues(first: 50, after: $cursor,
         filter: { team: { key: { eq: $team } },
                   labels: { some: { name: { eqIgnoreCase: $label } } },
                   state: { name: { in: $eligible } } })
  ```

  - Fields: `id identifier title description url priority state{id name type} labels{nodes{name}} inverseRelations{nodes{type issue{identifier state{type}}}}`.
  - Page through using `pageInfo{hasNextPage endCursor}`.
  - **Blockers:** `BlockedBy` is the `inverseRelations` with `type == "blocks"`, taken from `.issue.identifier`, where the blocker's `state.type` is neither `completed` nor `canceled`. (`relations` lists the issues this one blocks.)
  - **Fetch by keys:** the same fields with `filter: { id: { in: $ids } }`, or `identifier`.
- **State mapping**, by name first, then by `state.type`:

  | Linear | Normalized |
  |---|---|
  | Todo | todo |
  | In Progress | in_progress |
  | In Review | in_review |
  | Merging | merging |
  | Rework | rework |
  | Done | done |
  | Canceled / Cancelled / Duplicate | cancelled |

  - **Fallback by type:** `unstarted` → todo, `started` → in_progress, `completed` → done, `canceled` → cancelled, `backlog` and `triage` → other.
  - `blocked` never comes from a workflow state; it comes from `BlockedBy`.
  - Eligible states default to `["Todo"]`.
- **At startup:** query `workflowStates(filter: { team: { key: { eq: $team } } })`. If `Merging` or `Rework` has no match, emit a warning: "approval needs custom Linear states Merging and Rework".
- **Errors:**
  - a `RATELIMITED` error code or HTTP 429 becomes `ErrRateLimited{RetryAt}`, taken from `Retry-After` (seconds) or `X-RateLimit-Requests-Reset` (epoch ms)
  - a 5xx or network error backs off exponentially from 30s, capped at 5m
  - a 401 or `AUTHENTICATION_ERROR` becomes `ErrUnauthorized` with "create a personal API key at linear.app/settings/api and set LINEAR_API_KEY"
  - the budget is 2,500 requests per hour per key
- **`config`:** add `[tracker.linear]`:
  - `team` (key, e.g. `ENG`) or `project` (slug ID); setting both is a fatal diagnostic
  - `label`, default `polaris`
  - `eligible_states`, default `["Todo"]`
  - `states`, a name override map
  - `api_key_env`, default `LINEAR_API_KEY`

  Follow `config/parse.go`: defaults in `applyDefaultsFromMetadata`, diagnostic codes in `types_defaults.go:127`, fatal errors in `Validate`. Linear is the active tracker **only** if `team` or `project` is set.
- **The API key** is read with `os.Getenv(api_key_env)` when the client is built in `polaris start` only, so `schema` and `status` still work without it. If it's missing, that's a fatal start error.
- **Fixtures:** recorded GraphQL responses under `tracker/linear/testdata/`, served by `httptest.NewServer` (precedent: `server/server_test.go:279`).

Evaluate `nesszer/linear-cli@linear-api` or `anthropics/claude-tag-plugins@linear-api` as reference only, and read them before relying on either.

## Data structures
GraphQL response types stay inside the package and are converted to `Issue` at the boundary.

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:** client tests covering filtering and pagination, blocker extraction, the state mapping and fallbacks, 429 with `Retry-After`, 401, and the missing-states warning.
- **Runtime:** needs prerequisite P1 (Linear test team plus key, see the overview). A `polaris`-labelled Todo issue appears in `mise.json` within one sync; an unlabelled one doesn't, and neither does a blocked one.
