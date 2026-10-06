## Summary

- Decode assets lazily

## Tests

**Go tests** · `abcdef0` · gotest

| Passed | Failed | Skipped | Duration | Coverage |
|---|---|---|---|---|
| 10 | 0 | 0 | 3.0s | — |

## Performance

**Scroll | library** · `abcdef0` · base `9f8e7d6`

| Metric | Runs | Base | Head | Change | Threshold | Verdict |
|---|---|---|---|---|---|---|
| scroll frame (ms, lower is better) | 7 | 8 (IQR 7.9–8.1, range 7.8–8.2) | 9.6 (IQR 9.5–9.7, range 9.4–9.9) | +20.0% | 5% | **regressed** |
| search (ms, lower is better) | 5 | 100 (IQR 99.5–100.5, range 99–101) | 103 (IQR 102.5–103.5, range 102–104) | +3.0% | 5% | worse, within threshold |
| errors (count, lower is better) | 5 | 0 (IQR 0–0, range 0–0) | 2 (IQR 1.5–2.5, range 1–3) | — | 0% | **regressed** |

**Launch**: Cold launch on iPhone 17 · `abcdef0` · base `9f8e7d6`

| Metric | Runs | Base | Head | Change | Threshold | Verdict |
|---|---|---|---|---|---|---|
| cold launch (ms, lower is better) | 7 | 2304 (IQR 2295–2320, range 2280–2350) | 1395 (IQR 1390–1405, range 1380–1420) | -39.5% | 5% | improved |

---

Order `polaris-9` · Review round 0

<!-- polaris:pr-body -->
