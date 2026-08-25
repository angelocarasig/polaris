---
name: verify-ios
description: iOS proof stage. Builds the order's app, runs a demo flow with AXe on a simulator leased from Polaris, records a compressed demo video and key screenshots, and registers them with polaris proof add. Use as the proof stage after execute in projects with [proof.ios] configured, or on '/verify-ios', 'prove the iOS change', 'record an iOS demo'.
schedule: "Follow-up stage after execute when the project has [proof.ios] configured"
stage_kind: proof
---

# Verify iOS

Prove the order's iOS change works: build it, drive it through a demo flow on the order's own simulator, record it, and register the video and screenshots as proof for the PR.

Operate fully autonomously. Never ask the user.

Scripts live in `$POLARIS_SKILL_DIR/scripts/` (`S` below). They read `[proof.ios]`, `state_dir` and the flow folders from `polaris proof config --json`, and keep their outputs in `<state_dir>/verify-ios/$POLARIS_ORDER_ID/` (the work dir). Read [references/axe.md](references/axe.md) before writing or fixing a flow.

## 1. Pick the flow

Flows are AXe batch files in `.polaris/proof/flows/`, one per feature, with `# screenshot: <name>` markers. Read the order's goal and `git diff main...HEAD --stat`, then list `.polaris/proof/flows/` in this worktree.

- **A flow's name matches the feature:** use it. Update it if the change moved or renamed what it taps, and commit the update.
- **No flow matches:** write one (step 2).

## 2. Write a flow (only if none matches)

1. Bring the simulator up and build: `S=$POLARIS_SKILL_DIR/scripts; "$S/sim.sh" up && "$S/build.sh"`.
2. Read the screen with `axe describe-ui --udid "$(cat <work dir>/udid)"`. Navigate with single `axe` commands to learn the path to the feature.
3. Write `.polaris/proof/flows/<feature>.txt`:
   - one AXe step per line, **without** `--udid`; `#` comments and `sleep <s>` are allowed
   - tap by `--id` (accessibility identifier) over `--label`, and add `--wait-timeout 5` to every tap
   - a `# screenshot: <name>` line after each state a reviewer should see; at least 2, names from `A-Z a-z 0-9 . _ -`
   - show the change, not a tour of the app: keep it under about 30 s
4. Run `"$S/sim.sh" down` when you are done exploring, even if you failed.
5. Commit the flow on the order branch, so it is reviewed in the PR, with a one-line message such as `test: add the login error flow` and no body or trailers (see the `ai-attribution` skill).

## 3. Record

Run this as **one** shell command, so the trap always deletes the simulator:

```sh
S=$POLARIS_SKILL_DIR/scripts
trap '"$S/sim.sh" down' EXIT
"$S/sim.sh" up && "$S/build.sh" && "$S/demo.sh" <feature> && "$S/compress.sh"
```

- `sim.sh up` leases a simulator with `polaris sim acquire --wait`, boots it and waits until AXe can connect. Polaris clones `golden_simulator` for the lease, and every order shares `[proof.ios] simulators` of them, so `up` may wait behind other orders. `sim.sh down` releases the lease, and Polaris deletes the clone. Never clone, boot, change or delete simulators yourself, the golden one least of all.
- `build.sh` builds the scheme for the simulator, signed ad hoc by default (`CODE_SIGN_IDENTITY=-`) so entitlements such as App Groups work. `[proof.ios] signing = "none"` builds with `CODE_SIGNING_ALLOWED=NO` instead. It installs and launches the app, and waits for AXe again. On failure it prints the end of `build.log`.
- `demo.sh` records `raw.mp4` while it runs each chunk of the flow, then saves `screens/<name>.png` at each marker.
- `compress.sh` writes `demo.mp4`, under 10 MB.

**Failures:**
- *"could not lease a simulator"*: `polaris sim acquire` printed why: too little free disk (it needs 20 GB), the golden simulator is missing, or the wait ran out. Fail the stage with that message.
- *"simulator not AXe-ready"*: the machine is overloaded. Fail the stage with that message; do not retry in a loop.
- *A flow step failed*: look at the last screenshot and `describe-ui`, fix the flow (usually a wrong `--id` or a missing `sleep`), and re-run the whole command.
- *xcodebuild failed*: that is a real build break. Report it; do not paper over it.

## 4. Check and caption

Look at every PNG in `<work dir>/screens/` and confirm each shows what its name promises. A screenshot of the wrong screen is not proof: fix the flow and record again.

Write `<work dir>/captions.tsv` (`"$S/register.sh" --path` prints its path) with one line per output, `<name><TAB><one-line caption>`: `demo` for the video, then each screenshot name. A caption says what the reviewer sees and why it matters for this change, e.g. `search.results	Typing "wall" filters the list to the Wallpaper row.`

## 5. Register

`"$S/register.sh"` runs `polaris proof add` for `demo.mp4` (`--kind video`) and each screenshot (`--kind screenshot`) in flow order. It refuses to register anything while a caption is missing. Check the result with `polaris proof list`.

Finally confirm `xcrun simctl list devices | grep -c "polaris-$POLARIS_ORDER_ID"` prints 0, then emit:

```sh
polaris event emit --session $POLARIS_SESSION_ID stage_yield --payload '{"message": "Proof: demo video and <n> screenshots from flow <feature>"}'
```

## Concurrency

Run at most **2** iOS proof stages at once on one Mac. The phase 36 spike (`.polaris/brain/codebase/ios-simulator-capacity.md`) measured 2 as safe; 4 pushed swap up by 6 GB and 6 failed. Polaris has no per-skill limit yet, so keep `[concurrency] max_concurrency` low enough on iOS projects, or schedule iOS proof stages so no more than 2 overlap.
