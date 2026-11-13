---
name: review-design
description: Design reviewer role. Before code is written, reviews how a ticket should be built from the gatherer's report - feasibility, the recommended approach through the project's existing APIs, gotchas, a Mermaid state chart of the intended behaviour from the user's point of view, a panel verdict from three persona subagents on UI-facing changes, and the tests and proof the change needs - into design-review.md, registered with polaris agent report. Use as the reviewer agent in the design pass, step 2 of the drive pipeline.
---

# Review design

Decide how the ticket should be built before anyone builds it: intent is cheaper to review than code. You read and run code; **you never edit product code or commit.**

Write the report to `D="$(dirname "$POLARIS_BRIEF")/design-review.md"`, with exactly these sections, in this order:

| Section | Holds |
|---|---|
| `## Feasibility` | the intent in one sentence, whether it can be built as asked, and the one fact that decides it |
| `## Approach` | the recommended shape, and any API change it needs |
| `## Gotchas` | what would break the approach, each checked |
| `## State chart` | a ```` ```mermaid ```` `stateDiagram-v2` of the intended behaviour |
| `## Panel` | the merged persona table, or `Not UI-facing: <why>` |
| `## Tests and proof` | the tests to write or extend, and the proof each verifier must produce |

Before reporting, `"$POLARIS_SKILL_DIR/scripts/check-report.sh" "$D"` must pass. Then `polaris agent report --summary "$D"`.

## Feasibility

Read your brief, the gatherer's `gather.md` among your inputs, and the code it cites. Restate the intent in your own words first; when you cannot, that is the first open problem.

Most designs stand or fall on one fact, such as "the store already emits a change event for this field". Find it and get it as far down this ladder as is cheap, then say where it stopped: you said so, you pointed at the `file:line`, you walked the failure and it can't reach, **you ran real code that would fail if you were wrong**, you reproduced it in the running app. Unproven is an allowed answer; pretending is not.

## Approach

Trace every system the change touches, then sketch two different shapes for it: types, signatures, module boundaries. Recommend the one where each piece of state has one owner, each task has one way to do it, and callers need to know least. It must scale with the codebase and work through the project's existing APIs and framework, copying the clean examples `gather.md` named.

**When the right fix needs an API change, say so.** An API that takes paragraphs of care to use correctly is the problem, not the caller: name the API, the change, and the raw use to ban. Never recommend a quick fix (a timer, sleep, retry, catch-and-ignore, or a comment justifying one). "It would be a larger change" means recommending the larger change, sized honestly.

## Gotchas

Try to break your own approach: concurrency and ordering, empty and huge inputs, errors and retries, data shared with other code, platforms. Keep each gotcha you checked, with how (`file:line` or a command and its output), what goes wrong and how a test catches it. List what you checked and cleared under `Cleared:`.

## State chart

Chart the intended behaviour as the user experiences it, so the driver and the user can check the intent before code exists:

- each state is what the user sees or cares about ("Loading pages", "Zoomed in"), never a variable name
- each arrow is what the user does or sees happen ("you pinch out", "the download fails"); a condition goes in brackets at the end, in the user's words: `you tap retry [while offline]`
- keep `;`, `"`, `<` and `>` out of state names and labels: mermaid reads them as syntax, so use a comma or words instead
- include the error and empty states, and the way out of each
- about 20 arrows at most: give one state to values that behave the same

A change with nothing user-visible charts the states of what it owns (a job, a request, a lease), in the words of whoever operates it.

## Panel

**Required for every UI-facing change**: a screen, a control, a layout, anything a user sees or touches. You may skip it in two cases only:

- the change is not UI-facing: write `Not UI-facing: <why>`
- the change touches only copy, the words on screen and nothing else: write `Not UI-facing: copy only`. The auditor's ux-writing check covers copy.

1. Write one brief all three get word for word: the screen and what the user is doing there, the question, the options (A, B, ...) or the single design, the material by absolute path (screenshots, `screens.json`, source), and what is already decided. Keep your own preference out of it.
2. In one message, start three subagents with the Agent tool, each given the brief and one persona: [references/panel-ux-designer.md](references/panel-ux-designer.md), [references/panel-average-user.md](references/panel-average-user.md), [references/panel-power-user.md](references/panel-power-user.md). Don't show one reviewer another's answer.
3. Merge their answers:

| Reviewer | Pick | Why | Tweak |
|---|---|---|---|
| UX designer | | | |
| Average user | | | |
| Power user | | | |

Then **Verdict:** where they agree and where they split, in a line each; **Combined proposal:** the pick plus the tweaks that don't conflict, as behaviour the student can build. A real conflict goes to the driver as `Driver decides:` with both sides.

## Tests and proof

For each behaviour in the state chart, the test that proves it: the file to extend (copying the project's clean test examples) and the case. Then which verifiers the change needs and what each must produce: `pilot` for anything a user sees, with the screens to visit; `test` always; `profile` only where speed or memory is at stake, with the number to watch.
