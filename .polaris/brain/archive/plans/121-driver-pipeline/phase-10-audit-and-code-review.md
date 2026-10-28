Back to [[plans/121-driver-pipeline/overview]]

# Phase 10 — Auditor and Code Reviewer

**Depends on:** 2, 7.

## `audit` (auditor)
Mechanical checks first, judgment last. Output `audit.md` listing findings with file:line.
- **Format and lint:** the project's `[enforce]` commands, zero warnings, and a clean build for Xcode projects.
- **No comments:** adapt pstack's `no-comments`. Every comment added in the diff is a finding, **except the Swift file header** (the leading `//` block, "Created by …"). Any intent worth keeping becomes a lint rule, a type or a test.
- **The ratchet** (`polaris enforce ratchet`).
- **Commit format and AI mentions** (`ai-attribution`).
- **UI copy** against cardea's `ux-writing` rules.
- **Hygiene:** no debug prints, no TEMP code, no magic numbers, descriptive names. Schema changes and new dependencies are flagged.
- **New markdown:** every `.md` file the diff adds is a finding unless the brief allowed markdown. The phase 2 Write hook doesn't see files written through Bash, so this check is the backstop.
- **Doesn't fix anything.** Findings go to the driver for a fix round.

## `review-code` (reviewer, code pass)
Output `code-review.md` covering:
- maintainability
- SOLID
- **current platform APIs:** Observation over Combine or ObservableObject, SwiftUI over UIKit where possible, async/await over callbacks; React 19 and current hooks for web
- copied anti-patterns (talk B3), each with a cleanup suggestion
- the API-design smell where a change needs paragraphs of care (talk C2)

Each finding is marked blocking or not.

## Tests
- Skills contract tests.
- The header-comment exception, with fixtures: a Swift file with a header passes, and one with an inline comment fails.
