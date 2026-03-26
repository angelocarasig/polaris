Back to [[plans/120-delivery-model/overview]]

# Phase 42 — Schedule Skill and Model Routing for the Delivery Pipeline

**Depends on:** 29, 37 (and 38–41 for the skills it names). **Lane:** F, last.

## Goal
The scheduler writes orders in the new shape:
- one order per tracker issue, and the order ID is the issue key
- pipeline: `plan` (only if labelled `needs-plan`) → `execute` → `verify-ios` (only with `[proof.ios]`) → `test-proof` → `docs` → `quality` → `reflect`
- `reflect` runs inside the PR, so its brain notes are reviewed with it
- a standalone `meditate` order gets its own branch and PR, through the normal delivery path

Use the `skill-creator` skill.

## Changes
- **`library/skills/schedule/SKILL.md`, `references/examples.md` and `references/model-routing.md`:**
  - new pipeline examples
  - remove `group` and the parallel-group examples (`examples.md:95-109`) and the adapter wording (`:43-47`)
  - never amend `in_review` or `landing` orders
  - skip issues with a non-empty `blocked_by`
  - the order ID must equal the issue `id`
  - infrastructure orders use a slug ID and have no tracker effects
- **`library/skills/quality/SKILL.md`:** review both the diff (`git diff $BASE...HEAD`) and `polaris proof list`, then register `--kind quality` notes.
- **`library/skills/reflect/SKILL.md`:** write brain notes under `.polaris/brain/` in the order branch.
- **New `internal/orderx/skill_examples_test.go`:** pulls every ```json block out of `library/skills/schedule/references/examples.md` and parses each with `orderx.ParseOrdersStrict`. Tests inside `.polaris/` never run, because `go test ./...` skips dot-folders, so the examples must live in `library/`. `polaris schema orders` only prints docs and doesn't validate.

## Data structures
None.

## Routing
Skill creation · `claude` · `claude-opus-5-5`

## Verification
- **Static:** `go test ./internal/orderx/`, with every example parsing.
- **Runtime:** with the local tracker holding three items (one `#needs-plan`, one blocked, one plain), one schedule cycle produces two orders with the right pipelines and skips the blocked one. Check `state.json`.
