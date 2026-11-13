Back to [[index]]

# The UI's Document Never Scrolls

The app (`.app-layout`, `ui/src/polaris.css`) is exactly the viewport and each column scrolls itself. If the document grows past the window, the whole page scrolls and shows blank space under the app; on Windows Edge a wheel over a column chains into it.

- **Absolutely placed descendants escape `overflow` boxes.** An `overflow: auto/hidden` box clips an absolute descendant only if the box (or something inside it) is its containing block. `TickingText`'s `sr-only` span (Tailwind: `position: absolute`) had no positioned ancestor, so in the roster's long, scrolled list it was placed against the page at its static position, ~1600px below the window, and the document grew to ~2900px. Fixed by `.tick { position: relative }` and `position: relative` on the scroll columns (`.cockpit-main`, `.issue-side`).
- **Belt:** `.app-layout` is `position: relative; overflow: hidden`, and `html, body, #root` are `height: 100%; overflow: hidden`. A page that must scroll as a whole (onboarding) is its own `h-full overflow-y-auto` box.
- **Measure in a real browser.** jsdom has no layout. In Chromium compare `document.documentElement.scrollHeight` with `innerHeight` (scrollHeight still counts overflow hidden by `overflow: hidden`), then list absolute/fixed elements whose rect ends below the window and check their `offsetParent`.
- **Guard:** `ui/src/components/IssuePage.document.test.tsx` checks `<body>` holds only `#root` (and the chart's full-screen portal while open) after the State and Proof tabs render. Mermaid's error leak is in [[codebase/mermaid-state-charts-from-agents]].
