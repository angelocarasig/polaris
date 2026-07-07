---
name: changelog
description: Adds the order's change to CHANGELOG.md.
schedule: "Last stage of every order, after test"
---

# Changelog

Add one line for this order's change under `## Unreleased` in `CHANGELOG.md`, creating the file or section if needed. Read `git log --oneline main..HEAD` to see what the order changed. Write it for users: what changed and why it matters, not which files moved. Commit with `docs(changelog): <summary>`.
