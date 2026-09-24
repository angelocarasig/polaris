# AXe for the pilot

AXe v2.2+. Every command needs `--udid <UDID>`; yours is what `sim.sh up` printed, also in `<work dir>/udid`. The official AXe skill holds the full agent-mode contract: `axe init --print`.

## Agent mode: exploring

Every read and input takes `--agent`. An agent call checks the target is still the control you saw, sends the input, and returns the settled screen; if the screen changed first, it sends nothing.

```sh
axe describe-ui --agent --view navigation --udid U                     # controls, for operating the app
axe describe-ui --agent --view reading --udid U                        # adds visible text, for checking
axe tap --agent --view navigation --udid U --snapshot-id S --ref e12  # act on a ref from snapshot S
axe tap --agent --view navigation --udid U --label 'Save' --element-type Button  # a control that may move
axe type 'wall' --agent --view navigation --focus --udid U --snapshot-id S --ref e7
axe swipe --agent --view navigation --udid U --snapshot-id S --ref e30 --direction up --distance 0.6
axe batch --agent --view navigation --udid U --steps-json '{"snapshotID":"S","steps":[{"action":"tap","ref":"e3"},{"action":"tap","ref":"e9"}]}'
```

- A capture is `data.capture`: a `snapshotID` and rows `ref|actions|role|label|value`, such as `e12|tap|button|Save|`. Use only the actions a row lists.
- Refs belong to one snapshot and expire after 60 seconds. After Home or switching apps, capture again.
- Plan each step from the capture the last call returned; read the screen again only when a reply has no capture or `data.cache.requiresRefresh` is true.
- A batch takes 1 to 8 taps and types from one snapshot; only its last step may leave the screen. Never resend a batch that stopped part way: read the screen and go on from there.
- Never `sleep`, `--pre-delay` or `--post-delay` in agent mode.
- A refusal sent nothing. `screenChanged`, `targetChanged`, `snapshotMissing`: use the returned capture's refs. `targetCovered`: something is on top; find it in the capture. `busy`: act again from a fresh capture.
- `--view full` is the complete schema, rows `ref|action|role|label|value|id`, which `a11y.sh` reads: a control with no label shows its accessibility id in place of a name in the other views.

## Flows: recording

`demo.sh` runs a flow a chunk at a time with `axe batch --file <chunk> --udid U`, without agent mode, so it needs the waits agent mode does not. One step per line, as you would type it after `axe`, minus `--udid`:

```
# Open the new filter and show its result.
tap --id FilterButton --wait-timeout 5
sleep 0.5
# screenshot: filter-open
tap --id SearchField --wait-timeout 5
type 'wall'
sleep 0.5
# screenshot: filtered
gesture scroll-down
swipe --start-x 200 --start-y 600 --end-x 200 --end-y 200
button home
```

- Prefer `--id` (accessibility identifiers) to `--label`; labels change with copy and locale.
- `--wait-timeout 5` on taps waits for the element instead of failing at once.
- `type` returns before the text has appeared: follow it with `sleep 0.5`.
- The first input after boot is about 0.6 s slower; a short `sleep` before the first step avoids flakes.
- A failed step stops the batch; earlier steps are not undone.

## Commands the scripts run

```sh
axe doctor --udid U                                       # simulator booted and usable
axe displays --udid U                                     # readiness: displays readable
axe describe-ui --minimal-keys --udid U                   # readiness: accessibility readable
axe describe-ui --agent --view full --udid U              # a11y.sh, paging with --snapshot-id and --row-offset
axe record-video --udid U --fps 15 --output raw.mp4 &     # stop with kill -INT, then wait
axe batch --udid U --file chunk.txt                       # one flow chunk
axe screenshot --udid U --output name.png
```

## Readiness

`simctl bootstatus -b` returning does not mean AXe can connect. Reading accessibility before the displays are up can break AXe until the simulator reboots, so the scripts poll `displays`, then `describe-ui`, every 2 s for up to 60 s (`PILOT_READY_TIMEOUT`). A timeout fails the run.
