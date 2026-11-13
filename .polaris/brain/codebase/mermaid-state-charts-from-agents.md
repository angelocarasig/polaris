Back to [[index]]

# Mermaid State Charts From Agents

The issue page's State tab draws the `stateDiagram-v2` that `review-design` writes in `design-review.md` (`ui/src/components/cockpit/StateChart.tsx`, source picked by `stateChartSource` in `ui/src/lib/cockpit.ts`).

- **A failed `mermaid.render` leaks into `<body>`.** Mermaid renders in a temp `div#d<id>` appended to the body; on a parse error it draws its error there and throws before removing it. Below the `100vh` app layout that grew the document: the page scrolled, blank under ~930px, and wheel scrolls in the side column chained into it. `suppressErrorRendering: true` makes mermaid remove the temp div and just throw.
- **Labels are agent text, mermaid reads some of it as syntax.** `;` ends a statement (a label with one splits into stray states), `"` ends a quoted state name, `<>` become HTML. `#`, `{}`, `[]`, a second `:` and `-->` inside a label are fine. `sanitiseStateChart` (`ui/src/lib/stateChart.ts`) swaps them for `#59;`, `#quot;`, `#lt;`, `#gt;`, which mermaid decodes after parsing; the skill also tells agents to avoid them.
- **Zoom and full screen** live in `ChartViewport.tsx`: it strips mermaid's `width="100%"`/`max-width`, reads the size from the `viewBox`, and zooms by setting the SVG's CSS width and height (sharp at any scale), panning with a translate. Only one copy of the SVG is mounted at a time (inline or the full-screen portal), because mermaid's SVG ids back its styles and arrowheads.
- **Testing:** jsdom runs mermaid's parser (`mermaid.parse`, `mermaid.mermaidAPI.getDiagramFromText` for the db's relations) but not its layout. For a real render, load `mermaid.min.js` in Playwright's headless shell with `--dump-dom`; give the page `<meta charset="utf-8">` or the entity decoding misreads the bundle.
