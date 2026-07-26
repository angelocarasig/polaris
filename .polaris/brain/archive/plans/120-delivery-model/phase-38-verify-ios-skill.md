Back to [[plans/120-delivery-model/overview]]

# Phase 38 — `verify-ios` Skill (AXe) and `[proof.ios]` Config

**Depends on:** 27, 28, 36, 37. **Lane:** F.

## Goal
A proof-stage skill that proves an iOS change works:
1. build it
2. run a demo flow on the order's own simulator
3. record video and take key screenshots
4. register them as proof

Use the `skill-creator` skill. Evaluate `alleneubank/claude-code@axe-ios-simulator` as reference only; read it in full first.

## Changes
- **`config`:** add `[proof.ios]`:
  - `workspace` or `project` (one is required)
  - `scheme` (required)
  - `bundle_id` (optional; falls back to `PRODUCT_BUNDLE_IDENTIFIER` from `xcodebuild -showBuildSettings -json`)
  - `golden_simulator` (default `Golden`)

  Validate it at parse time. Flows always come from `Layout.ProofFlows`. Expose the section through `polaris proof config --json` (phase 28).
- **New `library/skills/verify-ios/SKILL.md`:**
  - frontmatter `stage_kind: proof` and `schedule: "Follow-up stage after execute when the project has [proof.ios] configured"`
  - steps: run the scripts below in order through `$POLARIS_SKILL_DIR/scripts/…`, then write a one-line caption for each output
- **`library/skills/verify-ios/scripts/`** read `state_dir`, `proof_dir`, `flows_dir` and `ios` from `polaris proof config --json` (phase 28); `$STATE` below means `state_dir`:
  - **`sim.sh up|down`:** `xcrun simctl clone <golden> polaris-$POLARIS_ORDER_ID`, boot, `axe doctor --udid`. `down` deletes the clone, always, via a `trap` in the caller.
    - **Readiness gate (required, from the phase 36 spike):** `simctl bootstatus -b` returning does **not** mean AXe can connect. After launching, poll `axe displays --udid` and then `axe describe-ui --udid` every 2s for up to 60s. On timeout, fail the stage with a clear "simulator not AXe-ready" error. Without the gate, 2 of 2 runs at N=2 failed with "Timed out creating the simulator remote automation session".
    - **Concurrency:** set the default for iOS proof stages to 2 parallel simulators (see `.polaris/brain/codebase/ios-simulator-capacity.md`). If the loop has no per-skill limit, document the recommendation in the skill and the `[proof.ios]` docs.
  - **`build.sh`:** `xcodebuild build -scheme … -destination "id=$UDID" -derivedDataPath $STATE/derived/$POLARIS_ORDER_ID`, signed ad hoc (`CODE_SIGN_IDENTITY=- CODE_SIGN_STYLE=Manual DEVELOPMENT_TEAM= PROVISIONING_PROFILE_SPECIFIER=`) unless `[proof.ios] signing = "none"`. Gate 54 found `CODE_SIGNING_ALLOWED=NO` drops entitlements, so App Group apps (Aletheia) and their XCTest host crash on launch. The app path is `Build/Products/Debug-iphonesimulator/*.app`. Then `simctl install` and `simctl launch`.
  - **`demo.sh <flow-file>`:**
    - starts `axe record-video --udid $UDID --fps 15 --output raw.mp4` in the background
    - splits the flow file on `# screenshot: <name>` lines and runs each chunk with `axe batch --udid $UDID --file <chunk>`, then `axe screenshot --udid $UDID --output <name>.png` after each chunk
    - stops the recording with SIGINT and waits for it
    - batch files must **not** contain `--udid`; lines starting with `#` are comments; `sleep <s>` is allowed
  - **`compress.sh`:** `ffmpeg -i raw.mp4 -vf "scale=600:-2,fps=24" -c:v libx264 -crf 28 -preset slow -pix_fmt yuv420p -movflags +faststart -an demo.mp4`. Retries with `-crf 32` if the result is over 10 MB.
  - **`register.sh`:** `polaris proof add demo.mp4 --kind video …` and one `--kind screenshot` per PNG.
- **Flow selection:** use a flow from `.polaris/proof/flows/` whose name matches the feature. If none matches, the agent writes one from `axe describe-ui` output, preferring `--id` (accessibility identifiers) over `--label`, using `--wait-timeout 5` on taps, and saves it in the order branch under `.polaris/proof/flows/` so it's reviewed in the PR.
- **`references/axe.md`** (kept short):
  - the commands and flags above
  - `type` returns before the text has appeared, so follow it with `sleep 0.5` or use `--agent`
  - the first input after boot is about 0.6s slower
  - prefer accessibility identifiers

## Data structures
The flow file convention: one AXe batch file per feature, with `# screenshot: <name>` markers.

## Routing
Skill creation · `claude` · `claude-opus-5-5`

## Verification
- **Static:**
  - `shellcheck library/skills/verify-ios/scripts/*.sh`
  - a `skills_test.go` case runs the flow splitter on a sample flow and checks the chunks and screenshot names
  - config parse tests for `[proof.ios]`
- **Runtime:** needs P3 (an iOS app). Against the app, run the scripts by hand with `POLARIS_*` exported. The result is an MP4 under 10 MB that plays, at least 2 PNGs, manifest entries, and no `polaris-*` simulator left behind. Then run it as a loop stage.
