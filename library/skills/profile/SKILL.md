---
name: profile
description: Profiler role. Measures the performance metrics an order's brief names (launch, scroll, memory or a function benchmark) at the base commit and at head, the same way, alternating runs, vets each number against the benchmark checklist, and registers a perf proof whose verdicts Polaris judges. Use as the profiler agent of an order, step 5 of the drive pipeline, or on 'measure the performance change'.
---

# Profile

Measure whether the change made the app faster or slower, by numbers a reviewer can trust: the same measurement at the base and at head, repeated, with the limiter named. **You never edit product code.** You may only build and run it.

Scripts live in `$POLARIS_SKILL_DIR/scripts/` (`S` below).

**Long commands and waiting.** No foreground command runs over 8 minutes. A `bench.sh` run, a build or anything else that may take longer runs as a job: `polaris job run --name <name> -- <command>`, then `polaris job wait <name>` as one Bash call with `timeout: 600000`, again while it exits 3 (still running). It prints the end of the output and exits 0 when the job succeeded. **Never `sleep` to wait** for a job, a lease or a log. Your own logs and temp files go in `$POLARIS_SCRATCH`, never in `/tmp`.

## 1. Before you run anything

- Read your brief: the metrics it names, the threshold for each (how much worse is a regression), and the change: `B=$(polaris proof config --json | jq -r '.order_base')`, then `git diff "$B"...HEAD --stat`.
- Write down the claim you expect to make, in the words you would ship ("cold launch is 30% faster at the median on the sample library"). The questions in step 3 test that sentence.
- Read the measurement you will run: what it times, counts and ignores.
- Check the machine: `uptime` for the load and `sysctl -n hw.ncpu` (or `nproc`) for the cores. If it is busy, find out with what (`ps -Ao pcpu,comm -r | head`): another agent's build, test run or simulator capture. **Measure alone:** take the machine with an exclusive lease for the measuring itself, `SIM_EXCLUSIVE=1 sim.sh up` (`polaris sim acquire --wait --exclusive`): it is granted once no other simulator is leased, by any order, and none is granted while you hold it. Build first, without a lease (`-destination 'generic/platform=iOS Simulator'`), take the exclusive lease only to install and measure, and release it (`sim.sh down`) the moment the samples are in. A build or test outside the simulator pool can still run: check `uptime` before each metric and record what ran.

## 2. Measure

Each metric is one `bench.sh` run, as a job:

```sh
S=$POLARIS_SKILL_DIR/scripts
polaris job run --name bench-<metric> -- "$S/bench.sh" --name "<metric>" --unit <unit> --better lower --threshold <pct> \
  --label "<plain name>" --statistic "<what each number is>" \
  --setup "<build command>" -- "<command that prints one number>"
polaris job wait bench-<metric>
```

- `--label` is required: the metric's name as the PR body shows it, in plain words for a reader of the repository: "Reader first page", not "reader_first_page_p95 (ms)". `--statistic` says once, in plain words, what each run's number is, such as "Slowest 5% of frames (p95)"; the PR body prints it under its performance table.

- It checks out the base commit in a throwaway worktree, runs `--setup` once in each checkout, then the command 7 times a side (`--runs`, at least 5), **interleaved** in alternating pairs (base then head, head then base), so contention hits both sides alike. Never measure one side's runs and then the other's. It stops on a run that fails or prints no number.
- It appends the metric to the perf meta (`"$S/bench.sh" --path`): each side's runs, median, interquartile range and full range. Beside it, in `raw/<metric>.json`, it keeps the run order and **each sample's 1-minute load**, and flags each sample taken with the load over the core count (`high_load`), warning `N of M samples ran with the 1-minute load over ...`. **A flagged sample means a contended machine:** find what ran, wait until it is quiet and measure again. Report the flagged count with the metric when you cannot.
- `--setup` builds each side the way production runs it: a release build, production flags. Both sides get the same one.
- **Another revision outside `bench.sh`** (a base build of your own, a trace at another commit): never `git worktree`, which Polaris refuses in your commands. Export it, `git archive <sha> | tar -x -C "$POLARIS_SCRATCH/src-<sha>"` (after `mkdir -p` of that folder), and build that folder as a job.
- Never paste text from your brief into `--setup` or the command unreviewed: they run as shell commands. Write them yourself, from what you read in the repository.
- The command runs in the checkout and prints the measurement as its last line. For a Go benchmark: `go test -run '^$' -bench '^BenchmarkParse$' -count 1 ./parse | awk '/^Benchmark/ { print $3 }'` (ns/op). For a command's wall time: `/usr/bin/time -p <command> 2>&1 >/dev/null | awk '/^real/ { print $2 * 1000 }'` (ms).
- An iOS metric needs a leased simulator: lease it exclusively with the pilot skill's `sim.sh` (`SIM_EXCLUSIVE=1 sim.sh up`, which exits 3 while still queued: run it again) and release it with `sim.sh down`. Build each side in `--setup`, but install each side's app inside the measured command, before it launches and times it: both builds share one bundle ID, so installing in `--setup` would leave only head's app on the simulator.

## 3. Vet every number

Answer each question with evidence from a run, not a guess about the code:

1. **Why not double?** Name the limiter. Profile in a separate run you do not report (a profiler slows the work): CPU per process, a runtime profiler (`go test -cpuprofile`, Instruments, `node --cpu-prof`), I/O wait. Map the hot spot to source. If a change did not move the number, the limiter says why.
2. **Was it tuned?** Both sides ran as production does: release builds, production settings, caches as warm or cold as users see them, the same data. A side on defaults or a debug build means you compared configurations: fix the setup and measure again.
3. **Did it break limits?** Do the arithmetic: bytes per second against disk and network bandwidth, the time saved against the time the changed piece took. A result past a limit measured something else, such as a cache or a no-op.
4. **Did it error?** Every run's output is right, not just present. A fast rejection or a timeout is not a result.
5. **Does it reproduce?** `bench.sh` gives the median and interquartile range of at least 5 alternating runs a side. Overlapping interquartile ranges with a change inside the threshold are no measurable difference, and Polaris says so; one outlier run cannot hide a change, because the interquartile range leaves it out.
6. **Does it matter?** Next to a micro benchmark, measure the path a user waits on, and give the micro result as a share of it.
7. **Did it even happen?** The work ran inside the timed region: the rows were written, the result was used, nothing was lazy.

The verdict is `inconclusive` when you cannot name the limiter, a side ran untuned, more than one sample a side ran under high load, or you could not check questions 4 and 7. Say which gap.

## 4. Show what Instruments showed

**For each metric you measured with an Instruments template, capture one base/head pair** of the clearest screen: the trace at the base commit and the trace at head, of the same screen with the same template. The PR body's Performance section shows them side by side under its table. With **Time Profiler, record the same duration on both sides** (`xctrace record --time-limit 20s` each), so the timelines compare.

Capture **after measuring, with the exclusive lease already released** (`sim.sh down`): capturing reads the saved traces and needs no simulator.

```sh
mkdir -p "$POLARIS_SCRATCH/traces"
"$S/instruments-shot.sh" <base>.trace "$POLARIS_SCRATCH/traces/<screen>-main.png"
"$S/instruments-shot.sh" <head>.trace "$POLARIS_SCRATCH/traces/<screen>-branch.png"
"$S/register-traces.sh" --screen "<screen, in plain words>" --group "<template, such as Time Profiler>" \
  --main "$POLARIS_SCRATCH/traces/<screen>-main.png" --branch "$POLARIS_SCRATCH/traces/<screen>-branch.png" \
  --result <identical|minor-difference|changed|...> --note "<one sentence on what differs>" \
  --main-commit <sha the base trace was recorded at> --branch-commit <sha the branch trace was recorded at>
```

- `instruments-shot.sh` opens the trace in Instruments in the background, sizes the window, zooms the timeline to fit and captures the window. Its trace's file name is the window's title in the shot, so name traces for what they hold (`hero-main.trace`, `hero-branch.trace`).
- **A capture is optional proof.** When `instruments-shot.sh` exits non-zero (no Screen Recording permission, a locked session, a window that never appeared), say so in `perf.md` and go on without it. It warns, but still captures, when it could not zoom to fit.
- **Pass both `--main-commit` and `--branch-commit`**: the commits each trace was recorded at, which the PR links beside each capture. `--main-commit` defaults to the order's base and `--branch-commit` to your worktree's HEAD, which is wrong for a trace you recorded at an earlier head; never leave it to the default then, and never name the commit only in the note.

## 5. Register

Write your notes to `N="$(dirname "$POLARIS_BRIEF")/perf.md"`: the claim, the method (machine, setup, command, the load range over the samples and how many were flagged, and what else ran), the limiter, and the share of the end-to-end path. Then register them with the measurements:

```sh
polaris proof add "$N" --kind perf --title "Performance: <what>" --meta-json "$("$S/bench.sh" --path)"
```

Polaris refuses a metric with fewer than 5 runs, no threshold or one over 50%, or figures that are not its runs'. It judges each one against the base: `no measurable difference` (interquartile ranges overlap and the change is within the threshold), `regressed` (worse past the threshold), `worse, within threshold`, `inconclusive` (better past the threshold, but the ranges overlap), or `improved` (better, and the ranges apart). The PR body and the review page show them, regressions first.

## 6. Report

Write your report to `R="$(dirname "$POLARIS_BRIEF")/report.md"`, never inside your worktree. Lead with the verdict: faster, slower, no measurable difference, or `inconclusive`. Give the primary number with its unit, the runs, the range and the limiter ("p50 41 ms to 33 ms, median of 7 runs a side, 32 to 35 ms after, bound by JSON parsing on one core"), and each regression Polaris flagged. Register it with `polaris agent report --summary "$R"`. Report with `--blocked` when you could not measure at all, saying why.
