## Tests (JUnit)

**FAILED:** 2 failed, 3 passed, 1 skipped.

### Failures

| Test | Location | Message |
|---|---|---|
| `cart > totals \| rounds to cents` | `src/cart.test.ts:27` | expected 10.005 to be 10.01 // Object.is equality |
| `Checkout submits the order` | `src/checkout.test.tsx:18` | TypeError: Cannot read properties of undefined (reading 'id') |

### Summary

| Passed | Failed | Skipped | Duration | Coverage | Coverage change |
|---:|---:|---:|---:|---:|---:|
| 3 | 2 | 1 | 2.35 s | 82.08% | +1.58 |

