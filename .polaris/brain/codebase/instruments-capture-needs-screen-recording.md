Back to [[index]]

# Instruments Captures Need Screen Recording and an Unlocked Session

The profiler's `instruments-shot.sh` (profile skill) puts the Instruments window of a base trace and a head trace in the PR's Performance section ([[codebase/pr-body-is-rendered-after-uploads]]).

- **Permissions:** Screen Recording for the app running the agent (the terminal or Polaris' host), else `screencapture -l` fails with "could not create image from display"; a newly given permission needs that app restarted. Accessibility for the same app, for System Events to size, zoom and close the window. An unlocked console session: a locked one cannot be captured. The script checks all three up front (`instruments-window.swift locked|access`) and exits 1 saying which; the profiler goes on without the shot.
- **Why the background:** agents run beside the user's own work. `open -g` opens the trace without activating Instruments, `screencapture -l <window id>` captures one window even when covered, and System Events sizes and closes it (closing raises a save sheet: click Don't Save, the trace is untouched).
- **The one foreground step is Zoom to Fit.** Instruments enables its menu only while it is the active app (`enabled` reads false for every View item otherwise), and keys or scroll events posted to its pid do nothing. So the script waits for 2 s without input (`ioreg` HIDIdleTime), activates Instruments, clicks View > Zoom > Zoom to Fit and reactivates the previous app. Input during that moment lands in Instruments: typed letters went into the track filter and emptied the timeline. When input arrived it reopens and retries; when the user never pauses for 30 s it captures unzoomed and warns.
- Sizing a background window can fail with -10006 right after it opens: retry until `size` reads back.
