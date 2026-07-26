# iOS Simulator Capacity (Phase 36 Spike)

Measured 2026-11-29 on the dev Mac: 32 GB RAM, 12 cores, Xcode 27.2, iOS 27.2 runtime, AXe v2.2.0. Plan: [[archive/plans/120-delivery-model/phase-36-simulator-spike]].

**Recommendation: `max_concurrency = 2` for iOS proof stages.** 4 worked once, but only with swap growing by 6.3 GB. 6 failed. Every stage also needs a readiness gate (below).

## Results

Each run cloned `Golden` N times, booted the clones, launched Settings, started `axe record-video --fps 15` on each, then ran one `axe batch` flow per clone in parallel (taps, 3 swipes and a `type`, about 20 s of steps). Samples were taken about every 2 s.

| N | clone s | boot s | flow wall s | total s | peak used GB* | peak pressure | swap used | min CPU idle | MP4s ok | AXe failures |
|---|---|---|---|---|---|---|---|---|---|---|
| 1 | 4 | 2 | 22 | 52 | 21.8 (base 13.7) | 1 normal | 7.5 GB, flat | 0% | 1/1, 23.4 s | 0 |
| 2 | 7 | 6 | 20 | 69 | 24.6 (base 14.5) | 2 warn | 7.5 GB, flat | 0% | 2/2, 22.2 s | 0 (with gate) |
| 4 | 15 | 34 | 26 | 131 | 26.2 (base 13.5) | 2 warn | 7.5 to 13.8 GB | 0% | 4/4, 27.9 s | 0 (with gate) |
| 6 | n/a | n/a | n/a | aborted after about 12 min | 26.3 (base 7.7) | 2 warn | 13.6 to 36.9 GB | 0% | none recorded | sim 4 never became AXe-ready |

\* Used GB is active + wired + compressor pages from `vm_stat`. Under heavy swap this undercounts real demand, so read the swap column as the real stress signal. Pressure is `sysctl kern.memorystatus_vm_pressure_level` (1 = normal, 2 = warn, 4 = critical). It never reached critical, even when swap hit 36.9 GB at N=6.

1-minute load average (`uptime`) at the start of each run, then the peak:
- N=1: 270, peak 248
- N=2: 344, peak 472
- N=4: 208, peak 682
- N=6: 414, peak 1023

Before the first clone it was 5.9.

**These numbers are noisy.** Other agents were running `go test` on the same machine for the whole spike, so the boot and wall times include their load. Load average on this Mac is not a useful metric: between runs, `top` showed 77–92% CPU idle while load read 270–319. Use CPU idle% and swap instead.

**Run without the gate:** N=2 failed in 2 of 2 tries. Both `axe batch` runs failed on step 1 with `Timed out creating the simulator remote automation session`. Their MP4s were still valid but short (7.9–9.8 s).

**Frame rate:** `--fps 15` was a ceiling, not a guarantee. The MP4s held about 6–12.6 effective fps (for example, 278 frames in 22.2 s), probably because frames are only written when the screen changes.

## Readiness gate (required)

`simctl bootstatus -b` returning, followed by `simctl launch`, does not mean AXe can connect.
- **First connection timed out:** under load, the first `axe describe-ui` timed out on some sims (sim 1 at N=2; several at N=4 and N=6; sim 2 at N=2 passed first try). It succeeded on the second or third try, 14–36 s after launch.
- **N=6, sim 4:** sim 4 kept returning `Simulator ... is still starting: its displays could not be read` for more than 6 minutes, although `bootstatus` had reported it as booted. AXe warns that reading accessibility this early can break it until the simulator reboots. So poll `axe displays --udid U` before the first `describe-ui` or `batch`. Give up after a bounded timeout of about 60 s per sim. Treat a timeout as a stage failure, not a retry loop.

## Commands

```sh
U=$(xcrun simctl clone Golden polaris-spike-$i)
xcrun simctl boot $U; xcrun simctl bootstatus $U -b
xcrun simctl launch $U com.apple.Preferences
axe describe-ui --minimal-keys --udid $U            # spike's probe: retried every 2 s, up to 12 tries (~24 s)
# Recommended production gate: poll `axe displays --udid $U`, then `describe-ui`,
# every 2 s for up to 60 s total; on timeout fail the stage (see phase 38).
axe record-video --udid $U --fps 15 --output rec-$i.mp4 &   # stopped with kill -INT
axe batch --udid $U --file flow.txt
ffprobe -v error -show_entries format=duration -of csv=p=0 rec-$i.mp4
vm_stat; sysctl -n kern.memorystatus_vm_pressure_level vm.swapusage; top -l 2 -n 0 -s 1
xcrun simctl shutdown $U; xcrun simctl delete $U    # in an EXIT trap, matching polaris-spike-*
```

`flow.txt` (one step per line, no `--udid`):
- `tap --label General`
- two vertical swipes
- an edge swipe back
- `tap -x 220 -y 904` (the search field)
- `type 'wallpaper'`
- `tap -x 220 -y 250`
- `sleep` steps in between

## Caveats

- **Logged-out GUI session:** not tested. Assume a GUI login session is required.
- **Background load:** the measurements were taken alongside other agents' `go test`. On a quiet machine, N=4 may be comfortable. Re-measure before raising the default.
- **One sample per N:** each N ran once with the gate. Without the gate, N=1 ran twice (both passed) and N=2 ran twice (both failed on the first session). This is not statistically robust.
- **Workload:** Settings is a light app. A real app under test will use more RAM per clone.
- **Machine baseline:** an already-booted `manual-mihon` simulator was running throughout and counts in the baseline.
- **Abort hook untested:** the critical-pressure abort hook never fired.
- **Swap after N=6:** swap stayed inflated after N=6 (36.9 GB at the abort, 9.8 GB about 10 minutes after cleanup).

See also [[archive/plans/120-delivery-model/overview]]
