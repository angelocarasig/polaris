# Notices

Some skills here adapt skills from other projects. Those in `official/` are copied unchanged from the projects that publish them.

## AXe

`official/axe` is the official AXe skill, written by Cameron Cooke and bundled with the AXe CLI v2.2.0 (https://github.com/cameroncooke/AXe). It was installed with `axe init --dest library/skills/official`; run that again with `--force` to update it after upgrading AXe. AXe is licensed under the GNU General Public License v3.0.

## Playwright CLI

`official/playwright-cli` is the official Playwright CLI skill from Microsoft, bundled with `@playwright/cli` v0.1.24 (https://github.com/microsoft/playwright-cli). It was installed with `playwright-cli install --skills claude` and copied from `.claude/skills/playwright-cli`; do that again to update it after upgrading the CLI. The Playwright CLI is licensed under the Apache License 2.0.

## pstack

pstack is at https://github.com/cursor/plugins/tree/main/pstack. Adapted from it:

- `drive`: the `swarm` and `poteto-mode` playbooks
- `gather`: `blast-radius`, `how` and `why`
- `review-design`: `architect`, `interrogate`, `statechart` and `blast-radius`
- `audit`: `no-comments` and its Comment Sicko agent
- `chronicle`: `correct` (the ladder from architecture to prose, a lint error naming the fix, each check proved on a real past mistake, and new occurrences blocked before old ones are cleaned up)
- `test`: `tdd` and `principle-test-behavior-not-implementation` (the two edits every test is judged against, a test shown to fail before the change, and no new test over a bad one)
- `profile`: `benchmark-checklist` (the claim written first, its seven questions, alternating runs with medians and ranges, and an `inconclusive` verdict)
- `pilot`: `create-verification-skill` and `maintain-verification-skill` (the doctor check, the evidence rules, the feature map as the route and the source of truth that a UI change keeps current, and map drift told apart from a regression)

MIT License

Copyright (c) 2026 Lauren Tan

Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"), to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

## cardea

Adapted from cardea:

- `review-design`: the `panel` skill and its `panel-ux-designer`, `panel-average-chud` and `panel-power-user` agents, as `references/panel-*.md` (the average chud is the average user here)
- `audit`: `comment-audit` and `ux-writing`, the latter as `references/ux-writing.md`

MIT License

Copyright (c) 2026 yuzuholic

Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"), to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
