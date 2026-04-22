## Tests (go test)

**FAILED:** 3 failed, 3 passed, 1 skipped.

### Failures

| Test | Location | Message |
|---|---|---|
| `example.com/calc/broken` | `broken/broken_test.go:6` | cannot use "not a number" (untyped string constant) as int value in variable declaration |
| `example.com/calc/calc.TestSub/positive` | `calc/calc_test.go:14` | Sub(5, 3) = 3, want 2 |
| `example.com/calc/panics.TestPanics` | `panics/panics_test.go:7` | panic: assignment to entry in nil map [recovered, repanicked] |

### Summary

| Passed | Failed | Skipped | Duration | Coverage | Coverage change |
|---:|---:|---:|---:|---:|---:|
| 3 | 3 | 1 | 0.38 s | 50% | n/a |

