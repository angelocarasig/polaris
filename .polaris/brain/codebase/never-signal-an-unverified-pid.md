Back to [[index]]

# Never Signal an Unverified PID

A PID only names a process until that process exits; the OS then reuses it (macOS wraps at 99,999). Polaris records `{pid, pgid, start}` in each session's `process.json` at spawn and signals only through `procx.Identity`, which re-checks the start time before any signal and signals a process group only when our process still leads it. The monitor signals only sessions the loop tracks as live.

Before this, the live loop SIGTERMed whatever process group had inherited an old session's PID every cycle. It killed `go test` runs (exit 143/144, previously blamed on "tests that signal their process group") and could kill any of the user's processes.

Regression tests: `TestRunOnceLeavesAProcessThatReusedASessionPID`, `TestSignalLeavesAProcessThatReusedThePID`. Sessions recorded without a start time read as not live and are never signalled.

Plan 121: [[archive/plans/121-driver-pipeline/overview]].
