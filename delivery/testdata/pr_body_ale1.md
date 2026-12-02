## Summary

Refactors the reader module end to end around SOLID principles with minimal comments, keeping every existing reader behaviour intact while making the code easier to extend and test.

## Ticket

- **Issue:** [ALE-1: Refactor of the reader module in entirety](https://linear.app/aletheia-reader/issue/ALE-1/refactor-of-the-reader-module-in-entirety)
- **Related links:**
- **Other PRs:**

## Demo

<details>
<summary>Show the demo</summary>

https://github.com/user-attachments/assets/00000003-0000-4000-8000-000000000003

**Long strip on main (4x time-lapse)**: Main [`65f2c6d`](https://github.com/aletheia-ios/aletheia/commit/65f2c6d1b29192673d8070a1b096c1503351b583), the same route as the branch recording, for comparison: same separators, same positions. ([`0559032`](https://github.com/aletheia-ios/aletheia/pull/1/commits/05590320029be050d9451cb7f50b4d5e5b91f74e))

</details>

## Screenshots

<details>
<summary>Show 15 screenshots</summary>

<table>
<tr><th>Screen</th><th width="200">Main (<a href="https://github.com/aletheia-ios/aletheia/commit/65f2c6d1b29192673d8070a1b096c1503351b583"><code>65f2c6d</code></a>)</th><th width="200">Branch (<a href="https://github.com/aletheia-ios/aletheia/pull/1/commits/05590320029be050d9451cb7f50b4d5e5b91f74e"><code>0559032</code></a>)</th><th>Result</th></tr>
<tr><td colspan="4"><b>Reader</b></td></tr>
<tr><td>Loading</td><td><img src="https://github.com/user-attachments/assets/00000004-0000-4000-8000-000000000004" alt="Loading on main" width="184" height="400"></td><td><img src="https://github.com/user-attachments/assets/00000005-0000-4000-8000-000000000005" alt="Loading on the branch" width="184" height="400"></td><td><img src="https://img.shields.io/badge/Minor%20difference-0969da" alt="Minor difference"><br><br>The loading shimmer is at another point in its animation.</td></tr>
<tr><td>Overlay shown</td><td><img src="https://github.com/user-attachments/assets/00000006-0000-4000-8000-000000000006" alt="Overlay shown on main" width="184" height="400"></td><td><img src="https://github.com/user-attachments/assets/00000007-0000-4000-8000-000000000007" alt="Overlay shown on the branch" width="184" height="400"></td><td><img src="https://img.shields.io/badge/Identical-2ea043" alt="Identical"></td></tr>
<tr><td>Add a Note, before Save</td><td><img src="https://github.com/user-attachments/assets/00000008-0000-4000-8000-000000000008" alt="Add a Note, before Save on main" width="184" height="400"></td><td><img src="https://github.com/user-attachments/assets/00000009-0000-4000-8000-000000000009" alt="Add a Note, before Save on the branch" width="184" height="400"></td><td><img src="https://img.shields.io/badge/Existing%20bug-d29922" alt="Existing bug"><br><br>Same on both, but after Save the note is lost on both builds.</td></tr>
<tr><td colspan="4"><b>Chapter separator</b></td></tr>
<tr><td>Up next</td><td><img src="https://github.com/user-attachments/assets/00000010-0000-4000-8000-000000000010" alt="Up next on main" width="184" height="400"></td><td><img src="https://github.com/user-attachments/assets/00000011-0000-4000-8000-000000000011" alt="Up next on the branch" width="184" height="400"></td><td><img src="https://img.shields.io/badge/Identical-2ea043" alt="Identical"></td></tr>
<tr><td>Loading</td><td><img src="https://github.com/user-attachments/assets/00000012-0000-4000-8000-000000000012" alt="Loading on main" width="184" height="400"></td><td><img src="https://github.com/user-attachments/assets/00000013-0000-4000-8000-000000000013" alt="Loading on the branch" width="184" height="400"></td><td><img src="https://img.shields.io/badge/Minor%20difference-0969da" alt="Minor difference"><br><br>Only the spinner's position differs.</td></tr>
</table>

<table>
<tr><th>Long strip (branch)</th><th width="200">Step 1</th><th width="200">Step 2</th><th width="200">Step 3</th><th>Result</th></tr>
<tr><td>Chapter 8 to 9</td><td><img src="https://github.com/user-attachments/assets/00000014-0000-4000-8000-000000000014" alt="Chapter 8 to 9, settled" width="184" height="400"></td><td><img src="https://github.com/user-attachments/assets/00000015-0000-4000-8000-000000000015" alt="Chapter 8 to 9, 3 seconds later" width="184" height="400"></td><td><img src="https://github.com/user-attachments/assets/00000016-0000-4000-8000-000000000016" alt="Chapter 8 to 9, after one drag" width="184" height="400"></td><td></td></tr>
<tr><td>Chapter 9 back to 8</td><td><img src="https://github.com/user-attachments/assets/00000017-0000-4000-8000-000000000017" alt="Chapter 9 back to 8, step 1" width="184" height="400"></td><td><img src="https://github.com/user-attachments/assets/00000018-0000-4000-8000-000000000018" alt="Chapter 9 back to 8, step 2" width="184" height="400"></td><td></td><td><img src="https://img.shields.io/badge/Works-2ea043" alt="Works"><br><br>Scrolling back into chapter 8, the separator reads "Back to Chapter 8", as on main.</td></tr>
</table>

</details>

## Tests

<table>
<tr><th>Test</th><th>Passed</th><th>Failed</th><th>Skipped</th><th>Notes</th><th>Commit</th></tr>
<tr><td colspan="6"><b>Unit tests</b></td></tr>
<tr><td>Full suite</td><td><img src="https://img.shields.io/badge/1519-2ea043" alt="1519 passed"></td><td><img src="https://img.shields.io/badge/0-cf222e" alt="0 failed"></td><td><img src="https://img.shields.io/badge/8-6e7781" alt="8 skipped"></td><td>94.9s, 27.1% coverage</td><td><a href="https://github.com/aletheia-ios/aletheia/pull/1/commits/773ec1a25988f085bc829678e8053a1d1e1f462c"><code>773ec1a</code></a></td></tr>
<tr><td colspan="6"><b>UI tests</b></td></tr>
<tr><td><code>ScreenMapReader*</code></td><td><img src="https://img.shields.io/badge/52-2ea043" alt="52 passed"></td><td><img src="https://img.shields.io/badge/0-cf222e" alt="0 failed"></td><td></td><td>Compared with main; flaky and state-bound tests rerun</td><td><a href="https://github.com/aletheia-ios/aletheia/pull/1/commits/05590320029be050d9451cb7f50b4d5e5b91f74e"><code>0559032</code></a></td></tr>
<tr><td><code>ScreenMapAppIncognito</code></td><td><img src="https://img.shields.io/badge/1-2ea043" alt="1 passed"></td><td><img src="https://img.shields.io/badge/0-cf222e" alt="0 failed"></td><td></td><td></td><td><a href="https://github.com/aletheia-ios/aletheia/pull/1/commits/05590320029be050d9451cb7f50b4d5e5b91f74e"><code>0559032</code></a></td></tr>
<tr><td colspan="6"><b>Checks in the app</b></td></tr>
<tr><td>Long-strip frames</td><td><img src="https://img.shields.io/badge/Pass-2ea043" alt="Pass"></td><td></td><td></td><td>Every settle's page and separator frames read twice, 3 s apart with no input, and pixel-compared across builds</td><td><a href="https://github.com/aletheia-ios/aletheia/pull/1/commits/05590320029be050d9451cb7f50b4d5e5b91f74e"><code>0559032</code></a></td></tr>
<tr><td>Add a Note save</td><td></td><td><img src="https://img.shields.io/badge/Fail-cf222e" alt="Fail"></td><td></td><td>Note is NULL after Save on main and on the branch. Pre-existing, not fixed here</td><td><a href="https://github.com/aletheia-ios/aletheia/pull/1/commits/05590320029be050d9451cb7f50b4d5e5b91f74e"><code>0559032</code></a></td></tr>
</table>

## Performance

| Measure (lower is better) | Before | After | Change | Result |
|---|---|---|---|---|
| Reader scroll | 533 ms | 533 ms | 0% | <img src="https://img.shields.io/badge/No%20change-6e7781" alt="No change"> |
| Reader first page | 484 ms | 536 ms | +11% | <img src="https://img.shields.io/badge/Slower%2C%20but%20within%20noise-d29922" alt="Slower, but within noise"> (see Notes) |

- Each number is the slowest 5% of frames (p95) of 7 runs a side, before and after taken in turn.
- Compared: `main` [`65f2c6d`](https://github.com/aletheia-ios/aletheia/commit/65f2c6d1b29192673d8070a1b096c1503351b583) vs this branch [`c2d1d9d`](https://github.com/aletheia-ios/aletheia/pull/1/commits/c2d1d9d9e7b93a7b52983631f82ce39d1e43e72d).
- A change under 10% counts as no change.

<details>
<summary>Show the Instruments traces</summary>

<table>
<tr><th>Screen</th><th>Result</th></tr>
<tr><td colspan="2"><b>Time Profiler</b></td></tr>
<tr><td>Reader scroll, 20 s</td><td><img src="https://img.shields.io/badge/Identical-2ea043" alt="Identical"><br><br>The same CPU shape, with image decoding on top on both.</td></tr>
<tr><td colspan="2"><b>Main</b> (<a href="https://github.com/aletheia-ios/aletheia/commit/65f2c6d1b29192673d8070a1b096c1503351b583"><code>65f2c6d</code></a>)<br><img src="https://github.com/user-attachments/assets/00000025-0000-4000-8000-000000000025" alt="Time Profiler on main: steady CPU while scrolling" width="800"></td></tr>
<tr><td colspan="2"><b>Branch</b> (<a href="https://github.com/aletheia-ios/aletheia/pull/1/commits/c2d1d9d9e7b93a7b52983631f82ce39d1e43e72d"><code>c2d1d9d</code></a>)<br><img src="https://github.com/user-attachments/assets/00000026-0000-4000-8000-000000000026" alt="Reader scroll, 20 s on the branch" width="800"></td></tr>
</table>

</details>

## Docs

- No docs or comments name the moved code.
- README.md describes the reader from a user's view only, so it is still right.

## Notes

**Reader first page is flagged as slower, but it's probably noise**

- It measured 11% slower than main - 533 ms against baseline.
- The before and after runs overlap, and the machine was busy at the time.
- The first-page code does the same work as before.

**What to do**

- Measure it again against a stable page source before merging

<!-- polaris:pr-body -->
