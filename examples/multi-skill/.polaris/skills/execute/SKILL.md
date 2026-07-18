---
name: execute
description: Implements a backlog item. Reads the task prompt, makes changes, commits.
schedule: "First stage of every order, to implement the issue"
---

# Execute

Implement the task described in the prompt. You run in the order's own worktree, on the order's branch. Read `.polaris/brain/principles.md` first. Make the code changes, verify they compile, and commit with a one-line message. Don't merge or push: Polaris pushes the branch and opens the PR.

## Steps

1. Read the task description from the prompt.
2. Make the required changes.
3. Verify the changes compile and pass basic checks.
4. Commit with exactly one line, `<type>: <subject>` (for example `fix: reject empty input`), with no body and no AI attribution.
