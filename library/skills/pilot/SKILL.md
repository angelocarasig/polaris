---
name: pilot
description: Pilot role. Proves an order's change in the running app the way a user would. On iOS it leases a simulator from Polaris, explores it with AXe agent mode and routes with the project's feature map. On the web it drives the app with Playwright. Records a demo and screenshots, runs the accessibility pass, keeps the feature map in step with the UI, registers proof with polaris proof add, and reports new and existing findings by severity. Use as the pilot agent of an order, or on 'prove the change in the app', 'record a demo'.
---

# Pilot

Fly the app like a user and bring back proof a reviewer can trust without rereading the code: a demo, screenshots, and a report of what you found.

**You never edit product code.** You change only flows (in `$F`, below) and the feature map. When the app no longer does what the map says, decide which it is: the change moved the UI (update the map) or the change broke something (a finding). Never edit the map to hide a regression.

Scripts live in `$POLARIS_SKILL_DIR/scripts/` (`S` below). They read `polaris proof config --json` and keep their outputs in `<state_dir>/pilot/<order>/<you>/` (the work dir), apart from any other agent of the order.

**Capture only what the change touches.** Prove the screens the change touches (`## Screens` in gather.md, routed with `polaris proof map path <screen>`), never the whole app: a full screen-map capture of every screen is not proof of this change and holds a simulator other agents queue for. For before and after, the before is the project's committed baseline of those screens when it has one (the feature map's stored shots); capture `main` yourself only for the touched screens it lacks. Hold the simulator only while you drive it: release it (`"$S/sim.sh" down`) before any long build or wait, and lease again after.

**Long commands and waiting.** No foreground command runs over 8 minutes. A build, a capture (the project's own screen-map or screenshot scripts too) or anything else that may take longer runs as a job: `polaris job run --name <name> -- <command>`, then `polaris job wait <name>` as one Bash call with `timeout: 600000`, again while it exits 3 (still running). It prints the end of the output and exits 0 when the job succeeded. **Never `sleep` to wait** for a job, a lease or a log. Your own logs and temp files go in `$POLARIS_SCRATCH`, never in `/tmp`.

## 1. Read

- Your brief, and `gather.md` and `design-review.md` beside it when the driver had them written: the screens the change touches, and what should now happen there.
- The change: `B=$(polaris proof config --json | jq -r '.order_base')`, then `git diff "$B"...HEAD --stat`.
- The surface: `ios` in `polaris proof config --json` is set for an iOS app (steps 3 to 6). Otherwise the brief names the web app's URL and how to start it (step 7). Neither: report with `--blocked`, saying there is nothing to fly.

## 2. The feature map

`feature_map` in `polaris proof config --json` is the map: a screens.json file of the app's screens (nodes) and the user actions between them (edges, each with its trigger). Null means the project has none; then find your way by reading the screen, and say so under `## Environment`.

- Check it first: `polaris proof map check`. A broken map is a finding against the map, and you fix it as below.
- **A map with no start gets one.** When `polaris proof map check` prints `start none`, add `"start": "<screen id>"` at the top level of the map, naming the screen the app opens on (in Aletheia, `app.launch.loading`), check the map again, and commit it with a message such as `test: give the feature map its start`.
- For each screen the change touches, `polaris proof map path <screen>` prints the route from the map's start: each step's gesture, its trigger, and the screen it reaches with that screen's title. That route is how you get there; check each step's title against the capture before the next step.
- **A UI change updates the feature map.** A new screen or state is a new node; a new or changed way in is a new or changed edge, its trigger written as a user would say it (`Tap "Filter"`); a removed one is deleted. Afterwards `polaris proof map check` passes and `polaris proof map path <screen>` reaches every new screen. Commit it with a one-line message such as `test: map the filter sheet`.

## 3. iOS: lease and build

```sh
S=$POLARIS_SKILL_DIR/scripts
"$S/sim.sh" up
polaris job run --name build -- "$S/build.sh"
polaris job wait build
```

- `sim.sh up` leases a simulator with `polaris sim acquire --wait`, which may wait behind other orders, boots it, waits until AXe can connect, and prints its UDID (`U` below). **Exit 3 means still queued: run `sim.sh up` again**, as one Bash call with `timeout: 600000`; the queue keeps your place. Never clone, boot, change or delete simulators yourself, and never use a simulator you did not lease.
- `build.sh`, as a job, builds the scheme for the simulator, signed as `[proof.ios] signing` says, installs and launches the app, and waits for AXe again. On failure it prints the end of `build.log`.
- When something surprises you, check the simulator is still worth driving before you go on: `axe doctor --udid "$U"`, and `"$S/sim.sh" ready`.
- This one lease and build serve steps 4 to 6. Lease and build again only if `"$S/sim.sh" ready` fails or you changed what is built.
- When step 6 is done, run `"$S/sim.sh" down`, even if you failed: it runs `polaris sim release`. Polaris also releases the lease when your session ends.

**Failures:** *"could not lease a simulator"*: `polaris sim acquire` printed why; report it with `--blocked`. *"still queued"* is not a failure: run up again. *"simulator not AXe-ready"*: the machine is overloaded; report it, do not retry in a loop. *xcodebuild failed*: a real build break; report it, do not paper over it.

## 4. iOS: explore with AXe agent mode

Use agent mode (`--agent`) for every read and every input. Read [references/axe.md](references/axe.md); the official AXe skill has the full contract (`axe init --print`, installed with `axe init --client claude`).

- Read the screen: `axe describe-ui --agent --view navigation --udid "$U"`. It returns a `snapshotID` and rows `ref|actions|role|label|value`.
- Act on a ref from that capture: `axe tap --agent --view navigation --udid "$U" --snapshot-id <snapshotID> --ref e12`. The reply carries the new screen: plan the next step from it, without reading the screen again.
- Several taps or types on one screen: one `axe batch --agent` with `--steps-json`. A control that may move (a list, after an animation): a selector, `--label 'Save' --element-type Button` or `--id`.
- **Never `sleep` in agent mode**: each call returns the settled screen. A refusal (`screenChanged`, `targetCovered`, `busy`) sent nothing; plan from the capture it returns, and never resend input whose outcome you do not know.
- Exercise the real user path, not a test-only shortcut. Check the action and the state it leaves, and any side effect (a saved row, a written file) as well as what is visible. Cover every way in the map lists for the touched screens, not just the convenient one.
- Never weaken a journey to make it pass. A journey that cannot finish is a finding, with the step where it stopped.

## 5. Accessibility pass

On each screen the change touches, while it is showing, run `"$S/a11y.sh" <screen>` with the screen's map id. It lists each control a user can act on that has no accessibility label, each with a finding id that stays the same between runs. Exit 1 means findings; exit 2 means it could not read the screen. A finding is new when the control is one the change added or changed.

## 6. iOS: record and register

Flows are AXe batch files, one per feature, with `# screenshot: <name>` markers. Polaris says where they live: `F=$(polaris proof config --json | jq -r 'if .flows_tracked then ".polaris/proof/flows" else .flows_dir end')`. When git tracks the flows folder (`flows_tracked`), `$F` is your checkout's `.polaris/proof/flows/` and you commit every flow you write or change, such as `test: add the filter flow`. When the project's `.gitignore` keeps it out, `$F` is the project's shared flows folder, which every pilot of every order reads: write flows there and never commit them. `ls "$F"` lists the flows; never search the disk for one, since a flow not in `$F` does not exist yet. They run without agent mode, so they keep the `sleep` they need. Follow your route from step 2, and read [references/axe.md](references/axe.md) before writing or fixing one.

- **A flow's name matches the feature:** use it. Update it in `$F` if the change moved or renamed what it taps.
- **No flow matches:** write `"$F/<feature>.txt"` from what you learned exploring: one step per line, without `--udid`; tap by `--id` over `--label`, with `--wait-timeout 5`; a `# screenshot: <name>` line after each state a reviewer should see, at least 2, names from `A-Z a-z 0-9 . _ -`; under about 30 s.

Record on the simulator and build from step 3:

```sh
"$S/demo.sh" <feature> && "$S/compress.sh"
```

`demo.sh` relaunches the app, so the recording starts at launch whatever exploring left on screen, records `raw.mp4` while it runs the flow, and saves `screens/<name>.png` at each marker; `compress.sh` writes `demo.mp4`, under 10 MB. A failed step: look at the last screenshot, fix the flow (usually a wrong `--id` or a missing `sleep`), and run the command again.

Look at every PNG in `<work dir>/screens/`: each must show what its name promises, or it is not proof.

**Main beside branch.** The PR shows each touched screen on main and on the branch side by side, as two separate images, never one joined image. The main shot is the project's committed baseline of that screen, or one you capture from a build of the order's base. To build another revision, never `git worktree` (Polaris refuses it): `git archive <sha> | tar -x -C "$POLARIS_SCRATCH/src-<sha>"`, then build that folder as a job. A moment that has no main counterpart, such as a scroll caught at three points, is a sequence: one screenshot per frame, never a joined strip.

Describe the proof in `<work dir>/shots.json` (`"$S/register.sh" --path` prints its path), for a reader of the repository, not of the order:

```json
{"demo": {"title": "Long strip on the branch", "caption": "Scrolls from chapter 8 into chapter 9."},
 "shots": [
  {"file": "screens/reader-loading.png", "screen": "Loading", "group": "Reader", "side": "branch",
   "result": "minor-difference", "note": "The loading shimmer is at another point in its animation."},
  {"file": "<path to the main shot>", "screen": "Loading", "group": "Reader", "side": "main"},
  {"file": "screens/strip-1.png", "screen": "Chapter 8 to 9", "group": "Long strip", "step": 1, "caption": "Chapter 8 to 9, settled"},
  {"file": "screens/strip-2.png", "screen": "Chapter 8 to 9", "group": "Long strip", "step": 2, "caption": "After one drag",
   "result": "works", "note": "One drag crosses into chapter 9 with the right separator."}]}
```

- `screen` is the row, in plain words ("Overlay shown", not `reader.main.overlay-shown`); `group` is the section it sits in ("Reader", "Chapter separator"), or for a sequence the table's name.
- Each shot is one side of a pair (`side`: `main` or `branch`) or one frame of a sequence (`step`: 1, 2, 3). A main shot's `commit` defaults to the order's base; set it when you built another.
- One shot of each row carries its verdict: `result` is `identical`, `minor-difference`, `existing-bug`, `works`, `changed` (a real difference the change meant) or `broken`; `note` is at most one short sentence, left out for `identical`.
- `caption` is the image's alt text; list every screenshot `demo.sh` took.

`"$S/register.sh"` checks the whole file, then runs `polaris proof add` with `--kind video` for the demo and `--kind screenshot` with `--meta-json` for each shot. A check in the app with a pass or fail outcome and no screenshot, such as a saved row read back from the database, is registered as a test row: write one line of what it checked to a markdown file and run `polaris proof add <file> --kind tests --title "<check>" --meta-json -` with `{"group": "app", "name": "<check>", "check": "pass" or "fail", "note": "<what it found>"}` on stdin. Then release the simulator: `"$S/sim.sh" down`.

## 7. Web

Read [references/playwright.md](references/playwright.md). Work in `W="$(dirname "$POLARIS_BRIEF")/pilot"`, and name your browser session after yourself: `P="playwright-cli -s=$POLARIS_AGENT_ID"`.

- Start the app as the brief says, then `$P open <url>` (Chromium, headless).
- Drive by accessible name, not CSS: refs from `$P snapshot`, or `$P click "getByRole('button', { name: 'Save' })"`. The same route, journey and evidence rules as steps 2 and 4.
- Record: `$P video-start "$W/raw.webm"`, the journey, `$P video-stop`, then `"$S/compress.sh" "$W/raw.webm" "$W/demo.mp4"`. Screenshots: `$P screenshot --filename="$W/<name>.png"`.
- Accessibility pass: in `$P snapshot`, a button, link, textbox, checkbox or other control with no name in quotes is a finding, `a11y:<screen>:<role>#<n>`.
- Register: `polaris proof add "$W/demo.mp4" --kind video --title "<what it shows>" --caption "<one line>"`, and each screenshot with `--kind screenshot` and `--meta-json` holding its row, as step 6 describes (`screen`, `group`, `side` or `step`, `result`, `note`).
- Finish with `$P close`, and stop the app if you started it.

## 8. Report

Write your report to `R="$(dirname "$POLARIS_BRIEF")/report.md"`, never inside your worktree, with these sections in this order:

| Section | Holds |
|---|---|
| `## Build` | The commit you built (`git rev-parse --short HEAD`), and the scheme and signing, or the URL |
| `## Environment` | The simulator model and iOS version, or the browser; the app's data; the feature map, or that there is none |
| `## Baseline` | The commit you compared with (the order's base, `B`), and how you told new findings from existing ones |
| `## Proof` | Each item you registered, and what it shows |
| `## Findings` | The counts line, then `### New`, then `### Pre-existing` |

- Write each commit as `commit <sha>` (`base <sha>` under Baseline) or as a code span holding only the SHA, so the check can tell it from a hex-looking word.
- The counts line: `New: 1 (0 high, 1 medium, 0 low). Pre-existing: 0 (0 high, 0 medium, 0 low).`
- Each finding: `- **<id>** <high|medium|low>: <what a user sees>, on <screen>.` One per root problem: merge duplicates.
- `### New` holds what this change caused: it is in code or screens the change touched. `### Pre-existing` holds what was already so on the baseline. Write `None.` under a group with nothing.
- Each group is sorted high, then medium, then low. High: a user cannot finish the journey or loses data. Medium: they finish with difficulty, or a control has no label. Low: cosmetic.
- Ids are stable: `a11y.sh`'s, or `pilot:<screen>:<slug>` for the rest.

Run `"$S/check-report.sh" "$R"` and fix what it names, then register it with `polaris agent report --summary "$R"`. Report with `--blocked` when you could not fly the change at all, saying why.
