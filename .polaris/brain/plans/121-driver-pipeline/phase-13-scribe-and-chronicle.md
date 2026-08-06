Back to [[plans/121-driver-pipeline/overview]]

# Phase 13 — Scribe and Chronicler

**Depends on:** 7.

## `scribe`
The old `docs` skill, renamed. It updates only docs the change made wrong or incomplete, where they already live. It never creates new doc files unless the ticket asks (talk D1). It registers `--kind docs` proof.

## `chronicle` (chronicler)
Adapt pstack's `correct`. Input: the driver's list of corrections, which covers the user's steers, recurring findings and failed rounds. For each one, try in order:
1. architecture or an API change
2. a type
3. **a lint rule whose error message names the root cause and the right alternative** (talk D4): SwiftLint custom rule, `swift-format` setting, an eslint rule or a `[enforce].ratchet` pattern
4. a test
5. prose, only if judgment is truly needed

**Prove each new check fails on a real example** from this ticket's history before keeping it.

The order matters (talk E2): block new occurrences in this PR first. Existing occurrences become **one Linear cleanup issue** in **Backlog**, with the `polaris` label, describing the mechanical fix.

**Retire the project brain:**
- Delivery projects get no `.polaris/brain` writes.
- `reflect` is removed from delivery pipelines.
- The preamble stops telling agents to read or write the brain in delivery projects.
- Polaris's own repo keeps its brain.

## Tests
- Skills contract tests.
- The tracker-create path for cleanup issues lands in the Backlog state (local and Linear fixtures).
