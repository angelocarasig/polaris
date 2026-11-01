Back to [[plans/125-issue-refiner/overview]]

# Phase 2 — Draft schema, parser and renderer

## Goal

Define what the refiner returns and how it becomes a Linear description. This also fixes the "Open questions" markdown format that phase 9 parses back, so both directions live in one package.

## Changes

- New package `internal/issuedraft/`:
  - the `Draft` type
  - a strict parser (`DisallowUnknownFields`, then semantic checks)
  - `Render(Draft) → (title, description)`
  - `ParseOpenQuestions(description) → []string`
- `internal/schemadoc/specs.go`:
  - add an `issue-draft` target, which gives `polaris schema issue-draft` for free
  - add the prompt JSON used in phase 5

## Data structures

- `Draft`:
  - kind: refactor, feature, bug or chore
  - size: S, M, L or XL
  - title and labels
  - one text field per template section
  - acceptance criteria and open questions as string lists
  - an optional suggested split: a title and scope for each sub-issue
  - the original request, kept verbatim
- The original is filled in by Polaris, not the model, so it can't drift.

## Rules

- `Render` produces the section order from the overview.
- Open questions render as a plain bullet list under a fixed heading.
- The original request goes inside a collapsed `<details>` block.
- `ParseOpenQuestions` reads only that heading's bullets, so `ParseOpenQuestions(Render(d))` returns exactly `d`'s questions.
- Rendered output must fit `tracker.NormalizeCreate` limits (description 10k, title 256). If it doesn't, the parser rejects the draft with a clear error. It doesn't truncate silently.

## Routing

`claude` / `claude-opus-5-5` (Architecture / judgment): this format is a contract between two halves of the plan.

## Verification

**Static:** `pnpm check`.

**Runtime:**
- Table tests:
  - render-then-parse returns the same questions
  - unknown fields are rejected
  - kind and size outside their allowed values are rejected
  - an L draft with no split is rejected
  - an oversized description is rejected
  - a description written by hand without the heading gives no questions
- `polaris schema issue-draft` prints the schema.
