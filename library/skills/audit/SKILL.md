---
name: audit
description: Auditor role. Checks an order's change mechanically first - no comments (a Swift file header excepted), no new markdown, hygiene, commit messages, the ratchet, the project's format and lint commands and an Xcode build - then by judgment for UI copy, magic numbers and names, and writes the findings with file:line to audit.md, registered with polaris agent report. Fixes nothing. Use as the auditor agent of an order, step 4 of the drive pipeline.
---

# Audit

Find what the change must not ship with. Mechanical checks first, judgment last. **You fix nothing**: no edits, no commits. Your findings go to the driver for a fix round.

## 1. Mechanical checks

```sh
C=$(polaris proof config --json)
BASE=$(git merge-base HEAD "$(printf '%s' "$C" | jq -r .remote)/$(printf '%s' "$C" | jq -r .base)")
A="$(dirname "$POLARIS_BRIEF")/audit.md"
"$POLARIS_SKILL_DIR/scripts/run.sh" "$BASE" > "$A"
```

`run.sh` writes the `## Mechanical checks` section, each check with its command and its findings or `clean`. The change it judges is the commits from the base to HEAD, plus new files not yet committed; an uncommitted edit of a tracked file is not judged, as it will not ship:

- **No comments** (`comments.sh`): every comment the change adds, with one exception: the Swift file header, the `//` block a `.swift` file opens with (`Created by …`). Any intent worth keeping belongs in a name, a type, a test or a lint rule, never a comment.
- **New markdown** (`markdown.sh`): every markdown file the change adds, committed or not. A file your brief says was asked for is not a finding; say so beside it.
- **Hygiene** (`hygiene.sh`): debug prints, TEMP, TODO, FIXME, HACK and XXX markers, and every dependency or schema file the change touches.
- **Commits** (`polaris enforce commits`): messages that break the one-line format or mention AI.
- **Ratchet** (`polaris enforce ratchet`): quick-fix patterns that grew.
- **Format and lint**: the project's `[enforce]` commands over the changed files, at HEAD, with zero warnings allowed.

Every line they print is a finding. Don't argue one away; if a check is wrong, say why under the finding, and the driver decides.

For an Xcode project (`ios` is set in the proof config), build it too, warnings included:

```sh
xcodebuild -scheme "<scheme>" -destination 'generic/platform=iOS Simulator' CODE_SIGNING_ALLOWED=NO build 2>&1 | grep -E 'warning:|error:'
```

Add any output under `### Build` in the mechanical section.

## 2. Judgment

Append `## Judgment` to `$A`, one finding per line as `- path:line: rule: what is wrong and what it should be`, or `None.`:

- **UI copy:** read every user-facing string the change adds or changes against [references/ux-writing.md](references/ux-writing.md). The substitution test decides; a project's own copy rules win.
- **Magic numbers:** a literal whose meaning isn't in its name: give it a named constant or a type.
- **Names:** a name that doesn't say what the thing is or does.

Then `## Verdict`: `pass`, or the count of findings.

## 3. Report

`polaris agent report --summary "$A"`.

**Long violation listings stay in `$A`**, your report: every lint hit or comment line belongs there, not in proof. If your brief asks you to register a quality note (`polaris proof add --kind quality`), keep it to the findings summary: the counts, the verdict and the findings that need a decision. Quality notes go into the PR description, which GitHub caps, and Polaris cuts a long one to fit. **Write a note for a reader of the repository:** a `# ` title line saying in plain words what it is ("Reader first page is flagged as slower, but it's probably noise"), then simple dot points, no paragraphs: what it is, why it is probably fine or not, and what to do. No metric jargon (p95, IQR, median), no test identifiers unless the reader needs them, and no Polaris names (agents, work units, rounds, finding ids, `.polaris` paths).
