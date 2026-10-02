# Self-Learning

Polaris learns by changing your code, not by writing notes. A note in a markdown file depends on the next agent reading it and choosing to follow it. A check that fails does not.

## In delivery orders: the chronicler

The last role of every delivery order is the chronicler (`library/skills/chronicle`). Its input is the driver's `corrections.md`: every steer you sent, every review finding that came back in a later round, every round that failed, with the evidence. For each class of mistake it takes the highest fix that works:

1. an architecture or API change that makes the mistake impossible
2. a type that cannot hold the bad state
3. a lint rule whose error names the root cause and the fix: a SwiftLint custom rule, a `swift-format` setting, an eslint rule, or an `[enforce] ratchet` pattern
4. a test
5. prose, only for a judgment call, in the agent instructions file you already keep

It proves each new check fails on the commit where this ticket made the mistake, then commits it on the order branch, so the PR that taught the lesson also blocks it from coming back. The first two levels change product code, so the chronicler hands them to the driver as work instead of making them itself.

Code that already has the mistake does not fail the new check: a ratchet counts the occurrences and fails only when they grow. The chronicler files them all as one cleanup issue in your tracker's backlog, with the `polaris` label (`polaris issue create --backlog`). Polaris leaves backlog issues alone until you schedule one.

### What this looks like in practice

Round 1: the auditor finds an `asyncAfter` that hides an ordering bug. The fix round replaces it.

Round 2: the reviewer finds another one in a different file.

Step 7: the chronicler adds an `[enforce] ratchet` pattern for `asyncAfter` whose message says to await the task that produces the state. It checks out the round-1 commit and shows the check failing there, and shows it passing at HEAD. It files the 14 existing occurrences as one backlog issue. No agent can add a fifteenth.

## In your own sessions: brainmaxxing

If you keep a [brain](/concepts/brain) for your own interactive sessions, the [brainmaxxing](https://github.com/poteto/brainmaxxing) skill pack works on it:

- **reflect** writes notes at the end of a session
- **meditate** prunes and consolidates the vault, and promotes repeated lessons to principles
- **ruminate** mines past conversations for knowledge that was never written down

Install it in your own Claude Code skills, not in `.polaris/skills/`: delivery orders keep no brain.
