# FAQ

## Why not just use an agent directly?

You can. A single agent session with a good prompt gets work done. But you decide what to work on, you review the output, you context-switch between tasks, you run one thing at a time.

Polaris automates that loop. A scheduling agent reads your backlog and picks work. Multiple agents run in parallel, each on its own branch. Every issue ends as one PR with a demo, test results and a docs summary attached, and you review it like a colleague's.

## Where does the backlog come from?

A `.polaris/todos.md` file works out of the box. Point `[tracker.linear]` at a Linear team or project to use Linear instead. See [Tracker](/concepts/tracker).

## Does Polaris merge to `main` on its own?

Only in `auto` mode. In `supervised` (the default) and `manual` mode, every PR waits until you approve it from the review page or move its issue to Merging. Either way the `land` stage does the merge, through GitHub, after a rebase and a fresh run of the checks.

## Do I need GitHub?

For PRs, yes: a github.com remote and `gh` 2.99 or newer. Without one, orders still run on their own branches and wait in review, but there's no PR to land. GitHub Enterprise Server isn't supported yet.

## Can agents run in the cloud?

Sprites cloud sandboxes are a built-in runtime, but delivery orders need the local `process` runtime today. See [Runtimes](/concepts/runtimes).

## Do agents need persistent memory?

No. Delivery orders keep their lessons in code instead: the `chronicle` role turns each order's corrections into checks that fail, and files existing occurrences as a backlog cleanup issue. A brain at `.polaris/brain/` is for your own sessions. See [Self-Learning](/cookbook/self-learning) and [Brain](/concepts/brain).

## Who is this for?

Developers who already use AI coding agents and want to scale up. You've used Claude Code, Codex, or Cursor. You've seen what one session can do. Now you want multiple sessions in parallel, automatic scheduling, and agents that build on each other's work.
