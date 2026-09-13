---
name: docs
description: >-
  Delivery proof stage. Updates the documentation an order's change affects (README,
  docs/, doc comments, CHANGELOG), commits it on the order branch, and registers a docs
  summary with `polaris proof add --kind docs`. Runs after the work stages of a delivery
  order and again after each rework round. Triggers: "docs stage", "update the docs for
  this change", "docs proof".
schedule: "Follow-up stage after the work stages of a delivery order, before review"
stage_kind: proof
---

# Docs

Bring the documentation in line with what this order's branch changes, then register a docs proof item so the reviewer sees what changed in the docs, or why nothing did.

Work fully autonomously. Never ask the user. You run in the order's worktree, on the order branch. Commit there and **don't push**: Polaris pushes the branch and updates the PR.

This is a proof stage, so it runs again after every rework round. Each run looks at the whole branch, keeps earlier docs commits that are still right, and fixes the ones the rework made stale. Don't add a second copy of something an earlier run already wrote.

## 1. Find the change

`gh` relies on `GH_REPO`, which Polaris sets to the delivery repository when GitHub delivery is on, so `gh pr view` reads the order's PR and not one in another remote such as the upstream project. Don't override it.

```sh
BASE=$(gh pr view --json baseRefName --jq .baseRefName 2>/dev/null) ||
  BASE=$(git symbolic-ref --short refs/remotes/origin/HEAD 2>/dev/null | sed 's#^origin/##')
BASE=${BASE:-main}
git fetch --quiet origin "$BASE" 2>/dev/null || true
REF=$(git rev-parse --verify --quiet "origin/$BASE" || echo "$BASE")
git diff --stat "$REF"...HEAD
git log --oneline "$REF"..HEAD
```

Read the full diff (`git diff "$REF"...HEAD`) for anything user-visible: commands, flags, config keys, environment variables, public APIs, file layouts, behaviour changes, removed features.

## 2. Find the affected docs

Check each of these, and only these:

- `README*` at the root and in any package folder the diff touches
- `docs/` (or the project's equivalent docs site folder): search it for every name the diff adds, renames or removes, e.g. `grep -rn '<old-flag-name>' docs/`
- doc comments on the symbols the diff changes: package docs, exported functions and types, CLI help text
- `CHANGELOG.md` / `CHANGES.md`, **only if the project already keeps one**: add an entry under its unreleased section, in its existing style

Leave internal notes alone (`.polaris/brain/`, plans, todos): the `reflect` stage owns those. Don't create new doc files unless the change adds something with no home at all.

A doc is affected when it is now wrong, incomplete for the new behaviour, or describes something that was removed. Style rewrites of untouched docs are out of scope.

## 3. Update and commit

Edit the docs, keep each project's tone and format, and verify every command or example you write against the code. If the project has a docs build (for example `pnpm docs:build` or `mkdocs build`), run it.

Commit only docs changes, with a one-line message and no body or trailers (see the `ai-attribution` skill):

```sh
git add <doc files>
git commit -m "docs: <what the docs now cover, lowercase, no period>"
```

## 4. Register the proof (always)

Write the summary and its metadata **outside the worktree**, then register it. Every run registers exactly one docs item. Never finish without one.

```sh
OUT="${TMPDIR:-/tmp}/polaris-docs-$POLARIS_ORDER_ID"
mkdir -p "$OUT"
```

The summary is quoted in the PR body, so it mentions no AI tool (see the `ai-attribution` skill).

**Docs changed:** write `$OUT/docs.md` with a `## Docs` heading and one bullet per file (`path`: what changed and why), and `$OUT/meta.json` with one entry per changed file:

```json
{"files": [{"path": "docs/cli.md", "summary": "Documents the new --dry-run flag"}]}
```

```sh
polaris proof add "$OUT/docs.md" --kind docs --title "Docs: <N> files updated" --meta-json "$OUT/meta.json"
```

**No docs needed:** write `$OUT/docs.md` with one line, `No docs impact: <reason>`, naming what you checked (for example "internal refactor of loop/cook_spawn.go; no flags, config or public API changed"). Then:

```sh
echo '{"files": []}' > "$OUT/meta.json"
polaris proof add "$OUT/docs.md" --kind docs --title "No docs impact" --meta-json "$OUT/meta.json"
```

`polaris proof add` stamps the item with the current commit, so register it after committing. If it warns that the worktree is dirty, commit or discard the stray change and register again.

## 5. Finish

```sh
polaris event emit --session $POLARIS_SESSION_ID stage_yield --payload '{"message": "Docs: <N files updated | no docs impact: reason>"}'
```
