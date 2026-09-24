# Playwright CLI for the pilot

`playwright-cli` drives a real browser from the shell: `playwright-cli open <url>` starts one, and each later command acts on it. Use one named session per pilot, `-s=$POLARIS_AGENT_ID`, so pilots of other orders never share a browser. `playwright-cli --help <command>` lists a command's options.

```sh
P="playwright-cli -s=$POLARIS_AGENT_ID"
$P open http://localhost:5173            # Chromium, headless
$P snapshot                              # the page's accessibility tree, with refs
$P click e15                             # a ref from the last snapshot
$P click "getByRole('button', { name: 'Save' })"
$P fill "getByRole('textbox', { name: 'Email' })" 'ada@example.com'
$P press Enter
$P find 'Saved'                          # search the snapshot for text
$P screenshot --filename="$W/saved.png"
$P video-start "$W/raw.webm"
$P video-chapter "Saving"
$P video-stop
$P console error                         # errors the page logged
$P close
```

- Drive by role and accessible name (`getByRole`), or by snapshot refs. Never by CSS classes or coordinates: they break with styling and prove nothing about what a user can reach.
- After each command the CLI prints the page's new state; read it instead of taking another snapshot.
- A control in the snapshot with no name in quotes, such as `- button [ref=e7]`, has no accessible name: an accessibility finding.
- `console error` after the journey: an error the change caused is a finding.
- Video comes out as WebM; `compress.sh <raw.webm> <demo.mp4>` makes the MP4 that `polaris proof add --kind video` takes.
