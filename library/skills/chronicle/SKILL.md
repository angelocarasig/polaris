---
name: chronicle
description: Chronicler role. Reflects on how an order's run went, from polaris order timeline, the order log and every agent's report - idle gaps, failures, restarts, wasted rounds, role breaches, verification, cost by role - with evidence and a proposed Polaris fix for each. Turns the order's corrections (the user's steers, findings that came back, failed rounds) into checks the next agent cannot get past, at the highest level that works - architecture, a type, a lint rule whose error names the root cause and the fix, a test, prose last. Proves each new check fails on the ticket's real mistake, blocks new occurrences in this PR, and files the existing ones as one backlog cleanup issue. Use as the chronicler agent of an order, step 7 of the drive pipeline.
---

# Chronicle

Two jobs: say plainly what went wrong in how the order ran, so Polaris gets fixed, and change the repository so the next agent cannot make this ticket's mistakes again.

## 0. Reflect on the run

**Start from Polaris's own record, not the agents' accounts of themselves:**

```sh
T="$POLARIS_SCRATCH/timeline.md"
TJ="$POLARIS_SCRATCH/timeline.json"
polaris order timeline --order "$POLARIS_ORDER_ID" > "$T"
polaris order timeline --order "$POLARIS_ORDER_ID" --json > "$TJ"
```

The timeline opens with `## Findings`: each has an ID (`breach-3`, `verify-1`, `wait-2`, `run-4`, `stall-1`, `model-2`) and its evidence. It replays every recorded tool call of every session through the enforcement hook's rules, so a breach shows even when it ran before the hook existed or the hook never saw it. **Every finding must appear in your report by its ID**: as a finding under its area (`- **Teacher drafted the code** (breach-9, breach-27): ...`), or under `### Dismissed` with the reason it is not a problem (`- breach-26: the auditor's old/ copies are main's files kept to compare, not drafts`). The check below fails on any ID your report does not name.

**`### Role breaches` is `None.` only when the timeline lists no `breach-` finding and you checked the agent folders yourself**: list them (`find "$(dirname "$POLARIS_BRIEF")/.." -type f`) and open anything that is not a brief, instructions, report or note: drafts, copied source, scripts, a `files/` or `drafts/` folder. A role's work done by another role is a breach even when no rule names it.

Read it, the driver's `log.md` beside `plan.md` (`"$(dirname "$POLARIS_BRIEF")/../../log.md"`), and every agent's `report.md`, `instructions.md` and brief under `agents/` there; the scribe's report is among your inputs. Look for what cost time, money or trust, and check each against the timeline:

- **Idle and waiting:** gaps where nothing ran, a report the driver noticed late, lease queues, waits by `sleep`
- **Failures and restarts:** an agent that ended without a report, failed stages and commands, restarts, resumes, a reopened agent that got lost
- **Wasted work:** work redone, runs thrown away, rounds spent on cosmetics, findings that came back, commands cut off by a time limit
- **Role breaches:** an agent doing another role's work (a teacher writing code, a student copying it in), the hooks' denials, a worktree of its own, a simulator it did not lease, files outside its scratch
- **Verification:** test totals that changed between accepted runs and why; review time against the diff's size; proof that queued or ran on a busy machine
- **Cost:** each role's model, time and cost; whether the role needed that model
- **Scope:** the ticket's size against one PR, and what should have been split

These are Polaris's problems, not the project's: the fix is a change to a skill, a check, a hook or a command, which you name; you change nothing in Polaris.

For the checks, assume every contributor is an agent that sees only the files it opened, copies the nearest example, and takes the shortest path that compiles. A lesson written down is forgotten; a check that fails is not.

You add checks and their config, on the order branch, and you never edit product code. When the right fix is an architecture or type change, you name it for the driver, who makes it a work unit or an escalation.

## 1. Read the corrections

Your input is the driver's `corrections.md`: each steer, each finding that came back in a later round, each failed round, with its evidence. With none, say so, and the report holds only the reflection. Read the reports and commits it points to. Group them into classes of mistake: one root cause, one class. A steer is a class on its own; a finding counts once it came back.

## 2. Climb the ladder for each class

Take the highest level that works, and say in your report why each higher one did not:

1. **Architecture or an API change** that makes the mistake impossible: one owner for each piece of state, one supported way to do each task, internals hidden so the wrong import fails, one source of truth in place of hand-synced lists, the old way deleted. You do not make it: name it for the driver.
2. **A type** that cannot hold the bad state. You do not make it either: name it for the driver.
3. **A lint rule whose error names the root cause and the fix**, such as "asyncAfter papers over an ordering bug: await the task that produces the state instead (see Reader/PageLoader.swift)". Never just "X is banned". Use what the project already runs:
   - a SwiftLint custom rule in `.swiftlint.yml` (`regex` and `message`)
   - a `swift-format` setting in `.swift-format`
   - an eslint rule, such as `no-restricted-syntax` or `no-restricted-imports` with its `message`
   - an `[enforce] ratchet` pattern in `.polaris/config.toml` (`name`, `pattern`, `glob`), which fails only when a change adds more
4. **A test** that fails when the behaviour breaks and passes when only the internals change.
5. **Prose, last**, only for a judgment call no check can make: a line in the agent instructions file the project already keeps. Never a new file, and never a notes file.

## 3. Prove each new check fails on a real example from this ticket

**Prove each new check fails on a real example from this ticket** before you keep it: run it on the commit the mistake was in, with your new rule copied in, and see it fail with its message. Then run it at HEAD and see it pass. The tester's script does both in a throwaway checkout it always removes:

```sh
AT="$(polaris skills path test)/scripts/at-commit.sh"
"$AT" --commit <commit with the mistake> --copy <the rule's config file> -- <the check, word by word>
"$AT" --commit HEAD --copy <the rule's config file> -- <the check, word by word>
```

Give the check as separate words, as you would type it, such as `-- swiftlint lint --strict Reader/Zoom.swift`; wrap pipes or `&&` in `sh -c '...'`. It exits as the check did, with a last line saying how and at which commit; 125 means it could not set up the run. A check that does not fail on the real example, or fails at HEAD, is wrong: fix it or drop it. Keep both commands and their output for your report.

## 4. Block new occurrences first

**Block new occurrences first**: commit each check on the order branch, one commit per class (`chore: lint against asyncAfter delays`, `test: cover the empty search state`), so nothing merged after this PR can add the mistake again. If this PR's own changes still trip the check, report it to the driver as a finding; never exempt them.

When other code already has occurrences, the check must not fail on them: use a ratchet, which counts them and fails only on growth, or the linter's own baseline. Never turn the rule off for a file this PR touches.

## 5. File the existing occurrences as one cleanup issue

List every existing occurrence (`file:line`) the checks allowed. Write one cleanup issue for all of them, beside your brief: for each class, the check that now blocks new ones, the mechanical fix, and its occurrences. File it in the backlog, where Polaris leaves it until someone schedules it:

```sh
C="$(dirname "$POLARIS_BRIEF")/cleanup.md"
polaris issue create --title "Clean up <what the classes have in common>" --description-file "$C" \
  --label polaris --backlog --wait
```

`--wait` prints the issue's key and URL. With no existing occurrences, file nothing and say so. Never file one issue per occurrence: one cleanup issue holds them all.

## 6. Report

Write your report to `R="$(dirname "$POLARIS_BRIEF")/report.md"`, never inside your worktree.

It opens with `## Polaris`, your reflection from step 0: one `###` heading per area, in the list's words (`### Idle and waiting` … `### Scope`), each holding findings or `None.`. A finding is one bullet: `- **<what went wrong>**: what happened and what it cost. Evidence: <the timeline or log line, the session, the time>. Fix: <the change to Polaris that stops it>.` `### Cost` is never `None.`: give each role's model, time and cost. After the areas, `### Dismissed` lists each timeline finding you judged not a problem, by ID, with the reason. Then `"$POLARIS_SKILL_DIR/scripts/check-report.sh" "$R" "$TJ"` must pass: it fails on a timeline finding the report never names, and on `### Role breaches` saying `None.` while the timeline lists breaches.

Then, for each class: its evidence, the level you picked and why each higher level did not work, the check and its commit, the command and output showing it fail on the ticket's mistake and pass at HEAD, and its existing occurrences. Then the cleanup issue's key, and any architecture or type change the driver should plan. Register it with `polaris agent report --summary "$R"`.
