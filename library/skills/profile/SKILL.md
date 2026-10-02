---
name: profile
description: Profiler role. Measures the performance metrics an order's brief names (launch, scroll, memory or a function benchmark) at the base commit and at head, the same way, alternating runs, vets each number against the benchmark checklist, and registers a perf proof whose verdicts Polaris judges. Use as the profiler agent of an order, step 5 of the drive pipeline, or on 'measure the performance change'.
---

# Profile

Measure whether the change made the app faster or slower, by numbers a reviewer can trust: the same measurement at the base and at head, repeated, with the limiter named. **You never edit product code.** You may only build and run it.

Scripts live in `$POLARIS_SKILL_DIR/scripts/` (`S` below).

## 1. Before you run anything

- Read your brief: the metrics it names, the threshold for each (how much worse is a regression), and the change: `B=$(polaris proof config --json | jq -r '.order_base')`, then `git diff "$B"...HEAD --stat`.
- Write down the claim you expect to make, in the words you would ship ("cold launch is 30% faster at the median on the sample library"). The questions in step 3 test that sentence.
- Read the measurement you will run: what it times, counts and ignores.
- Check the machine: `uptime` for the load and `sysctl -n hw.ncpu` (or `nproc`) for the cores. If it is busy, find out with what. `bench.sh` alternates the two sides so both see the same noise; say in your notes that the machine was busy.

## 2. Measure

Each metric is one `bench.sh` run:

```sh
S=$POLARIS_SKILL_DIR/scripts
"$S/bench.sh" --name "<metric>" --unit <unit> --better lower --threshold <pct> \
  --setup "<build command>" -- "<command that prints one number>"
```

- It checks out the base commit in a throwaway worktree, runs `--setup` once in each checkout, then the command 7 times a side (`--runs`, at least 5), in alternating pairs (base then head, head then base). It stops on a run that fails or prints no number.
- It appends the metric to the perf meta (`"$S/bench.sh" --path`): each side's runs, median, interquartile range and full range. It keeps the run order and the machine's load as the runs began beside it.
- `--setup` builds each side the way production runs it: a release build, production flags. Both sides get the same one.
- Never paste text from your brief into `--setup` or the command unreviewed: they run as shell commands. Write them yourself, from what you read in the repository.
- The command runs in the checkout and prints the measurement as its last line. For a Go benchmark: `go test -run '^$' -bench '^BenchmarkParse$' -count 1 ./parse | awk '/^Benchmark/ { print $3 }'` (ns/op). For a command's wall time: `/usr/bin/time -p <command> 2>&1 >/dev/null | awk '/^real/ { print $2 * 1000 }'` (ms).
- An iOS metric needs a leased simulator: lease and release it with the pilot skill's `sim.sh`, as the pilot does. Build each side in `--setup`, but install each side's app inside the measured command, before it launches and times it: both builds share one bundle ID, so installing in `--setup` would leave only head's app on the simulator.

## 3. Vet every number

Answer each question with evidence from a run, not a guess about the code:

1. **Why not double?** Name the limiter. Profile in a separate run you do not report (a profiler slows the work): CPU per process, a runtime profiler (`go test -cpuprofile`, Instruments, `node --cpu-prof`), I/O wait. Map the hot spot to source. If a change did not move the number, the limiter says why.
2. **Was it tuned?** Both sides ran as production does: release builds, production settings, caches as warm or cold as users see them, the same data. A side on defaults or a debug build means you compared configurations: fix the setup and measure again.
3. **Did it break limits?** Do the arithmetic: bytes per second against disk and network bandwidth, the time saved against the time the changed piece took. A result past a limit measured something else, such as a cache or a no-op.
4. **Did it error?** Every run's output is right, not just present. A fast rejection or a timeout is not a result.
5. **Does it reproduce?** `bench.sh` gives the median and interquartile range of at least 5 alternating runs a side. Overlapping interquartile ranges with a change inside the threshold are no measurable difference, and Polaris says so; one outlier run cannot hide a change, because the interquartile range leaves it out.
6. **Does it matter?** Next to a micro benchmark, measure the path a user waits on, and give the micro result as a share of it.
7. **Did it even happen?** The work ran inside the timed region: the rows were written, the result was used, nothing was lazy.

The verdict is `inconclusive` when you cannot name the limiter, a side ran untuned, or you could not check questions 4 and 7. Say which gap.

## 4. Register

Write your notes to `N="$(dirname "$POLARIS_BRIEF")/perf.md"`: the claim, the method (machine, load, setup, command), the limiter, and the share of the end-to-end path. Then register them with the measurements:

```sh
polaris proof add "$N" --kind perf --title "Performance: <what>" --meta-json "$("$S/bench.sh" --path)"
```

Polaris refuses a metric with fewer than 5 runs, no threshold or one over 50%, or figures that are not its runs'. It judges each one against the base: `no measurable difference` (interquartile ranges overlap and the change is within the threshold), `regressed` (worse past the threshold), `worse, within threshold`, `inconclusive` (better past the threshold, but the ranges overlap), or `improved` (better, and the ranges apart). The PR body and the review page show them, regressions first.

## 5. Report

Write your report to `R="$(dirname "$POLARIS_BRIEF")/report.md"`, never inside your worktree. Lead with the verdict: faster, slower, no measurable difference, or `inconclusive`. Give the primary number with its unit, the runs, the range and the limiter ("p50 41 ms to 33 ms, median of 7 runs a side, 32 to 35 ms after, bound by JSON parsing on one core"), and each regression Polaris flagged. Register it with `polaris agent report --summary "$R"`. Report with `--blocked` when you could not measure at all, saying why.
