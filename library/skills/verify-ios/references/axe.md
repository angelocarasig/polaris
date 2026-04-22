# AXe for verify-ios

AXe v2.2+. Every command needs `--udid <UDID>`; the order's UDID is in `<work dir>/udid` while its simulator is up. Flow files never contain `--udid`.

## Commands the scripts run

```sh
axe doctor --udid U                                # simulator booted and usable
axe displays --udid U                              # readiness: displays readable
axe describe-ui --minimal-keys --udid U            # readiness: accessibility readable
axe record-video --udid U --fps 15 --output raw.mp4 &   # stop with kill -INT, then wait
axe batch --udid U --file chunk.txt                # one step per line
axe screenshot --udid U --output name.png
```

## Flow steps

One per line, as you would type them after `axe`, minus `--udid`:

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
gesture swipe-from-left-edge
swipe --start-x 200 --start-y 600 --end-x 200 --end-y 200
button home
```

- Prefer `--id` (accessibility identifiers) to `--label`; labels change with copy and locale. `--label-contains` exists for dynamic labels.
- `--wait-timeout 5` on taps waits for the element instead of failing at once.
- `type` returns before the text has appeared. Follow it with `sleep 0.5`, or, when exploring with single commands, use `--agent` mode, which checks the text arrived (see `axe type --help`).
- The first input after boot is about 0.6 s slower. A short `sleep` before the first step avoids flakes.
- A failed step stops the batch; earlier steps are not undone.

## Exploring the UI

```sh
axe describe-ui --udid U                 # full accessibility tree, JSON
axe describe-ui --point 200,400 --udid U # the element at a point
axe describe-ui --agent --udid U         # compact snapshot for agents
```

Coordinates are in points (`axe displays` prints the screen size). Use coordinates only when an element has no identifier or label.

## Readiness

`simctl bootstatus -b` returning does not mean AXe can connect. Reading accessibility before the displays are up can break AXe until the simulator reboots, so the scripts poll `displays`, then `describe-ui`, every 2 s for up to 60 s (`VERIFY_IOS_READY_TIMEOUT`). A timeout fails the stage.
