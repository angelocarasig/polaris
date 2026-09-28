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
| scroll frame (ms, lower is better) | 7 | 8 (7.8–8.2) | 9.6 (9.4–9.9) | +20.0% | 5% | **regressed** |
| search (ms, lower is better) | 5 | 100 (99–101) | 103 (102–104) | +3.0% | 5% | worse, within threshold |
| errors (count, lower is better) | 5 | 0 (0–0) | 2 (1–3) | — | 0% | **regressed** |

**Launch**: Cold launch on iPhone 17 · `abcdef0` · base `9f8e7d6`

| Metric | Runs | Base | Head | Change | Threshold | Verdict |
|---|---|---|---|---|---|---|
| cold launch (ms, lower is better) | 7 | 2304 (2280–2350) | 1395 (1380–1420) | -39.5% | 5% | improved |

---

Order `polaris-9` · Review round 0

<!-- polaris:pr-body -->
